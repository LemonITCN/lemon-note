package markdown

import (
	"regexp"
	"strings"
)

// segment 是按行切出的一段：普通 Markdown 或 mermaid 图。
type segment struct {
	kind string // md | mermaid
	text string // md 的原文、mermaid 的代码
}

var (
	fenceOpenRe = regexp.MustCompile("^(```+|~~~+)\\s*([A-Za-z0-9_-]*)")
)

// splitBlocks 把正文切成 Markdown 段与 mermaid 图（mermaid 围栏单独成块，三端用 render.mermaid 画）。
func splitBlocks(src string) []segment {
	lines := strings.Split(src, "\n")
	var out []segment
	var buf []string
	flush := func() {
		if len(buf) > 0 && strings.TrimSpace(strings.Join(buf, "\n")) != "" {
			out = append(out, segment{kind: "md", text: strings.Join(buf, "\n")})
		}
		buf = nil
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
			if f := fenceOpenRe.FindStringSubmatch(line); f != nil {
			fence := f[1]
			lang := strings.ToLower(f[2])
			closing := strings.Repeat(fence[:1], len(fence))
			var body []string
			j := i + 1
			for ; j < len(lines); j++ {
				t := strings.TrimSpace(lines[j])
				if strings.HasPrefix(t, closing) && strings.Trim(t, "`~") == "" {
					break
				}
				body = append(body, lines[j])
			}
			if lang == "mermaid" {
				flush()
				out = append(out, segment{kind: "mermaid", text: strings.Join(body, "\n")})
				i = j
				continue
			}
			// 其他代码块原样留给 Markdown 解析
			buf = append(buf, line)
			buf = append(buf, body...)
			if j < len(lines) {
				buf = append(buf, lines[j])
			}
			i = j
			continue
		}
		buf = append(buf, line)
	}
	flush()
	return out
}
