package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPhase6C_QuietHoursAndFocusDND(t *testing.T) {
	srv, _, _ := newPhase6ATestServer(t)
	srv.appStatePath = filepath.Join(t.TempDir(), "app_state.json")

	// Overnight window 22:30 -> 08:00
	tLate := time.Date(2026, 12, 25, 23, 15, 0, 0, time.Local)
	tEarly := time.Date(2026, 12, 25, 6, 45, 0, 0, time.Local)
	tDay := time.Date(2026, 12, 25, 14, 0, 0, 0, time.Local)

	if !isTimeInQuietWindow(tLate, "22:30", "08:00") {
		t.Fatal("expected 23:15 to be in 22:30-08:00 quiet window")
	}
	if !isTimeInQuietWindow(tEarly, "22:30", "08:00") {
		t.Fatal("expected 06:45 to be in 22:30-08:00 quiet window")
	}
	if isTimeInQuietWindow(tDay, "22:30", "08:00") {
		t.Fatal("expected 14:00 NOT to be in 22:30-08:00 quiet window")
	}

	srv.appStateMu.Lock()
	srv.loadAppStateLocked()
	srv.appState.FocusDND = true
	srv.appStateMu.Unlock()
	if !srv.IsQuietNow() {
		t.Fatal("expected IsQuietNow=true when FocusDND=true")
	}
}

func TestPhase6C_DPAPISecretsRoundTrip(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("DPAPI test only runs on Windows")
	}
	secret := "my-imap-app-password-123456"
	enc := protectSecret(secret)
	if !strings.HasPrefix(enc, "dpapi:") || enc == secret {
		t.Fatalf("expected dpapi-encrypted string, got %q", enc)
	}
	dec := unprotectSecret(enc)
	if dec != secret {
		t.Fatalf("expected %q after unprotect, got %q", secret, dec)
	}

	// Verify MCP saveMCPLocked encrypts sensitive env keys on disk
	srv, _, tmp := newPhase6ATestServer(t)
	srv.mcpConfigPath = filepath.Join(tmp, "mcp_servers.json")
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs["mcp_mail"] = MCPServerSpec{
		ID:        "mcp_mail",
		Name:      "Mail",
		Transport: "stdio",
		Command:   "uvx",
		Env: map[string]string{
			"IMAP_HOST": "imap.qq.com",
			"IMAP_PASS": "secret_qq_auth_code",
		},
	}
	srv.saveMCPLocked()
	srv.mcpMu.Unlock()

	raw, err := os.ReadFile(srv.mcpConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret_qq_auth_code") {
		t.Fatal("expected IMAP_PASS to be encrypted on disk, not plaintext")
	}
	if !strings.Contains(string(raw), "dpapi:") {
		t.Fatal("expected dpapi: prefix in saved mcp_servers.json")
	}
}

func TestPhase6C_MemoryCandidatesAndBriefing(t *testing.T) {
	srv, h, _ := newPhase6ATestServer(t)

	// Question must NOT be captured
	if c := ExtractMemoryCandidates("记住我喜欢什么？"); len(c) != 0 {
		t.Fatalf("expected question to be ignored, got %+v", c)
	}

	drafts := ExtractMemoryCandidates("记住：周报请统一用三段式结构输出")
	if len(drafts) != 1 || drafts[0].Content != "周报请统一用三段式结构输出" {
		t.Fatalf("unexpected drafts: %+v", drafts)
	}

	srv.CaptureMemoryCandidatesAsync("sess_1", "记住：周报请统一用三段式结构输出")
	// Wait briefly for async goroutine
	var candID string
	for i := 0; i < 30; i++ {
		rec := doJSONReq(t, h, http.MethodGet, "/api/proactive/memory-candidates", nil)
		if rec.Code == 200 {
			var resp struct {
				Candidates []struct {
					ID      string `json:"id"`
					Content string `json:"content"`
				} `json:"candidates"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if len(resp.Candidates) > 0 {
				candID = resp.Candidates[0].ID
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if candID == "" {
		t.Fatal("expected pending memory candidate to be captured")
	}

	// Accept candidate -> must appear in formal personal memories
	rec := doJSONReq(t, h, http.MethodPost, "/api/proactive/memory-candidates/resolve", map[string]any{
		"id":     candID,
		"action": "accept",
	})
	if rec.Code != 200 {
		t.Fatalf("resolve failed: %d %s", rec.Code, rec.Body.String())
	}

	srv.personalMu.Lock()
	srv.loadPersonalLocked()
	memCount := len(srv.memories)
	srv.personalMu.Unlock()
	if memCount == 0 {
		t.Fatal("expected accepted candidate to be added to formal personal memories")
	}

	// Briefing endpoint
	rec = doJSONReq(t, h, http.MethodGet, "/api/proactive/briefing", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"health"`) {
		t.Fatalf("unexpected briefing response: %d %s", rec.Code, rec.Body.String())
	}
}
