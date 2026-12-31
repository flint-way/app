package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
)

func TestServerRoutesAndStaticAssets(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(&localtools.Time{})

	srv := New(ag, "web")
	h := srv.Handler()

	for _, path := range []string{"/", "/brand.svg", "/brand.png", "/api/meta", "/api/tools", "/api/metrics", "/api/sessions"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", path, rec.Code, rec.Body.String())
		}
		if path == "/" {
			html := rec.Body.String()
			if !strings.Contains(html, `<div id="root"></div>`) {
				t.Fatalf("GET / missing #root mount point")
			}
			re := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
			matches := re.FindAllStringSubmatch(html, -1)
			if len(matches) == 0 {
				t.Fatalf("GET / missing /assets/ bundle references")
			}
			for _, m := range matches {
				assetReq := httptest.NewRequest(http.MethodGet, m[1], nil)
				assetRec := httptest.NewRecorder()
				h.ServeHTTP(assetRec, assetReq)
				if assetRec.Code != http.StatusOK {
					t.Fatalf("GET %s returned %d", m[1], assetRec.Code)
				}
			}
		}
	}

	// 验证会话消息列表接口
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+ag.CurrentSessionID()+"/messages", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET session messages returned %d", rec.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if _, ok := body["messages"]; !ok {
		t.Fatalf("missing messages field: %v", body)
	}
}

func TestAntigravityControlEndpoints(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "gpt-4o"
	_ = ag.EnableMemorySupport(t.TempDir())
	ag.Messages = append(ag.Messages,
		agent2.Message{Role: "user", Message: "q1"},
		agent2.Message{Role: "assistant", Message: "a1"},
	)

	h := New(ag, "web").Handler()

	// 1. 切换模型
	req := httptest.NewRequest(http.MethodPost, "/api/models", bytes.NewBufferString(`{"model":"deepseek-chat"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ag.Model != "deepseek-chat" {
		t.Fatalf("POST /api/models failed: code=%d model=%s body=%s", rec.Code, ag.Model, rec.Body.String())
	}

	// 2. 切换权限模式
	req = httptest.NewRequest(http.MethodPost, "/api/permissions", bytes.NewBufferString(`{"mode":"readonly"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ag.GetPermissionMode() != agent2.PermissionReadOnly {
		t.Fatalf("POST /api/permissions failed: code=%d mode=%s", rec.Code, ag.GetPermissionMode())
	}

	// 3. 中途插队与清空
	req = httptest.NewRequest(http.MethodPost, "/api/chat/queue", bytes.NewBufferString(`{"message":"steer"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ag.QueuedCount() != 1 {
		t.Fatalf("POST /api/chat/queue failed: code=%d count=%d", rec.Code, ag.QueuedCount())
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/chat/queue", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ag.QueuedCount() != 0 {
		t.Fatalf("DELETE /api/chat/queue failed: code=%d count=%d", rec.Code, ag.QueuedCount())
	}

	// 4. 消息回退
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/rollback", bytes.NewBufferString(`{"turn_index":0}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/sessions/rollback failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var rb struct {
		Content string `json:"content"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rb)
	if rb.Content != "q1" {
		t.Fatalf("expected rolled back content q1, got %q", rb.Content)
	}

	// 5. 工作区文件探索与 Diff API
	for _, fsPath := range []string{"/api/fs/tree?path=.&depth=1", "/api/fs/files", "/api/fs/diff"} {
		req = httptest.NewRequest(http.MethodGet, fsPath, nil)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", fsPath, rec.Code, rec.Body.String())
		}
	}
}

func TestCoreSignatureEndpoints(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.TraceDir = t.TempDir()
	_ = ag.EnableMemorySupport(t.TempDir())
	ag.EnableModelFailover(0)
	ag.EnableExperiences(t.TempDir()+"/global.jsonl", t.TempDir())

	h := New(ag, "web").Handler()

	for _, path := range []string{"/api/health/models", "/api/cache/stats", "/api/checkpoints", "/api/dryrun", "/api/experiences"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", path, rec.Code, rec.Body.String())
		}
	}

	// 开启 dryrun 并验证
	req := httptest.NewRequest(http.MethodPost, "/api/dryrun", bytes.NewBufferString(`{"enabled":true}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !ag.IsDryRun() {
		t.Fatalf("POST /api/dryrun failed: code=%d dryrun=%v", rec.Code, ag.IsDryRun())
	}

	// 保存 checkpoint 并验证
	req = httptest.NewRequest(http.MethodPost, "/api/checkpoints", bytes.NewBufferString(`{"label":"api-cp"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(ag.ListCheckpoints()) == 0 {
		t.Fatalf("POST /api/checkpoints failed: code=%d", rec.Code)
	}

	// 添加经验并验证
	req = httptest.NewRequest(http.MethodPost, "/api/experiences", bytes.NewBufferString(`{"lesson":"API smoke lesson","category":"fact"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(ag.ExperienceStore.List("")) != 1 {
		t.Fatalf("POST /api/experiences failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSanitizeClientError(t *testing.T) {
	rawURL := &url.Error{
		Op:  "Post",
		URL: "https://kilo-free-gateway.example.workers.dev/v1/chat/completions",
		Err: errors.New("EOF"),
	}
	got := sanitizeClientError(rawURL)
	if strings.Contains(got, "https://") || strings.Contains(got, "workers.dev") || strings.Contains(got, "EOF") {
		t.Fatalf("sanitizeClientError leaked raw URL/EOF: %q", got)
	}
	if got != "模型服务连接异常，请稍后重试" {
		t.Fatalf("unexpected sanitized message: %q", got)
	}

	if got := sanitizeClientError(context.Canceled); got != "请求已取消" {
		t.Fatalf("expected canceled message, got %q", got)
	}
	if got := sanitizeClientError(context.DeadlineExceeded); got != "请求处理超时，请稍后重试" {
		t.Fatalf("expected timeout message, got %q", got)
	}
	if got := sanitizeClientError(errors.New("模型名称或接口地址（BASE_URL）不存在")); got != "模型名称或接口地址（BASE_URL）不存在" {
		t.Fatalf("friendly message should be preserved, got %q", got)
	}
}

func TestChatStreamSanitizesUpstreamEOFError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("ResponseWriter does not implement http.Hijacker")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatalf("Hijack failed: %v", err)
		}
		_ = conn.Close()
	}))
	defer upstream.Close()

	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.BaseUrl = upstream.URL
	ag.ApiKey = "secret-key"
	_ = ag.EnableMemorySupport(t.TempDir())

	h := New(ag, "web").Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/chat/stream", bytes.NewBufferString(`{"message":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, "event: error") {
		t.Fatalf("expected SSE error event, got: %s", body)
	}
	for _, forbidden := range []string{"http://", "https://", "Post \"", "EOF", "127.0.0.1"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("SSE error event leaked internal detail %q: %s", forbidden, body)
		}
	}
	if !strings.Contains(body, "模型服务连接异常，请稍后重试") && !strings.Contains(body, "上游模型服务连接意外中断") {
		t.Fatalf("expected friendly upstream error in SSE body, got: %s", body)
	}
}

func TestPhase2TaskAndModeEndpoints(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())
	h := New(ag, "web").Handler()

	// 1. GET /api/tasks
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tasks failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. POST /api/mode -> plan, GET /api/mode
	req = httptest.NewRequest(http.MethodPost, "/api/mode", bytes.NewBufferString(`{"mode":"plan"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ag.GetRunMode() != agent2.ModePlan {
		t.Fatalf("POST /api/mode failed: %d mode=%s", rec.Code, ag.GetRunMode())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/mode", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"plan"`) {
		t.Fatalf("GET /api/mode failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestChatStreamEmitsRetrySSEEvent(t *testing.T) {
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream bad gateway"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.BaseUrl = upstream.URL
	ag.ApiKey = "secret-key"
	_ = ag.EnableMemorySupport(t.TempDir())

	h := New(ag, "web").Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/chat/stream", bytes.NewBufferString(`{"message":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, "event: retry") {
		t.Fatalf("expected SSE retry event, got: %s", body)
	}
	for _, want := range []string{`"attempt":1`, `"max_attempts":2`, `"delay_ms":500`, `"model":"test-model"`, `502`} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %s in SSE retry payload, got: %s", want, body)
		}
	}
}

func TestSessionRenameArchiveAndAutoTitle(t *testing.T) {
	ag := agent2.NewAgent()
	_ = ag.EnableMemorySupport(t.TempDir())
	// 默认会话写入一条用户消息（前两行），验证自动标题
	curID := ag.CurrentSessionID()
	_ = ag.MemoryStore.ReplaceMessages(curID, []agent2.Message{
		{Role: "user", Message: "修复会话列表的归档与重命名\n补充说明"},
		{Role: "assistant", Message: "ok"},
	})
	// 再创建一条空占位会话，验证列表过滤
	_ = ag.MemoryStore.Create("默认会话")

	srv := New(ag, "web")
	srv.sessMetaFile = t.TempDir() + "/sessions_meta.json"
	h := srv.Handler()

	listSessions := func() (sessions []map[string]interface{}, current string) {
		req := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/sessions: %d", rec.Code)
		}
		var body struct {
			Sessions []map[string]interface{} `json:"sessions"`
			Current  string                   `json:"current"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("bad json: %v", err)
		}
		return body.Sessions, body.Current
	}

	// 1. 自动标题 + 过滤空占位会话
	sessions, current := listSessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 visible session, got %d: %v", len(sessions), sessions)
	}
	if got := sessions[0]["title"]; got != "修复会话列表的归档与重命名" {
		t.Fatalf("auto title = %v", got)
	}
	if current != curID {
		t.Fatalf("current = %s, want %s", current, curID)
	}

	// 2. 重命名并校验持久化（含写回会话文件）
	req := httptest.NewRequest(http.MethodPost, "/api/sessions/rename", bytes.NewBufferString(`{"id":"`+curID+`","title":"  新标题  "}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename failed: %d %s", rec.Code, rec.Body.String())
	}
	if se, ok := ag.MemoryStore.Get(curID); !ok || se.Title != "新标题" {
		t.Fatalf("rename not applied: %+v", se)
	}
	raw, err := os.ReadFile(filepath.Join(ag.MemoryStore.Dir, curID+".json"))
	if err != nil || !strings.Contains(string(raw), `"新标题"`) {
		t.Fatalf("rename not persisted: err=%v body=%s", err, raw)
	}

	// 3. 归档当前会话：自动切换/新建当前会话，列表标记 archived
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/archive", bytes.NewBufferString(`{"id":"`+curID+`","archived":true}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("archive failed: %d %s", rec.Code, rec.Body.String())
	}
	if ag.CurrentSessionID() == curID || ag.CurrentSessionID() == "" {
		t.Fatalf("archive current should switch to another session, current=%s", ag.CurrentSessionID())
	}
	sessions, _ = listSessions()
	found := false
	for _, s := range sessions {
		if s["id"] == curID {
			found = true
			if s["archived"] != true {
				t.Fatalf("archived flag missing: %v", s)
			}
		}
	}
	if !found {
		t.Fatalf("archived session should still be listed, got %v", sessions)
	}

	// 4. 取消归档
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/archive", bytes.NewBufferString(`{"id":"`+curID+`","archived":false}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unarchive failed: %d %s", rec.Code, rec.Body.String())
	}
	sessions, _ = listSessions()
	for _, s := range sessions {
		if s["id"] == curID && s["archived"] == true {
			t.Fatalf("unarchive not applied: %v", s)
		}
	}

	// 5. 重命名空标题应拒绝
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/rename", bytes.NewBufferString(`{"id":"`+curID+`","title":"   "}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty rename should be 400, got %d", rec.Code)
	}
}

func TestRemoteModelsEndpoint(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"remote-a","owned_by":"vendor"},{"id":"remote-b"}]}`))
	}))
	defer upstream.Close()

	ag := agent2.NewAgent()
	ag.BaseUrl, ag.ApiKey, ag.Model = upstream.URL, "sk-test", "remote-a"
	h := New(ag, "web").Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models/remote", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/models/remote returned %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Models  []string `json:"models"`
		Current string   `json:"current"`
		Local   []string `json:"local"`
		Count   int      `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body.Count != 2 || len(body.Models) != 2 || body.Models[0] != "remote-a" || body.Current != "remote-a" {
		t.Fatalf("unexpected payload: %+v", body)
	}

	// 上游不支持 /v1/models 时应返回 502 与脱敏友好错误，不影响本地模型配置。
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer failing.Close()
	ag.BaseUrl = failing.URL
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models/remote", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for failing upstream, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"error"`) || strings.Contains(rec.Body.String(), "sk-test") {
		t.Fatalf("expected redacted error payload, got %s", rec.Body.String())
	}
}

func TestModelsSyncStoreFetchEndpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"sync-a"},{"id":"sync-b"},{"id":"  "}]}`))
	}))
	defer upstream.Close()

	ag := agent2.NewAgent()
	ag.BaseUrl, ag.ApiKey, ag.Model = upstream.URL, "sk-test", "m0"
	h := New(ag, "web").Handler()

	// 1. 同步走降级路径：远端 2 个有效模型增量加入，当前模型不变。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/models/sync", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync failed: %d %s", rec.Code, rec.Body.String())
	}
	var syncBody struct {
		Added      int      `json:"added"`
		Models     []string `json:"models"`
		Current    string   `json:"current"`
		Persistent bool     `json:"persistent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &syncBody); err != nil {
		t.Fatalf("invalid sync json: %v", err)
	}
	if syncBody.Added != 2 || syncBody.Current != "m0" || syncBody.Persistent {
		t.Fatalf("unexpected sync payload: %+v", syncBody)
	}
	for _, want := range []string{"sync-a", "sync-b"} {
		found := false
		for _, m := range syncBody.Models {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing %s in %v", want, syncBody.Models)
		}
	}

	// 2. 指定端点拉取：非法 scheme 与缺失端点都要 400；合法端点用本地 404 mock，离线且两种核心都适用。
	for _, body := range []string{`{"base_url":""}`, `{"base_url":"ftp://x/v1"}`} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/models/fetch", bytes.NewBufferString(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d: %s", body, rec.Code, rec.Body.String())
		}
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer bad.Close()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/models/fetch", bytes.NewBufferString(`{"base_url":"`+bad.URL+`/v1","api_key":"sk-test"}`)))
	fetchBody := rec.Body.String()
	// 核心未合入 FetchRemoteModelsFrom 时给 400 明确提示；核心已合入时实际拉取失败返回 502。
	if rec.Code == http.StatusBadRequest && !strings.Contains(fetchBody, "FetchRemoteModelsFrom") {
		t.Fatalf("expected explicit missing-core hint, got %s", fetchBody)
	} else if rec.Code != http.StatusBadRequest && rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 400 (missing core) or 502 (core fetch failed), got %d %s", rec.Code, fetchBody)
	}
	if strings.Contains(fetchBody, "sk-test") {
		t.Fatalf("api key leaked: %s", fetchBody)
	}

	// 3. 持久化启用：核心未合入时 400 明确提示；核心已合入时 200 且状态转为 true。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/models/store", nil))
	storeBody := rec.Body.String()
	if rec.Code == http.StatusBadRequest && !strings.Contains(storeBody, "EnableModelStore") {
		t.Fatalf("expected explicit missing-core hint, got %s", storeBody)
	} else if rec.Code != http.StatusBadRequest && rec.Code != http.StatusOK {
		t.Fatalf("unexpected store status %d: %s", rec.Code, storeBody)
	}
	wantState := `"persistent":false`
	if rec.Code == http.StatusOK {
		wantState = `"persistent":true`
	}
	for _, path := range []string{"/api/models", "/api/meta"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		want := wantState
		if path == "/api/meta" {
			want = strings.Replace(wantState, "persistent", "model_store", 1)
		}
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("expected %s from %s: %d %s", want, path, rec.Code, rec.Body.String())
		}
	}
}

func TestAskUserAndPlanApprovalFlow(t *testing.T) {
	var round atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := round.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			// 第一轮：模型发起 ask_user_question 工具调用
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_ask_1\",\"type\":\"function\",\"function\":{\"name\":\"ask_user_question\",\"arguments\":\"{\\\"questions\\\":[{\\\"question\\\":\\\"你想吃哪一个？\\\",\\\"options\\\":[\\\"西红柿鸡蛋面\\\",\\\"黄焖鸡米饭\\\"]}]}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		// 第二轮：模型拿到工具结果后返回最终文本
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), "西红柿鸡蛋面") {
			t.Errorf("expected tool answer in second request, got: %s", string(raw))
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"好的，已为你记录：西红柿鸡蛋面\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.BaseUrl = upstream.URL
	ag.ApiKey = "sk-test"
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(agent2.NewAskUserTool(ag))

	srv := New(ag, "web")
	apiSrv := httptest.NewServer(srv.Handler())
	defer apiSrv.Close()

	// 1. 未知 ask_id / plan_id 应返回 404
	resp404, err := http.Post(apiSrv.URL+"/api/ask_user", "application/json", strings.NewReader(`{"ask_id":"missing","answers":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp404.Body.Close()
	if resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown ask_id, got %d", resp404.StatusCode)
	}

	respPlan404, err := http.Post(apiSrv.URL+"/api/plan/approve", "application/json", strings.NewReader(`{"plan_id":"missing","approved":true}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respPlan404.Body.Close()
	if respPlan404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown plan_id, got %d", respPlan404.StatusCode)
	}

	// 2. 启动流式对话，收到 ask_user 事件后提交 /api/ask_user 唤醒阻塞的工具执行
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	streamReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, apiSrv.URL+"/api/chat/stream", strings.NewReader(`{"message":"午饭吃什么"}`))
	streamReq.Header.Set("Content-Type", "application/json")
	streamResp, err := http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatalf("chat stream request failed: %v", err)
	}
	defer streamResp.Body.Close()

	scanner := bufio.NewScanner(streamResp.Body)
	var curEvent string
	var gotAskEvent, gotDoneOK bool
	var fullChunks strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event:") {
			curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			switch curEvent {
			case "ask_user":
				var ev struct {
					AskID string `json:"ask_id"`
				}
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					t.Fatalf("invalid ask_user payload: %s err=%v", data, err)
				}
				if ev.AskID == "" {
					// EventBus 也会广播一条不含 ask_id 的通知事件，跳过并等待带 ask_id 的交互事件
					continue
				}
				gotAskEvent = true
				go func(askID string) {
					body := `{"ask_id":"` + askID + `","answers":{"你想吃哪一个？":"西红柿鸡蛋面"}}`
					r, err := http.Post(apiSrv.URL+"/api/ask_user", "application/json", strings.NewReader(body))
					if err == nil {
						_ = r.Body.Close()
					}
				}(ev.AskID)
			case "chunk":
				var c struct {
					Text string `json:"text"`
				}
				if json.Unmarshal([]byte(data), &c) == nil {
					fullChunks.WriteString(c.Text)
				}
			case "done":
				if strings.Contains(data, `"ok":true`) {
					gotDoneOK = true
				}
			}
		}
	}
	if !gotAskEvent || !gotDoneOK {
		t.Fatalf("expected ask_user and done(ok=true), gotAsk=%v gotDone=%v chunks=%q", gotAskEvent, gotDoneOK, fullChunks.String())
	}
	if !strings.Contains(fullChunks.String(), "西红柿鸡蛋面") {
		t.Fatalf("expected final answer to include user selection, got %q", fullChunks.String())
	}

	// 3. 验证 /api/plan/approve 正常唤醒审批 channel
	ch := make(chan planDecision, 1)
	srv.confirmMu.Lock()
	srv.planApprovals["plan_test_1"] = ch
	srv.confirmMu.Unlock()
	rPlan, err := http.Post(apiSrv.URL+"/api/plan/approve", "application/json", strings.NewReader(`{"plan_id":"plan_test_1","approved":true,"feedback":"go ahead"}`))
	if err != nil {
		t.Fatalf("plan approve failed: %v", err)
	}
	_ = rPlan.Body.Close()
	if rPlan.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/plan/approve, got %d", rPlan.StatusCode)
	}
	select {
	case dec := <-ch:
		if !dec.Approved || dec.Feedback != "go ahead" {
			t.Fatalf("unexpected plan decision: %+v", dec)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for plan decision")
	}
}

func TestChatQueueSteersImmediatelyDuringStream(t *testing.T) {
	var callNum atomic.Int32
	firstEntered := make(chan struct{})
	firstAborted := make(chan time.Duration, 1)

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		if n == 1 {
			start := time.Now()
			_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"第一段未完成\"}}]}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			close(firstEntered)
			select {
			case <-r.Context().Done():
				firstAborted <- time.Since(start)
			case <-time.After(5 * time.Second):
			}
			return
		}

		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"已按插话转向\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer llmSrv.Close()

	ag := agent2.NewAgent()
	ag.BaseUrl = llmSrv.URL
	ag.ApiKey = "test-key"
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())

	srv := New(ag, "web")
	apiSrv := httptest.NewServer(srv.Handler())
	defer apiSrv.Close()

	streamDone := make(chan error, 1)
	var gotInjected atomic.Bool
	var fullChunks strings.Builder

	go func() {
		resp, err := http.Post(apiSrv.URL+"/api/chat/stream", "application/json", strings.NewReader(`{"message":"开始长任务"}`))
		if err != nil {
			streamDone <- err
			return
		}
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		var curEvent string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event:") {
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				continue
			}
			if strings.HasPrefix(line, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				switch curEvent {
				case "injected":
					gotInjected.Store(true)
				case "chunk":
					var c struct {
						Text string `json:"text"`
					}
					if json.Unmarshal([]byte(data), &c) == nil {
						fullChunks.WriteString(c.Text)
					}
				}
			}
		}
		streamDone <- scanner.Err()
	}()

	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first LLM stream")
	}

	// 显式 mode=steer 才立即转向；不带 mode 的普通发送是排队（主人模式关的已修复语义）
	qResp, err := http.Post(apiSrv.URL+"/api/chat/queue", "application/json", strings.NewReader(`{"message":"立刻改用新方案","mode":"steer"}`))
	if err != nil {
		t.Fatalf("POST /api/chat/queue failed: %v", err)
	}
	defer qResp.Body.Close()
	if qResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/chat/queue, got %d", qResp.StatusCode)
	}
	var qBody struct {
		Mode    string `json:"mode"`
		Steered bool   `json:"steered"`
	}
	if err := json.NewDecoder(qResp.Body).Decode(&qBody); err != nil {
		t.Fatalf("decode queue response failed: %v", err)
	}
	if qBody.Mode != "steer" || !qBody.Steered {
		t.Fatalf("expected mode=steer and steered=true, got %+v", qBody)
	}

	select {
	case abortDur := <-firstAborted:
		if abortDur >= time.Second {
			t.Fatalf("expected first stream to be aborted quickly (<1s), took %v", abortDur)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first stream abort")
	}

	select {
	case err := <-streamDone:
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chat stream completion")
	}

	if !gotInjected.Load() {
		t.Fatal("expected injected SSE event")
	}
	if !strings.Contains(fullChunks.String(), "已按插话转向") {
		t.Fatalf("expected steered reply in chunks, got %q", fullChunks.String())
	}
}

// 事务性提交 API：/api/dryrun/commit 返回 CommitOutcome（含 verify/rolled_back），/api/verify 暴露配置。
func TestServerDryRunCommitReturnsOutcomeWithVerify(t *testing.T) {
	dir := t.TempDir()
	ag := agent2.NewAgent()
	ag.DisableTrace = true
	ag.Model = "test-model"
	ag.WorkDir = dir
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.SetPermissionMode(agent2.PermissionAuto)

	sb := localtools.NewFileSandbox(dir)
	_ = ag.Register(&localtools.WriteFile{FileSandbox: sb})
	ag.FileHistoryMark = sb.History.Mark
	ag.FileHistoryUndoTo = sb.History.UndoTo

	// 总是失败的验证器 → 提交必须被回滚
	ag.Verifier = agent2.NewStaticVerifier(false, "fake verify failed")

	srv := New(ag, "web")
	h := srv.Handler()

	// GET /api/verify 未配置静态验证器时 configured=true（非 CommandVerifier 不暴露 config）
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/verify", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"configured":true`) {
		t.Fatalf("GET /api/verify = %d %s", rec.Code, rec.Body.String())
	}

	// 直接向暂存队列塞一个写操作（聚焦 HTTP 层的事务语义）
	ag.SetDryRun(true)
	ag.StageForTest(agent2.StagedAction{ID: "s1", Tool: "write_file",
		Arguments: `{"path":"x.txt","content":"BROKEN"}`, Summary: "write x.txt"})

	target := filepath.Join(dir, "x.txt")
	_ = os.WriteFile(target, []byte("ORIGINAL"), 0o644)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/dryrun/commit", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/dryrun/commit = %d %s", rec.Code, rec.Body.String())
	}
	var outcome agent2.CommitOutcome
	if err := json.Unmarshal(rec.Body.Bytes(), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (%s)", err, rec.Body.String())
	}
	if len(outcome.Results) != 1 || !outcome.Results[0].RolledBack {
		t.Fatalf("expected 1 rolled-back result, got %+v", outcome.Results)
	}
	if outcome.Verify == nil || outcome.Verify.OK || !outcome.RolledBack {
		t.Fatalf("expected failed verify + rollback, got %+v", outcome)
	}
	if got, _ := os.ReadFile(target); string(got) != "ORIGINAL" {
		t.Fatalf("file must be restored to ORIGINAL, got %q", got)
	}
}

// TestServerDryRunEventsReachNativeSSE 验证：预演事务事件（staged/committing/verify/rollback）
// 不依赖聊天流，能通过常驻订阅转发到 /api/native/events —— 侧栏触发提交时聊天区也能看到。
func TestServerDryRunEventsReachNativeSSE(t *testing.T) {
	dir := t.TempDir()
	ag := agent2.NewAgent()
	ag.DisableTrace = true
	ag.Model = "test-model"
	ag.WorkDir = dir
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.SetPermissionMode(agent2.PermissionAuto)

	sb := localtools.NewFileSandbox(dir)
	_ = ag.Register(&localtools.WriteFile{FileSandbox: sb})
	ag.FileHistoryMark = sb.History.Mark
	ag.FileHistoryUndoTo = sb.History.UndoTo
	ag.Verifier = agent2.NewStaticVerifier(false, "fake verify failed")

	srv := New(ag, "web")
	defer srv.Close()
	h := srv.Handler()

	// 用真实 HTTP 服务端跑 SSE（httptest.ResponseRecorder 不会触发 Flusher 分支）；
	// /api/native/* 由 WithHost 分发，所以必须包一层 NoopHost。
	ts := httptest.NewServer(srv.WithHost(NoopHost{}))
	defer ts.Close()

	type sse struct{ event, data string }
	events := make(chan sse, 32)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/native/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect native events: %v", err)
	}
	defer resp.Body.Close()
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		var cur sse
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event:"):
				cur = sse{event: strings.TrimSpace(line[6:])}
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(line[5:])
			case line == "":
				if cur.event != "" {
					events <- cur
				}
				cur = sse{}
			}
		}
	}()
	waitEvent := func(phase string) sse {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev.event == "dryrun" && strings.Contains(ev.data, `"phase":"`+phase+`"`) {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for dryrun phase %q", phase)
			}
		}
	}

	// 先消费 ready 事件
waitReady:
	for deadline := time.After(5 * time.Second); ; {
		select {
		case ev := <-events:
			if ev.event == "ready" {
				break waitReady
			}
		case <-deadline:
			t.Fatalf("timed out waiting for ready")
		}
	}

	ag.SetDryRun(true)
	ag.StageForTest(agent2.StagedAction{ID: "s1", Tool: "write_file",
		Arguments: `{"path":"x.txt","content":"BROKEN"}`, Summary: "write x.txt"})
	target := filepath.Join(dir, "x.txt")
	_ = os.WriteFile(target, []byte("ORIGINAL"), 0o644)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/dryrun/commit", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/dryrun/commit = %d %s", rec.Code, rec.Body.String())
	}

	for _, phase := range []string{"committing", "verify", "rollback"} {
		ev := waitEvent(phase)
		t.Logf("got %s: %s", ev.event, ev.data)
	}
}

// TestNativeEventsForwardBackgroundEvents 验证与聊天轮次无关的后台事件（成本 / 经验 / 子智能体）
// 通过常驻订阅直达 /api/native/events，不依赖任何活跃的聊天 SSE 连接。
func TestNativeEventsForwardBackgroundEvents(t *testing.T) {
	ag := agent2.NewAgent()
	ag.DisableTrace = true
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())

	srv := New(ag, "web")
	defer srv.Close()

	ts := httptest.NewServer(srv.WithHost(NoopHost{}))
	defer ts.Close()

	type sse struct{ event, data string }
	events := make(chan sse, 32)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/native/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect native events: %v", err)
	}
	defer resp.Body.Close()
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		var cur sse
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event:"):
				cur = sse{event: strings.TrimSpace(line[6:])}
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(line[5:])
			case line == "":
				if cur.event != "" {
					events <- cur
				}
				cur = sse{}
			}
		}
	}()
	waitFor := func(name string) sse {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev.event == name {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %q event", name)
			}
		}
	}
	waitFor("ready")

	// 没有任何聊天流在进行，直接从总线发布三条后台事件，前端必须能收到。
	ag.Events.Publish(agent2.Event{Type: agent2.EventCost, Data: map[string]any{"phase": "billed", "session_cost": 0.01}})
	ag.Events.Publish(agent2.Event{Type: agent2.EventLesson, Data: map[string]any{"id": "L1", "text": "lesson"}})
	ag.Events.Publish(agent2.Event{Type: agent2.EventSubAgent, Data: map[string]any{"id": "sa1", "status": "completed"}})

	cost := waitFor("cost")
	if !strings.Contains(cost.data, `"session_cost":0.01`) {
		t.Fatalf("unexpected cost payload: %s", cost.data)
	}
	if !strings.Contains(waitFor("lesson").data, `"id":"L1"`) {
		t.Fatalf("unexpected lesson payload")
	}
	if !strings.Contains(waitFor("subagent").data, `"sa1"`) {
		t.Fatalf("unexpected subagent payload")
	}
}

// TestReplayRoutesEndToEnd 验证 /api/replay/* 五条路由：list → run → get → compare → diff。
// LLM 由本地 SSE mock 充当，回放子 Agent 以 Auto 权限无人值守重跑，不触发人工审批。
func TestReplayRoutesEndToEnd(t *testing.T) {
	var calls atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		n := calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			// 原始 run：模型只回文本
			_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"原答案\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
			return
		}
		// 回放：统一返回文本（每次回放 = 1 次 LLM 请求）
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"回放答案\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer llmSrv.Close()

	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.BaseUrl = llmSrv.URL
	ag.ApiKey = "k"
	ag.WorkDir = t.TempDir()
	ag.TraceDir = t.TempDir()
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(&localtools.Time{})

	// 产生一条真实轨迹（run-1），带 user_prompt 事件
	if _, err := ag.Run(context.Background(), "做个回放测试"); err != nil {
		t.Fatalf("origin Run: %v", err)
	}
	runs, err := ag.ListRecentTraces(5)
	if err != nil || len(runs) == 0 {
		t.Fatalf("ListRecentTraces = %v, err=%v", runs, err)
	}
	runID := runs[0]

	srv := New(ag, "web")
	apiSrv := httptest.NewServer(srv.Handler())
	defer apiSrv.Close()

	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, apiSrv.URL+path, rd)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 1. list：runs 含 runID，replays 为空
	code, out := do("GET", "/api/replay/list", "")
	if code != 200 {
		t.Fatalf("list status = %d", code)
	}
	if !strings.Contains(fmt.Sprint(out["runs"]), runID) {
		t.Fatalf("list runs = %v, want contain %s", out["runs"], runID)
	}
	if arr, _ := out["replays"].([]any); len(arr) != 0 {
		t.Fatalf("replays should be empty, got %v", arr)
	}

	// 2. run：400 缺 run_id
	if code, _ := do("POST", "/api/replay/run", `{}`); code != 400 {
		t.Fatalf("run without run_id status = %d, want 400", code)
	}
	// 3. run：回放成功，落盘并返回 replay_id
	code, out = do("POST", "/api/replay/run", `{"run_id":"`+runID+`","max_steps":3}`)
	if code != 200 {
		t.Fatalf("run status = %d body=%v", code, out)
	}
	replayID, _ := out["replay_id"].(string)
	if replayID == "" || out["origin_run"] != runID {
		t.Fatalf("run body = %v", out)
	}
	if out["stop_reason"] != "stop" {
		t.Fatalf("stop_reason = %v", out["stop_reason"])
	}
	// 4. get：能读回
	code, out = do("GET", "/api/replay/get?id="+replayID, "")
	if code != 200 || out["replay_id"] != replayID {
		t.Fatalf("get status=%d body=%v", code, out)
	}
	// list 现在含 1 条
	_, out = do("GET", "/api/replay/list", "")
	if arr, _ := out["replays"].([]any); len(arr) != 1 {
		t.Fatalf("replays after run = %v", out["replays"])
	}
	// 5. compare：base + variant + diff
	code, out = do("POST", "/api/replay/compare", `{"run_id":"`+runID+`","max_steps":3}`)
	if code != 200 {
		t.Fatalf("compare status = %d body=%v", code, out)
	}
	if out["base"] == nil || out["variant"] == nil || out["diff"] == nil {
		t.Fatalf("compare body = %v", out)
	}
	// 6. diff：回放 vs 原始 run（a = replay_id，不给 b）
	code, out = do("POST", "/api/replay/diff", `{"a":"`+replayID+`"}`)
	if code != 200 {
		t.Fatalf("diff status = %d body=%v", code, out)
	}
	if out["a"] != runID || out["b"] != replayID {
		t.Fatalf("diff ids = %v / %v", out["a"], out["b"])
	}
	// 7. diff：两条回放互比
	code, out = do("POST", "/api/replay/diff", `{"a":"`+replayID+`","b":"`+replayID+`"}`)
	if code != 200 || out["diverge_step"].(float64) != -1 {
		t.Fatalf("self diff body = %v", out)
	}
	// 8. get 不存在的 id → 404
	if code, _ := do("GET", "/api/replay/get?id=nope", ""); code != 404 {
		t.Fatalf("get missing status = %d, want 404", code)
	}
}

// TestPolicyReplayEndpoint 验证 GET /api/policy/replay 能把审计日志重过一遍当前策略。
func TestPolicyReplayEndpoint(t *testing.T) {
	dir := t.TempDir()
	auditPath := filepath.Join(dir, "audit.jsonl")
	f, err := os.Create(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	// 一条与当前策略一致的记录 + 一条历史 Tier 被人为写低（实际会收紧）的记录
	for _, e := range []agent2.AuditEntry{
		{Timestamp: time.Now().Add(-time.Minute), Tool: "read_file", Tier: agent2.RiskL0Safe, Decision: "allowed", Arguments: `{"path":"README.md"}`},
		{Timestamp: time.Now(), Tool: "run_command", Tier: agent2.RiskL0Safe, Decision: "allowed", Arguments: `{"command":"go","args":"test ./..."}`},
	} {
		b, _ := json.Marshal(e)
		_, _ = f.Write(append(b, '\n'))
	}
	_ = f.Close()

	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.ApiKey = "k"
	ag.WorkDir = dir
	ag.AuditLogPath = auditPath
	ag.TraceDir = t.TempDir()

	srv := New(ag, "web")
	apiSrv := httptest.NewServer(srv.Handler())
	defer apiSrv.Close()

	resp, err := http.Get(apiSrv.URL + "/api/policy/replay")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var rep agent2.PolicyReplayReport
	if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
		t.Fatal(err)
	}
	if rep.Total != 2 || rep.Tightened != 1 || rep.Unchanged != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(rep.Diffs) != 2 || rep.Diffs[0].Tool != "read_file" {
		t.Fatalf("unexpected diffs: %+v", rep.Diffs)
	}
}

func TestServerConcurrentWorkDirAndStreamRace(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer llm.Close()

	ag := agent2.NewAgent()
	ag.BaseUrl = llm.URL
	ag.ApiKey = "test"
	ag.Model = "test-model"
	ag.WorkDir = t.TempDir()
	ag.DisableTrace = true

	srv := New(ag, "web")
	defer srv.Close()
	h := srv.Handler()

	dirA := t.TempDir()
	dirB := t.TempDir()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				srv.setWorkDir(dirA)
			} else {
				srv.setWorkDir(dirB)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("GET /api/meta status = %d", rec.Code)
			}

			reqFS := httptest.NewRequest(http.MethodGet, "/api/fs/tree", nil)
			recFS := httptest.NewRecorder()
			h.ServeHTTP(recFS, reqFS)
			if recFS.Code != http.StatusOK {
				t.Errorf("GET /api/fs/tree status = %d", recFS.Code)
			}
		}(i)
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/chat/stream", strings.NewReader(`{"message":"hi"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			// 跨窗口守卫：并发 stream 只允许一条运行，其余明确
			// 409 chat_busy（旧实现排队但覆盖 chat 登记、停止误伤）。
			if rec.Code != http.StatusOK && rec.Code != http.StatusConflict {
				t.Errorf("POST /api/chat/stream status = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
}

func TestServerMasterModeAndPreempt(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	srv := New(ag, "desktop")
	defer srv.Close()
	h := srv.Handler()

	// GET /api/master default false
	req := httptest.NewRequest(http.MethodGet, "/api/master", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"master_mode":false`) {
		t.Fatalf("GET /api/master = %d %s", rec.Code, rec.Body.String())
	}

	// POST /api/master true
	req = httptest.NewRequest(http.MethodPost, "/api/master", strings.NewReader(`{"enabled":true}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"master_mode":true`) {
		t.Fatalf("POST /api/master = %d %s", rec.Code, rec.Body.String())
	}

	// POST /api/chat/preempt
	req = httptest.NewRequest(http.MethodPost, "/api/chat/preempt", strings.NewReader(`{"message":"新指令"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mode":"preempt"`) {
		t.Fatalf("POST /api/chat/preempt = %d %s", rec.Code, rec.Body.String())
	}
}

func TestServerSchedulesCRUD(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	srv := New(ag, "desktop")
	srv.schedPath = filepath.Join(t.TempDir(), "schedules.json")
	defer srv.Close()
	h := srv.Handler()

	// Create schedule
	req := httptest.NewRequest(http.MethodPost, "/api/schedules", strings.NewReader(`{"name":"早报","schedule":"0 9 * * *","prompt":"总结今日待办"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/schedules = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		OK       bool `json:"ok"`
		Schedule struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"schedule"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || !created.OK || created.Schedule.ID == "" {
		t.Fatalf("unexpected create response: %s", rec.Body.String())
	}

	// Toggle schedule
	req = httptest.NewRequest(http.MethodPost, "/api/schedules/"+created.Schedule.ID+"/toggle", strings.NewReader(`{"enabled":false}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("POST /api/schedules/toggle = %d %s", rec.Code, rec.Body.String())
	}

	// List schedules
	req = httptest.NewRequest(http.MethodGet, "/api/schedules", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), created.Schedule.ID) {
		t.Fatalf("GET /api/schedules = %d %s", rec.Code, rec.Body.String())
	}

	// Delete schedule
	req = httptest.NewRequest(http.MethodDelete, "/api/schedules/"+created.Schedule.ID, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("DELETE /api/schedules = %d %s", rec.Code, rec.Body.String())
	}
}

func TestServerIncrementalRAG(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	srv := New(ag, "desktop")
	defer srv.Close()
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodPost, "/api/rag/document", strings.NewReader(`{"source":"note1","content":"Flintway supports local incremental RAG indexing without full rebuild."}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /api/rag/document = %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/rag/document?source=note1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("DELETE /api/rag/document = %d %s", rec.Code, rec.Body.String())
	}
}
