//go:build !windows && !darwin

package tools

import "context"

// Linux 等其他平台：剪贴板图片明确降级（文本读写仍走 core platform
// 的 wl-paste/xclip 通道，不受影响）。不静默假装成功。
func readClipboardImagePNG(context.Context) ([]byte, error) {
	return nil, ErrClipboardImageUnsupported
}

func writeClipboardImagePNG(context.Context, []byte) error {
	return ErrClipboardImageUnsupported
}
