package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	lnsync "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync"
)

// Syncer 是一个副本引擎的同步引擎。
type Syncer struct {
	cfg Config
	st  *store.Store

	mu         sync.Mutex
	status     Status
	user       UserInfo
	online     bool
	paused     bool
	authFailed bool
	connID     string
	watched    map[string]bool
	attempts   map[string]int // 推送时「暂时性」拒收的次数（键 t:id）
	lastErr    error

	wake     chan struct{}
	pushWake chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	running  sync.Mutex // 同一时间只有一轮推拉
	ws       *wsConn
	closed   bool
	helloOK  bool
	hostDone chan struct{}
	// roundDone 每完成一轮成功的推拉（拉 → 推 → 拉）就关闭并换一个新的（WaitRound 用）
	roundMu   sync.Mutex
	roundSeq  int64 // 成功完成的轮数
	roundDone chan struct{}
	// 附件上传进度（托管进度里报告字节数）：本轮要传的总字节数与已传字节数
	upTotal, upDone atomic.Int64
}

// 同步状态键（sync_state 表，进日志）
const (
	keyCursor = "cursor"
	keyServer = "server"
	keyScope  = "scope"
	keyHost   = "host"
	keyIssues = "issues_page"
)

// Start 启动同步引擎。离线也能启动（状态为 offline，后台自动重连）。
func Start(ctx context.Context, cfg Config) (*Syncer, error) {
	cfg.defaults()
	if cfg.Store == nil {
		return nil, errors.New("缺少副本引擎的工作库")
	}
	if cfg.BaseURL == "" {
		return nil, errors.New("缺少服务器地址")
	}
	if err := cfg.Store.SetSyncRole(store.SyncReplica); err != nil {
		return nil, err
	}
	s := newSyncer(cfg)
	if prev, ok := s.loadServer(); ok {
		if prev.URL != "" && prev.URL != cfg.BaseURL {
			cfg.Log.Warn("副本绑定的服务器地址变了", "old", prev.URL, "new", cfg.BaseURL)
		}
		s.user = prev.User
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	cfg.Store.Subscribe(s.onLocalCommit)
	s.refreshCounts()
	s.wg.Add(1)
	go s.loop()
	return s, nil
}

func newSyncer(cfg Config) *Syncer {
	return &Syncer{cfg: cfg, st: cfg.Store, watched: map[string]bool{}, attempts: map[string]int{},
		wake: make(chan struct{}, 1), pushWake: make(chan struct{}, 1), status: Status{State: StateOffline}}
}

type serverBinding struct {
	URL           string   `json:"url"`
	User          UserInfo `json:"user"`
	ServerReplica string   `json:"server_replica"`
	Epoch         string   `json:"epoch"`
	Mode          Mode     `json:"mode"`
}

func (s *Syncer) loadState(key string, dst any) bool {
	var v string
	if err := s.st.QueryRow(context.Background(), "SELECT value FROM sync_state WHERE id = ?", key).Scan(&v); err != nil || v == "" {
		return false
	}
	return json.Unmarshal([]byte(v), dst) == nil
}

func (s *Syncer) loadServer() (serverBinding, bool) {
	var b serverBinding
	ok := s.loadState(keyServer, &b)
	return b, ok
}

func putState(tx *store.Tx, key string, v any) error {
	b, _ := json.Marshal(v)
	return tx.Put("sync_state", store.Row{"id": key, "value": string(b), "updated_at": model.Now()})
}

// User 返回服务器上的当前用户（Hello 之后才有；离线启动时取上次记住的）。
func (s *Syncer) User() UserInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.user
}

// Status 返回同步状态。
func (s *Syncer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// SetToken 换设备令牌（重新登录之后）。
func (s *Syncer) SetToken(tok string) {
	s.mu.Lock()
	s.cfg.Token = tok
	s.authFailed = false
	s.mu.Unlock()
	s.kick()
}

// Pause 暂停同步（本地改动照常进外箱）。
func (s *Syncer) Pause() {
	s.mu.Lock()
	s.paused = true
	s.mu.Unlock()
	s.setState(StatePaused, "")
	if ws := s.currentWS(); ws != nil {
		ws.close()
	}
}

// Resume 恢复同步。
func (s *Syncer) Resume() {
	s.mu.Lock()
	s.paused = false
	s.authFailed = false
	s.mu.Unlock()
	s.setState(StateOffline, "")
	s.kick()
}

// SyncNow 立即推拉一轮并等待完成。
func (s *Syncer) SyncNow(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.authFailed = false
	s.mu.Unlock()
	return s.round(ctx, true)
}

// Close 停止同步：在线时先尽量把外箱推完（最多 5 秒）。
func (s *Syncer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	online := s.online && !s.paused
	s.mu.Unlock()
	if online {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.pushAll(ctx)
		cancel()
	}
	s.cancel()
	if ws := s.currentWS(); ws != nil {
		ws.close()
	}
	s.wg.Wait()
	return nil
}

func (s *Syncer) kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Syncer) emit(kind string, data any) {
	if s.cfg.OnEvent != nil {
		s.cfg.OnEvent(Event{Kind: kind, Data: data})
	}
}

func (s *Syncer) setState(state, errMsg string) {
	s.mu.Lock()
	if s.paused && state != StatePaused {
		state = StatePaused
	}
	changed := s.status.State != state || s.status.Error != errMsg
	s.status.State, s.status.Error = state, errMsg
	s.status.Paused = s.paused
	st := s.status
	s.mu.Unlock()
	if changed && s.cfg.OnStatus != nil {
		s.cfg.OnStatus(st)
	}
}

func (s *Syncer) refreshCounts() {
	ctx := context.Background()
	var pending, issues int
	_ = s.st.QueryRow(ctx, "SELECT count(*) FROM sync_dirty").Scan(&pending)
	_ = s.st.QueryRow(ctx, "SELECT count(*) FROM sync_issues").Scan(&issues)
	s.mu.Lock()
	changed := s.status.Pending != pending || s.status.Conflicts != issues
	s.status.Pending, s.status.Conflicts = pending, issues
	st := s.status
	s.mu.Unlock()
	if changed && s.cfg.OnStatus != nil {
		s.cfg.OnStatus(st)
	}
}

// onLocalCommit 本地改动进了外箱：唤醒推送。
func (s *Syncer) onLocalCommit(c store.Commit) {
	for _, op := range c.Ops {
		if op.T == "sync_dirty" || op.T == "sync_issues" {
			s.refreshCountsAsync()
			if op.T == "sync_dirty" && op.O == "put" {
				select {
				case s.pushWake <- struct{}{}:
				default:
				}
			}
			return
		}
	}
}

func (s *Syncer) refreshCountsAsync() { go s.refreshCounts() }

// FirstSynced 副本是否完成过首轮完整同步（这次启动后成功推拉过一轮，或以前完整拉取过、存有拉取游标）。
func (s *Syncer) FirstSynced() bool {
	s.roundMu.Lock()
	n := s.roundSeq
	s.roundMu.Unlock()
	if n > 0 {
		return true
	}
	var c string
	return s.loadState(keyCursor, &c) && c != ""
}

// LastErrOffline 最近一轮是不是因为连不上服务器失败的。
func (s *Syncer) LastErrOffline() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr != nil && IsOffline(s.lastErr)
}

// WaitFirstSync 等首轮完整同步完成（已完成时立即返回）。离线（最近一轮连不上服务器）时返回 ErrOffline；ctx 结束时返回 ctx 的错误。
func (s *Syncer) WaitFirstSync(ctx context.Context) error {
	for {
		if s.FirstSynced() {
			return nil
		}
		if s.LastErrOffline() {
			return ErrOffline
		}
		s.roundMu.Lock()
		if s.roundDone == nil {
			s.roundDone = make(chan struct{})
		}
		ch := s.roundDone
		s.roundMu.Unlock()
		select {
		case <-ch:
		case <-time.After(200 * time.Millisecond): // 失败的一轮不关 roundDone：定期看一下是不是离线了
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return errors.New("同步引擎已关闭")
		}
	}
}

// WaitRound 等到调用之后开始的一轮推拉成功完成（含最后一次完整拉取：空间、成员、页面树都已到位）。
// 正在进行的那一轮不算（它的第一次拉取可能早于调用）。ctx 结束或同步引擎关闭时返回错误。
func (s *Syncer) WaitRound(ctx context.Context) error {
	s.roundMu.Lock()
	target := s.roundSeq + 1
	s.roundMu.Unlock()
	if !s.running.TryLock() {
		target++ // 正在进行的那一轮不算：要等它之后的一轮
	} else {
		s.running.Unlock()
	}
	s.kick() // 正在进行时，这次唤醒留到它结束后立即再来一轮
	for {
		s.roundMu.Lock()
		if s.roundSeq >= target {
			s.roundMu.Unlock()
			return nil
		}
		if s.roundDone == nil {
			s.roundDone = make(chan struct{})
		}
		ch := s.roundDone
		s.roundMu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return errors.New("同步引擎已关闭")
		}
	}
}

// loop 是后台主循环：连接、推、拉、维护缓存；离线时按退避重连。
func (s *Syncer) loop() {
	defer s.wg.Done()
	backoff := time.Second
	poll := time.NewTimer(0)
	defer poll.Stop()
	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		case <-poll.C:
		case <-s.pushWake:
			// 本地改动：合并 200 ms 内的连续写入再推
			debounce.Reset(200 * time.Millisecond)
			continue
		case <-debounce.C:
		}
		s.mu.Lock()
		paused, authFailed := s.paused, s.authFailed
		s.mu.Unlock()
		if paused || authFailed {
			poll.Reset(s.cfg.PullInterval)
			continue
		}
		err := s.round(s.ctx, false)
		if s.ctx.Err() != nil {
			return
		}
		next := s.cfg.PullInterval
		if err != nil {
			if errors.Is(err, ErrAuth) {
				next = s.cfg.PullInterval
			} else if IsOffline(err) {
				next = backoff
				backoff *= 2
				if backoff > time.Minute {
					backoff = time.Minute
				}
			} else {
				next = 10 * time.Second
			}
		} else {
			backoff = time.Second
			if s.currentWS() == nil {
				s.startWS()
			}
		}
		poll.Reset(next)
	}
}

// round 推拉一轮：hello（必要时）→ 推外箱 → 拉增量 → 下载附件 / 淘汰缓存。
func (s *Syncer) round(ctx context.Context, manual bool) error {
	s.running.Lock()
	defer s.running.Unlock()
	s.mu.Lock()
	authFailed, paused := s.authFailed, s.paused
	s.mu.Unlock()
	if !manual && authFailed {
		return ErrAuth // 排队期间令牌已失效：不动状态
	}
	if !manual && paused {
		return nil
	}
	err := s.roundLocked(ctx)
	s.mu.Lock()
	s.lastErr = err
	s.mu.Unlock()
	switch {
	case err == nil:
		s.mu.Lock()
		s.online = true
		s.status.LastSyncAt = model.Now()
		s.mu.Unlock()
		s.setState(StateOnline, "")
		s.roundMu.Lock()
		s.roundSeq++
		if s.roundDone != nil {
			close(s.roundDone)
		}
		s.roundDone = make(chan struct{})
		s.roundMu.Unlock()
	case errors.Is(err, ErrAuth):
		s.mu.Lock()
		s.authFailed = true
		s.online = false
		s.helloOK = false
		s.mu.Unlock()
		s.setState(StateError, "auth_required")
	case IsOffline(err) || errors.Is(err, context.Canceled):
		s.mu.Lock()
		s.online = false
		s.helloOK = false
		s.mu.Unlock()
		s.setState(StateOffline, "")
	default:
		s.setState(StateError, err.Error())
	}
	s.refreshCounts()
	return err
}

func (s *Syncer) roundLocked(ctx context.Context) error {
	s.mu.Lock()
	helloOK := s.helloOK
	s.mu.Unlock()
	if !helloOK {
		if err := s.hello(ctx); err != nil {
			return err
		}
	}
	s.setState(StateSyncing, "")
	// 先拉：被收回的范围先处理（外箱里该范围的改动另存后清掉），之后推送不会撞上没有权限的行
	if err := s.pullAll(ctx); err != nil {
		return err
	}
	if err := s.pushAll(ctx); err != nil {
		return err
	}
	// 再拉一次：取回服务器合并与覆盖后的结果（系统字段、块序号、别人同时的改动）
	if err := s.pullAll(ctx); err != nil {
		return err
	}
	if s.cfg.Mode == ModeFull {
		if err := s.downloadBlobs(ctx); err != nil {
			return err
		}
	} else {
		if err := s.evict(ctx); err != nil {
			s.cfg.Log.Warn("淘汰缓存失败", "err", err)
		}
	}
	return nil
}

type helloResp struct {
	ServerReplica string   `json:"server_replica"`
	ServerHLC     string   `json:"server_hlc"`
	Protocol      int      `json:"protocol"`
	User          UserInfo `json:"user"`
	Epoch         string   `json:"epoch"`
	Features      []string `json:"features"`
}

func (s *Syncer) hello(ctx context.Context) error {
	var out helloResp
	if err := s.call(ctx, "POST", "/api/sync/hello", map[string]any{"replica": s.st.ReplicaID(), "device_name": s.cfg.DeviceName,
		"protocol": lnsync.Protocol}, &out); err != nil {
		return err
	}
	if out.Protocol < 1 {
		return fmt.Errorf("服务器不支持同步协议")
	}
	s.st.Clock().Observe(out.ServerHLC)
	prev, had := s.loadServer()
	if had && prev.User.ID != "" && prev.User.ID != out.User.ID {
		return fmt.Errorf("副本属于另一个账号（%s），不能用当前账号同步", prev.User.Username)
	}
	b := serverBinding{URL: s.cfg.BaseURL, User: out.User, ServerReplica: out.ServerReplica, Epoch: out.Epoch, Mode: s.cfg.Mode}
	if !had || prev != b {
		if _, err := s.st.Write(ctx, out.User.ID, func(tx *store.Tx) error { return putState(tx, keyServer, b) }); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.user = out.User
	s.helloOK = true
	s.mu.Unlock()
	return nil
}
