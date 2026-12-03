package raster

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 文字用系统字体画（只用于位图导出）。按顺序找第一个存在的字体文件；环境变量 LEMON_RENDER_FONT / LEMON_RENDER_FONT_MONO
// 可以指定。字体集合（.ttc）取第一个字体，粗体取集合里的第二个（冬青黑体、苹方等集合的顺序）。
var (
	sansCandidates = []string{
		"/System/Library/Fonts/Hiragino Sans GB.ttc",
		"/System/Library/Fonts/PingFang.ttc",
		"/System/Library/Fonts/STHeiti Medium.ttc",
		"/Library/Fonts/Arial Unicode.ttf",
		"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
		`C:\Windows\Fonts\msyh.ttc`,
		`C:\Windows\Fonts\simsun.ttc`,
	}
	monoCandidates = []string{
		"/System/Library/Fonts/Menlo.ttc",
		"/System/Library/Fonts/Monaco.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
		`C:\Windows\Fonts\consola.ttf`,
	}
)

type fontSet struct {
	regular, bold *sfnt.Font
}

var (
	fontsOnce sync.Once
	sansFont  fontSet
	monoFont  fontSet
)

func loadSet(env string, cands []string) fontSet {
	paths := cands
	if p := os.Getenv(env); p != "" {
		paths = append([]string{p}, cands...)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if c, err := sfnt.ParseCollection(b); err == nil && c.NumFonts() > 0 {
			fs := fontSet{}
			fs.regular, _ = c.Font(0)
			if c.NumFonts() > 1 {
				fs.bold, _ = c.Font(1)
			}
			if fs.regular != nil {
				return fs
			}
		}
		if f, err := sfnt.Parse(b); err == nil {
			return fontSet{regular: f}
		}
	}
	return fontSet{}
}

func fonts() (fontSet, fontSet) {
	fontsOnce.Do(func() {
		sansFont = loadSet("LEMON_RENDER_FONT", sansCandidates)
		monoFont = loadSet("LEMON_RENDER_FONT_MONO", monoCandidates)
		if monoFont.regular == nil {
			monoFont = sansFont
		}
	})
	return sansFont, monoFont
}

// text 画文字：基线、行高、对齐、截断按场景度量（与三端一致），字形取系统字体。
func (p *painter) text(dst *image.RGBA, t *scene.Text, tr mat) {
	if t.S == "" || t.Size <= 0 {
		return
	}
	c, ok := parse(t.Color)
	if !ok || c.A == 0 {
		return
	}
	m := p.m
	lines := scene.Lines(t.S)
	f := scene.Font{Size: t.Size, Bold: t.Weight >= 600, Mono: t.Font == "mono"}
	lh := m.LineHOf(t)
	base := m.BaselineLH(t.Y, t.Baseline, t.Size, len(lines), lh)
	sans, mono := fonts()
	set := sans
	if f.Mono {
		set = mono
	}
	fnt := set.regular
	fakeBold := false
	if f.Bold {
		if set.bold != nil {
			fnt = set.bold
		} else {
			fakeBold = true
		}
	}
	t2 := tr.mul(translate(t.X, t.Y)).mul(rotate(t.Rot)).mul(translate(-t.X, -t.Y))
	r := newRec()
	var buf sfnt.Buffer
	for i, line := range lines {
		if t.MaxW > 0 {
			line = m.Truncate(line, f, t.MaxW)
		}
		if line == "" {
			continue
		}
		y := base + float64(float64(i)*lh)
		w := m.Width(line, f)
		x := t.X
		switch t.Anchor {
		case "middle":
			x -= w / 2
		case "end":
			x -= w
		}
		if fnt == nil {
			// 没有字体：每个字画成一个浅色方块
			cx := x
			for _, ch := range line {
				cw := m.Width(string(ch), f)
				if ch != ' ' {
					d := scene.P().RoundRect(cx+float64(cw*0.1), y-float64(t.Size*0.7), float64(cw*0.8), float64(t.Size*0.75), 1).D
					addPath(r, d, t2)
				}
				cx += cw
			}
			continue
		}
		// 每个字按度量的宽度排（保证与界面、命中框一致），字形在自己的格子里按实际前进宽度居中缩放
		cx := x
		for _, ch := range line {
			cw := m.Width(string(ch), f)
			if !p.glyphRune(r, &buf, fnt, ch, cx, y, cw, t.Size, t.Italic, fakeBold, t2) && fnt != sans.regular && sans.regular != nil {
				p.glyphRune(r, &buf, sans.regular, ch, cx, y, cw, t.Size, t.Italic, fakeBold, t2) // 等宽字体缺字时退回无衬线体
			}
			cx += cw
		}
		if t.Deco == "underline" || t.Deco == "line-through" {
			ly := y + float64(t.Size*0.12)
			if t.Deco == "line-through" {
				ly = y - float64(t.Size*0.3)
			}
			th := math.Max(t.Size/14, 0.8)
			addPath(r, scene.P().M(x, ly-th/2).L(x+w, ly-th/2).L(x+w, ly+th/2).L(x, ly+th/2).Z().D, t2)
		}
	}
	r.draw(dst, dst.Bounds(), image.NewUniform(color.NRGBA{c.R, c.G, c.B, c.A}), draw.Over)
}

// glyphRune 画一个字；字体里没有这个字时返回 false。
func (p *painter) glyphRune(r sink, buf *sfnt.Buffer, f *sfnt.Font, ch rune, x, y, cellW, size float64, italic, fakeBold bool, t mat) bool {
	if ch == ' ' || ch == '\t' || ch == utf8.RuneError {
		return true
	}
	gi, err := f.GlyphIndex(buf, ch)
	if err != nil || gi == 0 {
		return false
	}
	ppem := fixed.Int26_6(1000 << 6)
	segs, err := f.LoadGlyph(buf, gi, ppem, nil)
	if err != nil {
		return false
	}
	adv, err := f.GlyphAdvance(buf, gi, ppem, font.HintingNone)
	k := size / 1000
	sx := k
	if err == nil && adv > 0 {
		a := float64(float64(adv) / 64 * k)
		if a > 0 && cellW > 0 && math.Abs(a-cellW) > 0.5 {
			sx = float64(k * math.Min(math.Max(cellW/a, 0.75), 1.25))
		}
	}
	skew := 0.0
	if italic {
		skew = -0.2
	}
	g := t.mul(translate(x, y)).mul(mat{sx, 0, float64(skew * k), k, 0, 0})
	var d []scene.Seg
	for _, s := range segs {
		switch s.Op {
		case sfnt.SegmentOpMoveTo:
			d = append(d, scene.Seg{Op: 'M', V: [6]float64{fx(s.Args[0].X), fx(s.Args[0].Y)}})
		case sfnt.SegmentOpLineTo:
			d = append(d, scene.Seg{Op: 'L', V: [6]float64{fx(s.Args[0].X), fx(s.Args[0].Y)}})
		case sfnt.SegmentOpQuadTo:
			d = append(d, scene.Seg{Op: 'Q', V: [6]float64{fx(s.Args[0].X), fx(s.Args[0].Y), fx(s.Args[1].X), fx(s.Args[1].Y)}})
		case sfnt.SegmentOpCubeTo:
			d = append(d, scene.Seg{Op: 'C', V: [6]float64{fx(s.Args[0].X), fx(s.Args[0].Y), fx(s.Args[1].X), fx(s.Args[1].Y), fx(s.Args[2].X), fx(s.Args[2].Y)}})
		}
	}
	addPath(r, d, g)
	if fakeBold {
		addPath(r, d, g.mul(translate(18, 0)))
	}
	return true
}

func fx(v fixed.Int26_6) float64 { return float64(v) / 64 }

// HasFont 是否找到了可用的系统字体（测试与调试用）。
func HasFont() bool {
	s, _ := fonts()
	return s.regular != nil
}

// fontName 用于调试输出。
func fontName() string {
	s, _ := fonts()
	if s.regular == nil {
		return ""
	}
	var buf sfnt.Buffer
	n, _ := s.regular.Name(&buf, sfnt.NameIDFull)
	return strings.TrimSpace(n)
}
