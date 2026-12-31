package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func convert(t *testing.T, args map[string]any) (map[string]any, error) {
	t.Helper()
	b, _ := json.Marshal(args)
	out, err := (&PCFileConvertTool{}).Execute(context.Background(), string(b))
	if err != nil {
		return nil, err
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("result not JSON: %s", out)
	}
	return res, nil
}

func TestConvertMarkdownToDocxAndPDF(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "notes.md")
	content := "# 周报标题\n\n这是**重点**段落，见[链接](https://example.com)。\n\n## 事项\n\n- 第一项\n- 第二项\n\n```go\nfmt.Println(\"hi\")\n```\n\n| 列A | 列B |\n|---|---|\n| 1 | 2 |\n"
	if err := os.WriteFile(md, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := convert(t, map[string]any{"input_path": md, "format": "docx"})
	if err != nil {
		t.Fatalf("md->docx: %v", err)
	}
	docxPath, _ := res["output"].(string)
	if !strings.HasSuffix(docxPath, "notes.docx") {
		t.Fatalf("unexpected output %q", docxPath)
	}
	zr, err := zip.OpenReader(docxPath)
	if err != nil {
		t.Fatalf("docx not a zip: %v", err)
	}
	defer zr.Close()
	var docXML string
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			raw, _ := io.ReadAll(rc)
			rc.Close()
			docXML = string(raw)
		}
	}
	for _, want := range []string{"周报标题", "重点", "第一项", "Heading2", "Title"} {
		if !strings.Contains(docXML, want) {
			t.Errorf("docx missing %q", want)
		}
	}
	if strings.Contains(docXML, "**") {
		t.Errorf("docx leaked markdown markers: %s", docXML)
	}

	res, err = convert(t, map[string]any{"input_path": md, "format": "pdf"})
	if err != nil {
		t.Fatalf("md->pdf: %v", err)
	}
	pdfPath, _ := res["output"].(string)
	raw, err := os.ReadFile(pdfPath)
	if err != nil || !bytes.HasPrefix(raw, []byte("%PDF")) {
		t.Fatalf("pdf invalid: err=%v head=%q", err, raw[:min(8, len(raw))])
	}

	// 已存在且未 overwrite → 人话拒绝
	if _, err := convert(t, map[string]any{"input_path": md, "format": "docx"}); err == nil ||
		!strings.Contains(err.Error(), "已存在") {
		t.Fatalf("expected overwrite refusal, got %v", err)
	}
	if _, err := convert(t, map[string]any{"input_path": md, "format": "docx", "overwrite": true}); err != nil {
		t.Fatalf("overwrite=true should succeed: %v", err)
	}
}

func TestConvertImageResizeAndFormat(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()

	res, err := convert(t, map[string]any{
		"input_path": src, "format": "jpg", "quality": 60, "max_width": 50,
	})
	if err != nil {
		t.Fatalf("png->jpg resize: %v", err)
	}
	if res["width"] != float64(50) || res["height"] != float64(25) {
		t.Fatalf("resize dims = %v x %v, want 50x25", res["width"], res["height"])
	}
	out, _ := res["output"].(string)
	raw, _ := os.ReadFile(out)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" || cfg.Width != 50 {
		t.Fatalf("output not jpeg 50w: format=%s cfg=%+v err=%v", format, cfg, err)
	}

	// 同格式压缩默认不覆盖原图
	res, err = convert(t, map[string]any{"input_path": src, "format": "png", "max_height": 40})
	if err != nil {
		t.Fatalf("png compress: %v", err)
	}
	if got, _ := res["output"].(string); !strings.HasSuffix(got, "photo-converted.png") {
		t.Fatalf("same-format output = %q, want photo-converted.png", got)
	}
}

func TestConvertHumanErrors(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "a.md")
	_ = os.WriteFile(md, []byte("# hi\n"), 0o644)
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"input_path": md, "format": "webp"}, "暂不支持"},
		{map[string]any{"input_path": filepath.Join(dir, "nope.md"), "format": "pdf"}, "不存在"},
		{map[string]any{"input_path": md, "format": "png"}, "无法识别图片"},
		{map[string]any{"format": "pdf"}, "input_path"},
	}
	for _, c := range cases {
		if _, err := convert(t, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("args=%v err=%v, want contains %q", c.args, err, c.want)
		}
	}
}

func TestClipboardToolDefinitionAndDegrade(t *testing.T) {
	def := (&ClipboardTool{}).Definition()
	if def.Name != "clipboard" {
		t.Fatalf("name = %q", def.Name)
	}
	props := def.Parameters["properties"].(map[string]any)
	action := props["action"].(map[string]any)
	enum := action["enum"].([]string)
	for _, want := range []string{"read", "write", "read_image", "write_image"} {
		found := false
		for _, e := range enum {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Errorf("action enum missing %q: %v", want, enum)
		}
	}

	tool := &ClipboardTool{}
	if _, err := tool.Execute(context.Background(), `{"action":"bogus"}`); err == nil ||
		!strings.Contains(err.Error(), "read_image") {
		t.Fatalf("bogus action err = %v", err)
	}
	if _, err := tool.Execute(context.Background(), `{"action":"write_image"}`); err == nil ||
		!strings.Contains(err.Error(), "input_path") {
		t.Fatalf("write_image without path err = %v", err)
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		// Linux 明确降级：人话错误而非静默成功。
		if _, err := tool.Execute(context.Background(), `{"action":"read_image"}`); err == nil ||
			!strings.Contains(err.Error(), "降级") {
			t.Fatalf("linux read_image should degrade explicitly, got %v", err)
		}
	}
}

func TestNormalizeToPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	data, w, h, err := normalizeToPNG(buf.Bytes())
	if err != nil || w != 4 || h != 3 || len(data) == 0 {
		t.Fatalf("normalize png: w=%d h=%d err=%v", w, h, err)
	}
	if _, _, _, err := normalizeToPNG([]byte("not an image")); err == nil {
		t.Fatal("expected error for garbage")
	}
}

func TestScreenCapturePathAndQuote(t *testing.T) {
	p := ScreenCapturePath()
	if !strings.HasPrefix(filepath.Base(p), "flintway-screen-") ||
		!strings.HasSuffix(p, ".png") {
		t.Fatalf("capture path = %q", p)
	}
	if got := psQuote(`C:\Users\o'brien\x.png`); got != `'C:\Users\o''brien\x.png'` {
		t.Fatalf("psQuote = %s", got)
	}
	if att := screenAttachmentJSON(p); !strings.Contains(att, "attachment") ||
		!strings.Contains(att, "image/png") {
		t.Fatalf("attachment json fragment = %s", att)
	}
}
