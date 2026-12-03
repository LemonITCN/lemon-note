package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/auth"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/config"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/persist"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
)

// 桌面模式（docs/desktop.md §7.1）：原生客户端的核心为每个打开的本地仓库启动一个引擎。
// 与服务端模式的区别：不监听端口（http.Handler 进程内调用）、存储固定 SQLite、只有一个本机所有者并自动登录、
// 附件存储可换成仓库附件适配器。

// DesktopOwner 是本机所有者（id 固定写在 vault.json，数据目录丢了重建时用同一个 id）。
type DesktopOwner struct {
	UserID      string
	SpaceID     string // 个人空间 id（= 仓库根）
	Username    string
	DisplayName string
	Locale      string
}

// DesktopConfig 打开桌面引擎的参数。
type DesktopConfig struct {
	DataDir  string // <仓库>/.lemon/data
	CacheDir string // 客户端缓存目录 engines/<vault_id>
	HostDir  string // 存本机标识的目录（客户端缓存根目录，所有引擎共用同一个主机标识）
	TakeOver bool
	Log      *slog.Logger
	Owner    DesktopOwner
	// Replica 副本引擎（云端工作区、托管后的仓库）：本机身份是服务器用户 Owner.UserID（users 表由服务器下发），
	// 不新建本机所有者与个人空间（docs/desktop.md §9，sync/client 的接入约定）。
	Replica bool
	// Blobs 不为空时替换附件存放位置（仓库附件适配器，§6.5）
	Blobs func(s *Services) files.Store
	// Extra 在服务组装好、开始处理请求之前调用（挂投影器、读回器等）
	Extra func(s *Services) error
}

// ErrVaultLocked 是另一台机器占用该仓库（占用锁，spec §3.5）。
type ErrVaultLocked = datadir.ErrOwnedElsewhere

// DesktopInitialized 判断数据目录是否已初始化。
func DesktopInitialized(dataDir string) bool {
	d, err := datadir.Open(dataDir)
	if err != nil {
		return false
	}
	_, err = d.ReadInstance()
	return err == nil
}

// OpenDesktop 打开（必要时初始化）一个桌面引擎。返回的 App 处于运行状态，ServeHTTP 可直接调用。
func OpenDesktop(ctx context.Context, cfg DesktopConfig) (*App, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Owner.UserID == "" || cfg.Owner.SpaceID == "" {
		return nil, errors.New("缺少本机所有者")
	}
	if err := os.MkdirAll(cfg.CacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("无法创建缓存目录: %w", err)
	}
	hostDir := cfg.HostDir
	if hostDir == "" {
		hostDir = cfg.CacheDir
	}
	hostID, err := config.HostID(hostDir)
	if err != nil {
		return nil, fmt.Errorf("缓存目录不可写: %w", err)
	}
	boot := &config.Bootstrap{DataDir: cfg.DataDir, CacheDir: cfg.CacheDir, Listen: "", LogLevel: "info", TLS: config.TLS{Mode: "off"}}
	a := New(boot, config.UserMode, cfg.Log)
	a.TakeOver = cfg.TakeOver
	a.desktop = &cfg
	pc := persist.Config{DataDir: cfg.DataDir, CacheDir: cfg.CacheDir, HostID: hostID, Version: version.Version, TakeOver: cfg.TakeOver, Logger: cfg.Log}
	if !DesktopInitialized(cfg.DataDir) {
		if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
			return nil, err
		}
		if err := persist.Initialize(ctx, pc, store.SQLite); err != nil {
			return nil, fmt.Errorf("初始化仓库数据目录失败: %w", err)
		}
	}
	inst, err := persist.Open(ctx, pc)
	if err != nil {
		return nil, err
	}
	svc, err := a.buildServices(ctx, inst)
	if err != nil {
		inst.Close(context.Background())
		return nil, err
	}
	if cfg.Replica {
		a.owner.Store(replicaOwner(ctx, inst.Store, cfg.Owner.UserID))
		svc.Web.LocalOwner = func(ctx context.Context) *model.User {
			// users 表随同步更新（角色、名字），每次按 id 取
			u := replicaOwner(ctx, inst.Store, cfg.Owner.UserID)
			a.owner.Store(u)
			return u
		}
	} else {
		owner, err := ensureDesktopOwner(ctx, inst.Store, cfg.Owner)
		if err != nil {
			inst.Close(context.Background())
			return nil, err
		}
		a.owner.Store(owner)
		svc.Web.LocalOwner = func(ctx context.Context) *model.User { return a.owner.Load() }
	}
	if cfg.Blobs != nil {
		if b := cfg.Blobs(svc); b != nil {
			svc.Files.SetStore(b)
		}
	}
	if cfg.Extra != nil {
		if err := cfg.Extra(svc); err != nil {
			inst.Close(context.Background())
			return nil, err
		}
	}
	a.mu.Lock()
	a.svc = svc
	a.startedAt = time.Now()
	a.mu.Unlock()
	a.setHandler(svc.Web.Handler())
	jctx, cancel := context.WithCancel(context.Background())
	a.stopJobs = cancel
	a.startJobs(jctx, svc)
	a.setState(StateRunning, nil)
	a.Log.Info("仓库引擎已打开", "data_dir", cfg.DataDir)
	return a, nil
}

// Owner 返回本机所有者（桌面模式）。
func (a *App) Owner() *model.User { return a.owner.Load() }

// IsDesktop 是否桌面模式。
func (a *App) IsDesktop() bool { return a.desktop != nil }

// ReloadOwner 重新读本机所有者（改显示名之后）。
func (a *App) ReloadOwner(ctx context.Context) {
	svc := a.Services()
	if svc == nil {
		return
	}
	var u model.User
	if err := svc.Inst.Store.Get(ctx, &u, "SELECT * FROM users WHERE id = ?", a.owner.Load().ID); err == nil {
		a.owner.Store(&u)
	}
}

// ensureDesktopOwner 确保本机所有者与其个人空间存在（新仓库、或数据目录丢失后重建时创建，id 固定）。
func ensureDesktopOwner(ctx context.Context, st *store.Store, o DesktopOwner) (*model.User, error) {
	var u model.User
	err := st.Get(ctx, &u, "SELECT * FROM users WHERE id = ?", o.UserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var sp model.Space
	spErr := st.Get(ctx, &sp, "SELECT * FROM spaces WHERE id = ?", o.SpaceID)
	if spErr != nil && !errors.Is(spErr, sql.ErrNoRows) {
		return nil, spErr
	}
	if err == nil && spErr == nil {
		if u.Role != model.RoleAdmin || u.Status != model.UserActive {
			_, werr := st.Write(ctx, u.ID, func(tx *store.Tx) error {
				u.Role, u.Status, u.UpdatedAt = model.RoleAdmin, model.UserActive, model.Now()
				return tx.Put("users", &u)
			})
			if werr != nil {
				return nil, werr
			}
		}
		return &u, nil
	}
	now := model.Now()
	if err != nil {
		// 本机所有者不用口令登录：存一个谁也不知道的随机口令的哈希
		hash, herr := auth.HashPassword(ids.RandomToken(32))
		if herr != nil {
			return nil, herr
		}
		username := o.Username
		if !auth.ValidUsername(username) {
			username = "me"
		}
		display := o.DisplayName
		if display == "" {
			display = username
		}
		locale := o.Locale
		if locale != "en" {
			locale = "zh-CN"
		}
		u = model.User{ID: o.UserID, Username: username, DisplayName: display, PasswordHash: hash, Role: model.RoleAdmin, Status: model.UserActive,
			Locale: locale, Prefs: "{}", RecoveryCodes: "[]", PasswordChangedAt: now, CreatedAt: now, UpdatedAt: now}
	}
	_, werr := st.Write(ctx, u.ID, func(tx *store.Tx) error {
		if err != nil {
			if e := tx.Put("users", &u); e != nil {
				return e
			}
		}
		if spErr != nil {
			name := u.DisplayName
			return tx.Put("spaces", model.Space{ID: o.SpaceID, Kind: model.SpacePersonal, Name: name, OwnerID: u.ID, Settings: "{}", CreatedAt: now, UpdatedAt: now})
		}
		return nil
	})
	if werr != nil {
		return nil, werr
	}
	return &u, nil
}

// Handler 返回当前的 HTTP 处理器（桌面模式进程内调用）。
func (a *App) Handler() http.Handler { return a }

// replicaOwner 副本引擎的本机身份：users 表里服务器下发的这个用户；还没同步下来时先用一个只有 id 的成员。
func replicaOwner(ctx context.Context, st *store.Store, id string) *model.User {
	var u model.User
	if err := st.Get(ctx, &u, "SELECT * FROM users WHERE id = ?", id); err == nil {
		return &u
	}
	return &model.User{ID: id, Username: id, DisplayName: "", Role: model.RoleMember, Status: model.UserActive, Locale: "zh-CN", Prefs: "{}", RecoveryCodes: "[]"}
}
