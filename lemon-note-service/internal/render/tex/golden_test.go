package tex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// goldenCase 是一条金样：公式按给定主题排版后转成 SVG，与 testdata/<name>.svg 比较。
// 公式都是自己写的通用例子（仓库公开，不放任何用户笔记内容）。
type goldenCase struct {
	name    string
	latex   string
	display bool
	theme   string // light（默认）| dark
	color   string
	wantErr bool
}

var goldenCases = []goldenCase{
	{name: "quadratic", latex: `x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`, display: true},
	{name: "inline-sup-sub", latex: `x_{i,j}^{(k)} + e^{-x^2/2}`},
	{name: "sum-limits", latex: `\sum_{n=1}^\infty \frac{1}{n^2} = \frac{\pi^2}{6}`, display: true},
	{name: "integral", latex: `\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}`, display: true},
	{name: "left-right", latex: `\left( \frac{\frac{a}{b}}{\frac{c}{d}} \right) \left\{ x \middle| x > 0 \right\}`},
	{name: "pmatrix", latex: `A = \begin{pmatrix} 1 & 2 & 3 \\ 4 & 5 & 6 \\ 7 & 8 & 9 \end{pmatrix}`, display: true},
	{name: "vmatrix", latex: `\begin{vmatrix} a & b \\ c & d \end{vmatrix} = ad - bc`},
	{name: "cases", latex: `f(x) = \begin{cases} x^2 & x \ge 0 \\ -x & x < 0 \end{cases}`, display: true},
	{name: "aligned", latex: `\begin{aligned} (a+b)^2 &= a^2 + 2ab + b^2 \\ &\ge 4ab \end{aligned}`, display: true},
	{name: "array-lines", latex: `\begin{array}{|c|c|} \hline x & y \\ \hline 1 & 2 \\ \hline \end{array}`},
	{name: "fonts", latex: `\mathbb{R} \mathcal{L} \mathfrak{g} \mathbf{v} \mathsf{A} \mathtt{x} \boldsymbol{\alpha} \operatorname{rank}`},
	{name: "accents", latex: `\hat{x}\bar{y}\vec{v}\dot{a}\ddot{b}\tilde{c} \widehat{ABC} \widetilde{xyz} \overrightarrow{AB}`},
	{name: "braces", latex: `\overbrace{a+b+c}^{3} + \underbrace{1+\cdots+1}_{k} + \overline{AB} + \underline{x}`, display: true},
	{name: "stack", latex: `\stackrel{\text{def}}{=} \overset{?}{=} \underset{x}{\min} \xrightarrow[g]{f}`},
	{name: "boxed-cancel", latex: `\boxed{E = mc^2} \quad \cancel{x} \bcancel{y} \xcancel{z}`},
	{name: "color", latex: `\color{red} a + \textcolor{blue}{b} + {\color{#00a000} \frac{1}{2}}`},
	{name: "chinese-text", latex: `S_{\text{三角形}} = \frac{1}{2} \times \text{底} \times \text{高}`, display: true},
	{name: "dark", latex: `\sqrt[3]{\frac{x}{y}} + \sum_{i=1}^{n} \alpha_i \begin{bmatrix} 1 \\ 0 \end{bmatrix}`, display: true, theme: "dark"},
	{name: "custom-color", latex: `\nabla \times \mathbf{E} = -\frac{\partial \mathbf{B}}{\partial t}`, color: "#337ea9"},
	{name: "unknown-command", latex: `a + \foo{b} + \frac{1}{\barbaz} = c`},
	{name: "syntax-error", latex: `\frac{1}{2 + \left( x`, wantErr: true},
	{name: "multiline", latex: `a + b = c \\ \frac{1}{2} + \frac{1}{3} = \frac{5}{6} \\[0.5em] x`, display: true},
	{name: "tag", latex: `E = mc^2 \tag{1.1}`, display: true},
	{name: "macros", latex: `\def\RR{\mathbb{R}} \newcommand{\norm}[1]{\left\lVert #1 \right\rVert} f: \RR^n \to \RR, \norm{x}_2 \quad \genfrac(]{0pt}{2}{a}{b}`},
	{name: "sizes", latex: `\big( \Big( \bigg( \Bigg( x \Bigg) \bigg) \Big) \big) \quad \tiny a \small b \large c \Huge d`},
}

func renderGolden(c goldenCase) (Result, string) {
	th := theme.Get(c.theme, nil)
	if c.theme == "" {
		th = theme.Get("light", nil)
	}
	r := Render(Request{Latex: c.latex, Display: c.display, Size: 20, Color: c.color}, th)
	sc := *r.Scene
	sc.Bg = th.Bg // 金样带上主题底色，便于人工查看
	return r, scene.SVG(&sc, th.M, scene.SVGOptions{})
}

func TestGolden(t *testing.T) {
	for _, c := range goldenCases {
		t.Run(c.name, func(t *testing.T) {
			r, svg := renderGolden(c)
			if (r.Error != nil) != c.wantErr {
				t.Fatalf("错误不符合预期：%v", r.Error)
			}
			golden.Assert(t, filepath.Join("testdata", c.name+".svg"), []byte(svg))
			// 绘制指令能往返 JSON
			b, err := json.Marshal(r.Scene)
			if err != nil {
				t.Fatal(err)
			}
			var back scene.Scene
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatalf("绘制指令解析失败：%v", err)
			}
			if len(back.Items) != len(r.Scene.Items) || len(back.Glyphs) != len(r.Scene.Glyphs) {
				t.Fatalf("JSON 往返后元素数不一致")
			}
		})
	}
	// 调试：TEX_DUMP=目录 时把每条金样另存一份（文件名带公式序号），方便生成缩略图人工查看
	if dir := os.Getenv("TEX_DUMP"); dir != "" {
		for _, c := range goldenCases {
			_, svg := renderGolden(c)
			_ = os.WriteFile(filepath.Join(dir, strings.ReplaceAll(c.name, "/", "_")+".svg"), []byte(svg), 0o644)
		}
	}
}
