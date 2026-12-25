//go:build windows

package server

import (
	"encoding/base64"
	"strings"
	"syscall"
	"unsafe"
)

const dpapiPrefix = "dpapi:"

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	crypt32                = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData   = crypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
	kernel32Sec            = syscall.NewLazyDLL("kernel32.dll")
	procLocalFree          = kernel32Sec.NewProc("LocalFree")
)

func isSensitiveEnvKey(key string) bool {
	up := strings.ToUpper(strings.TrimSpace(key))
	for _, kw := range []string{"PASS", "TOKEN", "SECRET", "KEY", "AUTH"} {
		if strings.Contains(up, kw) {
			return true
		}
	}
	return false
}

func protectSecret(plain string) string {
	if plain == "" || strings.HasPrefix(plain, dpapiPrefix) {
		return plain
	}
	raw := []byte(plain)
	inBlob := dataBlob{cbData: uint32(len(raw)), pbData: &raw[0]}
	var outBlob dataBlob
	r1, _, _ := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, 0, 0, 0,
		0x01, // CRYPTPROTECT_UI_FORBIDDEN
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 || outBlob.pbData == nil {
		return plain
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	enc := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	return dpapiPrefix + base64.StdEncoding.EncodeToString(enc)
}

func unprotectSecret(val string) string {
	if !strings.HasPrefix(val, dpapiPrefix) {
		return val
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(val, dpapiPrefix))
	if err != nil || len(cipherBytes) == 0 {
		return val
	}
	inBlob := dataBlob{cbData: uint32(len(cipherBytes)), pbData: &cipherBytes[0]}
	var outBlob dataBlob
	r1, _, _ := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, 0, 0, 0,
		0x01, // CRYPTPROTECT_UI_FORBIDDEN
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 || outBlob.pbData == nil {
		return val
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	plain := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	return string(plain)
}
