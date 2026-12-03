// Package desktop 是 Lemon Note 原生客户端的公共核心（docs/desktop.md）：`lemon-note desktop --rpc stdio`
// 在标准输入输出上跑 NDJSON RPC，三端原生界面（macOS / Windows / Linux）只通过它工作。核心同时是：
//
//   - 工作区管理：本地仓库（每个一个桌面模式引擎，§7）与服务器数据源（§8）；
//   - 本地引擎的宿主：进程内调用引擎的 http.Handler，本机所有者免登录；
//   - 服务器直连代理：设备令牌登录、HTTPS + WebSocket；
//   - 本机 MCP 监听（只听 127.0.0.1，§7.7）。
//
// 公共引擎（排版、着色、编辑语义，internal/render、internal/editcore）经 Options.Methods 接进来。
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
)

// Protocol 是 RPC 协议版本（core.hello 返回）。
const Protocol = 1

// Handler 处理一个 RPC 方法：params 是请求的 p（没有时为 {}），返回值 JSON 化后作为 r。
type Handler = func(ctx context.Context, params json.RawMessage) (any, error)

// Options 是核心的启动选项。
type Options struct {
	DataDir  string    // 客户端数据目录（空用平台默认，见 DefaultDataDir）
	CacheDir string    // 客户端缓存目录（空按 DefaultCacheDir）
	Lang     string    // 启动参数 --lang（zh-CN | en）
	In       io.Reader // 协议输入（标准输入）
	Out      io.Writer // 协议输出（标准输出），只写协议消息
	Stderr   io.Writer // 日志的另一份输出（nil 时只写日志文件）

	// Methods 公共引擎提供的方法（render.*、code.tokens、edit.*、md.*、mindmap.*、whiteboard.* 等）。
	// 与核心内置方法重名时以核心为准。
	Methods map[string]Handler
	// SetEnv 主题与界面字体度量：core.hello、core.set_theme 时调用（metrics 可能为空，表示不变）。
	SetEnv func(theme string, metrics json.RawMessage)

	// Hostname 设备令牌名称里的主机名（空用系统主机名）
	Hostname string
	// IdleClose 切走的工作区多久没用就关闭引擎（§5.2，默认 5 分钟；测试用）
	IdleClose time.Duration
	// OutboxInterval 探测「离线时关掉的、还有外箱的工作区」能否联网的间隔（默认 30 秒；测试用）
	OutboxInterval time.Duration
	// Update 在线升级（§16，同 Lemi §11.4）
	Update UpdateOptions
	// Mobile 移动端（§19.2）：只连服务器，关闭本地仓库、文件监视、投影、本机 MCP、在线升级。
	// core.hello 的 ui 为 ios / android 时也会进入移动模式。
	Mobile bool
	// Secrets 移动端宿主从钥匙串 / Keystore 读出的密钥（扁平键：token:<ws>、device:<ws>、pin:<地址>、key:<仓库>/<供应商>）。
	// Mobile 为真时密钥只放内存、不写 secrets/ 文件，变化时发 secrets.changed {key, value|null}（§19.5）。
	Secrets map[string]string
}

// Core 是一个运行中的核心。
type Core struct {
	opts      Options
	dataDir   string
	cacheDir  string
	log       *slog.Logger
	logRing   *logRing
	logCloser io.Closer
	out       *writer
	lock      *flock.Flock
	client    *clientConfig
	strs      *stringTable
	methods   map[string]Handler

	reqCtx    context.Context
	reqCancel context.CancelFunc
	callsMu   sync.Mutex
	calls     map[int64]*call
	inflight  sync.WaitGroup
	closing   atomic.Bool

	shutdownCh   chan struct{}
	shutdownOnce sync.Once

	envMu     sync.Mutex
	ui        string
	uiVersion string
	osVersion string
	lang      string
	theme     string
	installK  string
	mobile    atomic.Bool // 移动模式（§19.2）

	ws      *workspaces
	engMu   sync.Mutex
	engines map[string]*engineSlot
	tasks   *taskList
	secrets *secretStore
	mcp     *mcpListener
	updater *updater

	srvMu   sync.Mutex
	remotes map[string]*remote

	bg   sync.WaitGroup
	stop chan struct{}
}

// Run 运行核心，直到界面关闭标准输入（EOF）、调用 core.shutdown 或 ctx 结束。正常退出返回 nil。
func Run(ctx context.Context, opts Options) error {
	if opts.In == nil || opts.Out == nil {
		return errors.New("desktop: 缺少输入或输出")
	}
	dir := opts.DataDir
	if dir == "" {
		dir = DefaultDataDir()
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败：%w", err)
	}
	cache := opts.CacheDir
	if cache == "" {
		cache = DefaultCacheDir(dir)
	}
	if opts.IdleClose <= 0 {
		opts.IdleClose = 5 * time.Minute
	}
	if opts.OutboxInterval <= 0 {
		opts.OutboxInterval = 30 * time.Second
	}
	c := &Core{opts: opts, dataDir: dir, cacheDir: cache, calls: map[int64]*call{}, shutdownCh: make(chan struct{}),
		engines: map[string]*engineSlot{}, remotes: map[string]*remote{}, lang: normalizeLang(opts.Lang), stop: make(chan struct{})}
	c.log, c.logRing, c.logCloser = setupLog(filepath.Join(dir, logsDirName), os.Getenv("LEMON_NOTE_LOG_LEVEL"), opts.Stderr)
	defer c.logCloser.Close()
	c.out = newWriter(opts.Out, func(err error) {
		c.log.Warn("写标准输出失败，界面可能已经退出", "err", err)
		c.requestShutdown()
	})

	// 单实例：同一个数据目录只允许一个核心
	c.lock = flock.New(filepath.Join(dir, lockName))
	ok, err := c.lock.TryLock()
	if err != nil || !ok {
		msg := "数据目录 " + dir + " 正在被另一个 Lemon Note 客户端使用"
		if err != nil {
			msg = "锁定数据目录失败：" + err.Error()
		}
		c.log.Error(msg)
		c.emit("core.fatal", map[string]any{"code": "locked", "message": msg})
		return errors.New(msg)
	}
	defer func() { _ = c.lock.Unlock() }()

	if c.client, err = loadClientConfig(filepath.Join(dir, clientFileName)); err != nil {
		c.log.Warn("读取客户端设置失败", "err", err)
	}
	if c.ws, err = loadWorkspaces(filepath.Join(dir, workspacesFileName)); err != nil {
		c.log.Warn("读取工作区列表失败", "err", err)
	}
	if opts.Mobile {
		c.secrets = openSecretsMemory(opts.Secrets, func(key, value string) {
			var v any = value
			if value == "" {
				v = nil
			}
			c.emit("secrets.changed", map[string]any{"key": key, "value": v})
		})
	} else if c.secrets, err = openSecrets(filepath.Join(dir, secretsDirName)); err != nil {
		c.log.Warn("打开本机密钥库失败", "err", err)
	}
	c.tasks = newTaskList(c)
	c.mcp = newMCPListener(c)
	c.updater = newUpdater(c)
	if !opts.Mobile {
		c.updater.startup()
	}
	c.strs = newStringTable(nil)
	c.registerMethods()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.reqCtx, c.reqCancel = context.WithCancel(context.Background())
	defer c.reqCancel()

	go c.followLogs(ctx)
	c.bg.Add(2)
	go c.idleLoop()
	go c.outboxLoop()
	c.startRemotes()
	if !opts.Mobile {
		c.startMCP()
	}

	readDone := make(chan error, 1)
	go func() { readDone <- c.readLoop(ctx, opts.In) }()
	select {
	case <-ctx.Done():
		c.log.Info("收到退出信号")
	case err := <-readDone:
		if err != nil {
			c.log.Warn("读取标准输入失败", "err", err)
		} else {
			c.log.Info("界面关闭了管道，核心退出")
		}
	case <-c.shutdownCh:
		c.log.Info("界面要求退出")
	}
	c.shutdown()
	return nil
}

// requestShutdown 让 Run 进入退出流程（可重复调用）。
func (c *Core) requestShutdown() {
	c.shutdownOnce.Do(func() { close(c.shutdownCh) })
}

// shutdown 正常关闭（§5.2）：停止接受请求 → 取消进行中的请求 → 刷外箱（在线时最多 5 秒）→ 刷投影 → 关引擎。
func (c *Core) shutdown() {
	c.closing.Store(true)
	c.reqCancel()
	if !waitTimeout(&c.inflight, 5*time.Second) {
		c.log.Warn("还有请求没有结束，继续退出")
	}
	close(c.stop)
	c.tasks.cancelAll()
	c.mcp.close()
	c.srvMu.Lock()
	list := make([]*remote, 0, len(c.remotes))
	for _, r := range c.remotes {
		list = append(list, r)
	}
	c.srvMu.Unlock()
	for _, r := range list {
		r.stop()
	}
	c.closeAllEngines()
	c.bg.Wait()
	c.log.Info("核心已退出")
}

func waitTimeout(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// followLogs 诊断面板打开时把新日志行发成 core.log 事件。
func (c *Core) followLogs(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ln := <-c.logRing.ch:
			if c.logRing.follow.Load() {
				c.emit("core.log", ln)
			}
		}
	}
}

// effectiveLang 当前界面语言：设置里指定的 > hello 报的系统语言 > 启动参数 > zh-CN。
func (c *Core) effectiveLang() string {
	if l, _ := c.client.get("lang").(string); l == "zh-CN" || l == "en" {
		return l
	}
	c.envMu.Lock()
	defer c.envMu.Unlock()
	if c.lang != "" {
		return c.lang
	}
	return "zh-CN"
}

func (c *Core) uiName() string {
	c.envMu.Lock()
	defer c.envMu.Unlock()
	return c.ui
}

// handler 取方法的处理函数。
func (c *Core) handler(m string) Handler { return c.methods[m] }

// text 核心自己产生的少量文字（例如任务名、默认工作区名）。
func (c *Core) text(key, fallback string) string {
	s, err := c.strs.get(c.effectiveLang(), c.uiName())
	if err == nil {
		if v, ok := s.Strings[key]; ok && v != "" {
			return v
		}
	}
	return fallback
}

func (c *Core) hostname() string {
	if c.opts.Hostname != "" {
		return c.opts.Hostname
	}
	h, _ := os.Hostname()
	if h == "" {
		h = "Desktop"
	}
	return h
}
