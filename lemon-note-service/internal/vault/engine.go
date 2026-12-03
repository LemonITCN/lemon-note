package vault

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
)

// Options 打开仓库的参数。
type Options struct {
	Root      string // 仓库文件夹
	CacheRoot string // 客户端缓存目录（引擎工作库在 engines/<vault_id>/）
	TakeOver  bool   // 接管被另一台机器占用的仓库
	Locale    string // 新建本机所有者时的语言
	Log       *slog.Logger
	// NoWatch 不启动文件监视（测试与一次性转换用；全量对账照常在打开时做）
	NoWatch bool
	// Settings 新建仓库时用的设置（nil 用默认）
	Settings *Settings
	// OnExternal 外部改动读回之后回调（核心转成 ws.external_change 事件）
	OnExternal func(pages []string, files []string)
	// OnConflict 读回时发现冲突（引擎有没写出的改动，同时文件被外部改了）
	OnConflict func(pageID, path string)

	// 以下给云端工作区的副本引擎用（§8.2 完整副本投影成文件夹）：
	// MultiSpace 每个可见空间投影成仓库根下的一个文件夹
	MultiSpace bool
	// ReplicaUser 不为空时引擎是副本：本机身份是服务器上的这个用户，不新建本机所有者
	ReplicaUser string
	// DataDir 引擎数据目录（空 = <仓库>/.lemon/data）
	DataDir string
	// OnServices 服务组装好、开始读回之前调用（核心在这里启动同步引擎，保证之后的改动都进外箱）
	OnServices func(v *Vault) error
	// BareAsFolder 只有子页面、没有自己内容的新页面写成文件夹页（「导入 Obsidian 库」转换时用，保持库的文件夹布局）
	BareAsFolder bool
}

// Vault 是一个打开着的仓库：引擎 + 投影器 + 读回器。
type Vault struct {
	Root      string
	Info      *Info
	App       *app.App
	Conflicts []string // vault.json 的同步盘冲突副本
	opts      Options
	log       *slog.Logger

	infoMu sync.Mutex
	proj   *projector
	rd     *reader
	closed bool
	mu     sync.Mutex
	vaultState
}

// ErrLocked 另一台机器正在使用这个仓库。
type ErrLocked = datadir.ErrOwnedElsewhere

// Open 打开仓库：没有 vault.json 时初始化（文件夹里已有的 Markdown 文件全量建成页面，§7.1）。
func Open(ctx context.Context, o Options) (*Vault, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	root, err := filepath.Abs(o.Root)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(root, 0o755); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case !st.IsDir():
		return nil, fmt.Errorf("%s 不是文件夹", root)
	}
	info, conflicts, err := ReadInfo(root)
	if errors.Is(err, ErrNotVault) {
		if IsObsidian(root) {
			return nil, ErrObsidianVault
		}
		info, err = Create(root, o.Settings)
	}
	if err != nil {
		return nil, err
	}
	v := &Vault{Root: root, Info: info, Conflicts: conflicts, opts: o, log: o.Log.With("vault", filepath.Base(root))}
	v.proj = newProjector(v)
	dataDir := o.DataDir
	if dataDir == "" {
		dataDir = DataDir(root)
	}
	ownerID := info.OwnerID
	if o.ReplicaUser != "" {
		ownerID = o.ReplicaUser
	} else if info.Settings.Remote != nil && info.Settings.Remote.UserID != "" {
		ownerID = info.Settings.Remote.UserID
	}
	cfg := app.DesktopConfig{
		DataDir:  dataDir,
		Replica:  ownerID != info.OwnerID,
		CacheDir: filepath.Join(o.CacheRoot, "engines", info.VaultID),
		HostDir:  o.CacheRoot,
		TakeOver: o.TakeOver,
		Log:      v.log,
		Owner:    app.DesktopOwner{UserID: ownerID, SpaceID: info.SpaceID, Username: "me", DisplayName: info.OwnerName, Locale: o.Locale},
		Blobs:    func(s *app.Services) files.Store { return newAttachStore(v, s) },
		Extra:    func(s *app.Services) error { return v.attach(s) },
	}
	a, err := app.OpenDesktop(ctx, cfg)
	if err != nil {
		return nil, err
	}
	v.App = a
	if o.OnServices != nil {
		if err := o.OnServices(v); err != nil {
			_ = a.Stop(context.Background())
			return nil, err
		}
	}
	if err := v.start(ctx); err != nil {
		_ = a.Stop(context.Background())
		return nil, err
	}
	return v, nil
}

// Handler 返回引擎的 HTTP 处理器（进程内调用，本机所有者免登录）。
func (v *Vault) Handler() http.Handler { return v.App }

// Services 返回引擎的服务。
func (v *Vault) Services() *app.Services { return v.App.Services() }

// Settings 返回当前仓库设置（副本）。
func (v *Vault) Settings() Settings {
	v.infoMu.Lock()
	defer v.infoMu.Unlock()
	s := v.Info.Settings
	s.Excluded = append([]string(nil), s.Excluded...)
	return s
}

// SetSettings 改仓库设置并写 vault.json。
func (v *Vault) SetSettings(fn func(s *Settings)) (Settings, error) {
	v.infoMu.Lock()
	next := *v.Info
	next.Settings.Excluded = append([]string(nil), v.Info.Settings.Excluded...)
	fn(&next.Settings)
	next.Settings.Normalize()
	if err := WriteInfo(v.Root, &next); err != nil {
		v.infoMu.Unlock()
		return Settings{}, err
	}
	old := v.Info.Settings
	v.Info = &next
	s := next.Settings
	v.infoMu.Unlock()
	v.settingsChanged(old, s)
	return s, nil
}

// Close 关闭仓库：停止监视 → 刷投影 → 关引擎（写快照）。
func (v *Vault) Close(ctx context.Context) error {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil
	}
	v.closed = true
	v.mu.Unlock()
	if v.rd != nil {
		v.rd.stop()
	}
	if v.bgCancel != nil {
		v.bgCancel()
		<-v.bgDone
	}
	if v.proj != nil {
		v.proj.stop()
	}
	if v.App != nil {
		return v.App.Stop(ctx)
	}
	return nil
}
