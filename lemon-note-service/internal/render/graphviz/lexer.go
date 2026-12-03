package graphviz

import (
	"strings"
	"unicode/utf8"
)

// 词法单元的种类。
const (
	tEOF    = iota
	tID     // 标识符、数字、双引号字符串、HTML 字符串
	tLBrace // {
	tRBrace // }
	tLBrack // [
	tRBrack // ]
	tEq     // =
	tSemi   // ;
	tComma  // ,
	tColon  // :
	tPlus   // +（双引号字符串拼接）
	tEdgeD  // ->
	tEdgeU  // --
)

// ID 的写法。
const (
	idPlain = iota
	idNum
	idQuoted
	idHTML
)

type token struct {
	kind int
	s    string // tID 的值（双引号字符串已去掉引号、处理了 \" 与续行；HTML 字符串去掉了最外层尖括号）
	id   int    // ID 的写法
	line int
}

type lexer struct {
	src  string
	p    int
	line int
	err  *Error
	bol  bool // 当前位置之前只有空白（行首）
}

func newLexer(src string) *lexer {
	// 去掉 UTF-8 BOM
	src = strings.TrimPrefix(src, "\ufeff")
	return &lexer{src: src, line: 1, bol: true}
}

func (l *lexer) fail(line int, msg string) {
	if l.err == nil {
		l.err = &Error{Line: line, Message: msg}
	}
}

func isIDStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}

func isIDChar(c byte) bool { return isIDStart(c) || c >= '0' && c <= '9' }

func isDigitB(c byte) bool { return c >= '0' && c <= '9' }

// skip 跳过空白与注释（// 与 /* */，以及行首 # 开头的预处理行）。
func (l *lexer) skip() {
	for l.p < len(l.src) {
		c := l.src[l.p]
		switch {
		case c == '\n':
			l.line++
			l.p++
			l.bol = true
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.p++
		case c == '#' && l.bol:
			for l.p < len(l.src) && l.src[l.p] != '\n' {
				l.p++
			}
		case c == '/' && l.p+1 < len(l.src) && l.src[l.p+1] == '/':
			for l.p < len(l.src) && l.src[l.p] != '\n' {
				l.p++
			}
		case c == '/' && l.p+1 < len(l.src) && l.src[l.p+1] == '*':
			start := l.line
			l.p += 2
			closed := false
			for l.p < len(l.src) {
				if l.src[l.p] == '\n' {
					l.line++
				}
				if l.src[l.p] == '*' && l.p+1 < len(l.src) && l.src[l.p+1] == '/' {
					l.p += 2
					closed = true
					break
				}
				l.p++
			}
			if !closed {
				l.fail(start, "注释 /* 没有闭合")
			}
			l.bol = false
		case c == 0xc2 && l.p+1 < len(l.src) && l.src[l.p+1] == 0xa0: // 不换行空格
			l.p += 2
		case c == 0xe3 && strings.HasPrefix(l.src[l.p:], "　"): // 全角空格
			l.p += 3
		default:
			return
		}
	}
}

// next 读下一个词法单元；出错时返回 tEOF 并记下 err。
func (l *lexer) next() token {
	l.skip()
	if l.err != nil || l.p >= len(l.src) {
		return token{kind: tEOF, line: l.line}
	}
	l.bol = false
	c := l.src[l.p]
	line := l.line
	one := func(k int) token {
		l.p++
		return token{kind: k, line: line}
	}
	switch c {
	case '{':
		return one(tLBrace)
	case '}':
		return one(tRBrace)
	case '[':
		return one(tLBrack)
	case ']':
		return one(tRBrack)
	case '=':
		return one(tEq)
	case ';':
		return one(tSemi)
	case ',':
		return one(tComma)
	case ':':
		return one(tColon)
	case '+':
		return one(tPlus)
	case '"':
		return l.quoted()
	case '<':
		return l.html()
	}
	if c == '-' && l.p+1 < len(l.src) {
		switch l.src[l.p+1] {
		case '>':
			l.p += 2
			return token{kind: tEdgeD, line: line}
		case '-':
			l.p += 2
			return token{kind: tEdgeU, line: line}
		}
	}
	if c == '-' || c == '.' || isDigitB(c) {
		return l.number()
	}
	if isIDStart(c) {
		start := l.p
		for l.p < len(l.src) && isIDChar(l.src[l.p]) {
			l.p++
		}
		s := l.src[start:l.p]
		if !utf8.ValidString(s) {
			s = strings.ToValidUTF8(s, "�")
		}
		return token{kind: tID, s: s, id: idPlain, line: line}
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.p:])
	l.fail(line, "无法识别的字符 '"+string(r)+"'")
	return token{kind: tEOF, line: line}
}

func (l *lexer) number() token {
	line := l.line
	start := l.p
	if l.src[l.p] == '-' {
		l.p++
	}
	digits := 0
	for l.p < len(l.src) && isDigitB(l.src[l.p]) {
		l.p++
		digits++
	}
	if l.p < len(l.src) && l.src[l.p] == '.' {
		l.p++
		for l.p < len(l.src) && isDigitB(l.src[l.p]) {
			l.p++
			digits++
		}
	}
	if digits == 0 {
		l.fail(line, "数字写法不对："+l.src[start:l.p])
		return token{kind: tEOF, line: line}
	}
	return token{kind: tID, s: l.src[start:l.p], id: idNum, line: line}
}

// quoted 读双引号字符串：\" 变成 "，反斜杠加换行是续行（去掉），其余反斜杠原样保留（留给标签的转义处理）。
func (l *lexer) quoted() token {
	line := l.line
	l.p++ // "
	var b strings.Builder
	for l.p < len(l.src) {
		c := l.src[l.p]
		switch {
		case c == '"':
			l.p++
			s := b.String()
			if !utf8.ValidString(s) {
				s = strings.ToValidUTF8(s, "�")
			}
			return token{kind: tID, s: s, id: idQuoted, line: line}
		case c == '\\' && l.p+1 < len(l.src) && l.src[l.p+1] == '"':
			b.WriteByte('"')
			l.p += 2
		case c == '\\' && l.p+1 < len(l.src) && l.src[l.p+1] == '\n':
			l.p += 2
			l.line++
		case c == '\\' && l.p+2 < len(l.src) && l.src[l.p+1] == '\r' && l.src[l.p+2] == '\n':
			l.p += 3
			l.line++
		case c == '\\' && l.p+1 < len(l.src) && l.src[l.p+1] == '\\':
			b.WriteString(`\\`)
			l.p += 2
		default:
			if c == '\n' {
				l.line++
			}
			b.WriteByte(c)
			l.p++
		}
	}
	l.fail(line, "字符串的双引号没有闭合")
	return token{kind: tEOF, line: line}
}

// html 读 HTML 字符串 <…>（尖括号成对嵌套）。
func (l *lexer) html() token {
	line := l.line
	l.p++
	depth := 1
	start := l.p
	for l.p < len(l.src) {
		c := l.src[l.p]
		switch c {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				s := l.src[start:l.p]
				l.p++
				if !utf8.ValidString(s) {
					s = strings.ToValidUTF8(s, "�")
				}
				return token{kind: tID, s: s, id: idHTML, line: line}
			}
		case '\n':
			l.line++
		}
		l.p++
	}
	l.fail(line, "HTML 标签的尖括号没有闭合")
	return token{kind: tEOF, line: line}
}

// tokenText 是报错时显示的词法单元。
func tokenText(t token) string {
	switch t.kind {
	case tEOF:
		return "文件结尾"
	case tLBrace:
		return "'{'"
	case tRBrace:
		return "'}'"
	case tLBrack:
		return "'['"
	case tRBrack:
		return "']'"
	case tEq:
		return "'='"
	case tSemi:
		return "';'"
	case tComma:
		return "','"
	case tColon:
		return "':'"
	case tPlus:
		return "'+'"
	case tEdgeD:
		return "'->'"
	case tEdgeU:
		return "'--'"
	}
	s := t.s
	if r := []rune(s); len(r) > 24 {
		s = string(r[:23]) + "…"
	}
	switch t.id {
	case idQuoted:
		return `"` + s + `"`
	case idHTML:
		return "<" + s + ">"
	}
	return "'" + s + "'"
}
