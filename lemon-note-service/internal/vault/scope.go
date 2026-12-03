package vault

import (
	"context"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
)

// 投影范围：哪些空间（或某页面下面）的页面写进仓库的哪个文件夹。
//   - 本地仓库：仓库的个人空间 → 仓库根；
//   - 托管后的仓库（vault.json settings.remote）：目标空间（target=page 时是该页面下面）→ 仓库根；
//   - 云端工作区的完整副本（Options.MultiSpace）：每个可见空间 → 仓库根下以空间名命名的文件夹（§8.2）。

type scope struct {
	SpaceID    string
	RootPageID string // 不为空时只投影这个页面下面的（页面本身不写文件，它的子页面在 Dir 里）
	Dir        string // 仓库内文件夹；空串是仓库根
}

// scopes 当前的投影范围。
func (v *Vault) scopes() []scope {
	s := v.Settings()
	if v.opts.MultiSpace && v.svc != nil {
		var out []scope
		used := map[string]bool{}
		for _, sp := range v.visibleSpaces() {
			name := SafeName(sp.Name, "Space")
			base := name
			for i := 2; used[strings.ToLower(name)]; i++ {
				name = base + " (" + itoa(i) + ")"
			}
			used[strings.ToLower(name)] = true
			out = append(out, scope{SpaceID: sp.ID, Dir: name})
		}
		return out
	}
	if s.Remote != nil && s.Remote.SpaceID != "" {
		return []scope{{SpaceID: s.Remote.SpaceID, RootPageID: deref(s.Remote.RootPageID)}}
	}
	return []scope{{SpaceID: v.Info.SpaceID}}
}

func itoa(i int) string { return strconv.Itoa(i) }

// visibleSpaces 副本里的空间（按名字排序，没删除的）。
func (v *Vault) visibleSpaces() []model.Space {
	var out []model.Space
	_ = v.svc.Inst.Store.Select(bg(), &out, "SELECT * FROM spaces WHERE deleted_at IS NULL ORDER BY name, id")
	return out
}

// scopeOf 页面属于哪个投影范围（不在任何范围里返回 false）。
func (v *Vault) scopeOf(p *model.Page) (scope, bool) {
	for _, sc := range v.scopes() {
		if p.SpaceID != sc.SpaceID {
			continue
		}
		if sc.RootPageID == "" {
			return sc, true
		}
		if p.ID == sc.RootPageID {
			return scope{}, false
		}
		if v.svc.Cat.IsDescendant(p.ID, sc.RootPageID) {
			return sc, true
		}
	}
	return scope{}, false
}

// scopeOfDir 仓库内文件夹在哪个投影范围里（取最长前缀）。
func (v *Vault) scopeOfDir(dir string) (scope, bool) {
	best, ok := scope{}, false
	for _, sc := range v.scopes() {
		if sc.Dir == "" || strings.EqualFold(dir, sc.Dir) || strings.HasPrefix(strings.ToLower(dir), strings.ToLower(sc.Dir)+"/") {
			if !ok || len(sc.Dir) > len(best.Dir) {
				best, ok = sc, true
			}
		}
	}
	return best, ok
}

// scopePages 投影范围里的全部页面。
func (v *Vault) scopePages() []catalog.PageMeta {
	var out []catalog.PageMeta
	for _, sc := range v.scopes() {
		for _, m := range v.svc.Cat.SpacePages(sc.SpaceID) {
			if sc.RootPageID != "" && (m.ID == sc.RootPageID || !v.svc.Cat.IsDescendant(m.ID, sc.RootPageID)) {
				continue
			}
			out = append(out, m)
		}
	}
	return out
}

// actor 写引擎时的操作者：本地仓库是本机所有者；托管后或副本是服务器上的用户（§9 副本引擎的本机身份）。
func (v *Vault) actor() string {
	if v.App != nil {
		if u := v.App.Owner(); u != nil {
			return u.ID
		}
	}
	return v.Info.OwnerID
}

func bg() context.Context { return context.Background() }
