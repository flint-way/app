package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flint-way/core/localtools"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Host 是宿主能力的统一抽象。三端各自注入实现：
//   - Desktop：cmd/desktop 的 desktopHost，调 Wails 窗口与原生目录对话框；
//   - Web：NoopHost，Available=false，Call 返回明确错误（而非 404）；
//   - CLI：无前端，不注入。
//
// 统一后三端共用同一套 /api/native/* 端点语义，前端不再靠 HTTP 404 猜能力。
type Host interface {
	Available() bool
	Call(action string, args map[string]any) (map[string]any, error)
}

// WorkspaceChangeListener 是 Host 的可选扩展：宿主可监听工作区切换
// （桌面端用来记住上次工作区，Web 端 NoopHost 不实现）。
type WorkspaceChangeListener interface {
	OnWorkspaceChange(path string)
}

// ErrNativeUnavailable 是 NoopHost.Call 返回的标准错误。
var ErrNativeUnavailable = errors.New("native host unavailable: 当前为 Web 沙箱端")

// NoopHost 用于 Web 端：声明原生能力不可用，并给出明确 JSON 响应。
type NoopHost struct{}

func (NoopHost) Available() bool { return false }

func (NoopHost) Call(string, map[string]any) (map[string]any, error) {
	return nil, ErrNativeUnavailable
}

// WithHost 在统一 HTTP 服务前包装一层宿主桥：
//
//	GET  /api/native/ping      -> {"native": bool}，恒 200（Web 端也有端点，只是 false）
//	POST /api/native/call      -> action 分发给注入的 Host
//	GET  /api/workspace/browse -> 服务工作端目录列表（Web 端自绘目录选择器用）
//	POST /api/workspace/change -> 切换工作区目录并同步 server 视图
//	其余请求原样透传给 s.Handler()
//
// 注意：本方法不修改 s.Handler() 的任何路由，因此与 server.go 的并行开发完全解耦。
func (s *Server) WithHost(h Host) http.Handler {
	if h == nil {
		h = NoopHost{}
	}
	s.host.Store(hostBox{h: h})
	// server.New 默认把工作区记为进程 cwd；若 bootstrap 选项已指定其他目录，先对齐。
	s.syncWorkDirFromAgent()
	s.initWorkspaceProjects()
	next := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/native/ping":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET required"})
				return
			}
			writeNativeJSON(w, http.StatusOK, map[string]any{"native": h.Available()})
			return
		case "/api/native/call":
			serveNativeCall(w, r, h)
			return
		case "/api/native/events":
			s.serveNativeEvents(w, r)
			return
		case "/api/desktop/exec":
			s.serveDesktopExec(w, r)
			return
		case "/api/workspace/browse":
			s.serveWorkspaceBrowse(w, r)
			return
		case "/api/workspace/projects":
			s.serveWorkspaceProjects(w, r)
			return
		case "/api/workspace/change":
			s.serveWorkspaceChange(w, r, h)
			return
		case "/api/workspace/remove":
			s.serveWorkspaceRemove(w, r)
			return
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func writeNativeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func serveNativeCall(w http.ResponseWriter, r *http.Request, h Host) {
	if r.Method != http.MethodPost {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var req struct {
		Action string         `json:"action"`
		Args   map[string]any `json:"args"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Action == "" {
		writeNativeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid action"})
		return
	}
	res, err := h.Call(req.Action, req.Args)
	if err != nil {
		// 业务失败用 200 + ok:false，前端 apiJSON 不抛错、能拿到 error 文案
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if res == nil {
		res = map[string]any{}
	}
	if _, ok := res["ok"]; !ok {
		res["ok"] = true
	}
	writeNativeJSON(w, http.StatusOK, res)
}

// ---------------------------------------------------------------------------
// 工作区目录选择（Web / Desktop 共用）
//
// 桌面端 workspace.pick 由 Wails 弹原生目录对话框拿到路径；Web 端浏览器无法打开
// 系统对话框，因此改由服务端列目录、前端自绘选择器。两边最终都调用同一个
// /api/workspace/change，把目录交给 core 的 ChangeWorkDir 钩子并同步本层视图
// （s.workDir 供 /api/meta，s.sandbox.WorkDir 供 /api/fs/*）。
// ---------------------------------------------------------------------------

type wsDirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type wsShortcut struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// resolveUserPath 展开 ~ 并转成绝对路径。
func resolveUserPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("目录不能为空")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if raw == "~" {
				raw = home
			} else {
				raw = filepath.Join(home, raw[2:])
			}
		}
	}
	return filepath.Abs(raw)
}

// workspaceRoots 返回快捷位置：主目录、当前工作区、各盘符（Windows）或根目录。
func (s *Server) workspaceRoots() []wsShortcut {
	roots := make([]wsShortcut, 0, 8)
	seen := make(map[string]bool, 8)
	add := func(name, p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if seen[key] {
			return
		}
		seen[key] = true
		roots = append(roots, wsShortcut{Name: name, Path: clean})
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add("主目录", home)
	}
	if wd := s.currentWorkDir(); wd != "" {
		add("当前工作区", wd)
	}
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			drive := string(c) + ":\\"
			if info, err := os.Stat(drive); err == nil && info.IsDir() {
				add(string(c)+":", drive)
			}
		}
	} else {
		add("/", "/")
	}
	return roots
}

// serveWorkspaceBrowse 列出目标目录下的子目录，供 Web 端目录选择器使用。
// 业务失败沿用桥接口径：200 + {"ok":false,"error":...}。
func (s *Server) serveWorkspaceBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET required"})
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("path"))
	if raw == "" {
		if wd := s.currentWorkDir(); wd != "" {
			raw = wd
		} else {
			raw = "."
		}
	}
	abs, err := resolveUserPath(raw)
	if err != nil {
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "无法读取目录: " + abs})
		return
	}
	dirs := make([]wsDirEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		// 跳过隐藏目录（.git/.idea…）与 Windows 系统目录（$RECYCLE.BIN 等）
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		dirs = append(dirs, wsDirEntry{Name: name, Path: filepath.Join(abs, name)})
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	parent := filepath.Dir(abs)
	if parent == abs {
		parent = ""
	}
	writeNativeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"path":   abs,
		"parent": parent,
		"dirs":   dirs,
		"roots":  s.workspaceRoots(),
	})
}

// serveWorkspaceChange 把前端选中的目录应用到运行时工作区。
func (s *Server) syncWorkDirFromAgent() {
	if s.agent == nil || s.agent.WorkDir == "" {
		return
	}
	s.setWorkDir(s.agent.WorkDir)
}

func (s *Server) serveWorkspaceChange(w http.ResponseWriter, r *http.Request, h Host) {
	if r.Method != http.MethodPost {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeNativeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少 path"})
		return
	}
	if s.agent == nil || s.agent.ChangeWorkDir == nil {
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "当前核心未提供工作区切换能力"})
		return
	}
	abs, err := s.agent.ChangeWorkDir(req.Path)
	if err != nil {
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// 同步本层视图：/api/meta 的 workdir 与 /api/fs/* 的沙箱根目录
	s.setWorkDir(abs)
	s.rememberWorkspace(abs)
	if l, ok := h.(WorkspaceChangeListener); ok {
		l.OnWorkspaceChange(abs)
	}
	writeNativeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": abs})
}

// ---------------------------------------------------------------------------
// 最近项目（工作区）列表：侧栏「项目」分区用，Web / Desktop 共用。
// 持久化到用户配置目录 flintway/projects.json；当前工作区始终排在首位。
// ---------------------------------------------------------------------------

type wsProject struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func workspaceProjectsFile() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "flintway", "projects.json")
}

func (s *Server) initWorkspaceProjects() {
	s.projMu.Lock()
	s.loadProjectsLocked()
	s.projMu.Unlock()
}

// saveWorkspaceProjectsLocked 把当前项目列表原子落盘。必须先 load：
// 未加载时 s.projects 为 nil，旧实现会把 {"projects":null} 写回覆盖真数据。
// 调用方不得持有 wsMu（loadProjectsLocked 内部取 wsMu 同步旧视图）。
func (s *Server) saveWorkspaceProjectsLocked() error {
	s.projMu.Lock()
	defer s.projMu.Unlock()
	s.loadProjectsLocked()
	return s.saveProjectsLocked()
}

// rememberWorkspace 记录一次显式的工作区切换（旧版 /api/workspace/change）。
//
// 重要：切换工作区不再自动建项目。旧逻辑每切到一个目录就按目录名建一个
// 项目（切过 app/web/server 就冒出同名项目、两个 server），新用户也因此
// 一打开就有「默认项目」。现在项目只能由用户显式新建（/api/projects）；
// 切换到的目录若正好绑在已有项目上，就把该项目标为当前并视为显式授权，
// 否则当前项目为空，工作区只是工作区。
func (s *Server) rememberWorkspace(abs string) {
	abs = filepath.Clean(strings.TrimSpace(abs))
	if abs == "" {
		return
	}
	now := time.Now().Unix()
	s.projMu.Lock()
	s.loadProjectsLocked()
	if existing := s.findProjectByPathLocked(abs); existing != nil {
		existing.UpdatedAt = now
		// 用户主动切换到这个目录 = 显式授权
		existing.PathAuthorized = true
		existing.NeedsReauth = false
		s.activeProjectID = existing.ID
		s.saveProjectsLocked()
	} else {
		s.activeProjectID = ""
	}
	paths := make([]string, 0, len(s.projects))
	for _, proj := range s.projects {
		if proj.Path != "" {
			paths = append(paths, proj.Path)
		}
	}
	s.projMu.Unlock()

	s.wsMu.Lock()
	s.wsLoaded = true
	s.wsProjects = paths
	s.wsMu.Unlock()
}

func (s *Server) workspaceProjectList() []wsProject {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	out := make([]wsProject, 0, len(s.wsProjects))
	for _, p := range s.wsProjects {
		name := filepath.Base(p)
		if name == "." || name == string(filepath.Separator) || name == "" {
			name = p
		}
		out = append(out, wsProject{Name: name, Path: p})
	}
	return out
}

func (s *Server) serveWorkspaceProjects(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET required"})
		return
	}
	writeNativeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"current":  s.currentWorkDir(),
		"projects": s.workspaceProjectList(),
	})
}

func (s *Server) serveWorkspaceRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeNativeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少 path"})
		return
	}
	abs, err := resolveUserPath(req.Path)
	if err != nil {
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.wsMu.Lock()
	if s.workDir != "" && strings.EqualFold(filepath.Clean(s.workDir), abs) {
		s.wsMu.Unlock()
		writeNativeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "当前工作区不能从列表移除"})
		return
	}
	next := make([]string, 0, len(s.wsProjects))
	for _, p := range s.wsProjects {
		if strings.EqualFold(p, abs) {
			continue
		}
		next = append(next, p)
	}
	s.wsProjects = next
	s.wsMu.Unlock()
	if err := s.saveWorkspaceProjectsLocked(); err != nil {
		writeNativeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存项目失败：" + err.Error()})
		return
	}
	writeNativeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"current":  s.currentWorkDir(),
		"projects": s.workspaceProjectList(),
	})
}

// NativeEvent 是由桌面宿主或工作区监听器推送到前端 SSE 的原生事件。
type NativeEvent struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data,omitempty"`
}

// RawNativeEvent 是保留原始 JSON 负载的原生事件（用于结构体负载，如 dryrun 事务事件）。
type RawNativeEvent struct {
	Type    string
	Payload []byte
}

// EmitNativeEvent 向所有已订阅前端客户端广播事件（同时支持 SSE 订阅与 Wails 事件）。
func (s *Server) EmitNativeEvent(ev NativeEvent) {
	s.emitNativeRaw(RawNativeEvent{Type: ev.Type, Payload: marshalNative(ev.Data)})
	s.emitWailsEvent("native:"+ev.Type, ev.Data)
}

func marshalNative(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// EmitNativeRaw 向前端广播预序列化负载（同时支持 SSE 订阅与 Wails 事件）。
func (s *Server) EmitNativeRaw(ev RawNativeEvent) {
	s.emitNativeRaw(ev)
	var decoded any
	if len(ev.Payload) > 0 && json.Unmarshal(ev.Payload, &decoded) == nil {
		s.emitWailsEvent("native:"+ev.Type, decoded)
	} else {
		s.emitWailsEvent("native:"+ev.Type, map[string]any{})
	}
}

func (s *Server) emitNativeRaw(ev RawNativeEvent) {
	s.nativeEvMu.Lock()
	defer s.nativeEvMu.Unlock()
	for _, ch := range s.nativeSubs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) workspaceFingerprint() string {
	wd := s.currentWorkDir()
	if wd == "" {
		return ""
	}
	var b strings.Builder
	for _, rel := range []string{".git/index", ".git/HEAD", "."} {
		if st, err := os.Stat(filepath.Join(wd, rel)); err == nil {
			fmt.Fprintf(&b, "%s:%d;", rel, st.ModTime().UnixNano())
		}
	}
	if entries, err := os.ReadDir(wd); err == nil {
		limit := len(entries)
		if limit > 40 {
			limit = 40
		}
		for i := 0; i < limit; i++ {
			if info, err := entries[i].Info(); err == nil {
				fmt.Fprintf(&b, "%s:%d;", entries[i].Name(), info.ModTime().UnixNano())
			}
		}
	}
	return b.String()
}

func (s *Server) serveNativeEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET required"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	id := s.nativeSubSeq.Add(1)
	ch := make(chan RawNativeEvent, 16)
	s.nativeEvMu.Lock()
	if s.nativeSubs == nil {
		s.nativeSubs = make(map[uint64]chan RawNativeEvent)
	}
	s.nativeSubs[id] = ch
	s.nativeEvMu.Unlock()
	defer func() {
		s.nativeEvMu.Lock()
		delete(s.nativeSubs, id)
		s.nativeEvMu.Unlock()
	}()

	lastFP := s.workspaceFingerprint()
	ticker := time.NewTicker(2500 * time.Millisecond)
	defer ticker.Stop()

	// 写 deadline：慢/失效客户端不让本 goroutine 无限卡在 socket 写上
	// （生产者侧 emitNativeRaw 本就是有界非阻塞丢弃）。
	rc := http.NewResponseController(w)
	writeFrame := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !writeFrame("event: ready\ndata: {}\n\n") {
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			payload := ev.Payload
			if len(payload) == 0 {
				payload = []byte("{}")
			}
			if !writeFrame("event: %s\ndata: %s\n\n", ev.Type, payload) {
				return
			}
		case <-ticker.C:
			fp := s.workspaceFingerprint()
			if fp != "" && fp != lastFP {
				lastFP = fp
				if !writeFrame("event: fs_changed\ndata: {\"source\":\"watcher\"}\n\n") {
					return
				}
			}
		}
	}
}

func (s *Server) serveDesktopExec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeNativeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	if s.mode != "desktop" {
		writeNativeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "内嵌终端仅在桌面端可用"})
		return
	}
	var req struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeNativeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "JSON 解析失败"})
		return
	}
	cmdText := strings.TrimSpace(req.Command)
	if cmdText == "" {
		writeNativeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "命令不能为空"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command", cmdText)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", cmdText)
	}
	if wd := s.currentWorkDir(); wd != "" {
		cmd.Dir = wd
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// 超时整树强杀（Windows Job Object / Unix 进程组），
	// 防孙进程孤儿与握管道悬挂。
	tree := localtools.PrepareProcessTree(cmd)
	cmd.WaitDelay = 2 * time.Second
	start := time.Now()
	err := cmd.Start()
	if err == nil {
		_ = tree.Attach()
		err = cmd.Wait()
		tree.Release()
	}
	durMs := time.Since(start).Milliseconds()

	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	writeNativeJSON(w, http.StatusOK, map[string]any{
		"ok":          err == nil,
		"stdout":      stdout.String(),
		"stderr":      stderr.String(),
		"exit_code":   exitCode,
		"duration_ms": durMs,
	})
}
