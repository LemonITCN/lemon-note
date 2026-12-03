package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/linkindex"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render"
	_ "github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/graphlink" // 链接索引的图谱布局用公共引擎的力导向布局
)

// graph.get（docs/desktop.md §12.9）：图谱数据与布局。数据来自引擎的链接索引（internal/linkindex），
// 布局用公共引擎的力导向布局（同一个布局函数也给服务端 GET /api/graph 用）；本地仓库与云端副本都在本机引擎里算。
//
// {ws, scope: "all"|"local", page_id?, depth?, space_id?, under?, filters: {tags?, show_orphans, show_attachments, show_tags, show_unresolved},
//
//	size: {w, h}, pinned?: {节点 id: [x, y]}, theme?, accent?} → {nodes: [{id, title, kind, x, y, r, color, links}], edges, bounds, laid_out}
func (c *Core) mGraphGet(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS      string `json:"ws"`
		Scope   string `json:"scope"`
		PageID  string `json:"page_id"`
		Depth   int    `json:"depth"`
		SpaceID string `json:"space_id"`
		Under   string `json:"under"`
		Filters struct {
			Tags            []string `json:"tags"`
			ShowOrphans     *bool    `json:"show_orphans"`
			ShowAttachments bool     `json:"show_attachments"`
			ShowTags        bool     `json:"show_tags"`
			ShowUnresolved  bool     `json:"show_unresolved"`
		} `json:"filters"`
		Size struct {
			W float64 `json:"w"`
			H float64 `json:"h"`
		} `json:"size"`
		Pinned map[string][2]float64 `json:"pinned"`
		Theme  string                `json:"theme"`
		Accent string                `json:"accent"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Scope == "local" && in.PageID == "" {
		return nil, badRequest("局部图谱需要 page_id")
	}
	q := url.Values{}
	if in.Scope == "local" {
		q.Set("page", in.PageID)
		depth := in.Depth
		if depth <= 0 {
			depth = 1
		}
		q.Set("depth", strconv.Itoa(depth))
	}
	if in.SpaceID != "" {
		q.Set("space", in.SpaceID)
	}
	if in.Under != "" {
		q.Set("under", in.Under)
	}
	if len(in.Filters.Tags) > 0 {
		q.Set("tags", strings.Join(in.Filters.Tags, ","))
	}
	if in.Filters.ShowOrphans != nil {
		q.Set("show_orphans", strconv.FormatBool(*in.Filters.ShowOrphans))
	}
	q.Set("show_attachments", strconv.FormatBool(in.Filters.ShowAttachments))
	q.Set("show_tags", strconv.FormatBool(in.Filters.ShowTags))
	q.Set("show_unresolved", strconv.FormatBool(in.Filters.ShowUnresolved))
	if in.Size.W > 0 {
		q.Set("w", strconv.FormatFloat(in.Size.W, 'f', -1, 64))
	}
	if in.Size.H > 0 {
		q.Set("h", strconv.FormatFloat(in.Size.H, 'f', -1, 64))
	}
	body, _ := json.Marshal(map[string]any{"pinned": in.Pinned})
	call := &apiCall{method: "POST", path: "/api/graph", query: q, body: body, ctype: "application/json"}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	var data []byte
	if it.Kind == wsVault {
		s, err := c.openVaultEngine(ctx, it, false)
		if err != nil {
			return nil, err
		}
		resp, err := c.engineDo(ctx, s, call)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		data, _ = io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
		if resp.StatusCode >= 400 {
			return nil, httpErrorOf(resp.StatusCode, data)
		}
	} else {
		resp, err := c.serverAPI(ctx, it, call, "auto")
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		data, _ = io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
		if resp.StatusCode >= 400 {
			return nil, httpErrorOf(resp.StatusCode, data)
		}
	}
	return colorGraph(data, in.PageID, in.Theme, in.Accent), nil
}

// colorGraph 节点没带颜色的按类型取调色板（§12.9）：页面 text-2、局部图谱的中心页面 accent、标签 c-green、附件 c-orange、
// 未解析的链接 text-3。布局由引擎的链接索引调公共引擎的力导向布局（render/graphlink 注入），这里不再排。
func colorGraph(data []byte, center, themeName, accent string) any {
	var g linkindex.Graph
	if json.Unmarshal(data, &g) != nil {
		return json.RawMessage(data)
	}
	pal := render.Theme(themeName, accent).Palette()
	col := func(k string) string { s, _ := pal[k].(string); return s }
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Color != "" {
			continue
		}
		switch {
		case n.Kind == "page" && n.ID == center:
			n.Color = col("accent")
		case n.Kind == "tag":
			n.Color = col("c-green")
		case n.Kind == "file":
			n.Color = col("c-orange")
		case n.Kind == "unresolved":
			n.Color = col("text-3")
		default:
			n.Color = col("text-2")
		}
	}
	return g
}
