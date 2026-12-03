package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render"
)

// 绘制结果的磁盘缓存（docs/desktop.md §12.3）：<缓存目录>/render/<前两位>/<哈希>.json，按最近使用淘汰，总量 256 MB。
// 公共引擎自己有 64 MB 的内存缓存；磁盘缓存让重启后打开同一页面不用重新排 Mermaid、Graphviz、公式、图表。
// 键 = 方法 + 参数 + 生效的主题、强调色与界面字体度量（和内存缓存同一口径）。白板、图谱、代码着色随编辑变化太快，不进磁盘。

var diskCachedRender = map[string]bool{
	"render.mermaid": true, "render.graphviz": true, "render.math": true, "render.chart": true, "render.chart_svg": true,
	"render.mindmap": true, "render.markdown": true, "render.icon_bitmap": true,
}

// renderCacheLimit 磁盘缓存上限。
var renderCacheLimit int64 = 256 << 20

type renderCache struct {
	dir string
	mu  sync.Mutex
	// 懒加载的索引：路径 → 大小与最近使用时间
	loaded bool
	files  map[string]rcEntry
	total  int64
	// metrics 当前界面字体度量的指纹（core.hello / core.set_theme 给的）
	metrics string
}

type rcEntry struct {
	size int64
	used time.Time
}

func newRenderCache(dir string) *renderCache {
	return &renderCache{dir: dir, files: map[string]rcEntry{}}
}

func (rc *renderCache) setMetrics(m json.RawMessage) {
	if len(m) == 0 || string(m) == "null" {
		return
	}
	h := sha256.Sum256(m)
	rc.mu.Lock()
	rc.metrics = hex.EncodeToString(h[:8])
	rc.mu.Unlock()
}

func (rc *renderCache) load() {
	if rc.loaded {
		return
	}
	rc.loaded = true
	_ = filepath.WalkDir(rc.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, e := d.Info(); e == nil {
			rc.files[p] = rcEntry{size: info.Size(), used: info.ModTime()}
			rc.total += info.Size()
		}
		return nil
	})
}

func (rc *renderCache) key(name string, params json.RawMessage) string {
	var in struct {
		Theme  string `json:"theme"`
		Accent string `json:"accent"`
	}
	_ = json.Unmarshal(params, &in)
	th := render.Theme(in.Theme, in.Accent)
	rc.mu.Lock()
	mk := rc.metrics
	rc.mu.Unlock()
	h := sha256.New()
	for _, s := range []string{name, th.Name, th.AccentName, mk} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	h.Write(params)
	sum := hex.EncodeToString(h.Sum(nil))
	return filepath.Join(rc.dir, sum[:2], sum+".json")
}

func (rc *renderCache) get(p string) (json.RawMessage, bool) {
	b, err := os.ReadFile(p)
	if err != nil || !json.Valid(b) {
		return nil, false
	}
	now := time.Now()
	_ = os.Chtimes(p, now, now)
	rc.mu.Lock()
	if e, ok := rc.files[p]; ok {
		e.used = now
		rc.files[p] = e
	}
	rc.mu.Unlock()
	return b, true
}

func (rc *renderCache) put(p string, b []byte) {
	if int64(len(b)) > renderCacheLimit/16 {
		return // 太大的结果不进磁盘
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	if err := writeFileAtomic(p, b, 0o644); err != nil {
		return
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.load()
	if old, ok := rc.files[p]; ok {
		rc.total -= old.size
	}
	rc.files[p] = rcEntry{size: int64(len(b)), used: time.Now()}
	rc.total += int64(len(b))
	if rc.total <= renderCacheLimit {
		return
	}
	// 超了：按最近使用时间从旧到新删，删到上限的 90%
	type kv struct {
		p string
		e rcEntry
	}
	list := make([]kv, 0, len(rc.files))
	for k, e := range rc.files {
		list = append(list, kv{k, e})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].e.used.Before(list[j].e.used) })
	for _, x := range list {
		if rc.total <= renderCacheLimit*9/10 {
			break
		}
		if x.p == p {
			continue
		}
		_ = os.Remove(x.p)
		rc.total -= x.e.size
		delete(rc.files, x.p)
	}
}

// wrap 给一个绘制方法加上磁盘缓存。出错不缓存。
func (rc *renderCache) wrap(name string, h Handler) Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		if len(params) == 0 {
			params = json.RawMessage("{}")
		}
		p := rc.key(name, params)
		if b, ok := rc.get(p); ok {
			return b, nil
		}
		res, err := h(ctx, params)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(res)
		if err != nil {
			return res, nil
		}
		rc.put(p, b)
		return json.RawMessage(b), nil
	}
}

// stats 条数与字节数（core.trim_memory 不动磁盘缓存；换了字体度量也不用清：键里带度量指纹）。
func (rc *renderCache) stats() (n int, bytes int64) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.load()
	return len(rc.files), rc.total
}
