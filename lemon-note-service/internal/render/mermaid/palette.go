package mermaid

import (
	"fmt"
	"math"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// palette 是 Mermaid 图的配色。浅色接近 Mermaid 的 neutral 主题（网页版浅色用的就是它），深色接近 dark 主题；
// 取值按 mermaid 11 的 theme-neutral.js / theme-dark.js 换算（khroma 的 lighten / darken 按 HSL 亮度加减），
// 个别在我们的底色上看不清的（深色主题的注释框边、甘特网格线等）略作调整。
// theme.DiagramColors 部分在 Render 里替换进主题副本，原有各图照旧从 th.Diagram 取色。
type palette struct {
	theme.DiagramColors

	Title string // 图标题

	// neutral 的 cScale（时间线、旅程的分段色，灰阶交替）与对应文字色
	Scale, ScaleText []string
	// 彩色分支（思维导图、git 图）：按色相均匀取的柔和色与对应文字色
	Color, ColorText []string
	ColorRoot        string // 思维导图根节点
	ColorRootText    string

	Pie                       []string // 饼图扇区（按 mermaid pie1… 的顺序）
	PieStroke, PieText        string
	PieOpacity                float64
	Git, GitText              []string // git 图分支色、分支名文字色
	GitHighlight              string
	TagFill, TagStroke, TagTx string
	CommitLabelBg, CommitText string

	// 甘特图
	TaskFill, TaskStroke, TaskText       string
	ActiveFill, ActiveStroke, ActiveText string
	DoneFill, DoneStroke, DoneText       string
	CritFill, CritStroke, CritText       string
	SectionFill, SectionAlt, ExcludeFill string

	// 旅程
	JourneyFill []string
	FaceFill    string
	FaceStroke  string
	Actor       []string // 旅程参与者圆点
	Axis        string   // 旅程底部的箭头线

	// 象限图
	Quadrant     [4]string
	QuadrantText [4]string
	QPoint       string
	QBorder      string
}

// hsl 把色相（度）、饱和度、亮度（0~1）换成 #rrggbb。
func hsl(h, s, l float64) string {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	c := float64((1 - math.Abs(float64(2*l)-1)) * s)
	x := float64(c * (1 - math.Abs(math.Mod(h/60, 2)-1)))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	to := func(v float64) int { return int(math.Round(float64((v + m) * 255))) }
	return fmt.Sprintf("#%02x%02x%02x", to(r), to(g), to(b))
}

// 彩色分支的色相顺序（与 mermaid default 主题 cScale 的色相顺序一致：240、60、80、270、300、330、0、30、90、150、180、210）。
var colorHues = []float64{240, 60, 80, 270, 300, 330, 0, 30, 90, 150, 180, 210}

// git 分支的色相顺序（mermaid default 主题 git0…git7：240、60、80、210、180、150、300、0）。
var gitHues = []float64{240, 60, 80, 210, 180, 150, 300, 0}

func newPalette(dark bool) *palette {
	if dark {
		return darkPalette()
	}
	return lightPalette()
}

func lightPalette() *palette {
	p := &palette{
		DiagramColors: theme.DiagramColors{
			NodeFill: "#eeeeee", NodeStroke: "#999999", NodeText: "#333333",
			Line: "#666666", EdgeLabelBg: "#ffffffcc", EdgeText: "#333333",
			ClusterFill: "#fcfcfc", ClusterStroke: "#707070", ClusterText: "#333333",
			NoteFill: "#666666", NoteStroke: "#999999", NoteText: "#ffffff",
			ActorFill: "#eeeeee", ActorStroke: "#c4c4c4",
			ActivationFill: "#f4f4f4", ActivationStroke: "#666666",
			BlockStroke: "#b4b4b4", BlockLabelFill: "#eeeeee",
			StartFill:    "#222222",
			EntityHeader: "#eeeeee", EntityStroke: "#999999", RowOdd: "#ffffff", RowEven: "#f4f4f4",
			KeyPK: "#cb912f", KeyFK: "#337ea9", Muted: "#777777", Grid: "#e6e6e6", Today: "#dd4422",
		},
		Title:      "#333333",
		Scale:      []string{"#555555", "#f4f4f4", "#555555", "#bbbbbb", "#777777", "#999999", "#dddddd", "#ffffff", "#dddddd", "#bbbbbb", "#999999", "#777777"},
		Pie:        []string{"#f4f4f4", "#555555", "#bbbbbb", "#777777", "#999999", "#dddddd", "#ffffff", "#dddddd", "#bbbbbb", "#999999", "#777777", "#555555"},
		PieStroke:  "#000000",
		PieText:    "#000000",
		PieOpacity: 0.7,

		TaskFill: "#707070", TaskStroke: "#575757", TaskText: "#ffffff",
		ActiveFill: "#eeeeee", ActiveStroke: "#575757", ActiveText: "#333333",
		DoneFill: "#bbbbbb", DoneStroke: "#666666", DoneText: "#333333",
		CritFill: "#dd4422", CritStroke: "#b5361a", CritText: "#ffffff",
		SectionFill: "#bcbcbc33", SectionAlt: "#ffffff33", ExcludeFill: "#eeeeee",

		JourneyFill: []string{"#eeeeee", "#fcfcfc"},
		FaceFill:    "#fff8dc", FaceStroke: "#999999",
		Actor: []string{"#8fbc8f", "#7cfc00", "#00ffff", "#20b2aa", "#b0e0e6", "#ffffe0"},
		Axis:  "#000000",

		Quadrant:     [4]string{"#eeeeee", "#f3f3f3", "#f8f8f8", "#fdfdfd"},
		QuadrantText: [4]string{"#111111", "#0c0c0c", "#070707", "#020202"},
		QPoint:       "#bbbbbb", QBorder: "#c4c4c4",

		TagFill: "#eeeeee", TagStroke: "#c4c4c4", TagTx: "#111111",
		CommitLabelBg: "#fcfcfc", CommitText: "#030303",
		GitHighlight: "#555555",
	}
	for i := range p.Scale {
		p.ScaleText = append(p.ScaleText, contrastText(p.Scale[i], "#333333", "#ffffff"))
	}
	for _, h := range colorHues {
		c := hsl(h, 1, 0.863)
		p.Color = append(p.Color, c)
		p.ColorText = append(p.ColorText, "#333333")
	}
	p.ColorRoot, p.ColorRootText = hsl(240, 1, 0.716), "#ffffff"
	for i, h := range gitHues {
		c := hsl(h, 1, 0.716)
		if i == 0 {
			c = hsl(h, 0.85, 0.6)
		}
		p.Git = append(p.Git, c)
		p.GitText = append(p.GitText, contrastText(c, "#333333", "#ffffff"))
	}
	return p
}

func darkPalette() *palette {
	p := &palette{
		DiagramColors: theme.DiagramColors{
			NodeFill: "#1f2020", NodeStroke: "#cccccc", NodeText: "#cccccc",
			Line: "#d3d3d3", EdgeLabelBg: "#585858cc", EdgeText: "#cccccc",
			ClusterFill: "#484949", ClusterStroke: "#ffffff40", ClusterText: "#eeeeee",
			NoteFill: "#484949", NoteStroke: "#6e6e6e", NoteText: "#dddddd",
			ActorFill: "#1f2020", ActorStroke: "#cccccc",
			ActivationFill: "#484949", ActivationStroke: "#cccccc",
			BlockStroke: "#cccccc", BlockLabelFill: "#1f2020",
			StartFill:    "#f4f4f4",
			EntityHeader: "#1f2020", EntityStroke: "#cccccc", RowOdd: "#2c2d2d", RowEven: "#161717",
			KeyPK: "#ca9849", KeyFK: "#5e87c9", Muted: "#8f8e8a", Grid: "#4a4a4a", Today: "#db5757",
		},
		Title:      "#f9fffe",
		Scale:      []string{"#1f2020", "#0b0000", "#4d1037", "#3f5258", "#4f2f1b", "#6e0a0a", "#3b0048", "#995a01", "#154706", "#161722", "#00296f", "#01629c"},
		Pie:        []string{"#0b0000", "#4d1037", "#3f5258", "#4f2f1b", "#6e0a0a", "#3b0048", "#995a01", "#154706", "#161722", "#00296f", "#01629c", "#1f2020"},
		PieStroke:  "#000000",
		PieText:    "#cccccc",
		PieOpacity: 0.7,

		TaskFill: "#5a5b5b", TaskStroke: "#ffffffb3", TaskText: "#e3dcd5",
		ActiveFill: "#81b1db", ActiveStroke: "#ffffffb3", ActiveText: "#2c2c2c",
		DoneFill: "#d3d3d3", DoneStroke: "#808080", DoneText: "#2c2c2c",
		CritFill: "#e83737", CritStroke: "#e83737", CritText: "#2c2c2c",
		SectionFill: "#aca57833", SectionAlt: "#33333333", ExcludeFill: "#2a2a2a",

		JourneyFill: []string{"#1f2020", "#484949"},
		FaceFill:    "#fff8dc", FaceStroke: "#999999",
		Actor: []string{"#8fbc8f", "#7cfc00", "#00ffff", "#20b2aa", "#b0e0e6", "#ffffe0"},
		Axis:  "#d3d3d3",

		Quadrant:     [4]string{"#1f2020", "#242525", "#292a2a", "#2e2f2f"},
		QuadrantText: [4]string{"#e0dfdf", "#dbdada", "#d6d5d5", "#d1d0d0"},
		QPoint:       "#e0dfdf", QBorder: "#cccccc",

		TagFill: "#1f2020", TagStroke: "#cccccc", TagTx: "#e0dfdf",
		CommitLabelBg: "#484949", CommitText: "#e0dfdf",
		GitHighlight: "#d3d3d3",
	}
	for range p.Scale {
		p.ScaleText = append(p.ScaleText, "#dddddd")
	}
	for _, h := range colorHues {
		p.Color = append(p.Color, hsl(h, 0.42, 0.33))
		p.ColorText = append(p.ColorText, "#eeeeee")
	}
	p.ColorRoot, p.ColorRootText = hsl(240, 0.55, 0.5), "#ffffff"
	for _, h := range gitHues {
		c := hsl(h, 0.7, 0.55)
		p.Git = append(p.Git, c)
		p.GitText = append(p.GitText, contrastText(c, "#1a1a1a", "#ffffff"))
	}
	return p
}

// contrastText 在给定底色上选可读的文字色。
func contrastText(bg, dark, light string) string {
	if scene.Luminance(bg) > 0.4 {
		return dark
	}
	return light
}

func pick(list []string, i int) string {
	if len(list) == 0 {
		return "#999999"
	}
	if i < 0 {
		i = -i
	}
	return list[i%len(list)]
}
