package desktop

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
)

// md.parse / md.render（docs/desktop.md §4.2）：增强 Markdown 与块 JSON 互转（粘贴、复制为 Markdown），
// 与服务端 /api/markdown/parse 同一个转换器。

// BuiltinEngineMethods 核心自带的公共引擎方法（不依赖其他模块）。
func BuiltinEngineMethods() map[string]Handler {
	return map[string]Handler{
		"md.parse":  mMDParse,
		"md.render": mMDRender,
	}
}

// md.parse {text} → {blocks}
func mMDParse(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	nodes, err := lnmd.Parse(in.Text)
	if err != nil {
		return nil, badRequest("解析失败：%v", err)
	}
	if nodes == nil {
		nodes = []lnmd.Node{}
	}
	return map[string]any{"blocks": nodes}, nil
}

// md.render {blocks, titles?, users?} → {text}：titles / users 是页面 id → 标题、用户 id → 名字（提及显示用）。
func mMDRender(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Blocks []lnmd.Node       `json:"blocks"`
		Titles map[string]string `json:"titles"`
		Users  map[string]string `json:"users"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	o := lnmd.RenderOptions{
		PageTitle: func(id string) (string, bool) { t, ok := in.Titles[id]; return t, ok },
		UserName:  func(id string) (string, bool) { t, ok := in.Users[id]; return t, ok },
	}
	return map[string]any{"text": strings.TrimRight(lnmd.Render(in.Blocks, o), "\n")}, nil
}
