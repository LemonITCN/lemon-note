package lnmd

import (
	"reflect"
	"testing"
)

func TestFrontMatterRoundTrip(t *testing.T) {
	props := map[string]Prop{
		"tags":    {Type: PropTags, Value: []string{"设计", "进行中"}},
		"aliases": {Type: PropAliases, Value: []string{"二期"}},
		"评分":      {Type: PropNumber, Value: 4.5},
		"完成":      {Type: PropCheckbox, Value: true},
		"截止":      {Type: PropDate, Value: "2026-12-03"},
		"备注":      {Type: PropText, Value: "a: b"},
	}
	fm := RenderFrontMatter(props)
	want := "---\naliases: [二期]\ntags: [设计, 进行中]\n备注: \"a: b\"\n完成: true\n截止: 2026-12-03\n评分: 4.5\n---\n"
	if fm != want {
		t.Fatalf("写法不对：\n%s", fm)
	}
	got, res, body, ok := SplitFrontMatter(fm + "\n正文第一段\n")
	if !ok || body != "正文第一段\n" || len(res) != 0 {
		t.Fatalf("拆分不对：%v %q", ok, body)
	}
	if !reflect.DeepEqual(got, props) {
		t.Fatalf("往返不一致：%#v", got)
	}
	if _, _, b, ok := SplitFrontMatter("没有属性"); ok || b != "没有属性" {
		t.Fatal("没有 front matter 时原样返回")
	}
	p, r, _, _ := SplitFrontMatter("---\nlemon-id: x\ntags: a, b\n---\n")
	if r["lemon-id"] != "x" || !reflect.DeepEqual(p["tags"].Value, []string{"a", "b"}) {
		t.Fatalf("保留字段与逗号分隔标签不对：%v %v", p, r)
	}
}
