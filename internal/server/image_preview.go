package server

// 图片内嵌预览通道：GET /api/fs/image?path=<工作区相对路径> 返回
// {path, mime, size, data_url}，供右栏「预览」与对话内缩略图/大图
// 直接 <img src=data_url> 渲染（Wails 桥只回文本 JSON，与
// screen.capture 的 data URL 口径一致，不走二进制响应）。
//
// 路径安全复用既有两层校验，不另造轮子：
//   - currentSandbox().ValidatePath：工作区边界 + 符号链接逃逸 +
//     内部已调 path_guard 的 ValidateSafeReadPath；
//   - 再显式过一遍 localtools.ValidateSafeReadPath（path_guard），
//     拦截凭据目录/浏览器密钥库/Flintway 配置目录。
// 另加图片专属约束：扩展名白名单 + 内容嗅探 mime 必须为图片 +
// 大小上限，杜绝把任意文件当图片通道读出。

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/flint-way/core/localtools"
)

// maxImagePreviewBytes 图片预览大小上限（生成图通常 <10MB）。
const maxImagePreviewBytes = 20 << 20

var imageExtMime = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
	".bmp":  "image/bmp",
}

// isPreviewableImagePath 前后端一致的图片扩展名判定（不含 svg：
// svg 走 PreviewPane 的沙箱 iframe 渲染，不进 <img> data URL 通道）。
func isPreviewableImagePath(p string) bool {
	_, ok := imageExtMime[strings.ToLower(filepath.Ext(strings.TrimSpace(p)))]
	return ok
}

func (s *Server) handleFSImage(w http.ResponseWriter, r *http.Request) {
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path 不能为空"})
		return
	}
	if !isPreviewableImagePath(relPath) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "仅支持预览 png/jpg/webp/gif/bmp 图片"})
		return
	}
	absPath, err := s.currentSandbox().ValidatePath(relPath)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	// path_guard 复检（ValidatePath 内部已含，这里显式再过一遍，
	// 防沙箱 Unrestricted 等配置变化时凭据目录拦截失效）。
	if _, err := localtools.ValidateSafeReadPath(absPath); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(absPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	if info.IsDir() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "目标路径是目录"})
		return
	}
	if info.Size() > maxImagePreviewBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "图片超过 20MB 预览上限"})
		return
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		writeInternalError(w, "读取图片失败", err)
		return
	}
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") || mime == "image/svg+xml" {
		// 扩展名像图片但内容不是：拒绝，避免借图片通道读任意文件。
		// webp 嗅探在部分 Go 版本返回 application/octet-stream，
		// 按扩展名兜底放行（内容仍须过 RIFF/WEBP 魔数校验）。
		if !(strings.HasSuffix(strings.ToLower(relPath), ".webp") && sniffImageExt(data) == "webp") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "文件内容不是可预览的图片"})
			return
		}
		mime = "image/webp"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":     filepath.ToSlash(relPath),
		"mime":     mime,
		"size":     info.Size(),
		"data_url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data),
	})
}

// generatedImageRelPath 从 generate_image 工具结果文本里提取工作区
// 相对路径（generated-images/...），供流式 tool 事件 file_path 与
// 历史会话重建时定位预览图。优先认工具结果里的显式标记行，
// 旧结果（只有绝对路径）按 generated-images/ 段兜底提取。
var (
	generatedImageMarkerRe = regexp.MustCompile(`图片预览路径（工作区相对）：([^\s，。）)]+)`)
	generatedImagePathRe   = regexp.MustCompile(`(generated-images[/\\][^\s，。）)]+\.(?:png|jpe?g|webp|gif|bmp))`)
)

func generatedImageRelPath(toolResult string) string {
	if m := generatedImageMarkerRe.FindStringSubmatch(toolResult); m != nil {
		p := strings.ReplaceAll(strings.TrimSpace(m[1]), "\\", "/")
		if isPreviewableImagePath(p) && !strings.Contains(p, "..") {
			return p
		}
	}
	if m := generatedImagePathRe.FindStringSubmatch(toolResult); m != nil {
		return strings.ReplaceAll(m[1], "\\", "/")
	}
	return ""
}
