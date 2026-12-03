package desktop

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
)

// 在线升级（docs/desktop.md §16，照 Lemi §11.4：Ed25519 签名的 SHA256SUMS、后台下载、替换程序装好后重开）。
//
// 实现状态：发布流程还没有配置签名密钥（契约：「签名私钥放仓库 Secrets，没配置时关闭在线升级」），这个构建里没有内置发布公钥，
// 所以 update.* 一律回 update_unavailable（reason = "unsigned_build"），界面据此隐藏「检查更新」或提示去官网下载。
// 配置公钥后（构建时 -ldflags 写入 releasePublicKey）再接上 Lemi 的下载、验签与替换程序。

// releasePublicKey 发布签名公钥（base64，构建时写入；空表示没有配置）。
var releasePublicKey = ""

// UpdateOptions 在线升级的设置（测试用；零值为正式配置）。
type UpdateOptions struct {
	PublicKey ed25519.PublicKey
}

type updater struct {
	c *Core
}

func newUpdater(c *Core) *updater { return &updater{c: c} }

func (u *updater) enabled() bool {
	return len(u.c.opts.Update.PublicKey) == ed25519.PublicKeySize || releasePublicKey != ""
}

// startup 启动时读走上次升级的结果（没有配置时什么都不做）。
func (u *updater) startup() {}

// helloFields core.hello 里的升级信息。
func (u *updater) helloFields(out map[string]any) {
	out["update_enabled"] = u.enabled() && !u.c.isMobile()
}

func (u *updater) unavailable() error {
	return &Error{Code: CodeUpdateUnavailable, Message: "这个版本没有配置发布签名，在线升级已关闭，请到官网下载新版本",
		Extra: map[string]any{"reason": "unsigned_build"}}
}

// update.check {refresh?} → update_unavailable（见文件头）
func (c *Core) mUpdateCheck(ctx context.Context, p json.RawMessage) (any, error) {
	return nil, c.updater.unavailable()
}

// update.download {} → update_unavailable
func (c *Core) mUpdateDownload(ctx context.Context, p json.RawMessage) (any, error) {
	return nil, c.updater.unavailable()
}

// update.apply {} → update_unavailable
func (c *Core) mUpdateApply(ctx context.Context, p json.RawMessage) (any, error) {
	return nil, c.updater.unavailable()
}
