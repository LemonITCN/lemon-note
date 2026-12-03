// releasesign 是 Lemon Note 发布签名工具，维护者与 CI 用，不随程序发布。
//
//	go run ./internal/selfupdate/releasesign keygen <目录>
//	    生成 Ed25519 密钥对：<目录>/release-signing.key（32 字节种子的 base64，0600）与 release-signing.pub（公钥 base64）。
//	    已有文件时拒绝覆盖。私钥内容放仓库 Secret RELEASE_SIGNING_KEY。
//	RELEASE_SIGNING_KEY=<种子 base64> go run ./internal/selfupdate/releasesign pubkey
//	    打印私钥对应的公钥（一行 base64），CI 用它经 LEMON_NOTE_RELEASE_PUBKEY 写进核心（scripts/lib.sh 的 ln_ldflags）。
//	RELEASE_SIGNING_KEY=<种子 base64> go run ./internal/selfupdate/releasesign sign <文件>
//	    写出 <文件>.sig 并立即用对应公钥验证一遍。另设了 RELEASE_PUBLIC_KEY 时，私钥对应的公钥必须与它一致
//	    （防止换错密钥发出已安装的客户端验不过的版本）。
//	go run ./internal/selfupdate/releasesign verify <文件> [签名文件]
//	    校验签名（签名文件默认 <文件>.sig）。公钥取 RELEASE_PUBLIC_KEY，没有时由 RELEASE_SIGNING_KEY 算出。
//	go run ./internal/selfupdate/releasesign pem <公钥 base64>
//	    把公钥转成 PEM，可配合 openssl 手工校验：openssl pkeyutl -verify -pubin -inkey pub.pem -rawin -in SHA256SUMS -sigfile sig.bin
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/selfupdate"
)

const (
	envKey = "RELEASE_SIGNING_KEY"
	envPub = "RELEASE_PUBLIC_KEY"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "错误：", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("用法：releasesign keygen <目录> | pubkey | sign <文件> | verify <文件> [签名文件] | pem <公钥>")
	}
	switch args[0] {
	case "keygen":
		if len(args) != 2 {
			return errors.New("用法：releasesign keygen <目录>")
		}
		return keygen(args[1])
	case "pubkey":
		key, err := signingKey()
		if err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
		return nil
	case "sign":
		if len(args) != 2 {
			return errors.New("用法：releasesign sign <文件>")
		}
		return sign(args[1])
	case "verify":
		if len(args) != 2 && len(args) != 3 {
			return errors.New("用法：releasesign verify <文件> [签名文件]")
		}
		sig := args[1] + ".sig"
		if len(args) == 3 {
			sig = args[2]
		}
		return verify(args[1], sig)
	case "pem":
		if len(args) != 2 {
			return errors.New("用法：releasesign pem <公钥 base64>")
		}
		pub, err := selfupdate.ParsePublicKey(args[1])
		if err != nil || pub == nil {
			return errors.New("公钥格式错误（应为 32 字节的标准 base64）")
		}
		return printPEM(pub)
	}
	return fmt.Errorf("未知子命令：%s", args[0])
}

func signingKey() (ed25519.PrivateKey, error) {
	v := os.Getenv(envKey)
	if v == "" {
		return nil, fmt.Errorf("缺少环境变量 %s", envKey)
	}
	return selfupdate.ParseSigningKey(v)
}

// publicKey 校验用的公钥：RELEASE_PUBLIC_KEY，没有时由 RELEASE_SIGNING_KEY 算出。
func publicKey() (ed25519.PublicKey, error) {
	if v := os.Getenv(envPub); v != "" {
		pub, err := selfupdate.ParsePublicKey(v)
		if err != nil {
			return nil, fmt.Errorf("%s：%w", envPub, err)
		}
		return pub, nil
	}
	key, err := signingKey()
	if err != nil {
		return nil, fmt.Errorf("缺少公钥：设置 %s 或 %s", envPub, envKey)
	}
	return key.Public().(ed25519.PublicKey), nil
}

func keygen(dir string) error {
	keyPath := filepath.Join(dir, "release-signing.key")
	pubPath := filepath.Join(dir, "release-signing.pub")
	for _, p := range []string{keyPath, pubPath} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("%s 已存在，拒绝覆盖（换密钥会让已安装的旧版本无法在线升级）", p)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(pubPath, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("已生成：\n  私钥 %s（内容放仓库 Secret %s）\n  公钥 %s\n公钥（base64）：%s\n\n", keyPath, envKey, pubPath,
		base64.StdEncoding.EncodeToString(pub))
	return printPEM(pub)
}

func sign(file string) error {
	key, err := signingKey()
	if err != nil {
		return err
	}
	pub := key.Public().(ed25519.PublicKey)
	if v := os.Getenv(envPub); v != "" {
		want, err := selfupdate.ParsePublicKey(v)
		if err != nil {
			return fmt.Errorf("%s：%w", envPub, err)
		}
		if !bytes.Equal(pub, want) {
			return fmt.Errorf("签名私钥与 %s 不匹配，拒绝签名", envPub)
		}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	sig := selfupdate.SignSums(key, data)
	if err := selfupdate.VerifySums(pub, data, sig); err != nil {
		return err
	}
	if err := os.WriteFile(file+".sig", sig, 0o644); err != nil {
		return err
	}
	fmt.Printf("已签名：%s.sig\n", file)
	return nil
}

func verify(file, sigFile string) error {
	pub, err := publicKey()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(sigFile)
	if err != nil {
		return err
	}
	if err := selfupdate.VerifySums(pub, data, sig); err != nil {
		return err
	}
	fmt.Printf("签名有效：%s\n", file)
	return nil
}

func printPEM(pub ed25519.PublicKey) error {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}
	return pem.Encode(os.Stdout, &pem.Block{Type: "PUBLIC KEY", Bytes: der})
}
