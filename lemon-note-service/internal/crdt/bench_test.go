package crdt

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// bigDoc 生成约 n 字的块：一个列表，每项约 100 字，带少量格式。
func bigDoc(n int) json.RawMessage {
	rng := rand.New(rand.NewSource(1))
	var items []string
	for c := 0; c < n; c += 100 {
		t := randText(rng, 100)
		rs := []rune(t)
		items = append(items, fmt.Sprintf(`{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":%q},{"type":"text","text":%q,"marks":[{"type":"bold"}]},{"type":"text","text":%q}]}]}`,
			string(rs[:40]), string(rs[40:60]), string(rs[60:])))
	}
	return json.RawMessage(`{"type":"bulletList","attrs":{"id":"b"},"content":[` + strings.Join(items, ",") + `]}`)
}

// bigPara 生成一个约 n 字的段落块。
func bigPara(n int) json.RawMessage {
	rng := rand.New(rand.NewSource(2))
	return json.RawMessage(fmt.Sprintf(`{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":%q}]}`, randText(rng, n)))
}

func BenchmarkKeystroke10kList(b *testing.B) {
	d, _ := FromPM(bigDoc(10000))
	rng := rand.New(rand.NewSource(3))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		leaf := rng.Intn(100)
		if _, err := d.ApplyText("aaaaaaaaaa", leaf, 50, 50, "x"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkKeystroke10kPara(b *testing.B) {
	d, _ := FromPM(bigPara(10000))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := d.ApplyText("aaaaaaaaaa", 0, 5000, 5000, "x"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMerge1000(b *testing.B) {
	base, _ := FromPM(bigDoc(10000))
	src := base.Clone()
	rng := rand.New(rand.NewSource(4))
	var deltas []Delta
	for i := 0; i < 1000; i++ {
		f := rng.Intn(40)
		dl, err := src.ApplyText("bbbbbbbbbb", rng.Intn(100), f, f+rng.Intn(3), "y")
		if err != nil {
			b.Fatal(err)
		}
		deltas = append(deltas, dl)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := base.Clone()
		for _, dl := range deltas {
			if err := d.ApplyDelta(dl); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkMaterialize10k(b *testing.B) {
	d, _ := FromPM(bigDoc(10000))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Materialize()
	}
}

func BenchmarkApplyJSON10k(b *testing.B) {
	d, _ := FromPM(bigDoc(10000))
	raw, _ := d.Materialize()
	s := string(raw)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// 改一个字
		j := strings.Index(s, `"text":"`) + 9
		s2 := s[:j] + "Z" + s[j:]
		if _, err := d.ApplyJSON("aaaaaaaaaa", json.RawMessage(s2)); err != nil {
			b.Fatal(err)
		}
		s = s2
	}
}

func TestEncodedSize(t *testing.T) {
	for _, raw := range []json.RawMessage{bigDoc(10000), bigPara(10000)} {
		d, _ := FromPM(raw)
		m, _ := d.Materialize()
		e := d.Encode()
		t.Logf("物化 %d 字节，编码 %d 字节，比例 %.2f", len(m), len(e), float64(len(e))/float64(len(m)))
		if len(e) > 3*len(m) {
			t.Fatalf("编码过大")
		}
	}
}
