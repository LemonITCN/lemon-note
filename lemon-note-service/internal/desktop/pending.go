package desktop

import (
	"context"
	"encoding/json"
)

// 尚未实现的部分的占位（后续提交逐个替换）。

func todo(name string) (any, error) {
	return nil, Errf(CodeNotImplemented, "%s 还没有实现", name)
}

type UpdateOptions struct{}
type updater struct{}

func newUpdater(c *Core) *updater                 { return &updater{} }
func (u *updater) startup()                       {}
func (u *updater) helloFields(out map[string]any) {}

func (c *Core) mVaultSecretSet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.secret.set")
}
func (c *Core) mVaultSecretGet(ctx context.Context, p json.RawMessage) (any, error) {
	return todo("vault.secret.get")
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
