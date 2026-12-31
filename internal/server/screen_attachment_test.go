package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTempPNG(t *testing.T, name string) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(os.TempDir(), name)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
	return p
}

func TestScreenAttachmentEndpoint(t *testing.T) {
	srv := &Server{}
	h := http.HandlerFunc(srv.handleScreenAttachment)

	shot := writeTempPNG(t, "flintway-screen-test-ask.png")
	body, _ := json.Marshal(map[string]string{"path": shot})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/screen/attachment", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK         bool `json:"ok"`
		Attachment struct {
			URL  string `json:"url"`
			Name string `json:"name"`
			Mime string `json:"mime"`
			Type string `json:"type"`
		} `json:"attachment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || !strings.HasPrefix(resp.Attachment.URL, "data:image/png;base64,") ||
		resp.Attachment.Name != "flintway-screen-test-ask.png" || resp.Attachment.Type != "image" {
		t.Fatalf("bad attachment resp: %+v", resp)
	}

	// 任意文件 / 非截屏命名 / 缺失文件一律人话拒绝。
	other := writeTempPNG(t, "random-photo.png")
	for _, path := range []string{other, "/etc/passwd", "", filepath.Join(os.TempDir(), "flintway-screen-gone.png")} {
		body, _ := json.Marshal(map[string]string{"path": path})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/screen/attachment", bytes.NewReader(body)))
		if rec.Code == http.StatusOK {
			t.Errorf("path %q should be rejected, got 200 %s", path, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "error") {
			t.Errorf("path %q rejection should carry human error: %s", path, rec.Body.String())
		}
	}
}

func TestMCPPresetGuidance(t *testing.T) {
	byID := map[string]MCPPresetSpec{}
	for _, p := range builtinMCPPresets {
		byID[p.ID] = p
	}
	browser, ok := byID["browser"]
	if !ok || !strings.Contains(browser.Desc, "MCP 预设") ||
		!strings.Contains(browser.Desc, "Node.js") ||
		!strings.Contains(browser.Guide, "扩展 / MCP") {
		t.Fatalf("browser preset guidance incomplete: %+v", browser)
	}
	mail, ok := byID["mail-calendar"]
	if !ok || !strings.Contains(mail.Desc, "MCP 预设") ||
		!strings.Contains(mail.Desc, "授权码") ||
		!strings.Contains(mail.Desc, "IMAP_HOST") ||
		len(mail.EnvKeys) != 3 ||
		!strings.Contains(mail.Guide, "扩展 / MCP") {
		t.Fatalf("mail preset guidance incomplete: %+v", mail)
	}
}
