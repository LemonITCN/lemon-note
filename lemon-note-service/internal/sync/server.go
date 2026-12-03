package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/realtime"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/settings"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/web"
	"github.com/go-chi/chi/v5"
)

// 限制
const (
	MaxPushChanges = 2000
	MaxPushBytes   = 8 << 20
	DefaultPull    = 1000
	MaxPull        = 5000
	pullBytes      = 8 << 20
	// TombstoneRetain 墓碑保留期：超过后由服务器清理，离线更久的客户端整体重新同步。
	TombstoneRetainDays = 90
)

// Deps 是服务端同步需要的依赖。
type Deps struct {
	Store    *store.Store
	Cat      *catalog.Catalog
	Hub      *realtime.Hub
	Dir      *datadir.Dir
	CacheDir string
	Settings *settings.Service
	Web      *web.Server
	Log      *slog.Logger
}

// Service 是服务端同步。
type Service struct {
	Deps
	epochMu     gosync.Mutex
	epoch       string
	presence    *presenceHub
	uploadLocks gosync.Map // 半截文件路径 → *sync.Mutex
}

// New 创建服务端同步：把工作库设为服务器角色（每次提交写 sync_log），注册 WebSocket 消息与提交订阅。
func New(d Deps) (*Service, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	s := &Service{Deps: d}
	// 桌面核心里的副本引擎（以及托管后的本地仓库）是副本角色：不改成服务器角色
	if d.Store.SyncRole() != store.SyncReplica {
		if err := d.Store.SetSyncRole(store.SyncServer); err != nil {
			return nil, err
		}
	}
	ctx := context.Background()
	ep, err := d.Store.Meta(ctx, "sync_epoch")
	if err != nil {
		return nil, err
	}
	if ep == "" {
		// sync_log 是本机表：工作库重建后它是空的，换一个纪元让所有客户端整体重新同步
		ep = strings.ToLower(ids.RandomToken(8))
		if err := d.Store.SetMeta(ctx, "sync_epoch", ep); err != nil {
			return nil, err
		}
	}
	s.epoch = ep
	s.presence = newPresenceHub(s)
	if d.Hub != nil {
		d.Store.Subscribe(s.onCommit)
		d.Hub.OnClose(s.presence.connClosed)
	}
	if d.Web != nil {
		d.Web.WSHandlers["sync.sub"] = func(c *realtime.Conn, _ []byte) { c.SetFlag("sync", true) }
		d.Web.WSHandlers["presence"] = s.presence.onMessage
	}
	return s, nil
}

// Close 停止后台协程。
func (s *Service) Close() { s.presence.stop() }

// Mount 注册路由（在需要登录的路由组里）。
func (s *Service) Mount(ws *web.Server, r chi.Router) {
	r.Post("/api/sync/hello", ws.H(s.handleHello))
	r.Post("/api/sync/pull", ws.H(s.handlePull))
	r.Post("/api/sync/push", ws.H(s.handlePush))
	r.Get("/api/sync/blobs/missing", ws.H(s.handleMissing))
	r.Post("/api/sync/blobs/missing", ws.H(s.handleMissing))
	r.Get("/api/sync/blobs/{sha}", ws.H(s.handleGetBlob))
	r.Head("/api/sync/blobs/{sha}", ws.H(s.handleHeadBlob))
	r.Put("/api/sync/blobs/{sha}", ws.H(s.handlePutBlob))
}

// ---------- hello ----------

func (s *Service) handleHello(w http.ResponseWriter, r *http.Request) error {
	a := web.AuthOf(r)
	var in struct {
		Replica    string `json:"replica"`
		DeviceName string `json:"device_name"`
		Protocol   int    `json:"protocol"`
	}
	if err := web.ReadJSONLimit(r, &in, 16<<10); err != nil {
		return err
	}
	if in.Protocol > Protocol {
		return &web.APIError{Status: 400, Code: "version_unsupported", Message: "客户端的同步协议比服务器新，请升级服务器"}
	}
	u := a.User
	return web.OK(w, map[string]any{
		"server_replica": s.Store.ReplicaID(), "server_hlc": s.Store.Clock().Now(), "protocol": Protocol,
		"user":     map[string]any{"id": u.ID, "username": u.Username, "display_name": u.DisplayName, "avatar": u.Avatar, "role": u.Role, "locale": u.Locale},
		"features": []string{"crdt", "presence", "blobs_resume", "ondemand", "tombstones"},
		"epoch":    s.curEpoch(), "version": version.Version, "codec": store.Codec() != nil,
	})
}

// ---------- 可见范围 ----------

// viewer 是一次拉取 / 推送里的用户视角（权限判断都经过 catalog，与 spec §7 一致）。
type viewer struct {
	s        *Service
	user     *model.User
	spaces   []string // 令牌限定的空间
	canWrite bool
	co       map[string]bool
	ondemand bool
	cached   map[string]bool
}

func (s *Service) viewerOf(r *http.Request) *viewer {
	a := web.AuthOf(r)
	return &viewer{s: s, user: a.User, spaces: a.Spaces, canWrite: a.CanWrite}
}

func (v *viewer) spaceAllowed(space string) bool {
	return len(v.spaces) == 0 || space == "" || slices.Contains(v.spaces, space)
}

// rowRole 返回用户对一行的角色（考虑令牌的空间限定与只读）。
func (v *viewer) rowRole(space, page string, overlay map[string]catalog.PendingPage) string {
	if page != "" {
		if pm, ok := v.s.Cat.Page(page); ok {
			space = pm.SpaceID
		} else if pp, ok := overlay[page]; ok {
			space = pp.SpaceID
		}
	}
	if !strings.HasPrefix(space, "user:") && !v.spaceAllowed(space) {
		return model.RoleNone
	}
	role := v.s.Cat.SyncRowRole(v.user.ID, space, page, overlay)
	if !v.canWrite && model.RoleAtLeast(role, model.RoleCommenter) {
		role = model.RoleViewer
	}
	return role
}

// contentPage 返回内容行所属的页面（按需缓存模式据此过滤）；不是内容行返回空串。
func contentPage(table string, row store.Row) string {
	switch table {
	case "blocks", "comment_threads", "comments", "files":
		return str(row["page_id"])
	case "pages":
		return str(row["database_id"]) // 数据库的行随数据库页面一起缓存
	}
	return ""
}

// visible 判断一行是否下发给该用户。
func (v *viewer) visible(table string, row store.Row) bool {
	switch table {
	case "page_versions":
		return false // 历史版本按需走接口取
	case "users":
		if v.co == nil {
			v.co = v.s.Cat.CoMembers(v.user.ID)
		}
		return v.co[str(row["id"])]
	case "favorites", "bookmark_groups":
		return str(row["user_id"]) == v.user.ID
	case "page_shares":
		if str(row["user_id"]) == v.user.ID && str(row["kind"]) == model.ShareUser {
			return true
		}
		return model.RoleAtLeast(v.rowRole("", str(row["page_id"]), nil), model.RoleManager)
	}
	space, page := store.RowScope(table, row)
	if table == "settings" && space == "system" {
		return false
	}
	if v.rowRole(space, page, nil) == model.RoleNone {
		return false
	}
	if v.ondemand {
		if cp := contentPage(table, row); cp != "" && !v.cached[cp] {
			return false
		}
	}
	return true
}

// wire 把行转成下发的变化（按权限去掉敏感字段）。
func (v *viewer) wire(table string, row store.Row, sseq int64) Change {
	ch := ChangeFromRow(table, row, sseq)
	switch table {
	case "page_shares":
		if !model.RoleAtLeast(v.rowRole("", str(row["page_id"]), nil), model.RoleManager) {
			delete(ch.Row, "token")
		}
	case "users":
		if str(row["id"]) != v.user.ID {
			delete(ch.Row, "locale")
		}
	}
	return ch
}

// scope 是用户当前可见的范围：所在空间与分享给他的页面。
type scope struct {
	Spaces []string `json:"spaces"`
	Pages  []string `json:"pages"`
}

func (v *viewer) currentScope() scope {
	sc := scope{Spaces: []string{}, Pages: []string{}}
	for _, sp := range v.s.Cat.VisibleSpaces(v.user.ID) {
		if v.spaceAllowed(sp.ID) {
			sc.Spaces = append(sc.Spaces, sp.ID)
		}
	}
	for _, pid := range v.s.Cat.SharedRoots(v.user.ID) {
		if pm, ok := v.s.Cat.Page(pid); ok && v.spaceAllowed(pm.SpaceID) {
			sc.Pages = append(sc.Pages, pid)
		}
	}
	return sc
}

// ---------- 游标 ----------

// 游标是不透明字符串：增量为 "<纪元>.<sseq>"，整体重新同步进行中为 "<纪元>.r.<起点 sseq>.<表序号>.<上一个 id>"。
type cursor struct {
	epoch   string
	sseq    int64
	reset   bool
	resetAt int64
	table   int
	after   string
}

func (c cursor) String() string {
	if c.reset {
		return fmt.Sprintf("%s.r.%d.%d.%s", c.epoch, c.resetAt, c.table, c.after)
	}
	return fmt.Sprintf("%s.%d", c.epoch, c.sseq)
}

func parseCursor(raw json.RawMessage) (cursor, bool) {
	var sv string
	if err := json.Unmarshal(raw, &sv); err != nil {
		return cursor{}, false
	}
	parts := strings.SplitN(sv, ".", 5)
	if len(parts) == 2 {
		n, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return cursor{}, false
		}
		return cursor{epoch: parts[0], sseq: n}, true
	}
	if len(parts) == 5 && parts[1] == "r" {
		at, err1 := strconv.ParseInt(parts[2], 10, 64)
		ti, err2 := strconv.Atoi(parts[3])
		if err1 != nil || err2 != nil {
			return cursor{}, false
		}
		return cursor{epoch: parts[0], reset: true, resetAt: at, table: ti, after: parts[4]}, true
	}
	return cursor{}, false
}

// ---------- pull ----------

type pullReq struct {
	Cursor json.RawMessage `json:"cursor"`
	Limit  int             `json:"limit"`
	Pages  []string        `json:"pages"`
	Mode   string          `json:"mode"`   // full | ondemand
	Cached []string        `json:"cached"` // 按需缓存模式：已缓存的页面
	Scope  *scope          `json:"scope"`  // 客户端现有的范围，用于算出被收回的
	Rows   []RowRef        `json:"rows"`   // 取指定行的当前状态（客户端被拒收后用服务器的版本覆盖本地）
}

// RowRef 指一行。
type RowRef struct {
	T  string `json:"t"`
	ID string `json:"id"`
}

type revoked struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type pullResp struct {
	Changes []Change  `json:"changes"`
	Cursor  string    `json:"cursor"`
	More    bool      `json:"more"`
	Reset   bool      `json:"reset,omitempty"`
	Revoked []revoked `json:"revoked,omitempty"`
	Scope   scope     `json:"scope"`
	HLC     string    `json:"server_hlc"`
	Missing []RowRef  `json:"missing,omitempty"` // rows 里服务器上没有或看不到的
}

// pullTables 是整体重新同步时扫描的表，上级在前（页面先于块、数据库先于视图）。
var pullTables = []string{"users", "spaces", "space_members", "settings", "pages", "databases", "db_views", "page_shares",
	"favorites", "bookmark_groups", "blocks", "comment_threads", "comments", "files"}

func (s *Service) handlePull(w http.ResponseWriter, r *http.Request) error {
	var in pullReq
	if err := web.ReadJSONLimit(r, &in, 16<<20); err != nil {
		return err
	}
	v := s.viewerOf(r)
	if in.Mode == "ondemand" {
		v.ondemand = true
		v.cached = map[string]bool{}
		for _, p := range in.Cached {
			v.cached[p] = true
		}
		for _, p := range in.Pages {
			v.cached[p] = true
		}
	}
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultPull
	}
	if limit > MaxPull {
		limit = MaxPull
	}
	ctx := r.Context()
	out := &pullResp{Changes: []Change{}, Scope: v.currentScope()}
	if in.Scope != nil {
		cur := map[string]bool{}
		for _, x := range out.Scope.Spaces {
			cur["s:"+x] = true
		}
		for _, x := range out.Scope.Pages {
			cur["p:"+x] = true
		}
		for _, x := range in.Scope.Spaces {
			if !cur["s:"+x] {
				out.Revoked = append(out.Revoked, revoked{Kind: "space", ID: x})
			}
		}
		for _, x := range in.Scope.Pages {
			if !cur["p:"+x] {
				// 页面本身还能读（例如被加进了空间）就不算收回
				if pm, ok := s.Cat.Page(x); ok && v.rowRole(pm.SpaceID, x, nil) != model.RoleNone {
					continue
				}
				out.Revoked = append(out.Revoked, revoked{Kind: "page", ID: x})
			}
		}
	}
	if len(in.Rows) > 0 {
		if len(in.Rows) > MaxPushChanges {
			return web.Bad("一次最多取 2000 行")
		}
		v.ondemand = false
		for _, ref := range in.Rows {
			got := false
			if t, ok := store.TableByName(ref.T); ok && t.Synced {
				rows, err := s.Store.LoadRows(ctx, ref.T, "id = ?", ref.ID)
				if err != nil {
					return err
				}
				if len(rows) == 1 && v.visible(ref.T, rows[0]) {
					out.Changes = append(out.Changes, v.wire(ref.T, rows[0], 0))
					got = true
				}
			}
			if !got {
				out.Missing = append(out.Missing, ref)
			}
		}
		out.Cursor = trimQuotes(in.Cursor)
		out.HLC = s.Store.Clock().Last()
		return web.OK(w, out)
	}
	if len(in.Pages) > 0 {
		// 按需缓存：拉指定页面的全部内容，游标不变
		if err := s.pullPages(ctx, v, in.Pages, out); err != nil {
			return err
		}
		out.Cursor = trimQuotes(in.Cursor)
		out.HLC = s.Store.Clock().Last()
		return web.OK(w, out)
	}
	c, ok := parseCursor(in.Cursor)
	floor := s.floor(ctx)
	s.refreshEpoch(ctx)
	if !ok || c.epoch != s.curEpoch() || (!c.reset && c.sseq < floor) {
		seq, err := s.maxSSeq(ctx)
		if err != nil {
			return err
		}
		c = cursor{epoch: s.curEpoch(), reset: true, resetAt: seq}
		out.Reset = true
	}
	var err error
	if c.reset {
		err = s.pullReset(ctx, v, &c, limit, out)
	} else {
		err = s.pullLog(ctx, v, &c, limit, out)
	}
	if err != nil {
		return err
	}
	out.Cursor = c.String()
	out.HLC = s.Store.Clock().Last()
	return web.OK(w, out)
}

func trimQuotes(raw json.RawMessage) string {
	var sv string
	if json.Unmarshal(raw, &sv) == nil {
		return sv
	}
	return string(raw)
}

// refreshEpoch 重新读纪元（运维清空同步日志时改 meta.sync_epoch 即可让客户端整体重新同步）。
func (s *Service) refreshEpoch(ctx context.Context) {
	if ep, err := s.Store.Meta(ctx, "sync_epoch"); err == nil && ep != "" {
		s.epochMu.Lock()
		s.epoch = ep
		s.epochMu.Unlock()
	}
}

func (s *Service) floor(ctx context.Context) int64 {
	v, _ := s.Store.Meta(ctx, "sync_floor")
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func (s *Service) maxSSeq(ctx context.Context) (int64, error) {
	return s.Store.Seq(ctx)
}

func approxSize(ch Change) int {
	n := len(ch.CRDT) + 64
	for k, v := range ch.Row {
		n += len(k) + 8
		switch x := v.(type) {
		case string:
			n += len(x)
		case []byte:
			n += len(x) * 4 / 3
		}
	}
	return n
}

// pullReset 整体重新同步：按表、按 id 扫描当前状态。扫描完再从起点 sseq 接着走增量日志。
func (s *Service) pullReset(ctx context.Context, v *viewer, c *cursor, limit int, out *pullResp) error {
	size := 0
	for c.table < len(pullTables) {
		table := pullTables[c.table]
		where := "id > ?"
		args := []any{c.after}
		if v.ondemand {
			switch table {
			case "blocks", "comment_threads", "comments", "files":
				if len(v.cached) == 0 {
					c.table++
					c.after = ""
					continue
				}
			}
		}
		rows, err := s.Store.LoadRows(ctx, table, where+" ORDER BY id LIMIT "+strconv.Itoa(limit), args...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			c.after = str(row["id"])
			if !v.visible(table, row) {
				continue
			}
			ch := v.wire(table, row, 0)
			out.Changes = append(out.Changes, ch)
			size += approxSize(ch)
			if len(out.Changes) >= limit || size >= pullBytes {
				out.More = true
				return nil
			}
		}
		if len(rows) < limit {
			c.table++
			c.after = ""
		} else {
			out.More = true
			return nil
		}
	}
	// 扫描完：接着走增量日志
	*c = cursor{epoch: s.curEpoch(), sseq: c.resetAt}
	return s.pullLog(ctx, v, c, limit-len(out.Changes), out)
}

type logRow struct {
	ID    string `db:"id"`
	SSeq  int64  `db:"sseq"`
	T     string `db:"t"`
	RowID string `db:"row_id"`
	Space string `db:"space_id"`
	Page  string `db:"page_id"`
}

// pullLog 增量：按 sseq 取变化过的行的当前状态（同一行多次变化只给一次）。
func (s *Service) pullLog(ctx context.Context, v *viewer, c *cursor, limit int, out *pullResp) error {
	if limit <= 0 {
		out.More = true
		return nil
	}
	var entries []logRow
	if err := s.Store.Select(ctx, &entries, "SELECT id, sseq, t, row_id, space_id, page_id FROM sync_log WHERE sseq > ? ORDER BY sseq LIMIT "+strconv.Itoa(limit), c.sseq); err != nil {
		return err
	}
	size := 0
	for _, e := range entries {
		c.sseq = e.SSeq
		ch, ok, err := s.logChange(ctx, v, e)
		if err != nil {
			return err
		}
		if ok {
			out.Changes = append(out.Changes, ch)
			size += approxSize(ch)
			if size >= pullBytes {
				out.More = true
				return nil
			}
		}
	}
	if len(entries) == limit {
		out.More = true
	}
	return nil
}

func (s *Service) logChange(ctx context.Context, v *viewer, e logRow) (Change, bool, error) {
	if _, ok := store.TableByName(e.T); !ok || e.T == "page_versions" {
		return Change{}, false, nil
	}
	rows, err := s.Store.LoadRows(ctx, e.T, "id = ?", e.RowID)
	if err != nil {
		return Change{}, false, err
	}
	if len(rows) == 1 {
		if !v.visible(e.T, rows[0]) {
			return Change{}, false, nil
		}
		return v.wire(e.T, rows[0], e.SSeq), true, nil
	}
	// 行已删除：给墓碑
	var ts struct {
		HLC   string  `db:"hlc"`
		Space *string `db:"space_id"`
		Page  *string `db:"page_id"`
	}
	if err := s.Store.Get(ctx, &ts, "SELECT hlc, space_id, page_id FROM sync_tombstones WHERE id = ?", e.T+":"+e.RowID); err != nil {
		return Change{}, false, nil
	}
	space, page := model.Deref(ts.Space), model.Deref(ts.Page)
	if space == "" {
		space = e.Space
	}
	if page == "" {
		page = e.Page
	}
	if v.rowRole(space, page, nil) == model.RoleNone {
		return Change{}, false, nil
	}
	return Change{T: e.T, ID: e.RowID, Del: ts.HLC, SSeq: e.SSeq}, true, nil
}

// pullPages 给出指定页面的全部内容（块、评论、附件；数据库页面再加它的行）。
func (s *Service) pullPages(ctx context.Context, v *viewer, pages []string, out *pullResp) error {
	if len(pages) > 500 {
		return web.Bad("一次最多拉 500 个页面")
	}
	for _, pid := range pages {
		pm, ok := s.Cat.Page(pid)
		if !ok || v.rowRole(pm.SpaceID, pid, nil) == model.RoleNone {
			continue
		}
		for _, table := range []string{"pages", "blocks", "comment_threads", "comments", "files"} {
			where := "page_id = ?"
			if table == "pages" {
				where = "id = ? OR database_id = ?"
			}
			args := []any{pid}
			if table == "pages" {
				args = append(args, pid)
			}
			rows, err := s.Store.LoadRows(ctx, table, where, args...)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if v.visible(table, row) {
					out.Changes = append(out.Changes, v.wire(table, row, 0))
				}
			}
		}
		if pm.Kind == model.KindDatabase {
			for _, table := range []string{"databases", "db_views"} {
				where := "id = ?"
				if table == "db_views" {
					where = "database_id = ?"
				}
				rows, err := s.Store.LoadRows(ctx, table, where, pid)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if v.visible(table, row) {
						out.Changes = append(out.Changes, v.wire(table, row, 0))
					}
				}
			}
		}
	}
	return nil
}

// ---------- push ----------

// PushResult 是一条推送的结果。
type PushResult struct {
	T       string `json:"t"`
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

func (s *Service) handlePush(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxPushBytes+1))
	if err != nil {
		return web.Bad("请求体读取失败")
	}
	if len(body) > MaxPushBytes {
		return &web.APIError{Status: 413, Code: "too_large", Message: fmt.Sprintf("单次推送不能超过 %d MB", MaxPushBytes>>20)}
	}
	var in struct {
		Changes json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return web.Bad("请求体不是合法的 JSON")
	}
	changes, err := DecodeChanges(in.Changes)
	if err != nil {
		return web.Bad("变化列表格式不对")
	}
	if len(changes) > MaxPushChanges {
		return web.Bad(fmt.Sprintf("单次最多推送 %d 条", MaxPushChanges))
	}
	v := s.viewerOf(r)
	results, err := s.Push(r.Context(), v, web.ConnID(r), changes)
	if err != nil {
		return err
	}
	seq, _ := s.Store.Seq(r.Context())
	return web.OK(w, map[string]any{"results": results, "cursor": cursor{epoch: s.curEpoch(), sseq: seq}.String()})
}

// Push 在一个事务里逐条检查权限并合并。被拒收的变化不影响其他变化。
func (s *Service) Push(ctx context.Context, v *viewer, origin string, changes []Change) ([]PushResult, error) {
	results := make([]PushResult, len(changes))
	_, err := s.Store.Write(ctx, v.user.ID, func(tx *store.Tx) error {
		tx.SetOrigin(origin)
		overlay := map[string]catalog.PendingPage{}
		for i, ch := range changes {
			res := PushResult{T: ch.T, ID: ch.ID}
			code, msg, err := s.pushOne(tx, v, ch, overlay)
			if err != nil {
				return err
			}
			if code == "" {
				res.OK = true
			} else {
				res.Code, res.Message = code, msg
			}
			results[i] = res
		}
		return nil
	})
	return results, err
}

// 需要的角色
func needRole(table string) string {
	switch table {
	case "comment_threads", "comments":
		return model.RoleCommenter
	case "favorites", "bookmark_groups":
		return model.RoleOwner
	}
	return model.RoleEditor
}

func (s *Service) pushOne(tx *store.Tx, v *viewer, ch Change, overlay map[string]catalog.PendingPage) (code, msg string, err error) {
	t, ok := store.TableByName(ch.T)
	if !ok || !t.Synced {
		return "invalid", "不支持同步的表", nil
	}
	if t.SyncDown {
		return "read_only", "该类数据只能在服务器上修改", nil
	}
	if !v.canWrite {
		return "forbidden", "该令牌只有读取权限", nil
	}
	if ch.Del == "" && ch.Row == nil {
		return "invalid", "变化缺少内容", nil
	}
	if ch.Row != nil {
		ch.Row["id"] = ch.ID
		s.sanitize(t, ch, v)
	}
	plan, err := MakePlan(tx, ch, true)
	if err != nil {
		var pe *PlanError
		if errors.As(err, &pe) {
			return "invalid", pe.Msg, nil
		}
		return "", "", err // 数据库错误（例如死锁）：整批回滚重试
	}
	before := plan.Before()
	// 已有的行（或墓碑）：用户必须对它原来所在的位置有权限，否则视为 id 冲突（别的空间里的同 id 行）
	if before != nil {
		space, page := store.RowScope(t.Name, before)
		if plan.Tomb != nil && space == "" {
			space = plan.Tomb.SpaceID
		}
		role := v.rowRole(space, page, overlay)
		if role == model.RoleNone {
			return "id_conflict", "服务器上已有同 id 的内容", nil
		}
		if code, msg := s.checkRole(t.Name, role, before, v); code != "" {
			return code, msg, nil
		}
	}
	switch plan.Action {
	case ActNone:
		return "", "", nil
	case ActDeleted:
		return "deleted", "这条内容已被删除", nil
	case ActKept:
		// 删除晚于对方的修改：修改胜。重写一次让发起删除的客户端拉回这一行
		return "", "", tx.PutMerged(t.Name, plan.Local)
	case ActDelete:
		if t.Name == "page_versions" {
			return "", "", nil // 历史版本只追加
		}
		return "", "", plan.Apply(tx)
	}
	// 写入：检查新位置的权限与引用
	row := plan.Row
	if t.Name == "page_versions" && plan.Exists() {
		return "", "", nil
	}
	if code, msg := s.validate(tx, t.Name, row, plan, overlay); code != "" {
		return code, msg, nil
	}
	if t.Name == "pages" {
		overlay[ch.ID] = catalog.PendingPage{SpaceID: str(row["space_id"]), ParentID: str(row["parent_id"])}
	}
	space, page := store.RowScope(t.Name, row)
	role := v.rowRole(space, page, overlay) // 新页面在 overlay 里，取上级的角色
	if role == model.RoleNone {
		delete(overlay, ch.ID)
		return "forbidden", "没有权限", nil
	}
	if code, msg := s.checkRole(t.Name, role, row, v); code != "" {
		delete(overlay, ch.ID)
		return code, msg, nil
	}
	// 系统字段由服务器覆盖：新建行的创建者是推送者；改了值就用服务器时钟，让客户端拉回时收敛到同一个值
	if plan.Before() == nil {
		s.override(t, row, "created_by", v.user.ID)
	}
	if t.Name == "pages" || t.Name == "blocks" {
		s.override(t, row, "updated_by", v.user.ID)
	}
	return "", "", plan.Apply(tx)
}

func (s *Service) override(t *store.Table, row store.Row, field, value string) {
	if _, ok := t.Column(field); !ok || str(row[field]) == value {
		return
	}
	row[field] = value
	clk := store.ParseClk(str(row["clk"]))
	clk[field] = s.Store.Clock().Now()
	row["clk"] = clk.String()
}

func (s *Service) checkRole(table, role string, row store.Row, v *viewer) (string, string) {
	if table == "settings" {
		space, _ := store.RowScope(table, row)
		if space == "system" {
			return "forbidden", "系统设置只能由管理员在网页里修改"
		}
		if strings.HasPrefix(space, "user:") {
			if space != "user:"+v.user.ID {
				return "forbidden", "没有权限"
			}
			return "", ""
		}
		if !model.RoleAtLeast(role, model.RoleManager) {
			return "forbidden", "只有空间管理员能改空间设置"
		}
		return "", ""
	}
	if !model.RoleAtLeast(role, needRole(table)) {
		return "forbidden", "没有权限"
	}
	if table == "comments" && str(row["created_by"]) != v.user.ID && !model.RoleAtLeast(role, model.RoleManager) {
		return "forbidden", "只能修改自己的评论"
	}
	return "", ""
}

// sanitize 覆盖系统字段：新建行的创建者是推送者，用户私有行的所有者必须是本人。
func (s *Service) sanitize(t *store.Table, ch Change, v *viewer) {
	if _, ok := t.Column("user_id"); ok && (t.Name == "favorites" || t.Name == "bookmark_groups") {
		if uid := str(ch.Row["user_id"]); uid != "" && uid != v.user.ID {
			ch.Row["user_id"] = "!" // 让后面的权限检查拒绝
		}
	}
	delete(ch.Row, "seq")
}

// validate 检查写入后的行在服务器上是否成立（上级存在、数据库行归属正确、附件内容已上传）。
func (s *Service) validate(tx *store.Tx, table string, row store.Row, plan *Plan, overlay map[string]catalog.PendingPage) (string, string) {
	exists := func(pid string) bool {
		if _, ok := overlay[pid]; ok {
			return true
		}
		_, ok := s.Cat.Page(pid)
		return ok
	}
	switch table {
	case "pages":
		sp := str(row["space_id"])
		if _, ok := s.Cat.Space(sp); !ok {
			return "invalid", "空间不存在"
		}
		if pid := str(row["parent_id"]); pid != "" {
			if pid == str(row["id"]) || s.Cat.IsDescendant(pid, str(row["id"])) {
				return "invalid", "不能把页面移动到它自己的子页面下"
			}
			if !exists(pid) {
				return "parent_missing", "上级页面不存在"
			}
		}
		if db := str(row["database_id"]); db != "" && db != str(row["parent_id"]) {
			return "invalid", "数据库行的上级必须是数据库本身"
		}
	case "blocks", "comment_threads", "comments", "page_versions":
		if !exists(str(row["page_id"])) {
			return "parent_missing", "所在页面不存在"
		}
	case "databases":
		if !exists(str(row["id"])) {
			return "parent_missing", "数据库页面不存在"
		}
	case "db_views":
		if !exists(str(row["database_id"])) {
			return "parent_missing", "数据库不存在"
		}
	case "files":
		if pid := str(row["page_id"]); pid != "" && !exists(pid) {
			return "parent_missing", "所在页面不存在"
		}
		if s.Dir != nil && !s.Dir.HasBlob(str(row["sha256"])) {
			return "blob_missing", "附件内容还没有上传"
		}
	}
	return "", ""
}

// GCTombstones 清理超过保留期的墓碑（及其同步日志）。游标早于被清理的日志的客户端下次拉取时整体重新同步。
func (s *Service) GCTombstones(ctx context.Context, retain time.Duration) (int, error) {
	cut := time.Now().Add(-retain).UnixMilli()
	total := 0
	for {
		var keys []string
		if err := s.Store.Select(ctx, &keys, "SELECT id FROM sync_tombstones WHERE created_at < ? ORDER BY created_at LIMIT 2000", cut); err != nil {
			return total, err
		}
		if len(keys) == 0 {
			return total, nil
		}
		var floor int64
		for _, k := range keys {
			var sseq int64
			if err := s.Store.QueryRow(ctx, "SELECT sseq FROM sync_log WHERE id = ?", k).Scan(&sseq); err == nil && sseq > floor {
				floor = sseq
			}
		}
		if floor > s.floor(ctx) {
			if err := s.Store.SetMeta(ctx, "sync_floor", strconv.FormatInt(floor, 10)); err != nil {
				return total, err
			}
		}
		if _, err := s.Store.Write(ctx, "system", func(tx *store.Tx) error {
			for _, k := range keys {
				if err := tx.Delete("sync_tombstones", k); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return total, err
		}
		for _, k := range keys {
			if _, err := s.Store.ExecLocal(ctx, "DELETE FROM sync_log WHERE id = ?", k); err != nil {
				return total, err
			}
		}
		total += len(keys)
		if len(keys) < 2000 {
			return total, nil
		}
	}
}

// curEpoch 当前纪元（refreshEpoch 会在请求里改它，读写都要加锁）。
func (s *Service) curEpoch() string {
	s.epochMu.Lock()
	defer s.epochMu.Unlock()
	return s.epoch
}
