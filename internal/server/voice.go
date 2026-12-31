package server

// 语音输入/朗读后端：复用当前模型供应商的 OpenAI 兼容 audio 接口
// （与聊天同一 BaseURL/APIKey，见 image_tool.go 同口径；可用
// VOICE_BASE_URL / VOICE_API_KEY 单独指定语音供应商）。
//   - POST /api/voice/transcribe  录音 base64 → /audio/transcriptions
//   - POST /api/voice/speech      文本 → /audio/speech，返回音频 base64
//     （Wails 桥是 JSON 文本通道，二进制走 base64）
// 供应商不支持时返回人话错误 + 降级建议（系统听写 / 换供应商），
// 绝不静默失败。模型可用 STT_MODEL / TTS_MODEL（或 VOICE_* 前缀）覆盖。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	voiceMaxAudioBytes = 25 << 20 // OpenAI transcriptions 上限
	voiceMaxTextRunes  = 4096     // OpenAI speech 输入上限
)

type voiceConfig struct {
	baseURL   string
	apiKey    string
	chatModel string
}

func (s *Server) voiceConfig() voiceConfig {
	cfg := voiceConfig{
		baseURL: strings.TrimSpace(os.Getenv("VOICE_BASE_URL")),
		apiKey:  strings.TrimSpace(os.Getenv("VOICE_API_KEY")),
	}
	if s != nil && s.agent != nil {
		cfg.chatModel = s.agent.Model
		if cfg.baseURL == "" {
			cfg.baseURL = s.agent.BaseUrl
		}
		if cfg.apiKey == "" {
			cfg.apiKey = s.agent.ApiKey
		}
	}
	return cfg
}

var voiceVersionSuffix = regexp.MustCompile(`(?i)/v\d+[a-z]*$`)

// audioEndpoint 把供应商 BaseURL 归一为 /audio/<kind> 完整地址，
// 兼容写到主机根、含 /v1、或误写到 /chat/completions（同 imagesEndpoint）。
func audioEndpoint(baseURL, kind string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(base), "/chat/completions") {
		base = strings.TrimSuffix(base[:len(base)-len("/chat/completions")], "/")
	}
	if base == "" {
		base = "https://api.openai.com/v1"
	} else if !voiceVersionSuffix.MatchString(base) {
		base += "/v1"
	}
	return base + "/audio/" + kind
}

func voiceHost(baseURL string) string {
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		return u.Host
	}
	return baseURL
}

// voicePrecheck 拦截注定失败的配置，返回人话错误（"" 表示可继续）。
func voicePrecheck(cfg voiceConfig, kind string) string {
	what := "语音识别"
	if kind == "speech" {
		what = "朗读"
	}
	if strings.TrimSpace(cfg.baseURL) == "" && strings.TrimSpace(cfg.chatModel) == "" {
		return fmt.Sprintf("还没配置模型供应商，%s用不了。先到设置→模型里配好供应商与密钥；语音输入也可以先用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）。", what)
	}
	if strings.Contains(voiceHost(cfg.baseURL), "anthropic.com") {
		return fmt.Sprintf("当前供应商是 Anthropic 原生接口，它没有语音接口，%s用不了。"+
			"建议：在设置→模型里换 OpenAI 或其兼容网关（支持 /audio 接口），或单独给语音配 VOICE_BASE_URL / VOICE_API_KEY；"+
			"语音输入也可以先用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）。", what)
	}
	return ""
}

func voiceHTTPError(status int, body []byte, kind, model, host string) string {
	what := "语音识别"
	suggest := "建议：换一个支持语音的供应商/模型（识别如 whisper-1、gpt-4o-transcribe），或先用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）把话打进输入框。"
	if kind == "speech" {
		what = "朗读"
		suggest = "建议：换一个支持朗读的供应商/模型（如 tts-1、gpt-4o-mini-tts），或单独给语音配 VOICE_BASE_URL / VOICE_API_KEY。"
	}
	raw := truncateRunes(strings.TrimSpace(string(body)), 300)
	switch {
	case status == http.StatusNotFound || status == http.StatusBadRequest || status == http.StatusUnprocessableEntity || status == http.StatusMethodNotAllowed:
		return fmt.Sprintf("当前供应商（%s）不支持用模型「%s」%s（HTTP %d），聊天模型通常不能做语音。%s 原始错误：%s",
			host, model, what, status, suggest, raw)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Sprintf("%s被供应商拒绝（HTTP %d，%s）：API Key 无效或该 Key 没有语音模型权限。%s 原始错误：%s",
			what, status, host, suggest, raw)
	case status == http.StatusTooManyRequests:
		return fmt.Sprintf("%s被限流（HTTP 429，%s）：稍等一会儿再试，或换一个供应商。原始错误：%s", what, host, raw)
	default:
		return fmt.Sprintf("%s失败（HTTP %d，供应商 %s，模型 %s）。%s 原始错误：%s", what, status, host, model, suggest, raw)
	}
}

func sttModel(reqModel, chatModel string) string {
	if m := strings.TrimSpace(reqModel); m != "" {
		return m
	}
	for _, env := range []string{"STT_MODEL", "VOICE_STT_MODEL"} {
		if m := strings.TrimSpace(os.Getenv(env)); m != "" {
			return m
		}
	}
	lower := strings.ToLower(chatModel)
	if strings.Contains(lower, "whisper") || strings.Contains(lower, "transcribe") {
		return chatModel
	}
	return "whisper-1"
}

func ttsModel(reqModel, chatModel string) string {
	if m := strings.TrimSpace(reqModel); m != "" {
		return m
	}
	for _, env := range []string{"TTS_MODEL", "VOICE_TTS_MODEL"} {
		if m := strings.TrimSpace(os.Getenv(env)); m != "" {
			return m
		}
	}
	lower := strings.ToLower(chatModel)
	if strings.Contains(lower, "tts") || strings.Contains(lower, "speech") {
		return chatModel
	}
	return "tts-1"
}

func audioFilename(mimeType, given string) string {
	if strings.TrimSpace(given) != "" {
		return given
	}
	ext := "webm"
	switch {
	case strings.Contains(mimeType, "mp4"), strings.Contains(mimeType, "m4a"):
		ext = "m4a"
	case strings.Contains(mimeType, "ogg"):
		ext = "ogg"
	case strings.Contains(mimeType, "wav"):
		ext = "wav"
	case strings.Contains(mimeType, "mpeg"), strings.Contains(mimeType, "mp3"):
		ext = "mp3"
	case strings.Contains(mimeType, "flac"):
		ext = "flac"
	}
	return "voice." + ext
}

type voiceTranscribeRequest struct {
	AudioBase64 string `json:"audio_base64"`
	MimeType    string `json:"mime_type"`
	Filename    string `json:"filename"`
	Language    string `json:"language"`
	Model       string `json:"model"`
}

// handleVoiceTranscribe 录音 → 文字。失败一律 {error: 人话}，前端 toast 展示。
func (s *Server) handleVoiceTranscribe(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 40<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "读取录音失败，请重试"})
		return
	}
	var req voiceTranscribeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式不对（需要 audio_base64）"})
		return
	}
	audio, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.AudioBase64))
	if err != nil || len(audio) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没收到录音数据。检查麦克风权限后重新录一遍，或用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）"})
		return
	}
	if len(audio) > voiceMaxAudioBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "录音太长了（超过 25MB 上限）。分段录，或用系统听写"})
		return
	}
	cfg := s.voiceConfig()
	if msg := voicePrecheck(cfg, "transcribe"); msg != "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": msg})
		return
	}
	model := sttModel(req.Model, cfg.chatModel)

	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	part, err := mw.CreateFormFile("file", audioFilename(req.MimeType, req.Filename))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "组装录音请求失败，请重试"})
		return
	}
	_, _ = part.Write(audio)
	_ = mw.WriteField("model", model)
	if lang := strings.TrimSpace(req.Language); lang != "" {
		_ = mw.WriteField("language", lang)
	}
	_ = mw.WriteField("response_format", "json")
	_ = mw.Close()

	endpoint := audioEndpoint(cfg.baseURL, "transcriptions")
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &form)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "语音识别请求组装失败：" + err.Error()})
		return
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	if cfg.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+cfg.apiKey)
	}
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(httpReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf(
			"语音识别连不上供应商（%s）：%v。检查网络/供应商地址，或先用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）",
			voiceHost(endpoint), err)})
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": voiceHTTPError(resp.StatusCode, respBody, "transcribe", model, voiceHost(endpoint))})
		return
	}
	var out struct {
		Text string `json:"text"`
	}
	text := ""
	if err := json.Unmarshal(respBody, &out); err == nil {
		text = strings.TrimSpace(out.Text)
	} else {
		// 少数兼容供应商直接回纯文本。
		text = strings.TrimSpace(string(respBody))
	}
	if text == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "没听清（识别结果为空）。靠近麦克风再说一遍，或用系统听写"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "text": text, "model": model})
}

type voiceSpeechRequest struct {
	Text  string `json:"text"`
	Voice string `json:"voice"`
	Model string `json:"model"`
}

// handleVoiceSpeech 文本 → 朗读音频（base64）。失败一律 {error: 人话}。
func (s *Server) handleVoiceSpeech(w http.ResponseWriter, r *http.Request) {
	var req voiceSpeechRequest
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式不对（需要 text）"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有可朗读的内容"})
		return
	}
	if len([]rune(text)) > voiceMaxTextRunes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("这段太长了（%d 字，单次朗读上限 %d 字）。前端会自动分段，看到这条说明分段没生效，请刷新后重试", len([]rune(text)), voiceMaxTextRunes)})
		return
	}
	cfg := s.voiceConfig()
	if msg := voicePrecheck(cfg, "speech"); msg != "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": msg})
		return
	}
	model := ttsModel(req.Model, cfg.chatModel)
	voice := strings.TrimSpace(req.Voice)
	if voice == "" {
		voice = strings.TrimSpace(os.Getenv("TTS_VOICE"))
	}
	if voice == "" {
		voice = "alloy"
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model":           model,
		"input":           text,
		"voice":           voice,
		"response_format": "mp3",
	})
	endpoint := audioEndpoint(cfg.baseURL, "speech")
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "朗读请求组装失败：" + err.Error()})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if cfg.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+cfg.apiKey)
	}
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(httpReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf(
			"朗读连不上供应商（%s）：%v。检查网络/供应商地址后重试", voiceHost(endpoint), err)})
		return
	}
	defer resp.Body.Close()
	audio, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": voiceHTTPError(resp.StatusCode, audio, "speech", model, voiceHost(endpoint))})
		return
	}
	if len(audio) == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "供应商返回了空音频，朗读不了。换个朗读模型/供应商再试"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"audio_base64": base64.StdEncoding.EncodeToString(audio),
		"mime_type":    "audio/mpeg",
		"model":        model,
		"voice":        voice,
	})
}
