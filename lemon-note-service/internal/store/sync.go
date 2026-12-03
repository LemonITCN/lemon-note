package store

// 同步相关的存储层支持（desktop.md §9.2）：
//
//   - 字段时钟：被同步的表（Table.Synced）有 clk 列，Tx.Put 逐字段比较旧行，变了的字段记当前 HLC；
//     新建的行只记 {"*": HLC}（全部字段同一时钟），之后改动的字段单独覆盖。
//   - 墓碑：被同步的表删除时把旧行与删除时钟写进 sync_tombstones（进日志），供「删除与修改并发时修改胜」与下行删除使用。
//     不用在业务表上加 deleted_at 列：comments、files、spaces 已有同名列且含义不同，而且全部查询都要改过滤条件。
//   - 块正文：blocks.data 由 crdt 列合并后物化（BlockCodec，由同步模块注入）；seq 是服务器给该块分配的序号。
//   - 同步角色：服务器（每次提交写本机表 sync_log）、副本（本地改动写 sync_dirty 外箱，进日志、崩溃不丢）、无。
//
// 合并远端改动的决策在 internal/sync 里，这里只提供读旧行、按原样写入（不改时钟、不进外箱）等原语。

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- HLC ----------

// ReplicaAlphabet 是副本 id 的字母表（小写 base32）。
const ReplicaAlphabet = "abcdefghijklmnopqrstuvwxyz234567"

// ZeroReplica 是从旧数据生成初始 CRDT 时使用的副本 id。
const ZeroReplica = "0000000000"

// NewReplicaID 返回 10 位小写 base32 随机串。
func NewReplicaID() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = ReplicaAlphabet[int(b[i])%32]
	}
	return string(b)
}

// Clock 是混合逻辑时钟。HLC 字符串 = <13 位毫秒>.<4 位十六进制计数>.<副本 id>，按字符串比较即按时间比较。
type Clock struct {
	mu      sync.Mutex
	replica string
	ms      int64
	counter int
	dirty   bool
	now     func() int64
}

func newClock(replica string, last string) *Clock {
	c := &Clock{replica: replica, now: func() int64 { return time.Now().UnixMilli() }}
	if ms, ct, _, ok := ParseHLC(last); ok {
		c.ms, c.counter = ms, ct
	}
	return c
}

// Replica 返回副本 id。
func (c *Clock) Replica() string { return c.replica }

// Now 返回一个新的、比之前发出与见过的都大的 HLC。
func (c *Clock) Now() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	wall := c.now()
	if wall > c.ms {
		c.ms, c.counter = wall, 0
	} else {
		c.counter++
		if c.counter > 0xffff {
			c.ms++
			c.counter = 0
		}
	}
	c.dirty = true
	return FormatHLC(c.ms, c.counter, c.replica)
}

// Observe 见到远端 HLC 时推进本地时钟（不超过本机时间 1 天，防止对方时钟错乱把本机拖到未来）。
func (c *Clock) Observe(h string) {
	ms, ct, _, ok := ParseHLC(h)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ms > c.now()+24*3600*1000 {
		return
	}
	if ms > c.ms || (ms == c.ms && ct > c.counter) {
		c.ms, c.counter = ms, ct
		c.dirty = true
	}
}

// Last 返回最近发出或见过的时钟（不分配新值）。
func (c *Clock) Last() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return FormatHLC(c.ms, c.counter, c.replica)
}

func (c *Clock) takeDirty() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty {
		return "", false
	}
	c.dirty = false
	return FormatHLC(c.ms, c.counter, c.replica), true
}

// FormatHLC 拼 HLC 字符串。
func FormatHLC(ms int64, counter int, replica string) string {
	return fmt.Sprintf("%013d.%04x.%s", ms, counter, replica)
}

// ParseHLC 解析 HLC 字符串。
func ParseHLC(h string) (ms int64, counter int, replica string, ok bool) {
	parts := strings.SplitN(h, ".", 3)
	if len(parts) != 3 || len(parts[0]) != 13 || len(parts[1]) != 4 {
		return 0, 0, "", false
	}
	m, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, "", false
	}
	c, err := strconv.ParseInt(parts[1], 16, 32)
	if err != nil {
		return 0, 0, "", false
	}
	return m, int(c), parts[2], true
}

// HLCMillis 返回 HLC 的毫秒部分（解析失败为 0）。
func HLCMillis(h string) int64 {
	ms, _, _, _ := ParseHLC(h)
	return ms
}

// ---------- 字段时钟 ----------

// Clk 是一行的字段时钟。
type Clk map[string]string

// ParseClk 解析 clk 列（空串或非法内容返回空表）。
func ParseClk(s string) Clk {
	c := Clk{}
	if s != "" {
		_ = json.Unmarshal([]byte(s), &c)
	}
	return c
}

// Get 返回字段的时钟（没有单独记录时取 "*"）。
func (c Clk) Get(field string) string {
	if v, ok := c[field]; ok {
		return v
	}
	return c["*"]
}

// Max 返回全部字段里最大的时钟。
func (c Clk) Max() string {
	m := ""
	for _, v := range c {
		if v > m {
			m = v
		}
	}
	return m
}

// String 编码成 JSON（键有序）。
func (c Clk) String() string {
	if len(c) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(map[string]string(c))
	return string(b)
}

// Compact 去掉与 "*" 相同的字段时钟。
func (c Clk) Compact() Clk {
	star, ok := c["*"]
	if !ok {
		return c
	}
	for k, v := range c {
		if k != "*" && v == star {
			delete(c, k)
		}
	}
	return c
}

// ---------- 块正文 CRDT ----------

// BlockCodec 是块正文 CRDT 的适配层（desktop.md §10），由 internal/sync 在初始化时注入。
// 没有注入时块正文按字段时钟整体合并（后写者胜）。crdt 列是 base64 编码的 CRDT 文档。
type BlockCodec interface {
	// New 为新建的块生成 CRDT（元素归属 replica），返回 CRDT 与物化后的块 JSON。
	New(data, replica string) (crdt, merged string, err error)
	// Edit 把块正文改成 newData：以 baseSeq 时刻（<0 表示当前）物化出的内容为基准做差异，生成 CRDT 操作应用到当前状态。
	// crdt 为空时先从 data 确定性地生成初始文档（旧数据）。返回新的 CRDT 与合并后物化的块 JSON。
	Edit(crdt, data string, baseSeq int64, newData, replica string) (newCRDT, merged string, err error)
	// Edit3 三方合并：把「baseData → newData」的改动应用到当前状态（客户端提交时带上它当时看到的内容作为基准）。
	Edit3(crdt, data, baseData, newData, replica string) (newCRDT, merged string, err error)
	// Merge 合并远端的 CRDT（全量或增量）。本地 crdt 为空时先从 data 生成初始文档（data 也为空表示本地没有这个块）。
	// 两边起源不同（各自从不同的旧数据生成）时以服务器一方为准，把另一方的改动迁移过去：server 为真表示本进程是服务器。
	Merge(crdt, data, remote string, server bool, replica string) (newCRDT, merged string, err error)
	// Stamp 给尚未编号的内容分配服务器序号 max(minSeq, 文档最大序号 + 1)（只在服务器上调用），返回新 CRDT 与块序号（文档最大序号）。
	Stamp(crdt string, minSeq int64) (stamped string, seq int64, err error)
}

var (
	codecMu sync.RWMutex
	codec   BlockCodec
)

// SetBlockCodec 注入块正文 CRDT 适配层。
func SetBlockCodec(c BlockCodec) {
	codecMu.Lock()
	codec = c
	codecMu.Unlock()
}

// Codec 返回当前的块正文适配层（可能为 nil）。
func Codec() BlockCodec {
	codecMu.RLock()
	defer codecMu.RUnlock()
	return codec
}

// ---------- 同步角色 ----------

// SyncRole 是本工作库在同步里的角色。
type SyncRole string

const (
	SyncNone    SyncRole = ""
	SyncServer  SyncRole = "server"  // 每次提交写 sync_log
	SyncReplica SyncRole = "replica" // 本地改动写 sync_dirty（外箱）
)

// SetSyncRole 设置同步角色；replica 角色会写进 meta，重新打开时自动恢复（保证离线期间的改动也进外箱）。
func (s *Store) SetSyncRole(role SyncRole) error {
	s.role.Store(string(role))
	if role == SyncServer {
		return nil
	}
	return s.PutLocal(context.Background(), "meta", Row{"id": "sync_role", "value": string(role)})
}

// SyncRole 返回当前同步角色。
func (s *Store) SyncRole() SyncRole { r, _ := s.role.Load().(string); return SyncRole(r) }

// Clock 返回本工作库的混合逻辑时钟。
func (s *Store) Clock() *Clock { return s.clock }

// ReplicaID 返回本工作库的副本 id。
func (s *Store) ReplicaID() string { return s.clock.Replica() }

func (s *Store) initSync() error {
	ctx := context.Background()
	rep, err := s.Meta(ctx, "replica_id")
	if err != nil {
		return err
	}
	if rep == "" {
		// 工作库重建（缓存目录被删）时重新生成副本 id：新 id 保证不会与以前发出的 CRDT 元素 id、HLC 撞车
		rep = NewReplicaID()
		if err := s.SetMeta(ctx, "replica_id", rep); err != nil {
			return err
		}
	}
	last, _ := s.Meta(ctx, "hlc")
	s.clock = newClock(rep, last)
	role, _ := s.Meta(ctx, "sync_role")
	s.role.Store(role)
	return nil
}

// ---------- 行读写原语 ----------

// scanRow 把一行查询结果按列类型规整成 Row。
func scanRow(t *Table, rows *sql.Rows) (Row, error) {
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	vals := make([]any, len(names))
	ptrs := make([]any, len(names))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	row := Row{}
	for i, n := range names {
		c, ok := t.Column(n)
		if !ok {
			continue
		}
		row[n] = canon(c, vals[i])
	}
	return row, nil
}

// canon 把驱动返回的值规整成 Row 约定的类型（nil、string、int64、float64、[]byte）。
func canon(c Column, v any) any {
	if v == nil {
		return nil
	}
	switch c.Type {
	case TInt, TBool:
		switch x := v.(type) {
		case int64:
			return x
		case int32:
			return int64(x)
		case int:
			return int64(x)
		case int16:
			return int64(x)
		case float64:
			return int64(x)
		case bool:
			if x {
				return int64(1)
			}
			return int64(0)
		case []byte:
			n, _ := strconv.ParseInt(string(x), 10, 64)
			return n
		case string:
			n, _ := strconv.ParseInt(x, 10, 64)
			return n
		}
	case TReal:
		switch x := v.(type) {
		case float64:
			return x
		case float32:
			return float64(x)
		case int64:
			return float64(x)
		case []byte:
			f, _ := strconv.ParseFloat(string(x), 64)
			return f
		}
	case TBlob:
		switch x := v.(type) {
		case []byte:
			return append([]byte{}, x...)
		case string:
			return []byte(x)
		}
	default:
		switch x := v.(type) {
		case string:
			return x
		case []byte:
			return string(x)
		}
	}
	return v
}

func valuesEqual(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if ab, ok := a.([]byte); ok {
		bb, ok := b.([]byte)
		return ok && bytes.Equal(ab, bb)
	}
	if _, ok := b.([]byte); ok {
		return false
	}
	return reflect.DeepEqual(a, b)
}

// LoadRow 在事务里读一整行（规整后的 Row），不存在时 ok 为假。
func (tx *Tx) LoadRow(table, id string) (Row, bool, error) {
	t, ok := TableByName(table)
	if !ok {
		return nil, false, fmt.Errorf("store: 未知的表 %s", table)
	}
	return tx.loadRow(t, id)
}

func (tx *Tx) loadRow(t *Table, id string) (Row, bool, error) {
	// 读出来要改写（合并字段时钟、CRDT）：MySQL / PostgreSQL 加行锁，防止并发事务互相覆盖（SQLite 本来就只有一个写者）
	rows, err := tx.tx.QueryContext(tx.ctx, tx.s.d.rebind("SELECT * FROM "+quoteIdent(tx.s.Engine, t.Name)+" WHERE id = ?"+tx.ForUpdate()), id)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, false, rows.Err()
	}
	row, err := scanRow(t, rows)
	if err != nil {
		return nil, false, err
	}
	return row, true, nil
}

// LoadRows 在事务里按条件读多行（规整后的 Row）。where 为空表示全表。
func (tx *Tx) LoadRows(table, where string, args ...any) ([]Row, error) {
	t, ok := TableByName(table)
	if !ok {
		return nil, fmt.Errorf("store: 未知的表 %s", table)
	}
	q := "SELECT * FROM " + quoteIdent(tx.s.Engine, t.Name)
	if where != "" {
		q += " WHERE " + where
	}
	rows, err := tx.tx.QueryContext(tx.ctx, tx.s.d.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		r, err := scanRow(t, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoadRows 在读连接上按条件读多行（规整后的 Row）。
func (s *Store) LoadRows(ctx context.Context, table, where string, args ...any) ([]Row, error) {
	t, ok := TableByName(table)
	if !ok {
		return nil, fmt.Errorf("store: 未知的表 %s", table)
	}
	q := "SELECT * FROM " + quoteIdent(s.Engine, t.Name)
	if where != "" {
		q += " WHERE " + where
	}
	rows, err := s.R.QueryContext(ctx, s.d.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		r, err := scanRow(t, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RowScope 返回一行所属的空间与页面（用于同步的权限过滤）。用户私有的行空间记作 "user:<id>"。
func RowScope(table string, row Row) (space, page string) {
	str := func(k string) string { v, _ := row[k].(string); return v }
	switch table {
	case "pages":
		return str("space_id"), str("id")
	case "blocks", "comment_threads", "comments", "page_versions":
		return "", str("page_id")
	case "databases":
		return "", str("id")
	case "db_views":
		return "", str("database_id")
	case "files", "page_shares":
		return str("space_id"), str("page_id")
	case "spaces":
		return str("id"), ""
	case "space_members":
		return str("space_id"), ""
	case "favorites", "bookmark_groups":
		return "user:" + str("user_id"), ""
	case "settings":
		id := str("id")
		if strings.HasPrefix(id, "user:") {
			if i := strings.Index(id[5:], ":"); i > 0 {
				return "user:" + id[5:5+i], ""
			}
		}
		if strings.HasPrefix(id, "space:") {
			rest := id[6:]
			if i := strings.Index(rest, ":"); i > 0 {
				return rest[:i], ""
			}
			return rest, ""
		}
		return "system", ""
	case "users":
		return "users", ""
	}
	return "", ""
}

// Tombstone 是一行被删除后的墓碑。
type Tombstone struct {
	Table   string
	ID      string
	HLC     string
	Row     Row // 删除前的完整行（含 clk、crdt），复活时作为基础
	SpaceID string
	PageID  string
	At      int64
}

func tombKey(table, id string) string { return table + ":" + id }

// LoadTombstone 读墓碑。
func (tx *Tx) LoadTombstone(table, id string) (*Tombstone, error) {
	var r struct {
		HLC     string  `db:"hlc"`
		Row     string  `db:"row_data"`
		SpaceID *string `db:"space_id"`
		PageID  *string `db:"page_id"`
		At      int64   `db:"created_at"`
	}
	err := tx.Get(&r, "SELECT hlc, row_data, space_id, page_id, created_at FROM sync_tombstones WHERE id = ?", tombKey(table, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ts := &Tombstone{Table: table, ID: id, HLC: r.HLC, At: r.At}
	if r.SpaceID != nil {
		ts.SpaceID = *r.SpaceID
	}
	if r.PageID != nil {
		ts.PageID = *r.PageID
	}
	if r.Row != "" {
		dec := json.NewDecoder(strings.NewReader(r.Row))
		dec.UseNumber()
		var m map[string]any
		if dec.Decode(&m) == nil {
			t, _ := TableByName(table)
			row := Row{}
			for k, v := range m {
				if c, ok := t.Column(k); ok {
					if nv, err := normalize(c, v); err == nil {
						row[k] = nv
					}
				}
			}
			ts.Row = row
		}
	}
	return ts, nil
}

func (tx *Tx) writeTombstone(table, id, hlc string, old Row) error {
	space, page := RowScope(table, old)
	if space == "" && page != "" {
		// 块、评论等只记了页面：顺手查出空间，页面被彻底删除之后拉取时仍能按空间判断可见性
		_ = tx.QueryRow("SELECT space_id FROM pages WHERE id = ?", page).Scan(&space)
	}
	rowJSON, _ := json.Marshal(old)
	t, _ := TableByName("sync_tombstones")
	row := Row{"id": tombKey(table, id), "t": table, "row_id": id, "hlc": hlc, "row_data": string(rowJSON),
		"space_id": nilIfEmpty(space), "page_id": nilIfEmpty(page), "created_at": time.Now().UnixMilli()}
	return tx.rawPut(t, row, false)
}

func (tx *Tx) dropTombstone(table, id string) error {
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM sync_tombstones WHERE id = ?", tombKey(table, id)).Scan(&n); err != nil || n == 0 {
		return err
	}
	if _, err := tx.tx.ExecContext(tx.ctx, tx.s.d.rebind("DELETE FROM sync_tombstones WHERE id = ?"), tombKey(table, id)); err != nil {
		return err
	}
	tx.record(Op{T: "sync_tombstones", O: "del", ID: tombKey(table, id)})
	return nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// rawPut 按原样写一整行并记进日志（缺的列取零值）。
func (tx *Tx) rawPut(t *Table, row Row, merged bool) error {
	cols, vals, clean, err := normalizeRow(t, row, false)
	if err != nil {
		return err
	}
	if _, err := tx.tx.ExecContext(tx.ctx, tx.s.d.rebind(tx.s.d.upsert(t, cols)), vals...); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", t.Name, err)
	}
	if t.Journaled {
		id := clean["id"].(string)
		tx.record(Op{T: t.Name, O: "put", ID: id, Row: clean})
		if t.Synced {
			tx.markOp(t.Name, id, merged, clean, "")
		}
	}
	return nil
}

// markOp 记下本事务里同步表行的来源（是否来自远端合并）与所属范围，提交时写 sync_log / sync_dirty。
func (tx *Tx) markOp(table, id string, merged bool, row Row, delHLC string) {
	if tx.syncInfo == nil {
		tx.syncInfo = map[string]*opSync{}
	}
	space, page := RowScope(table, row)
	if space == "" && page != "" && delHLC != "" {
		_ = tx.QueryRow("SELECT space_id FROM sync_tombstones WHERE id = ?", tombKey(table, id)).Scan(&space)
	}
	key := table + "\x00" + id
	fields := tx.nextFields
	tx.nextFields = nil
	if fields == nil {
		fields = []string{"*"}
	}
	info := &opSync{merged: merged, space: space, page: page, del: delHLC}
	if prev := tx.syncInfo[key]; prev != nil && !merged && !prev.merged && delHLC == "" {
		info.fields = mergeFields(prev.fields, fields)
	} else {
		info.fields = mergeFields(nil, fields)
	}
	tx.syncInfo[key] = info
}

type opSync struct {
	merged      bool
	space, page string
	del         string
	fields      []string // 本地改了哪些字段（"*" 表示整行，新建或复写）
}

// mergeFields 合并字段集合（有 "*" 就只剩 "*"）。
func mergeFields(a, b []string) []string {
	set := map[string]bool{}
	for _, f := range append(append([]string{}, a...), b...) {
		if f == "*" {
			return []string{"*"}
		}
		set[f] = true
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// ---------- 本地写入 ----------

// managedCols 是写入时由存储层维护的列（调用方给的值会被忽略或按规则处理）。
func managedCol(t *Table, c string) bool {
	if c == "clk" {
		return true
	}
	return t.Name == "blocks" && (c == "crdt" || c == "seq")
}

func (tx *Tx) putSynced(t *Table, row Row) error {
	id, _ := row["id"].(string)
	if id == "" {
		return fmt.Errorf("store: 写入 %s 缺少 id", t.Name)
	}
	old, exists, err := tx.loadRow(t, id)
	if err != nil {
		return err
	}
	in := Row{}
	for k, v := range row {
		in[k] = v
	}
	// 托管列先取旧值
	for _, c := range t.Columns {
		if managedCol(t, c.Name) {
			if exists {
				in[c.Name] = old[c.Name]
			} else {
				in[c.Name] = zeroFor(c)
			}
		}
	}
	suppliedCRDT := false
	if t.Name == "blocks" {
		if v, ok := row["crdt"].(string); ok && exists && v != "" && v != old["crdt"] {
			in["crdt"] = v
			suppliedCRDT = true
			if sq, ok := toInt64(row["seq"]); ok {
				in["seq"] = sq
			}
		}
	}
	_, _, clean, err := normalizeRow(t, in, true)
	if err != nil {
		return err
	}
	var changed []string
	for _, c := range t.Columns {
		if c.Name == "id" || managedCol(t, c.Name) {
			continue
		}
		if !exists || !valuesEqual(old[c.Name], clean[c.Name]) {
			changed = append(changed, c.Name)
		}
	}
	if exists && len(changed) == 0 && !suppliedCRDT {
		return nil
	}
	role := tx.s.SyncRole()
	if t.Name == "blocks" {
		if err := tx.blockCRDT(old, exists, clean, suppliedCRDT, role); err != nil {
			return err
		}
	}
	h := tx.s.clock.Now()
	var clk Clk
	if !exists {
		clk = Clk{"*": h}
	} else {
		oc, _ := old["clk"].(string)
		clk = ParseClk(oc)
		for _, c := range changed {
			clk[c] = h
		}
		if suppliedCRDT {
			clk["data"] = h
		}
	}
	clean["clk"] = clk.Compact().String()
	if !exists {
		if err := tx.dropTombstone(t.Name, id); err != nil {
			return err
		}
	} else {
		if suppliedCRDT {
			changed = append(changed, "data")
		}
		tx.nextFields = changed
	}
	return tx.rawPut(t, clean, false)
}

// blockCRDT 维护块的 crdt 与 seq（desktop.md §9.7、§10）：
//   - 新建的块：用 New 生成 CRDT（之后两端交换的都是同一个起源的增量）；
//   - 正文变了而调用方没有给新的 CRDT：用「物化当前 → 差异 → CRDT 操作」得到新 CRDT（智能体、MCP、导入、整块替换都走这里）；
//   - 服务器上 CRDT 有新内容时分配新序号并给新内容编号。
func (tx *Tx) blockCRDT(old Row, exists bool, clean Row, supplied bool, role SyncRole) error {
	cd := Codec()
	if cd == nil {
		if !exists {
			clean["crdt"], clean["seq"] = "", int64(0)
		}
		return nil
	}
	newData, _ := clean["data"].(string)
	crdt, _ := clean["crdt"].(string)
	switch {
	case !exists:
		nc, merged, err := cd.New(newData, tx.s.clock.Replica())
		if err != nil {
			return fmt.Errorf("生成块正文 CRDT 失败: %w", err)
		}
		crdt = nc
		clean["data"], clean["seq"] = merged, int64(0)
	case !supplied:
		oldData, _ := old["data"].(string)
		if oldData == newData {
			return nil
		}
		oc, _ := old["crdt"].(string)
		nc, merged, err := cd.Edit(oc, oldData, -1, newData, tx.s.clock.Replica())
		if err != nil {
			return fmt.Errorf("块正文合并失败: %w", err)
		}
		crdt = nc
		clean["data"] = merged
	}
	clean["crdt"] = crdt
	if role == SyncServer {
		seq, _ := toInt64(clean["seq"])
		if exists {
			if s0, _ := toInt64(old["seq"]); s0 > seq {
				seq = s0
			}
		}
		st, ns, err := cd.Stamp(crdt, seq+1)
		if err != nil {
			return err
		}
		clean["crdt"], clean["seq"] = st, ns
	}
	return nil
}

func (tx *Tx) deleteSynced(t *Table, id string, hint Row) error {
	old, exists, err := tx.loadRow(t, id)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	h := tx.s.clock.Now()
	if err := tx.writeTombstone(t.Name, id, h, old); err != nil {
		return err
	}
	if _, err := tx.tx.ExecContext(tx.ctx, tx.s.d.rebind("DELETE FROM "+quoteIdent(tx.s.Engine, t.Name)+" WHERE id = ?"), id); err != nil {
		return err
	}
	if hint == nil {
		hint = Row{}
	}
	if p, ok := old["page_id"]; ok {
		if _, has := hint["page_id"]; !has {
			hint["page_id"] = p
		}
	}
	tx.record(Op{T: t.Name, O: "del", ID: id, Row: hint})
	tx.markOp(t.Name, id, false, old, h)
	return nil
}

// ---------- 合并原语（只给 internal/sync 用） ----------

// PutMerged 按原样写入合并后的一整行（调用方负责 clk 与 crdt），不改时钟、不进副本外箱；会清掉同 id 的墓碑。
func (tx *Tx) PutMerged(table string, row Row) error {
	t, ok := TableByName(table)
	if !ok || !t.Synced {
		return fmt.Errorf("store: %s 不是同步表", table)
	}
	id, _ := row["id"].(string)
	if id == "" {
		return fmt.Errorf("store: 写入 %s 缺少 id", table)
	}
	if c, ok := row["clk"].(string); ok {
		for _, v := range ParseClk(c) {
			tx.s.clock.Observe(v)
		}
	}
	if err := tx.dropTombstone(table, id); err != nil {
		return err
	}
	return tx.rawPut(t, row, true)
}

// DeleteMerged 执行远端的删除：写墓碑（时钟用远端的）、删行，不进副本外箱。
func (tx *Tx) DeleteMerged(table, id, hlc string) error {
	t, ok := TableByName(table)
	if !ok || !t.Synced {
		return fmt.Errorf("store: %s 不是同步表", table)
	}
	tx.s.clock.Observe(hlc)
	old, exists, err := tx.loadRow(t, id)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if err := tx.writeTombstone(table, id, hlc, old); err != nil {
		return err
	}
	if _, err := tx.tx.ExecContext(tx.ctx, tx.s.d.rebind("DELETE FROM "+quoteIdent(tx.s.Engine, table)+" WHERE id = ?"), id); err != nil {
		return err
	}
	hint := Row{}
	if p, ok := old["page_id"]; ok {
		hint["page_id"] = p
	}
	tx.record(Op{T: table, O: "del", ID: id, Row: hint})
	tx.markOp(table, id, true, old, hlc)
	return nil
}

// Touch 把一行按原样重写一次，当作本地改动（副本角色下进外箱）。用于托管上传与「修改胜」时补推。
func (tx *Tx) Touch(table, id string) error {
	t, ok := TableByName(table)
	if !ok || !t.Synced {
		return fmt.Errorf("store: %s 不是同步表", table)
	}
	row, exists, err := tx.loadRow(t, id)
	if err != nil || !exists {
		return err
	}
	return tx.rawPut(t, row, false)
}

// PurgeLocal 从本机副本里清掉一行（按需缓存淘汰、权限收回、重置对账），不写墓碑、不进外箱。
func (tx *Tx) PurgeLocal(table, id string) error {
	t, ok := TableByName(table)
	if !ok {
		return fmt.Errorf("store: 未知的表 %s", table)
	}
	old, exists, err := tx.loadRow(t, id)
	if err != nil || !exists {
		return err
	}
	if _, err := tx.tx.ExecContext(tx.ctx, tx.s.d.rebind("DELETE FROM "+quoteIdent(tx.s.Engine, table)+" WHERE id = ?"), id); err != nil {
		return err
	}
	hint := Row{}
	if p, ok := old["page_id"]; ok {
		hint["page_id"] = p
	}
	if t.Journaled {
		tx.record(Op{T: table, O: "del", ID: id, Row: hint})
		if t.Synced {
			tx.markOp(table, id, true, old, "")
		}
	}
	return nil
}

// ---------- 提交时的同步记录 ----------

// syncOnCommit 在分配好序号之后、写外箱之前调用：服务器写 sync_log，副本把本地改动写进 sync_dirty。
func (tx *Tx) syncOnCommit(seq int64) error {
	if h, ok := tx.s.clock.takeDirty(); ok {
		if err := tx.putLocalTx("meta", Row{"id": "hlc", "value": h}); err != nil {
			return err
		}
	}
	role := tx.s.SyncRole()
	if role == SyncNone {
		return nil
	}
	n := len(tx.ops)
	for i := 0; i < n; i++ {
		op := tx.ops[i]
		t, ok := TableByName(op.T)
		if !ok || !t.Synced {
			continue
		}
		info := tx.syncInfo[op.T+"\x00"+op.ID]
		if info == nil {
			space, page := RowScope(op.T, op.Row)
			info = &opSync{space: space, page: page}
		}
		switch role {
		case SyncServer:
			if err := tx.putLocalTx("sync_log", Row{"id": op.T + ":" + op.ID, "sseq": seq, "t": op.T, "row_id": op.ID,
				"space_id": info.space, "page_id": info.page}); err != nil {
				return err
			}
		case SyncReplica:
			if info.merged || t.SyncDown {
				continue
			}
			if err := tx.markDirty(op.T, op.ID, seq, seq*DirtyOrderScale+int64(i), info); err != nil {
				return err
			}
		}
	}
	return nil
}

// DirtyOrderScale：外箱的顺序键 = 提交序号 × DirtyOrderScale + 事务内序号（同一事务里上级先于下级）。
const DirtyOrderScale = 1_000_000

func (tx *Tx) markDirty(table, id string, seq, order int64, info *opSync) error {
	key := table + ":" + id
	first := order
	fields := info.fields
	var prev struct {
		First  int64  `db:"first_seq"`
		Fields string `db:"fields"`
		Del    string `db:"del"`
	}
	if err := tx.Get(&prev, "SELECT first_seq, fields, del FROM sync_dirty WHERE id = ?", key); err == nil {
		if prev.First > 0 {
			first = prev.First
		}
		if info.del == "" && prev.Del == "" {
			var pf []string
			_ = json.Unmarshal([]byte(prev.Fields), &pf)
			fields = mergeFields(pf, fields)
		} else if info.del == "" {
			fields = []string{"*"} // 删了又建
		}
	}
	if info.del != "" {
		fields = []string{}
	}
	fj, _ := json.Marshal(fields)
	t, _ := TableByName("sync_dirty")
	return tx.rawPut(t, Row{"id": key, "t": table, "row_id": id, "gen": seq, "first_seq": first, "del": info.del,
		"page_id": nilIfEmpty(info.page), "fields": string(fj), "created_at": time.Now().UnixMilli()}, false)
}

// putLocalTx 在事务里写本机表（不进日志）。
func (tx *Tx) putLocalTx(table string, row Row) error {
	t, _ := TableByName(table)
	cols, vals, _, err := normalizeRow(t, row, false)
	if err != nil {
		return err
	}
	_, err = tx.tx.ExecContext(tx.ctx, tx.s.d.rebind(tx.s.d.upsert(t, cols)), vals...)
	return err
}

// PutLocal 在事务里写本机表的一整行（upsert）。
func (tx *Tx) PutLocal(table string, row Row) error {
	t, ok := TableByName(table)
	if !ok || t.Journaled {
		return fmt.Errorf("store: PutLocal 只能写本机表，%s 不是", table)
	}
	return tx.putLocalTx(table, row)
}

// SyncedTables 返回参与同步的表。
func SyncedTables() []*Table {
	var out []*Table
	for _, t := range Tables {
		if t.Synced {
			out = append(out, t)
		}
	}
	return out
}

// ReplicaID 返回本工作库的副本 id（事务内用）。
func (tx *Tx) ReplicaID() string { return tx.s.clock.Replica() }

// ForUpdate 返回「读出来要改写」时追加的行锁子句（MySQL / PostgreSQL 为 " FOR UPDATE"，SQLite 为空）。
func (tx *Tx) ForUpdate() string {
	if tx.s.Engine == SQLite {
		return ""
	}
	return " FOR UPDATE"
}
