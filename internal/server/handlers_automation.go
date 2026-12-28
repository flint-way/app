package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/app/internal/tools"
)

// SuggestAction 描述剪贴板智能建议的一键动作。
type SuggestAction struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

// ClipboardEntry 描述一条剪贴板历史记录。
type ClipboardEntry struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // url | error | json | english | text
	Preview   string          `json:"preview"`
	Text      string          `json:"text"`
	Actions   []SuggestAction `json:"actions,omitempty"`
	CreatedAt string          `json:"created_at"`
}

// ArchiveRule 描述目录自动归档规则。
type ArchiveRule struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	SourceDir  string            `json:"source_dir"`
	AutoWatch  bool              `json:"auto_watch"`
	Enabled    bool              `json:"enabled"`
	Categories map[string]string `json:"categories,omitempty"` // ext -> subfolder
	LastRunAt  string            `json:"last_run_at,omitempty"`
}

// ArchiveMove 记录单个文件的移动轨迹，用于一键撤回。
type ArchiveMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ArchiveOperation 记录一次归档批处理。
type ArchiveOperation struct {
	ID       string        `json:"id"`
	RuleID   string        `json:"rule_id"`
	RuleName string        `json:"rule_name"`
	DryRun   bool          `json:"dry_run"`
	Moves    []ArchiveMove `json:"moves"`
	Undone   bool          `json:"undone"`
	At       string        `json:"at"`
}

// DefaultArchiveCategories 返回常用个人文件后缀分类映射（严禁包含删除）。
func DefaultArchiveCategories() map[string]string {
	return map[string]string{
		".png": "图片", ".jpg": "图片", ".jpeg": "图片", ".webp": "图片", ".gif": "图片", ".svg": "图片",
		".pdf": "文档", ".doc": "文档", ".docx": "文档", ".xls": "文档", ".xlsx": "文档", ".ppt": "文档", ".pptx": "文档", ".txt": "文档", ".md": "文档",
		".zip": "压缩包", ".rar": "压缩包", ".7z": "压缩包", ".tar": "压缩包", ".gz": "压缩包",
		".exe": "安装包", ".msi": "安装包", ".dmg": "安装包", ".pkg": "安装包",
		".mp4": "音视频", ".mov": "音视频", ".mkv": "音视频", ".mp3": "音视频", ".wav": "音视频",
		".go": "代码", ".ts": "代码", ".tsx": "代码", ".js": "代码", ".py": "代码", ".json": "代码",
	}
}

// ClassifyClipboardText 在 Go 端零 LLM 成本对剪贴板文本进行初筛分类并生成建议动作。
func ClassifyClipboardText(text string) (string, []SuggestAction) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "text", nil
	}
	low := strings.ToLower(trimmed)

	// 1. URL 链接
	if (strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")) && !strings.ContainsAny(trimmed, "\r\n ") {
		return "url", []SuggestAction{
			{ID: "summarize_url", Label: "总结网页", Prompt: "请帮我抓取并总结这个网页的核心内容：\n" + trimmed},
			{ID: "save_mem", Label: "记为资料", Prompt: "请帮我记住这个常用链接：" + trimmed},
		}
	}

	// 2. 代码 / 报错堆栈
	for _, kw := range []string{"panic:", "traceback", "exception", "error:", "fatal:", "stack trace", "at line "} {
		if strings.Contains(low, kw) {
			return "error", []SuggestAction{
				{ID: "diagnose_err", Label: "诊断报错", Prompt: "请帮我分析以下报错原因并给出修复建议：\n```\n" + trimmed + "\n```"},
			}
		}
	}

	// 3. 结构化 JSON
	if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
		(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
		var js any
		if json.Unmarshal([]byte(trimmed), &js) == nil {
			return "json", []SuggestAction{
				{ID: "analyze_json", Label: "解析 JSON", Prompt: "请帮我梳理并解释这段 JSON 数据的结构与关键字段：\n```json\n" + trimmed + "\n```"},
			}
		}
	}

	// 4. 英文长文（>120 字符且 ASCII 字母占比 >60%）
	runes := []rune(trimmed)
	if len(runes) > 120 {
		asciiLetters := 0
		for _, r := range runes {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				asciiLetters++
			}
		}
		if float64(asciiLetters)/float64(len(runes)) > 0.60 {
			return "english", []SuggestAction{
				{ID: "translate_zh", Label: "一键翻译", Prompt: "请将以下英文内容准确流畅地翻译为中文：\n\n" + trimmed},
				{ID: "summarize_en", Label: "提炼要点", Prompt: "请用中文提炼以下英文内容的核心要点：\n\n" + trimmed},
			}
		}
	}

	return "text", nil
}

func (s *Server) resolveAutomationDir() string {
	if s.automationDir != "" {
		return s.automationDir
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway")
}

func (s *Server) loadAutomationLocked() {
	if s.autoLoaded {
		return
	}
	s.autoLoaded = true
	s.clipEnabled = false
	dir := s.resolveAutomationDir()
	if raw, err := os.ReadFile(filepath.Join(dir, "archive_rules.json")); err == nil {
		var doc struct {
			Rules       []ArchiveRule `json:"rules"`
			ClipEnabled *bool         `json:"clip_enabled,omitempty"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			s.archiveRules = doc.Rules
			if doc.ClipEnabled != nil {
				s.clipEnabled = *doc.ClipEnabled
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "archive_history.json")); err == nil {
		var doc struct {
			History []ArchiveOperation `json:"history"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			s.archiveHistory = doc.History
		}
	}
	if s.archiveRules == nil {
		s.archiveRules = []ArchiveRule{}
	}
	if s.archiveHistory == nil {
		s.archiveHistory = []ArchiveOperation{}
	}
}

func (s *Server) saveArchiveRulesLocked() {
	writeJSONAtomically(filepath.Join(s.resolveAutomationDir(), "archive_rules.json"), map[string]any{
		"rules":        s.archiveRules,
		"clip_enabled": s.clipEnabled,
	})
}

func (s *Server) saveArchiveHistoryLocked() {
	writeJSONAtomically(filepath.Join(s.resolveAutomationDir(), "archive_history.json"), map[string]any{
		"history": s.archiveHistory,
	})
}

var (
	reSensitiveToken = regexp.MustCompile(`(?i)(sk-[a-z0-9]{16,}|gh[po]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|bearer\s+[a-z0-9._\-]{20,})`)
	reCardNumber     = regexp.MustCompile(`\b(?:\d[ -]*?){16,19}\b`)
)

func isSensitiveClipboardText(text, sourceApp string) bool {
	appLow := strings.ToLower(strings.TrimSpace(sourceApp))
	for _, pm := range []string{"1password", "keepass", "bitwarden", "lastpass", "enpass", "dashlane", "roboform"} {
		if strings.Contains(appLow, pm) {
			return true
		}
	}
	if reSensitiveToken.MatchString(text) {
		return true
	}
	if len(text) <= 64 && reCardNumber.MatchString(text) {
		return true
	}
	return false
}

// ProcessClipboardText 对剪贴板文本进行去重、入库，并在命中智能规则时推送建议浮窗事件。
func (s *Server) ProcessClipboardText(text string) (ClipboardEntry, bool) {
	return s.ProcessClipboardTextWithSource(text, "")
}

// ProcessClipboardTextWithSource 对剪贴板文本进行隐私过滤、去重、入库，并在命中智能规则时推送建议浮窗事件。
func (s *Server) ProcessClipboardTextWithSource(text, sourceApp string) (ClipboardEntry, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len(trimmed) > 64*1024 {
		return ClipboardEntry{}, false
	}
	if isSensitiveClipboardText(trimmed, sourceApp) {
		return ClipboardEntry{}, false
	}
	sum := sha256.Sum256([]byte(trimmed))
	hash := hex.EncodeToString(sum[:8])

	kind, actions := ClassifyClipboardText(trimmed)
	preview := trimmed
	if runes := []rune(preview); len(runes) > 96 {
		preview = string(runes[:96]) + "…"
	}
	entry := ClipboardEntry{
		ID:        "clip_" + hash,
		Kind:      kind,
		Preview:   preview,
		Text:      trimmed,
		Actions:   actions,
		CreatedAt: time.Now().Format("15:04:05"),
	}

	s.autoMu.Lock()
	s.loadAutomationLocked()
	if s.lastClipHash == hash {
		s.autoMu.Unlock()
		return ClipboardEntry{}, false
	}
	s.lastClipHash = hash
	next := make([]ClipboardEntry, 0, 20)
	next = append(next, entry)
	for _, item := range s.clipHistory {
		if item.ID != entry.ID {
			next = append(next, item)
			if len(next) >= 20 {
				break
			}
		}
	}
	s.clipHistory = next
	enabled := s.clipEnabled
	s.autoMu.Unlock()

	if s.assistantDB != nil {
		now := time.Now().Unix()
		_ = s.assistantDB.UpsertClipboardItem(store.ClipboardItem{
			ID:        entry.ID,
			Hash:      hash,
			Kind:      kind,
			Content:   trimmed,
			Preview:   preview,
			SourceApp: sourceApp,
			CreatedAt: now,
			UsedAt:    now,
		})
	}

	if enabled && kind != "text" && len(actions) > 0 {
		s.emitWailsEvent("desktop:clipboard_suggest", entry)
		s.SetPetStateIfIdle("listening", "发现"+actions[0].Label+"内容，点我可以处理~")
	}
	// 自动化剪贴板触发（类型过滤/去重/门控在 onClipboardAutomation 内）。
	s.onClipboardAutomation(entry)
	return entry, true
}

// StartClipboardWatcher 启动轻量剪贴板监听循环。
func (s *Server) StartClipboardWatcher(ctx context.Context, readFn func() string) {
	if readFn == nil {
		return
	}
	s.StartClipboardWatcherWithSource(ctx, func() (string, string) {
		return readFn(), ""
	})
}

// StartClipboardWatcherWithSource 启动轻量剪贴板监听循环，并附带前台进程来源。
func (s *Server) StartClipboardWatcherWithSource(ctx context.Context, readFn func() (string, string)) {
	if readFn == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.autoMu.Lock()
				s.loadAutomationLocked()
				on := s.clipEnabled
				s.autoMu.Unlock()
				if !on {
					continue
				}
				if txt, sourceApp := readFn(); txt != "" {
					s.ProcessClipboardTextWithSource(txt, sourceApp)
				}
			}
		}
	}()
}

// StartFolderWatcher 定时巡检开启了 auto_watch 的归档规则。
func (s *Server) StartFolderWatcher(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.autoMu.Lock()
				s.loadAutomationLocked()
				ids := make([]string, 0)
				for _, r := range s.archiveRules {
					if r.Enabled && r.AutoWatch {
						ids = append(ids, r.ID)
					}
				}
				s.autoMu.Unlock()
				for _, id := range ids {
					_, _ = s.runArchiveRuleInternal(id, false, 5*time.Second)
				}
			}
		}
	}()
}

func isTempDownloadFile(name string) bool {
	low := strings.ToLower(name)
	if strings.HasPrefix(low, ".") || strings.HasPrefix(low, "~$") {
		return true
	}
	for _, suf := range []string{".crdownload", ".part", ".tmp", ".download"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return false
}

func uniqueDestPath(dst string) string {
	if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
		return dst
	}
	dir := filepath.Dir(dst)
	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(filepath.Base(dst), ext)
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
	}
	return dst
}

// RunArchiveRule 执行指定目录归档规则（dryRun=true 时仅预览不移动）。
func (s *Server) RunArchiveRule(id string, dryRun bool) (ArchiveOperation, error) {
	return s.runArchiveRuleInternal(id, dryRun, 0)
}

func (s *Server) runArchiveRuleInternal(id string, dryRun bool, minAge time.Duration) (ArchiveOperation, error) {
	s.autoMu.Lock()
	s.loadAutomationLocked()
	var rule *ArchiveRule
	for i := range s.archiveRules {
		if s.archiveRules[i].ID == id {
			cp := s.archiveRules[i]
			rule = &cp
			break
		}
	}
	s.autoMu.Unlock()
	if rule == nil {
		return ArchiveOperation{}, fmt.Errorf("未找到归档规则: %s", id)
	}
	safeDir, err := tools.ValidateSafeDirectoryOp(rule.SourceDir)
	if err != nil {
		return ArchiveOperation{}, err
	}
	rule.SourceDir = safeDir
	if _, err := os.Stat(rule.SourceDir); err != nil {
		return ArchiveOperation{}, fmt.Errorf("目录不存在: %s", rule.SourceDir)
	}

	cats := rule.Categories
	if len(cats) == 0 {
		cats = DefaultArchiveCategories()
	}

	entries, err := os.ReadDir(rule.SourceDir)
	if err != nil {
		return ArchiveOperation{}, err
	}
	moves := make([]ArchiveMove, 0)
	now := time.Now()

	for _, ent := range entries {
		if ent.IsDir() || isTempDownloadFile(ent.Name()) {
			continue
		}
		if minAge > 0 {
			if info, err := ent.Info(); err == nil && now.Sub(info.ModTime()) < minAge {
				continue
			}
		}
		ext := strings.ToLower(filepath.Ext(ent.Name()))
		folder, ok := cats[ext]
		if !ok || strings.TrimSpace(folder) == "" {
			continue
		}
		src := filepath.Join(rule.SourceDir, ent.Name())
		dstDir := filepath.Join(rule.SourceDir, folder)
		dst := uniqueDestPath(filepath.Join(dstDir, ent.Name()))
		if !dryRun {
			if err := os.MkdirAll(dstDir, 0o755); err != nil {
				continue
			}
			if err := os.Rename(src, dst); err != nil {
				continue
			}
		}
		moves = append(moves, ArchiveMove{From: src, To: dst})
	}

	op := ArchiveOperation{
		ID:       newPersonalID("archop"),
		RuleID:   rule.ID,
		RuleName: rule.Name,
		DryRun:   dryRun,
		Moves:    moves,
		At:       now.Format("2006-01-02 15:04:05"),
	}

	if !dryRun && len(moves) > 0 {
		s.autoMu.Lock()
		s.archiveHistory = append([]ArchiveOperation{op}, s.archiveHistory...)
		if len(s.archiveHistory) > 30 {
			s.archiveHistory = s.archiveHistory[:30]
		}
		for i := range s.archiveRules {
			if s.archiveRules[i].ID == rule.ID {
				s.archiveRules[i].LastRunAt = op.At
				break
			}
		}
		s.saveArchiveRulesLocked()
		s.saveArchiveHistoryLocked()
		s.autoMu.Unlock()

		s.emitWailsEvent("desktop:archive_event", map[string]any{
			"op_id":       op.ID,
			"rule_name":   op.RuleName,
			"moved_count": len(op.Moves),
			"summary":     fmt.Sprintf("已自动归档 %d 个文件", len(op.Moves)),
			"can_undo":    true,
		})
		s.callHost("notify.send", map[string]any{
			"title": "Flintway 自动归档完成",
			"body":  fmt.Sprintf("规则「%s」已整理 %d 个文件，可随时在自动管家中撤回", op.RuleName, len(op.Moves)),
		})
		s.SetPetStateIfIdle("celebrating", fmt.Sprintf("帮你整理了 %d 个文件！", len(op.Moves)))
	}
	return op, nil
}

// UndoArchiveOperation 撤回一次归档操作，把文件全部移回原位置。
func (s *Server) UndoArchiveOperation(opID string) (int, error) {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	s.loadAutomationLocked()

	for i := range s.archiveHistory {
		op := &s.archiveHistory[i]
		if op.ID != opID {
			continue
		}
		if op.Undone {
			return 0, errors.New("该操作已撤回")
		}
		restored := 0
		for j := len(op.Moves) - 1; j >= 0; j-- {
			mv := op.Moves[j]
			if _, err := os.Stat(mv.To); err == nil {
				_ = os.MkdirAll(filepath.Dir(mv.From), 0o755)
				if os.Rename(mv.To, mv.From) == nil {
					restored++
				}
			}
		}
		op.Undone = true
		s.saveArchiveHistoryLocked()
		return restored, nil
	}
	return 0, fmt.Errorf("未找到归档记录: %s", opID)
}

func (s *Server) handleClipboardGet(w http.ResponseWriter, r *http.Request) {
	s.autoMu.Lock()
	s.loadAutomationLocked()
	hist := append([]ClipboardEntry(nil), s.clipHistory...)
	enabled := s.clipEnabled
	s.autoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": enabled,
		"history": hist,
	})
}

func (s *Server) handleClipboardToggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	_ = readJSONBody(r, &req)
	s.autoMu.Lock()
	s.loadAutomationLocked()
	if req.Enabled != nil {
		s.clipEnabled = *req.Enabled
	} else {
		s.clipEnabled = !s.clipEnabled
	}
	s.saveArchiveRulesLocked()
	on := s.clipEnabled
	s.autoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": on})
}

func (s *Server) handleArchiveRulesList(w http.ResponseWriter, r *http.Request) {
	s.autoMu.Lock()
	s.loadAutomationLocked()
	rules := append([]ArchiveRule(nil), s.archiveRules...)
	history := append([]ArchiveOperation(nil), s.archiveHistory...)
	s.autoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"rules":   rules,
		"history": history,
	})
}

func (s *Server) handleArchiveRuleUpsert(w http.ResponseWriter, r *http.Request) {
	var rule ArchiveRule
	if err := readJSONBody(r, &rule); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rule.Name = strings.TrimSpace(rule.Name)
	rule.SourceDir = strings.TrimSpace(rule.SourceDir)
	if rule.Name == "" || rule.SourceDir == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "规则名称与源目录不能为空"})
		return
	}
	if strings.HasPrefix(rule.SourceDir, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			rule.SourceDir = filepath.Join(home, strings.TrimPrefix(rule.SourceDir, "~"))
		}
	}
	safeDir, err := tools.ValidateSafeDirectoryOp(rule.SourceDir)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rule.SourceDir = safeDir
	if rule.ID == "" {
		rule.ID = newPersonalID("arch")
	}
	if len(rule.Categories) == 0 {
		rule.Categories = DefaultArchiveCategories()
	}

	s.autoMu.Lock()
	s.loadAutomationLocked()
	replaced := false
	for i := range s.archiveRules {
		if s.archiveRules[i].ID == rule.ID {
			s.archiveRules[i] = rule
			replaced = true
			break
		}
	}
	if !replaced {
		s.archiveRules = append([]ArchiveRule{rule}, s.archiveRules...)
	}
	s.saveArchiveRulesLocked()
	s.autoMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rule": rule})
}

func (s *Server) handleArchiveRuleDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	s.autoMu.Lock()
	s.loadAutomationLocked()
	next := make([]ArchiveRule, 0, len(s.archiveRules))
	found := false
	for _, item := range s.archiveRules {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	s.archiveRules = next
	if found {
		s.saveArchiveRulesLocked()
	}
	s.autoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": found, "id": id})
}

func (s *Server) handleArchiveRuleRun(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	_ = readJSONBody(r, &req)
	op, err := s.RunArchiveRule(id, req.DryRun)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sort.Slice(op.Moves, func(i, j int) bool { return op.Moves[i].From < op.Moves[j].From })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "operation": op})
}

func (s *Server) handleArchiveUndo(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	restored, err := s.UndoArchiveOperation(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restored": restored})
}
