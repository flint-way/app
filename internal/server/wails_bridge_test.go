//go:build windows || darwin

// 本测试 import Wails application 包验证 Bindings 注册；Wails 在
// Linux 上依赖 gtk4/webkitgtk 系统库，桌面目标平台为 Windows/macOS，
// 故隔离到 windows||darwin，使 internal/server 在 Linux 可 vet/test。

package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestWailsBridgeBindingsAndCalls(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(&localtools.Time{})

	srv := New(ag, "desktop")
	srv.appStatePath = filepath.Join(t.TempDir(), "app_state.json")
	srv.schedPath = filepath.Join(t.TempDir(), "schedules.json")
	t.Cleanup(srv.Close)

	bridge := NewWailsBridge(srv, NoopHost{})

	// 1. 验证 Wails v3 Bindings 注册所有方法且 FQN 精确匹配前端调用前缀
	_ = application.New(application.Options{})
	bindings := application.NewBindings(nil, nil)
	if err := bindings.Add(application.NewService(bridge)); err != nil {
		t.Fatalf("bindings.Add failed: %v", err)
	}
	const prefix = "github.com/flint-way/app/internal/server.WailsBridge."
	for _, method := range []string{
		"CallAPI", "UploadFiles", "StartChatStream", "StopChatStream", "CallNative", "IsNative",
	} {
		if bindings.Get(&application.CallOptions{MethodName: prefix + method}) == nil {
			t.Fatalf("missing bound method %s%s", prefix, method)
		}
	}

	// 2. 验证 CallAPI 内存内路由（无 HTTP 端口）
	raw, err := bridge.CallAPI(http.MethodGet, "/api/app/state", "")
	if err != nil {
		t.Fatalf("CallAPI GET /api/app/state failed: %v", err)
	}
	var st AppState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("invalid AppState JSON: %v", err)
	}
	if st.Theme != "dark" {
		t.Fatalf("unexpected theme: %q", st.Theme)
	}

	// 3. 验证 UploadFiles
	upRaw, err := bridge.UploadFiles([]UploadFilePayload{
		{Name: "hello.txt", Mime: "text/plain", Base64: base64.StdEncoding.EncodeToString([]byte("hello wails"))},
	})
	if err != nil {
		t.Fatalf("UploadFiles failed: %v", err)
	}
	var upResp struct {
		Files []struct {
			Name string `json:"name"`
			Text string `json:"text"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(upRaw), &upResp); err != nil || len(upResp.Files) != 1 || upResp.Files[0].Text != "hello wails" {
		t.Fatalf("unexpected UploadFiles response: %s (%v)", upRaw, err)
	}

	// 4. 验证 CallNative / IsNative
	if bridge.IsNative() {
		t.Fatalf("expected IsNative false for NoopHost")
	}
	natRes, err := bridge.CallNative("window.state", nil)
	if err != nil || natRes["ok"] != false {
		t.Fatalf("unexpected CallNative result: %+v, err=%v", natRes, err)
	}

	// 5. 验证 EmitNativeEvent 转发到 Wails 事件槽位
	var mu sync.Mutex
	var gotName string
	bridge.SetEmitter(func(name string, data any) {
		mu.Lock()
		gotName = name
		mu.Unlock()
	})
	srv.EmitNativeEvent(NativeEvent{Type: "fs_changed", Data: map[string]any{"tool": "write_file"}})
	mu.Lock()
	defer mu.Unlock()
	if gotName != "native:fs_changed" {
		t.Fatalf("expected native:fs_changed, got %q", gotName)
	}
}
