package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/selfupdate"
)

func TestSignAndVerify(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"keygen", dir}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"keygen", dir}); err == nil || !strings.Contains(err.Error(), "拒绝覆盖") {
		t.Fatalf("已有密钥时应拒绝覆盖：%v", err)
	}
	seed, _ := os.ReadFile(filepath.Join(dir, "release-signing.key"))
	pubB64, _ := os.ReadFile(filepath.Join(dir, "release-signing.pub"))
	sums := filepath.Join(dir, "SHA256SUMS")
	_ = os.WriteFile(sums, []byte(strings.Repeat("ab", 32)+"  LemonNote-0.2.0-macos-universal.dmg\n"), 0o644)

	t.Setenv(envKey, strings.TrimSpace(string(seed)))
	t.Setenv(envPub, strings.TrimSpace(string(pubB64)))
	if err := run([]string{"sign", sums}); err != nil {
		t.Fatal(err)
	}
	pub, _ := selfupdate.ParsePublicKey(string(pubB64))
	data, _ := os.ReadFile(sums)
	sig, _ := os.ReadFile(sums + ".sig")
	if err := selfupdate.VerifySums(pub, data, sig); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"verify", sums}); err != nil {
		t.Fatal(err)
	}

	// 私钥与 RELEASE_PUBLIC_KEY 对不上：拒绝签名
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	t.Setenv(envPub, base64.StdEncoding.EncodeToString(other))
	if err := run([]string{"sign", sums}); err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Fatalf("应拒绝：%v", err)
	}
	if err := run([]string{"verify", sums}); err == nil {
		t.Fatal("别的公钥应验不过")
	}
}
