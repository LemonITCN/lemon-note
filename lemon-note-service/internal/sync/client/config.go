package client

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// Mode 是缓存模式（desktop.md §8.2）。
type Mode string

const (
	ModeFull     Mode = "full"     // 完整副本：全部可见空间的全部内容与附件
	ModeOnDemand Mode = "ondemand" // 按需缓存：页面树与结构全量，正文、数据库行、附件打开时拉取并按最近使用淘汰
)

// DefaultCacheLimit 是按需缓存模式默认的缓存上限。
const DefaultCacheLimit = 2 << 30

// 错误
var (
	ErrNotCached = errors.New("离线，未缓存")
	ErrOffline   = errors.New("离线")
	ErrAuth      = errors.New("设备令牌无效，需要重新登录")
	ErrClosed    = errors.New("同步引擎已关闭")
)

// Blobs 是副本引擎的附件存储（按 sha256 寻址）。本地仓库托管后的副本由核心换成仓库附件适配器。
type Blobs interface {
	Has(sha string) bool
	Open(sha string) (io.ReadCloser, int64, error)
	// Put 写入内容；实现必须校验内容的 sha256 等于 sha。
	Put(sha string, r io.Reader) error
}

// BlobDeleter 是可选接口：按需缓存淘汰时删除不再被引用的附件内容。
type BlobDeleter interface {
	Delete(sha string) error
}

// DirBlobs 是标准数据目录的附件存储。
type DirBlobs struct {
	Dir    *datadir.Dir
	TmpDir string
}

func (b DirBlobs) Has(sha string) bool { return b.Dir.HasBlob(sha) }

func (b DirBlobs) Open(sha string) (io.ReadCloser, int64, error) {
	f, err := b.Dir.OpenBlob(sha)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func (b DirBlobs) Put(sha string, r io.Reader) error {
	got, _, err := b.Dir.PutBlob(r, b.TmpDir, 0)
	if err != nil {
		return err
	}
	if got != sha {
		_ = b.Dir.DeleteBlob(got)
		return errors.New("附件内容与哈希不一致")
	}
	return nil
}

func (b DirBlobs) Delete(sha string) error { return b.Dir.DeleteBlob(sha) }

// Config 是同步引擎的配置。
type Config struct {
	BaseURL    string       // 服务器地址，例如 https://note.example.com
	Token      string       // 设备令牌
	HTTPClient *http.Client // 可选：核心配置好证书信任的客户端
	Store      *store.Store // 副本引擎的工作库
	Blobs      Blobs        // 副本引擎的附件存储
	Mode       Mode
	// CacheLimit 按需缓存模式的上限（字节）；0 表示默认 2 GB，<0 表示不限
	CacheLimit int64
	DeviceName string
	// OnStatus 同步状态变化（给 sync.state 事件）
	OnStatus func(Status)
	// OnEvent 其他事件：presence、presence.list、crdt（某块被远端改动合并）、revoked、reset、host.progress、issue
	OnEvent func(Event)
	Log     *slog.Logger
	// PullInterval 兜底轮询间隔（默认 60 秒；实时连接正常时靠 sync.poke 触发）
	PullInterval time.Duration
	// TmpDir 上传下载用的临时目录（默认系统临时目录）
	TmpDir string
}

func (c *Config) defaults() {
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{Timeout: 0}
	}
	if c.Mode == "" {
		c.Mode = ModeFull
	}
	if c.CacheLimit == 0 {
		c.CacheLimit = DefaultCacheLimit
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.PullInterval <= 0 {
		c.PullInterval = 60 * time.Second
	}
	if c.TmpDir == "" {
		c.TmpDir = os.TempDir()
	}
}

// 状态
const (
	StateOnline  = "online"
	StateOffline = "offline"
	StateSyncing = "syncing"
	StateError   = "error"
	StatePaused  = "paused"
)

// Status 是同步状态（与 RPC sync.status 的返回一致）。
type Status struct {
	State      string `json:"state"`
	Pending    int    `json:"pending"`      // 外箱条数
	LastSyncAt int64  `json:"last_sync_at"` // 最近一次推拉都成功的时间
	Error      string `json:"error,omitempty"`
	Conflicts  int    `json:"conflicts"` // 未能同步的改动条数（§9.6）
	Paused     bool   `json:"paused,omitempty"`
}

// Event 是推给核心的事件。
type Event struct {
	Kind string `json:"kind"`
	Data any    `json:"data,omitempty"`
}

// UserInfo 是服务器上的当前用户。
type UserInfo struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar"`
	Role        string `json:"role"`
	Locale      string `json:"locale"`
}
