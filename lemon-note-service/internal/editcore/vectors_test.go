package editcore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
)

// 测试向量的来源：cases_*_test.go 里的用例表（增强 Markdown 写窗口与期望，ǀ 是光标 / 焦点，ǂ 是锚点）。
// 用例先按 Markdown 期望核对（语义检查），再与 testdata/*.json 逐字节比对（回归检查）。
// 改了行为或加了用例时：EDITCORE_UPDATE=1 go test ./internal/editcore -run TestVectors 重新生成 JSON。
//
// testdata/*.json 的格式见 docs/desktop.md §11.7；三端界面直接拿 JSON 做回归（把 input 原样发给 edit.apply，
// 结果与 expect 比较）。

const (
	mkHead   = "ǀ" // U+01C0：光标（折叠选区）或焦点
	mkAnchor = "ǂ" // U+01C2：锚点
)

type vcase struct {
	name  string // 分组/名字，分组决定写进哪个 testdata 文件
	desc  string // 中文说明（写进 JSON）
	md    string // 窗口（增强 Markdown），带光标标记
	edge  string // "<" 第一块作为 before，">" 最后一块作为 after，"<>" 两者
	sel   string // 覆盖选区："node:N/路径"（第 N 个顶层块，从 1 起；路径是点分的子节点下标，顶层块本身为空）或 "blocks:1,3"
	cmd   string
	args  string // JSON
	marks string // 请求里的 marks（JSON 数组）
	// 期望
	want      string // 结果窗口渲染成增强 Markdown（带光标标记）；为空时不检查
	wantSel   string // 非文本选区："node:<id>/<路径>"、"blocks:<id>,<id>"
	ids       string // 结果顶层块 id 序列，空格分隔
	wantMarks string // 结果 marks：类型逗号分隔；"-" 表示必须是空数组
	wantRule  string
	wantSE    string // 副作用 kind 逗号分隔
	wantErr   bool
	noop      bool
	check     func(t *testing.T, r *Result)
}

type testingT = testing.T

var allCases []vcase

func addCases(cs ...vcase) bool { allCases = append(allCases, cs...); return true }

// buildRequest 把用例变成请求。
func buildRequest(t *testing.T, c vcase) Request {
	t.Helper()
	blocks, err := lnmd.Parse(c.md)
	if err != nil {
		t.Fatalf("%s：解析 Markdown 失败：%v", c.name, err)
	}
	if len(blocks) == 0 {
		blocks = []Node{{Type: tParagraph}}
	}
	for i := range blocks {
		setAttr(&blocks[i], "id", fmt.Sprintf("b%d", i+1))
	}
	sel := Selection{}
	doc := &Node{Type: tDoc, Content: blocks}
	for ti := range doc.Content {
		for li, lp := range textLeafPaths(&doc.Content[ti], path{ti}) {
			n := nodeAt(doc, lp)
			cs := toCells(n.Content)
			a, h := -1, -1
			var out []cell
			for _, x := range cs {
				if x.node == nil && string(x.r) == mkHead {
					h = len(out)
					continue
				}
				if x.node == nil && string(x.r) == mkAnchor {
					a = len(out)
					continue
				}
				out = append(out, x)
			}
			if h < 0 && a < 0 {
				continue
			}
			if a < 0 {
				a = h
			}
			if h < 0 {
				h = a
			}
			setLeafCells(n, out)
			sel = Selection{Kind: "text", Block: nodeID(&doc.Content[ti]), Leaf: li, Anchor: offsetAt(out, a), Head: offsetAt(out, h)}
		}
	}
	switch {
	case strings.HasPrefix(c.sel, "node:"):
		parts := strings.SplitN(strings.TrimPrefix(c.sel, "node:"), "/", 2)
		p := []int{}
		if len(parts) == 2 && parts[1] != "" {
			for _, x := range strings.Split(parts[1], ".") {
				var k int
				fmt.Sscanf(x, "%d", &k)
				p = append(p, k)
			}
		}
		sel = Selection{Kind: "node", Block: "b" + parts[0], Path: p}
	case strings.HasPrefix(c.sel, "blocks:"):
		var ids []string
		for _, x := range strings.Split(strings.TrimPrefix(c.sel, "blocks:"), ",") {
			ids = append(ids, "b"+strings.TrimSpace(x))
		}
		sel = Selection{Kind: "blocks", IDs: ids}
	}
	req := Request{Sel: sel, Cmd: c.cmd}
	if strings.Contains(c.edge, "<") {
		b := blocks[0]
		req.Before = &b
		blocks = blocks[1:]
	}
	if strings.Contains(c.edge, ">") {
		b := blocks[len(blocks)-1]
		req.After = &b
		blocks = blocks[:len(blocks)-1]
	}
	req.Blocks = blocks
	if c.args != "" {
		req.Args = json.RawMessage(c.args)
	}
	if c.marks != "" {
		var ms []Mark
		if err := json.Unmarshal([]byte(c.marks), &ms); err != nil {
			t.Fatalf("%s：marks 不是合法 JSON：%v", c.name, err)
		}
		req.Marks = &ms
	}
	for i := 1; i <= 12; i++ {
		req.NewIDs = append(req.NewIDs, fmt.Sprintf("n%d", i))
	}
	// JSON 往返，与界面发来的请求完全一致（数字是 float64 等）
	b, _ := json.Marshal(req)
	var out Request
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// renderWithSel 把结果窗口渲染成带光标标记的增强 Markdown。
func renderWithSel(r *Result) string {
	blocks := cloneAll(r.Blocks)
	if r.Sel.Kind == "text" {
		doc := &Node{Type: tDoc, Content: blocks}
		ti := topIndexOf(doc, r.Sel.Block)
		if ti >= 0 {
			if lp := textLeafPathOf(doc, ti, r.Sel.Leaf); lp != nil {
				n := nodeAt(doc, lp)
				cs := toCells(n.Content)
				ai, hi := indexAt(cs, r.Sel.Anchor), indexAt(cs, r.Sel.Head)
				var out []cell
				for i := 0; i <= len(cs); i++ {
					if i == ai && r.Sel.Anchor != r.Sel.Head {
						out = append(out, cell{r: []rune(mkAnchor)[0]})
					}
					if i == hi {
						out = append(out, cell{r: []rune(mkHead)[0]})
					}
					if i < len(cs) {
						out = append(out, cs[i])
					}
				}
				n.Content = fromCells(out)
			}
		}
	}
	return strings.TrimSpace(lnmd.Render(blocks, lnmd.RenderOptions{}))
}

func selString(s Selection) string {
	switch s.Kind {
	case "node":
		var ps []string
		for _, x := range s.Path {
			ps = append(ps, fmt.Sprint(x))
		}
		return "node:" + s.Block + "/" + strings.Join(ps, ".")
	case "blocks":
		return "blocks:" + strings.Join(s.IDs, ",")
	}
	return fmt.Sprintf("text:%s/%d/%d-%d", s.Block, s.Leaf, s.Anchor, s.Head)
}

// vectorFile 是 testdata 里一个 JSON 文件的结构。
type vectorFile struct {
	Comment string   `json:"comment"`
	Vectors []vector `json:"vectors"`
}

type vector struct {
	Name   string          `json:"name"`
	Desc   string          `json:"desc"`
	Input  json.RawMessage `json:"input"`
	Expect json.RawMessage `json:"expect,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func runCase(t *testing.T, c vcase) (Request, *Result, error) {
	req := buildRequest(t, c)
	res, err := Apply(req)
	if c.wantErr {
		if err == nil {
			t.Errorf("%s：期望出错，实际成功", c.name)
		}
		return req, nil, err
	}
	if err != nil {
		t.Errorf("%s：执行出错：%v", c.name, err)
		return req, nil, err
	}
	if verr := Validate(res.Blocks); verr != nil {
		t.Errorf("%s：结果不是合法块：%v", c.name, verr)
	}
	got := renderWithSel(res)
	if c.want != "" && got != strings.TrimSpace(c.want) {
		t.Errorf("%s：\n期望：\n%s\n实际：\n%s", c.name, c.want, got)
	}
	if c.wantSel != "" && selString(res.Sel) != c.wantSel {
		t.Errorf("%s：选区期望 %s，实际 %s", c.name, c.wantSel, selString(res.Sel))
	}
	if c.ids != "" {
		var ids []string
		for i := range res.Blocks {
			ids = append(ids, nodeID(&res.Blocks[i]))
		}
		if strings.Join(ids, " ") != c.ids {
			t.Errorf("%s：顶层 id 期望 %q，实际 %q", c.name, c.ids, strings.Join(ids, " "))
		}
	}
	if c.wantMarks != "" {
		var got []string
		if res.Marks == nil {
			got = []string{"<nil>"}
		} else {
			for _, m := range *res.Marks {
				got = append(got, m.Type)
			}
			if len(got) == 0 {
				got = []string{"-"}
			}
		}
		if strings.Join(got, ",") != c.wantMarks {
			t.Errorf("%s：marks 期望 %s，实际 %s", c.name, c.wantMarks, strings.Join(got, ","))
		}
	}
	if c.wantRule != res.Rule && (c.wantRule != "" || c.cmd == "input") {
		t.Errorf("%s：rule 期望 %q，实际 %q", c.name, c.wantRule, res.Rule)
	}
	if c.wantSE != "" {
		var ks []string
		for _, s := range res.SideEffects {
			ks = append(ks, s.Kind)
		}
		if strings.Join(ks, ",") != c.wantSE {
			t.Errorf("%s：side_effects 期望 %s，实际 %s", c.name, c.wantSE, strings.Join(ks, ","))
		}
	}
	if c.noop != res.Noop {
		t.Errorf("%s：noop 期望 %v，实际 %v", c.name, c.noop, res.Noop)
	}
	if res.Noop && (len(res.Changed) > 0 || len(res.Removed) > 0) {
		t.Errorf("%s：noop 却有改动 %v %v", c.name, res.Changed, res.Removed)
	}
	if c.check != nil {
		c.check(t, res)
	}
	return req, res, nil
}

func TestVectors(t *testing.T) {
	update := os.Getenv("EDITCORE_UPDATE") == "1"
	groups := map[string][]vector{}
	names := map[string]bool{}
	for _, c := range allCases {
		if names[c.name] {
			t.Fatalf("用例名重复：%s", c.name)
		}
		names[c.name] = true
		req, res, err := runCase(t, c)
		group := strings.SplitN(c.name, "/", 2)[0]
		in, _ := json.Marshal(req)
		v := vector{Name: c.name, Desc: c.desc, Input: in}
		if err != nil {
			if e, ok := err.(*Error); ok {
				v.Error = e.Code
			} else {
				v.Error = "error"
			}
		} else {
			out, _ := json.Marshal(res)
			v.Expect = out
		}
		groups[group] = append(groups[group], v)
	}
	if t.Failed() {
		return
	}
	total := 0
	var keys []string
	for g := range groups {
		keys = append(keys, g)
	}
	sort.Strings(keys)
	for _, g := range keys {
		vs := groups[g]
		total += len(vs)
		file := filepath.Join("testdata", g+".json")
		vf := vectorFile{Comment: "edit.apply 测试向量（docs/desktop.md §11.7）：input 原样发给 edit.apply，结果应与 expect 完全一致；error 表示应返回该错误码。由 cases_*_test.go 生成，勿手改。", Vectors: vs}
		data, _ := json.MarshalIndent(vf, "", "  ")
		data = append(data, '\n')
		if update {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, data, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		old, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("缺少 %s（用 EDITCORE_UPDATE=1 生成）", file)
			continue
		}
		if string(old) != string(data) {
			t.Errorf("%s 与用例生成的结果不一致（行为变了？确认后用 EDITCORE_UPDATE=1 重新生成）", file)
		}
	}
	if total < 150 {
		t.Errorf("测试向量只有 %d 条，至少要 150 条", total)
	}
	t.Logf("测试向量 %d 条，%d 个文件", total, len(keys))
}

// TestVectorFilesReplay 只读 testdata/*.json 重放（三端界面的回归做法一样）。
func TestVectorFilesReplay(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "*.json"))
	n := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var vf vectorFile
		if err := json.Unmarshal(data, &vf); err != nil {
			t.Fatalf("%s：%v", f, err)
		}
		for _, v := range vf.Vectors {
			n++
			var req Request
			if err := json.Unmarshal(v.Input, &req); err != nil {
				t.Fatalf("%s：%v", v.Name, err)
			}
			res, err := Apply(req)
			if v.Error != "" {
				if err == nil {
					t.Errorf("%s：期望错误 %s", v.Name, v.Error)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s：%v", v.Name, err)
				continue
			}
			got, _ := json.Marshal(res)
			var a, b any
			_ = json.Unmarshal(got, &a)
			_ = json.Unmarshal(v.Expect, &b)
			if canonJSON(a) != canonJSON(b) {
				t.Errorf("%s：结果与 expect 不一致\n期望：%s\n实际：%s", v.Name, v.Expect, got)
			}
		}
	}
	t.Logf("重放 %d 条向量", n)
}
