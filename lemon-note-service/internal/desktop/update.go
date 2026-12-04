package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/selfupdate"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
)

// 客户端在线升级（docs/desktop.md §16，照 Lemi §11.4）：
//
//   - 发布签名公钥构建时经 -ldflags 写入（internal/selfupdate 的 releasePublicKey）。没有公钥的构建关闭在线升级：
//     update.* 一律回 update_unavailable（extra.reason = "unsigned_build"），core.hello 的 update_enabled 为 false。
//   - update.check：查 GitHub 上 v* 标签里版本号最大的正式版，算出这台电脑该用哪个安装包、能不能在线安装。
//     联网查询最短间隔 1 分钟；不带 refresh 的自动检查在设置关了 check_update 时不联网。
//   - update.download：先下载 SHA256SUMS 与 SHA256SUMS.sig 并验签，再下载安装包、边下边算 SHA-256，对上了才留下。
//   - update.apply：再核对一次安装包，把核心拷到数据目录里当替换程序（lemon-note-core desktop-update）并独立启动，
//     告诉界面立即退出；替换程序等界面与核心退出后安装、重新打开 Lemon Note（updatehelper.go）。deb 只给出包管理器命令。
//
// 不接受降级与同版本；update.apply 只在用户点「安装并重启」时由界面调用，核心自己从不调用。

// 安装方式（core.hello 的 install_kind，由界面报告）。
const (
	installAppBundle = "app_bundle" // macOS：LemonNote.app（DMG 里拖进「应用程序」）
	installInstaller = "installer"  // Windows：安装程序装的
	installPortable  = "portable"   // Windows：免安装 zip 解压的
	installDeb       = "deb"        // Linux：deb 包
	installRPM       = "rpm"        // Linux：rpm 包（给出包管理器命令）
	installTarball   = "tarball"    // Linux：tar.gz 解压版（整目录替换）
	installAppImage  = "appimage"   // Linux：AppImage
)

// 安装动作（update.check 的 action、update.apply 返回的 action）。
const (
	updateActionRestart = "restart" // 自动替换后重新打开（update.apply 返回 quit：界面立即退出）
	updateActionManual  = "manual"  // 下载校验后给出命令，用户自己用包管理器安装
	updateActionQuit    = "quit"
)

const (
	updateDirName      = "update"
	updateManifestName = "verified.json" // 已下载并校验过的安装包
	updateResultName   = "last.json"     // 替换程序写下的结果，核心下次启动时读走
	updateLockName     = "helper.lock"   // 同一时间只运行一个替换程序
	updateMinInterval  = time.Minute     // 联网查询的最短间隔
	updateAutoInterval = 6 * time.Hour   // 自动检查时，上次查询超过这么久才再查
	maxUpdatePackage   = 1 << 30

	coreProgName  = "lemon-note-core" // 核心程序名（docs/desktop.md §3.2；Windows 加 .exe）
	uiProgName    = "LemonNote"       // 界面程序名（Windows 加 .exe）
	appBundleName = "LemonNote.app"
	stagePrefix   = ".LemonNote-update-"
)

// UpdateOptions 在线升级的设置。零值就是正式配置；测试用它换掉 GitHub、公钥、版本与平台。
type UpdateOptions struct {
	APIURL string // 版本列表接口（空为 GitHub）
	// PortalBase 官网发布镜像（同时查，取较新）。APIURL 也没设置时默认 selfupdate.PortalBase()；
	// 测试换了 APIURL 又没设它时不查官网
	PortalBase string
	Client     *http.Client      // 空为 selfupdate.DefaultClient()（跟随代理环境变量，重定向只许 HTTPS）
	PublicKey  ed25519.PublicKey // 空为构建时写入的发布签名公钥；两者都没有时关闭在线升级
	Current    string            // 当前版本（空为编进程序的版本）
	GOOS       string            // 平台（空为本机）
	GOARCH     string
	// Exe 核心程序的路径（空为本进程的可执行文件），据此推出安装位置
	Exe string
	// NoRelaunch 测试用：装完不重新打开程序
	NoRelaunch bool
	// NoWaitCore 测试用：替换程序不等核心进程退出（测试里核心与测试在同一个进程）
	NoWaitCore bool
}

// updateResult 替换程序写下的上次结果（<数据目录>/update/last.json）。
type updateResult struct {
	OK      bool   `json:"ok"`
	From    string `json:"from"`
	To      string `json:"to"`
	Message string `json:"message,omitempty"`
	At      int64  `json:"at"`
}

// updateManifest 已下载并校验过的安装包（<数据目录>/update/verified.json）。
type updateManifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	At      int64  `json:"at"`
}

type updater struct {
	c       *Core
	o       UpdateOptions
	dir     string
	checkMu sync.Mutex // 联网查询串行

	mu        sync.Mutex
	rel       *selfupdate.Release
	checkedAt time.Time
	checkErr  string // 上次联网查询失败的原因（成功为空）

	downloading atomic.Bool
	applying    atomic.Bool
	last        *updateResult // 启动时读到的上次结果
	checkedBeta bool          // 上次查询用的是不是 beta 通道
}

func newUpdater(c *Core) *updater {
	o := c.opts.Update
	if o.APIURL == "" && o.PortalBase == "" {
		o.PortalBase = selfupdate.PortalBase()
	}
	if o.APIURL == "" {
		o.APIURL = selfupdate.DefaultAPIURL
	}
	if o.Client == nil {
		o.Client = selfupdate.DefaultClient()
	}
	if len(o.PublicKey) == 0 {
		pub, err := selfupdate.ReleasePublicKey()
		if err != nil {
			c.log.Warn("构建时写入的发布签名公钥无效，在线升级已关闭", "err", err)
		}
		o.PublicKey = pub
	}
	if o.Current == "" {
		o.Current = version.Version
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.GOARCH == "" {
		o.GOARCH = runtime.GOARCH
	}
	return &updater{c: c, o: o, dir: filepath.Join(c.dataDir, updateDirName)}
}

// enabled 这个构建有发布签名公钥（没有时关闭在线升级）。
func (u *updater) enabled() bool { return len(u.o.PublicKey) == ed25519.PublicKeySize }

func (u *updater) unavailable() error {
	return &Error{Code: CodeUpdateUnavailable, Message: "这个版本没有配置发布签名，在线升级已关闭，请到官网下载新版本",
		Extra: map[string]any{"reason": "unsigned_build"}}
}

// startup 核心启动时（已拿到数据目录锁）：读走替换程序上次留下的结果；清理用过的替换程序、没下完的文件与不再需要的安装包。
func (u *updater) startup() {
	resultPath := filepath.Join(u.dir, updateResultName)
	if b, err := os.ReadFile(resultPath); err == nil {
		var r updateResult
		if json.Unmarshal(b, &r) == nil && r.To != "" {
			u.last = &r
			if r.OK {
				u.c.log.Info("客户端已更新", "from", r.From, "to", r.To)
			} else {
				u.c.log.Warn("上次客户端更新没有完成", "version", r.To, "err", r.Message)
			}
		}
		_ = os.Remove(resultPath)
	}
	m := u.manifest()
	if m != nil && selfupdate.Compare(m.Version, u.o.Current) <= 0 {
		m = nil
		_ = os.Remove(filepath.Join(u.dir, updateManifestName))
	}
	keep := ""
	if m != nil {
		keep = m.Name
	}
	u.prune(keep)
}

// prune 删掉更新目录里除 keep（已校验的安装包）与清单以外的东西：用过的替换程序、没下完的文件、旧版本的安装包。
// 删不掉的（Windows 上还在运行的替换程序）留到下次。
func (u *updater) prune(keep string) {
	entries, err := os.ReadDir(u.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if name == updateManifestName || name == updateResultName || name == updateLockName || (keep != "" && name == keep) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(u.dir, name))
	}
}

func (u *updater) manifest() *updateManifest {
	b, err := os.ReadFile(filepath.Join(u.dir, updateManifestName))
	if err != nil {
		return nil
	}
	var m updateManifest
	if json.Unmarshal(b, &m) != nil || m.Name == "" || m.Name != filepath.Base(m.Name) || strings.ContainsAny(m.Name, `/\`) || len(m.SHA256) != 64 {
		return nil
	}
	return &m
}

func (u *updater) dropDownload(m *updateManifest) {
	_ = os.Remove(filepath.Join(u.dir, updateManifestName))
	if m != nil {
		_ = os.Remove(filepath.Join(u.dir, m.Name))
	}
}

func (c *Core) installKind() string {
	c.envMu.Lock()
	defer c.envMu.Unlock()
	return c.installK
}

func (c *Core) checkUpdateEnabled() bool {
	if c.updateChannel() == "off" {
		return false
	}
	v, ok := c.client.get("check_update").(bool)
	return !ok || v
}

// updateChannel 客户端设置 update_channel：stable（默认，只看正式版）| beta（预发布版也算）| off（不自动检查，
// 用户点「检查更新」时仍按正式版查）。
func (c *Core) updateChannel() string {
	switch v, _ := c.client.get("update_channel").(string); v {
	case "beta", "off":
		return v
	}
	return "stable"
}

// ---------- 安装包与安装位置 ----------

// kindFits 安装方式与系统相符。
func kindFits(kind, goos string) bool {
	switch goos {
	case "darwin":
		return kind == installAppBundle
	case "windows":
		return kind == installInstaller || kind == installPortable
	case "linux":
		return kind == installDeb || kind == installRPM || kind == installTarball || kind == installAppImage
	}
	return false
}

// updatePackageName 某个安装方式、版本、架构的安装包文件名（与 .github/workflows/build.yml 发布的文件名一致，
// docs/desktop.md §16）；没有这种安装包或这个架构时为空。
func updatePackageName(kind, ver, goarch string) string {
	ver = strings.TrimPrefix(ver, "v")
	if ver == "" || (goarch != "amd64" && goarch != "arm64") {
		return ""
	}
	// 原生客户端的资产一律 LemonNote-Desktop-<版本>-<平台>-<架构>.<扩展名>（§16；Wails 托盘版服务端的 LemonNote-<版本>-… 不是它）
	win, lin := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch], map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	p := "LemonNote-Desktop-" + ver + "-"
	switch kind {
	case installAppBundle:
		return p + "macos-universal.dmg"
	case installInstaller:
		return p + "windows-" + win + "-setup.exe"
	case installPortable:
		return p + "windows-" + win + "-portable.zip"
	case installDeb:
		return p + "linux-" + lin + ".deb"
	case installRPM:
		return p + "linux-" + lin + ".rpm"
	case installTarball:
		return p + "linux-" + lin + ".tar.gz"
	case installAppImage:
		return p + "linux-" + lin + ".AppImage"
	}
	return ""
}

// installPlan 这台电脑怎么在线安装。
type installPlan struct {
	kind     string
	asset    string // 安装包文件名（还不知道版本时为空）
	target   string // 要替换的：LemonNote.app、程序目录或 AppImage 文件
	relaunch string // 装好后打开的：LemonNote.app、界面程序或 AppImage 文件
	core     string // AppImage 里核心的相对路径（替换程序据此解出新核心检查版本）
	action   string // restart | manual
	reason   string // 不能在线安装的原因（空表示可以）
}

func (u *updater) plan(ver string) installPlan {
	kind := u.c.installKind()
	p := installPlan{kind: kind, action: updateActionRestart}
	if kind == installDeb || kind == installRPM {
		p.action = updateActionManual
	}
	switch {
	case kind == "":
		p.reason = "界面没有报告安装方式（开发版不能在线升级）"
		return p
	case !kindFits(kind, u.o.GOOS):
		p.reason = fmt.Sprintf("安装方式 %s 与系统不符", kind)
		return p
	}
	p.asset = updatePackageName(kind, ver, u.o.GOARCH)
	if ver != "" && p.asset == "" {
		p.reason = fmt.Sprintf("没有 %s 架构的安装包", u.o.GOARCH)
		return p
	}
	if p.action == updateActionManual {
		return p
	}
	target, relaunch, core, err := u.locate(kind)
	if err != nil {
		p.reason = err.Error()
		return p
	}
	p.target, p.relaunch, p.core = target, relaunch, core
	if kind != installInstaller { // 安装程序按用户安装，自己处理位置与权限
		if err := canWriteDir(filepath.Dir(target)); err != nil {
			p.reason = err.Error()
		}
	}
	return p
}

// locate 按核心程序的位置推出要替换的东西（docs/desktop.md §3.2）。
func (u *updater) locate(kind string) (target, relaunch, core string, err error) {
	exe := u.o.Exe
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return "", "", "", fmt.Errorf("找不到核心程序：%v", err)
		}
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	dir := filepath.Dir(exe)
	switch kind {
	case installAppBundle:
		// <X>.app/Contents/Helpers/lemon-note-core
		app := filepath.Dir(filepath.Dir(dir))
		if filepath.Base(dir) != "Helpers" || filepath.Base(filepath.Dir(dir)) != "Contents" || !strings.HasSuffix(app, ".app") {
			return "", "", "", fmt.Errorf("核心不在 %s 里运行（开发版），不能在线升级", appBundleName)
		}
		if strings.Contains(app, "/AppTranslocation/") || strings.HasPrefix(app, "/Volumes/") {
			return "", "", "", fmt.Errorf("Lemon Note 是直接从下载位置或 DMG 里运行的，请先把 %s 拖进「应用程序」文件夹再升级", appBundleName)
		}
		return app, app, "", nil
	case installInstaller, installPortable:
		ui := filepath.Join(dir, uiProgName+".exe")
		if st, err := os.Stat(ui); err != nil || !st.Mode().IsRegular() {
			return "", "", "", fmt.Errorf("程序目录里没有 %s.exe（开发版不能在线升级）", uiProgName)
		}
		return dir, ui, "", nil
	case installTarball:
		// 解压版：界面程序与核心在同一个目录（tar.gz 里的顶层目录），整目录替换
		ui := filepath.Join(dir, uiProgName)
		if st, err := os.Stat(ui); err != nil || !st.Mode().IsRegular() {
			return "", "", "", fmt.Errorf("程序目录里没有 %s（开发版不能在线升级）", uiProgName)
		}
		return dir, ui, "", nil
	case installAppImage:
		// AppImage 运行时设置 APPIMAGE（.AppImage 文件）与 APPDIR（挂载点），核心随界面继承
		img, mnt := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
		if img == "" || mnt == "" || !filepath.IsAbs(img) {
			return "", "", "", fmt.Errorf("核心不在 AppImage 里运行，不能在线升级")
		}
		if st, err := os.Stat(img); err != nil || !st.Mode().IsRegular() {
			return "", "", "", fmt.Errorf("找不到正在运行的 AppImage 文件 %s", img)
		}
		if r, err := filepath.EvalSymlinks(img); err == nil {
			img = r
		}
		if r, err := filepath.EvalSymlinks(mnt); err == nil {
			mnt = r
		}
		rel, err := filepath.Rel(mnt, exe)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", "", "", fmt.Errorf("核心不在 AppImage 里运行，不能在线升级")
		}
		return img, img, filepath.ToSlash(rel), nil
	}
	return "", "", "", fmt.Errorf("安装方式 %s 不能自动替换", kind)
}

// canWriteDir 能在 dir 里建文件（替换时在旁边建临时目录再改名）。
func canWriteDir(dir string) error {
	f, err := os.CreateTemp(dir, ".lemon-note-write-test-*")
	if err != nil {
		return fmt.Errorf("没有权限写入 %s（用安装 Lemon Note 的账号运行，或者手动下载新版本安装）", dir)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// ---------- update.check ----------

// update.check {refresh?} → 见 docs/desktop.md §16（同 Lemi §11.4）
func (c *Core) mUpdateCheck(ctx context.Context, p json.RawMessage) (any, error) {
	if !c.updater.enabled() {
		return nil, c.updater.unavailable()
	}
	var in struct {
		Refresh bool `json:"refresh"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if err := c.updater.check(ctx, in.Refresh); err != nil {
		return nil, err
	}
	return c.updater.view(), nil
}

// check 需要时联网查询。refresh（用户点「检查更新」）：距上次查询不到 1 分钟时用上次的结果；
// 自动检查（不带 refresh）：设置关了 check_update 时不联网，开着时上次查询超过 6 小时才再查，失败不报错（结果的 error 里带原因）。
func (u *updater) check(ctx context.Context, refresh bool) error {
	u.checkMu.Lock()
	defer u.checkMu.Unlock()
	beta := u.c.updateChannel() == "beta"
	u.mu.Lock()
	at, cerr := u.checkedAt, u.checkErr
	if u.checkedBeta != beta {
		at = time.Time{} // 换了通道：上次的结果不算
	}
	u.mu.Unlock()
	need := false
	if refresh {
		need = at.IsZero() || time.Since(at) >= updateMinInterval
	} else if u.c.checkUpdateEnabled() {
		need = at.IsZero() || time.Since(at) >= updateAutoInterval
	}
	if !need {
		if refresh && cerr != "" {
			return Errf(CodeUpdateFailed, "%s", cerr)
		}
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rel, err := (&selfupdate.Updater{APIURL: u.o.APIURL, PortalBase: u.o.PortalBase, Client: u.o.Client, Beta: beta}).Check(cctx)
	if ctx.Err() != nil {
		// 界面取消了：不算一次查询
		return toRPCError(ctx.Err())
	}
	u.mu.Lock()
	u.checkedAt, u.checkedBeta = time.Now(), beta
	if err != nil {
		u.checkErr = err.Error()
	} else {
		u.rel, u.checkErr = rel, ""
	}
	u.mu.Unlock()
	if err != nil {
		u.c.log.Info("检查客户端更新失败", "err", err)
		if refresh {
			return Errf(CodeUpdateFailed, "%s", err.Error())
		}
		return nil
	}
	latest := ""
	if rel != nil {
		latest = rel.Version
	}
	u.c.log.Info("检查客户端更新", "current", u.o.Current, "latest", latest)
	return nil
}

func (u *updater) release() *selfupdate.Release {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.rel
}

// view 是 update.check 的返回。
func (u *updater) view() map[string]any {
	u.mu.Lock()
	rel, at, cerr := u.rel, u.checkedAt, u.checkErr
	u.mu.Unlock()
	out := map[string]any{"current": u.o.Current, "latest": "", "newer": false, "notes": "", "url": "", "published_at": int64(0),
		"asset": nil, "can_install": false, "reason": "", "action": updateActionRestart, "install_kind": u.c.installKind(),
		"checked_at": int64(0), "error": cerr, "downloaded": ""}
	if !at.IsZero() {
		out["checked_at"] = at.UnixMilli()
	}
	ver := ""
	if rel != nil {
		ver = rel.Version
		out["latest"], out["notes"], out["url"] = rel.Version, rel.Notes, rel.URL
		if !rel.PublishedAt.IsZero() {
			out["published_at"] = rel.PublishedAt.UnixMilli()
		}
	}
	p := u.plan(ver)
	out["action"] = p.action
	newer := rel != nil && selfupdate.Compare(rel.Version, u.o.Current) > 0
	out["newer"] = newer
	reason := ""
	switch {
	case rel == nil && cerr != "":
		reason = cerr // 已经是「检查新版本失败：…」
	case rel == nil && at.IsZero():
		reason = "还没有检查过更新"
	case rel == nil:
		reason = "还没有发布任何正式版"
	case !newer:
		reason = "已是最新版本"
	case p.reason != "":
		reason = p.reason
	default:
		if a := rel.Asset(p.asset); a != nil {
			out["asset"] = map[string]any{"name": a.Name, "size": a.Size}
		} else {
			reason = fmt.Sprintf("这个版本没有本平台的安装包（%s）", p.asset)
		}
		if reason == "" && (rel.Asset(selfupdate.SumsName) == nil || rel.Asset(selfupdate.SigName) == nil) {
			reason = "这个版本缺少签名清单（SHA256SUMS、SHA256SUMS.sig），不能在线安装"
		}
	}
	out["can_install"], out["reason"] = reason == "", reason
	if m := u.manifest(); m != nil && rel != nil && m.Version == rel.Version && m.Name == p.asset {
		if st, err := os.Stat(filepath.Join(u.dir, m.Name)); err == nil && st.Mode().IsRegular() {
			out["downloaded"] = filepath.Join(u.dir, m.Name)
		}
	}
	return out
}

// ---------- update.download ----------

// update.download {op?} → {path, version, size, sha256}；进行中发 file.progress {op, done, total, finished?}
func (c *Core) mUpdateDownload(ctx context.Context, p json.RawMessage) (any, error) {
	u := c.updater
	if !u.enabled() {
		return nil, u.unavailable()
	}
	var in struct {
		Op string `json:"op"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if !u.downloading.CompareAndSwap(false, true) {
		return nil, Errf(CodeUpdateFailed, "正在下载新版本，请等这次下载结束")
	}
	defer u.downloading.Store(false)
	if u.release() == nil {
		// 还没查过：用户主动要下载，按「检查更新」联网查一次
		if err := u.check(ctx, true); err != nil {
			return nil, err
		}
	}
	rel := u.release()
	if rel == nil {
		return nil, Errf(CodeUpdateUnavailable, "还没有发布任何正式版")
	}
	if selfupdate.Compare(rel.Version, u.o.Current) <= 0 {
		return nil, Errf(CodeUpdateUnavailable, "已是最新版本（不接受降级或重复安装）")
	}
	plan := u.plan(rel.Version)
	if plan.reason != "" {
		return nil, Errf(CodeUpdateUnavailable, "%s", plan.reason)
	}
	pkg, sumsA, sigA := rel.Asset(plan.asset), rel.Asset(selfupdate.SumsName), rel.Asset(selfupdate.SigName)
	if pkg == nil {
		return nil, Errf(CodeUpdateUnavailable, "这个版本没有本平台的安装包（%s）", plan.asset)
	}
	if sumsA == nil || sigA == nil {
		return nil, Errf(CodeUpdateUnavailable, "这个版本缺少签名清单（SHA256SUMS、SHA256SUMS.sig），不能在线安装")
	}
	return u.download(ctx, rel.Version, pkg, sumsA, sigA, in.Op)
}

func (u *updater) download(ctx context.Context, ver string, pkg, sumsA, sigA *selfupdate.Asset, op string) (map[string]any, error) {
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return nil, Errf(CodeIOError, "无法创建 %s：%v", u.dir, err)
	}
	dest := filepath.Join(u.dir, pkg.Name)
	// 先验签名清单，再下载大文件
	sums, err := u.fetchAsset(ctx, sumsA, 1<<20)
	if err != nil {
		return nil, err
	}
	sig, err := u.fetchAsset(ctx, sigA, 4<<10)
	if err != nil {
		return nil, err
	}
	if err := selfupdate.VerifySums(u.o.PublicKey, sums, sig); err != nil {
		u.c.log.Warn("客户端更新的签名清单验签失败", "version", ver)
		return nil, Errf(CodeUpdateBadSignature, "发布签名无效：SHA256SUMS 不是 Lemon Note 官方签发的，拒绝安装")
	}
	list, err := selfupdate.ParseSums(sums)
	if err != nil {
		return nil, Errf(CodeUpdateBadSignature, "签名清单格式不正确：%v", err)
	}
	want, ok := list[pkg.Name]
	if !ok {
		return nil, Errf(CodeUpdateBadSignature, "签名清单里没有 %s（清单与版本 %s 不符），拒绝安装", pkg.Name, ver)
	}
	result := func(n int64) map[string]any {
		return map[string]any{"path": dest, "version": ver, "size": n, "sha256": want}
	}
	// 已经下载并校验过同一个包
	if m := u.manifest(); m != nil && m.Name == pkg.Name && m.Version == ver && m.SHA256 == want {
		if got, n, err := sha256File(dest); err == nil && got == want {
			prog := u.newProgress(op, n)
			prog.done = n
			prog.finish()
			return result(n), nil
		}
	}
	u.dropDownload(u.manifest())
	part := dest + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, Errf(CodeIOError, "无法写入 %s：%v", u.dir, err)
	}
	saved := false
	defer func() {
		if !saved {
			_ = f.Close()
			_ = os.Remove(part)
		}
	}()
	resp, err := u.getAsset(ctx, pkg)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	total := pkg.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	if total <= 0 {
		total = -1
	}
	prog := u.newProgress(op, total)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), &progressReader{r: io.LimitReader(resp.Body, maxUpdatePackage+1), p: prog})
	if err != nil {
		if ctx.Err() != nil {
			return nil, toRPCError(ctx.Err())
		}
		return nil, Errf(CodeUpdateFailed, "下载 %s 失败：%v", pkg.Name, err)
	}
	if n > maxUpdatePackage {
		return nil, Errf(CodeUpdateFailed, "%s 超过大小上限", pkg.Name)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		u.c.log.Warn("客户端更新的安装包与签名清单不一致，已删除", "name", pkg.Name)
		return nil, Errf(CodeUpdateBadSignature, "安装包 %s 的 SHA-256 与签名清单不一致，已删除", pkg.Name)
	}
	if err := f.Sync(); err != nil {
		return nil, Errf(CodeIOError, "写入失败：%v", err)
	}
	if err := f.Close(); err != nil {
		return nil, Errf(CodeIOError, "写入失败：%v", err)
	}
	if err := os.Rename(part, dest); err != nil {
		return nil, Errf(CodeIOError, "保存失败：%v", err)
	}
	saved = true
	m := updateManifest{Name: pkg.Name, Version: ver, SHA256: want, Size: n, At: time.Now().UnixMilli()}
	b, _ := json.Marshal(m)
	if err := writeFileAtomic(filepath.Join(u.dir, updateManifestName), b, 0o600); err != nil {
		_ = os.Remove(dest)
		return nil, Errf(CodeIOError, "保存失败：%v", err)
	}
	u.prune(pkg.Name)
	prog.finish()
	u.c.log.Info("已下载并校验客户端新版本", "version", ver, "name", pkg.Name, "size", n)
	return result(n), nil
}

// getAsset 先从文件自己的地址（官网镜像或 GitHub）取，失败且有备用地址（GitHub）时改用备用地址。
func (u *updater) getAsset(ctx context.Context, a *selfupdate.Asset) (*http.Response, error) {
	resp, err := u.get(ctx, a.URL)
	if err != nil && a.Fallback != "" && a.Fallback != a.URL && ctx.Err() == nil {
		u.c.log.Info("官网镜像下载失败，改从 GitHub 下载", "name", a.Name, "err", err)
		return u.get(ctx, a.Fallback)
	}
	return resp, err
}

func (u *updater) fetchAsset(ctx context.Context, a *selfupdate.Asset, limit int64) ([]byte, error) {
	b, err := u.fetch(ctx, a.URL, limit)
	if err != nil && a.Fallback != "" && a.Fallback != a.URL && ctx.Err() == nil {
		u.c.log.Info("官网镜像下载失败，改从 GitHub 下载", "name", a.Name, "err", err)
		return u.fetch(ctx, a.Fallback, limit)
	}
	return b, err
}

// get 下载用：只许 HTTPS。
func (u *updater) get(ctx context.Context, rawURL string) (*http.Response, error) {
	if !strings.HasPrefix(rawURL, "https://") {
		return nil, Errf(CodeUpdateFailed, "下载地址不是 HTTPS，已拒绝")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, Errf(CodeUpdateFailed, "下载地址不正确：%v", err)
	}
	req.Header.Set("User-Agent", selfupdate.UserAgent())
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := u.o.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, toRPCError(ctx.Err())
		}
		return nil, Errf(CodeUpdateFailed, "下载 %s 失败：%v", path.Base(rawURL), shortNetErr(err))
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, Errf(CodeUpdateFailed, "下载 %s 失败：HTTP %d", path.Base(rawURL), resp.StatusCode)
	}
	return resp, nil
}

func (u *updater) fetch(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	resp, err := u.get(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, toRPCError(ctx.Err())
		}
		return nil, Errf(CodeUpdateFailed, "下载 %s 失败：%v", path.Base(rawURL), err)
	}
	if int64(len(b)) > limit {
		return nil, Errf(CodeUpdateFailed, "%s 超过大小上限", path.Base(rawURL))
	}
	return b, nil
}

// sha256File 文件的 SHA-256（小写十六进制）与大小。
func sha256File(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// updateProgress 下载进度：file.progress {op, done, total}（total 未知为 -1），最多每 100 毫秒一次，结束时带 finished 再发一次。
type updateProgress struct {
	c     *Core
	op    string
	total int64
	mu    sync.Mutex
	done  int64
	last  time.Time
}

func (u *updater) newProgress(op string, total int64) *updateProgress {
	return &updateProgress{c: u.c, op: op, total: total}
}

func (p *updateProgress) add(n int) {
	if p.op == "" {
		return
	}
	p.mu.Lock()
	p.done += int64(n)
	emit := time.Since(p.last) >= 100*time.Millisecond
	if emit {
		p.last = time.Now()
	}
	done, total := p.done, p.total
	p.mu.Unlock()
	if emit {
		p.c.emit("file.progress", map[string]any{"op": p.op, "done": done, "total": total})
	}
}

func (p *updateProgress) finish() {
	if p.op == "" {
		return
	}
	p.mu.Lock()
	done, total := p.done, p.total
	p.mu.Unlock()
	p.c.emit("file.progress", map[string]any{"op": p.op, "done": done, "total": total, "finished": true})
}

type progressReader struct {
	r io.Reader
	p *updateProgress
}

func (pr *progressReader) Read(b []byte) (int, error) {
	n, err := pr.r.Read(b)
	if n > 0 {
		pr.p.add(n)
	}
	return n, err
}

// ---------- update.apply ----------

// update.apply {path, pid?} → {action: "quit", version, helper} | {action: "manual", version, path, command, message}
func (c *Core) mUpdateApply(ctx context.Context, p json.RawMessage) (any, error) {
	u := c.updater
	if !u.enabled() {
		return nil, u.unavailable()
	}
	var in struct {
		Path string `json:"path"`
		PID  int    `json:"pid"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	m := u.manifest()
	if m == nil {
		return nil, Errf(CodeUpdateUnavailable, "还没有下载新版本（先用 update.download 下载）")
	}
	pkg := filepath.Join(u.dir, m.Name)
	if in.Path == "" || filepath.Clean(in.Path) != pkg {
		return nil, badRequest("只能安装 update.download 下载并校验过的安装包")
	}
	if selfupdate.Compare(m.Version, u.o.Current) <= 0 {
		return nil, Errf(CodeUpdateUnavailable, "不接受降级或重复安装（当前 %s，安装包 %s）", u.o.Current, m.Version)
	}
	plan := u.plan(m.Version)
	if plan.reason != "" {
		return nil, Errf(CodeUpdateUnavailable, "%s", plan.reason)
	}
	if plan.asset != m.Name {
		return nil, Errf(CodeUpdateUnavailable, "安装包 %s 不适用于这台电脑（应为 %s）", m.Name, plan.asset)
	}
	// 再核对一次：下载之后文件不能被动过
	if got, _, err := sha256File(pkg); err != nil || got != m.SHA256 {
		u.dropDownload(m)
		return nil, Errf(CodeUpdateBadSignature, "安装包已损坏或被改动，已删除，请重新下载")
	}
	if plan.action == updateActionManual {
		return map[string]any{"action": updateActionManual, "version": m.Version, "path": pkg, "command": manualInstallCommand(plan.kind, pkg),
			"message": fmt.Sprintf("Lemon Note %s 的安装包已下载并校验。Lemon Note 是用包管理器安装的，请在终端里运行下面的命令完成升级，然后重新打开 Lemon Note。", m.Version)}, nil
	}
	if !u.applying.CompareAndSwap(false, true) {
		return nil, Errf(CodeUpdateFailed, "已经在安装了")
	}
	helper, err := u.prepareHelper()
	if err != nil {
		u.applying.Store(false)
		return nil, err
	}
	var pids []int
	ui := in.PID
	if ui <= 0 {
		ui = os.Getppid()
	}
	if ui > 1 {
		pids = append(pids, ui)
	}
	if !u.o.NoWaitCore {
		pids = append(pids, os.Getpid())
	}
	hp := helperParams{data: c.dataDir, kind: plan.kind, pkg: pkg, sum: m.SHA256, ver: m.Version, target: plan.target, core: plan.core, pids: pids}
	if !u.o.NoRelaunch {
		hp.relaunch = plan.relaunch
	}
	args := helperArgs(hp)
	if err := selfupdate.SpawnDetached(helper, args...); err != nil {
		u.applying.Store(false)
		_ = os.RemoveAll(filepath.Dir(helper))
		return nil, Errf(CodeUpdateFailed, "启动替换程序失败：%v", err)
	}
	c.log.Info("已启动替换程序，等界面退出后安装", "version", m.Version, "kind", plan.kind, "target", plan.target)
	return map[string]any{"action": updateActionQuit, "version": m.Version, "helper": append([]string{helper}, args...)}, nil
}

// prepareHelper 把核心程序拷到 <数据目录>/update/helper-*/ 当替换程序：Windows 上运行中的 lemon-note-core.exe 不能被覆盖，
// 替换程序也不能在要替换的目录（或 AppImage 的挂载点）里运行；其他系统一样处理。
func (u *updater) prepareHelper() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", Errf(CodeUpdateFailed, "找不到核心程序：%v", err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return "", Errf(CodeIOError, "无法创建 %s：%v", u.dir, err)
	}
	dir, err := os.MkdirTemp(u.dir, "helper-")
	if err != nil {
		return "", Errf(CodeIOError, "无法创建替换程序目录：%v", err)
	}
	name := coreProgName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst := filepath.Join(dir, name)
	if err := copyExec(exe, dst, 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return "", Errf(CodeIOError, "准备替换程序失败：%v", err)
	}
	return dst, nil
}

// copyExec 拷贝程序文件（替换程序、AppImage），权限为 perm。
func copyExec(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// helperParams 替换程序的参数。
type helperParams struct {
	data, kind, pkg, sum, ver, target, relaunch, core string
	pids                                              []int
}

// helperArgs 替换程序的命令行（lemon-note-core desktop-update …，见 RunUpdateHelper）。
func helperArgs(p helperParams) []string {
	args := []string{"desktop-update", "--data", p.data, "--kind", p.kind, "--package", p.pkg, "--sha256", p.sum, "--version", p.ver, "--target", p.target}
	if p.core != "" {
		args = append(args, "--core", p.core)
	}
	for _, pid := range p.pids {
		args = append(args, "--wait-pid", strconv.Itoa(pid))
	}
	if p.relaunch != "" {
		args = append(args, "--relaunch", p.relaunch)
	}
	return args
}

// manualInstallCommand deb / rpm 的安装命令：用这台电脑上有的包管理器装刚下载并校验过的包。
func manualInstallCommand(kind, pkg string) string {
	q := shellQuote(pkg)
	has := func(bin string) bool {
		_, err := exec.LookPath(bin)
		return err == nil
	}
	switch kind {
	case installDeb:
		if has("apt") {
			return "sudo apt install " + q
		}
		return "sudo dpkg -i " + q
	case installRPM:
		switch {
		case has("dnf"):
			return "sudo dnf install " + q
		case has("zypper"):
			return "sudo zypper install " + q
		case has("yum"):
			return "sudo yum install " + q
		}
		return "sudo rpm -U " + q
	}
	return ""
}

// shellQuote 用单引号包起来（POSIX shell）。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// helloFields core.hello 里的升级信息：update_enabled（这个构建能否在线升级）；上次更新的结果：成功 updated，失败 update_error
// （核心这次运行内一直带着）。
func (u *updater) helloFields(out map[string]any) {
	out["update_enabled"] = u.enabled() && !u.c.isMobile()
	if u.last == nil {
		return
	}
	r := u.last
	if r.OK {
		out["updated"] = map[string]any{"from": r.From, "to": r.To, "at": r.At}
	} else {
		out["update_error"] = map[string]any{"version": r.To, "message": r.Message, "at": r.At}
	}
}
