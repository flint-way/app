//go:build !windows

package server

// mcpTokenStorageNote 明示 token 存储方式（UI 健康面板展示）。
// macOS/Linux 降级：未接系统钥匙串（Keychain/libsecret），token 明文存
// 本地文件，仅靠 0600 权限保护；同用户进程可读。接钥匙串列入 TODO。
const mcpTokenStorageNote = "OAuth token 存本地文件（0600，未接系统钥匙串，同用户进程可读）"
