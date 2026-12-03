package desktop

import (
	"context"
	"encoding/json"
	"sync"
)

// 尚未实现的部分的占位（后续提交逐个替换）。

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

func (c *Core) mWSHost(ctx context.Context, p json.RawMessage) (any, error) { return todo("ws.host") }
func (c *Core) mWSUnhost(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("ws.unhost")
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
