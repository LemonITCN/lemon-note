package desktop

import (
	"context"
	"testing"
)

// render_check 由核心用公共引擎检查（不转给界面）。
func TestRenderCheck(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		kind, code string
		ok         bool
	}{
		{"mermaid", "graph TD\n  A --> B", true},
		{"mermaid", "graph TD\n  A -->", false},
		{"graphviz", "digraph { a -> b }", true},
		{"graphviz", "digraph { a -> ", false},
		{"chart", `{"xAxis":{"type":"category","data":["一","二"]},"yAxis":{"type":"value"},"series":[{"type":"bar","data":[1,2]}]}`, true},
		{"chart", `{"xAxis":`, false},
		{"unknown", "x", false},
	} {
		r := renderCheck(ctx, c.kind, c.code)
		if r["ok"] != c.ok {
			t.Errorf("%s %q：%v", c.kind, c.code, r)
		}
	}
	if id, kind, _, ok := renderCheckCall([]byte(`{"call_id":"c1","tool":"render_check","args":{"kind":"mermaid","code":"x"}}`)); !ok || id != "c1" || kind != "mermaid" {
		t.Fatal("应识别 render_check 调用")
	}
	if _, _, _, ok := renderCheckCall([]byte(`{"call_id":"c1","tool":"ui_open","args":{}}`)); ok {
		t.Fatal("其他界面工具照常转给界面")
	}
}
