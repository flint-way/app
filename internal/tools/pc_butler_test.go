package tools

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createTestZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPCReadDocumentTool(t *testing.T) {
	tmp := t.TempDir()
	docTool := &PCReadDocumentTool{}

	// 1. DOCX
	docxPath := filepath.Join(tmp, "report.docx")
	createTestZip(t, docxPath, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Hello Word</w:t></w:r></w:p><w:p><w:r><w:t>报销总计 1280 元</w:t></w:r></w:p></w:body></w:document>`,
	})
	out, err := docTool.Execute(context.Background(), fmt.Sprintf(`{"path":%q}`, docxPath))
	if err != nil || !strings.Contains(out, "Hello Word") || !strings.Contains(out, "1280 元") {
		t.Fatalf("docx extract failed: %v %q", err, out)
	}

	// 2. XLSX
	xlsxPath := filepath.Join(tmp, "budget.xlsx")
	createTestZip(t, xlsxPath, map[string]string{
		"xl/sharedStrings.xml":      `<sst><si><t>项目</t></si><si><t>金额</t></si><si><t>差旅</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row><c t="s"><v>0</v></c><c t="s"><v>1</v></c></row><row><c t="s"><v>2</v></c><c><v>500</v></c></row></sheetData></worksheet>`,
	})
	out, err = docTool.Execute(context.Background(), fmt.Sprintf(`{"path":%q}`, xlsxPath))
	if err != nil || !strings.Contains(out, "| 项目 | 金额 |") || !strings.Contains(out, "| 差旅 | 500 |") {
		t.Fatalf("xlsx extract failed: %v %q", err, out)
	}

	// 3. PPTX
	pptxPath := filepath.Join(tmp, "deck.pptx")
	createTestZip(t, pptxPath, map[string]string{
		"ppt/slides/slide1.xml": `<p:sld><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Q4 总结汇报</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
	})
	out, err = docTool.Execute(context.Background(), fmt.Sprintf(`{"path":%q}`, pptxPath))
	if err != nil || !strings.Contains(out, "Q4 总结汇报") {
		t.Fatalf("pptx extract failed: %v %q", err, out)
	}
}

func TestPCFileSearchAndLargeFiles(t *testing.T) {
	tmp := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmp, "报销单_12月.pdf"), make([]byte, 2048), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "notes.txt"), []byte("hi"), 0o644)

	searchTool := &PCFileSearchTool{}
	out, err := searchTool.Execute(context.Background(), fmt.Sprintf(`{"query":"报销单","extensions":"pdf","dir":%q}`, tmp))
	if err != nil {
		t.Fatalf("PCFileSearchTool failed: %v", err)
	}
	var res struct {
		Count int `json:"count"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Count != 1 {
		t.Fatalf("unexpected search result: %s (%v)", out, err)
	}

	healthTool := &PCHealthTool{}
	out, err = healthTool.Execute(context.Background(), fmt.Sprintf(`{"action":"large_files","dir":%q,"min_size_mb":1}`, tmp))
	if err != nil || !strings.Contains(out, `"count": 0`) {
		t.Fatalf("expected 0 large files >= 1MB, got: %s (%v)", out, err)
	}
}

func TestPCSceneMacroTool(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "scenes.json")
	st := &PCSceneMacroTool{ConfigPath: cfg}

	out, err := st.Execute(context.Background(), `{"action":"list"}`)
	if err != nil || !strings.Contains(out, "上班模式") {
		t.Fatalf("list scenes failed: %v %s", err, out)
	}

	out, err = st.Execute(context.Background(), `{"action":"save","id":"morning","name":"晨间阅读","steps":[{"type":"open_url","target":"https://news.ycombinator.com"}]}`)
	if err != nil || !strings.Contains(out, "晨间阅读") {
		t.Fatalf("save scene failed: %v %s", err, out)
	}

	out, err = st.Execute(context.Background(), `{"action":"list"}`)
	if err != nil || !strings.Contains(out, "晨间阅读") {
		t.Fatalf("expected saved scene in list: %s", out)
	}

	if _, err := st.Execute(context.Background(), `{"action":"delete","id":"morning"}`); err != nil {
		t.Fatalf("delete scene failed: %v", err)
	}
}
