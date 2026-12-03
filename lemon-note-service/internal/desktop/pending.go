package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
)

// 尚未实现的部分的占位（最小核心先用，后续提交逐个替换）。

func todo(name string) (any, error) {
	return nil, Errf(CodeNotImplemented, "%s 还没有实现", name)
}

type taskList struct {
	c  *Core
	mu sync.Mutex
}

func newTaskList(c *Core) *taskList     { return &taskList{c: c} }
func (t *taskList) cancelAll()          {}
func (t *taskList) busy(ws string) bool { return false }

type secretStore struct{}

func openSecrets(dir string) (*secretStore, error) { return &secretStore{}, nil }

type mcpListener struct{}

func newMCPListener(c *Core) *mcpListener { return &mcpListener{} }
func (m *mcpListener) close()             {}
func (c *Core) startMCP()                 {}
func (c *Core) mcpEnabled(ws string) bool { return false }
func (c *Core) setMCP(ws string, on bool) {}

type UpdateOptions struct{}
type updater struct{}

func newUpdater(c *Core) *updater                 { return &updater{} }
func (u *updater) startup()                       {}
func (u *updater) helloFields(out map[string]any) {}

type remote struct{}

func (r *remote) stop()       {}
func (c *Core) startRemotes() {}

func (c *Core) hasPending(ws string) bool                     { return false }
func (c *Core) pendingCount(ws string) int                    { return 0 }
func (c *Core) syncStatus(it wsItem) any                      { return nil }
func (c *Core) serverSpacesSummary(it wsItem) any             { return nil }
func (c *Core) activateServer(ctx context.Context, it wsItem) {}
func (c *Core) cacheModeChanged(old, cur wsItem)              {}
func (c *Core) forgetServer(it wsItem)                        {}
func (c *Core) openReplicaEngine(ctx context.Context, it wsItem) (*engineSlot, error) {
	return nil, Errf(CodeNotImplemented, "云端工作区还没有实现")
}
func (c *Core) serverAPI(ctx context.Context, it wsItem, call *apiCall, via string) (*http.Response, error) {
	return nil, Errf(CodeNotImplemented, "云端工作区还没有实现")
}

type stub = func(ctx context.Context, p json.RawMessage) (any, error)

func (c *Core) mIcons(ctx context.Context, p json.RawMessage) (any, error) { return todo("core.icons") }
func (c *Core) mPalette(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("core.palette")
}
func (c *Core) mCmdList(ctx context.Context, p json.RawMessage) (any, error) { return todo("cmd.list") }
func (c *Core) mWSAddServer(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("ws.add_server")
}
func (c *Core) mWSHost(ctx context.Context, p json.RawMessage) (any, error) { return todo("ws.host") }
func (c *Core) mWSUnhost(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("ws.unhost")
}
func (c *Core) mServerLogin(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.login")
}
func (c *Core) mServerMFA(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.mfa")
}
func (c *Core) mServerLogout(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.logout")
}
func (c *Core) mServerMe(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.me")
}
func (c *Core) mServerTrust(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.trust")
}
func (c *Core) mServerTOTPSetup(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.totp_setup")
}
func (c *Core) mServerTOTPConfirm(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.totp_confirm")
}
func (c *Core) mServerSpaces(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.spaces")
}
func (c *Core) mServerReconnect(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("server.reconnect")
}
func (c *Core) mAPIUpload(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("api.upload")
}
func (c *Core) mAPIDownload(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("api.download")
}
func (c *Core) mSyncStatus(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("sync.status")
}
func (c *Core) mSyncNow(ctx context.Context, p json.RawMessage) (any, error) { return todo("sync.now") }
func (c *Core) mSyncPause(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("sync.pause")
}
func (c *Core) mSyncResume(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("sync.resume")
}
func (c *Core) mSyncIssues(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("sync.issues")
}
func (c *Core) mSyncResolve(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("sync.resolve")
}
func (c *Core) mVaultSettingsGet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.settings.get")
}
func (c *Core) mVaultSettingsSet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.settings.set")
}
func (c *Core) mVaultFiles(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.files")
}
func (c *Core) mVaultConflicts(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.conflicts")
}
func (c *Core) mVaultResolveConflict(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.resolve_conflict")
}
func (c *Core) mVaultRecovery(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.recovery")
}
func (c *Core) mVaultSecretSet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.secret.set")
}
func (c *Core) mVaultSecretGet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.secret.get")
}
func (c *Core) mImportStart(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("import.start")
}
func (c *Core) mImportObsidianToVault(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("import.obsidian_to_vault")
}
func (c *Core) mTaskList(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("task.list")
}
func (c *Core) mTaskCancel(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("task.cancel")
}
func (c *Core) mMCPStatus(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("mcp.status")
}
func (c *Core) mMCPSet(ctx context.Context, p json.RawMessage) (any, error) { return todo("mcp.set") }
func (c *Core) mMCPResetToken(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("mcp.reset_token")
}
func (c *Core) mGraphGet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("graph.get")
}
func (c *Core) mUpdateCheck(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("update.check")
}
func (c *Core) mUpdateDownload(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("update.download")
}
func (c *Core) mUpdateApply(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("update.apply")
}

// flushOutbox 把一个云端工作区的外箱推完，返回剩余条数（同步引擎接上后实现）。
func (c *Core) flushOutbox(ctx context.Context, it wsItem) (int, error) {
	return c.pendingCount(it.ID), nil
}
