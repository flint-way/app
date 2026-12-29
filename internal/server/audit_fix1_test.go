package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

// P0-1 回归：personal_memory 工具在 run 内执行 add/delete 不得自死锁
// （旧实现持 personalMu 调 SetSystemPrompt 抢 core runMu 成环）；
// run 进行中改画像同步 prompt 也不得阻塞，run 结束后 pending 生效。
func TestPersonalMemoryToolInsideRunNoDeadlock(t *testing.T) {
	var srv *Server
	var round atomic.Int32
	memIDRe := regexp.MustCompile(`mem_[0-9a-f]+`)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := round.Add(1)
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			// run 进行中（core runMu 已持有）改画像并同步 prompt：
			// 旧实现在此与随后执行的工具形成锁环挂死。
			srv.personalMu.Lock()
			srv.profile.Nickname = "阿哲"
			srv.personalMu.Unlock()
			srv.syncPersonalPrompt()
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_add\",\"type\":\"function\",\"function\":{\"name\":\"manage_personal_memory\",\"arguments\":\"{\\\"action\\\":\\\"add\\\",\\\"category\\\":\\\"偏好\\\",\\\"content\\\":\\\"回复先给结论\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		case 2:
			id := memIDRe.FindString(string(raw))
			if id == "" {
				t.Errorf("add tool result missing memory id: %s", raw)
			}
			args := `{"action":"delete","id":"` + id + `"}`
			esc, _ := json.Marshal(args)
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_del\",\"type\":\"function\",\"function\":{\"name\":\"manage_personal_memory\",\"arguments\":"+string(esc)+"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		default:
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"好的\"},\"finish_reason\":\"stop\"}]}\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.BaseUrl = upstream.URL
	ag.ApiKey = "sk-test"
	ag.WorkDir = t.TempDir()
	ag.DisableTrace = true
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.SetPermissionMode(agent2.PermissionAuto)
	srv = New(ag, "desktop")
	srv.personalDir = t.TempDir()
	t.Cleanup(srv.Close)
	srv.syncPersonalPrompt() // 建立已请求 prompt 基线

	done := make(chan error, 1)
	go func() {
		_, err := srv.runAgent(context.Background(), "记住：回复先给结论，然后删掉它",
			func() (string, error) { return ag.Run(context.Background(), "记住：回复先给结论，然后删掉它") })
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("deadlock: personal_memory tool inside run did not finish in 15s")
	}

	srv.personalMu.Lock()
	left := len(srv.memories)
	srv.personalMu.Unlock()
	if left != 0 {
		t.Fatalf("expected memory added then deleted, %d left", left)
	}
	// run 中积压的画像 prompt 在 run 结束后已应用。
	if !strings.Contains(ag.SystemPrompt, "阿哲") {
		t.Fatalf("pending prompt not applied after run: %s", ag.SystemPrompt)
	}
	for _, m := range ag.Messages {
		if strings.HasPrefix(m.Message, perceptionTailMarker) {
			t.Fatal("tail note persisted into history")
		}
	}
}

// P0-2 回归：并发 runAgent（尾注注入/移除）与 prompt 同步不竞态、
// 不死锁（配合 -race 运行）。
func TestRunAgentConcurrentPromptSyncRace(t *testing.T) {
	srv := newMCPPersonalTestServer(t)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_, _ = srv.runAgent(context.Background(), "hi", func() (string, error) {
					srv.agent.Messages = append(srv.agent.Messages,
						agent2.Message{Role: "user", Message: "hi"},
						agent2.Message{Role: "assistant", Message: "ok"})
					return "ok", nil
				})
			}
		}()
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				srv.personalMu.Lock()
				srv.profile.Nickname = []string{"阿哲", "小哲"}[(n+j)%2]
				srv.personalMu.Unlock()
				srv.syncPersonalPrompt()
			}
		}(i)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("deadlock in concurrent runAgent/prompt sync")
	}
	for _, m := range srv.agent.Messages {
		if strings.HasPrefix(m.Message, perceptionTailMarker) {
			t.Fatal("tail note persisted into history")
		}
	}
}

// P0-3 回归：MCP 列表/回传脱敏（has_token/env_keys，无明文），
// 编辑时 token/env 空值保留旧值。
func TestMCPServerSecretsRedactedAndRetainedOnEdit(t *testing.T) {
	srv := newMCPPersonalTestServer(t)
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/servers",
		bytes.NewBufferString(`{"id":"svc1","name":"Svc","transport":"http","url":"https://example.com/mcp","token":"tok-secret-123","env":{"API_KEY":"env-secret-456","REGION":"cn"}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert = %d: %s", rec.Code, rec.Body.String())
	}
	for _, leak := range []string{"tok-secret-123", "env-secret-456"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("upsert response leaked secret %q: %s", leak, rec.Body.String())
		}
	}
	var upsert struct {
		Server MCPServerStatus `json:"server"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &upsert); err != nil {
		t.Fatal(err)
	}
	if !upsert.Server.HasToken || len(upsert.Server.EnvKeys) != 2 {
		t.Fatalf("expected has_token + env_keys, got %+v", upsert.Server)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil))
	body := rec.Body.String()
	for _, leak := range []string{"tok-secret-123", "env-secret-456", `"token"`, `"env":`} {
		if strings.Contains(body, leak) {
			t.Fatalf("list response leaked %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, `"has_token":true`) || !strings.Contains(body, `"API_KEY"`) {
		t.Fatalf("list missing has_token/env_keys: %s", body)
	}

	// 编辑：token 空、env 值空 -> 保留旧凭据；改名生效。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/servers",
		bytes.NewBufferString(`{"id":"svc1","name":"Svc2","transport":"http","url":"https://example.com/mcp","token":"","env":{"API_KEY":"","REGION":"us"}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", rec.Code, rec.Body.String())
	}
	srv.mcpMu.Lock()
	sp := srv.mcpSpecs["svc1"]
	srv.mcpMu.Unlock()
	if sp.Token != "tok-secret-123" || sp.Env["API_KEY"] != "env-secret-456" || sp.Env["REGION"] != "us" || sp.Name != "Svc2" {
		t.Fatalf("edit did not retain secrets: %+v", sp)
	}

	// 编辑：env 整体缺席 -> 保留旧 env。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/servers",
		bytes.NewBufferString(`{"id":"svc1","name":"Svc2","transport":"http","url":"https://example.com/mcp"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit2 = %d: %s", rec.Code, rec.Body.String())
	}
	srv.mcpMu.Lock()
	sp = srv.mcpSpecs["svc1"]
	srv.mcpMu.Unlock()
	if sp.Token != "tok-secret-123" || sp.Env["API_KEY"] != "env-secret-456" {
		t.Fatalf("absent env/token wiped secrets: %+v", sp)
	}
}
