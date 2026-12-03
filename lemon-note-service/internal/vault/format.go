package vault

import (
	"bytes"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// ---------- 文件名（§6.4.1） ----------

// 标题里不能进文件名的字符换成全角；另把 Obsidian 双链里有特殊含义的 [ ] # ^ 也换掉，保证 [[路径]] 总能写出来。
var nameReplacer = strings.NewReplacer(
	"/", "／", "\\", "＼", ":", "：", "*", "＊", "?", "？", "\"", "＂", "<", "＜", ">", "＞", "|", "｜",
	"[", "［", "]", "］", "#", "＃", "^", "＾",
)

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// maxNameBytes 文件名主干（不含扩展名与「 (2)」）最多的字节数。
const maxNameBytes = 120

// SafeName 把标题变成文件名主干（不含扩展名）。空标题用 untitled。
func SafeName(title, untitled string) string {
	s := nameReplacer.Replace(title)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, ". ")
	if len(s) > maxNameBytes {
		cut := maxNameBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimRight(s[:cut], ". ")
	}
	if s == "" || s == "." || s == ".." {
		s = untitled
	}
	if strings.HasPrefix(s, "~$") || strings.HasPrefix(s, ".") {
		s = "_" + strings.TrimLeft(s, ".")
	}
	base := s
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	if windowsReserved[strings.ToUpper(base)] {
		s += "_"
	}
	return s
}

var dupSuffix = regexp.MustCompile(` \((\d+)\)$`)

// stripDup 去掉「 (2)」这类重名后缀。
func stripDup(stem string) string { return dupSuffix.ReplaceAllString(stem, "") }

// ---------- 排除与固定忽略（§6.1） ----------

// fixedIgnored 固定不进页面树的名字。
func fixedIgnored(name string) bool {
	switch name {
	case MetaDir, ".obsidian", ".git", ".trash", ".DS_Store", "Thumbs.db", "desktop.ini", ".Trash", "$RECYCLE.BIN", ".stfolder", ".stversions":
		return true
	}
	return strings.HasPrefix(name, "~$") || strings.HasSuffix(name, ".tmp") || strings.HasPrefix(name, ".~") ||
		strings.HasPrefix(name, "._") || name == ".dropbox" || name == ".dropbox.cache"
}

// matchExcluded 判断仓库内相对路径是否被 excluded（glob，支持 **）排除。
func matchExcluded(rel string, globs []string) bool {
	for _, g := range globs {
		g = strings.TrimSpace(strings.ReplaceAll(g, "\\", "/"))
		if g == "" {
			continue
		}
		if globMatch(g, rel) {
			return true
		}
		// 不带斜杠的模式按名字匹配任意层（与 .gitignore 习惯一致）
		if !strings.Contains(g, "/") && globMatch(g, path.Base(rel)) {
			return true
		}
	}
	return false
}

// globMatch 支持 *、?、[...] 与跨目录的 **。
func globMatch(pattern, name string) bool {
	if !strings.Contains(pattern, "**") {
		ok, _ := path.Match(pattern, name)
		return ok
	}
	parts := strings.SplitN(pattern, "**", 2)
	prefix, suffix := parts[0], strings.TrimPrefix(parts[1], "/")
	if !strings.HasPrefix(name, prefix) {
		if ok, _ := path.Match(strings.TrimSuffix(prefix, "/"), name); !ok || suffix != "" {
			return false
		}
		return true
	}
	rest := strings.TrimPrefix(name, prefix)
	if suffix == "" {
		return true
	}
	segs := strings.Split(rest, "/")
	for i := range segs {
		if globMatch(suffix, strings.Join(segs[i:], "/")) {
			return true
		}
	}
	return false
}

// ---------- 同步盘冲突副本（§7.3） ----------

var conflictPatterns = []*regexp.Regexp{
	regexp.MustCompile(` \(\d+\)$`),                                     // 笔记 (1)
	regexp.MustCompile(`(?i)[ _-]conflict(ed)?( copy)?.*$`),             // 笔记.conflict / 笔记 (conflicted copy …)
	regexp.MustCompile(`(?i)\.conflict$`),                               //
	regexp.MustCompile(`(?i) \(.*conflicted copy.*\)$`),                 // Dropbox
	regexp.MustCompile(`(?i)\.sync-conflict-\d{8}-\d{6}(-[A-Z0-9]+)?$`), // Syncthing
	regexp.MustCompile(`-[A-Za-z0-9][A-Za-z0-9-]*-\d+$`),                // 笔记-主机名-2（OneDrive）
	regexp.MustCompile(`-[A-Za-z0-9][A-Za-z0-9.-]*$`),                   // 笔记-主机名
}

// looksLikeConflictCopy 文件名主干像同步盘的冲突副本（与 original 相比多了冲突后缀）。
func looksLikeConflictCopy(stem, original string) bool {
	if stem == original || !strings.HasPrefix(stem, original) {
		return false
	}
	tail := stem[len(original):]
	for _, re := range conflictPatterns {
		if loc := re.FindStringIndex(tail); loc != nil && loc[0] == 0 {
			return true
		}
	}
	return false
}

// ---------- front matter（§6.2） ----------

// splitFrontMatter 拆出开头的 --- … --- 块（只认文件第一行就是 ---）。返回 YAML 原文、正文、是否有 front matter。
func splitFrontMatter(src string) (string, string, bool) {
	if !strings.HasPrefix(src, "---\n") && src != "---" {
		return "", src, false
	}
	rest := src[4:]
	// 空 front matter：---\n---
	if strings.HasPrefix(rest, "---\n") || rest == "---" {
		body := strings.TrimPrefix(rest, "---")
		return "", strings.TrimPrefix(body, "\n"), true
	}
	idx := strings.Index(rest, "\n---\n")
	end := idx + 5
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			idx = len(rest) - 4
			end = len(rest)
		} else {
			return "", src, false
		}
	}
	return rest[:idx+1], rest[end:], true
}

// fmEntry 是 front matter 的一项。
type fmEntry struct {
	Key   string
	Value any
}

// renderFrontMatter 按给定顺序写 YAML：标量按需加引号，短列表写成流式 [a, b]，对象写成流式 {k: v}。
func renderFrontMatter(entries []fmEntry) string {
	if len(entries) == 0 {
		return ""
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range entries {
		k := &yaml.Node{Kind: yaml.ScalarNode, Value: e.Key, Tag: "!!str"}
		root.Content = append(root.Content, k, yamlValue(e.Value, true))
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(root)
	_ = enc.Close()
	return "---\n" + b.String() + "---\n"
}

func yamlValue(v any, top bool) *yaml.Node {
	switch x := v.(type) {
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
		for _, e := range x {
			n.Content = append(n.Content, yamlValue(e, false))
		}
		return n
	case []string:
		n := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
		for _, e := range x {
			n.Content = append(n.Content, yamlValue(e, false))
		}
		return n
	case map[string]any:
		n := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
		for _, k := range sortedKeys(x) {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, yamlValue(x[k], false))
		}
		return n
	case string:
		n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: x}
		if needsQuote(x) {
			n.Style = yaml.DoubleQuotedStyle
		}
		return n
	case bool:
		if x {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"}
	case float64:
		if x == float64(int64(x)) && x < 1e15 && x > -1e15 {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: formatNum(x)}
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: formatNum(x)}
	case int64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: formatNum(float64(x))}
	case int:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: formatNum(float64(x))}
	}
	n := &yaml.Node{}
	_ = n.Encode(v)
	return n
}

// needsQuote 字符串写成普通标量会被 YAML 读成别的类型或语法时加双引号。
func needsQuote(s string) bool {
	if s == "" {
		return true
	}
	var v any
	if err := yaml.Unmarshal([]byte("k: "+s), &v); err != nil {
		return true
	}
	m, ok := v.(map[string]any)
	if !ok {
		return true
	}
	got, ok := m["k"].(string)
	if !ok || got != s {
		return true
	}
	first, _ := utf8.DecodeRuneInString(s)
	return strings.ContainsAny(s, "\n\r\t") || strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") || strings.ContainsRune("[]{},&*#?|-<>=!%@`'\"", first)
}

// parseFrontMatter 解析 YAML，保持键的顺序。格式错误时返回 nil 与错误（调用方当作没有 front matter，原样保留正文）。
func parseFrontMatter(src string) ([]fmEntry, error) {
	if strings.TrimSpace(src) == "" {
		return nil, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(src), &root); err != nil {
		return nil, err
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil, nil
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out []fmEntry
	for i := 0; i+1 < len(m.Content); i += 2 {
		var v any
		if err := m.Content[i+1].Decode(&v); err != nil {
			continue
		}
		out = append(out, fmEntry{Key: m.Content[i].Value, Value: normYAML(v)})
	}
	return out, nil
}

// normYAML 把 YAML 解出的值规整成 JSON 形式（map[string]any、[]any、float64、bool、string；时间转字符串）。
func normYAML(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normYAML(e)
		}
		return x
	case map[any]any:
		m := map[string]any{}
		for k, e := range x {
			m[toStr(k)] = normYAML(e)
		}
		return m
	case []any:
		for i, e := range x {
			x[i] = normYAML(e)
		}
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	case float64, bool, string, nil:
		return x
	}
	return toStr(v)
}

func toStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	b, _ := yaml.Marshal(v)
	return strings.TrimSpace(string(b))
}

func formatNum(f float64) string {
	if f == float64(int64(f)) && f < 1e15 && f > -1e15 {
		return strings.TrimSuffix(strings.TrimSuffix(trimFloat(f), ".0"), ".")
	}
	return trimFloat(f)
}

func trimFloat(f float64) string {
	b, _ := yaml.Marshal(f)
	return strings.TrimSpace(string(b))
}

// ---------- 其他 ----------

// toLF 读入时兼容 CRLF；去掉 UTF-8 BOM。
func toLF(b []byte) string {
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	s := string(b)
	if strings.Contains(s, "\r") {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	}
	return s
}

// isMarkdown 是不是笔记文件。
func isMarkdown(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

func lowerKey(p string) string { return strings.ToLower(p) }

// hasLetter 字符串里有字母或数字（判断标题是否全是空白与标点）。
func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
