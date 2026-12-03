package mermaid

import "embed"

// 自测样例直接用金样测试的输入（testdata/*.mmd），一份数据两处用。
//
//go:embed testdata/flowchart-subgraph.mmd testdata/flowchart-shapes.mmd testdata/sequence-blocks.mmd testdata/er-attrs.mmd
//go:embed testdata/class-relations.mmd testdata/state-composite.mmd testdata/pie-showdata.mmd testdata/gantt-full.mmd
//go:embed testdata/journey-cn.mmd testdata/mindmap-cn.mmd testdata/timeline-sections.mmd testdata/quadrant-styled.mmd
//go:embed testdata/gitgraph-full.mmd testdata/xychart-basic.mmd testdata/sankey-cn.mmd testdata/block-nested.mmd
//go:embed testdata/requirement-full.mmd
var sampleFS embed.FS

// Sample 是一个自测样例。
type Sample struct {
	Title string `json:"title"`
	Code  string `json:"code"`
}

var sampleList = []struct{ file, title string }{
	{"flowchart-subgraph", "流程图（子图）"},
	{"flowchart-shapes", "流程图（节点形状）"},
	{"sequence-blocks", "时序图"},
	{"er-attrs", "ER 图"},
	{"class-relations", "类图"},
	{"state-composite", "状态图"},
	{"pie-showdata", "饼图"},
	{"gantt-full", "甘特图"},
	{"journey-cn", "用户旅程"},
	{"mindmap-cn", "思维导图"},
	{"timeline-sections", "时间线"},
	{"quadrant-styled", "象限图"},
	{"gitgraph-full", "git 图"},
	{"xychart-basic", "xy 图"},
	{"sankey-cn", "桑基图"},
	{"block-nested", "块图"},
	{"requirement-full", "需求图"},
}

// Samples 返回自测样例：每种图至少一个（selftest.samples）。
func Samples() []Sample {
	out := make([]Sample, 0, len(sampleList))
	for _, s := range sampleList {
		b, err := sampleFS.ReadFile("testdata/" + s.file + ".mmd")
		if err != nil {
			continue
		}
		out = append(out, Sample{Title: s.title, Code: string(b)})
	}
	return out
}
