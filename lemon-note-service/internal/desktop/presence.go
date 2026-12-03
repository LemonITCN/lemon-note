package desktop

import (
	"context"
	"encoding/json"
)

// 页面的打开 / 关闭与在线状态（docs/desktop.md §9.5）：云端工作区里打开一个页面时订阅它的块 CRDT 直推与协作者光标，
// 关闭时退订；presence.send 发自己的光标。本地仓库没有协作者，这三个方法直接返回。

func (c *Core) pageWatch(ctx context.Context, p json.RawMessage, on bool) (any, error) {
	var in struct {
		WS   string `json:"ws"`
		Page string `json:"page"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Page == "" {
		return nil, badRequest("缺少 page")
	}
	if s := c.syncerOf(in.WS); s != nil {
		if on {
			s.Watch(in.Page)
		} else {
			s.Unwatch(in.Page)
		}
	}
	return map[string]any{}, nil
}

// page.open {ws, page} → {}
func (c *Core) mPageOpen(ctx context.Context, p json.RawMessage) (any, error) {
	return c.pageWatch(ctx, p, true)
}

// page.close {ws, page} → {}
func (c *Core) mPageClose(ctx context.Context, p json.RawMessage) (any, error) {
	return c.pageWatch(ctx, p, false)
}

// presence.send {ws, page, state: {block, anchor, head, color?, name?}} → {}
func (c *Core) mPresenceSend(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS    string          `json:"ws"`
		Page  string          `json:"page"`
		State json.RawMessage `json:"state"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if s := c.syncerOf(in.WS); s != nil && in.Page != "" {
		var st any
		_ = json.Unmarshal(in.State, &st)
		s.SendPresence(in.Page, st)
	}
	return map[string]any{}, nil
}
