// Package sync 实现原生客户端的同步协议（docs/desktop.md §9）的服务端部分：
// hello / pull / push / blobs 接口、WebSocket 的 sync.poke、块 CRDT 直推与在线状态转发。
// 客户端同步引擎在子包 client 里；行级合并逻辑（字段时钟 + 块 CRDT）服务端与客户端共用本包的 Merge。
//
// 状态型复制：每个被同步的行独立合并（字段级最后写入者胜 + 块正文 CRDT），合并满足交换律、结合律、幂等，
// 所以推送 / 拉取的顺序、重复、中断都不影响最终结果。服务器是协调者，客户端只和服务器同步。
package sync

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// Protocol 是同步协议版本。
const Protocol = 1

// Change 是一行的同步变化（desktop.md §9.4）。
//
//	{"t":"pages","id":"…","row":{字段:值…},"clk":{字段:HLC…},"sseq":123}
//	{"t":"blocks","id":"…","row":{…},"clk":{…},"crdt":"<base64>"}
//	{"t":"pages","id":"…","del":"HLC"}
type Change struct {
	T    string         `json:"t"`
	ID   string         `json:"id"`
	Row  map[string]any `json:"row,omitempty"`
	Clk  store.Clk      `json:"clk,omitempty"`
	CRDT string         `json:"crdt,omitempty"`
	Del  string         `json:"del,omitempty"`
	SSeq int64          `json:"sseq,omitempty"`
}

// 不随行下发的列（各表的敏感字段）；客户端没有的列合并时取零值。
var wireDrop = map[string]map[string]bool{
	"users": {"password_hash": true, "totp_secret": true, "recovery_codes": true, "email": true, "prefs": true,
		"totp_enabled": true, "password_changed_at": true, "last_login_at": true},
	"page_shares": {"password_hash": true},
}

// ChangeFromRow 把一行转成变化（row 里不含 clk、crdt）。
func ChangeFromRow(table string, row store.Row, sseq int64) Change {
	ch := Change{T: table, SSeq: sseq, Row: map[string]any{}}
	ch.ID, _ = row["id"].(string)
	drop := wireDrop[table]
	for k, v := range row {
		switch {
		case k == "clk":
			s, _ := v.(string)
			ch.Clk = store.ParseClk(s)
		case k == "crdt" && table == "blocks":
			ch.CRDT, _ = v.(string)
		case drop[k]:
		default:
			ch.Row[k] = v
		}
	}
	return ch
}

// DecodeChanges 解析一批变化（数字保留为 json.Number，避免大整数丢精度）。
func DecodeChanges(data []byte) ([]Change, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out []Change
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// buildClk 把逐字段时钟压缩成 clk：出现最多的值记为 "*"，其余单独记。
func buildClk(fields map[string]string) store.Clk {
	count := map[string]int{}
	for _, v := range fields {
		count[v]++
	}
	star, best := "", -1
	keys := make([]string, 0, len(count))
	for k := range count {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if count[k] > best {
			star, best = k, count[k]
		}
	}
	c := store.Clk{}
	if star != "" {
		c["*"] = star
	}
	for f, v := range fields {
		if v != star {
			c[f] = v
		}
	}
	return c
}
