package tex

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// renderWithin 排版并确认在限定时间内返回、不 panic。
func renderWithin(t *testing.T, src string, limit time.Duration) Result {
	t.Helper()
	start := time.Now()
	r := Render(Request{Latex: src, Display: true}, theme.Get("light", nil))
	if d := time.Since(start); d > limit {
		t.Errorf("排版用时 %v，超过 %v（输入 %d 字节）", d, limit, len(src))
	}
	if r.Scene == nil {
		t.Fatalf("没有返回场景")
	}
	return r
}

func TestLongInput(t *testing.T) {
	// 1 万个普通字符：正常排版
	r := renderWithin(t, strings.Repeat("x+", 5000), 3*time.Second)
	if r.Error != nil {
		t.Errorf("1 万字符的普通公式不应出错：%v", r.Error)
	}
	// 1 万个字符的命令串
	renderWithin(t, strings.Repeat(`\alpha `, 1500), 3*time.Second)
	// 超过上限的输入直接按错误返回
	r = renderWithin(t, strings.Repeat("x", maxInput+1), time.Second)
	if r.Error == nil {
		t.Errorf("超长输入应返回错误")
	}
}

func TestDeepNesting(t *testing.T) {
	cases := map[string]string{
		"花括号":  strings.Repeat("{", 500) + "x" + strings.Repeat("}", 500),
		"分式":   strings.Repeat(`\frac{1}{`, 500) + "x" + strings.Repeat("}", 500),
		"根号":   strings.Repeat(`\sqrt{`, 500) + "x" + strings.Repeat("}", 500),
		"上标":   strings.Repeat("x^{", 500) + "x" + strings.Repeat("}", 500),
		"括号":   strings.Repeat(`\left(`, 500) + "x" + strings.Repeat(`\right)`, 500),
		"环境":   strings.Repeat(`\begin{matrix}`, 200) + "x" + strings.Repeat(`\end{matrix}`, 200),
		"未闭合":  strings.Repeat("{", 500),
		"颜色":   strings.Repeat(`\color{red}{`, 500) + "x" + strings.Repeat("}", 500),
		"文本":   strings.Repeat(`\text{`, 500) + "x" + strings.Repeat("}", 500),
		"重音":   strings.Repeat(`\hat{`, 500) + "x" + strings.Repeat("}", 500),
		"上下标链": strings.Repeat("x_", 500) + "x",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			r := renderWithin(t, src, 3*time.Second)
			if r.Error != nil && r.Error.Message == "" {
				t.Errorf("错误没有说明")
			}
		})
	}
}

func TestMacroBomb(t *testing.T) {
	// 宏无限递归与指数展开：靠展开次数上限与超时返回错误
	for _, src := range []string{
		`\def\a{\a}\a`,
		`\def\a{x\a}\a`,
		`\def\a#1{#1#1}\def\b{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{\a{x}}}}}}}}}}}}}}}}}}}}}\b`,
		`\newcommand{\x}{\x\x}\x`,
	} {
		r := renderWithin(t, src, 3*time.Second)
		if r.Error == nil {
			t.Errorf("%q 应返回错误", src)
		}
	}
}

func TestConcurrent(t *testing.T) {
	cs := loadRef(t)
	th := theme.Get("dark", nil)
	var wg sync.WaitGroup
	want := make([]float64, len(cs))
	for i, c := range cs {
		want[i] = Render(Request{Latex: c.Latex, Display: c.Display}, th).Width
	}
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for k := 0; k < len(cs); k++ {
				i := (k + g*37) % len(cs)
				r := Render(Request{Latex: cs[i].Latex, Display: cs[i].Display}, th)
				if r.Width != want[i] {
					t.Errorf("并发排版结果不一致：%q", cs[i].Latex)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestErrors(t *testing.T) {
	th := theme.Get("light", nil)
	for _, src := range []string{`\frac{1}{2`, `x^`, `\left( x`, `x \right)`, `\begin{matrix} x`, `}`, `x^1^2`, `\sqrt[3`, `\color{notacolor`, `\`} {
		r := Render(Request{Latex: src}, th)
		if r.Error == nil {
			t.Errorf("%q 应是语法错误", src)
			continue
		}
		// 整条原文画成危险色
		if len(r.Scene.Items) != 1 || r.Scene.W <= 0 {
			t.Errorf("%q 错误时应画出原文", src)
		}
	}
	// 不认识的命令不是错误
	r := Render(Request{Latex: `\foo + \bar{x}`}, th)
	if r.Error != nil {
		t.Errorf("不认识的命令不应报错：%v", r.Error)
	}
	// 空公式
	r = Render(Request{Latex: ""}, th)
	if r.Error != nil || r.Scene == nil {
		t.Errorf("空公式：%v", r.Error)
	}
}

func BenchmarkTypical(b *testing.B) {
	th := theme.Get("light", nil)
	Render(Request{Latex: "x"}, th) // 字形表解压只做一次，不计入
	src := `x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Render(Request{Latex: src, Display: true}, th)
	}
}

func BenchmarkMatrix(b *testing.B) {
	th := theme.Get("light", nil)
	Render(Request{Latex: "x"}, th)
	src := `\left( \begin{pmatrix} 1 & 2 & 3 \\ 4 & 5 & 6 \\ 7 & 8 & 9 \end{pmatrix} \right) \sum_{i=1}^n \int_0^1 f(x)\,dx`
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Render(Request{Latex: src, Display: true}, th)
	}
}
