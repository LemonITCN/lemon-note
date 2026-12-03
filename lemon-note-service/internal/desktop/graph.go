package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"
)

// graph.get（docs/desktop.md §12.9）：图谱数据与布局。数据来自引擎的链接索引（internal/linkindex），
// 布局用公共引擎的力导向布局（同一个布局函数也给服务端 GET /api/graph 用）；本地仓库与云端副本都在本机引擎里算。
//
// {ws, scope: "all"|"local", page_id?, depth?, space_id?, under?, filters: {tags?, show_orphans, show_attachments, show_tags, show_unresolved},
//
//	size: {w, h}, pinned?: {节点 id: [x, y]}} → {nodes, edges, bounds}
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
	return json.RawMessage(data), nil
}
