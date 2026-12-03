package code

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
)

var fileLang = map[string]string{"go": "go", "python": "py", "javascript": "js", "typescript": "ts", "json": "json",
	"sql": "sql", "rust": "rs", "bash": "sh", "html": "html", "css": "css", "yaml": "yml", "cpp": "c++", "java": "java", "diff": "patch"}

// 金样：每种语言的源码与着色结果（每个片段附上原文，方便人工核对）。
func TestGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.txt")
	if len(files) < 10 {
		t.Fatalf("用例太少：%d", len(files))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		src, _ := os.ReadFile(f)
		text := string(src)
		toks := Tokens(fileLang[name], text)
		if len(toks) == 0 {
			t.Errorf("%s 没有着色", name)
		}
		u := utf16.Encode([]rune(text))
		var b strings.Builder
		for _, tk := range toks {
			s, n := tk[0].(int), tk[1].(int)
			if s < 0 || s+n > len(u) {
				t.Fatalf("%s 越界 %v", name, tk)
			}
			piece := string(utf16.Decode(u[s : s+n]))
			line, _ := json.Marshal([]any{s, n, tk[2], piece})
			b.Write(line)
			b.WriteByte('\n')
		}
		golden.Assert(t, "testdata/"+name+".tokens", []byte(b.String()))
	}
}

func TestAliasesAndUnknown(t *testing.T) {
	for _, l := range []string{"JS", "golang", "c#", "yml", "zsh", "html", "svg", "toml", "kts", "objc", "patch"} {
		if Normalize(l) == "" {
			t.Errorf("lowlight 别名 %s 应认识", l)
		}
	}
	if Normalize("dockerfile") != "" {
		t.Error("dockerfile 不在 lowlight common 里")
	}
	if len(Tokens("dockerfile", "FROM alpine\nRUN echo hi")) == 0 {
		t.Error("网页版不认识但 chroma 认识的语言也着色")
	}
	if got := Tokens("no-such-lang", "x = 1"); len(got) != 0 {
		t.Errorf("不认识的语言不着色：%v", got)
	}
	if got := Tokens("text", "if x then"); len(got) != 0 {
		t.Errorf("纯文本不着色：%v", got)
	}
	if got := Tokens("go", strings.Repeat("x", MaxBytes+1)); len(got) != 0 {
		t.Error("超长输入不着色")
	}
}

func TestUTF16Offsets(t *testing.T) {
	// 😀 占两个 UTF-16 码元，后面的字符串位置要算对
	text := "// 😀\nx := \"好\""
	toks := Tokens("go", text)
	u := utf16.Encode([]rune(text))
	found := false
	for _, tk := range toks {
		s, n := tk[0].(int), tk[1].(int)
		if tk[2] == "string" && string(utf16.Decode(u[s:s+n])) == `"好"` {
			found = true
		}
	}
	if !found {
		t.Fatalf("字符串位置不对：%v", toks)
	}
}

func TestCategoriesValid(t *testing.T) {
	ok := map[string]bool{}
	for _, c := range Categories {
		ok[c] = true
	}
	files, _ := filepath.Glob("testdata/*.txt")
	for _, f := range files {
		src, _ := os.ReadFile(f)
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		prevEnd := -1
		for _, tk := range Tokens(fileLang[name], string(src)) {
			if !ok[tk[2].(string)] {
				t.Errorf("类别 %v", tk[2])
			}
			if tk[0].(int) < prevEnd {
				t.Errorf("%s 片段重叠 %v", name, tk)
			}
			prevEnd = tk[0].(int) + tk[1].(int)
		}
	}
}
