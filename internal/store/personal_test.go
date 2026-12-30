package store

import (
	"path/filepath"
	"testing"
)

func openPersonalTestDB(t *testing.T) *AssistantDB {
	t.Helper()
	db, err := OpenAssistantDB(filepath.Join(t.TempDir(), "assistant.db"))
	if err != nil {
		t.Fatalf("OpenAssistantDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPersonalMigrationOnceAndDedup(t *testing.T) {
	db := openPersonalTestDB(t)
	if v, err := db.PersonalSchemaVersion(); err != nil || v != 0 {
		t.Fatalf("初始版本应为 0，实际 %d err=%v", v, err)
	}
	profile := &PersonalProfile{Nickname: "阿哲", Language: "zh-CN"}
	memories := []PersonalMemory{
		{ID: "mem_1", Category: "偏好", Content: "回复先给结论", Source: "manual", UpdatedAt: "2026-12-30 10:00"},
		{ID: "mem_2", Category: "偏好", Content: " 回复先给结论 ", Source: "auto", UpdatedAt: "2026-12-30 10:01"},
		{ID: "mem_3", Category: "工作", Content: "常用目录在 repos", Tags: []string{"dir"}, Source: "manual", UpdatedAt: "2026-12-30 10:02"},
	}
	todos := []PersonalTodo{
		{ID: "td_1", Title: "周报", Priority: "high", Status: "pending", CreatedAt: "2026-12-30 09:00", UpdatedAt: "2026-12-30 09:00"},
		{ID: "td_1", Title: "重复 id", Priority: "low", Status: "pending"},
	}
	if err := db.MigratePersonalLegacy(profile, memories, todos); err != nil {
		t.Fatalf("MigratePersonalLegacy: %v", err)
	}
	if v, _ := db.PersonalSchemaVersion(); v != PersonalSchemaVersionV1 {
		t.Fatalf("迁移后版本应为 %d，实际 %d", PersonalSchemaVersionV1, v)
	}
	gotProfile, gotMemories, gotTodos, err := db.LoadPersonal()
	if err != nil {
		t.Fatalf("LoadPersonal: %v", err)
	}
	if gotProfile == nil || gotProfile.Nickname != "阿哲" {
		t.Fatalf("画像迁移错误: %+v", gotProfile)
	}
	if len(gotMemories) != 2 || gotMemories[0].ID != "mem_1" || gotMemories[1].ID != "mem_3" {
		t.Fatalf("记忆应按内容去重并保序，实际 %+v", gotMemories)
	}
	if len(gotTodos) != 1 || gotTodos[0].Title != "周报" {
		t.Fatalf("待办应按 id 去重，实际 %+v", gotTodos)
	}

	// 一次性语义：再次迁移（哪怕旧 JSON 已变化）为空操作。
	if err := db.MigratePersonalLegacy(&PersonalProfile{Nickname: "别人"},
		[]PersonalMemory{{ID: "mem_9", Content: "新内容"}}, nil); err != nil {
		t.Fatalf("重复迁移: %v", err)
	}
	gotProfile, gotMemories, _, _ = db.LoadPersonal()
	if gotProfile.Nickname != "阿哲" || len(gotMemories) != 2 {
		t.Fatalf("重复迁移不应覆盖/新增，实际 profile=%+v memories=%+v", gotProfile, gotMemories)
	}
}

func TestPersonalMigrationRollsBackOnFailure(t *testing.T) {
	db := openPersonalTestDB(t)
	// 用触发器强制待办插入失败，验证整事务回滚且不记版本。
	if _, err := db.db.Exec(`CREATE TRIGGER fail_todo_insert BEFORE INSERT ON personal_todos
		BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	err := db.MigratePersonalLegacy(&PersonalProfile{Nickname: "阿哲"},
		[]PersonalMemory{{ID: "mem_1", Content: "记忆一"}},
		[]PersonalTodo{{ID: "td_1", Title: "待办一"}})
	if err == nil {
		t.Fatal("迁移应失败")
	}
	if v, _ := db.PersonalSchemaVersion(); v != 0 {
		t.Fatalf("迁移失败不应记版本，实际 %d", v)
	}
	profile, memories, todos, err := db.LoadPersonal()
	if err != nil {
		t.Fatalf("LoadPersonal: %v", err)
	}
	if profile != nil || len(memories) != 0 || len(todos) != 0 {
		t.Fatalf("迁移失败应整体回滚，实际 profile=%+v memories=%+v todos=%+v", profile, memories, todos)
	}
	if _, err := db.db.Exec(`DROP TRIGGER fail_todo_insert`); err != nil {
		t.Fatal(err)
	}
	if err := db.MigratePersonalLegacy(&PersonalProfile{Nickname: "阿哲"},
		[]PersonalMemory{{ID: "mem_1", Content: "记忆一"}},
		[]PersonalTodo{{ID: "td_1", Title: "待办一"}}); err != nil {
		t.Fatalf("修复后重试迁移: %v", err)
	}
	if v, _ := db.PersonalSchemaVersion(); v != PersonalSchemaVersionV1 {
		t.Fatalf("重试后版本应为 %d，实际 %d", PersonalSchemaVersionV1, v)
	}
}

func TestPersonalCRUDOrderAndUnifiedDedup(t *testing.T) {
	db := openPersonalTestDB(t)
	if err := db.SavePersonalProfile(PersonalProfile{Nickname: "阿哲"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePersonalProfile(PersonalProfile{Nickname: "小哲", Language: "zh-CN"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []PersonalMemory{
		{ID: "mem_1", Category: "偏好", Content: "第一条", Source: "manual"},
		{ID: "mem_2", Category: "偏好", Content: "第二条", Source: "manual"},
	} {
		if err := db.UpsertPersonalMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	// 更新已有行保持排序位置（mem_2 在前）。
	if err := db.UpsertPersonalMemory(PersonalMemory{ID: "mem_1", Category: "事实", Content: "第一条改", Source: "manual"}); err != nil {
		t.Fatal(err)
	}
	profile, memories, _, err := db.LoadPersonal()
	if err != nil {
		t.Fatal(err)
	}
	if profile.Nickname != "小哲" || len(memories) != 2 || memories[0].ID != "mem_2" || memories[1].Content != "第一条改" {
		t.Fatalf("CRUD/排序错误: profile=%+v memories=%+v", profile, memories)
	}
	// content_norm 唯一：另一 id 写相同内容必须报错，不静默重复。
	if err := db.UpsertPersonalMemory(PersonalMemory{ID: "mem_3", Content: " 第二条 "}); err == nil {
		t.Fatal("相同规范化内容应被唯一索引拒绝")
	}

	// 统一去重：已沉淀记忆与待审核候选都命中。
	if known, _ := db.MemoryContentKnown("第二条"); !known {
		t.Fatal("已沉淀记忆应命中统一去重")
	}
	if err := db.AddMemoryCandidate(MemoryCandidate{ID: "mc_1", Category: "偏好", Content: "候选内容", SessionID: "src:chat", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	if known, _ := db.MemoryContentKnown("候选内容"); !known {
		t.Fatal("待审核候选应命中统一去重")
	}
	// 候选入队也不应与已沉淀记忆重复。
	if err := db.AddMemoryCandidate(MemoryCandidate{ID: "mc_2", Category: "偏好", Content: "第二条", SessionID: "src:chat", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	cands, _ := db.ListMemoryCandidates("pending", 10)
	if len(cands) != 1 {
		t.Fatalf("与已沉淀记忆重复的候选不应入队，实际 %+v", cands)
	}

	if err := db.UpsertPersonalTodo(PersonalTodo{ID: "td_1", Title: "待办", Status: "pending", Priority: "normal"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.DeletePersonalTodo("td_1"); err != nil || !ok {
		t.Fatalf("DeletePersonalTodo: ok=%v err=%v", ok, err)
	}
	if ok, err := db.DeletePersonalMemory("mem_2"); err != nil || !ok {
		t.Fatalf("DeletePersonalMemory: ok=%v err=%v", ok, err)
	}
	var todos []PersonalTodo
	_, memories, todos, _ = db.LoadPersonal()
	if len(memories) != 1 || len(todos) != 0 {
		t.Fatalf("删除后错误: memories=%+v todos=%+v", memories, todos)
	}
}
