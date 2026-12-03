// Package code 是代码着色（docs/desktop.md §12.6）：用 chroma v2 的词法器（纯 Go），把记号归到 8 类
// keyword、string、number、comment、function、type、operator、punct，偏移与长度按 UTF-16 码元计（三端文本控件的口径）。
//
// 语言名先按网页版 lowlight（highlight.js common 集合）的名字与别名表认，认出来的就是网页版会着色的语言；
// 网页版不认识的语言名再交给 chroma 自己的名字与别名表（原生端多着色一些语言，网页版那边显示为纯文本）。
//
// 类别的取法以网页版 hljs 配色为准（editor.css）：hljs 的 keyword / literal / type 同色 → keyword；
// title / function / section / name（标签名）→ function；built_in / variable 与类名、类型名 → type；
// string / attr（属性名、JSON 键）/ addition → string；number / meta（预处理）→ number；comment → comment。
package code

import (
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Categories 是全部类别（调色板里 syntax.<类别> 的键）。
// 与网页版 hljs 配色一一对应：keyword（.hljs-keyword / literal）、type（.hljs-type，与关键字同色）、variable（.hljs-built_in /
// variable，紫色）、function（.hljs-title）、string（.hljs-string / attr）、number（.hljs-number / meta）、comment、
// operator 与 punct（网页版不着色，取正文色）。
var Categories = []string{"keyword", "string", "number", "comment", "function", "type", "variable", "operator", "punct"}

// MaxBytes 是着色的输入上限：更长的代码不着色（返回空），免得超大代码块拖慢界面。
const MaxBytes = 512 * 1024

// lowlight 是网页版 lowlight common 集合的语言名与别名（highlight.js 11 各语言的 aliases），值是规范名。
var lowlight = map[string]string{}

// hljsToChroma 是 highlight.js 规范名对应的 chroma 词法器名。
var hljsToChroma = map[string]string{
	"arduino": "Arduino", "bash": "Bash", "c": "C", "cpp": "C++", "csharp": "C#", "css": "CSS", "diff": "Diff",
	"go": "Go", "graphql": "GraphQL", "ini": "INI", "java": "Java", "javascript": "JavaScript", "json": "JSON",
	"kotlin": "Kotlin", "less": "LessCss", "lua": "Lua", "makefile": "Makefile", "markdown": "Markdown",
	"objectivec": "Objective-C", "perl": "Perl", "php": "PHP", "php-template": "PHP", "plaintext": "",
	"python": "Python", "python-repl": "Python", "r": "R", "ruby": "Ruby", "rust": "Rust", "scss": "SCSS",
	"shell": "Bash Session", "sql": "SQL", "swift": "Swift", "typescript": "TypeScript", "vbnet": "VB.net",
	"wasm": "WebAssembly Text Format", "xml": "XML", "yaml": "YAML",
}

var hljsAliases = map[string][]string{
	"arduino": {"ino"}, "bash": {"sh", "zsh"}, "c": {"h"}, "cpp": {"cc", "c++", "h++", "hpp", "hh", "hxx", "cxx"},
	"csharp": {"cs", "c#"}, "diff": {"patch"}, "go": {"golang"}, "graphql": {"gql"}, "ini": {"toml"}, "java": {"jsp"},
	"javascript": {"js", "jsx", "mjs", "cjs"}, "json": {"jsonc", "json5"}, "kotlin": {"kt", "kts"}, "lua": {"pluto"},
	"makefile": {"mk", "mak", "make"}, "markdown": {"md", "mkdown", "mkd"},
	"objectivec": {"mm", "objc", "obj-c", "obj-c++", "objective-c++"}, "perl": {"pl", "pm"},
	"plaintext": {"text", "txt"}, "python": {"py", "gyp", "ipython"}, "python-repl": {"pycon"},
	"ruby": {"rb", "gemspec", "podspec", "thor", "irb"}, "rust": {"rs"}, "shell": {"console", "shellsession"},
	"typescript": {"ts", "tsx", "mts", "cts"}, "vbnet": {"vb"},
	"xml": {"html", "xhtml", "rss", "atom", "xjb", "xsd", "xsl", "plist", "wsf", "svg"}, "yaml": {"yml"},
}

func init() {
	for name := range hljsToChroma {
		lowlight[name] = name
	}
	for name, al := range hljsAliases {
		for _, a := range al {
			lowlight[a] = name
		}
	}
}

// Normalize 返回网页版（lowlight）认的规范语言名；不认识返回空串。
func Normalize(lang string) string { return lowlight[strings.ToLower(strings.TrimSpace(lang))] }

// lexerFor 取词法器：先按 lowlight 表，再按 chroma 自己的名字与别名；都不认识返回 nil（不着色）。
func lexerFor(lang string) (chroma.Lexer, string) {
	l := strings.ToLower(strings.TrimSpace(lang))
	if l == "" {
		return nil, ""
	}
	if canon, ok := lowlight[l]; ok {
		name := hljsToChroma[canon]
		if name == "" {
			return nil, canon
		}
		if lx := lexers.Get(name); lx != nil {
			return lx, canon
		}
		return nil, canon
	}
	if lx := lexers.Get(l); lx != nil {
		return lx, l
	}
	return nil, ""
}

// category 把 chroma 的记号类型归到 8 类（空串 = 不着色）。canon 是规范语言名，用来处理个别语言的特例。
func category(t chroma.TokenType, canon string) string {
	switch {
	case t == chroma.CommentPreproc || t == chroma.CommentPreprocFile:
		return "number" // hljs-meta 与数字同色
	case t.InCategory(chroma.Comment):
		return "comment"
	case t == chroma.KeywordType:
		return "type"
	case t.InCategory(chroma.Keyword):
		return "keyword"
	case t == chroma.NameTag:
		if canon == "json" || canon == "yaml" {
			return "string" // JSON / YAML 的键在 hljs 里是 attr（与字符串同色）
		}
		return "function"
	case t == chroma.NameAttribute:
		return "string"
	case t == chroma.NameFunction || t == chroma.NameFunctionMagic || t == chroma.NameDecorator:
		return "function"
	case t == chroma.NameClass && (canon == "css" || canon == "scss" || canon == "less"):
		return "" // CSS 的类选择器在 hljs 里是 selector-class，网页版不着色
	case t == chroma.NameClass || t == chroma.NameException:
		return "function" // 类名在 hljs 里是 title.class_（与函数名同色）
	case t == chroma.NameBuiltin || t == chroma.NameBuiltinPseudo || t == chroma.NameNamespace && canon != "go":
		return "variable" // hljs-built_in
	case t.InSubCategory(chroma.NameVariable):
		return "variable"
	case t == chroma.NameConstant:
		return "keyword"
	case t.InSubCategory(chroma.LiteralNumber):
		return "number"
	case t.InSubCategory(chroma.LiteralString):
		return "string"
	case t == chroma.LiteralDate:
		return "number"
	case t.InCategory(chroma.Operator):
		return "operator"
	case t == chroma.Punctuation:
		return "punct"
	case t == chroma.GenericInserted:
		return "string"
	case t == chroma.GenericHeading || t == chroma.GenericSubheading:
		return "function"
	case t == chroma.GenericDeleted:
		return "keyword"
	}
	return ""
}

// Tokens 返回 [[开始, 长度, 类别]]（UTF-16 偏移），只含着色的片段，按开始位置排列，相邻同类合并。
// 不认识的语言、输入超过 MaxBytes 或词法器出错时返回空数组。
func Tokens(lang, text string) [][3]any {
	out := [][3]any{}
	lx, canon := lexerFor(lang)
	if lx == nil || len(text) == 0 || len(text) > MaxBytes {
		return out
	}
	lx = chroma.Coalesce(lx)
	it, err := lx.Tokenise(&chroma.TokeniseOptions{State: "root", EnsureLF: false}, text)
	if err != nil {
		return out
	}
	pos := 0 // UTF-16 位置
	lastCat := ""
	lastEnd := -1
	for tok := it(); tok != chroma.EOF; tok = it() {
		n := utf16Len(tok.Value)
		cat := category(tok.Type, canon)
		if cat != "" && n > 0 {
			// 片段首尾的空白不着色（chroma 有时把换行并进记号）
			lead := utf16Len(tok.Value) - utf16Len(strings.TrimLeft(tok.Value, " \t\r\n"))
			trail := utf16Len(tok.Value) - utf16Len(strings.TrimRight(tok.Value, " \t\r\n"))
			start, length := pos+lead, n-lead-trail
			if length > 0 {
				if cat == lastCat && lastEnd == start {
					last := out[len(out)-1]
					out[len(out)-1] = [3]any{last[0], last[1].(int) + length, cat}
				} else {
					out = append(out, [3]any{start, length, cat})
				}
				lastCat, lastEnd = cat, start+length
			}
		}
		pos += n
	}
	return out
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 && r != utf8.RuneError {
			n += 2
		} else {
			n++
		}
	}
	return n
}
