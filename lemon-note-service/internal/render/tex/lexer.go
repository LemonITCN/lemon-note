package tex

import (
	"unicode/utf8"
)

// 本文件移植自 KaTeX 的 Lexer.ts 与 ParseError.ts。

const (
	modeMath = 0
	modeText = 1
)

// token 是词法单元。pos / end 是源码字节偏移（宏展开得到的单元沿用宏调用处的位置）。
type token struct {
	text         string
	pos, end     int
	noexpand     bool
	treatAsRelax bool
}

// parseError 是语法错误；解析过程中以 panic 抛出，在入口处 recover。
type parseError struct {
	pos int
	msg string
}

func (e *parseError) Error() string { return e.msg }

func fail(pos int, msg string) {
	panic(&parseError{pos: pos, msg: msg})
}

type lexer struct {
	input string
	pos   int
	// 类别码：% 是注释（14），~ 是活动字符（13）
	catcodes map[string]int
}

func newLexer(input string) *lexer {
	return &lexer{input: input, catcodes: map[string]int{"%": 14, "~": 13}}
}

func isCombining(r rune) bool { return r >= 0x0300 && r <= 0x036f }

func isSpaceByte(c byte) bool { return c == ' ' || c == '\r' || c == '\n' || c == '\t' }

func isLetterAt(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '@' }

// tokenRune 判断单个字符能不能单独成为词法单元（与 KaTeX tokenRegex 的单字符部分一致）。
func tokenRune(r rune) bool {
	switch {
	case r >= '!' && r <= '[':
		return true
	case r >= ']' && r <= 0x2027:
		return true
	case r >= 0x202A && r <= 0xD7FF:
		return true
	case r >= 0xF900 && r <= 0xFFFF:
		return r != utf8.RuneError || true
	case r >= 0x10000 && r <= 0x10FFFF:
		return true
	}
	return false
}

func (l *lexer) lex() token {
	in := l.input
	for {
		pos := l.pos
		if pos >= len(in) {
			return token{text: "EOF", pos: pos, end: pos}
		}
		c := in[pos]
		// 空白
		if isSpaceByte(c) {
			j := pos
			for j < len(in) && isSpaceByte(in[j]) {
				j++
			}
			l.pos = j
			return token{text: " ", pos: pos, end: j}
		}
		if c == '\\' {
			if pos+1 >= len(in) {
				fail(pos, "命令不完整：末尾多了一个反斜杠")
			}
			n := in[pos+1]
			// \verb
			if len(in) >= pos+6 && in[pos+1:pos+5] == "verb" {
				j := pos + 5
				star := false
				if j < len(in) && in[j] == '*' {
					star = true
					j++
				}
				if j < len(in) && !isLetterAt(in[j]) && (star || in[j] != '*') {
					d, sz := utf8.DecodeRuneInString(in[j:])
					k := j + sz
					for k < len(in) {
						r, s := utf8.DecodeRuneInString(in[k:])
						if r == '\n' {
							break
						}
						k += s
						if r == d {
							l.pos = k
							return token{text: in[pos:k], pos: pos, end: k}
						}
					}
				}
			}
			if isLetterAt(n) {
				j := pos + 1
				for j < len(in) && isLetterAt(in[j]) {
					j++
				}
				name := in[pos:j]
				for j < len(in) && isSpaceByte(in[j]) {
					j++
				}
				l.pos = j
				return token{text: name, pos: pos, end: j}
			}
			if isSpaceByte(n) {
				// 控制空格：\ 后面跟空白（最多一个换行）
				j := pos + 1
				for j < len(in) && (in[j] == ' ' || in[j] == '\r' || in[j] == '\t') {
					j++
				}
				if j < len(in) && in[j] == '\n' {
					j++
				}
				for j < len(in) && (in[j] == ' ' || in[j] == '\r' || in[j] == '\t') {
					j++
				}
				l.pos = j
				return token{text: "\\ ", pos: pos, end: j}
			}
			r, sz := utf8.DecodeRuneInString(in[pos+1:])
			l.pos = pos + 1 + sz
			return token{text: "\\" + string(r), pos: pos, end: l.pos}
		}
		r, sz := utf8.DecodeRuneInString(in[pos:])
		if r == utf8.RuneError && sz <= 1 {
			fail(pos, "源码不是合法的 UTF-8")
		}
		if !tokenRune(r) {
			fail(pos, "无法识别的字符："+string(r))
		}
		j := pos + sz
		for j < len(in) {
			r2, s2 := utf8.DecodeRuneInString(in[j:])
			if !isCombining(r2) {
				break
			}
			j += s2
		}
		text := in[pos:j]
		if l.catcodes[text] == 14 {
			// 注释：跳到行尾
			k := j
			for k < len(in) && in[k] != '\n' {
				k++
			}
			if k < len(in) {
				k++
			}
			l.pos = k
			continue
		}
		l.pos = j
		return token{text: text, pos: pos, end: j}
	}
}
