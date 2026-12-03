package crdt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// 意图测试向量（§10.5）：testdata/*.json，每个文件一个场景。
//
//	{
//	  "name": "…", "desc": "…",
//	  "base": 块 JSON,
//	  "steps": [
//	    {"r": "a", "text": [叶子, 起, 止, "文字"]},           // ApplyText
//	    {"r": "a", "text": [叶子, 起, 止, "文字"], "marks": [...]}, // ApplyTextMarks
//	    {"r": "b", "json": 块 JSON},                       // ApplyJSON（整块新内容）
//	    {"r": "a", "push": true},                          // 推送：服务器合并 a 的未编号内容并分配序号，a 拉回
//	    {"r": "s", "snap": "名字"},                         // 记下服务器当前序号
//	    {"r": "s", "json": 块 JSON, "at": "名字"},          // 网页版按旧基准提交（ApplyJSONAt）
//	    {"sync": ["a", "b"]}                               // 这几个副本互相合并
//	  ],
//	  "expect": 块 JSON
//	}
//
// 副本名 a、b、c… 对应副本 id "aaaaaaaaaa"…，服务器副本名 s。所有副本都从 FromPM(base) 起步；
// 走完步骤后全部互相合并（按不同顺序），结果都必须等于 expect（规范化后逐字节比较）。
// 内容数组里的裸字符串是文字节点的简写。

type intentStep struct {
	R     string          `json:"r"`
	Text  []any           `json:"text"`
	Marks json.RawMessage `json:"marks"`
	JSON  json.RawMessage `json:"json"`
	At    string          `json:"at"`
	Snap  string          `json:"snap"`
	Push  bool            `json:"push"`
	Sync  []string        `json:"sync"`
}

type intentCase struct {
	Name   string          `json:"name"`
	Desc   string          `json:"desc"`
	Base   json.RawMessage `json:"base"`
	Steps  []intentStep    `json:"steps"`
	Expect json.RawMessage `json:"expect"`
}

// expandShorthand 把内容数组里的裸字符串换成文字节点，并规范化键顺序。
func expandShorthand(raw json.RawMessage) json.RawMessage {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		panic(err)
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if k == "content" {
					arr, _ := c.([]any)
					for i, it := range arr {
						if s, ok := it.(string); ok {
							arr[i] = map[string]any{"type": "text", "text": s}
						} else {
							arr[i] = walk(it)
						}
					}
				}
			}
			return x
		}
		return v
	}
	v = walk(v)
	return json.RawMessage(canonValue(v))
}

func canonPM(raw json.RawMessage) string { return canonJSON(raw) }

func repOf(name string) ReplicaID {
	if name == "s" {
		return "ssssssssss"
	}
	return ReplicaID(strings.Repeat(name, 10))
}

func TestIntentVectors(t *testing.T) {
	files, err := filepath.Glob("testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 40 {
		t.Fatalf("意图测试向量只有 %d 个，至少要 40 个", len(files))
	}
	for _, f := range files {
		f := f
		t.Run(strings.TrimSuffix(filepath.Base(f), ".json"), func(t *testing.T) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var c intentCase
			if err := json.Unmarshal(b, &c); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			runIntent(t, &c)
		})
	}
}

func runIntent(t *testing.T, c *intentCase) {
	t.Helper()
	base, err := FromPM(expandShorthand(c.Base))
	if err != nil {
		t.Fatal(err)
	}
	reps := map[string]*Doc{"s": base.Clone()}
	get := func(name string) *Doc {
		if d, ok := reps[name]; ok {
			return d
		}
		d := base.Clone()
		reps[name] = d
		return d
	}
	seq := uint64(1)
	next := func() uint64 { seq++; return seq }
	snaps := map[string]uint64{}
	cursor := map[string]uint64{}
	for i, st := range c.Steps {
		fail := func(f string, a ...any) {
			t.Helper()
			t.Fatalf("%s 第 %d 步: %s", c.Name, i+1, fmt.Sprintf(f, a...))
		}
		switch {
		case len(st.Sync) > 0:
			for _, a := range st.Sync {
				for _, b := range st.Sync {
					if a != b {
						if err := get(a).Merge(get(b)); err != nil {
							fail("合并: %v", err)
						}
					}
				}
			}
		case st.Snap != "":
			snaps[st.Snap] = get("s").MaxSeq()
		case st.Push:
			d, srv := get(st.R), get("s")
			if err := srv.ApplyDelta(d.PendingDelta()); err != nil {
				fail("推送: %v", err)
			}
			srv.AssignSeq(next)
			if err := d.ApplyDelta(srv.DeltaSince(cursor[st.R])); err != nil {
				fail("拉取: %v", err)
			}
			cursor[st.R] = srv.MaxSeq()
		case st.Text != nil:
			if len(st.Text) != 4 {
				fail("text 要 4 个参数")
			}
			num := func(x any) int { f, _ := x.(float64); return int(f) }
			s, _ := st.Text[3].(string)
			var err error
			if st.Marks != nil {
				_, err = get(st.R).ApplyTextMarks(repOf(st.R), num(st.Text[0]), num(st.Text[1]), num(st.Text[2]), s, st.Marks)
			} else {
				_, err = get(st.R).ApplyText(repOf(st.R), num(st.Text[0]), num(st.Text[1]), num(st.Text[2]), s)
			}
			if err != nil {
				fail("ApplyText: %v", err)
			}
		case st.JSON != nil:
			var err error
			if st.At != "" {
				at, ok := snaps[st.At]
				if !ok {
					fail("没有快照 %s", st.At)
				}
				_, err = get(st.R).ApplyJSONAt(repOf(st.R), at, expandShorthand(st.JSON))
			} else {
				_, err = get(st.R).ApplyJSON(repOf(st.R), expandShorthand(st.JSON))
			}
			if err != nil {
				fail("ApplyJSON: %v", err)
			}
		default:
			fail("看不懂的步骤")
		}
	}
	names := make([]string, 0, len(reps))
	for n := range reps {
		names = append(names, n)
	}
	sort.Strings(names)
	// 两种顺序合并：正序与倒序各做一份，结果必须相同。
	results := map[string]string{}
	for pass := 0; pass < 2; pass++ {
		for _, a := range names {
			d := reps[a].Clone()
			order := append([]string(nil), names...)
			if pass == 1 {
				sort.Sort(sort.Reverse(sort.StringSlice(order)))
			}
			for _, b := range order {
				if err := d.ApplyDelta(reps[b].DeltaSince(0)); err != nil {
					t.Fatalf("%s 最终合并: %v", c.Name, err)
				}
			}
			raw, err := d.Materialize()
			if err != nil {
				t.Fatal(err)
			}
			mustValid(t, raw)
			checkNoLoss(t, d, raw)
			results[fmt.Sprintf("%s/%d", a, pass)] = string(raw)
		}
	}
	want := canonPM(expandShorthand(c.Expect))
	for k, got := range results {
		if canonPM(json.RawMessage(got)) != want {
			t.Fatalf("%s（%s）\n期望 %s\n实际 %s", c.Name, k, want, got)
		}
	}
}
