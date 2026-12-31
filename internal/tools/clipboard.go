package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/platform"
	"github.com/flint-way/core/tool"
)

// ClipboardTool 是 app 侧剪贴板工具，替代 core 的纯文本版（同名
// "clipboard"，注册时只挂这一份）：文本 read/write 行为不变，另补
// 图片 read_image/write_image。图片读写 Windows/macOS 原生实现，
// Linux 等其他平台明确降级报错（见 clipboard_image_*.go）。
type ClipboardTool struct{}

var (
	// ErrNoClipboardImage 剪贴板里当前没有图片（有人话提示，调用方可区分）。
	ErrNoClipboardImage = errors.New("剪贴板里没有图片（可能复制的是文本或文件）；先复制一张图片再试，或把图片保存为文件后用附件发给我")
	// ErrClipboardImageUnsupported 当前平台不支持剪贴板图片读写。
	ErrClipboardImageUnsupported = errors.New("当前平台暂不支持剪贴板图片读写（Windows/macOS 可用，Linux 已明确降级）；文本剪贴板仍可用，图片请先保存为文件再用附件或路径给我")
)

const maxClipboardImageBytes = 20 << 20 // 与附件总上限一致

func (t *ClipboardTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategorySystem,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *ClipboardTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "clipboard",
		Description: "读写本机系统剪贴板：action=read/write 读写文本；read_image 把剪贴板图片存为 PNG 文件并返回路径（可再作为附件/用视觉模型看）；" +
			"write_image 把本地图片文件（png/jpg/gif）写入剪贴板，用户可直接粘贴到微信/文档。图片读写支持 Windows/macOS，Linux 明确降级报错。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"read", "write", "read_image", "write_image"},
					"description": "read 读文本；write 写文本；read_image 读图片存文件；write_image 把图片文件写入剪贴板",
				},
				"text": map[string]any{
					"type":        "string",
					"description": "仅 action=write 时需要，要写入剪贴板的文本",
				},
				"input_path": map[string]any{
					"type":        "string",
					"description": "仅 action=write_image 时需要，本地图片文件路径（png/jpg/gif）",
				},
				"output_path": map[string]any{
					"type":        "string",
					"description": "仅 action=read_image 时可选，PNG 保存路径（默认系统临时目录 flintway-clipboard-*.png）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *ClipboardTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action     string `json:"action"`
		Text       string `json:"text"`
		InputPath  string `json:"input_path"`
		OutputPath string `json:"output_path"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", fmt.Errorf("参数解析失败，请检查 JSON 格式：%w", err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	switch args.Action {
	case "read":
		txt, err := platform.ReadClipboard(runCtx)
		if err != nil {
			return "", fmt.Errorf("读取剪贴板文本失败：%w", err)
		}
		return txt, nil
	case "write":
		if err := platform.WriteClipboard(runCtx, args.Text); err != nil {
			return "", fmt.Errorf("写入剪贴板文本失败：%w", err)
		}
		return fmt.Sprintf("已写入剪贴板（%d 字节）", len(args.Text)), nil
	case "read_image":
		return readClipboardImageToFile(runCtx, args.OutputPath)
	case "write_image":
		return writeImageFileToClipboard(runCtx, args.InputPath)
	default:
		return "", fmt.Errorf("不支持的 action: %s（可选 read / write / read_image / write_image）", args.Action)
	}
}

func readClipboardImageToFile(ctx context.Context, outputPath string) (string, error) {
	data, err := ReadClipboardImagePNG(ctx)
	if err != nil {
		return "", err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("剪贴板图片数据损坏，无法解码：%w", err)
	}
	out := strings.TrimSpace(outputPath)
	if out == "" {
		out = filepath.Join(os.TempDir(),
			fmt.Sprintf("flintway-clipboard-%s.png", time.Now().Format("20060102-150405.000")))
	} else {
		validated, err := localtools.ValidateSafeWritePath(out)
		if err != nil {
			return "", fmt.Errorf("保存路径不安全或不可用：%w", err)
		}
		out = validated
		if !strings.EqualFold(filepath.Ext(out), ".png") {
			out += ".png"
		}
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", fmt.Errorf("创建保存目录失败：%w", err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return "", fmt.Errorf("保存剪贴板图片失败：%w", err)
	}
	b, _ := json.Marshal(map[string]any{
		"ok":     true,
		"path":   out,
		"mime":   "image/png",
		"width":  cfg.Width,
		"height": cfg.Height,
		"bytes":  len(data),
		"attachment": map[string]any{
			"path": out, "name": filepath.Base(out),
			"mime": "image/png", "type": "image",
		},
		"hint": "图片已保存到 path；需要我看图时可把它作为对话附件，或用支持视觉的模型读取该文件。",
	})
	return string(b), nil
}

func writeImageFileToClipboard(ctx context.Context, inputPath string) (string, error) {
	if strings.TrimSpace(inputPath) == "" {
		return "", fmt.Errorf("write_image 需要 input_path（本地图片文件路径，png/jpg/gif）")
	}
	validated, err := localtools.ValidateSafeReadPath(inputPath)
	if err != nil {
		return "", fmt.Errorf("图片路径不安全或不可用：%w", err)
	}
	info, err := os.Stat(validated)
	if err != nil {
		return "", fmt.Errorf("图片文件不存在：%s", validated)
	}
	if info.IsDir() {
		return "", fmt.Errorf("input_path 是目录，不是图片文件：%s", validated)
	}
	if info.Size() > maxClipboardImageBytes {
		return "", fmt.Errorf("图片过大（%.1fMB，上限 20MB），请先用 pc_file_convert 压缩后再写入剪贴板",
			float64(info.Size())/(1<<20))
	}
	raw, err := os.ReadFile(validated)
	if err != nil {
		return "", fmt.Errorf("读取图片文件失败：%w", err)
	}
	pngData, w, h, err := normalizeToPNG(raw)
	if err != nil {
		return "", fmt.Errorf("无法识别图片格式（支持 png/jpg/gif）：%s", filepath.Base(validated))
	}
	if err := WriteClipboardImagePNG(ctx, pngData); err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]any{
		"ok": true, "path": validated, "width": w, "height": h,
		"hint": "图片已写入剪贴板，用户可在微信/文档等应用里直接粘贴。",
	})
	return string(b), nil
}

// normalizeToPNG 把 png/jpg/gif 字节统一转 PNG（剪贴板写入只走 PNG 通道）。
func normalizeToPNG(raw []byte) (data []byte, width, height int, err error) {
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0, err
	}
	b := img.Bounds()
	if format == "png" {
		return raw, b.Dx(), b.Dy(), nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), b.Dx(), b.Dy(), nil
}

// ReadClipboardImagePNG 读取系统剪贴板图片并返回 PNG 字节。
// 无图片返回 ErrNoClipboardImage；平台不支持返回
// ErrClipboardImageUnsupported。供工具与桌面宿主桥共用。
func ReadClipboardImagePNG(ctx context.Context) ([]byte, error) {
	data, err := readClipboardImagePNG(ctx)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrNoClipboardImage
	}
	if len(data) > maxClipboardImageBytes {
		return nil, fmt.Errorf("剪贴板图片过大（%.1fMB，上限 20MB），请先保存为文件并压缩后再给我",
			float64(len(data))/(1<<20))
	}
	return data, nil
}

// WriteClipboardImagePNG 把 PNG 字节写入系统剪贴板。
func WriteClipboardImagePNG(ctx context.Context, pngData []byte) error {
	if len(pngData) == 0 {
		return fmt.Errorf("没有图片数据可写入剪贴板")
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(pngData)); err != nil {
		return fmt.Errorf("图片数据损坏，无法写入剪贴板：%w", err)
	}
	return writeClipboardImagePNG(ctx, pngData)
}
