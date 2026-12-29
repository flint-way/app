package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Windows npx.cmd shim 绕开：含空格授权目录必须作为单个 argv 元素，
// 命令换成 node.exe + npx-cli.js，不经 cmd.exe 二次解析。
func TestBuildStdioCommandWindowsNpxShimBypassSpacePath(t *testing.T) {
	dir := `C:\Program Files\nodejs`
	resolved := dir + `\npx.cmd`
	exists := func(p string) bool {
		return p == winJoin(dir, "node_modules", "npm", "bin", "npx-cli.js") ||
			p == winJoin(dir, "node.exe")
	}
	args := []string{"-y", "@modelcontextprotocol/server-filesystem", `C:\Users\me\My Documents\项目 目录`}
	cmd := buildStdioCommand("windows", resolved, args, exists, func() (string, bool) { return "", false })
	if cmd.Command != `C:\Program Files\nodejs\node.exe` {
		t.Fatalf("command = %q, want node.exe bypass", cmd.Command)
	}
	if len(cmd.Args) != 4 || cmd.Args[3] != args[2] {
		t.Fatalf("args = %#v, space path must stay one argv element", cmd.Args)
	}
	if !strings.HasSuffix(cmd.Args[0], "npx-cli.js") {
		t.Fatalf("args[0] = %q, want npx-cli.js", cmd.Args[0])
	}
	// 非 Windows / 非 shim 不改动。
	plain := buildStdioCommand("darwin", "/usr/local/bin/npx", args, exists, nil)
	if plain.Command != "/usr/local/bin/npx" || len(plain.Args) != 3 {
		t.Fatalf("darwin command mutated: %#v", plain)
	}
	// 找不到 npx-cli.js 时保留原 shim（Go 自身的批处理引号兜底）。
	fallback := buildStdioCommand("windows", resolved, args, func(string) bool { return false }, func() (string, bool) { return "", false })
	if fallback.Command != resolved {
		t.Fatalf("fallback command = %q, want original shim", fallback.Command)
	}
}

func TestValidateAuthorizedDirCases(t *testing.T) {
	tmp := t.TempDir()
	spaceDir := filepath.Join(tmp, "My Documents 项目")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := validateAuthorizedDir(spaceDir); err != nil {
		t.Fatalf("space dir should be valid: %v", err)
	}
	for _, tc := range []struct{ name, dir string }{
		{"empty", ""},
		{"dot", "."},
		{"relative", "relative/dir"},
		{"missing", filepath.Join(tmp, "不存在的目录")},
		{"file", filepath.Join(tmp, "file.txt")},
	} {
		if tc.name == "file" {
			_ = os.WriteFile(tc.dir, []byte("x"), 0o644)
		}
		err := validateAuthorizedDir(tc.dir)
		se := asMCPStartError(err)
		if err == nil || se.Code != "invalid_dir" || se.Hint == "" {
			t.Fatalf("%s: err = %v, want invalid_dir with hint", tc.name, err)
		}
		if strings.Contains(se.Error(), "transport closed") {
			t.Fatalf("%s: error must be human, got %q", tc.name, se.Error())
		}
	}
}

func TestValidateStdioSpecAndPresetRepair(t *testing.T) {
	tmp := t.TempDir()
	// 空目录参数（包名后无目录）。
	sp := MCPServerSpec{PresetID: "documents", Command: "npx",
		Args: []string{"-y", "@modelcontextprotocol/server-filesystem"}}
	if se := asMCPStartError(validateStdioSpec(sp)); se.Code != "invalid_dir" {
		t.Fatalf("no dir: code = %q", se.Code)
	}
	// "." 占位 + 预设修复为 fallback。
	sp.Args = append(sp.Args, ".")
	if !repairPresetFilesystemDirs(&sp, tmp) || sp.Args[len(sp.Args)-1] != tmp {
		t.Fatalf("repair failed: %#v", sp.Args)
	}
	if err := validateStdioSpec(sp); err != nil {
		t.Fatalf("after repair should validate: %v", err)
	}
	// 已删除目录修复。
	sp.Args[len(sp.Args)-1] = filepath.Join(tmp, "gone")
	if !repairPresetFilesystemDirs(&sp, tmp) {
		t.Fatal("missing dir should be repaired for preset")
	}
	// 非预设不自动改用户配置。
	custom := MCPServerSpec{Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-filesystem", "."}}
	if repairPresetFilesystemDirs(&custom, tmp) {
		t.Fatal("custom spec must not be auto-repaired")
	}
	if se := asMCPStartError(validateStdioSpec(custom)); se.Code != "invalid_dir" {
		t.Fatalf("custom dot dir: code = %q", se.Code)
	}
	// defaultAuthorizedDir：工作区失效时回退家目录链，最终非空（测试机有家目录）。
	if got := defaultAuthorizedDir(filepath.Join(tmp, "gone")); got == "" {
		t.Fatal("defaultAuthorizedDir should fall back to Documents/home")
	}
	if got := defaultAuthorizedDir(tmp); got != tmp {
		t.Fatalf("defaultAuthorizedDir(workdir) = %q", got)
	}
}

func TestMissingRuntimeHumanError(t *testing.T) {
	for cmd, want := range map[string]string{
		"npx": "Node.js", "node": "Node.js", "uvx": "uv", "whatever": "PATH",
	} {
		se := asMCPStartError(missingRuntimeError(cmd))
		if se.Code != "missing_runtime" || !strings.Contains(se.Error(), want) {
			t.Fatalf("%s: %q code=%q", cmd, se.Error(), se.Code)
		}
	}
}

func TestClassifyStdioFailure(t *testing.T) {
	sp := MCPServerSpec{PresetID: "documents", Command: "npx",
		Args: []string{"-y", "@modelcontextprotocol/server-filesystem", `C:\My Docs`}}
	cmd := stdioCommand{Command: `C:\Program Files\nodejs\node.exe`, Args: sp.Args}
	cause := errors.New("mcp: stdio initialize: transport error: transport closed")

	cases := []struct{ stderr, code string }{
		{"Error: Directory does not exist: C:\\My", "invalid_dir"},
		{"npm error code ENOTFOUND registry.npmjs.org", "network"},
		{"npm error code E404 404 Not Found", "package_not_found"},
		{"Error: EACCES: permission denied", "permission"},
		{"另一个程序正在使用此文件，进程无法访问。", "file_busy"},
		{"Error: Cannot find module 'x'", "runtime_broken"},
		{"some opaque crash", "child_exit"},
		{"", "child_exit"},
	}
	for _, tc := range cases {
		se := classifyStdioFailure(sp, cmd, cause, tc.stderr, "probe note")
		if se.Code != tc.code {
			t.Fatalf("stderr %q: code=%q want %q (%s)", tc.stderr, se.Code, tc.code, se.Error())
		}
		if se.Hint == "" || !strings.Contains(se.Detail, "transport closed") {
			t.Fatalf("stderr %q: hint/detail missing: %+v", tc.stderr, se)
		}
		if strings.HasPrefix(se.Error(), "mcp: stdio initialize") {
			t.Fatalf("error must lead with human reason, got %q", se.Error())
		}
	}
	// stderr 原文进 detail 供前端日志区展示。
	se := classifyStdioFailure(sp, cmd, cause, "line1\nfatal: boom", "")
	if !strings.Contains(se.Detail, "fatal: boom") {
		t.Fatalf("detail missing stderr: %q", se.Detail)
	}
}

// GBK 字节（中文 Windows 代码页 936）必须解码为正确中文，禁止乱码进 UI。
func TestDecodeConsoleOutputGBK(t *testing.T) {
	gbk := []byte{0xc1, 0xed, 0xd2, 0xbb, 0xb8, 0xf6, 0xb3, 0xcc, 0xd0, 0xf2,
		0xd5, 0xfd, 0xd4, 0xda, 0xca, 0xb9, 0xd3, 0xc3, 0xb4, 0xcb, 0xce,
		0xc4, 0xbc, 0xfe, 0xa3, 0xac, 0xbd, 0xf8, 0xb3, 0xcc, 0xce, 0xde,
		0xb7, 0xa8, 0xb7, 0xc3, 0xce, 0xca, 0xa1, 0xa3}
	want := "另一个程序正在使用此文件，进程无法访问。"
	if got := decodeConsoleOutput(gbk); got != want {
		t.Fatalf("GBK decode = %q, want %q", got, want)
	}
	if !isFileBusyOutput(decodeConsoleOutput(gbk)) {
		t.Fatal("decoded busy message must be recognized")
	}
	// UTF-8 原样、混合英文日志原样。
	if got := decodeConsoleOutput([]byte("downloading uv 0.14.0\n安装完成")); got != "downloading uv 0.14.0\n安装完成" {
		t.Fatalf("utf8 passthrough = %q", got)
	}
}

// uv 安装：已有可用 uv 直接复用，绝不跑安装器。
func TestInstallUVReuseSkipsInstaller(t *testing.T) {
	ran := 0
	p, err := installUVWithDeps(context.Background(), uvInstallDeps{
		reuse:      func(context.Context) (string, bool) { return `C:\Users\me\.local\bin\uv.exe`, true },
		run:        func(context.Context, string) (string, error) { ran++; return "", errors.New("should not run") },
		sleep:      func(context.Context, time.Duration) error { return nil },
		managedDir: func() string { return "" },
	})
	if err != nil || ran != 0 || !strings.HasSuffix(p, "uv.exe") {
		t.Fatalf("reuse: p=%q err=%v ran=%d", p, err, ran)
	}
}

// uv 安装：目标被占用 -> 等待重试 -> 仍占用 -> 改装自管目录绕开。
func TestInstallUVBusyRetryThenManagedDir(t *testing.T) {
	old := uvBusyRetryDelays
	uvBusyRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { uvBusyRetryDelays = old }()

	managed := t.TempDir()
	var runs []string
	reuseCalls := 0
	p, err := installUVWithDeps(context.Background(), uvInstallDeps{
		reuse: func(context.Context) (string, bool) {
			reuseCalls++
			// 自管目录装好后才探测得到。
			if len(runs) > 0 && runs[len(runs)-1] == managed {
				return filepath.Join(managed, "uvx"), true
			}
			return "", false
		},
		run: func(_ context.Context, dir string) (string, error) {
			runs = append(runs, dir)
			if dir == managed {
				return "installed", nil
			}
			return "downloading uv\n另一个程序正在使用此文件，进程无法访问。", errors.New("exit status 1")
		},
		sleep:      func(context.Context, time.Duration) error { return nil },
		managedDir: func() string { return managed },
	})
	if err != nil {
		t.Fatalf("busy-then-managed should succeed: %v", err)
	}
	if len(runs) != 4 { // 首次 + 2 次占用重试 + 自管目录
		t.Fatalf("runs = %#v, want 3 default attempts then managed", runs)
	}
	if p != filepath.Join(managed, "uvx") {
		t.Fatalf("path = %q", p)
	}
}

// uv 安装：占用且自管目录也失败 -> 人话 uv_busy，详情已解码无乱码。
func TestInstallUVBusyHumanError(t *testing.T) {
	old := uvBusyRetryDelays
	uvBusyRetryDelays = []time.Duration{time.Millisecond}
	defer func() { uvBusyRetryDelays = old }()

	_, err := installUVWithDeps(context.Background(), uvInstallDeps{
		reuse: func(context.Context) (string, bool) { return "", false },
		run: func(context.Context, string) (string, error) {
			return "uv.exe is being used by another process", errors.New("exit status 1")
		},
		sleep:      func(context.Context, time.Duration) error { return nil },
		managedDir: func() string { return t.TempDir() },
	})
	se := asMCPStartError(err)
	if se.Code != "uv_busy" || !strings.Contains(se.Error(), "关闭") {
		t.Fatalf("err = %v code=%q", err, se.Code)
	}
}

// uv 安装互斥：并发调用只真正安装一次（后到者复检复用）。
// 直接测 installUVWithDeps 的调用方契约需经 installUVRuntime 的锁；
// 这里用同样的锁模式验证「锁内复检」语义不重复安装。
func TestInstallUVMutexSingleInstall(t *testing.T) {
	var installed atomic.Bool
	var installCount atomic.Int32
	deps := uvInstallDeps{
		reuse: func(context.Context) (string, bool) {
			if installed.Load() {
				return "/fake/uvx", true
			}
			return "", false
		},
		run: func(context.Context, string) (string, error) {
			installCount.Add(1)
			time.Sleep(20 * time.Millisecond)
			installed.Store(true)
			return "ok", nil
		},
		sleep:      func(context.Context, time.Duration) error { return nil },
		managedDir: func() string { return "" },
	}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			uvInstallMu.Lock()
			defer uvInstallMu.Unlock()
			if _, err := installUVWithDeps(context.Background(), deps); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if installCount.Load() != 1 {
		t.Fatalf("installer ran %d times, want exactly 1", installCount.Load())
	}
}

// 诊断探针：子进程 stderr 被捕获（用测试二进制自身作假子进程）。
func TestProbeStdioFailureCapturesStderr(t *testing.T) {
	if os.Getenv("MCP_PROBE_HELPER") == "1" {
		fmt.Fprintln(os.Stderr, "fatal: authorized directory does not exist")
		os.Exit(3)
	}
	old := mcpProbeTimeout
	mcpProbeTimeout = 10 * time.Second
	defer func() { mcpProbeTimeout = old }()

	cmd := stdioCommand{Command: os.Args[0], Args: []string{"-test.run=TestProbeStdioFailureCapturesStderr"}}
	stderrText, note := probeStdioFailure(context.Background(), cmd, []string{"MCP_PROBE_HELPER=1"})
	if !strings.Contains(stderrText, "authorized directory does not exist") {
		t.Fatalf("stderr = %q note=%q", stderrText, note)
	}
}

// 安装自检结果结构化返回。
func TestSelfCheckFromStart(t *testing.T) {
	ok := selfCheckFromStart(MCPServerStatus{ToolsCount: 7}, nil)
	if !ok.Checked || !ok.OK || ok.ToolsCount != 7 {
		t.Fatalf("ok check = %+v", ok)
	}
	bad := selfCheckFromStart(MCPServerStatus{}, &mcpStartError{
		Code: "invalid_dir", Message: "授权目录不存在", Hint: "选目录后重连",
	})
	if !bad.Checked || bad.OK || bad.ErrorCode != "invalid_dir" || bad.ErrorHint == "" {
		t.Fatalf("bad check = %+v", bad)
	}
}

// 集成：预设授权目录为 "." 时，启动前自动修复为工作区并持久化；
// 随后因命令不存在报人话 missing_runtime，状态里带 code/hint。
func TestStartMCPServerPresetDirRepairAndHumanError(t *testing.T) {
	srv := newMCPPersonalTestServer(t)
	work := t.TempDir()
	srv.setWorkDir(work)
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs["preset_documents"] = MCPServerSpec{
		ID: "preset_documents", Name: "个人文档与目录 (Filesystem MCP)",
		PresetID: "documents", Transport: "stdio",
		Command: "flintway-nonexistent-runtime-xyz",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", "."},
	}
	srv.saveMCPLocked()
	srv.mcpMu.Unlock()

	st, err := srv.startMCPServer(context.Background(), "preset_documents")
	if err == nil {
		t.Fatal("expected start failure for missing runtime")
	}
	if st.ErrorCode != "missing_runtime" || st.ErrorHint == "" {
		t.Fatalf("status error fields = %+v", st)
	}
	if strings.Contains(st.Error, "transport closed") {
		t.Fatalf("error must be human: %q", st.Error)
	}
	srv.mcpMu.Lock()
	got := srv.mcpSpecs["preset_documents"].Args
	srv.mcpMu.Unlock()
	if got[len(got)-1] != work {
		t.Fatalf("preset dir not repaired+persisted: %#v want last=%q", got, work)
	}
	// 健康视图同样带结构化错误。
	views := srv.mcpHealthViews()
	found := false
	for _, v := range views {
		if v.ID == "preset_documents" {
			found = true
			if v.ErrorCode != "missing_runtime" || v.Health.LastErrorCode != "missing_runtime" {
				t.Fatalf("health view error fields = %+v / %+v", v, v.Health)
			}
		}
	}
	if !found {
		t.Fatal("health view missing preset_documents")
	}
}
