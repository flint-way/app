package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	agent2 "github.com/flint-way/core/agent"
)

// UploadFilePayload 表示前端通过 Wails IPC 传入的待上传文件。
type UploadFilePayload struct {
	Name   string `json:"name"`
	Mime   string `json:"mime"`
	Base64 string `json:"base64"`
}

// WailsBridge 是暴露给 Wails v3 前端的统一 Go Service，
// 替代本地 HTTP 端口监听、fetch() 与 EventSource/SSE。
type WailsBridge struct {
	srv     *Server
	host    Host
	handler http.Handler

	emitterMu sync.RWMutex
	emitter   func(name string, data any)

	streamMu     sync.Mutex
	streamCancel context.CancelFunc
	streamGen    uint64
}

// NewWailsBridge 创建 Wails v3 服务桥接实例（全程内存内调度，不监听任何 TCP 端口）。
func NewWailsBridge(srv *Server, host Host) *WailsBridge {
	if host == nil {
		host = NoopHost{}
	}
	return &WailsBridge{
		srv:     srv,
		host:    host,
		handler: srv.WithHost(host),
	}
}

// SetEmitter 绑定 Wails 事件推送器（如 app.Event.Emit），并同步给底层 Server。
func (b *WailsBridge) SetEmitter(fn func(name string, data any)) {
	b.emitterMu.Lock()
	b.emitter = fn
	b.emitterMu.Unlock()
	if b.srv != nil {
		b.srv.SetEventSink(fn)
	}
}

func (b *WailsBridge) emit(name string, data any) {
	b.emitterMu.RLock()
	fn := b.emitter
	b.emitterMu.RUnlock()
	if fn != nil {
		fn(name, data)
	}
}

// CallAPI 通过内存内 httptest 路由调用所有 /api/* 业务处理器，无需本地 HTTP 端口。
func (b *WailsBridge) CallAPI(method, path, bodyJSON string) (string, error) {
	if b.handler == nil {
		return "", errors.New("服务尚未就绪")
	}
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		m = http.MethodGet
	}
	var bodyReader io.Reader
	if bodyJSON != "" {
		bodyReader = strings.NewReader(bodyJSON)
	}
	req := httptest.NewRequest(m, path, bodyReader)
	if bodyJSON != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)

	raw := rec.Body.String()
	if rec.Code >= 400 {
		// 错误带 HTTP 状态前缀（"HTTP 404: ..."）：前端 apiJSON
		// 解析出 status 挂到 Error 上、展示文案不变。审批提交
		// 靠它区分 404 已过期（摘卡不恢复）与其它失败（恢复可重试）。
		msg := ""
		var errObj map[string]any
		if json.Unmarshal([]byte(raw), &errObj) == nil {
			if m, ok := errObj["error"].(string); ok && m != "" {
				msg = m
			} else if m, ok := errObj["message"].(string); ok && m != "" {
				msg = m
			}
		}
		if msg == "" {
			msg = strings.TrimSpace(raw)
		}
		if msg == "" {
			msg = http.StatusText(rec.Code)
		}
		// 完整错误体随消息透传（第二行 JSON）：error_code/error_hint/
		// error_detail 等字段前端 apiJSON 解析挂到 ApiError 上展示，
		// 不能只留一句 error 把修复提示吞掉。
		if trimmed := strings.TrimSpace(raw); trimmed != "" && trimmed != msg {
			return "", fmt.Errorf("HTTP %d: %s\n%s", rec.Code, msg, trimmed)
		}
		return "", fmt.Errorf("HTTP %d: %s", rec.Code, msg)
	}
	return raw, nil
}

// UploadFiles 接收前端传入的 base64 文件载荷，校验 20MB 总上限并返回附件 JSON。
func (b *WailsBridge) UploadFiles(files []UploadFilePayload) (string, error) {
	if len(files) == 0 {
		return "", errors.New("没有文件")
	}
	const maxSize = 20 << 20
	type uploadResponse struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		Mime string `json:"mime"`
		Text string `json:"text,omitempty"`
	}
	total := 0
	results := make([]uploadResponse, 0, len(files))
	for _, f := range files {
		rawB64 := f.Base64
		if idx := strings.Index(rawB64, ","); idx >= 0 && strings.HasPrefix(rawB64, "data:") {
			rawB64 = rawB64[idx+1:]
		}
		data, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return "", errors.New("解析上传文件失败: " + err.Error())
		}
		total += len(data)
		if total > maxSize {
			return "", errors.New("上传文件总大小超过 20MB 上限")
		}
		mimeType := strings.TrimSpace(f.Mime)
		if mimeType == "" {
			mimeType = mime.TypeByExtension(filepath.Ext(f.Name))
		}
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		var textContent string
		if len(data) <= 256*1024 && !strings.HasPrefix(mimeType, "image/") && utf8.Valid(data) && !strings.ContainsRune(string(data), '\x00') {
			textContent = string(data)
		}
		results = append(results, uploadResponse{
			URL:  "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
			Name: f.Name,
			Mime: mimeType,
			Text: textContent,
		})
	}
	out, err := json.Marshal(map[string]any{"files": results})
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// StartChatStream 启动后台对话流式执行，通过 Wails Events (chat:*) 实时推送结果。
func (b *WailsBridge) StartChatStream(message string, attachments []agent2.Attachment) error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return errors.New("消息不能为空")
	}
	if b.srv == nil || b.srv.agent == nil {
		return errors.New("Agent 尚未就绪")
	}
	if b.srv.agent.ApiKey == "" || b.srv.agent.BaseUrl == "" || b.srv.agent.Model == "" {
		return errors.New("未配置 BASE_URL / API_KEY / MODEL 环境变量")
	}

	// 跨窗口守卫：已有未取消的 chat 运行（可能在另一窗口）时明确
	// 报错，绝不像旧实现那样先 StopChatStream 误停对方的生成。
	// 已取消的 unwind 中运行放行（停后立即重发排队等锁）。
	if id, cancelled := b.srv.chatRunActive(); id != "" && !cancelled {
		return errors.New("已有对话正在生成中（可能在另一个窗口），请等它完成或先停止")
	}

	ctx, cancel := context.WithCancel(context.Background())
	b.streamMu.Lock()
	b.streamGen++
	gen := b.streamGen
	b.streamCancel = cancel
	b.streamMu.Unlock()

	go func() {
		defer func() {
			cancel()
			b.streamMu.Lock()
			// 只清自己代次的登记，不抹掉后来者的 cancel 句柄。
			if b.streamGen == gen {
				b.streamCancel = nil
			}
			b.streamMu.Unlock()
		}()
		b.srv.runChatStream(ctx, 0, msg, attachments, func(ev string, payload any) {
			b.emit("chat:"+ev, payload)
		})
	}()
	return nil
}

// StopChatStream 中止当前正在进行的流式对话：取消桥接 ctx 的同时
// 硬中断 agent 当前运行（工具执行/审批等待随 ctx 释放），与
// POST /api/chat/stop、铃铛取消走同一条 StopChatRun 路径。
func (b *WailsBridge) StopChatStream() {
	b.streamMu.Lock()
	cancel := b.streamCancel
	b.streamCancel = nil
	b.streamMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if b.srv != nil {
		b.srv.StopChatRun("用户停止")
	}
}

// CallNative 直接把原生能力动作分发给注入的 Wails Host。
func (b *WailsBridge) CallNative(action string, args map[string]any) (map[string]any, error) {
	if strings.TrimSpace(action) == "" {
		return map[string]any{"ok": false, "error": "invalid action"}, nil
	}
	if b.host == nil {
		return map[string]any{"ok": false, "error": ErrNativeUnavailable.Error()}, nil
	}
	res, err := b.host.Call(action, args)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	if res == nil {
		res = map[string]any{}
	}
	if _, ok := res["ok"]; !ok {
		res["ok"] = true
	}
	return res, nil
}

// IsNative 返回原生桌面宿主是否已就绪。
func (b *WailsBridge) IsNative() bool {
	return b.host != nil && b.host.Available()
}
