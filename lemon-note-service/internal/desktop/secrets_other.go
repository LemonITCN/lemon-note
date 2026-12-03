//go:build !windows

package desktop

// macOS / Linux：主密钥靠文件权限 0600 保护（不用 cgo 调钥匙串）。
func protectKey(b []byte) ([]byte, error)   { return b, nil }
func unprotectKey(b []byte) ([]byte, error) { return b, nil }
