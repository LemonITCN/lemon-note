package selfupdate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 一台 TLS 服务器同时当 GitHub 接口（/api）和官网镜像（/releases/）。
func fakeBoth(t *testing.T, ghList any, current any, portalStatus int) (*Updater, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api":
			_ = json.NewEncoder(w).Encode(ghList)
		case r.URL.Path == "/releases/current.json":
			if portalStatus != 0 {
				w.WriteHeader(portalStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(current)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &Updater{APIURL: srv.URL + "/api", PortalBase: srv.URL + "/releases/", Client: srv.Client()}, srv
}

func ghRel(ver string, names ...string) map[string]any {
	var as []map[string]any
	for _, n := range names {
		as = append(as, map[string]any{"name": n, "browser_download_url": "https://github.example/" + ver + "/" + n, "size": 7})
	}
	return map[string]any{"tag_name": "v" + ver, "html_url": "https://github.example/tag/v" + ver, "published_at": "2026-12-03T00:00:00Z", "assets": as}
}

func portalCur(ver string, names ...string) map[string]any {
	var fs []map[string]any
	for _, n := range names {
		fs = append(fs, map[string]any{"name": n, "size": 9})
	}
	return map[string]any{"version": ver, "tag": "v" + ver, "dir": ver + "/", "notes": "官网说明", "files": fs}
}

func TestCheckPortalSameVersionPrefersPortal(t *testing.T) {
	u, srv := fakeBoth(t, []any{ghRel("0.2.0", "SHA256SUMS", "a.dmg", "server.tar.gz")}, portalCur("0.2.0", "SHA256SUMS", "a.dmg"), 0)
	rel, err := u.Check(context.Background())
	if err != nil || rel == nil || rel.Version != "0.2.0" || rel.Notes != "官网说明" {
		t.Fatalf("一样新时应用官网：%+v %v", rel, err)
	}
	a := rel.Asset("a.dmg")
	if a == nil || a.URL != srv.URL+"/releases/0.2.0/a.dmg" || a.Fallback != "https://github.example/0.2.0/a.dmg" || a.Size != 9 {
		t.Fatalf("官网文件与 GitHub 备用地址：%+v", a)
	}
	if s := rel.Asset("server.tar.gz"); s == nil || !strings.HasPrefix(s.URL, "https://github.example/") {
		t.Fatalf("官网没镜像的文件应补上 GitHub 的：%+v", s)
	}
}

func TestCheckPortalNewerOrOlder(t *testing.T) {
	u, _ := fakeBoth(t, []any{ghRel("0.2.0", "a.dmg")}, portalCur("0.3.0", "a.dmg"), 0)
	if rel, err := u.Check(context.Background()); err != nil || rel == nil || rel.Version != "0.3.0" || !strings.Contains(rel.Asset("a.dmg").URL, "/releases/0.3.0/") {
		t.Fatalf("官网更新时用官网：%+v %v", rel, err)
	}
	u, _ = fakeBoth(t, []any{ghRel("0.4.0", "a.dmg")}, portalCur("0.3.0", "a.dmg"), 0)
	if rel, err := u.Check(context.Background()); err != nil || rel == nil || rel.Version != "0.4.0" || rel.Asset("a.dmg").Fallback != "" {
		t.Fatalf("GitHub 更新时用 GitHub：%+v %v", rel, err)
	}
}

func TestCheckPortalOneSideFails(t *testing.T) {
	u, _ := fakeBoth(t, []any{ghRel("0.2.0", "a.dmg")}, nil, http.StatusInternalServerError)
	if rel, err := u.Check(context.Background()); err != nil || rel == nil || rel.Version != "0.2.0" {
		t.Fatalf("官网出错时用 GitHub：%+v %v", rel, err)
	}
	u, _ = fakeBoth(t, nil, portalCur("0.2.0", "a.dmg"), 0)
	u.APIURL = "https://127.0.0.1:1/api" // GitHub 连不上
	if rel, err := u.Check(context.Background()); err != nil || rel == nil || rel.Version != "0.2.0" {
		t.Fatalf("GitHub 连不上时用官网：%+v %v", rel, err)
	}
	u, _ = fakeBoth(t, []any{ghRel("0.2.0", "a.dmg")}, nil, http.StatusNotFound)
	if rel, err := u.Check(context.Background()); err != nil || rel == nil || rel.Version != "0.2.0" {
		t.Fatalf("官网还没有这个产品（404）时用 GitHub：%+v %v", rel, err)
	}
}

func TestParsePortalRejects(t *testing.T) {
	bad := []string{
		`{"version":"0.2.0","dir":"0.1.0/"}`,
		`{"version":"../x","dir":"../x/"}`,
		`not json`,
	}
	for _, b := range bad {
		if _, err := parsePortal(strings.NewReader(b), "https://p/", false); err == nil {
			t.Errorf("应拒绝 %s", b)
		}
	}
	rel, err := parsePortal(strings.NewReader(`{"version":"0.2.0","dir":"0.2.0/","files":[{"name":"../evil"},{"name":".hidden"},{"name":"ok.zip"}]}`), "https://p/", false)
	if err != nil || len(rel.Assets) != 1 || rel.Assets[0].URL != "https://p/0.2.0/ok.zip" {
		t.Fatalf("文件名过滤：%+v %v", rel, err)
	}
	if rel, err := parsePortal(strings.NewReader(`{"version":"0.3.0-beta.1","dir":"0.3.0-beta.1/"}`), "https://p/", false); rel != nil || err != nil {
		t.Fatalf("稳定通道跳过预发布：%v %v", rel, err)
	}
}

func TestPortalBaseEnv(t *testing.T) {
	t.Setenv("LEMON_NOTE_UPDATE_PORTAL", "")
	if PortalBase() != DefaultPortalBase {
		t.Fatal(PortalBase())
	}
	t.Setenv("LEMON_NOTE_UPDATE_PORTAL", "off")
	if PortalBase() != "" {
		t.Fatal("off 应关闭")
	}
	t.Setenv("LEMON_NOTE_UPDATE_PORTAL", "https://mirror.example/x")
	if PortalBase() != "https://mirror.example/x/" {
		t.Fatal(PortalBase())
	}
}
