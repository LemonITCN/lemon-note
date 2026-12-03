package tex

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// refCase 是 testdata/katex_ref.json 的一条：KaTeX 0.16.47 对同一公式算出的尺寸（em）。
// 由 scripts/render-math-ref（npm run gen）生成，用例在 cases.mjs 里。
type refCase struct {
	Latex   string  `json:"latex"`
	Display bool    `json:"display"`
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
	Depth   float64 `json:"depth"`
}

func loadRef(t *testing.T) []refCase {
	t.Helper()
	raw, err := os.ReadFile("testdata/katex_ref.json")
	if err != nil {
		t.Fatal(err)
	}
	var cs []refCase
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

// near 判断尺寸是否在允许误差内：相对 5%，很小的值另有 0.02 em 的绝对容差。
func near(got, want float64) bool {
	d := math.Abs(got - want)
	return d <= 0.05*math.Abs(want) || d <= 0.02
}

// TestKaTeXReference 与 KaTeX 逐条对比宽、高、深（em），要求全部通过且不少于 100 条。
func TestKaTeXReference(t *testing.T) {
	cs := loadRef(t)
	th := theme.Get("light", nil)
	const size = 100 // 1 em = 100 像素，结果除以 100 即 em
	pass := 0
	for _, c := range cs {
		r := Render(Request{Latex: c.Latex, Display: c.Display, Size: size}, th)
		if r.Error != nil {
			t.Errorf("%q display=%v：排版出错 %v", c.Latex, c.Display, r.Error)
			continue
		}
		w, h, d := r.Width/size, r.Height/size, r.Depth/size
		if near(w, c.Width) && near(h, c.Height) && near(d, c.Depth) {
			pass++
			continue
		}
		t.Errorf("%q display=%v：宽高深 %.4f %.4f %.4f，KaTeX %.4f %.4f %.4f", c.Latex, c.Display, w, h, d, c.Width, c.Height, c.Depth)
	}
	t.Logf("与 KaTeX 对比：%d / %d 条通过", pass, len(cs))
	if pass < 100 {
		t.Errorf("通过条数 %d 少于 100", pass)
	}
}
