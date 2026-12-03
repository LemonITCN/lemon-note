package vault

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/daily"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
)

// 日记 / 模板设置只有一个真源（引擎）：按路径设置写进引擎；引擎设置改了、文件夹改名了，vault.json 跟着投影（路径与 id 一致）。
func TestDailyTemplatesSingleSource(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	defer v.Close(ctx)
	folder := v.mustCreate(t, pages.CreateInput{Title: "日记"})
	tpl := v.mustCreate(t, pages.CreateInput{Title: "日记模板"})
	child := v.mustCreate(t, pages.CreateInput{Title: "第一天", ParentID: folder.ID})
	_ = child
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := v.SetDailyTemplates(ctx, Daily{Folder: "日记", Format: "YYYY/MM/DD", Template: "日记模板"}, Tmpl{Folder: "", DateFormat: "YYYY-MM-DD", TimeFormat: "HH:mm"}); err != nil {
		t.Fatal(err)
	}
	var ds daily.DailySettings
	if _, err := v.svc.Settings.GetJSON(ctx, dailyKey(v.Info.SpaceID, "daily"), &ds); err != nil || ds.ParentID != folder.ID || ds.TemplateID != tpl.ID || ds.Format != "YYYY/MM/DD" {
		t.Fatalf("按路径设置应写进引擎：%+v", ds)
	}
	s := v.Settings()
	if s.Daily.ParentID != folder.ID || s.Daily.Folder != "日记" || s.Daily.Template != "日记模板" || s.Daily.TemplateID != tpl.ID {
		t.Fatalf("vault.json 应投影出路径与 id：%+v", s.Daily)
	}
	info, _, _ := ReadInfo(root)
	if info.Settings.Daily.ParentID != folder.ID {
		t.Fatal("投影应写进 vault.json 文件")
	}
	// 文件夹改名：路径跟着变
	title := "每日记录"
	if _, err := v.svc.Pages.Update(ctx, v.Info.OwnerID, folder.ID, pages.Patch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if s := v.Settings(); s.Daily.Folder != "每日记录" || s.Daily.ParentID != folder.ID {
		t.Fatalf("文件夹改名后投影应跟着变：%+v", s.Daily)
	}
	// 经引擎接口（网页版、同步）改设置：投影跟着变
	if err := v.svc.Settings.PutJSON(ctx, v.actor(), dailyKey(v.Info.SpaceID, "daily"), daily.DailySettings{Format: "DD.MM.YYYY"}); err != nil {
		t.Fatal(err)
	}
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if s := v.Settings(); s.Daily.Format != "DD.MM.YYYY" || s.Daily.Folder != "" || s.Daily.ParentID != "" {
		t.Fatalf("引擎设置改了投影应跟着变：%+v", s.Daily)
	}
	// 找不到的路径：报错，不写
	if err := v.SetDailyTemplates(ctx, Daily{Folder: "不存在"}, Tmpl{}); err == nil {
		t.Fatal("找不到的文件夹应报错")
	}
}
