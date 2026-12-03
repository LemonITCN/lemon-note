package web

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/go-chi/chi/v5"
)

// 书签（desktop.md §13.4）：收藏扩展为书签，可收藏页面、页面里的标题块、搜索条件、图谱视图，可分组、拖动排序。
// favorites 表加了 kind、target（JSON）、group_id；page_id 列有 (user_id, page_id) 唯一索引，
// 所以只有 kind=page 的书签在 page_id 里放真实页面 id，其他种类放书签自己的 id（真实页面 id 在 target 里）。
//
//	GET    /api/bookmarks                    {groups, items}
//	POST   /api/bookmarks                    {kind, target, title?, group_id?, after_id?}
//	PATCH  /api/bookmarks/{id}               {title?, group_id?, after_id?, first?}
//	DELETE /api/bookmarks/{id}
//	POST   /api/bookmark-groups              {name}
//	PATCH  /api/bookmark-groups/{id}         {name?, after_id?, first?}
//	DELETE /api/bookmark-groups/{id}         组里的书签移到未分组

// 书签种类
const (
	BookmarkPage   = "page"
	BookmarkBlock  = "block"
	BookmarkSearch = "search"
	BookmarkGraph  = "graph"
)

func (s *Server) routesBookmarks(r chi.Router) {
	r.Get("/api/bookmarks", s.h(s.handleBookmarks))
	r.Post("/api/bookmarks", s.h(s.handleAddBookmark))
	r.Patch("/api/bookmarks/{id}", s.h(s.handlePatchBookmark))
	r.Delete("/api/bookmarks/{id}", s.h(s.handleDeleteBookmark))
	r.Post("/api/bookmark-groups", s.h(s.handleAddBookmarkGroup))
	r.Patch("/api/bookmark-groups/{id}", s.h(s.handlePatchBookmarkGroup))
	r.Delete("/api/bookmark-groups/{id}", s.h(s.handleDeleteBookmarkGroup))
}

type bookmarkView struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	GroupID   string            `json:"group_id"`
	Position  string            `json:"position"`
	Title     string            `json:"title"`
	Target    json.RawMessage   `json:"target"`
	Meta      *catalog.PageMeta `json:"meta,omitempty"`
	Missing   bool              `json:"missing,omitempty"` // 指向的页面已删除或无权访问
	CreatedAt int64             `json:"created_at"`
}

func favKind(f *model.Favorite) string {
	if f.Kind == "" {
		return BookmarkPage
	}
	return f.Kind
}

type bmTarget struct {
	PageID  string `json:"page_id,omitempty"`
	BlockID string `json:"block_id,omitempty"`
	Title   string `json:"title,omitempty"`
}

func (s *Server) bookmarkView(r *http.Request, f *model.Favorite) (bookmarkView, bool) {
	v := bookmarkView{ID: f.ID, Kind: favKind(f), GroupID: f.GroupID, Position: f.Position, CreatedAt: f.CreatedAt, Target: json.RawMessage(f.Target)}
	if len(v.Target) == 0 || !json.Valid(v.Target) {
		v.Target = json.RawMessage(`{"page_id":"` + f.PageID + `"}`)
	}
	var t bmTarget
	_ = json.Unmarshal(v.Target, &t)
	v.Title = t.Title
	pid := t.PageID
	if v.Kind == BookmarkPage && pid == "" {
		pid = f.PageID
	}
	if pid != "" {
		m, ok := s.Cat.Page(pid)
		if !ok || m.TrashedAt != 0 || s.PageRole(r, pid) == model.RoleNone {
			if v.Kind == BookmarkPage {
				return v, false // 旧行为：看不到的页面不列出
			}
			v.Missing = true
		} else {
			v.Meta = &m
			if v.Title == "" {
				v.Title = m.Title
			}
		}
	}
	return v, true
}

func (s *Server) handleBookmarks(w http.ResponseWriter, r *http.Request) error {
	uid := UserOf(r).ID
	var groups []model.BookmarkGroup
	if err := s.Store.Select(r.Context(), &groups, "SELECT * FROM bookmark_groups WHERE user_id = ?", uid); err != nil {
		return err
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Position < groups[j].Position })
	var favs []model.Favorite
	if err := s.Store.Select(r.Context(), &favs, "SELECT * FROM favorites WHERE user_id = ?", uid); err != nil {
		return err
	}
	sort.Slice(favs, func(i, j int) bool { return favs[i].Position < favs[j].Position })
	items := []bookmarkView{}
	for i := range favs {
		if v, ok := s.bookmarkView(r, &favs[i]); ok {
			items = append(items, v)
		}
	}
	if groups == nil {
		groups = []model.BookmarkGroup{}
	}
	return ok(w, map[string]any{"groups": groups, "items": items})
}

// placeAfter 在一组排序键里算插入位置：first 为真放最前；afterID 为空放最后。
func placeAfter(sorted []string, ids []string, afterID string, first bool) (string, error) {
	if len(sorted) == 0 {
		return fracidx.Between("", "")
	}
	if first {
		return fracidx.Between("", sorted[0])
	}
	if afterID == "" {
		return fracidx.Between(sorted[len(sorted)-1], "")
	}
	for i, id := range ids {
		if id == afterID {
			next := ""
			if i+1 < len(sorted) && sorted[i+1] != sorted[i] {
				next = sorted[i+1]
			}
			return fracidx.Between(sorted[i], next)
		}
	}
	return fracidx.Between(sorted[len(sorted)-1], "")
}

func (s *Server) groupPositions(tx *store.Tx, uid, groupID, exclude string) ([]string, []string, error) {
	var favs []model.Favorite
	if err := tx.Select(&favs, "SELECT * FROM favorites WHERE user_id = ? AND group_id = ?", uid, groupID); err != nil {
		return nil, nil, err
	}
	sort.Slice(favs, func(i, j int) bool { return favs[i].Position < favs[j].Position })
	var pos, idl []string
	for _, f := range favs {
		if f.ID != exclude {
			pos = append(pos, f.Position)
			idl = append(idl, f.ID)
		}
	}
	return pos, idl, nil
}

func (s *Server) checkGroup(tx *store.Tx, uid, gid string) error {
	if gid == "" {
		return nil
	}
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM bookmark_groups WHERE id = ? AND user_id = ?", gid, uid).Scan(&n); err != nil || n == 0 {
		return errNotFound("书签分组")
	}
	return nil
}

func (s *Server) handleAddBookmark(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Kind    string          `json:"kind"`
		Target  json.RawMessage `json:"target"`
		Title   string          `json:"title"`
		GroupID string          `json:"group_id"`
		AfterID string          `json:"after_id"`
		First   bool            `json:"first"`
	}
	if err := readJSONLimit(r, &in, 64<<10); err != nil {
		return err
	}
	if in.Kind == "" {
		in.Kind = BookmarkPage
	}
	var t map[string]any
	if len(in.Target) > 0 && json.Unmarshal(in.Target, &t) != nil {
		return errBad("target 必须是 JSON 对象")
	}
	if t == nil {
		t = map[string]any{}
	}
	if strings.TrimSpace(in.Title) != "" {
		t["title"] = strings.TrimSpace(in.Title)
	}
	pageID, _ := t["page_id"].(string)
	switch in.Kind {
	case BookmarkPage, BookmarkBlock:
		if pageID == "" {
			return errBad("缺少 page_id")
		}
		if _, err := s.NeedPage(r, pageID, model.RoleViewer); err != nil {
			return err
		}
		if in.Kind == BookmarkBlock {
			if b, _ := t["block_id"].(string); b == "" {
				return errBad("缺少 block_id")
			}
		}
	case BookmarkSearch, BookmarkGraph:
	default:
		return errBad("未知的书签种类")
	}
	target, _ := json.Marshal(t)
	uid := UserOf(r).ID
	var out model.Favorite
	_, err := s.Store.Write(r.Context(), uid, func(tx *store.Tx) error {
		if err := s.checkGroup(tx, uid, in.GroupID); err != nil {
			return err
		}
		id := ids.New()
		col := id
		if in.Kind == BookmarkPage {
			col = pageID
			var existing model.Favorite
			if err := tx.Get(&existing, "SELECT * FROM favorites WHERE user_id = ? AND page_id = ?", uid, pageID); err == nil {
				out = existing
				return nil
			}
		}
		pos, idl, err := s.groupPositions(tx, uid, in.GroupID, "")
		if err != nil {
			return err
		}
		p, err := placeAfter(pos, idl, in.AfterID, in.First)
		if err != nil {
			return err
		}
		out = model.Favorite{ID: id, UserID: uid, PageID: col, Position: p, CreatedAt: model.Now(), Kind: in.Kind, Target: string(target), GroupID: in.GroupID}
		return tx.Put("favorites", out)
	})
	if err != nil {
		return err
	}
	v, _ := s.bookmarkView(r, &out)
	return ok(w, map[string]any{"item": v})
}

func (s *Server) handlePatchBookmark(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Title   *string `json:"title"`
		GroupID *string `json:"group_id"`
		AfterID string  `json:"after_id"`
		First   bool    `json:"first"`
		Move    bool    `json:"move"` // 只有 move 为真（或改了分组）才重新排序
	}
	if err := readJSONLimit(r, &in, 16<<10); err != nil {
		return err
	}
	uid := UserOf(r).ID
	id := chi.URLParam(r, "id")
	var out model.Favorite
	_, err := s.Store.Write(r.Context(), uid, func(tx *store.Tx) error {
		if err := tx.Get(&out, "SELECT * FROM favorites WHERE id = ? AND user_id = ?", id, uid); err != nil {
			return errNotFound("书签")
		}
		if in.Title != nil {
			var t map[string]any
			_ = json.Unmarshal([]byte(out.Target), &t)
			if t == nil {
				t = map[string]any{"page_id": out.PageID}
			}
			if strings.TrimSpace(*in.Title) == "" {
				delete(t, "title")
			} else {
				t["title"] = strings.TrimSpace(*in.Title)
			}
			b, _ := json.Marshal(t)
			out.Target = string(b)
		}
		if in.GroupID != nil && *in.GroupID != out.GroupID {
			if err := s.checkGroup(tx, uid, *in.GroupID); err != nil {
				return err
			}
			out.GroupID = *in.GroupID
			in.Move = true
		}
		if in.Move || in.AfterID != "" || in.First {
			pos, idl, err := s.groupPositions(tx, uid, out.GroupID, out.ID)
			if err != nil {
				return err
			}
			p, err := placeAfter(pos, idl, in.AfterID, in.First)
			if err != nil {
				return err
			}
			out.Position = p
		}
		return tx.Put("favorites", out)
	})
	if err != nil {
		return err
	}
	v, _ := s.bookmarkView(r, &out)
	return ok(w, map[string]any{"item": v})
}

func (s *Server) handleDeleteBookmark(w http.ResponseWriter, r *http.Request) error {
	uid := UserOf(r).ID
	id := chi.URLParam(r, "id")
	_, err := s.Store.Write(r.Context(), uid, func(tx *store.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM favorites WHERE id = ? AND user_id = ?", id, uid).Scan(&n); err != nil || n == 0 {
			return errNotFound("书签")
		}
		return tx.Delete("favorites", id)
	})
	if err != nil {
		return err
	}
	return ok(w, nil)
}

func (s *Server) handleAddBookmarkGroup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSONLimit(r, &in, 4096); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 100 {
		return errBad("分组名称为 1-100 个字")
	}
	uid := UserOf(r).ID
	var g model.BookmarkGroup
	_, err := s.Store.Write(r.Context(), uid, func(tx *store.Tx) error {
		var last string
		_ = tx.QueryRow("SELECT COALESCE(max(position), '') FROM bookmark_groups WHERE user_id = ?", uid).Scan(&last)
		p, err := fracidx.Between(last, "")
		if err != nil {
			p, _ = fracidx.Between("", "")
		}
		now := model.Now()
		g = model.BookmarkGroup{ID: ids.New(), UserID: uid, Name: name, Position: p, CreatedAt: now, UpdatedAt: now}
		return tx.Put("bookmark_groups", g)
	})
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"group": g})
}

func (s *Server) handlePatchBookmarkGroup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name    *string `json:"name"`
		AfterID string  `json:"after_id"`
		First   bool    `json:"first"`
		Move    bool    `json:"move"`
	}
	if err := readJSONLimit(r, &in, 4096); err != nil {
		return err
	}
	uid := UserOf(r).ID
	id := chi.URLParam(r, "id")
	var g model.BookmarkGroup
	_, err := s.Store.Write(r.Context(), uid, func(tx *store.Tx) error {
		if err := tx.Get(&g, "SELECT * FROM bookmark_groups WHERE id = ? AND user_id = ?", id, uid); err != nil {
			return errNotFound("书签分组")
		}
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if name == "" || len([]rune(name)) > 100 {
				return errBad("分组名称为 1-100 个字")
			}
			g.Name = name
		}
		if in.Move || in.AfterID != "" || in.First {
			var gs []model.BookmarkGroup
			if err := tx.Select(&gs, "SELECT * FROM bookmark_groups WHERE user_id = ? AND id <> ?", uid, id); err != nil {
				return err
			}
			sort.Slice(gs, func(i, j int) bool { return gs[i].Position < gs[j].Position })
			var pos, idl []string
			for _, x := range gs {
				pos, idl = append(pos, x.Position), append(idl, x.ID)
			}
			p, err := placeAfter(pos, idl, in.AfterID, in.First)
			if err != nil {
				return err
			}
			g.Position = p
		}
		g.UpdatedAt = model.Now()
		return tx.Put("bookmark_groups", g)
	})
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"group": g})
}

func (s *Server) handleDeleteBookmarkGroup(w http.ResponseWriter, r *http.Request) error {
	uid := UserOf(r).ID
	id := chi.URLParam(r, "id")
	_, err := s.Store.Write(r.Context(), uid, func(tx *store.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM bookmark_groups WHERE id = ? AND user_id = ?", id, uid).Scan(&n); err != nil || n == 0 {
			return errNotFound("书签分组")
		}
		var favs []model.Favorite
		if err := tx.Select(&favs, "SELECT * FROM favorites WHERE user_id = ? AND group_id = ?", uid, id); err != nil {
			return err
		}
		for _, f := range favs {
			f.GroupID = ""
			if err := tx.Put("favorites", f); err != nil {
				return err
			}
		}
		return tx.Delete("bookmark_groups", id)
	})
	if err != nil {
		return err
	}
	return ok(w, nil)
}
