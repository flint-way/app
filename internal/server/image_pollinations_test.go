package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testPNG = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}

func imageTestWorkDir(t *testing.T, srv *Server) string {
	t.Helper()
	workDir := t.TempDir()
	srv.setWorkDir(workDir)
	return workDir
}

// Pollinations 显式源：拼 URL、下载落盘、结果带预览相对路径。
func TestGenerateImagePollinations(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	workDir := imageTestWorkDir(t, srv)
	var gotPath string
	var gotQuery url.Values
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG)
	}))
	defer ts.Close()

	tool := &imageGenTool{srv: srv, pollinationsBaseOverride: ts.URL}
	out, err := tool.Execute(context.Background(),
		`{"prompt":"a blue cat with red bow tie","source":"pollinations","model":"flux","size":"768x768"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotPath, "/prompt/a%20blue%20cat") {
		t.Fatalf("pollinations path wrong: %s", gotPath)
	}
	if gotQuery.Get("width") != "768" || gotQuery.Get("height") != "768" || gotQuery.Get("model") != "flux" {
		t.Fatalf("pollinations query wrong: %v", gotQuery)
	}
	if !strings.Contains(out, "Pollinations") || !strings.Contains(out, "generated-images/") {
		t.Fatalf("output should mention source + preview rel path: %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(workDir, "generated-images", "*.png"))
	if len(files) != 1 {
		t.Fatalf("expected 1 saved image, got %v", files)
	}
	if data, _ := os.ReadFile(files[0]); len(data) != len(testPNG) {
		t.Fatal("saved image content mismatch")
	}
}

// auto：供应商 404 时自动降级 Pollinations 出图，不把失败甩给用户。
func TestGenerateImageAutoFallbackPollinations(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	workDir := imageTestWorkDir(t, srv)
	ts404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
	}))
	defer ts404.Close()
	tsPoll := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testPNG)
	}))
	defer tsPoll.Close()

	tool := &imageGenTool{srv: srv, baseURLOverride: ts404.URL, pollinationsBaseOverride: tsPoll.URL}
	out, err := tool.Execute(context.Background(), `{"prompt":"旅行插画"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Pollinations") || !strings.Contains(out, "自动改用") {
		t.Fatalf("auto fallback should note pollinations: %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(workDir, "generated-images", "*.png"))
	if len(files) != 1 {
		t.Fatalf("expected 1 saved image, got %v", files)
	}
}

// Pollinations 429 / 非图片响应：人话报错，不落盘假图。
func TestGenerateImagePollinationsErrors(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	workDir := imageTestWorkDir(t, srv)

	ts429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("rate limited"))
	}))
	defer ts429.Close()
	tool := &imageGenTool{srv: srv, pollinationsBaseOverride: ts429.URL}
	_, err := tool.Execute(context.Background(), `{"prompt":"cat","source":"pollinations"}`)
	if err == nil || !strings.Contains(err.Error(), "限流") {
		t.Fatalf("429 should be human rate-limit error, got: %v", err)
	}

	tsHTML := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not an image</html>"))
	}))
	defer tsHTML.Close()
	tool2 := &imageGenTool{srv: srv, pollinationsBaseOverride: tsHTML.URL}
	_, err = tool2.Execute(context.Background(), `{"prompt":"cat","source":"pollinations"}`)
	if err == nil || !strings.Contains(err.Error(), "不是可识别图片") {
		t.Fatalf("non-image should error, got: %v", err)
	}
	files, _ := filepath.Glob(filepath.Join(workDir, "generated-images", "*"))
	if len(files) != 0 {
		t.Fatalf("no fake image should be saved, got %v", files)
	}
}

// custom 自定义图片源：模板占位符替换 + 下载落盘；未配置时人话说明。
func TestGenerateImageCustomSource(t *testing.T) {
	srv, _ := newAppControlTestServer(t)
	workDir := imageTestWorkDir(t, srv)
	var gotPath string
	var gotQuery url.Values
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotQuery = r.URL.Query()
		_, _ = w.Write(testPNG)
	}))
	defer ts.Close()

	tool := &imageGenTool{srv: srv, customTemplateOverride: ts.URL + "/gen/{prompt}?w={width}&h={height}"}
	out, err := tool.Execute(context.Background(), `{"prompt":"red cat","source":"custom","size":"512x512"}`)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/gen/red%20cat" || gotQuery.Get("w") != "512" || gotQuery.Get("h") != "512" {
		t.Fatalf("custom template not applied: %s %v", gotPath, gotQuery)
	}
	if !strings.Contains(out, "自定义图片源") {
		t.Fatalf("output should mention custom source: %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(workDir, "generated-images", "*.png"))
	if len(files) != 1 {
		t.Fatalf("expected 1 saved image, got %v", files)
	}

	t.Setenv("IMAGE_URL_TEMPLATE", "")
	toolNoCfg := &imageGenTool{srv: srv}
	_, err = toolNoCfg.Execute(context.Background(), `{"prompt":"cat","source":"custom"}`)
	if err == nil || !strings.Contains(err.Error(), "IMAGE_URL_TEMPLATE") {
		t.Fatalf("unconfigured custom should explain config, got: %v", err)
	}
}
