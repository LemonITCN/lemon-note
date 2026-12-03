package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/linkindex"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
)

// 链接与标签（desktop.md §13.2）相关的智能体工具：list_tags、page_links，以及 search 的 tag 过滤。

func (env *Env) canRead(id string) bool {
	m, ok := env.Svc.Cat.Page(id)
	return ok && m.TrashedAt == 0 && env.PageRole(id) != model.RoleNone
}

// tagPages 返回带某标签（含子标签）的页面 → 命中的标签。
func (env *Env) tagPages(tag, space string) (map[string][]string, error) {
	type row struct {
		Page   string `db:"src_page"`
		Target string `db:"target"`
		Space  string `db:"space_id"`
	}
	tag = linkindex.NormalizeTag(tag)
	if env.Svc.Links != nil {
		env.Svc.Links.Wait()
	}
	q := "SELECT src_page, target, space_id FROM link_edges WHERE kind = 'tag' AND (target = ? OR target LIKE ?)"
	args := []any{tag, strings.NewReplacer("%", "", "_", "").Replace(tag) + "/%"}
	if space != "" {
		q += " AND space_id = ?"
		args = append(args, space)
	}
	var rows []row
	if err := env.Svc.Store.Select(env.Ctx, &rows, q, args...); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		if !env.canRead(r.Page) {
			continue
		}
		out[r.Page] = append(out[r.Page], r.Target)
	}
	return out, nil
}

func (env *Env) searchByTag(tag, query, space, under string, limit int) (*Result, error) {
	hits, err := env.tagPages(tag, space)
	if err != nil {
		return nil, err
	}
	type item struct {
		m    model.Page
		tags []string
	}
	var ids []string
	for id := range hits {
		if under != "" && !env.Svc.Cat.IsDescendant(id, under) {
			continue
		}
		m, _ := env.Svc.Cat.Page(id)
		if q := strings.TrimSpace(query); q != "" && !strings.Contains(strings.ToLower(m.Title), strings.ToLower(q)) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, _ := env.Svc.Cat.Page(ids[i])
		b, _ := env.Svc.Cat.Page(ids[j])
		return a.UpdatedAt > b.UpdatedAt
	})
	if len(ids) > limit {
		ids = ids[:limit]
	}
	if len(ids) == 0 {
		return &Result{Text: "没有带标签 #" + linkindex.NormalizeTag(tag) + " 的页面。可以用 list_tags 看有哪些标签。"}, nil
	}
	var b strings.Builder
	for i, id := range ids {
		m, _ := env.Svc.Cat.Page(id)
		fmt.Fprintf(&b, "%d. %s（%s，id：%s）\n   路径：%s · 标签：#%s · 更新于 %s\n", i+1, titleOr(m.Title), kindLabel(m), m.ID, env.PathOf(m.ID),
			strings.Join(hits[id], " #"), fmtTime(m.UpdatedAt))
	}
	return &Result{Text: fmt.Sprintf("带标签 #%s 的页面 %d 个：\n%s", linkindex.NormalizeTag(tag), len(ids), b.String()), Data: map[string]any{"page_ids": ids}}, nil
}

func init() {
	Default.Register(&Tool{
		Name:        "list_tags",
		Title:       "列出标签",
		Description: "列出用户能看到的页面里用到的标签（正文里的 #标签 与属性 tags），带使用页面数，a/b 表示嵌套标签。按标签找页面用 search 的 tag 参数。",
		Schema: obj(map[string]any{
			"space_id": str("只看某个空间（可选）"),
		}),
		ReadOnly: true,
		Handler: func(env *Env, args json.RawMessage) (*Result, error) {
			var in struct {
				Space string `json:"space_id"`
			}
			if err := bind(args, &in); err != nil {
				return nil, err
			}
			if env.Svc.Links == nil {
				return nil, fail("标签索引不可用")
			}
			env.Svc.Links.Wait()
			type row struct {
				Page   string `db:"src_page"`
				Target string `db:"target"`
			}
			q := "SELECT src_page, target FROM link_edges WHERE kind = 'tag'"
			var qa []any
			if in.Space != "" {
				q += " AND space_id = ?"
				qa = append(qa, in.Space)
			}
			var rows []row
			if err := env.Svc.Store.Select(env.Ctx, &rows, q, qa...); err != nil {
				return nil, err
			}
			pagesOf := map[string]map[string]bool{}
			for _, r := range rows {
				if !env.canRead(r.Page) {
					continue
				}
				parts := strings.Split(r.Target, "/")
				for i := range parts {
					k := strings.Join(parts[:i+1], "/")
					if pagesOf[k] == nil {
						pagesOf[k] = map[string]bool{}
					}
					pagesOf[k][r.Page] = true
				}
			}
			if len(pagesOf) == 0 {
				return &Result{Text: "还没有任何标签。"}, nil
			}
			var b strings.Builder
			var walk func(ns []*linkindex.TagNode, depth int)
			walk = func(ns []*linkindex.TagNode, depth int) {
				for _, n := range ns {
					fmt.Fprintf(&b, "%s- #%s（%d 个页面）\n", strings.Repeat("  ", depth), n.Tag, n.Count)
					walk(n.Children, depth+1)
				}
			}
			walk(linkindex.BuildTagTree(pagesOf), 0)
			return &Result{Text: b.String()}, nil
		},
	})

	Default.Register(&Tool{
		Name:        "page_links",
		Title:       "页面链接",
		Description: "查看页面的反向链接（哪些页面链接到它，带所在段落摘要）、出链（它链接到哪些页面、未解析链接与附件）、标签，以及未链接提及（正文出现了它的标题或别名但没加链接）。",
		Schema: obj(map[string]any{
			"page_id": str("页面 id"),
		}, "page_id"),
		ReadOnly: true,
		Handler: func(env *Env, args json.RawMessage) (*Result, error) {
			var in struct {
				PageID string `json:"page_id"`
			}
			if err := bind(args, &in); err != nil {
				return nil, err
			}
			meta, err := env.NeedPage(in.PageID, model.RoleViewer)
			if err != nil {
				return nil, err
			}
			if env.Svc.Links == nil {
				return nil, fail("链接索引不可用")
			}
			env.Svc.Links.Wait()
			l, err := env.Svc.Links.Links(context.WithoutCancel(env.Ctx), meta.ID, env.canRead)
			if err != nil {
				return nil, err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "# %s 的链接\n", titleOr(meta.Title))
			if len(l.Tags) > 0 {
				b.WriteString("标签：#" + strings.Join(l.Tags, " #") + "\n")
			}
			fmt.Fprintf(&b, "\n## 反向链接（%d 个页面）\n", len(l.Backlinks))
			for _, g := range l.Backlinks {
				fmt.Fprintf(&b, "- %s（id：%s，路径：%s）\n", titleOr(g.Title), g.Page, g.Path)
				for i, bl := range g.Blocks {
					if i >= 3 {
						fmt.Fprintf(&b, "  - ……还有 %d 处\n", len(g.Blocks)-3)
						break
					}
					fmt.Fprintf(&b, "  - %s\n", bl.Snippet)
				}
			}
			fmt.Fprintf(&b, "\n## 出链（%d 个）\n", len(l.Outgoing))
			for _, o := range l.Outgoing {
				switch o.Kind {
				case linkindex.KindPage:
					fmt.Fprintf(&b, "- 页面：%s（id：%s）\n", titleOr(o.Title), o.Target)
				case linkindex.KindUnresolved:
					fmt.Fprintf(&b, "- 未解析链接：%s\n", o.Target)
				case linkindex.KindFile:
					fmt.Fprintf(&b, "- 附件：%s（lemon://file/%s）\n", o.Title, o.Target)
				}
			}
			if len(l.Unlinked) > 0 {
				fmt.Fprintf(&b, "\n## 未链接提及（%d 处）\n", len(l.Unlinked))
				for i, u := range l.Unlinked {
					if i >= 20 {
						break
					}
					fmt.Fprintf(&b, "- %s（id：%s）：%s\n", titleOr(u.Title), u.Page, u.Snippet)
				}
			}
			return &Result{Text: b.String(), Data: map[string]any{"page_id": meta.ID, "backlinks": len(l.Backlinks), "outgoing": len(l.Outgoing), "unlinked": len(l.Unlinked)}}, nil
		},
	})
}
