package lnmd

import (
	"net/url"
	"strings"
	"sync"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// 本地仓库写法（docs/desktop.md §6.3）。服务端（RenderOptions.Vault 为 nil、Parse）的行为完全不变；
// 只有桌面仓库投影打开这些选项：
//
//   - 解析：识别 Obsidian 式双链 [[目标|显示文字]] 与嵌入 ![[目标]]，输出类型为 TypeWikilink 的行内节点
//     （attrs：target、alias、embed），由调用方（internal/vault）解析成页面 id、附件 id 或未解析链接；
//     行尾尾注多认一个键 block（{block=link} 表示页面链接块），段落上保留 block / width / height 属性。
//   - 渲染：页面提及写成 [[路径]]、页面链接写成 [[路径|显示文字]] 或 [显示文字](路径.md)、页面链接块写成
//     [[路径]]{block=link}、内嵌数据库写成 ![[路径]]、图片与附件的 lemon://file/<id> 换成仓库内路径。

// TypeWikilink 是解析出的双链行内节点（仅 ParseWith 的 Vault 选项下出现）。
const TypeWikilink = "wikilink"

// pRaw 是渲染时的原样文本（已经是 Markdown，不再转义）。
const pRaw = "\x00raw"

// 引擎里的站内地址。
const (
	HrefPage       = "lemon://page/"
	HrefFile       = "lemon://file/"
	HrefUnresolved = "lemon://unresolved/"
)

// ParseOptions 是解析选项。
type ParseOptions struct {
	// Vault 为真时识别双链与嵌入、{block=link} 尾注（§6.3）。
	Vault bool
}

// VaultLinks 给渲染提供仓库路径（§6.3）。
type VaultLinks interface {
	// Wiki 链接写法：true 为 [[…]]，false 为 [文字](路径.md)。
	Wiki() bool
	// PageTarget 页面（可带块 id 锚点）→ 文件里写的链接目标：Wiki 时不带 .md 扩展名，否则带；
	// 锚点写成 #标题文字。ok=false 表示页面不在仓库里（按服务端写法原样输出）。
	PageTarget(pageID, blockID string) (target string, ok bool)
	// FileTarget 附件 id → 仓库内路径（相对写法由实现决定）。
	FileTarget(fileID string) (target string, ok bool)
}

// ParseWith 带选项解析。
func ParseWith(md string, o ParseOptions) ([]Node, error) {
	if !o.Vault {
		return Parse(md)
	}
	nz := normalizeWith(md, true)
	doc := mdParserVault().Parse(text.NewReader(nz.src))
	c := &conv{src: nz.src, nz: nz, vault: true}
	return c.convChildren(doc), nil
}

// ReconcileParsed 与 Reconcile 相同，但新内容已经解析好（仓库读回时先把双链换成站内地址再对齐）。
func ReconcileParsed(original, parsed []Node, o RenderOptions) ([]Node, error) {
	return reconcileNodes(original, parsed, o)
}

var (
	gmVaultOnce   sync.Once
	gmVaultParser parser.Parser
)

func mdParserVault() parser.Parser {
	gmVaultOnce.Do(func() {
		gmVaultParser = parser.NewParser(
			parser.WithBlockParsers(
				util.Prioritized(parser.NewSetextHeadingParser(), 100),
				util.Prioritized(parser.NewThematicBreakParser(), 200),
				util.Prioritized(parser.NewListParser(), 300),
				util.Prioritized(parser.NewListItemParser(), 400),
				util.Prioritized(parser.NewCodeBlockParser(), 500),
				util.Prioritized(parser.NewATXHeadingParser(), 600),
				util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
				util.Prioritized(parser.NewBlockquoteParser(), 800),
				util.Prioritized(parser.NewParagraphParser(), 1000),
			),
			parser.WithInlineParsers(
				util.Prioritized(taskCheckParser{}, 0),
				util.Prioritized(parser.NewCodeSpanParser(), 100),
				util.Prioritized(wikiParser{}, 150),
				util.Prioritized(parser.NewLinkParser(), 200),
				util.Prioritized(parser.NewAutoLinkParser(), 300),
				util.Prioritized(parser.NewRawHTMLParser(), 400),
				util.Prioritized(emphasisParser{}, 500),
				util.Prioritized(strikeParser{}, 500),
				util.Prioritized(mathParser{}, 600),
			),
			parser.WithParagraphTransformers(
				util.Prioritized(extension.NewTableParagraphTransformer(), 200),
			),
			parser.WithASTTransformers(
				util.Prioritized(extension.NewTableASTTransformer(), 0),
			),
		)
	})
	return gmVaultParser
}

var kindWiki = ast.NewNodeKind("Wikilink")

type wikiNode struct {
	ast.BaseInline
	Target string
	Alias  string
	Embed  bool
	Raw    string
}

func (n *wikiNode) Kind() ast.NodeKind { return kindWiki }

func (n *wikiNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Target": n.Target, "Alias": n.Alias}, nil)
}

type wikiParser struct{}

func (wikiParser) Trigger() []byte { return []byte{'[', '!'} }

func (wikiParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, _ := block.PeekLine()
	embed := false
	s := string(line)
	if strings.HasPrefix(s, "!") {
		embed = true
		s = s[1:]
	}
	if !strings.HasPrefix(s, "[[") {
		return nil
	}
	inner, n, ok := scanWiki(s)
	if !ok {
		return nil
	}
	target, alias := splitWiki(inner)
	if strings.TrimSpace(target) == "" {
		return nil
	}
	consumed := n
	if embed {
		consumed++
	}
	raw := string(line[:consumed])
	block.Advance(consumed)
	return &wikiNode{Target: strings.TrimSpace(target), Alias: strings.TrimSpace(alias), Embed: embed, Raw: raw}
}

// scanWiki 从 "[[" 开头的文本里找配对的 "]]"（同一行，中间不能再有 "[[" 或 "]]"），返回内部文本与消耗的字节数。
func scanWiki(s string) (string, int, bool) {
	rest := s[2:]
	end := strings.Index(rest, "]]")
	if end <= 0 {
		return "", 0, false
	}
	inner := rest[:end]
	if strings.Contains(inner, "[[") || strings.ContainsAny(inner, "\n") {
		return "", 0, false
	}
	return inner, end + 4, true
}

// splitWiki 按第一个未转义的 | 切出目标与显示文字（表格里写成 \|）。
func splitWiki(inner string) (string, string) {
	for i := 0; i < len(inner); i++ {
		if inner[i] == '|' {
			t := inner[:i]
			t = strings.TrimSuffix(t, `\`)
			return t, inner[i+1:]
		}
	}
	return inner, ""
}

// ---------- 渲染 ----------

func (r *renderer) vault() VaultLinks { return r.o.Vault }

// vaultBlock 仓库写法下的块；ok=false 表示按普通写法渲染。
func (r *renderer) vaultBlock(n Node) (string, bool) {
	v := r.vault()
	if v == nil {
		return "", false
	}
	switch n.Type {
	case tImage:
		src := attrStr(n, "src")
		var target string
		if raw, ok := strings.CutPrefix(src, HrefUnresolved); ok {
			// 找不到的嵌入图片：还原成原来的 ![[…]]
			t, err := url.PathUnescape(raw)
			if err != nil {
				t = raw
			}
			target = t
		} else {
			id, ok := strings.CutPrefix(src, HrefFile)
			if !ok {
				return "", false
			}
			if target, ok = v.FileTarget(id); !ok {
				return "", false
			}
		}
		alt := oneLine(attrStr(n, "alt"))
		width, height, align := attrStr(n, "width"), attrStr(n, "height"), attrStr(n, "align")
		if v.Wiki() && wikiSafe(target) && attrStr(n, "title") == "" && wikiSafe(alt) {
			s := "![[" + target
			switch {
			case alt == "" && width != "" && height == "" && align == "" && isDigits(width):
				// 只有宽度：写成 Obsidian 的 ![[图片|480]]
				return s + "|" + width + "]]", true
			case alt != "" && !isDigits(alt):
				s += "|" + alt
			}
			return s + "]]" + formatTrailer([][2]string{{"width", width}, {"height", height}, {"align", align}}, map[string]bool{"width": true, "height": true}), true
		}
		tr := formatTrailer([][2]string{
			{"width", width}, {"height", height}, {"align", align},
		}, map[string]bool{"width": true, "height": true})
		return "![" + escapeText(alt, escFlags{}) + "](" + linkDest(target, attrStr(n, "title"), false) + ")" + tr, true
	case tFileBlock, tVideo, tAudio:
		src := attrStr(n, "src")
		id, ok := strings.CutPrefix(src, HrefFile)
		if !ok {
			return "", false
		}
		target, ok := v.FileTarget(id)
		if !ok {
			return "", false
		}
		m := Node{Type: n.Type, Attrs: map[string]any{}}
		for k, val := range n.Attrs {
			m.Attrs[k] = val
		}
		m.Attrs["src"] = target
		r2 := &renderer{o: RenderOptions{PageTitle: r.o.PageTitle, UserName: r.o.UserName}}
		return r2.block(m), true
	case tLinkToPage:
		id := attrStr(n, "pageId")
		target, ok := v.PageTarget(id, "")
		if !ok {
			return "", false
		}
		if v.Wiki() && wikiSafe(target) {
			return "[[" + target + "]]{block=link}", true
		}
		title := r.pageTitle(n)
		if title == "" {
			title = target
		}
		return "[" + escapeText(oneLine(title), escFlags{atStart: true}) + "](" + linkDest(target, "", false) + "){block=link}", true
	case tChildDatabase:
		id := attrStr(n, "pageId")
		target, ok := v.PageTarget(id, "")
		if !ok {
			return "", false
		}
		if wikiSafe(target) {
			if !v.Wiki() {
				target = strings.TrimSuffix(target, ".md")
			}
			return "![[" + target + "]]", true
		}
		return "", false
	}
	return "", false
}

// wikiSafe 能否写进 [[…]]：不能含 [ ] | 换行，也不能是空串。
func wikiSafe(s string) bool {
	return !strings.ContainsAny(s, "[]|\n\r")
}

// vaultInline 把能写成双链的行内内容换成原样文本节点：页面提及、只有一层链接标记的页面链接、未解析链接。
// 其余链接标记的地址在 closeMark 里换成路径。
func (r *renderer) vaultInline(items []Node, inTable bool) []Node {
	v := r.vault()
	out := make([]Node, 0, len(items))
	bar := "|"
	if inTable {
		bar = `\|`
	}
	for _, it := range items {
		switch {
		case it.Type == tMention && attrStr(it, "kind") == "page" && len(withoutType(it.Marks, mCode)) == 0:
			id := attrStr(it, "id")
			target, ok := v.PageTarget(id, "")
			if !ok {
				out = append(out, it)
				continue
			}
			title := lookup(r.o.PageTitle, id)
			if v.Wiki() && wikiSafe(target) && wikiSafe(title) {
				s := "[[" + target
				if title != "" && lastSegment(target) != title {
					s += bar + title
				}
				out = append(out, Node{Type: pRaw, Text: s + "]]"})
				continue
			}
			if title == "" {
				title = lastSegment(target)
			}
			out = append(out, Node{Type: pRaw, Text: "[" + escapeText(oneLine(title), escFlags{inTable: inTable}) + "](" + linkDest(target, "", inTable) + ")"})
		case it.Type == tText && len(it.Marks) == 1 && it.Marks[0].Type == mLink && v.Wiki():
			href := markAttrStr(it.Marks[0], "href")
			text := it.Text
			if raw, ok := strings.CutPrefix(href, HrefUnresolved); ok {
				target, err := url.PathUnescape(raw)
				if err != nil {
					target = raw
				}
				if wikiSafe(target) && wikiSafe(text) && markAttrStr(it.Marks[0], "title") == "" {
					s := "[[" + target
					if text != target {
						s += bar + text
					}
					out = append(out, Node{Type: pRaw, Text: s + "]]"})
					continue
				}
			}
			if rest, ok := strings.CutPrefix(href, HrefPage); ok && markAttrStr(it.Marks[0], "title") == "" {
				id, blk, _ := strings.Cut(rest, "#")
				title := lookup(r.o.PageTitle, id)
				if target, ok := v.PageTarget(id, blk); ok && wikiSafe(target) && wikiSafe(text) && text != title {
					out = append(out, Node{Type: pRaw, Text: "[[" + target + bar + text + "]]"})
					continue
				}
			}
			out = append(out, it)
		default:
			out = append(out, it)
		}
	}
	return out
}

func lastSegment(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if i := strings.IndexByte(p, '#'); i >= 0 {
		p = p[:i]
	}
	return strings.TrimSuffix(p, ".md")
}

// vaultHref 仓库写法下链接标记的地址：站内页面、附件换成路径，未解析链接还原原文。
func (r *renderer) vaultHref(href string) string {
	v := r.vault()
	if v == nil {
		return href
	}
	switch {
	case strings.HasPrefix(href, HrefPage):
		id, blk, _ := strings.Cut(strings.TrimPrefix(href, HrefPage), "#")
		if t, ok := v.PageTarget(id, blk); ok {
			if v.Wiki() {
				// 页面链接用 Markdown 写法时一律带 .md
				base, anchor, _ := strings.Cut(t, "#")
				t = base + ".md"
				if anchor != "" {
					t += "#" + anchor
				}
			}
			return t
		}
	case strings.HasPrefix(href, HrefFile):
		if t, ok := v.FileTarget(strings.TrimPrefix(href, HrefFile)); ok {
			return t
		}
	case strings.HasPrefix(href, HrefUnresolved):
		raw := strings.TrimPrefix(href, HrefUnresolved)
		if t, err := url.PathUnescape(raw); err == nil {
			return t
		}
		return raw
	}
	return href
}

// placeholderRaw 校验分隔符时用的替身：原样文本节点换成一个普通字母，不影响强调符号的配对判断。
func placeholderRaw(items []Node) []Node {
	out := make([]Node, len(items))
	for i, it := range items {
		if it.Type == pRaw {
			out[i] = Node{Type: tText, Text: "w"}
		} else {
			out[i] = it
		}
	}
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
