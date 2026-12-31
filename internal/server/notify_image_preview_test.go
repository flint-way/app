package server

// P0 工具补齐回归：notify 工具（宿主 toast + 铃铛 + 限频 + 免打扰）、
// 图片内嵌预览通道（/api/fs/image 路径穿越拦截 + data_url）、
// generate_image 结果路径解析与历史会话图片回填。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

type notifyRecordingHost struct {
	mu      sync.Mutex
	actions []string
}

func (h *notifyRecordingHost) Available() bool { return true }
func (h *notifyRecordingHost) Call(action string, _ map[string]any) (map[string]any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.actions = append(h.actions, action)
	return map[string]any{"ok": true}, nil
}
func (h *notifyRecordingHost) has(action string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, a := range h.actions {
		if a == action {
			return true
		}
	}
	return false
}

func TestNotifyToolToastBellAndRateLimit(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	host := &notifyRecordingHost{}
	srv.WithHost(host)
	// 白天时钟避开固定免打扰 23:00–07:00。
	day := time.Date(2026, 12, 31, 10, 0, 0, 0, time.Local)
	srv.proactiveNow = func() time.Time { return day }

	now := day
	tool := &notifyTool{srv: srv, now: func() time.Time { return now }}
	out, err := tool.Execute(context.Background(), `{"title":"构建完成","body":"全部通过"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "已发送系统通知") {
		t.Fatalf("unexpected output: %s", out)
	}
	if !host.has("notify.send") {
		t.Fatalf("应调用宿主 notify.send, actions=%v", host.actions)
	}
	notices := srv.bellState().Notices
	if len(notices) != 1 || notices[0].Kind != "notify" || notices[0].Title != "构建完成" {
		t.Fatalf("铃铛应有 1 条 notify: %+v", notices)
	}

	// 最小间隔内连发被限频拦截，且不进铃铛。
	now = now.Add(time.Second)
	if _, err := tool.Execute(context.Background(), `{"title":"又一条"}`); err == nil ||
		!strings.Contains(err.Error(), "太频繁") {
		t.Fatalf("连发应被限频, err=%v", err)
	}
	if got := len(srv.bellState().Notices); got != 1 {
		t.Fatalf("被限频的通知不应进铃铛, notices=%d", got)
	}

	// 空标题报错。
	now = now.Add(time.Minute)
	if _, err := tool.Execute(context.Background(), `{}`); err == nil {
		t.Fatal("空 title 应报错")
	}
}

func TestNotifyToolQuietHoursBellOnly(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	host := &notifyRecordingHost{}
	srv.WithHost(host)
	// 深夜固定免打扰：只进铃铛，不弹 toast。
	night := time.Date(2026, 12, 31, 23, 30, 0, 0, time.Local)
	srv.proactiveNow = func() time.Time { return night }

	tool := &notifyTool{srv: srv, now: func() time.Time { return night }}
	out, err := tool.Execute(context.Background(), `{"title":"夜里别吵"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "免打扰") || !strings.Contains(out, "铃铛") {
		t.Fatalf("免打扰应说明只进铃铛: %s", out)
	}
	if host.has("notify.send") {
		t.Fatal("免打扰时段不应调用 notify.send")
	}
	if got := len(srv.bellState().Notices); got != 1 {
		t.Fatalf("免打扰仍应进铃铛, notices=%d", got)
	}

	// 专注免打扰（白天）同样只进铃铛。
	srv2, _ := newAppControlTestServer(t)
	host2 := &notifyRecordingHost{}
	srv2.WithHost(host2)
	day := time.Date(2026, 12, 31, 10, 0, 0, 0, time.Local)
	srv2.proactiveNow = func() time.Time { return day }
	_ = srv2.snapshotAppState() // 先触发懒加载，避免覆盖下面注入的值
	srv2.appStateMu.Lock()
	srv2.appState.FocusDND = true
	srv2.appStateMu.Unlock()
	tool2 := &notifyTool{srv: srv2, now: func() time.Time { return day }}
	out, err = tool2.Execute(context.Background(), `{"title":"专注中"}`)
	if err != nil || !strings.Contains(out, "免打扰") {
		t.Fatalf("专注免打扰应只进铃铛: out=%s err=%v", out, err)
	}
	if host2.has("notify.send") {
		t.Fatal("专注免打扰不应调用 notify.send")
	}
}

func TestNotifyToolNoHostDegradesToBell(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	day := time.Date(2026, 12, 31, 10, 0, 0, 0, time.Local)
	srv.proactiveNow = func() time.Time { return day }
	tool := &notifyTool{srv: srv, now: func() time.Time { return day }}
	out, err := tool.Execute(context.Background(), `{"title":"无宿主"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "未弹出") || !strings.Contains(out, "铃铛") {
		t.Fatalf("无宿主应明示降级为仅铃铛: %s", out)
	}
	if got := len(srv.bellState().Notices); got != 1 {
		t.Fatalf("铃铛应有 1 条, got %d", got)
	}
}

func TestFSImagePreviewAndTraversalGuard(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	workDir := t.TempDir()
	srv.setWorkDir(workDir)
	imgDir := filepath.Join(workDir, "generated-images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	png := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("fake-png")...)
	if err := os.WriteFile(filepath.Join(imgDir, "img-1.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	// 工作区外的图片 + 伪装成图片的文本。
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, "fake.png"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fs/image?path="+path, nil))
		return rec
	}

	rec := get("generated-images/img-1.png")
	if rec.Code != http.StatusOK {
		t.Fatalf("正常图片应 200, got %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Path    string `json:"path"`
		Mime    string `json:"mime"`
		DataURL string `json:"data_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Mime != "image/png" || !strings.HasPrefix(resp.DataURL, "data:image/png;base64,") {
		t.Fatalf("应回 png data_url: %+v", resp)
	}

	// 路径穿越 / 绝对路径越界 / 非图片扩展名 / 伪装内容全部拦截。
	for _, p := range []string{
		"../secret.png",
		"generated-images/../../secret.png",
		outside,
		"generated-images/fake.png",
		"generated-images/img-1.txt",
		"",
	} {
		if rec := get(p); rec.Code == http.StatusOK {
			t.Fatalf("路径 %q 不应放行, body=%s", p, rec.Body.String())
		}
	}
}

func TestGeneratedImageRelPathAndHistoryBackfill(t *testing.T) {
	cases := map[string]string{
		"图片已生成并保存：/ws/generated-images/img-1.png（模型 x）。图片预览路径（工作区相对）：generated-images/img-1.png。已打开": "generated-images/img-1.png",
		`图片已生成并保存：C:\ws\generated-images\img-2.jpg（旧结果无标记）`:                                          "generated-images/img-2.jpg",
		"生成失败": "",
		"图片预览路径（工作区相对）：../evil.png": "",
	}
	for in, want := range cases {
		if got := generatedImageRelPath(in); got != want {
			t.Errorf("generatedImageRelPath(%q)=%q want %q", in, got, want)
		}
	}

	// 历史会话重建：tool 结果回填工具组 FilePath，缩略图可渲染。
	entries := BuildChatEntries([]agent2.Message{
		{Role: "user", Message: "画只猫"},
		{Role: "assistant", ToolCalls: []agent2.ToolCall{
			{ID: "tc1", Function: agent2.Function{Name: "generate_image", Arguments: `{"prompt":"猫"}`}},
		}},
		{Role: "tool", ToolCallID: "tc1",
			Message: "图片已生成并保存：/ws/generated-images/img-1.png。图片预览路径（工作区相对）：generated-images/img-1.png。"},
		{Role: "assistant", Message: "画好了"},
	})
	if len(entries) != 2 {
		t.Fatalf("entries=%d want 2", len(entries))
	}
	turn, ok := entries[1].Data.(*AssistantTurnVM)
	if !ok || len(turn.ToolGroups) != 1 {
		t.Fatalf("assistant turn 异常: %+v", entries[1].Data)
	}
	if turn.ToolGroups[0].FilePath != "generated-images/img-1.png" {
		t.Fatalf("历史图片 FilePath 未回填: %+v", turn.ToolGroups[0])
	}
}
