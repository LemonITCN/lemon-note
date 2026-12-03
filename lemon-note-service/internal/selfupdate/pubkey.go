package selfupdate

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
)

// releasePublicKey 是发布签名的 Ed25519 公钥（32 字节，标准 base64），构建时写入：
//
//	go build -ldflags "-X github.com/LemonITCN/lemon-note/lemon-note-service/internal/selfupdate.releasePublicKey=<公钥>"
//
// scripts/lib.sh 的 ln_ldflags 在设置了环境变量 LEMON_NOTE_RELEASE_PUBKEY 时自动加上；CI 在配置了仓库 Secret
// RELEASE_SIGNING_KEY 时用 releasesign pubkey 从私钥算出公钥并设置它。空表示这个构建没有配置发布签名，客户端关闭在线升级。
//
// 私钥一旦用于正式发布就不要更换：换了以后，已经装好的旧版本验不过新版本的签名，只能手动下载新版本。
var releasePublicKey = ""

// ReleasePublicKey 返回构建时写入的发布签名公钥。没有写入时返回 (nil, nil)；写入的内容格式不对时返回错误（同样视为没有公钥）。
func ReleasePublicKey() (ed25519.PublicKey, error) {
	return ParsePublicKey(releasePublicKey)
}

// ParsePublicKey 解析标准 base64 的 Ed25519 公钥；空串返回 (nil, nil)。
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	b64 = strings.TrimSpace(b64)
	if b64 == "" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("发布签名公钥格式错误（应为 32 字节的标准 base64）")
	}
	return ed25519.PublicKey(b), nil
}
