package crdt

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"testing"
	"time"
)

// 随机并发测试（§10.5）：3–5 个副本对同一块随机做插入、删除、格式、拆分合并、属性修改、
// 列表缩进、表格加行加列、插入块与提及，随机顺序（含重复、乱序、缺来源）交换增量，
// 最终物化结果必须一致、合法、不丢字。总轮数默认 10 万，环境变量 CRDT_FUZZ_ROUNDS 可调大，
// CRDT_FUZZ_SEED 固定种子。

var fuzzTemplates = []string{
	`{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"hello world"}]}`,
	`{"type":"heading","attrs":{"id":"b","level":2},"content":[{"type":"text","text":"title"}]}`,
	`{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]},{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"sub"}]}]}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"three"}]}]}]}`,
	`{"type":"taskList","attrs":{"id":"b"},"content":[{"type":"taskItem","attrs":{"checked":false},"content":[{"type":"paragraph","content":[{"type":"text","text":"todo"}]}]},{"type":"taskItem","attrs":{"checked":true},"content":[{"type":"paragraph","content":[{"type":"text","text":"done"}]}]}]}`,
	`{"type":"table","attrs":{"id":"b"},"content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"h1"}]}]},{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"h2"}]}]}]},{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]},{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}]}]}`,
	`{"type":"toggle","attrs":{"id":"b","open":true},"content":[{"type":"toggleTitle","content":[{"type":"text","text":"summary"}]},{"type":"toggleBody","content":[{"type":"paragraph","content":[{"type":"text","text":"body"}]}]}]}`,
	`{"type":"columns","attrs":{"id":"b"},"content":[{"type":"column","attrs":{"width":0.5},"content":[{"type":"paragraph","content":[{"type":"text","text":"left"}]},{"type":"image","attrs":{"src":"lemon://file/1"}}]},{"type":"column","attrs":{"width":0.5},"content":[{"type":"mathBlock","attrs":{"latex":"x^2"}},{"type":"paragraph","content":[{"type":"text","text":"right"}]}]}]}`,
	`{"type":"callout","attrs":{"id":"b","icon":"lightbulb","color":"blue"},"content":[{"type":"paragraph","content":[{"type":"text","text":"note"}]},{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"x := 1"}]}]}`,
	`{"type":"codeBlock","attrs":{"id":"b","language":"js"},"content":[{"type":"text","text":"let a = 1\nlet b = 2"}]}`,
	`{"type":"blockquote","attrs":{"id":"b"},"content":[{"type":"paragraph","content":[{"type":"text","text":"quote"}]},{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"in quote"}]}]}]}]}`,
	`{"type":"mermaid","attrs":{"id":"b","code":"graph TD; A-->B"}}`,
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}

type fuzzReplica struct {
	id  ReplicaID
	doc *Doc
	out []Delta // 自己产生的增量
}

func TestFuzzConcurrent(t *testing.T) {
	total := envInt("CRDT_FUZZ_ROUNDS", 100000)
	seed := int64(envInt("CRDT_FUZZ_SEED", int(time.Now().UnixNano()%1e9)))
	t.Logf("种子 %d，总轮数 %d", seed, total)
	rng := rand.New(rand.NewSource(seed))
	rounds := 0
	games := 0
	for rounds < total {
		n := 120 + rng.Intn(200)
		gseed := rng.Int63()
		fuzzGame(t, gseed, n)
		rounds += n
		games++
		if t.Failed() {
			t.Fatalf("局种子 %d 失败", gseed)
		}
	}
	t.Logf("共 %d 局 %d 轮", games, rounds)
}

func fuzzGame(t *testing.T, seed int64, rounds int) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	tpl := fuzzTemplates[rng.Intn(len(fuzzTemplates))]
	base, err := FromPM(json.RawMessage(tpl))
	if err != nil {
		t.Fatal(err)
	}
	nr := 3 + rng.Intn(3)
	reps := make([]*fuzzReplica, nr)
	for i := range reps {
		reps[i] = &fuzzReplica{id: ReplicaID(fmt.Sprintf("r%09d", i)), doc: base.Clone()}
		reps[i].id = ReplicaID(string(b32[i]) + "aaaaaaaaa")
	}
	fail := func(f string, a ...any) {
		t.Helper()
		t.Fatalf("局种子 %d（模板 %d 字节）: %s", seed, len(tpl), fmt.Sprintf(f, a...))
	}
	for r := 0; r < rounds; r++ {
		p := reps[rng.Intn(nr)]
		switch k := rng.Intn(10); {
		case k < 6: // 本地编辑
			dl, err := fuzzLocalEdit(rng, p)
			if err != nil {
				fail("本地编辑: %v", err)
			}
			if len(dl) > 0 {
				p.out = append(p.out, dl)
			}
			if r%7 == 0 {
				raw, err := p.doc.Materialize()
				if err != nil {
					fail("物化: %v", err)
				}
				if err := validatePM(raw); err != nil {
					fail("不合法: %v\n%s", err, raw)
				}
				checkNoLoss(t, p.doc, raw)
				checkLeafCounts(t, p.doc, raw)
			}
		case k < 9: // 投递一个别人的增量（任意顺序，可能重复）
			q := reps[rng.Intn(nr)]
			if q == p || len(q.out) == 0 {
				continue
			}
			dl := q.out[rng.Intn(len(q.out))]
			if err := p.doc.ApplyDelta(dl); err != nil {
				fail("合并: %v", err)
			}
		default: // 整份状态合并 / 编解码往返
			q := reps[rng.Intn(nr)]
			if rng.Intn(2) == 0 {
				if err := p.doc.Merge(q.doc); err != nil {
					fail("整份合并: %v", err)
				}
			} else {
				before, _ := p.doc.Materialize()
				d2, err := Decode(p.doc.Encode())
				if err != nil {
					fail("解码: %v", err)
				}
				after, _ := d2.Materialize()
				if string(before) != string(after) {
					fail("编解码后物化不同\n%s\n%s", before, after)
				}
				p.doc = d2
			}
		}
	}
	// 全部同步：每个副本按随机顺序收所有人的全部增量。
	for _, p := range reps {
		var all []Delta
		for _, q := range reps {
			all = append(all, q.out...)
		}
		rng.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		for _, dl := range all {
			if err := p.doc.ApplyDelta(dl); err != nil {
				fail("同步: %v", err)
			}
		}
	}
	var first json.RawMessage
	for i, p := range reps {
		if p.doc.pendN != 0 {
			fail("副本 %d 仍有 %d 个暂存插入", i, p.doc.pendN)
		}
		raw, err := p.doc.Materialize()
		if err != nil {
			fail("物化: %v", err)
		}
		if i == 0 {
			first = raw
			if err := validatePM(raw); err != nil {
				fail("最终结果不合法: %v\n%s", err, raw)
			}
			checkNoLoss(t, p.doc, raw)
			checkLeafCounts(t, p.doc, raw)
			continue
		}
		if string(raw) != string(first) {
			fail("副本不一致\n0: %s\n%d: %s", first, i, raw)
		}
	}
	// 规范化稳定：提交物化结果最多一次修正，第二次必须没有任何变化。
	p := reps[0]
	dl, err := p.doc.ApplyJSON(p.id, first)
	if err != nil {
		fail("回写: %v", err)
	}
	if len(dl) > 0 {
		raw2, _ := p.doc.Materialize()
		if dl2, _ := p.doc.ApplyJSON(p.id, raw2); len(dl2) > 0 {
			fail("回写不稳定\n%s", raw2)
		}
	}
}

// fuzzLocalEdit 在副本上做一次随机本地编辑。
func fuzzLocalEdit(rng *rand.Rand, p *fuzzReplica) (Delta, error) {
	raw, err := p.doc.Materialize()
	if err != nil {
		return nil, err
	}
	k := rng.Intn(10)
	if k < 5 {
		// ApplyText
		n, err := parsePM(raw)
		if err != nil {
			return nil, err
		}
		tg := flattenPM(n)
		var lens []int
		for _, lf := range tg.leaves {
			if isEditLeaf(lf.kind) {
				lens = append(lens, len(tg.leafLen(lf)))
			}
		}
		if len(lens) == 0 {
			break0 := mutateJSON(rng, parseJ(raw))
			_ = break0
			return nil, nil
		}
		li := rng.Intn(len(lens))
		l := lens[li]
		from := rng.Intn(l + 1)
		to := from
		if k < 2 && l > 0 {
			to = from + rng.Intn(l-from+1)
		}
		text := ""
		if k >= 1 {
			text = randText(rng, 1+rng.Intn(3))
		}
		if from == to && text == "" {
			return nil, nil
		}
		if k == 4 {
			marks := `[]`
			if rng.Intn(2) == 0 {
				marks = `[{"type":"italic"}]`
			}
			return p.doc.ApplyTextMarks(p.id, li, from, to, text, json.RawMessage(marks))
		}
		return p.doc.ApplyText(p.id, li, from, to, text)
	}
	root := parseJ(raw)
	for try := 0; try < 4; try++ {
		if mutateJSON(rng, root) {
			sub := dumpJ(root)
			dl, err := p.doc.ApplyJSON(p.id, sub)
			if err != nil {
				return nil, err
			}
			// 提交的内容合法时，结果的叶子数必须与提交的一致（空段落不能丢）。
			if validatePM(sub) == nil {
				out, _ := p.doc.Materialize()
				a, _ := TextLeaves(sub)
				b, _ := TextLeaves(out)
				if len(a) != len(b) {
					return nil, fmt.Errorf("提交 %d 个叶子，物化后 %d 个\n基准 %s\n提交 %s\n结果 %s", len(a), len(b), raw, sub, out)
				}
			}
			return dl, nil
		}
	}
	return nil, nil
}

// leafLen 返回叶子的 UTF-16 长度（以词元近似：测试字母表都在基本平面）。
func (t *target) leafLen(lf *tLeaf) []tTok { return lf.toks }
