package server

// voice 域路由：语音输入转写与回复朗读（实现见 voice.go）。

import "net/http"

// registerVoiceRoutes 注册 voice 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerVoiceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/voice/transcribe", s.handleVoiceTranscribe)
	mux.HandleFunc("POST /api/voice/speech", s.handleVoiceSpeech)
}
