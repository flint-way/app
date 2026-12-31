package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// voiceProvider 模拟 OpenAI 兼容供应商的 audio 接口。
func voiceProvider(t *testing.T, failStatus int) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path+" auth="+r.Header.Get("Authorization"))
		if failStatus != 0 {
			w.WriteHeader(failStatus)
			fmt.Fprint(w, `{"error":{"message":"model not found"}}`)
			return
		}
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart parse: %v", err)
			}
			if got := r.FormValue("model"); got != "whisper-1" {
				t.Errorf("stt model = %q, want whisper-1", got)
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Errorf("file field: %v", err)
			} else {
				data, _ := io.ReadAll(file)
				if string(data) != "fake-audio" || !strings.HasSuffix(header.Filename, ".webm") {
					t.Errorf("audio payload = %q file=%q", data, header.Filename)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"text":"明天提醒我开会"}`)
		case "/v1/audio/speech":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["model"] != "tts-1" || req["input"] != "你好" || req["voice"] != "alloy" {
				t.Errorf("tts request = %v", req)
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("fake-mp3"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func voiceCall(t *testing.T, srv *Server, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestVoiceTranscribeAndSpeech(t *testing.T) {
	provider, seen := voiceProvider(t, 0)
	t.Setenv("VOICE_BASE_URL", provider.URL) // 无 /v1 后缀，应自动补
	t.Setenv("VOICE_API_KEY", "sk-test")
	srv := &Server{}

	audio := base64.StdEncoding.EncodeToString([]byte("fake-audio"))
	code, out := voiceCall(t, srv, "/api/voice/transcribe",
		fmt.Sprintf(`{"audio_base64":%q,"mime_type":"audio/webm","language":"zh"}`, audio))
	if code != http.StatusOK || out["text"] != "明天提醒我开会" {
		t.Fatalf("transcribe code=%d out=%v", code, out)
	}

	code, out = voiceCall(t, srv, "/api/voice/speech", `{"text":"你好"}`)
	if code != http.StatusOK {
		t.Fatalf("speech code=%d out=%v", code, out)
	}
	decoded, err := base64.StdEncoding.DecodeString(out["audio_base64"].(string))
	if err != nil || string(decoded) != "fake-mp3" || out["mime_type"] != "audio/mpeg" {
		t.Fatalf("speech audio = %q err=%v out=%v", decoded, err, out)
	}
	if len(*seen) != 2 || !strings.Contains((*seen)[0], "auth=Bearer sk-test") {
		t.Fatalf("provider calls = %v", *seen)
	}
}

func TestVoiceUnsupportedProviderHuman(t *testing.T) {
	provider, _ := voiceProvider(t, http.StatusNotFound)
	t.Setenv("VOICE_BASE_URL", provider.URL+"/v1")
	t.Setenv("VOICE_API_KEY", "sk-test")
	srv := &Server{}

	audio := base64.StdEncoding.EncodeToString([]byte("fake-audio"))
	code, out := voiceCall(t, srv, "/api/voice/transcribe",
		fmt.Sprintf(`{"audio_base64":%q,"mime_type":"audio/webm"}`, audio))
	msg, _ := out["error"].(string)
	if code != http.StatusBadGateway || !strings.Contains(msg, "不支持") || !strings.Contains(msg, "系统听写") {
		t.Fatalf("transcribe unsupported: code=%d msg=%q", code, msg)
	}

	code, out = voiceCall(t, srv, "/api/voice/speech", `{"text":"你好"}`)
	msg, _ = out["error"].(string)
	if code != http.StatusBadGateway || !strings.Contains(msg, "不支持") || !strings.Contains(msg, "朗读") {
		t.Fatalf("speech unsupported: code=%d msg=%q", code, msg)
	}
}

func TestVoiceAnthropicAndEmptyHuman(t *testing.T) {
	t.Setenv("VOICE_BASE_URL", "https://api.anthropic.com/v1")
	t.Setenv("VOICE_API_KEY", "sk-ant")
	srv := &Server{}

	audio := base64.StdEncoding.EncodeToString([]byte("fake-audio"))
	_, out := voiceCall(t, srv, "/api/voice/transcribe",
		fmt.Sprintf(`{"audio_base64":%q}`, audio))
	if msg, _ := out["error"].(string); !strings.Contains(msg, "Anthropic") || !strings.Contains(msg, "系统听写") {
		t.Fatalf("anthropic degrade msg=%q", msg)
	}

	code, out := voiceCall(t, srv, "/api/voice/transcribe", `{"audio_base64":""}`)
	if code != http.StatusBadRequest || out["error"] == nil {
		t.Fatalf("empty audio: code=%d out=%v", code, out)
	}
	code, out = voiceCall(t, srv, "/api/voice/speech", `{"text":"  "}`)
	if code != http.StatusBadRequest || out["error"] == nil {
		t.Fatalf("empty text: code=%d out=%v", code, out)
	}
	code, out = voiceCall(t, srv, "/api/voice/speech",
		fmt.Sprintf(`{"text":%q}`, strings.Repeat("长", voiceMaxTextRunes+1)))
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "太长") {
		t.Fatalf("long text: code=%d out=%v", code, out)
	}
}

func TestAudioEndpointNormalize(t *testing.T) {
	cases := map[string]string{
		"https://api.openai.com":                     "https://api.openai.com/v1/audio/speech",
		"https://api.openai.com/v1":                  "https://api.openai.com/v1/audio/speech",
		"https://gw.example.com/v1/chat/completions": "https://gw.example.com/v1/audio/speech",
		"": "https://api.openai.com/v1/audio/speech",
	}
	for in, want := range cases {
		if got := audioEndpoint(in, "speech"); got != want {
			t.Errorf("audioEndpoint(%q) = %q, want %q", in, got, want)
		}
	}
}
