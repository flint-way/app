//go:build windows

package server

// mcpTokenStorageNote 明示 token 存储方式（UI 健康面板展示）。
// Windows：protectSecret 走 DPAPI（当前用户密钥加密）+ 文件权限收紧。
const mcpTokenStorageNote = "OAuth token 经 Windows DPAPI 加密后存本地文件（0600）"
