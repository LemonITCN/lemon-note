package web

import (
	"net/http"
	"sort"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pinyin"
)

// handleTitleSearch 快速切换（desktop.md §13.5）：GET /api/search?mode=titles&q=
// 模糊匹配标题、别名、路径，拼音首字母也能匹配中文标题；最近打开的排前。q 为空时返回最近打开的页面。
func (s *Server) handleTitleSearch(w http.ResponseWriter, r *http.Request) error {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := atoiDefault(r.URL.Query().Get("limit"), 30)
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	if len(q) > 200 {
		q = q[:200]
	}
	uid := UserOf(r).ID
	// 最近打开：越近加分越多
	var recent []model.RecentPage
	_ = s.Store.Select(r.Context(), &recent, "SELECT * FROM recent_pages WHERE user_id = ? ORDER BY visited_at DESC LIMIT 100", uid)
	recentRank := map[string]int{}
	for i, rp := range recent {
		recentRank[rp.PageID] = 100 - i
	}
	// 别名来自链接索引（本机表）
	aliases := map[string][]string{}
	type aliasRow struct {
		Page   string `db:"src_page"`
		Target string `db:"target"`
	}
	var arows []aliasRow
	_ = s.Store.Select(r.Context(), &arows, "SELECT src_page, target FROM link_edges WHERE kind = 'alias'")
	for _, a := range arows {
		aliases[a.Page] = append(aliases[a.Page], a.Target)
	}
	type result struct {
		Meta  catalog.PageMeta `json:"meta"`
		Path  string           `json:"path"`
		Score int              `json:"score"`
		Match string           `json:"match"` // title | alias | pinyin | path | recent
		Alias string           `json:"alias,omitempty"`
	}
	var cands []catalog.PageMeta
	for _, sp := range s.Cat.VisibleSpaces(uid) {
		if s.SpaceRole(r, sp.ID) != model.RoleNone {
			cands = append(cands, s.Cat.SpacePages(sp.ID)...)
		}
	}
	for _, root := range s.Cat.SharedWithUser(uid) {
		cands = append(cands, root)
		for _, d := range s.Cat.Descendants(root.ID) {
			if m, ok := s.Cat.Page(d); ok {
				cands = append(cands, m)
			}
		}
	}
	seen := map[string]bool{}
	var out []result
	for _, m := range cands {
		if seen[m.ID] || m.TrashedAt != 0 {
			continue
		}
		seen[m.ID] = true
		if q == "" {
			if recentRank[m.ID] > 0 && s.PageRole(r, m.ID) != model.RoleNone {
				out = append(out, result{Meta: m, Path: s.pathOf(m.ID), Score: recentRank[m.ID], Match: "recent"})
			}
			continue
		}
		best, match, alias := pinyin.Score(m.Title, q), "title", ""
		if sc := pinyin.Score(pinyin.Initials(m.Title), q) * 9 / 10; sc > best {
			best, match = sc, "pinyin"
		}
		for _, a := range aliases[m.ID] {
			if sc := pinyin.Score(a, q) * 95 / 100; sc > best {
				best, match, alias = sc, "alias", a
			}
			if sc := pinyin.Score(pinyin.Initials(a), q) * 85 / 100; sc > best {
				best, match, alias = sc, "alias", a
			}
		}
		path := ""
		if best == 0 && strings.ContainsAny(q, "/ ") {
			path = s.pathOf(m.ID)
			if sc := pinyin.Score(path, q) / 2; sc > best {
				best, match = sc, "path"
			}
		}
		if best == 0 || s.PageRole(r, m.ID) == model.RoleNone {
			continue
		}
		if path == "" {
			path = s.pathOf(m.ID)
		}
		out = append(out, result{Meta: m, Path: path, Score: best + recentRank[m.ID]*2, Match: match, Alias: alias})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Meta.UpdatedAt > out[j].Meta.UpdatedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []result{}
	}
	return ok(w, map[string]any{"results": out})
}

// pathOf 页面路径「祖先 / … / 标题」。
func (s *Server) pathOf(id string) string {
	var parts []string
	for _, a := range s.Cat.Ancestors(id) {
		parts = append(parts, a.Title)
	}
	if m, ok := s.Cat.Page(id); ok {
		parts = append(parts, m.Title)
	}
	return strings.Join(parts, " / ")
}
