//go:build !windows && !darwin

package server

// mcpTokenStorageNote 兜底文案（正常路径走 mcpStorageNote() 动态文案）。
// Linux 显式降级：无统一系统钥匙串，token 明文存本地文件 0600，
// 同用户进程可读——降级明示，绝不静默。
const mcpTokenStorageNote = "本平台未接系统钥匙串：OAuth token 明文存本地文件（0600，同用户进程可读）"
