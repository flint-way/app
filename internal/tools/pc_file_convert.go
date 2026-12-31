package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

// PCFileConvertTool 本地文件转换（纯本地库，不联网）：
//   - Markdown/纯文本 → PDF / DOCX（标题/列表/代码块/引用保留结构）
//   - 图片（png/jpg/gif）→ png/jpg/gif 转格式、压缩（quality）、
//     等比缩放（max_width/max_height）
//
// 失败一律返回人话原因 + 可选替代，不抛原始库错误给用户看。
type PCFileConvertTool struct{}

const (
	maxConvertDocBytes   = 10 << 20
	maxConvertImageBytes = 50 << 20
)

func (t *PCFileConvertTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *PCFileConvertTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "pc_file_convert",
		Description: "本地转换文件（不联网）：Markdown/文本转 PDF 或 Word(docx)；图片 png/jpg/gif 转格式、压缩、等比缩放。" +
			"用户说「把这个 md 转成 pdf」「压缩这张图」「图片转 jpg」时用它，不要用 run_command 调外部工具。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"input_path": map[string]any{
					"type":        "string",
					"description": "输入文件路径（.md/.markdown/.txt 或 .png/.jpg/.jpeg/.gif）",
				},
				"format": map[string]any{
					"type":        "string",
					"enum":        []string{"pdf", "docx", "png", "jpg", "gif"},
					"description": "目标格式：文档选 pdf/docx；图片选 png/jpg/gif",
				},
				"output_path": map[string]any{
					"type":        "string",
					"description": "可选输出路径（默认与输入同目录、同名换扩展名）",
				},
				"quality": map[string]any{
					"type":        "integer",
					"description": "图片压缩质量 1-100（仅 jpg 有效，默认 85；越小文件越小）",
				},
				"max_width": map[string]any{
					"type":        "integer",
					"description": "图片最大宽度 px（等比缩放，0=不限）",
				},
				"max_height": map[string]any{
					"type":        "integer",
					"description": "图片最大高度 px（等比缩放，0=不限）",
				},
				"overwrite": map[string]any{
					"type":        "boolean",
					"description": "输出文件已存在时是否覆盖（默认 false，防误覆盖）",
				},
			},
			"required": []string{"input_path", "format"},
		},
	}
}

type convertArgs struct {
	InputPath  string `json:"input_path"`
	Format     string `json:"format"`
	OutputPath string `json:"output_path"`
	Quality    int    `json:"quality"`
	MaxWidth   int    `json:"max_width"`
	MaxHeight  int    `json:"max_height"`
	Overwrite  bool   `json:"overwrite"`
}

func (t *PCFileConvertTool) Execute(ctx context.Context, argument string) (string, error) {
	var args convertArgs
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", fmt.Errorf("参数解析失败，请检查 JSON 格式：%w", err)
	}
	format := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(args.Format, ".")))
	if format == "jpeg" {
		format = "jpg"
	}
	if strings.TrimSpace(args.InputPath) == "" {
		return "", fmt.Errorf("缺少 input_path：请给出要转换的文件路径")
	}
	inPath, err := localtools.ValidateSafeReadPath(args.InputPath)
	if err != nil {
		return "", fmt.Errorf("输入路径不安全或不可用：%w", err)
	}
	info, err := os.Stat(inPath)
	if err != nil {
		return "", fmt.Errorf("输入文件不存在：%s", inPath)
	}
	if info.IsDir() {
		return "", fmt.Errorf("input_path 是目录，不是文件：%s", inPath)
	}

	isDoc := format == "pdf" || format == "docx"
	isImage := format == "png" || format == "jpg" || format == "gif"
	if !isDoc && !isImage {
		if format == "webp" || format == "bmp" || format == "tiff" {
			return "", fmt.Errorf("暂不支持输出 %s（本地库无该编码器）；图片可选 png/jpg/gif，文档可选 pdf/docx", format)
		}
		return "", fmt.Errorf("不支持的目标格式 %q：文档选 pdf/docx，图片选 png/jpg/gif", args.Format)
	}
	if isDoc && info.Size() > maxConvertDocBytes {
		return "", fmt.Errorf("文档过大（%.1fMB，上限 10MB），请拆分后再转换", float64(info.Size())/(1<<20))
	}
	if isImage && info.Size() > maxConvertImageBytes {
		return "", fmt.Errorf("图片过大（%.1fMB，上限 50MB），请先缩小后再转换", float64(info.Size())/(1<<20))
	}

	outPath, err := resolveConvertOutput(inPath, args.OutputPath, format, args.Overwrite)
	if err != nil {
		return "", err
	}

	result := map[string]any{
		"ok": true, "input": inPath, "output": outPath,
		"format": format, "bytes_in": info.Size(),
	}
	if isDoc {
		if err := convertDoc(ctx, inPath, outPath, format); err != nil {
			return "", err
		}
	} else {
		w, h, err := convertImage(inPath, outPath, format, args)
		if err != nil {
			return "", err
		}
		result["width"], result["height"] = w, h
	}
	if outInfo, err := os.Stat(outPath); err == nil {
		result["bytes_out"] = outInfo.Size()
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

func resolveConvertOutput(inPath, outputPath, format string, overwrite bool) (string, error) {
	out := strings.TrimSpace(outputPath)
	if out == "" {
		ext := filepath.Ext(inPath)
		out = strings.TrimSuffix(inPath, ext) + "." + format
		// 同名同格式（如 jpg 压缩默认输出）避免覆盖原图：加 -converted。
		if strings.EqualFold(out, inPath) {
			out = strings.TrimSuffix(inPath, ext) + "-converted." + format
		}
	}
	validated, err := localtools.ValidateSafeWritePath(out)
	if err != nil {
		return "", fmt.Errorf("输出路径不安全或不可用：%w", err)
	}
	if strings.EqualFold(validated, inPath) {
		return "", fmt.Errorf("输出路径与输入文件相同，会覆盖原文件；请换一个 output_path")
	}
	if _, err := os.Stat(validated); err == nil && !overwrite {
		return "", fmt.Errorf("输出文件已存在：%s。确认覆盖请传 overwrite=true，或换一个 output_path", validated)
	}
	if err := os.MkdirAll(filepath.Dir(validated), 0o755); err != nil {
		return "", fmt.Errorf("创建输出目录失败：%w", err)
	}
	return validated, nil
}

// ---- 文档：md/txt → pdf/docx ----

type mdBlock struct {
	Kind  string // h1..h6 | p | li | code | quote
	Text  string
	Level int
}

var (
	mdHeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	mdListRe    = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+(.*)$`)
	mdImageRe   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	mdInlineRe  = regexp.MustCompile("`([^`]+)`|\\*\\*(.+?)\\*\\*|__(.+?)__|\\*(.+?)\\*|~~(.+?)~~")
)

// stripMDInline 去掉行内标记，保留可读文本。
func stripMDInline(s string) string {
	s = mdImageRe.ReplaceAllString(s, "[图片：$1]")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdInlineRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := mdInlineRe.FindStringSubmatch(m)
		for _, g := range sub[1:] {
			if g != "" {
				return g
			}
		}
		return m
	})
	return strings.TrimSpace(s)
}

// parseMarkdownBlocks 把 Markdown/纯文本拆成结构块（够用的子集：
// 标题、段落、列表、代码围栏、引用、分隔线、表格行转文本）。
func parseMarkdownBlocks(content string) []mdBlock {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	var blocks []mdBlock
	var para []string
	flushPara := func() {
		if len(para) > 0 {
			blocks = append(blocks, mdBlock{Kind: "p", Text: stripMDInline(strings.Join(para, " "))})
			para = nil
		}
	}
	inCode := false
	var code []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inCode {
				blocks = append(blocks, mdBlock{Kind: "code", Text: strings.Join(code, "\n")})
				code = nil
				inCode = false
			} else {
				flushPara()
				inCode = true
			}
			continue
		}
		if inCode {
			code = append(code, line)
			continue
		}
		switch {
		case trimmed == "":
			flushPara()
		case trimmed == "---" || trimmed == "***" || trimmed == "___":
			flushPara()
		default:
			if m := mdHeadingRe.FindStringSubmatch(trimmed); m != nil {
				flushPara()
				lvl := len(m[1])
				blocks = append(blocks, mdBlock{
					Kind: fmt.Sprintf("h%d", lvl), Level: lvl,
					Text: stripMDInline(m[2]),
				})
			} else if m := mdListRe.FindStringSubmatch(line); m != nil {
				flushPara()
				blocks = append(blocks, mdBlock{Kind: "li", Text: stripMDInline(m[1])})
			} else if strings.HasPrefix(trimmed, ">") {
				flushPara()
				blocks = append(blocks, mdBlock{Kind: "quote",
					Text: stripMDInline(strings.TrimSpace(strings.TrimPrefix(trimmed, ">")))})
			} else if strings.HasPrefix(trimmed, "|") {
				flushPara()
				cells := strings.Split(strings.Trim(trimmed, "|"), "|")
				parts := make([]string, 0, len(cells))
				sep := true
				for _, c := range cells {
					c = strings.TrimSpace(c)
					if strings.Trim(c, "-: ") != "" {
						sep = false
					}
					parts = append(parts, stripMDInline(c))
				}
				if !sep {
					blocks = append(blocks, mdBlock{Kind: "p", Text: strings.Join(parts, "　")})
				}
			} else {
				para = append(para, trimmed)
			}
		}
	}
	if inCode && len(code) > 0 {
		blocks = append(blocks, mdBlock{Kind: "code", Text: strings.Join(code, "\n")})
	}
	flushPara()
	return blocks
}

func convertDoc(ctx context.Context, inPath, outPath, format string) error {
	ext := strings.ToLower(filepath.Ext(inPath))
	if ext != ".md" && ext != ".markdown" && ext != ".txt" && ext != "" {
		return fmt.Errorf("文档转换只支持 Markdown/纯文本输入（.md/.txt），%s 不是；图片请转 png/jpg/gif，Word/PDF 读取请用 pc_read_document",
			filepath.Base(inPath))
	}
	raw, err := os.ReadFile(inPath)
	if err != nil {
		return fmt.Errorf("读取输入文件失败：%w", err)
	}
	blocks := parseMarkdownBlocks(string(raw))
	if len(blocks) == 0 {
		return fmt.Errorf("输入文件是空的，没有可转换的内容：%s", filepath.Base(inPath))
	}
	title := ""
	body := blocks
	if blocks[0].Kind == "h1" {
		title = blocks[0].Text
		body = blocks[1:]
	}
	if format == "docx" {
		if err := writeStructuredDOCX(outPath, title, body); err != nil {
			return fmt.Errorf("生成 Word 文档失败：%w", err)
		}
		return nil
	}
	paras := make([]string, 0, len(body))
	for _, b := range body {
		switch b.Kind {
		case "li":
			paras = append(paras, "• "+b.Text)
		default:
			paras = append(paras, b.Text)
		}
	}
	if err := writePDF(ctx, outPath, title, paras); err != nil {
		return fmt.Errorf("生成 PDF 失败：%w（可先转 docx 再用 Word 另存 PDF）", err)
	}
	return nil
}

// writeStructuredDOCX 生成带标题样式的 docx（纯 Go zip+xml）。
func writeStructuredDOCX(outPath, title string, blocks []mdBlock) error {
	var doc strings.Builder
	doc.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	doc.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	writePara := func(style, text string, mono, italic bool) {
		doc.WriteString("<w:p>")
		if style != "" {
			doc.WriteString(fmt.Sprintf(`<w:pPr><w:pStyle w:val="%s"/></w:pPr>`, style))
		}
		doc.WriteString("<w:r>")
		if mono || italic {
			doc.WriteString("<w:rPr>")
			if mono {
				doc.WriteString(`<w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:eastAsia="Consolas"/>`)
			}
			if italic {
				doc.WriteString("<w:i/>")
			}
			doc.WriteString("</w:rPr>")
		}
		doc.WriteString(`<w:t xml:space="preserve">` + xmlEscapeString(text) + "</w:t></w:r></w:p>")
	}
	if strings.TrimSpace(title) != "" {
		writePara("Title", title, false, false)
	}
	for _, b := range blocks {
		switch {
		case strings.HasPrefix(b.Kind, "h"):
			writePara(fmt.Sprintf("Heading%d", b.Level), b.Text, false, false)
		case b.Kind == "li":
			writePara("", "• "+b.Text, false, false)
		case b.Kind == "code":
			for _, line := range strings.Split(b.Text, "\n") {
				writePara("", line, true, false)
			}
		case b.Kind == "quote":
			writePara("", b.Text, false, true)
		default:
			writePara("", b.Text, false, false)
		}
	}
	doc.WriteString(`<w:sectPr/></w:body></w:document>`)

	styles := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:rPr><w:b/><w:sz w:val="44"/></w:rPr></w:style>`
	for i, sz := range []int{36, 32, 28, 24, 22, 22} {
		styles += fmt.Sprintf(
			`<w:style w:type="paragraph" w:styleId="Heading%d"><w:name w:val="heading %d"/><w:rPr><w:b/><w:sz w:val="%d"/></w:rPr></w:style>`,
			i+1, i+1, sz)
	}
	styles += `</w:styles>`

	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
			`<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>` +
			`</Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
			`</Relationships>`,
		"word/document.xml": doc.String(),
		"word/styles.xml":   styles,
	}
	return writeZipFiles(outPath, files)
}

// ---- 图片：转格式 / 压缩 / 缩放 ----

func convertImage(inPath, outPath, format string, args convertArgs) (int, int, error) {
	raw, err := os.ReadFile(inPath)
	if err != nil {
		return 0, 0, fmt.Errorf("读取图片失败：%w", err)
	}
	img, srcFormat, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, fmt.Errorf("无法识别图片（支持 png/jpg/gif 输入）：%s。若是 webp/heic，请先在系统相册/画图里另存为 jpg 再转",
			filepath.Base(inPath))
	}
	_ = srcFormat
	img = resizeToFit(img, args.MaxWidth, args.MaxHeight)

	var buf bytes.Buffer
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpg":
		q := args.Quality
		if q <= 0 {
			q = 85
		}
		if q > 100 {
			q = 100
		}
		err = jpeg.Encode(&buf, flattenOnWhite(img), &jpeg.Options{Quality: q})
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("编码 %s 图片失败：%w（可换 png/jpg 再试）", format, err)
	}
	if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
		return 0, 0, fmt.Errorf("写入输出图片失败：%w", err)
	}
	b := img.Bounds()
	return b.Dx(), b.Dy(), nil
}

// flattenOnWhite jpg 无透明通道：透明像素铺白底，避免变黑。
func flattenOnWhite(img image.Image) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			if c.A < 255 {
				a := float64(c.A) / 255
				c.R = uint8(float64(c.R)*a + 255*(1-a))
				c.G = uint8(float64(c.G)*a + 255*(1-a))
				c.B = uint8(float64(c.B)*a + 255*(1-a))
				c.A = 255
			}
			out.SetRGBA(x, y, c)
		}
	}
	return out
}

// resizeToFit 等比缩放到 maxW/maxH 内（只缩不放），双线性采样。
func resizeToFit(img image.Image, maxW, maxH int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || (maxW <= 0 && maxH <= 0) {
		return img
	}
	scale := 1.0
	if maxW > 0 && w > maxW {
		scale = math.Min(scale, float64(maxW)/float64(w))
	}
	if maxH > 0 && h > maxH {
		scale = math.Min(scale, float64(maxH)/float64(h))
	}
	if scale >= 1 {
		return img
	}
	nw := max(1, int(math.Round(float64(w)*scale)))
	nh := max(1, int(math.Round(float64(h)*scale)))
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := (float64(y)+0.5)/scale - 0.5
		y0 := int(math.Floor(sy))
		fy := sy - float64(y0)
		for x := 0; x < nw; x++ {
			sx := (float64(x)+0.5)/scale - 0.5
			x0 := int(math.Floor(sx))
			fx := sx - float64(x0)
			var acc [4]float64
			for dy := 0; dy <= 1; dy++ {
				for dx := 0; dx <= 1; dx++ {
					weight := (1 - math.Abs(fx-float64(dx))) * (1 - math.Abs(fy-float64(dy)))
					px := clampInt(x0+dx, 0, w-1) + b.Min.X
					py := clampInt(y0+dy, 0, h-1) + b.Min.Y
					c := color.RGBAModel.Convert(img.At(px, py)).(color.RGBA)
					acc[0] += float64(c.R) * weight
					acc[1] += float64(c.G) * weight
					acc[2] += float64(c.B) * weight
					acc[3] += float64(c.A) * weight
				}
			}
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(math.Round(acc[0])), G: uint8(math.Round(acc[1])),
				B: uint8(math.Round(acc[2])), A: uint8(math.Round(acc[3])),
			})
		}
	}
	return out
}

func clampInt(v, lo, hi int) int {
	return min(max(v, lo), hi)
}
