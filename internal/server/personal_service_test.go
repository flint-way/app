package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flint-way/app/internal/store"
)

func writeLegacyPersonalJSON(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"profile.json":  `{"nickname":"阿哲","reply_style":"先结论"}`,
		"memories.json": `{"memories":[{"id":"mem_old","category":"偏好","content":"回复先给结论","source":"manual","weight":1,"updated_at":"2026-12-29 10:00"}]}`,
		"todos.json":    `{"todos":[{"id":"td_old","title":"交周报","priority":"high","status":"pending","created_at":"2026-12-29 09:00","updated_at":"2026-12-29 09:00"}]}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPersonalJSONMigrationToSQLiteAndJSONReadOnly(t *testing.T) {
	dir := t.TempDir()
	writeLegacyPersonalJSON(t, dir)
	before := map[string]string{}
	for _, name := range []string{"profile.json", "memories.json", "todos.json"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = string(raw)
	}

	srv := &Server{personalDir: dir}
	profile, memories, todos := srv.personal().snapshot()
	if profile.Nickname != "阿哲" || profile.Language != "zh-CN" {
		t.Fatalf("画像迁移/默认值错误: %+v", profile)
	}
	if len(memories) != 1 || memories[0].ID != "mem_old" || len(todos) != 1 || todos[0].ID != "td_old" {
		t.Fatalf("记忆/待办迁移错误: memories=%+v todos=%+v", memories, todos)
	}
	if srv.assistantDB == nil {
		t.Fatal("应已打开 assistant.db")
	}
	if v, err := srv.assistantDB.PersonalSchemaVersion(); err != nil || v != store.PersonalSchemaVersionV1 {
		t.Fatalf("schema_version 应为 %d，实际 %d err=%v", store.PersonalSchemaVersionV1, v, err)
	}

	// 迁移后新写入只进 DB，旧 JSON 保留只读、内容不变。
	if _, err := srv.personal().addMemory("工作", "新记忆进 DB", nil, "manual", ""); err != nil {
		t.Fatalf("addMemory: %v", err)
	}
	if _, err := srv.personal().updateProfile(PersonalProfile{Nickname: "小哲", Language: "zh-CN"}); err != nil {
		t.Fatalf("updateProfile: %v", err)
	}
	for name, content := range before {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != content {
			t.Fatalf("%s 迁移后不应再被写入", name)
		}
	}

	// 新实例以 DB 为准：改掉旧 JSON 也不影响读回。
	if err := os.WriteFile(filepath.Join(dir, "memories.json"),
		[]byte(`{"memories":[{"id":"mem_fake","content":"不该出现","source":"manual"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv2 := &Server{personalDir: dir}
	profile, memories, _ = srv2.personal().snapshot()
	if profile.Nickname != "小哲" || len(memories) != 2 || memories[0].Content != "新记忆进 DB" {
		t.Fatalf("应以 DB 为准读回: profile=%+v memories=%+v", profile, memories)
	}
}

func TestPersonalCorruptJSONFallbackThenMigrationRetry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "profile.json"), []byte(`{"nickname":"阿哲"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "memories.json"), []byte(`{"memories":[{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &Server{personalDir: dir}
	profile, memories, _ := srv.personal().snapshot()
	if profile.Nickname != "阿哲" || len(memories) != 0 {
		t.Fatalf("损坏回退视图错误: profile=%+v memories=%+v", profile, memories)
	}
	if !srv.personalMigrationPending {
		t.Fatal("旧 JSON 损坏时迁移应 pending，不应定版")
	}
	if v, _ := srv.assistantDB.PersonalSchemaVersion(); v != 0 {
		t.Fatalf("损坏未修复前不应记 schema_version，实际 %d", v)
	}
	// 回退期保存进 DB（不写 JSON），明确成功。
	if _, err := srv.personal().addMemory("偏好", "回退期新记忆", nil, "manual", ""); err != nil {
		t.Fatalf("回退期 addMemory: %v", err)
	}
	// 用户修复 memories.json 后，下一次保存触发迁移合并。
	if err := os.WriteFile(filepath.Join(dir, "memories.json"),
		[]byte(`{"memories":[{"id":"mem_old","category":"偏好","content":"旧记忆","source":"manual","weight":1,"updated_at":"2026-12-29 10:00"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.personal().addMemory("工作", "修复后新记忆", nil, "manual", ""); err != nil {
		t.Fatalf("修复后 addMemory: %v", err)
	}
	if srv.personalMigrationPending {
		t.Fatal("修复后迁移应完成")
	}
	if v, _ := srv.assistantDB.PersonalSchemaVersion(); v != store.PersonalSchemaVersionV1 {
		t.Fatalf("修复后 schema_version 应为 %d，实际 %d", store.PersonalSchemaVersionV1, v)
	}
	_, memories, _ = srv.personal().snapshot()
	contents := map[string]bool{}
	for _, m := range memories {
		contents[m.Content] = true
	}
	for _, want := range []string{"回退期新记忆", "旧记忆", "修复后新记忆"} {
		if !contents[want] {
			t.Fatalf("迁移合并应保留 %q，实际 %+v", want, memories)
		}
	}
}

// failingPersonalRepo 保存一律失败，验证 500 + 缓存回滚语义。
type failingPersonalRepo struct{ store.PersonalRepository }

func (failingPersonalRepo) PersonalSchemaVersion() (int, error) {
	return store.PersonalSchemaVersionV1, nil
}
func (failingPersonalRepo) LoadPersonal() (*store.PersonalProfile, []store.PersonalMemory, []store.PersonalTodo, error) {
	return nil, []store.PersonalMemory{}, []store.PersonalTodo{}, nil
}
func (failingPersonalRepo) SavePersonalProfile(store.PersonalProfile) error {
	return errors.New("disk full")
}
func (failingPersonalRepo) UpsertPersonalMemory(store.PersonalMemory) error {
	return errors.New("disk full")
}
func (failingPersonalRepo) DeletePersonalMemory(string) (bool, error) {
	return false, errors.New("disk full")
}
func (failingPersonalRepo) UpsertPersonalTodo(store.PersonalTodo) error {
	return errors.New("disk full")
}
func (failingPersonalRepo) DeletePersonalTodo(string) (bool, error) {
	return false, errors.New("disk full")
}

func TestPersonalSaveFailureReturns500AndRollsBack(t *testing.T) {
	srv := &Server{personalDir: t.TempDir(), personalRepo: failingPersonalRepo{}}

	rec := httptest.NewRecorder()
	srv.handlePersonalMemoriesAdd(rec, httptest.NewRequest(http.MethodPost, "/api/personal/memories",
		strings.NewReader(`{"category":"偏好","content":"存不进去"}`)))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "保存记忆失败") {
		t.Fatalf("保存失败应回 500，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if _, memories, _ := srv.personal().snapshot(); len(memories) != 0 {
		t.Fatalf("保存失败缓存应回滚为空，实际 %+v", memories)
	}

	rec = httptest.NewRecorder()
	srv.handlePersonalProfilePut(rec, httptest.NewRequest(http.MethodPut, "/api/personal/profile",
		strings.NewReader(`{"nickname":"阿哲"}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("画像保存失败应回 500，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := srv.personal().profile().Nickname; got != "" {
		t.Fatalf("画像保存失败缓存应保持旧值，实际 %q", got)
	}

	rec = httptest.NewRecorder()
	srv.handlePersonalTodosCreate(rec, httptest.NewRequest(http.MethodPost, "/api/personal/todos",
		strings.NewReader(`{"title":"存不进去"}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("待办保存失败应回 500，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if _, _, todos := srv.personal().snapshot(); len(todos) != 0 {
		t.Fatalf("待办保存失败缓存应回滚为空，实际 %+v", todos)
	}
}

func TestPersonalTodoToggleFailureRollsBack(t *testing.T) {
	srv := &Server{personalDir: t.TempDir()}
	todo, err := srv.personal().createTodo("先建好", "", "", "", "", nil)
	if err != nil {
		t.Fatalf("createTodo: %v", err)
	}
	srv.personalRepo = failingPersonalRepo{}
	if _, err := srv.personal().toggleTodo(todo.ID); err == nil {
		t.Fatal("保存失败 toggle 应报错")
	}
	_, _, todos := srv.personal().snapshot()
	if len(todos) != 1 || todos[0].Status != "pending" {
		t.Fatalf("toggle 失败缓存应保持 pending，实际 %+v", todos)
	}
}

func TestPersonalMemoryUnifiedDedup(t *testing.T) {
	srv := &Server{personalDir: t.TempDir()}
	first, err := srv.personal().addMemory("偏好", "Reply  First", nil, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := srv.personal().addMemory("偏好", " reply first ", nil, "auto", "")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID {
		t.Fatalf("重复内容应返回已有条目: first=%+v again=%+v", first, again)
	}
	if _, memories, _ := srv.personal().snapshot(); len(memories) != 1 {
		t.Fatalf("重复内容不应新增，实际 %+v", memories)
	}
	// 已沉淀记忆不再进候选队列；候选本身也去重。
	if srv.addMemoryCandidate("偏好", "reply first", "chat") {
		t.Fatal("与已沉淀记忆重复的候选不应入队")
	}
	if !srv.addMemoryCandidate("偏好", "候选一条", "chat") {
		t.Fatal("新候选应入队")
	}
	if srv.addMemoryCandidate("偏好", "候选一条", "perception") {
		t.Fatal("重复候选不应再入队")
	}
	// 纠正成与另一条相同内容明确冲突，不静默合并。
	other, err := srv.personal().addMemory("工作", "另一条", nil, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.personal().updateMemory(other.ID, "", "reply first", nil); !errors.Is(err, ErrDuplicateMemory) {
		t.Fatalf("纠正为重复内容应返回 ErrDuplicateMemory，实际 %v", err)
	}
}

func TestMemoryCandidateAcceptFailureKeepsPending(t *testing.T) {
	srv := &Server{personalDir: t.TempDir()}
	srv.personal().snapshot() // 打开 DB 并完成迁移判定
	if srv.assistantDB == nil {
		t.Fatal("assistantDB 应已打开")
	}
	cand := store.MemoryCandidate{ID: "mc_test", Category: "偏好", Content: "候选待采纳", SessionID: "src:chat", Status: "pending"}
	if err := srv.assistantDB.AddMemoryCandidate(cand); err != nil {
		t.Fatal(err)
	}
	srv.personalRepo = failingPersonalRepo{}
	rec := httptest.NewRecorder()
	srv.handleMemoryCandidateResolve(rec, httptest.NewRequest(http.MethodPost, "/api/proactive/memory-candidates/resolve",
		strings.NewReader(`{"id":"mc_test","action":"accept"}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("采纳落库失败应回 500，实际 %d: %s", rec.Code, rec.Body.String())
	}
	got, err := srv.assistantDB.GetMemoryCandidate("mc_test")
	if err != nil || got.Status != "pending" {
		t.Fatalf("采纳失败候选应保持 pending 可重试，实际 %+v err=%v", got, err)
	}
	// 恢复后重试采纳成功且只落一条记忆。
	srv.personalRepo = nil
	rec = httptest.NewRecorder()
	srv.handleMemoryCandidateResolve(rec, httptest.NewRequest(http.MethodPost, "/api/proactive/memory-candidates/resolve",
		strings.NewReader(`{"id":"mc_test","action":"accept"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("重试采纳应成功，实际 %d: %s", rec.Code, rec.Body.String())
	}
	_, memories, _ := srv.personal().snapshot()
	if len(memories) != 1 || memories[0].Content != "候选待采纳" || memories[0].SourceDetail != "chat" {
		t.Fatalf("采纳后记忆错误: %+v", memories)
	}
}
