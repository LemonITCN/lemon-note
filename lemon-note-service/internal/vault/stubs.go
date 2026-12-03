package vault

import (
	"context"
	"io"
	"os"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
)

// 投影与读回的占位实现（最小核心先用，后续提交替换）。

type projector struct{ v *Vault }

func newProjector(v *Vault) *projector { return &projector{v: v} }
func (p *projector) stop()             {}

type reader struct{}

func (r *reader) stop() {}

func (v *Vault) attach(s *app.Services) error      { return nil }
func (v *Vault) start(ctx context.Context) error   { return nil }
func (v *Vault) settingsChanged(old, cur Settings) {}

type attachStore struct {
	v   *Vault
	def files.Store
}

func newAttachStore(v *Vault, s *app.Services) files.Store { return nil }

func (a *attachStore) Put(r io.Reader, h files.Hint, max int64) (string, int64, error) {
	return a.def.Put(r, h, max)
}
func (a *attachStore) Open(sha string) (*os.File, error) { return a.def.Open(sha) }

// PagePath 返回页面文件的仓库内相对路径（占位）。
func (v *Vault) PagePath(id string) (string, bool) { return "", false }

// MoveToTrash 把文件或文件夹移进系统回收站（占位：直接改名到 .trash）。
func MoveToTrash(path string) error { return os.Rename(path, path+".trash") }
