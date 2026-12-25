package tools

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/flint-way/core/tool"
)

// PCReadDocumentTool 纯 Go 零依赖读取本机 Office 文档 (.docx/.xlsx/.pptx)、PDF 及常见文本文件。
type PCReadDocumentTool struct{}

func (t *PCReadDocumentTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *PCReadDocumentTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_read_document",
		Description: "原生读取本机文档内容：支持 Word (.docx)、Excel (.xlsx)、PowerPoint (.pptx)、PDF (.pdf) 及 TXT/MD/CSV/JSON 等文本文件。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "文档的本地路径",
				},
				"max_chars": map[string]any{
					"type":        "integer",
					"description": "最大返回字符数（默认 16000）",
				},
			},
			"required": []string{"path"},
		},
	}
}

func (t *PCReadDocumentTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Path     string `json:"path"`
		MaxChars int    `json:"max_chars"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	p := expandHomePath(args.Path)
	if p == "" {
		return "", fmt.Errorf("path 不能为空")
	}
	if args.MaxChars <= 0 {
		args.MaxChars = 16000
	}

	text, totalRunes, err := extractDocumentTextWithTotal(ctx, p, args.MaxChars)
	if err != nil {
		return "", err
	}
	if totalRunes > args.MaxChars {
		return text + fmt.Sprintf("\n\n…（已截断，共 %d 字符）", totalRunes), nil
	}
	return text, nil
}

// ExtractDocumentText 抽取本地文档（docx/xlsx/pptx/pdf/纯文本）的纯文本内容并按字符数上限安全截断。
func ExtractDocumentText(ctx context.Context, path string, maxChars int) (string, error) {
	text, _, err := extractDocumentTextWithTotal(ctx, path, maxChars)
	return text, err
}

func extractDocumentTextWithTotal(ctx context.Context, p string, maxChars int) (string, int, error) {
	var text string
	var err error
	switch strings.ToLower(filepath.Ext(p)) {
	case ".docx":
		text, err = extractDOCXText(p)
	case ".xlsx":
		text, err = extractXLSXMarkdown(p)
	case ".pptx":
		text, err = extractPPTXText(p)
	case ".pdf":
		text, err = extractPDFText(ctx, p)
	default:
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			return "", 0, rErr
		}
		text = string(raw)
	}
	if err != nil {
		return "", 0, err
	}

	runes := []rune(strings.TrimSpace(text))
	total := len(runes)
	if maxChars > 0 && total > maxChars {
		return string(runes[:maxChars]), total, nil
	}
	return string(runes), total, nil
}

func extractDOCXText(path string) (string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			return parseWordXML(rc)
		}
	}
	return "", fmt.Errorf("无效的 docx 文件：缺少 word/document.xml")
}

func parseWordXML(r io.Reader) (string, error) {
	dec := xml.NewDecoder(r)
	var out strings.Builder
	var para strings.Builder
	inText := false

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out.String(), err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tab":
				para.WriteString("\t")
			case "br":
				para.WriteString("\n")
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				line := strings.TrimSpace(para.String())
				if line != "" {
					out.WriteString(line)
					out.WriteString("\n")
				}
				para.Reset()
			}
		case xml.CharData:
			if inText {
				para.Write(t)
			}
		}
	}
	return out.String(), nil
}

func extractXLSXMarkdown(path string) (string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	var shared []string
	var sheets []*zip.File
	for _, f := range zr.File {
		if f.Name == "xl/sharedStrings.xml" {
			if rc, err := f.Open(); err == nil {
				shared = parseSharedStrings(rc)
				_ = rc.Close()
			}
		} else if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			sheets = append(sheets, f)
		}
	}
	sort.Slice(sheets, func(i, j int) bool { return sheets[i].Name < sheets[j].Name })

	var out strings.Builder
	for _, sf := range sheets {
		rc, err := sf.Open()
		if err != nil {
			continue
		}
		rows := parseSheetRows(rc, shared)
		_ = rc.Close()
		if len(rows) == 0 {
			continue
		}
		out.WriteString("### " + strings.TrimSuffix(filepath.Base(sf.Name), ".xml") + "\n")
		for rIdx, row := range rows {
			out.WriteString("| " + strings.Join(row, " | ") + " |\n")
			if rIdx == 0 {
				sep := make([]string, len(row))
				for i := range sep {
					sep[i] = "---"
				}
				out.WriteString("| " + strings.Join(sep, " | ") + " |\n")
			}
		}
		out.WriteString("\n")
	}
	return out.String(), nil
}

func parseSharedStrings(r io.Reader) []string {
	dec := xml.NewDecoder(r)
	var list []string
	var cur strings.Builder
	inSI := false
	inT := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "si" {
				inSI = true
				cur.Reset()
			} else if inSI && t.Name.Local == "t" {
				inT = true
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inT = false
			} else if t.Name.Local == "si" {
				list = append(list, cur.String())
				inSI = false
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
	return list
}

func parseSheetRows(r io.Reader, shared []string) [][]string {
	dec := xml.NewDecoder(r)
	var rows [][]string
	var curRow []string
	var cellType string
	var valBuf strings.Builder
	inVal := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				curRow = nil
			case "c":
				cellType = ""
				for _, attr := range t.Attr {
					if attr.Name.Local == "t" {
						cellType = attr.Value
					}
				}
			case "v", "t":
				inVal = true
				valBuf.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				inVal = false
				v := strings.TrimSpace(valBuf.String())
				if cellType == "s" {
					if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(shared) {
						v = shared[idx]
					}
				}
				v = strings.ReplaceAll(v, "|", "\\|")
				v = strings.ReplaceAll(v, "\n", " ")
				curRow = append(curRow, v)
			case "row":
				if len(curRow) > 0 {
					rows = append(rows, curRow)
				}
			}
		case xml.CharData:
			if inVal {
				valBuf.Write(t)
			}
		}
	}
	return rows
}

func extractPPTXText(path string) (string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	var slides []*zip.File
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "ppt/slides/slide") && strings.HasSuffix(f.Name, ".xml") {
			slides = append(slides, f)
		}
	}
	sort.Slice(slides, func(i, j int) bool { return slides[i].Name < slides[j].Name })

	var out strings.Builder
	for i, sf := range slides {
		rc, err := sf.Open()
		if err != nil {
			continue
		}
		dec := xml.NewDecoder(rc)
		var slideBuf strings.Builder
		inT := false
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "t" {
					inT = true
				}
			case xml.EndElement:
				if t.Name.Local == "t" {
					inT = false
					slideBuf.WriteString(" ")
				} else if t.Name.Local == "p" {
					slideBuf.WriteString("\n")
				}
			case xml.CharData:
				if inT {
					slideBuf.Write(t)
				}
			}
		}
		_ = rc.Close()
		txt := strings.TrimSpace(slideBuf.String())
		if txt != "" {
			out.WriteString(fmt.Sprintf("### Slide %d\n%s\n\n", i+1, txt))
		}
	}
	return out.String(), nil
}

var (
	pdfStreamRe = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
	pdfLitRe    = regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)`)
)

func extractPDFText(ctx context.Context, path string) (string, error) {
	if bin, err := exec.LookPath("pdftotext"); err == nil {
		if out, pErr := exec.CommandContext(ctx, bin, path, "-").Output(); pErr == nil && len(bytes.TrimSpace(out)) > 0 {
			return string(out), nil
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	matches := pdfStreamRe.FindAllSubmatch(raw, -1)
	for _, m := range matches {
		chunk := m[1]
		if zr, zErr := zlib.NewReader(bytes.NewReader(chunk)); zErr == nil {
			if dec, dErr := io.ReadAll(io.LimitReader(zr, 4<<20)); dErr == nil {
				chunk = dec
			}
			_ = zr.Close()
		}
		for _, lit := range pdfLitRe.FindAllSubmatch(chunk, -1) {
			s := strings.ReplaceAll(string(lit[1]), `\(`, "(")
			s = strings.ReplaceAll(s, `\)`, ")")
			s = strings.ReplaceAll(s, `\\`, `\`)
			out.WriteString(s)
		}
		out.WriteString("\n")
	}
	txt := strings.TrimSpace(out.String())
	if txt == "" {
		return "（未能从该 PDF 提取纯文本，可能是扫描件或加密 PDF；建议先截图或使用 OCR MCP 处理）", nil
	}
	return txt, nil
}
