package vault

import (
	"context"
	"fmt"
	"path"
	"strings"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/daily"
)

// 日记与模板设置的真源（docs/desktop.md §6.7）：引擎的空间设置（/api/daily/settings、/api/templates/settings，
// settings 表 space:<空间>:daily / templates，随引擎数据同步，网页版、云端工作区同一份）。
// vault.json 的 daily / templates 只是投影：引擎设置变了、相关页面改名或移动了，就按页面 id 算出仓库内路径写回 vault.json，
// 路径与 id 两种字段都写（folder + parent_id、template + template_id），给外部工具与人看。
// vault.settings.set 改 daily / templates 时先按路径（或 id）写进引擎，再投影；直接改 vault.json 的这两项不会生效
// （下次投影会覆盖），只有引擎里还没有设置时（老仓库第一次打开）才把 vault.json 里的路径迁进引擎。

var dailyMu sync.Mutex

// dailySpace 日记与模板设置属于哪个空间：本地仓库的空间、托管后的目标空间。完整副本（多空间）不投影。
func (v *Vault) dailySpace() string {
	if v.opts.MultiSpace || v.svc == nil {
		return ""
	}
	sc := v.scopes()
	if len(sc) == 0 {
		return ""
	}
	return sc[0].SpaceID
}

func dailyKey(space, kind string) string { return "space:" + space + ":" + kind }

// dirOfPage 页面在仓库里对应的文件夹（日记放在它下面）；空 id 是仓库根（或托管页面下面的根）。
func (v *Vault) dirOfPage(id string) (string, bool) {
	if id == "" {
		return "", true
	}
	if r, ok := v.ix.ofPage(id); ok {
		return pageDir(r), true
	}
	return "", false
}

// fileOfPage 页面文件的仓库内路径（模板）。
func (v *Vault) fileOfPage(id string) (string, bool) {
	if id == "" {
		return "", true
	}
	r, ok := v.ix.ofPage(id)
	if !ok {
		return "", false
	}
	return r.Path, true
}

// pageOfDir 仓库内文件夹 → 页面 id（文件夹页、带同名笔记的页面）。空串是根。
func (v *Vault) pageOfDir(dir string) (string, bool) {
	dir = cleanRel(dir)
	if dir == "" {
		return "", true
	}
	for _, r := range v.ix.all() {
		switch r.Kind {
		case kindPage, kindNote, kindFolder, kindDatabase:
			if strings.EqualFold(pageDir(r), dir) {
				return r.PageID, true
			}
		}
	}
	return "", false
}

// pageOfFile 仓库内 Markdown 文件 → 页面 id（模板路径可以不带 .md）。
func (v *Vault) pageOfFile(p string) (string, bool) {
	p = cleanRel(p)
	if p == "" {
		return "", true
	}
	if !isMarkdown(p) {
		p += ".md"
	}
	if r, ok := v.ix.get(p); ok && r.PageID != "" {
		return r.PageID, true
	}
	return "", false
}

// SetDailyTemplates 把日记与模板设置写进引擎（真源）：id 优先，没给 id 时按路径找页面；找不到回错误。之后投影回 vault.json。
func (v *Vault) SetDailyTemplates(ctx context.Context, d Daily, t Tmpl) error {
	space := v.dailySpace()
	if space == "" {
		return fmt.Errorf("这个仓库没有日记设置")
	}
	ds := daily.DailySettings{Format: d.Format, OpenOnStart: d.OpenOnStart, ParentID: d.ParentID, TemplateID: d.TemplateID}
	if ds.ParentID == "" {
		id, ok := v.pageOfDir(d.Folder)
		if !ok {
			return fmt.Errorf("日记文件夹 %s 不存在", d.Folder)
		}
		ds.ParentID = id
	}
	if ds.TemplateID == "" && strings.TrimSpace(d.Template) != "" {
		id, ok := v.pageOfFile(d.Template)
		if !ok {
			return fmt.Errorf("日记模板 %s 不存在", d.Template)
		}
		ds.TemplateID = id
	}
	ts := daily.TemplateSettings{DateFormat: t.DateFormat, TimeFormat: t.TimeFormat, ParentID: t.ParentID}
	if ts.ParentID == "" {
		id, ok := v.pageOfDir(t.Folder)
		if !ok {
			return fmt.Errorf("模板文件夹 %s 不存在", t.Folder)
		}
		ts.ParentID = id
	}
	if err := v.svc.Settings.PutJSON(ctx, v.actor(), dailyKey(space, "daily"), ds); err != nil {
		return err
	}
	if err := v.svc.Settings.PutJSON(ctx, v.actor(), dailyKey(space, "templates"), ts); err != nil {
		return err
	}
	v.ProjectDailyTemplates(ctx)
	return nil
}

// ProjectDailyTemplates 引擎里的日记与模板设置投影成 vault.json 的 daily / templates（有变化才写）。
// 引擎里还没有设置、vault.json 里的路径都找得到时，先把 vault.json 的迁进引擎（老仓库）。
func (v *Vault) ProjectDailyTemplates(ctx context.Context) {
	space := v.dailySpace()
	if space == "" || v.ix == nil {
		return
	}
	dailyMu.Lock()
	defer dailyMu.Unlock()
	var ds daily.DailySettings
	var ts daily.TemplateSettings
	hasD, _ := v.svc.Settings.GetJSON(ctx, dailyKey(space, "daily"), &ds)
	hasT, _ := v.svc.Settings.GetJSON(ctx, dailyKey(space, "templates"), &ts)
	cur := v.Settings()
	if !hasD {
		if id, ok := v.pageOfDir(cur.Daily.Folder); ok {
			ds = daily.DailySettings{ParentID: id, Format: cur.Daily.Format, OpenOnStart: cur.Daily.OpenOnStart}
			if tid, ok := v.pageOfFile(cur.Daily.Template); ok {
				ds.TemplateID = tid
			}
			if cur.Daily.Folder != "" || cur.Daily.Template != "" || cur.Daily.OpenOnStart {
				_ = v.svc.Settings.PutJSON(ctx, v.actor(), dailyKey(space, "daily"), ds)
			}
		}
	}
	if !hasT {
		if id, ok := v.pageOfDir(cur.Templates.Folder); ok {
			ts = daily.TemplateSettings{ParentID: id, DateFormat: cur.Templates.DateFormat, TimeFormat: cur.Templates.TimeFormat}
			if cur.Templates.Folder != "" {
				_ = v.svc.Settings.PutJSON(ctx, v.actor(), dailyKey(space, "templates"), ts)
			}
		}
	}
	if ds.Format == "" {
		ds.Format = "YYYY-MM-DD"
	}
	if ts.DateFormat == "" {
		ts.DateFormat = "YYYY-MM-DD"
	}
	if ts.TimeFormat == "" {
		ts.TimeFormat = "HH:mm"
	}
	nd := Daily{Format: ds.Format, OpenOnStart: ds.OpenOnStart, ParentID: ds.ParentID, TemplateID: ds.TemplateID}
	if dir, ok := v.dirOfPage(ds.ParentID); ok {
		nd.Folder = dir
	} else {
		nd.Folder = cur.Daily.Folder // 页面还没写出：路径先不动
	}
	if f, ok := v.fileOfPage(ds.TemplateID); ok {
		nd.Template = strings.TrimSuffix(f, path.Ext(f))
	} else {
		nd.Template = cur.Daily.Template
	}
	nt := Tmpl{DateFormat: ts.DateFormat, TimeFormat: ts.TimeFormat, ParentID: ts.ParentID}
	if dir, ok := v.dirOfPage(ts.ParentID); ok {
		nt.Folder = dir
	} else {
		nt.Folder = cur.Templates.Folder
	}
	if nd == cur.Daily && nt == cur.Templates {
		return
	}
	if _, err := v.SetSettings(func(s *Settings) { s.Daily, s.Templates = nd, nt }); err != nil {
		v.log.Warn("写日记与模板设置的投影失败", "err", err)
	}
}
