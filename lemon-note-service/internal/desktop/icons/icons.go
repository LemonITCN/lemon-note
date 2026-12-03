// Package icons 是三端共用的图标集（docs/desktop.md §12.2，格式同 Lemi §8.2）：
//   - 网页版图标（lemon-note-console/src/components/icons/icons.ts，24×24、描边线宽 1.6）；
//   - 页面图标用的 Lucide 子集（名字 lucide:<名>，线宽 2，ISC 许可，见 LUCIDE_LICENSE）；
//   - 文件类型图标（名字 file:<类型>，带颜色，见 FileKind）。
//
// 生成器把 SVG 转成绝对坐标的 M / L / C / Z 路径命令，三端不需要 SVG 解析器。
package icons

//go:generate go run gen/main.go

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"sync"
)

type genPart struct {
	d       string
	stroke  bool
	fill    bool
	opacity float64
	dash    []float64
}

type genIcon struct {
	color string
	sw    float64
	parts []genPart
}

// Icon 是下发给界面的一个图标。
type Icon struct {
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Color string  `json:"color,omitempty"`
	SW    float64 `json:"sw,omitempty"` // 描边线宽（24 视窗下）；空为 1.6
	Parts []Part  `json:"parts"`
}

// Part 是图标的一个部件。D 是命令数组：["M",x,y]、["L",x,y]、["C",x1,y1,x2,y2,x,y]、["Z"]。
type Part struct {
	D       [][]any   `json:"d"`
	Stroke  bool      `json:"stroke"`
	Fill    bool      `json:"fill"`
	Opacity float64   `json:"opacity,omitempty"`
	Dash    []float64 `json:"dash,omitempty"`
}

var (
	once sync.Once
	all  map[string]Icon
)

func load() {
	all = make(map[string]Icon, len(generated))
	for name, g := range generated {
		ic := Icon{W: 24, H: 24, Color: g.color, SW: g.sw}
		for _, p := range g.parts {
			d, err := parseCmds(p.d)
			if err != nil {
				panic(fmt.Sprintf("图标 %s 的生成数据有误：%v", name, err))
			}
			ic.Parts = append(ic.Parts, Part{D: d, Stroke: p.stroke, Fill: p.fill, Opacity: p.opacity, Dash: p.dash})
		}
		all[name] = ic
	}
}

// All 返回全部图标（名字 → 图标）。不要修改返回值里的切片。
func All() map[string]Icon {
	once.Do(load)
	return all
}

// Get 取一个图标。
func Get(name string) (Icon, bool) {
	once.Do(load)
	ic, ok := all[name]
	return ic, ok
}

// parseCmds 把 "M12 5L12 19C…Z" 拆成命令数组。
func parseCmds(s string) ([][]any, error) {
	var out [][]any
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == ',' {
			i++
			continue
		}
		n := map[byte]int{'M': 2, 'L': 2, 'C': 6, 'Z': 0}[c]
		if _, ok := map[byte]bool{'M': true, 'L': true, 'C': true, 'Z': true}[c]; !ok {
			return nil, fmt.Errorf("未知命令 %q", c)
		}
		i++
		cmd := []any{string(c)}
		for k := 0; k < n; k++ {
			for i < len(s) && (s[i] == ' ' || s[i] == ',') {
				i++
			}
			j := i
			for j < len(s) && (s[j] == '-' || s[j] == '.' || s[j] >= '0' && s[j] <= '9' || s[j] == 'e') {
				if j > i && s[j] == '-' && s[j-1] != 'e' {
					break
				}
				j++
			}
			f, err := strconv.ParseFloat(s[i:j], 64)
			if err != nil {
				return nil, fmt.Errorf("数字不正确：%q", s[i:j])
			}
			cmd = append(cmd, f)
			i = j
		}
		out = append(out, cmd)
	}
	return out, nil
}

// FileKind 按扩展名给出文件类型图标名（file:<类型>）。
func FileKind(name string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	switch ext {
	case "pdf":
		return "file:pdf"
	case "png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "heic", "avif", "tif", "tiff", "ico":
		return "file:image"
	case "mp4", "mov", "webm", "mkv", "m4v", "avi":
		return "file:video"
	case "mp3", "wav", "m4a", "flac", "aac", "ogg", "opus":
		return "file:audio"
	case "zip", "rar", "7z", "tar", "gz", "tgz", "bz2", "xz":
		return "file:archive"
	case "doc", "docx", "pages", "odt", "rtf":
		return "file:doc"
	case "xls", "xlsx", "numbers", "ods", "csv", "tsv":
		return "file:sheet"
	case "ppt", "pptx", "key", "odp":
		return "file:slide"
	case "json", "yaml", "yml", "toml", "xml":
		return "file:json"
	case "md", "markdown":
		return "file:markdown"
	case "txt", "log":
		return "file:text"
	case "go", "js", "ts", "py", "java", "c", "cpp", "h", "rs", "swift", "kt", "cs", "rb", "php", "sh", "sql", "html", "css", "vue":
		return "file:code"
	}
	return "file:generic"
}
