package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render"
)

// 智能体的 render_check 工具（docs/desktop.md §7.6）：网页版由浏览器实际渲染后回报；客户端由核心直接用公共引擎（render 包）
// 排版检查，不转给界面。本地仓库的引擎把调用经进程内实时连接发来，云端工作区的服务器经同步引擎的实时连接发来，
// 结果都按 client_tool_result {call_id, result: {ok, error?}} 回报。

var (
	renderOnce sync.Once
	renderFns  map[string]render.Method
)

func renderFn(name string) render.Method {
	renderOnce.Do(func() { renderFns = render.Methods() })
	return renderFns[name]
}

// renderCheckCall 解析 client_tool 消息：是 render_check 就返回调用 id 与参数。
func renderCheckCall(data json.RawMessage) (callID, kind, code string, ok bool) {
	var m struct {
		CallID string `json:"call_id"`
		Tool   string `json:"tool"`
		Args   struct {
			Kind string `json:"kind"`
			Code string `json:"code"`
		} `json:"args"`
	}
	if json.Unmarshal(data, &m) != nil || m.Tool != "render_check" || m.CallID == "" {
		return "", "", "", false
	}
	return m.CallID, m.Args.Kind, m.Args.Code, true
}

// renderCheck 用公共引擎排版一次，返回 {ok, error?}。
func renderCheck(ctx context.Context, kind, code string) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var method string
	var params any
	switch kind {
	case "mermaid":
		method, params = "render.mermaid", map[string]any{"code": code}
	case "graphviz":
		method, params = "render.graphviz", map[string]any{"code": code}
	case "chart":
		var v map[string]any
		if err := json.Unmarshal([]byte(code), &v); err != nil {
			return map[string]any{"ok": false, "error": "JSON 无效：" + err.Error()}
		}
		switch {
		case v["kind"] != nil && v["option"] != nil:
			params = map[string]any{"chart": v} // Lemi 的 {kind: echarts, option}
		case v["source"] != nil || v["type"] != nil:
			params = map[string]any{"data": v} // 图表块数据（spec §8.4）
		default:
			params = map[string]any{"option": v} // 直接给的 ECharts option
		}
		method = "render.chart"
	default:
		return map[string]any{"ok": false, "error": "不支持的类型 " + kind}
	}
	fn := renderFn(method)
	if fn == nil {
		return map[string]any{"ok": false, "error": "公共引擎没有 " + method}
	}
	raw, _ := json.Marshal(params)
	res, err := fn(ctx, raw)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	b, _ := json.Marshal(res)
	var out struct {
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(b, &out)
	if len(out.Error) == 0 || string(out.Error) == "null" {
		return map[string]any{"ok": true}
	}
	return map[string]any{"ok": false, "error": renderErrorText(out.Error)}
}

// renderErrorText 公共引擎的错误对象（{message, line?, …}）转成一句话。
func renderErrorText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var e map[string]any
	if json.Unmarshal(raw, &e) == nil {
		msg, _ := e["message"].(string)
		if line, ok := e["line"].(float64); ok && line > 0 {
			msg = fmt.Sprintf("第 %d 行：%s", int(line), msg)
		}
		if strings.TrimSpace(msg) != "" {
			return msg
		}
	}
	return string(raw)
}
