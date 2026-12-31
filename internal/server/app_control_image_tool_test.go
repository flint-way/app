package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agent2 "github.com/flint-way/core/agent"
)

func newAppControlTestServer(t *testing.T) (*Server, *agent2.Agent) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ag := agent2.NewAgent()
	if err := ag.EnableMemorySupport(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv := New(ag, "desktop")
	t.Cleanup(srv.Close)
	tmp := t.TempDir()
	srv.projectsFile = filepath.Join(tmp, "projects.json")
	srv.sessMetaFile = filepath.Join(tmp, "sessions_meta.json")
	return srv, ag
}

func TestAppControlCreateAndSwitchProject(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	tool := &appControlTool{srv: srv}

	out, err := tool.Execute(context.Background(),
		`{"action":"create_project","name":"旅行规划","instructions":"关注预算"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "已建好项目") || !strings.Contains(out, "旅行规划") {
		t.Fatalf("unexpected output: %s", out)
	}
	if srv.getActiveProjectID() == "" {
		t.Fatal("create_project should switch to the new project by default")
	}
	// 项目已落盘，list 能查到。
	out, err = tool.Execute(context.Background(), `{"action":"list_projects"}`)
	if err != nil || !strings.Contains(out, "旅行规划") {
		t.Fatalf("list_projects: %v %s", err, out)
	}
	// 按名称切换/退出。
	if _, err := tool.Execute(context.Background(), `{"action":"switch_project"}`); err != nil {
		t.Fatal(err)
	}
	if srv.getActiveProjectID() != "" {
		t.Fatal("switch_project with no name should exit project")
	}
	if _, err := tool.Execute(context.Background(),
		`{"action":"switch_project","name":"旅行规划"}`); err != nil {
		t.Fatal(err)
	}
	if srv.getActiveProjectID() == "" {
		t.Fatal("switch_project by name failed")
	}
	if _, err := tool.Execute(context.Background(),
		`{"action":"switch_project","name":"不存在的项目"}`); err == nil {
		t.Fatal("switch to missing project should error")
	}
}

func TestAppControlConversationPendingAndMove(t *testing.T) {
	srv, ag := newAppControlTestServer(t)
	tool := &appControlTool{srv: srv}
	if _, err := tool.Execute(context.Background(),
		`{"action":"create_project","name":"旅行规划"}`); err != nil {
		t.Fatal(err)
	}
	before := ag.CurrentSessionID()

	// 模拟 run 进行中：agentRunMu 被持有时 create_conversation 只排队不切换。
	srv.agentRunMu.Lock()
	out, err := tool.Execute(context.Background(),
		`{"action":"create_conversation","title":"行程讨论","name":"旅行规划"}`)
	if err != nil {
		srv.agentRunMu.Unlock()
		t.Fatal(err)
	}
	if !strings.Contains(out, "已安排新建对话") {
		srv.agentRunMu.Unlock()
		t.Fatalf("unexpected output: %s", out)
	}
	if ag.CurrentSessionID() != before {
		srv.agentRunMu.Unlock()
		t.Fatal("conversation must not switch mid-run")
	}
	// run 结束 drain 后才真正切换，且新对话归属项目。
	srv.drainPendingAppActionLocked()
	srv.agentRunMu.Unlock()
	if ag.CurrentSessionID() == before || ag.CurrentSessionID() == "" {
		t.Fatal("pending create_conversation not applied after run")
	}
	_, _, projMap := srv.sessionMetaSnapshot()
	if projMap[ag.CurrentSessionID()] == "" {
		t.Fatal("new conversation should belong to the project")
	}

	// 重命名 + 移出项目。
	if _, err := tool.Execute(context.Background(),
		`{"action":"rename_conversation","title":"杭州三日游"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(),
		`{"action":"move_conversation","project_id":""}`); err != nil {
		t.Fatal(err)
	}
	_, _, projMap = srv.sessionMetaSnapshot()
	if projMap[ag.CurrentSessionID()] != "" {
		t.Fatal("move_conversation with empty project_id should unassign")
	}
	out, err = tool.Execute(context.Background(), `{"action":"list_conversations"}`)
	if err != nil || !strings.Contains(out, "杭州三日游") {
		t.Fatalf("list_conversations: %v %s", err, out)
	}
}

func TestImagesEndpointNormalization(t *testing.T) {
	cases := map[string]string{
		"https://api.openai.com":                    "https://api.openai.com/v1/images/generations",
		"https://api.openai.com/v1":                 "https://api.openai.com/v1/images/generations",
		"https://gw.example.com/v1/chat/completions": "https://gw.example.com/v1/images/generations",
		"": "https://api.openai.com/v1/images/generations",
	}
	for in, want := range cases {
		if got := imagesEndpoint(in); got != want {
			t.Errorf("imagesEndpoint(%q)=%q want %q", in, got, want)
		}
	}
}

func TestGenerateImageSuccessAndUnsupported(t *testing.T) {
	srv, ag := newAppControlTestServer(t)
	ag.Model = "kilo-auto/free"
	workDir := t.TempDir()
	srv.setWorkDir(workDir)

	png := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("fake")...)
	var gotModel, gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images/generations" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotModel = req.Model
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(png)}},
		})
	}))
	defer ts.Close()

	tool := &imageGenTool{srv: srv, baseURLOverride: ts.URL, apiKeyOverride: "test-key"}
	out, err := tool.Execute(context.Background(), `{"prompt":"一只蓝猫戴红领结"}`)
	if err != nil {
		t.Fatal(err)
	}
	if gotModel != "gpt-image-1" {
		t.Fatalf("chat model is not image-like, want default gpt-image-1, got %s", gotModel)
	}
	if gotAuth != "Bearer test-key" {
		t.Fatalf("auth header not sent: %q", gotAuth)
	}
	if !strings.Contains(out, "generated-images") {
		t.Fatalf("output should contain saved path: %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(workDir, "generated-images", "*.png"))
	if len(files) != 1 {
		t.Fatalf("expected 1 saved image, got %v", files)
	}
	if data, _ := os.ReadFile(files[0]); len(data) != len(png) {
		t.Fatal("saved image content mismatch")
	}

	// 供应商不支持：人话报错 + 换模型建议，不静默、不编造。
	ts404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
	}))
	defer ts404.Close()
	tool404 := &imageGenTool{srv: srv, baseURLOverride: ts404.URL}
	_, err = tool404.Execute(context.Background(), `{"prompt":"画只猫","source":"provider"}`)
	if err == nil || !strings.Contains(err.Error(), "不支持") ||
		!strings.Contains(err.Error(), "gpt-image-1") ||
		!strings.Contains(err.Error(), "model not found") {
		t.Fatalf("unsupported error should be human + suggestion + raw, got: %v", err)
	}

	// Anthropic 原生端点直接人话报错。
	toolAnt := &imageGenTool{srv: srv, baseURLOverride: "https://api.anthropic.com"}
	_, err = toolAnt.Execute(context.Background(), `{"prompt":"画只猫","source":"provider"}`)
	if err == nil || !strings.Contains(err.Error(), "Anthropic") {
		t.Fatalf("anthropic should error humanly, got: %v", err)
	}
}
