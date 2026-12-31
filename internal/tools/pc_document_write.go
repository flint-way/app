package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

// PCDocumentWriteTool 纯 Go 生成 .xlsx / .docx / .pdf 办公文档。
type PCDocumentWriteTool struct{}

func (t *PCDocumentWriteTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *PCDocumentWriteTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_document_write",
		Description: "纯 Go 生成本地办公文档（支持 .xlsx 表格、.docx Word 文档、.pdf 文档）。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"format": map[string]any{
					"type":        "string",
					"enum":        []string{"xlsx", "docx", "pdf"},
					"description": "输出格式：xlsx / docx / pdf",
				},
				"path": map[string]any{
					"type":        "string",
					"description": "输出文件路径（自动创建父目录）",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "文档标题（docx / pdf）或工作表名（xlsx）",
				},
				"rows": map[string]any{
					"type":        "array",
					"description": "xlsx 二维字符串表格数据（每行为一个字符串数组）",
				},
				"paragraphs": map[string]any{
					"type":        "array",
					"description": "docx / pdf 段落数组",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "docx / pdf 纯文本或 Markdown 内容（按换行拆分为段落）",
				},
			},
			"required": []string{"format", "path"},
		},
	}
}

func (t *PCDocumentWriteTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Format     string     `json:"format"`
		Path       string     `json:"path"`
		Title      string     `json:"title"`
		Rows       [][]string `json:"rows"`
		Paragraphs []string   `json:"paragraphs"`
		Content    string     `json:"content"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	outPath, err := localtools.ValidateSafeWritePath(args.Path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}

	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = strings.TrimPrefix(strings.ToLower(filepath.Ext(outPath)), ".")
	}

	switch format {
	case "xlsx":
		sheet := strings.TrimSpace(args.Title)
		if sheet == "" {
			sheet = "Sheet1"
		}
		if err := writeXLSX(outPath, sheet, args.Rows); err != nil {
			return "", err
		}
	case "docx":
		paras := collectParagraphs(args.Paragraphs, args.Content)
		if err := writeDOCX(outPath, args.Title, paras); err != nil {
			return "", err
		}
	case "pdf":
		paras := collectParagraphs(args.Paragraphs, args.Content)
		if err := writePDF(ctx, outPath, args.Title, paras); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("不支持的文档格式: %s", format)
	}

	b, _ := json.Marshal(map[string]any{
		"ok":     true,
		"format": format,
		"path":   outPath,
	})
	return string(b), nil
}

func collectParagraphs(paras []string, content string) []string {
	if len(paras) > 0 {
		return paras
	}
	if strings.TrimSpace(content) == "" {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l)
	}
	return out
}

func xmlEscapeString(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func colLetter(idx int) string {
	res := ""
	for idx >= 0 {
		res = string(rune('A'+(idx%26))) + res
		idx = idx/26 - 1
	}
	return res
}

func writeZipFiles(outPath string, files map[string]string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
}

func writeXLSX(outPath, sheetName string, rows [][]string) error {
	var sheetBuf strings.Builder
	sheetBuf.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheetBuf.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for rIdx, row := range rows {
		sheetBuf.WriteString(fmt.Sprintf(`<row r="%d">`, rIdx+1))
		for cIdx, val := range row {
			ref := fmt.Sprintf("%s%d", colLetter(cIdx), rIdx+1)
			sheetBuf.WriteString(fmt.Sprintf(`<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, xmlEscapeString(val)))
		}
		sheetBuf.WriteString(`</row>`)
	}
	sheetBuf.WriteString(`</sheetData></worksheet>`)

	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
			`</Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`</Relationships>`,
		"xl/workbook.xml": fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+
			`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`+
			`<sheets><sheet name="%s" sheetId="1" r:id="rId1"/></sheets></workbook>`, xmlEscapeString(sheetName)),
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`</Relationships>`,
		"xl/worksheets/sheet1.xml": sheetBuf.String(),
	}
	return writeZipFiles(outPath, files)
}

func writeDOCX(outPath, title string, paragraphs []string) error {
	var docBuf strings.Builder
	docBuf.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	docBuf.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	if strings.TrimSpace(title) != "" {
		docBuf.WriteString(`<w:p><w:r><w:rPr><w:b/><w:sz w:val="32"/></w:rPr><w:t>`)
		docBuf.WriteString(xmlEscapeString(strings.TrimSpace(title)))
		docBuf.WriteString(`</w:t></w:r></w:p>`)
	}
	for _, p := range paragraphs {
		docBuf.WriteString(`<w:p><w:r><w:t xml:space="preserve">`)
		docBuf.WriteString(xmlEscapeString(p))
		docBuf.WriteString(`</w:t></w:r></w:p>`)
	}
	docBuf.WriteString(`<w:sectPr/></w:body></w:document>`)

	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
			`</Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
			`</Relationships>`,
		"word/document.xml": docBuf.String(),
	}
	return writeZipFiles(outPath, files)
}

func writePDF(ctx context.Context, outPath, title string, paragraphs []string) error {
	// 优先尝试 Windows 自带 Microsoft Edge 无头打印（完整支持中文排版与 CSS）
	if runtime.GOOS == "windows" {
		edgePath := findEdgeBinary()
		if edgePath != "" {
			tmpHTML, err := os.CreateTemp("", "flintway-pdf-*.html")
			if err == nil {
				htmlPath := tmpHTML.Name()
				var hb strings.Builder
				hb.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><style>body{font-family:"Microsoft YaHei",sans-serif;padding:36px;line-height:1.65;color:#111}h1{font-size:20px;margin-bottom:16px}p{margin:8px 0;font-size:13px;white-space:pre-wrap}</style></head><body>`)
				if strings.TrimSpace(title) != "" {
					hb.WriteString("<h1>" + html.EscapeString(strings.TrimSpace(title)) + "</h1>")
				}
				for _, p := range paragraphs {
					hb.WriteString("<p>" + html.EscapeString(p) + "</p>")
				}
				hb.WriteString("</body></html>")
				_, _ = tmpHTML.WriteString(hb.String())
				_ = tmpHTML.Close()
				defer os.Remove(htmlPath)

				cmd := exec.CommandContext(ctx, edgePath, "--headless", "--disable-gpu", "--no-pdf-header-footer", "--print-to-pdf="+outPath, htmlPath)
				if err := cmd.Run(); err == nil {
					if fi, sErr := os.Stat(outPath); sErr == nil && fi.Size() > 0 {
						return nil
					}
				}
			}
		}
	}

	// 纯 Go 最小 PDF 1.4 兜底（无外部依赖）
	return writeMinimalPDF(outPath, title, paragraphs)
}

func findEdgeBinary() string {
	candidates := []string{
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	if p, err := exec.LookPath("msedge.exe"); err == nil {
		return p
	}
	return ""
}

func writeMinimalPDF(outPath, title string, paragraphs []string) error {
	var stream strings.Builder
	stream.WriteString("BT\n/F1 12 Tf\n50 760 Td\n16 TL\n")
	lines := make([]string, 0, len(paragraphs)+1)
	if strings.TrimSpace(title) != "" {
		lines = append(lines, strings.TrimSpace(title))
	}
	lines = append(lines, paragraphs...)
	for _, l := range lines {
		esc := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(l)
		stream.WriteString(fmt.Sprintf("(%s) Tj T*\n", esc))
	}
	stream.WriteString("ET\n")
	contentStr := stream.String()

	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n",
		fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(contentStr), contentStr),
		"5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = buf.Len()
		buf.WriteString(obj)
	}
	xrefOffset := buf.Len()
	buf.WriteString(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objs)+1))
	for _, off := range offsets {
		buf.WriteString(fmt.Sprintf("%010d 00000 n \n", off))
	}
	buf.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefOffset))
	return os.WriteFile(outPath, buf.Bytes(), 0o644)
}
