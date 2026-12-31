package server

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// handleScreenAttachment 把 pc_screen_inspect 截屏结果一键转成对话附件：
// 前端工具结果卡点「截屏直接问」时带截屏 path 调用，返回与上传附件
// 同形状的 data URL 附件，前端直接 setAttachments 入输入区。
//
// 安全边界：只接受系统临时目录下 flintway-screen-*.png（截屏工具的
// 命名约定），拒绝任意路径读取；校验 PNG 魔数与大小上限。
func (s *Server) handleScreenAttachment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := readJSONBody(r, &req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "缺少截屏 path：请从 pc_screen_inspect 的截屏结果卡点「截屏直接问」",
		})
		return
	}
	att, errMsg := loadScreenAttachment(req.Path)
	if errMsg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": errMsg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "attachment": att})
}

const maxScreenAttachmentBytes = 20 << 20

var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// loadScreenAttachment 校验并读取截屏文件，返回附件 map；
// 第二个返回值是人话错误（空=成功）。
func loadScreenAttachment(rawPath string) (map[string]any, string) {
	abs, err := filepath.Abs(strings.TrimSpace(rawPath))
	if err != nil {
		return nil, "截屏路径无效，请重新截屏后再点「截屏直接问」"
	}
	abs = filepath.Clean(abs)
	base := filepath.Base(abs)
	if !strings.HasPrefix(base, "flintway-screen-") ||
		!strings.EqualFold(filepath.Ext(base), ".png") {
		return nil, "只接受 pc_screen_inspect 生成的截屏文件（flintway-screen-*.png）"
	}
	tmpDir, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		tmpDir = filepath.Clean(os.TempDir())
	}
	dir := filepath.Dir(abs)
	if realDir, err := filepath.EvalSymlinks(dir); err == nil {
		dir = realDir
	}
	if !strings.EqualFold(dir, tmpDir) {
		return nil, "截屏文件不在系统临时目录，已拒绝读取；请重新截屏"
	}
	// 防符号链接把临时目录里的名字指向别处。
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		if !strings.EqualFold(filepath.Dir(real), tmpDir) {
			return nil, "截屏文件指向临时目录之外，已拒绝读取；请重新截屏"
		}
		abs = real
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return nil, "截屏文件已不存在（可能被系统清理），请重新截屏后再问"
	}
	if info.Size() > maxScreenAttachmentBytes {
		return nil, "截屏文件过大（超过 20MB），请缩小屏幕区域或压缩后用附件上传"
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, "读取截屏文件失败，请重新截屏后再问"
	}
	if len(data) < len(pngMagic) || string(data[:len(pngMagic)]) != string(pngMagic) {
		return nil, "截屏文件不是有效的 PNG 图片，请重新截屏"
	}
	return map[string]any{
		"url":  "data:image/png;base64," + base64.StdEncoding.EncodeToString(data),
		"name": base,
		"mime": "image/png",
		"type": "image",
	}, ""
}
