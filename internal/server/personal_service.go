package server

// 个人数据 service 层（阶段1 持久化合并）：业务规则都在这里——
// 默认值、旧 JSON 一次性迁移编排与只读回退、记忆统一去重、
// 保存失败报错+回滚、待办与 Cron 调度的落盘顺序。
// 数据存取只走 store.PersonalRepository（SQL 不出 store 层），
// handler 只做 HTTP 解析/响应，工具入口也只转发到这里。
//
// 错误语义（延续静默丢数据修复）：保存一律先落 DB 成功才更新
// 内存缓存（persist-first），失败返回 error 由 handler 回 500 /
// 工具回错误，缓存保持旧值；DB 不可用时绝不回退写 JSON、
// 绝不落 TempDir。旧 JSON 迁移后保留只读一个版本周期。

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/core/scheduler"
)

// 类型别名：领域类型定义在 store 层，server 内沿用旧名。
type PersonalProfile = store.PersonalProfile
type PersonalMemory = store.PersonalMemory
type PersonalTodo = store.PersonalTodo

var (
	ErrPersonalNotFound = errors.New("个人数据不存在")
	ErrDuplicateMemory  = errors.New("已存在相同内容的记忆")
)

type personalService struct{ srv *Server }

func (s *Server) personal() *personalService { return &personalService{srv: s} }

func newPersonalID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func defaultPersonalProfile() PersonalProfile {
	return PersonalProfile{Language: "zh-CN", ReplyStyle: "简洁清晰", MorningBriefAt: "09:00"}
}

func (s *Server) resolvePersonalDir() string {
	if s.personalDir != "" {
		return s.personalDir
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "flintway")
}

// ---------------------------------------------------------------------------
// 仓储解析与旧 JSON 迁移/回退
// ---------------------------------------------------------------------------

// ensurePersonalRepoLocked 返回当前个人目录对应的仓储。生产路径下
// assistant.db 与旧 JSON 同在配置目录 flintway/ 下，直接复用已打开
// 的 assistantDB；目录被改指（测试注入 personalDir/assistantDBPath）
// 时按新目录打开，避免把个人数据写进另一个目录的库。
func (s *Server) ensurePersonalRepoLocked(dir string) (store.PersonalRepository, error) {
	if s.personalRepo != nil {
		return s.personalRepo, nil
	}
	if dir == "" {
		return nil, errors.New("personal dir unavailable")
	}
	desired := s.assistantDBPath
	if desired == "" {
		desired = filepath.Join(dir, "assistant.db")
	}
	if s.assistantDB != nil && (s.assistantDBOpenedPath == "" || s.assistantDBOpenedPath == desired) {
		return s.assistantDB, nil
	}
	if s.assistantDBClosed {
		return nil, errors.New("assistant.db 已关闭")
	}
	db, err := store.OpenAssistantDB(desired)
	if err != nil {
		return nil, err
	}
	// 换库只发生在目录改指时（生产启动即同目录，不会走到这里）。
	// 旧句柄不主动关：索引器/工具 goroutine 可能仍在用，进程内
	// 至多泄漏一个句柄；新库成为 assistantDB 后续统一走它。
	s.assistantDB = db
	s.assistantDBOpenedPath = desired
	s.indexer = NewPersonalIndexer(db)
	return db, nil
}

type legacyPersonal struct {
	profile      *PersonalProfile // nil = 无 profile.json
	memories     []PersonalMemory
	todos        []PersonalTodo
	corrupt      bool // 任一旧文件存在但解析失败（已由 loadJSONFile 备份+铃铛告警）
	corruptFiles []string
}

// readLegacyPersonalLocked 只读旧 JSON（迁移来源 / DB 不可用时的
// 回退视图），绝不写回。损坏文件由 loadJSONFile 隔离备份；只要有
// 一个损坏就标记 corrupt，迁移推迟到用户修复后，避免把可恢复的
// 数据以空状态定版。
func (s *Server) readLegacyPersonalLocked(dir string) legacyPersonal {
	legacy := legacyPersonal{memories: []PersonalMemory{}, todos: []PersonalTodo{}}
	read := func(name string, dst any) bool {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			return false // 不存在 = 首次启动常态
		}
		if !s.loadJSONFile(path, dst) {
			legacy.corrupt = true
			legacy.corruptFiles = append(legacy.corruptFiles, name)
			return false
		}
		return true
	}
	profile := defaultPersonalProfile()
	if read("profile.json", &profile) {
		legacy.profile = &profile
	}
	var memDoc struct {
		Memories []PersonalMemory `json:"memories"`
	}
	if read("memories.json", &memDoc) && memDoc.Memories != nil {
		legacy.memories = memDoc.Memories
	}
	var todoDoc struct {
		Todos []PersonalTodo `json:"todos"`
	}
	if read("todos.json", &todoDoc) && todoDoc.Todos != nil {
		legacy.todos = todoDoc.Todos
	}
	legacy.memories = sanitizeLegacyMemories(legacy.memories)
	legacy.todos = sanitizeLegacyTodos(legacy.todos)
	return legacy
}

// sanitizeLegacyMemories 补空 id、按 id/规范化内容去重（保留靠前
// 一条，即较新的一条）、丢弃空内容条目；丢弃必记 Warn，不静默。
func sanitizeLegacyMemories(in []PersonalMemory) []PersonalMemory {
	out := make([]PersonalMemory, 0, len(in))
	seenID := map[string]bool{}
	seenNorm := map[string]bool{}
	dropped := 0
	for _, m := range in {
		norm := store.NormalizeMemoryContent(m.Content)
		if norm == "" || seenNorm[norm] {
			dropped++
			continue
		}
		if strings.TrimSpace(m.ID) == "" {
			m.ID = newPersonalID("mem")
		}
		if seenID[m.ID] {
			dropped++
			continue
		}
		seenID[m.ID] = true
		seenNorm[norm] = true
		out = append(out, m)
	}
	if dropped > 0 {
		slog.Warn("旧 memories.json 迁移清理：空内容/重复条目未迁入", "dropped", dropped, "kept", len(out))
	}
	return out
}

func sanitizeLegacyTodos(in []PersonalTodo) []PersonalTodo {
	out := make([]PersonalTodo, 0, len(in))
	seenID := map[string]bool{}
	dropped := 0
	for _, t := range in {
		if strings.TrimSpace(t.ID) == "" {
			t.ID = newPersonalID("td")
		}
		if seenID[t.ID] {
			dropped++
			continue
		}
		seenID[t.ID] = true
		out = append(out, t)
	}
	if dropped > 0 {
		slog.Warn("旧 todos.json 迁移清理：重复 id 条目未迁入", "dropped", dropped, "kept", len(out))
	}
	return out
}

// attemptPersonalMigrationLocked 在未迁移（schema_version < 1）时
// 把旧 JSON 合并迁入 DB 并记版本。返回读到的旧数据（回退视图用）。
// 旧文件损坏时不迁移、不记版本，置 personalMigrationPending，
// 修复后下次保存/启动重试；迁移写库失败同样 pending 并返回 error。
func (s *Server) attemptPersonalMigrationLocked(repo store.PersonalRepository, dir string) (legacyPersonal, error) {
	ver, err := repo.PersonalSchemaVersion()
	if err != nil {
		return legacyPersonal{}, err
	}
	if ver >= store.PersonalSchemaVersionV1 {
		s.personalMigrationPending = false
		return legacyPersonal{memories: []PersonalMemory{}, todos: []PersonalTodo{}}, nil
	}
	legacy := s.readLegacyPersonalLocked(dir)
	if legacy.corrupt {
		if s.personalCorruptFiles == nil {
			s.personalCorruptFiles = map[string]bool{}
		}
		for _, name := range legacy.corruptFiles {
			s.personalCorruptFiles[name] = true
		}
		s.personalMigrationPending = true
		slog.Error("旧个人数据 JSON 损坏，已隔离备份；迁移推迟，当前走 JSON 只读回退，修复备份文件并改名回来后将自动迁移", "dir", dir)
		return legacy, nil
	}
	// 曾损坏的文件被隔离改名后暂时不存在，不能当作已修复定版：
	// 只有它重新出现且解析通过（上面的 corrupt 分支已排除），或
	// 备份也被删除（用户明确放弃），才继续迁移。
	for name := range s.personalCorruptFiles {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			delete(s.personalCorruptFiles, name)
			continue
		}
		if backups, _ := filepath.Glob(path + ".corrupt-*"); len(backups) == 0 {
			delete(s.personalCorruptFiles, name)
		}
	}
	if len(s.personalCorruptFiles) > 0 {
		s.personalMigrationPending = true
		return legacy, nil
	}
	if err := repo.MigratePersonalLegacy(legacy.profile, legacy.memories, legacy.todos); err != nil {
		s.personalMigrationPending = true
		return legacy, err
	}
	s.personalMigrationPending = false
	slog.Info("旧个人数据 JSON 已一次性迁移到 SQLite（JSON 保留只读回退）",
		"memories", len(legacy.memories), "todos", len(legacy.todos), "has_profile", legacy.profile != nil)
	return legacy, nil
}

// migratePersonalAtStartup 启动时（initAssistantStore 后）执行一次
// 迁移判定。不填充缓存、不标记 loaded：缓存仍懒加载，目录之后被
// 改指时按新目录重新判定迁移。
func (s *Server) migratePersonalAtStartup() {
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	if s.personalLoaded {
		return
	}
	dir := s.resolvePersonalDir()
	if dir == "" {
		slog.Error("personal dir unavailable, skip personal migration")
		return
	}
	repo, err := s.ensurePersonalRepoLocked(dir)
	if err != nil {
		slog.Error("个人数据仓储不可用，旧 JSON 迁移推迟到首次访问重试", "err", err)
		return
	}
	if _, err := s.attemptPersonalMigrationLocked(repo, dir); err != nil {
		slog.Error("旧个人数据 JSON 迁移失败，保持 JSON 只读回退，保存时重试", "err", err)
	}
}

// loadPersonalLocked 首次访问时加载缓存：先做迁移判定，再以 DB 为
// 准读回；DB 不可用/迁移失败时用旧 JSON 只读回退视图，并把错误
// 记入 personalLoadErr，保存路径据此明确报错（见 repoForSaveLocked）。
func (s *Server) loadPersonalLocked() {
	if s.personalLoaded {
		return
	}
	s.personalLoaded = true
	s.profile = defaultPersonalProfile()
	s.memories = []PersonalMemory{}
	s.todos = []PersonalTodo{}
	dir := s.resolvePersonalDir()
	if dir == "" {
		s.personalLoadErr = errors.New("personal dir unavailable")
		slog.Error("personal dir unavailable, skip load")
		return
	}
	repo, err := s.ensurePersonalRepoLocked(dir)
	if err != nil {
		legacy := s.readLegacyPersonalLocked(dir)
		s.applyLegacyLocked(legacy)
		s.personalLoadErr = err
		slog.Error("个人数据仓储不可用，走旧 JSON 只读回退，保存将明确报错", "err", err)
		return
	}
	legacy, err := s.attemptPersonalMigrationLocked(repo, dir)
	if err != nil {
		s.applyLegacyLocked(legacy)
		s.personalLoadErr = err
		slog.Error("旧个人数据迁移失败，走 JSON 只读回退，保存时重试迁移", "err", err)
		return
	}
	if err := s.reloadPersonalFromRepoLocked(repo, legacy); err != nil {
		if legacy.profile == nil && len(legacy.memories) == 0 && len(legacy.todos) == 0 && !legacy.corrupt {
			legacy = s.readLegacyPersonalLocked(dir) // 已迁移过：DB 读失败时 JSON 只读回退
		}
		s.applyLegacyLocked(legacy)
		s.personalLoadErr = err
		slog.Error("从 SQLite 读取个人数据失败，走旧 JSON 只读回退", "err", err)
		return
	}
	s.personalLoadErr = nil
}

func (s *Server) applyLegacyLocked(legacy legacyPersonal) {
	if legacy.profile != nil {
		s.profile = *legacy.profile
	}
	if legacy.memories != nil {
		s.memories = legacy.memories
	}
	if legacy.todos != nil {
		s.todos = legacy.todos
	}
}

// reloadPersonalFromRepoLocked 以 DB 为准刷新缓存。迁移 pending
// （旧 JSON 损坏）时把旧数据里尚未入 DB 的条目并入视图，保证
// 回退期数据可见；它们会在修复后迁移时合并入 DB。
func (s *Server) reloadPersonalFromRepoLocked(repo store.PersonalRepository, legacy legacyPersonal) error {
	profile, memories, todos, err := repo.LoadPersonal()
	if err != nil {
		return err
	}
	s.profile = defaultPersonalProfile()
	if profile != nil {
		s.profile = *profile
	} else if legacy.profile != nil {
		s.profile = *legacy.profile
	}
	s.memories = memories
	s.todos = todos
	if s.personalMigrationPending {
		knownID := map[string]bool{}
		knownNorm := map[string]bool{}
		for _, m := range s.memories {
			knownID[m.ID] = true
			knownNorm[store.NormalizeMemoryContent(m.Content)] = true
		}
		for _, m := range legacy.memories {
			if !knownID[m.ID] && !knownNorm[store.NormalizeMemoryContent(m.Content)] {
				s.memories = append(s.memories, m)
			}
		}
		knownTodo := map[string]bool{}
		for _, t := range s.todos {
			knownTodo[t.ID] = true
		}
		for _, t := range legacy.todos {
			if !knownTodo[t.ID] {
				s.todos = append(s.todos, t)
			}
		}
	}
	if s.memories == nil {
		s.memories = []PersonalMemory{}
	}
	if s.todos == nil {
		s.todos = []PersonalTodo{}
	}
	return nil
}

// repoForSaveLocked 保存路径前置：确保已加载、仓储可用、pending
// 迁移已重试。任一失败返回 error，调用方回 500 且不改缓存。
// 旧 JSON 仍损坏时允许继续往 DB 保存（合并式迁移之后补齐），
// 其余迁移失败则拒绝保存，避免两边分叉。
func (s *Server) repoForSaveLocked() (store.PersonalRepository, error) {
	s.loadPersonalLocked()
	dir := s.resolvePersonalDir()
	if dir == "" {
		return nil, errors.New("personal dir unavailable")
	}
	repo, err := s.ensurePersonalRepoLocked(dir)
	if err != nil {
		s.personalLoadErr = err
		return nil, err
	}
	if s.personalMigrationPending || s.personalLoadErr != nil {
		legacy, err := s.attemptPersonalMigrationLocked(repo, dir)
		if err != nil {
			s.personalLoadErr = err
			return nil, err
		}
		if !s.personalMigrationPending {
			if err := s.reloadPersonalFromRepoLocked(repo, legacy); err != nil {
				s.personalLoadErr = err
				return nil, err
			}
		}
	}
	s.personalLoadErr = nil
	return repo, nil
}

// ---------------------------------------------------------------------------
// 读取
// ---------------------------------------------------------------------------

func (svc *personalService) snapshot() (PersonalProfile, []PersonalMemory, []PersonalTodo) {
	s := svc.srv
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	s.loadPersonalLocked()
	return s.profile,
		append([]PersonalMemory(nil), s.memories...),
		append([]PersonalTodo(nil), s.todos...)
}

func (svc *personalService) profile() PersonalProfile {
	profile, _, _ := svc.snapshot()
	return profile
}

func (svc *personalService) listMemories(query, category string) []PersonalMemory {
	_, memories, _ := svc.snapshot()
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]PersonalMemory, 0, len(memories))
	for _, m := range memories {
		if category != "" && m.Category != category {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(m.Content), q) && !strings.Contains(strings.ToLower(m.Category), q) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func (svc *personalService) listTodos() []PersonalTodo {
	_, _, todos := svc.snapshot()
	sort.SliceStable(todos, func(i, j int) bool {
		if todos[i].Status != todos[j].Status {
			return todos[i].Status != "done"
		}
		return todos[i].UpdatedAt > todos[j].UpdatedAt
	})
	return todos
}

// ---------------------------------------------------------------------------
// 画像
// ---------------------------------------------------------------------------

func (svc *personalService) updateProfile(patch PersonalProfile) (PersonalProfile, error) {
	s := svc.srv
	s.personalMu.Lock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		s.personalMu.Unlock()
		return PersonalProfile{}, err
	}
	if err := repo.SavePersonalProfile(patch); err != nil {
		s.personalMu.Unlock()
		slog.Error("failed to save personal profile", "error", err)
		return PersonalProfile{}, err
	}
	s.profile = patch
	s.personalMu.Unlock()
	s.syncPersonalPrompt()
	return patch, nil
}

// ---------------------------------------------------------------------------
// 记忆
// ---------------------------------------------------------------------------

// addMemory 新增记忆；与已有记忆规范化内容相同则直接返回已有条目
// （统一去重，手动/自动/候选采纳共用），不重复落库。
func (svc *personalService) addMemory(category, content string, tags []string, source, sourceDetail string) (PersonalMemory, error) {
	s := svc.srv
	category = strings.TrimSpace(category)
	if category == "" {
		category = "偏好"
	}
	if source == "" {
		source = "manual"
	}
	content = strings.TrimSpace(content)
	s.personalMu.Lock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		s.personalMu.Unlock()
		return PersonalMemory{}, err
	}
	norm := store.NormalizeMemoryContent(content)
	for _, m := range s.memories {
		if store.NormalizeMemoryContent(m.Content) == norm {
			s.personalMu.Unlock()
			return m, nil
		}
	}
	now := time.Now().Format("2006-01-02 15:04")
	mem := PersonalMemory{
		ID:           newPersonalID("mem"),
		Category:     category,
		Content:      content,
		Tags:         tags,
		Weight:       1,
		Source:       source,
		SourceDetail: sourceDetail,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.UpsertPersonalMemory(mem); err != nil {
		s.personalMu.Unlock()
		slog.Error("failed to save personal memory", "error", err)
		return PersonalMemory{}, err
	}
	s.memories = append([]PersonalMemory{mem}, s.memories...)
	s.personalMu.Unlock()
	// 释放 personalMu 后再同步 prompt：工具在 run 内调用时不形成锁环。
	s.syncPersonalPrompt()
	return mem, nil
}

func (s *Server) upsertPersonalMemory(category, content string, tags []string, source string) (PersonalMemory, error) {
	return s.personal().addMemory(category, content, tags, source, "")
}

// updateMemory 纠正一条记忆（分类可选、tags 为 nil 时保留原值）。
// 内容改成与另一条相同时返回 ErrDuplicateMemory，绝不静默合并。
func (svc *personalService) updateMemory(id, category, content string, tags []string) (PersonalMemory, error) {
	s := svc.srv
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return PersonalMemory{}, err
	}
	norm := store.NormalizeMemoryContent(content)
	for i := range s.memories {
		if s.memories[i].ID != id {
			continue
		}
		for _, other := range s.memories {
			if other.ID != id && store.NormalizeMemoryContent(other.Content) == norm {
				return PersonalMemory{}, ErrDuplicateMemory
			}
		}
		next := s.memories[i]
		if strings.TrimSpace(category) != "" {
			next.Category = strings.TrimSpace(category)
		}
		next.Content = strings.TrimSpace(content)
		if tags != nil {
			next.Tags = tags
		}
		next.SourceDetail = "manual-correct"
		next.UpdatedAt = time.Now().Format("2006-01-02 15:04")
		if err := repo.UpsertPersonalMemory(next); err != nil {
			slog.Error("failed to save personal memory", "error", err)
			return PersonalMemory{}, err
		}
		s.memories[i] = next
		return next, nil
	}
	return PersonalMemory{}, ErrPersonalNotFound
}

func (svc *personalService) deleteMemory(id string) (bool, error) {
	s := svc.srv
	s.personalMu.Lock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		s.personalMu.Unlock()
		return false, err
	}
	found := false
	next := make([]PersonalMemory, 0, len(s.memories))
	for _, m := range s.memories {
		if m.ID == id {
			found = true
			continue
		}
		next = append(next, m)
	}
	if !found {
		s.personalMu.Unlock()
		return false, nil
	}
	if _, err := repo.DeletePersonalMemory(id); err != nil {
		s.personalMu.Unlock()
		slog.Error("failed to delete personal memory", "error", err)
		return false, err
	}
	s.memories = next
	s.personalMu.Unlock()
	s.syncPersonalPrompt()
	return true, nil
}

// addMemoryCandidate 写入待审核记忆候选，统一去重：已沉淀记忆、
// 待审核/已采纳候选任一命中都不再入队（store 统一查询 + 缓存
// 复核回退视图）。返回是否真正入队。
func (svc *personalService) addMemoryCandidate(category, content, source string) bool {
	return svc.addMemoryCandidateFrom(category, content, "src:"+source)
}

// addMemoryCandidateFrom 同 addMemoryCandidate，但候选 SessionID
// 用真实会话 id（规则捕获路径，来源明细推导为 chat）。
func (svc *personalService) addMemoryCandidateFrom(category, content, sessionID string) bool {
	s := svc.srv
	content = strings.TrimSpace(content)
	if content == "" || len([]rune(content)) > 200 {
		return false
	}
	if category == "" {
		category = "偏好"
	}
	s.personalMu.Lock()
	s.loadPersonalLocked()
	norm := store.NormalizeMemoryContent(content)
	for _, m := range s.memories {
		if store.NormalizeMemoryContent(m.Content) == norm {
			s.personalMu.Unlock()
			return false
		}
	}
	repo, err := s.ensurePersonalRepoLocked(s.resolvePersonalDir())
	s.personalMu.Unlock()
	if err != nil {
		slog.Error("记忆候选入队失败：个人数据仓储不可用", "err", err)
		return false
	}
	if known, err := repo.MemoryContentKnown(content); err != nil {
		slog.Error("记忆候选去重查询失败", "err", err)
		return false
	} else if known {
		return false
	}
	if s.assistantDB == nil {
		slog.Error("记忆候选入队失败：assistant.db 未初始化")
		return false
	}
	// 候选表无规范化列，内部多空白等情形靠列表复核兜底。
	if pending, err := s.assistantDB.ListMemoryCandidates("pending", 200); err == nil {
		for _, c := range pending {
			if store.NormalizeMemoryContent(c.Content) == norm {
				return false
			}
		}
	}
	cand := store.MemoryCandidate{
		ID:        newPersonalID("mc"),
		Category:  category,
		Content:   content,
		SessionID: sessionID,
		Status:    "pending",
		CreatedAt: time.Now().Unix(),
	}
	if err := s.assistantDB.AddMemoryCandidate(cand); err != nil {
		slog.Error("记忆候选入队失败", "err", err)
		return false
	}
	s.emitWailsEvent("personal:memory_candidate", cand)
	return true
}

func (s *Server) addMemoryCandidate(category, content, source string) bool {
	return s.personal().addMemoryCandidate(category, content, source)
}

// ---------------------------------------------------------------------------
// 待办
// ---------------------------------------------------------------------------

// syncTodoScheduleLocked 把待办的周期提醒同步到调度器（调用方须
// 持有 personalMu）。只改调度与 todo.CronJobID，不落个人数据。
func (s *Server) syncTodoScheduleLocked(todo *PersonalTodo) {
	if s.sched == nil || todo == nil {
		return
	}
	if todo.Status == "done" || strings.TrimSpace(todo.Recurrence) == "" {
		if todo.CronJobID != "" {
			s.sched.Remove(todo.CronJobID)
			s.saveSchedules()
			todo.CronJobID = ""
		}
		return
	}
	jobID := todo.CronJobID
	if jobID == "" {
		jobID = "todo_" + todo.ID
	}
	spec := scheduler.JobSpec{
		ID:       jobID,
		Name:     "待办提醒: " + todo.Title,
		Schedule: strings.TrimSpace(todo.Recurrence),
		Prompt:   "请用简短友好的语气提醒用户处理待办事项：「" + todo.Title + "」。" + todo.Notes,
		Enabled:  true,
		// runner 据此直投提醒文案（不依赖模型配置），见 handlers_schedules。
		Metadata: map[string]string{"kind": "todo_reminder", "todo_id": todo.ID},
	}
	if err := s.sched.Add(spec); err == nil {
		todo.CronJobID = jobID
		s.saveSchedules()
	}
}

// persistTodoLocked 待办落盘顺序：先落 DB，再同步调度，CronJobID
// 变化时二次落盘；任一步失败回滚缓存视图（不更新）并尽量恢复
// 调度到旧状态，返回 error。old 为 nil 表示新建。
func (svc *personalService) persistTodoLocked(repo store.PersonalRepository, next PersonalTodo, old *PersonalTodo) (PersonalTodo, error) {
	s := svc.srv
	if err := repo.UpsertPersonalTodo(next); err != nil {
		slog.Error("failed to save personal todo", "error", err)
		return PersonalTodo{}, err
	}
	beforeCron := next.CronJobID
	s.syncTodoScheduleLocked(&next)
	if next.CronJobID != beforeCron {
		if err := repo.UpsertPersonalTodo(next); err != nil {
			slog.Error("failed to save personal todo cron id, rolling back", "error", err)
			// 恢复调度到旧状态，并把 DB 行恢复成旧值（新建则删行）。
			if old != nil {
				restore := *old
				s.syncTodoScheduleLocked(&restore)
				if rerr := repo.UpsertPersonalTodo(restore); rerr != nil {
					slog.Error("failed to roll back personal todo row", "error", rerr)
				}
			} else {
				done := next
				done.Status = "done"
				s.syncTodoScheduleLocked(&done)
				if _, rerr := repo.DeletePersonalTodo(next.ID); rerr != nil {
					slog.Error("failed to roll back personal todo row", "error", rerr)
				}
			}
			return PersonalTodo{}, err
		}
	}
	if old == nil {
		s.todos = append([]PersonalTodo{next}, s.todos...)
	} else {
		for i := range s.todos {
			if s.todos[i].ID == next.ID {
				s.todos[i] = next
				break
			}
		}
	}
	return next, nil
}

// validateTodoInputs 校验并规范化待办的时间/周期/优先级输入：
// due_at 支持相对说法（30分钟后/明天下午3点）统一存规范化时间，
// 解析不了/已过去/周期表达式非法一律人话报错，绝不静默存一个
// 永远不响的提醒。返回规范化后的 dueAt。
func validateTodoInputs(dueAt, priority, recurrence string, now time.Time) (string, error) {
	switch priority {
	case "", "low", "normal", "high":
	default:
		return "", fmt.Errorf("%w：优先级只能是 low/normal/high（收到 %q）", ErrInvalidReminderInput, priority)
	}
	if strings.TrimSpace(recurrence) != "" {
		if _, err := scheduler.ParseSchedule(strings.TrimSpace(recurrence)); err != nil {
			return "", fmt.Errorf("%w：周期表达式不合法（收到 %q），用 5 段 Cron 如 '0 9 * * *' 表示每天 9 点", ErrInvalidReminderInput, recurrence)
		}
	}
	return normalizeReminderInput(dueAt, now)
}

func (svc *personalService) createTodo(title, notes, dueAt, priority, recurrence string, tags []string) (PersonalTodo, error) {
	s := svc.srv
	if priority == "" {
		priority = "normal"
	}
	normalizedDue, err := validateTodoInputs(dueAt, priority, recurrence, s.reminderClock())
	if err != nil {
		return PersonalTodo{}, err
	}
	dueAt = normalizedDue
	now := time.Now().Format("2006-01-02 15:04")
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return PersonalTodo{}, err
	}
	todo := PersonalTodo{
		ID:         newPersonalID("td"),
		Title:      strings.TrimSpace(title),
		Notes:      strings.TrimSpace(notes),
		DueAt:      strings.TrimSpace(dueAt),
		Priority:   priority,
		Status:     "pending",
		Tags:       tags,
		Recurrence: strings.TrimSpace(recurrence),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	return svc.persistTodoLocked(repo, todo, nil)
}

func (s *Server) createPersonalTodo(title, notes, dueAt, priority, recurrence string, tags []string) (PersonalTodo, error) {
	return s.personal().createTodo(title, notes, dueAt, priority, recurrence, tags)
}

func (svc *personalService) updateTodo(id string, patch PersonalTodo) (PersonalTodo, error) {
	s := svc.srv
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return PersonalTodo{}, err
	}
	for i := range s.todos {
		if s.todos[i].ID != id {
			continue
		}
		old := s.todos[i]
		next := old
		if strings.TrimSpace(patch.Title) != "" {
			next.Title = strings.TrimSpace(patch.Title)
		}
		next.Notes = patch.Notes
		// due_at/recurrence 只在改动时重新校验：编辑一条已逾期的
		// 待办（改标题等）不应被「时间已过去」挡住。
		if patch.DueAt != old.DueAt || patch.Recurrence != old.Recurrence {
			normalizedDue, err := validateTodoInputs(patch.DueAt, patch.Priority, patch.Recurrence, s.reminderClock())
			if err != nil {
				return PersonalTodo{}, err
			}
			next.DueAt = normalizedDue
			if patch.DueAt != old.DueAt {
				next.RemindedAt = "" // 换了时间，重新按新时间提醒
				next.RemindAt = ""
			}
		} else {
			next.DueAt = patch.DueAt
		}
		if patch.Priority != "" {
			next.Priority = patch.Priority
		}
		if patch.Status != "" {
			next.Status = patch.Status
		}
		next.Recurrence = strings.TrimSpace(patch.Recurrence)
		next.UpdatedAt = time.Now().Format("2006-01-02 15:04")
		return svc.persistTodoLocked(repo, next, &old)
	}
	return PersonalTodo{}, ErrPersonalNotFound
}

func (svc *personalService) toggleTodo(id string) (PersonalTodo, error) {
	s := svc.srv
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return PersonalTodo{}, err
	}
	for i := range s.todos {
		if s.todos[i].ID != id {
			continue
		}
		old := s.todos[i]
		next := old
		if next.Status == "done" {
			next.Status = "pending"
		} else {
			next.Status = "done"
		}
		next.UpdatedAt = time.Now().Format("2006-01-02 15:04")
		return svc.persistTodoLocked(repo, next, &old)
	}
	return PersonalTodo{}, ErrPersonalNotFound
}

func (svc *personalService) deleteTodo(id string) (bool, error) {
	s := svc.srv
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return false, err
	}
	found := false
	var removed PersonalTodo
	next := make([]PersonalTodo, 0, len(s.todos))
	for _, t := range s.todos {
		if t.ID == id {
			found = true
			removed = t
			continue
		}
		next = append(next, t)
	}
	if !found {
		return false, nil
	}
	// 先删 DB 行成功，再撤调度：删失败时提醒保持原样。
	if _, err := repo.DeletePersonalTodo(id); err != nil {
		slog.Error("failed to delete personal todo", "error", err)
		return false, err
	}
	removed.Status = "done"
	s.syncTodoScheduleLocked(&removed)
	s.todos = next
	return true, nil
}

// ---------------------------------------------------------------------------
// 画像提示词（缓存视图计算，调用方须持有 personalMu）
// ---------------------------------------------------------------------------

// personalPromptLocked 计算拼入个人画像 + 项目指令后的 SystemPrompt。
// 实际同步走 syncPersonalPrompt（agent_run.go）：释放 personalMu 后
// 才 SetSystemPrompt，避免与 run 内工具形成锁环自死锁。长期记忆不
// 进 SystemPrompt（稳定前缀），走尾注相关性召回。
func (s *Server) personalPromptLocked() string {
	var parts []string
	if s.profile.Nickname != "" {
		parts = append(parts, "用户称呼："+s.profile.Nickname)
	}
	if s.profile.ReplyStyle != "" {
		parts = append(parts, "偏好回复风格："+s.profile.ReplyStyle)
	}
	if s.profile.WorkHours != "" {
		parts = append(parts, "作息时间："+s.profile.WorkHours)
	}
	if s.profile.Bio != "" {
		parts = append(parts, "个人背景："+s.profile.Bio)
	}
	prompt := s.baseSystemPrompt
	if len(parts) > 0 {
		prompt += "\n\n【个人画像（100% 本地隐私）】\n" + strings.Join(parts, "\n")
	}
	if persona, _ := s.personaCache.Load().(string); strings.TrimSpace(persona) != "" {
		prompt += "\n\n【用户自定义人设/系统提示（用户经设置或 manage_settings 设定，优先于默认人设）】\n" + strings.TrimSpace(persona)
	}
	if s.activeProjectInstructions != "" {
		prompt += "\n\n【当前项目专属指令】\n" + s.activeProjectInstructions
	}
	return prompt
}

// snoozeTodo 稍后提醒：把生效提醒时间推到 now+dur（写 remind_at
// 一次性覆盖 due_at/周期，投完由提醒引擎清掉），清空已投标记。
// 已完成的待办不能 snooze（先恢复为待办）。dur 上限 30 天。
func (svc *personalService) snoozeTodo(id string, dur time.Duration) (PersonalTodo, error) {
	if dur <= 0 || dur > 30*24*time.Hour {
		return PersonalTodo{}, fmt.Errorf("%w：稍后提醒时长应在 1 分钟到 30 天之间", ErrInvalidReminderInput)
	}
	s := svc.srv
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return PersonalTodo{}, err
	}
	for i := range s.todos {
		if s.todos[i].ID != id {
			continue
		}
		old := s.todos[i]
		if old.Status == "done" {
			return PersonalTodo{}, fmt.Errorf("%w：已完成的待办不能稍后提醒，先恢复为待办", ErrInvalidReminderInput)
		}
		next := old
		next.RemindAt = formatReminderTime(s.reminderClock().Add(dur))
		next.RemindedAt = ""
		next.UpdatedAt = time.Now().Format("2006-01-02 15:04")
		return svc.persistTodoLocked(repo, next, &old)
	}
	return PersonalTodo{}, ErrPersonalNotFound
}
