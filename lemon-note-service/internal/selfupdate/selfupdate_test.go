package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"v0.1.0", "0.1.0", 0},
		{"0.1.1", "0.1.0", 1},
		{"0.2.0", "0.10.0", -1},
		{"1.0.0", "0.99.99", 1},
		{"0.1.0-dev", "0.1.0", -1},
		{"0.1.0", "0.1.0-dev", 1},
		{"0.1.0-rc.2", "0.1.0-rc.10", -1},
		{"0.1.0-alpha", "0.1.0-beta", -1},
		{"0.1.0-1", "0.1.0-alpha", -1},
		{"0.1.0.5", "0.1.0", 1},
		{"0.1.0.42", "0.1.0.9", 1}, // CI 构建号（scripts/version.sh）
		{"0.1.0.42", "0.1.0-dev", 1},
		{"0.1", "0.1.0", 0},
		{"0.1.0+abc", "0.1.0", 0},
		{"garbage", "0.0.1", -1},
		{"0.0.1", "garbage", 1},
		{"1.x.0", "0.1.0", -1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d，期望 %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	m, err := ParseSums([]byte(h + "  LemonNote-0.2.0-macos-universal.dmg\n" + h + " *lemon-note_0.2.0_amd64.deb\r\n\n"))
	if err != nil || m["LemonNote-0.2.0-macos-universal.dmg"] != h || m["lemon-note_0.2.0_amd64.deb"] != h {
		t.Fatalf("解析失败：%v %v", m, err)
	}
	for _, bad := range []string{
		h + "  ../evil\n",
		h + "  dir/file\n",
		"xyz  file\n",
		h + "  a\n" + h + "  a\n",
	} {
		if _, err := ParseSums([]byte(bad)); err == nil {
			t.Errorf("应拒绝：%q", bad)
		}
	}
}

func TestSignVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key, err := ParseSigningKey(base64.StdEncoding.EncodeToString(priv.Seed()))
	if err != nil || !key.Equal(priv) {
		t.Fatalf("解析私钥：%v", err)
	}
	sums := []byte(strings.Repeat("ab", 32) + "  a.dmg\n")
	sig := SignSums(key, sums)
	if err := VerifySums(pub, sums, sig); err != nil {
		t.Fatal(err)
	}
	if err := VerifySums(pub, append(sums, 'x'), sig); !errors.Is(err, ErrBadSignature) {
		t.Fatal("清单被改动应验不过")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := VerifySums(other, sums, sig); !errors.Is(err, ErrBadSignature) {
		t.Fatal("别的公钥应验不过")
	}
	if err := VerifySums(pub, sums, []byte("不是签名")); !errors.Is(err, ErrBadSignature) {
		t.Fatal("坏签名文件应验不过")
	}
	if _, err := ParseSigningKey("AAAA"); err == nil {
		t.Fatal("长度不对的私钥应拒绝")
	}
}

func TestPublicKey(t *testing.T) {
	// 测试程序没有经 -ldflags 写入公钥：等于没有配置发布签名
	if k, err := ReleasePublicKey(); k != nil || err != nil {
		t.Fatalf("没有写入公钥时应为 (nil, nil)：%v %v", k, err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if k, err := ParsePublicKey(" " + base64.StdEncoding.EncodeToString(pub) + "\n"); err != nil || !k.Equal(pub) {
		t.Fatalf("解析公钥：%v", err)
	}
	for _, bad := range []string{"AAAA", "不是 base64"} {
		if _, err := ParsePublicKey(bad); err == nil {
			t.Errorf("应拒绝 %q", bad)
		}
	}
}

func fakeAPI(t *testing.T, status int, list any) (*httptest.Server, *string) {
	t.Helper()
	ua := new(string)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*ua = r.Header.Get("User-Agent")
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(list)
	}))
	t.Cleanup(srv.Close)
	return srv, ua
}

func TestCheckPicksLatestStable(t *testing.T) {
	srv, ua := fakeAPI(t, 0, []map[string]any{
		{"tag_name": "v0.3.0-rc.1", "prerelease": true, "published_at": "2026-12-03T00:00:00Z"},
		{"tag_name": "v9.0.0", "draft": true, "published_at": "2026-12-03T00:00:00Z"},
		{"tag_name": "tools-x-1.0", "published_at": "2026-12-03T00:00:00Z"},
		{"tag_name": "v0.1.0.42", "published_at": "2026-12-01T00:00:00Z"},
		{"tag_name": "v0.2.0", "name": "Lemon Note 0.2.0", "body": "说明", "html_url": "https://example.invalid/r",
			"published_at": "2026-12-02T00:00:00Z",
			"assets":       []map[string]any{{"name": "SHA256SUMS", "browser_download_url": "https://example.invalid/s", "size": 10}}},
		{"tag_name": "vgarbage", "published_at": "2026-12-02T00:00:00Z"},
	})
	rel, err := (&Updater{APIURL: srv.URL, Client: srv.Client()}).Check(context.Background())
	if err != nil || rel == nil || rel.Version != "0.2.0" || rel.Notes != "说明" || rel.Asset(SumsName) == nil || rel.Asset("x") != nil {
		t.Fatalf("应挑出 0.2.0：%+v %v", rel, err)
	}
	if !strings.HasPrefix(*ua, "LemonNote/") {
		t.Fatalf("User-Agent：%q", *ua)
	}
}

func TestCheckNoRelease(t *testing.T) {
	srv, _ := fakeAPI(t, http.StatusNotFound, nil)
	if rel, err := (&Updater{APIURL: srv.URL, Client: srv.Client()}).Check(context.Background()); rel != nil || err != nil {
		t.Fatalf("没有正式版时应为 (nil, nil)：%v %v", rel, err)
	}
	srv, _ = fakeAPI(t, 0, []map[string]any{{"tag_name": "v1.0.0-beta.1", "prerelease": true}})
	if rel, err := (&Updater{APIURL: srv.URL, Client: srv.Client()}).Check(context.Background()); rel != nil || err != nil {
		t.Fatalf("只有预发布版时应为 (nil, nil)：%v %v", rel, err)
	}
}

func TestCheckErrors(t *testing.T) {
	srv, _ := fakeAPI(t, http.StatusForbidden, nil)
	if _, err := (&Updater{APIURL: srv.URL, Client: srv.Client()}).Check(context.Background()); err == nil || !strings.Contains(err.Error(), "限流") {
		t.Fatalf("限流：%v", err)
	}
	srv, _ = fakeAPI(t, http.StatusInternalServerError, nil)
	if _, err := (&Updater{APIURL: srv.URL, Client: srv.Client()}).Check(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "检查新版本失败：HTTP 500") {
		t.Fatalf("HTTP 500：%v", err)
	}
}

func TestHTTPSOnlyRedirect(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) }))
	t.Cleanup(plain.Close)
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusFound)
	}))
	t.Cleanup(tls.Close)
	c := tls.Client()
	c.CheckRedirect = DefaultClient().CheckRedirect
	_, err := (&Updater{APIURL: tls.URL, Client: c}).Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("重定向到 HTTP 应拒绝：%v", err)
	}
}

func TestReplaceExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app")
	_ = os.WriteFile(exe, []byte("old"), 0o755)
	nf := filepath.Join(dir, ".new")
	_ = os.WriteFile(nf, []byte("new"), 0o755)
	if err := ReplaceExecutable(exe, nf); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new" {
		t.Fatal("应换成新文件")
	}
	if _, err := os.Stat(nf); err == nil {
		t.Fatal("新文件应已改名过去")
	}
	if runtime.GOOS == "windows" {
		if b, _ := os.ReadFile(exe + ".old"); string(b) != "old" {
			t.Fatal("Windows 上旧文件应改名为 .old")
		}
	}
}

// beta 通道：预发布版也算，取版本号最大的；稳定通道跳过预发布（含标成正式但版本号带预发布标记的）。
func TestCheckBetaChannel(t *testing.T) {
	srv, _ := fakeAPI(t, 0, []map[string]any{
		{"tag_name": "v0.3.0-rc.1", "prerelease": true},
		{"tag_name": "v0.2.1-beta.2"},
		{"tag_name": "v0.2.0"},
	})
	rel, err := (&Updater{APIURL: srv.URL, Client: srv.Client(), Beta: true}).Check(context.Background())
	if err != nil || rel == nil || rel.Version != "0.3.0-rc.1" {
		t.Fatalf("beta 通道应挑出 0.3.0-rc.1：%+v %v", rel, err)
	}
	rel, err = (&Updater{APIURL: srv.URL, Client: srv.Client()}).Check(context.Background())
	if err != nil || rel == nil || rel.Version != "0.2.0" {
		t.Fatalf("稳定通道应挑出 0.2.0：%+v %v", rel, err)
	}
}
