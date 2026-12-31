//go:build darwin

package server

// mcpTokenStorageNote 兜底文案（钥匙串不可用时）；正常路径走
// mcpStorageNote() 动态文案。macOS：token 存系统钥匙串。
const mcpTokenStorageNote = "OAuth token 存 macOS 系统钥匙串（Keychain）"
