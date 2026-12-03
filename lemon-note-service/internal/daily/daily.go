package daily

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/settings"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/web"
	"github.com/go-chi/chi/v5"
)

// 接口（desktop.md §13.6）：
//
//	GET  /api/daily/settings?space=        日记设置（空间级 settings 键 space:<id>:daily）
//	PUT  /api/daily/settings?space=        改日记设置（空间管理员）
//	POST /api/daily                        {space, date?, direction?: prev|next, tz?} → {page, created}
//	GET  /api/templates?space=             模板列表（模板上级页面下的页面 + 标记为模板的页面）
//	GET  /api/templates/settings?space=    模板设置（space:<id>:templates）
//	PUT  /api/templates/settings?space=
//	POST /api/templates/apply              {template, page?, mode?: append|prepend|replace, new_page?: {space_id, parent_id, title}, tz?}

// DailySettings 是日记设置。
type DailySettings struct {
	ParentID    string `json:"parent_id"`   // 日记放在哪个页面下（空表示空间根）
	Format      string `json:"format"`      // moment 风格，默认 YYYY-MM-DD
	TemplateID  string `json:"template_id"` // 新日记用的模板页面
	OpenOnStart bool   `json:"open_on_start"`
}

// TemplateSettings 是模板设置。
type TemplateSettings struct {
	ParentID   string `json:"parent_id"` // 模板页面所在的上级页面
	DateFormat string `json:"date_format"`
	TimeFormat string `json:"time_format"`
}

// Service 是日记与模板。
type Service struct {
	st    *store.Store
	cat   *catalog.Catalog
	pages *pages.Service
	set   *settings.Service
}

// New 创建服务。
func New(st *store.Store, cat *catalog.Catalog, ps *pages.Service, set *settings.Service) *Service {
	return &Service{st: st, cat: cat, pages: ps, set: set}
}

// Mount 注册路由。
func (s *Service) Mount(ws *web.Server, r chi.Router) {
	r.Get("/api/daily/settings", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handleGetSettings(ws, w, r, "daily") }))
	r.Put("/api/daily/settings", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handlePutSettings(ws, w, r, "daily") }))
	r.Post("/api/daily", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handleDaily(ws, w, r) }))
	r.Get("/api/templates", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handleTemplates(ws, w, r) }))
	r.Get("/api/templates/settings", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handleGetSettings(ws, w, r, "templates") }))
	r.Put("/api/templates/settings", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handlePutSettings(ws, w, r, "templates") }))
	r.Post("/api/templates/apply", ws.H(func(w http.ResponseWriter, r *http.Request) error { return s.handleApply(ws, w, r) }))
}

// Daily 读日记设置（带默认值）。
func (s *Service) Daily(ctx context.Context, space string) DailySettings {
	v := DailySettings{Format: "YYYY-MM-DD"}
	_, _ = s.set.GetJSON(ctx, "space:"+space+":daily", &v)
	if strings.TrimSpace(v.Format) == "" {
		v.Format = "YYYY-MM-DD"
	}
	return v
}

// Templates 读模板设置（带默认值）。
func (s *Service) Templates(ctx context.Context, space string) TemplateSettings {
	v := TemplateSettings{DateFormat: "YYYY-MM-DD", TimeFormat: "HH:mm"}
	_, _ = s.set.GetJSON(ctx, "space:"+space+":templates", &v)
	if v.DateFormat == "" {
		v.DateFormat = "YYYY-MM-DD"
	}
	if v.TimeFormat == "" {
		v.TimeFormat = "HH:mm"
	}
	return v
}

func needSpace(ws *web.Server, r *http.Request, space, need string) error {
	if space == "" {
		return web.Bad("缺少空间")
	}
	role := ws.SpaceRole(r, space)
	if role == model.RoleNone {
		return web.NotFound("空间")
	}
	if !model.RoleAtLeast(role, need) {
		return web.Forbidden()
	}
	return nil
}

func (s *Service) handleGetSettings(ws *web.Server, w http.ResponseWriter, r *http.Request, kind string) error {
	space := r.URL.Query().Get("space")
	if err := needSpace(ws, r, space, model.RoleViewer); err != nil {
		return err
	}
	if kind == "daily" {
		return web.OK(w, map[string]any{"settings": s.Daily(r.Context(), space)})
	}
	return web.OK(w, map[string]any{"settings": s.Templates(r.Context(), space)})
}

func (s *Service) handlePutSettings(ws *web.Server, w http.ResponseWriter, r *http.Request, kind string) error {
	space := r.URL.Query().Get("space")
	if err := needSpace(ws, r, space, model.RoleManager); err != nil {
		return err
	}
	uid := web.UserOf(r).ID
	checkPage := func(id string) error {
		if id == "" {
			return nil
		}
		pm, ok := s.cat.Page(id)
		if !ok || pm.SpaceID != space {
			return web.Bad("页面不在这个空间里")
		}
		return nil
	}
	if kind == "daily" {
		var v DailySettings
		if err := web.ReadJSONLimit(r, &v, 16<<10); err != nil {
			return err
		}
		if err := checkPage(v.ParentID); err != nil {
			return err
		}
		if err := checkPage(v.TemplateID); err != nil {
			return err
		}
		if err := s.set.PutJSON(r.Context(), uid, "space:"+space+":daily", v); err != nil {
			return err
		}
		return web.OK(w, map[string]any{"settings": s.Daily(r.Context(), space)})
	}
	var v TemplateSettings
	if err := web.ReadJSONLimit(r, &v, 16<<10); err != nil {
		return err
	}
	if err := checkPage(v.ParentID); err != nil {
		return err
	}
	if err := s.set.PutJSON(r.Context(), uid, "space:"+space+":templates", v); err != nil {
		return err
	}
	return web.OK(w, map[string]any{"settings": s.Templates(r.Context(), space)})
}

func location(name string) *time.Location {
	if name != "" {
		if l, err := time.LoadLocation(name); err == nil {
			return l
		}
	}
	return time.Local
}

func (s *Service) handleDaily(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Space     string `json:"space"`
		Date      string `json:"date"`
		Direction string `json:"direction"`
		TZ        string `json:"tz"`
	}
	if err := web.ReadJSONLimit(r, &in, 4096); err != nil {
		return err
	}
	if err := needSpace(ws, r, in.Space, model.RoleViewer); err != nil {
		return err
	}
	loc := location(in.TZ)
	day := time.Now().In(loc)
	if in.Date != "" {
		d, err := time.ParseInLocation("2006-01-02", in.Date, loc)
		if err != nil {
			return web.Bad("日期格式应为 YYYY-MM-DD")
		}
		day = d
	}
	set := s.Daily(r.Context(), in.Space)
	if set.ParentID != "" {
		if _, ok := s.cat.Page(set.ParentID); !ok {
			set.ParentID = "" // 设置的上级页面被删了：放到空间根
		}
	}
	u := web.UserOf(r)
	if in.Direction == "prev" || in.Direction == "next" {
		id, err := s.neighbor(r, ws, in.Space, set, day, in.Direction == "next", loc)
		if err != nil {
			return err
		}
		meta, _ := s.cat.Page(id)
		return web.OK(w, map[string]any{"page": meta, "created": false})
	}
	title := Format(day, set.Format, u.Locale)
	for _, c := range s.cat.Children(in.Space, set.ParentID) {
		if c.TrashedAt == 0 && c.Title == title && c.DatabaseID == "" {
			if ws.PageRole(r, c.ID) == model.RoleNone {
				break
			}
			return web.OK(w, map[string]any{"page": c, "created": false})
		}
	}
	// 新建：需要上级的编辑权限
	if set.ParentID != "" {
		if _, err := ws.NeedPage(r, set.ParentID, model.RoleEditor); err != nil {
			return err
		}
	} else if err := needSpace(ws, r, in.Space, model.RoleEditor); err != nil {
		return err
	}
	var blocks []pages.BlockDoc
	if set.TemplateID != "" && ws.PageRole(r, set.TemplateID) != model.RoleNone {
		var err error
		blocks, err = s.templateBlocks(r.Context(), set.TemplateID, title, day, s.Templates(r.Context(), in.Space), u.Locale)
		if err != nil {
			return err
		}
	}
	p, err := s.pages.Create(r.Context(), u.ID, pages.CreateInput{SpaceID: in.Space, ParentID: set.ParentID, Title: title, Blocks: blocks})
	if err != nil {
		return err
	}
	meta, _ := s.cat.Page(p.ID)
	return web.OK(w, map[string]any{"page": meta, "created": true})
}

// neighbor 找日期在 day 之前（或之后）最近的一篇日记。
func (s *Service) neighbor(r *http.Request, ws *web.Server, space string, set DailySettings, day time.Time, next bool, loc *time.Location) (string, error) {
	type cand struct {
		id string
		t  time.Time
	}
	var list []cand
	for _, c := range s.cat.Children(space, set.ParentID) {
		if c.TrashedAt != 0 || ws.PageRole(r, c.ID) == model.RoleNone {
			continue
		}
		if t, ok := Parse(c.Title, set.Format, loc); ok {
			list = append(list, cand{c.ID, t})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
	base := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if next {
		for _, c := range list {
			if c.t.After(base) {
				return c.id, nil
			}
		}
	} else {
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].t.Before(base) {
				return list[i].id, nil
			}
		}
	}
	return "", web.NotFound("日记")
}

// ---------- 模板 ----------

func (s *Service) handleTemplates(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	space := r.URL.Query().Get("space")
	if err := needSpace(ws, r, space, model.RoleViewer); err != nil {
		return err
	}
	set := s.Templates(r.Context(), space)
	type item struct {
		catalog.PageMeta
		Path string `json:"path"`
	}
	seen := map[string]bool{}
	out := []item{}
	add := func(m catalog.PageMeta) {
		if seen[m.ID] || m.TrashedAt != 0 || m.Kind != model.KindPage || ws.PageRole(r, m.ID) == model.RoleNone {
			return
		}
		seen[m.ID] = true
		var parts []string
		for _, a := range s.cat.Ancestors(m.ID) {
			parts = append(parts, a.Title)
		}
		out = append(out, item{PageMeta: m, Path: strings.Join(append(parts, m.Title), " / ")})
	}
	if set.ParentID != "" {
		for _, id := range s.cat.Descendants(set.ParentID) {
			if m, ok := s.cat.Page(id); ok && m.DatabaseID == "" {
				add(m)
			}
		}
	}
	for _, m := range s.cat.SpacePages(space) {
		if m.IsTemplate && m.DatabaseID == "" {
			add(m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return web.OK(w, map[string]any{"templates": out, "settings": set})
}

var placeholderRe = regexp.MustCompile(`\{\{\s*(title|date|time)(?:\s*:\s*([^}]*?))?\s*\}\}`)

// Substitute 替换模板占位符：{{title}}、{{date}}、{{time}}、{{date:格式}}、{{time:格式}}。
func Substitute(text, title string, t time.Time, set TemplateSettings, locale string) string {
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		sm := placeholderRe.FindStringSubmatch(m)
		switch sm[1] {
		case "title":
			return title
		case "date":
			if sm[2] != "" {
				return Format(t, sm[2], locale)
			}
			return Format(t, set.DateFormat, locale)
		case "time":
			if sm[2] != "" {
				return Format(t, sm[2], locale)
			}
			return Format(t, set.TimeFormat, locale)
		}
		return m
	})
}

func substituteNode(v any, f func(string) string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, c := range x {
			if k == "text" {
				if s, ok := c.(string); ok {
					x[k] = f(s)
					continue
				}
			}
			if k == "attrs" {
				// 代码、公式、图表源码里的占位符也替换
				if a, ok := c.(map[string]any); ok {
					for ak, av := range a {
						if s, ok := av.(string); ok && (ak == "code" || ak == "latex") {
							a[ak] = f(s)
						}
					}
				}
				continue
			}
			x[k] = substituteNode(c, f)
		}
		return x
	case []any:
		for i := range x {
			x[i] = substituteNode(x[i], f)
		}
		return x
	}
	return v
}

// templateBlocks 读模板页面的块，替换占位符、换新 id。
func (s *Service) templateBlocks(ctx context.Context, templateID, title string, t time.Time, set TemplateSettings, locale string) ([]pages.BlockDoc, error) {
	bs, err := s.pages.Blocks(ctx, templateID)
	if err != nil {
		return nil, err
	}
	f := func(x string) string { return Substitute(x, title, t, set, locale) }
	out := make([]pages.BlockDoc, 0, len(bs))
	for _, b := range bs {
		var node any
		if json.Unmarshal([]byte(b.Data), &node) != nil {
			continue
		}
		node = substituteNode(node, f)
		nid := ids.New()
		if m, ok := node.(map[string]any); ok {
			if a, ok := m["attrs"].(map[string]any); ok {
				a["id"] = nid
			}
		}
		data, _ := json.Marshal(node)
		out = append(out, pages.BlockDoc{ID: nid, Type: b.Type, Data: data})
	}
	return out, nil
}

func (s *Service) handleApply(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Template string `json:"template"`
		Page     string `json:"page"`
		Mode     string `json:"mode"`
		TZ       string `json:"tz"`
		NewPage  *struct {
			SpaceID  string `json:"space_id"`
			ParentID string `json:"parent_id"`
			Title    string `json:"title"`
		} `json:"new_page"`
	}
	if err := web.ReadJSONLimit(r, &in, 16<<10); err != nil {
		return err
	}
	tm, err := ws.NeedPage(r, in.Template, model.RoleViewer)
	if err != nil {
		return err
	}
	u := web.UserOf(r)
	now := time.Now().In(location(in.TZ))
	if in.NewPage != nil {
		space := in.NewPage.SpaceID
		if in.NewPage.ParentID != "" {
			parent, err := ws.NeedPage(r, in.NewPage.ParentID, model.RoleEditor)
			if err != nil {
				return err
			}
			if parent.Kind == model.KindDatabase {
				return web.Bad("在数据库里新建行请使用数据库接口")
			}
			space = parent.SpaceID
		} else if err := needSpace(ws, r, space, model.RoleEditor); err != nil {
			return err
		}
		title := in.NewPage.Title
		blocks, err := s.templateBlocks(r.Context(), tm.ID, title, now, s.Templates(r.Context(), space), u.Locale)
		if err != nil {
			return err
		}
		full, err := s.pages.Get(r.Context(), tm.ID)
		if err != nil {
			return err
		}
		p, err := s.pages.Create(r.Context(), u.ID, pages.CreateInput{SpaceID: space, ParentID: in.NewPage.ParentID, Title: title,
			Icon: full.Icon, Props: json.RawMessage(full.Props), Blocks: blocks})
		if err != nil {
			return err
		}
		meta, _ := s.cat.Page(p.ID)
		return web.OK(w, map[string]any{"page": meta, "blocks_added": len(blocks)})
	}
	target, err := ws.NeedPage(r, in.Page, model.RoleEditor)
	if err != nil {
		return err
	}
	if target.Kind == model.KindDatabase {
		return web.Bad("数据库页面没有正文")
	}
	blocks, err := s.templateBlocks(r.Context(), tm.ID, target.Title, now, s.Templates(r.Context(), target.SpaceID), u.Locale)
	if err != nil {
		return err
	}
	existing, err := s.pages.Blocks(r.Context(), target.ID)
	if err != nil {
		return err
	}
	var ops []pages.BlockOp
	var keys []string
	switch in.Mode {
	case "replace":
		for _, b := range existing {
			ops = append(ops, pages.BlockOp{Op: "del", ID: b.ID})
		}
		keys, err = fracidx.NBetween("", "", len(blocks))
	case "prepend":
		first := ""
		if len(existing) > 0 {
			first = existing[0].Position
		}
		keys, err = fracidx.NBetween("", first, len(blocks))
	case "", "append":
		last := ""
		if len(existing) > 0 {
			last = existing[len(existing)-1].Position
		}
		keys, err = fracidx.NBetween(last, "", len(blocks))
	default:
		return web.Bad("未知的插入方式")
	}
	if err != nil {
		return err
	}
	for i, b := range blocks {
		ops = append(ops, pages.BlockOp{Op: "put", ID: b.ID, Type: b.Type, Data: b.Data, Position: keys[i]})
	}
	if len(ops) > 0 {
		if _, err := s.pages.ApplyOps(r.Context(), u.ID, web.ConnID(r), target.ID, ops); err != nil {
			return err
		}
	}
	meta, _ := s.cat.Page(target.ID)
	return web.OK(w, map[string]any{"page": meta, "blocks_added": len(blocks)})
}
