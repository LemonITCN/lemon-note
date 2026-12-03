package app

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
)

func TestOpenDesktopOwner(t *testing.T) {
	dir := t.TempDir()
	o := DesktopOwner{UserID: ids.New(), SpaceID: ids.New(), Username: "me", DisplayName: "我"}
	a, err := OpenDesktop(context.Background(), DesktopConfig{DataDir: filepath.Join(dir, "data"), CacheDir: filepath.Join(dir, "cache"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Owner: o})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop(context.Background())
	svc := a.Services()
	if r := svc.Cat.SpaceRole(o.UserID, o.SpaceID); r != "owner" {
		t.Fatalf("本机所有者对个人空间的角色应为 owner，实际 %q", r)
	}
	req := httptest.NewRequest("POST", "/api/pages", strings.NewReader(`{"space_id":"`+o.SpaceID+`","title":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("建页失败 %d %s", w.Code, w.Body.String())
	}
}
