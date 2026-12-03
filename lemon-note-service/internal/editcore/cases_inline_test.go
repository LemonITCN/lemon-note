package editcore

import "testing"

// 行内格式、链接、行内公式、提及与日期、粘贴、剪切。

func wantClipboard(md, text string) func(t *testing.T, r *Result) {
	return func(t *testing.T, r *Result) {
		if r.Clipboard == nil {
			t.Errorf("缺少 clipboard")
			return
		}
		if r.Clipboard.Markdown != md || r.Clipboard.Text != text {
			t.Errorf("clipboard 期望 md=%q text=%q，实际 md=%q text=%q", md, text, r.Clipboard.Markdown, r.Clipboard.Text)
		}
	}
}

func wantUpload(n int, withData bool) func(t *testing.T, r *Result) {
	return func(t *testing.T, r *Result) {
		c := 0
		for _, s := range r.SideEffects {
			if s.Kind == "upload" {
				c++
				if s.Block == "" || s.Leaf == nil {
					t.Errorf("upload 副作用没有指向块：%+v", s)
				}
				if withData && s.Data == "" {
					t.Errorf("upload 缺少 data")
				}
			}
		}
		if c != n {
			t.Errorf("upload 副作用期望 %d 个，实际 %d", n, c)
		}
	}
}

var _ = addCases(
	// ---------- 切换格式 ----------
	vcase{name: "toggle_mark/bold", desc: "选中文字加粗", md: "aǂbcǀd", cmd: "toggle_mark", args: `{"mark":"bold"}`, want: "aǂ**bc**ǀd"},
	vcase{name: "toggle_mark/unbold", desc: "全部已加粗：去掉", md: "a**ǂbcǀ**d", cmd: "toggle_mark", args: `{"mark":"bold"}`, want: "aǂbcǀd"},
	vcase{name: "toggle_mark/partial", desc: "部分加粗：全部加上", md: "**aǂb**cǀd", cmd: "toggle_mark", args: `{"mark":"bold"}`, want: "**a**ǂ**bc**ǀd"},
	vcase{name: "toggle_mark/collapsed", desc: "光标折叠：只改继续输入的标记", md: "abǀ", cmd: "toggle_mark", args: `{"mark":"bold"}`, want: "abǀ", wantMarks: "bold"},
	vcase{name: "toggle_mark/collapsed_off", desc: "在粗体里折叠切换：继续输入不再粗体", md: "**abǀ**", cmd: "toggle_mark", args: `{"mark":"bold"}`, wantMarks: "-"},
	vcase{name: "toggle_mark/italic", desc: "斜体", md: "ǂabǀ", cmd: "toggle_mark", args: `{"mark":"italic"}`, want: "ǂ*ab*ǀ"},
	vcase{name: "toggle_mark/underline", desc: "下划线", md: "ǂabǀ", cmd: "toggle_mark", args: `{"mark":"underline"}`, want: "ǂ<u>ab</u>ǀ"},
	vcase{name: "toggle_mark/strike", desc: "删除线", md: "ǂabǀ", cmd: "toggle_mark", args: `{"mark":"strike"}`, want: "ǂ~~ab~~ǀ"},
	vcase{name: "toggle_mark/code_excludes", desc: "行内代码去掉其他格式", md: "a**ǂbcǀ**d", cmd: "toggle_mark", args: `{"mark":"code"}`, want: "aǂ`bc`ǀd"},
	vcase{name: "toggle_mark/no_bold_in_code", desc: "代码文字上加不了粗体", md: "ǂ`ab`cǀ", cmd: "toggle_mark", args: `{"mark":"bold"}`, want: "ǂ`ab`**c**ǀ"},
	vcase{name: "toggle_mark/sup_excludes_sub", desc: "上标与下标互斥", md: "ǂ<sub>ab</sub>ǀ", cmd: "toggle_mark", args: `{"mark":"superscript"}`, want: "ǂ<sup>ab</sup>ǀ"},
	vcase{name: "toggle_mark/blocks", desc: "块选择：给选中块的全部文字加粗", md: "ab\n\ncd", sel: "blocks:1,2", cmd: "toggle_mark", args: `{"mark":"bold"}`, want: "**ab**\n\n**cd**"},
	vcase{name: "toggle_mark/code_block", desc: "代码块里不能加格式", md: "```\nǂabǀ\n```", cmd: "toggle_mark", args: `{"mark":"bold"}`, noop: true},
	vcase{name: "toggle_mark/invalid", desc: "未知标记报错", md: "ǂabǀ", cmd: "toggle_mark", args: `{"mark":"blink"}`, wantErr: true},
	vcase{name: "set_mark/text_color", desc: "文字颜色", md: "ǂabǀ", cmd: "set_mark", args: `{"mark":"textColor","attrs":{"color":"red"}}`, want: "ǂ<span color=\"red\">ab</span>ǀ"},
	vcase{name: "set_mark/highlight", desc: "背景高亮", md: "ǂabǀ", cmd: "set_mark", args: `{"mark":"highlight","attrs":{"color":"yellow"}}`, want: "ǂ<mark color=\"yellow\">ab</mark>ǀ"},
	vcase{name: "set_mark/remove_color", desc: "去掉文字颜色", md: "ǂ<span color=\"red\">ab</span>ǀ", cmd: "set_mark", args: `{"mark":"textColor","attrs":null}`, want: "ǂabǀ"},
	vcase{name: "set_mark/bad_color", desc: "不支持的颜色报错", md: "ǂabǀ", cmd: "set_mark", args: `{"mark":"textColor","attrs":{"color":"#f00"}}`, wantErr: true},
	vcase{name: "set_mark/collapsed", desc: "折叠时设置继续输入的颜色", md: "abǀ", cmd: "set_mark", args: `{"mark":"textColor","attrs":{"color":"blue"}}`, wantMarks: "textColor"},

	// ---------- 链接 ----------
	vcase{name: "set_link/range", desc: "给选中文字加链接（补 https://）", md: "aǂbcǀd", cmd: "set_link", args: `{"href":"example.com"}`, want: "aǂ[bc](https://example.com)ǀd"},
	vcase{name: "set_link/update_whole", desc: "光标在链接里：改整个链接", md: "[abǀc](https://a.com)", cmd: "set_link", args: `{"href":"https://b.com"}`, want: "[ab](https://b.com)ǀ[c](https://b.com)"},
	vcase{name: "set_link/remove", desc: "href 为空：去掉链接", md: "[abǀc](https://a.com)", cmd: "set_link", args: `{"href":""}`, want: "abǀc"},
	vcase{name: "set_link/insert_text", desc: "光标处插入带链接的文字", md: "abǀ", cmd: "set_link", args: `{"href":"https://x.com","text":"X"}`, want: "ab[X](https://x.com)ǀ", wantMarks: "-"},
	vcase{name: "set_link/javascript", desc: "拒绝 javascript: 地址", md: "ǂabǀ", cmd: "set_link", args: `{"href":"javascript:alert(1)"}`, wantErr: true},
	vcase{name: "set_link/no_link_here", desc: "光标不在链接里、没给文字：不动", md: "abǀ", cmd: "set_link", args: `{"href":"https://x.com"}`, noop: true},
	vcase{name: "clear_format/range", desc: "清除格式", md: "**ǂa*b*ǀ**", cmd: "clear_format", want: "ǂabǀ"},
	vcase{name: "clear_format/keeps_link", desc: "清除格式保留链接", md: "**[ǂabǀ](https://x.com)**", cmd: "clear_format", want: "ǂ[ab](https://x.com)ǀ"},
	vcase{name: "clear_format/collapsed", desc: "折叠时清空继续输入的标记", md: "**abǀ**", cmd: "clear_format", wantMarks: "-"},
	vcase{name: "inline_math/range", desc: "选中文字变成行内公式并选中它", md: "aǂx^2ǀb", cmd: "inline_math", want: "aǂ$x^2$ǀb", wantSE: "edit_node"},
	vcase{name: "inline_math/collapsed", desc: "折叠时插入空公式", md: "aǀb", cmd: "inline_math", wantSE: "edit_node",
		check: func(t *testing.T, r *Result) {
			if r.Sel.Anchor != 1 || r.Sel.Head != 2 || len(r.Blocks[0].Content) != 3 || r.Blocks[0].Content[1].Type != tMathInline {
				t.Errorf("行内公式插入不对：%+v %+v", r.Sel, r.Blocks[0].Content)
			}
		}},

	// ---------- 提及、日期 ----------
	vcase{name: "pick/page", desc: "@ 选择页面：替换触发文字，插入页面提及加空格", md: "see @fooǀ", cmd: "pick", args: `{"kind":"page","id":"p1"}`,
		want: "see <mention-page id=\"p1\"/> ǀ"},
	vcase{name: "pick/user", desc: "@ 选择用户", md: "@ǀ", cmd: "pick", args: `{"kind":"user","id":"u1"}`, want: "<mention-user id=\"u1\"/> ǀ"},
	vcase{name: "pick/date", desc: "@ 选择日期（今天 / 明天）", md: "due @tomǀ", cmd: "pick", args: `{"kind":"date","date":"2026-12-04"}`,
		want: "due <mention-date date=\"2026-12-04\"/> ǀ"},
	vcase{name: "pick/date_range", desc: "日期区间", md: "@ǀ", cmd: "pick", args: `{"kind":"date","date":"2026-12-04","end":"2026-12-06"}`,
		want: "<mention-date date=\"2026-12-04\" end=\"2026-12-06\"/> ǀ"},
	vcase{name: "pick/bracket_link", desc: "[[ 选择页面：插入页面提及", md: "see [[foo barǀ", cmd: "pick", args: `{"kind":"page","id":"p2"}`,
		want: "see <mention-page id=\"p2\"/> ǀ"},
	vcase{name: "pick/explicit_range", desc: "界面给出 range（例如自动补了 ]]）", md: "x[[fooǀ]]", cmd: "pick", args: `{"kind":"page","id":"p3","range":{"from":1,"to":8}}`,
		want: "x<mention-page id=\"p3\"/> ǀ"},
	vcase{name: "pick/link_to_page", desc: "页面链接选择器：空行时替换成页面链接块", md: "ǀ", cmd: "pick", args: `{"kind":"link_to_page","id":"p1"}`,
		want: "<link-to-page id=\"p1\"/>", wantSel: "node:b1/0", ids: "b1"},
	vcase{name: "pick/new_page", desc: "新建页面：交给界面", md: "@Newǀ", cmd: "pick", args: `{"kind":"new_page","title":"New"}`, want: "ǀ",
		wantSE: "create_page", check: wantSideEffect("create_page", "title", "New")},
	vcase{name: "pick/missing_id", desc: "缺少 id 报错", md: "@ǀ", cmd: "pick", args: `{"kind":"page"}`, wantErr: true},
	vcase{name: "insert_date/today", desc: "插入日期提及", md: "aǀ", cmd: "insert_date", args: `{"date":"2026-12-03"}`, want: "a<mention-date date=\"2026-12-03\"/> ǀ"},
	vcase{name: "insert_date/replace", desc: "替换选中文字", md: "ǂxxǀ", cmd: "insert_date", args: `{"date":"2026-12-03"}`, want: "<mention-date date=\"2026-12-03\"/> ǀ"},

	// ---------- 粘贴 ----------
	vcase{name: "paste/plain_inline", desc: "单行纯文本并进当前行", md: "aǀb", cmd: "paste", args: `{"text":"XY"}`, want: "aXYǀb"},
	vcase{name: "paste/plain_lines", desc: "多行纯文本：按行成段落，首尾并进当前行", md: "aǀb", cmd: "paste", args: `{"text":"X\nY"}`, want: "aX\n\nYǀb", ids: "b1 n2"},
	vcase{name: "paste/markdown_list", desc: "Markdown 列表粘进空行：整体替换，列表沿用 id", md: "ǀ", cmd: "paste", args: `{"text":"- x\n- y"}`, want: "- x\n- yǀ", ids: "b1"},
	vcase{name: "paste/markdown_middle", desc: "Markdown 多块粘进行中间：第一块是标题时不并进前半", md: "aǀb", cmd: "paste", args: `{"text":"# H\n\npara"}`,
		want: "a\n\n# H\n\nparaǀb"},
	vcase{name: "paste/markdown_ends_with_list", desc: "最后一块不是段落：后半单独成段", md: "aǀb", cmd: "paste", args: `{"text":"x\n\n- y"}`,
		want: "ax\n\n- y\n\nǀb"},
	vcase{name: "paste/plain_mode", desc: "粘贴为纯文本：Markdown 不解析", md: "ǀ", cmd: "paste", args: `{"text":"# x","mode":"plain"}`, want: "\\# xǀ"},
	vcase{name: "paste/html_basic", desc: "HTML：段落、粗体、列表", md: "ǀ", cmd: "paste", args: `{"html":"<p>Hello <b>world</b></p><ul><li>one</li><li>two</li></ul>"}`,
		want: "Hello **world**\n\n- one\n- twoǀ"},
	vcase{name: "paste/html_google_docs", desc: "Google 文档：font-weight:normal 包裹、样式粗体", md: "ǀ", cmd: "paste",
		args: `{"html":"<b style=\"font-weight:normal;\" id=\"docs-internal-guid-1\"><p><span style=\"font-weight:700\">Bold</span> text</p></b>"}`,
		want: "**Bold** textǀ"},
	vcase{name: "paste/html_table", desc: "HTML 表格", md: "ǀ", cmd: "paste", args: `{"html":"<table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>2</td></tr></table>"}`,
		want: "| a | b |\n| --- | --- |\n| 1 | 2ǀ |"},
	vcase{name: "paste/html_code", desc: "HTML 代码块带语言", md: "ǀ", cmd: "paste", args: `{"html":"<pre><code class=\"language-go\">fmt.Println(1)\nx := 2</code></pre>"}`,
		want: "```go\nfmt.Println(1)\nx := 2ǀ\n```"},
	vcase{name: "paste/html_github_tasks", desc: "GitHub 待办写法", md: "ǀ", cmd: "paste", args: `{"html":"<ul><li><input type=\"checkbox\" checked> done</li><li><input type=\"checkbox\"> todo</li></ul>"}`,
		want: "- [x] done\n- [ ] todoǀ"},
	vcase{name: "paste/html_script", desc: "脚本被清洗掉", md: "ǀ", cmd: "paste", args: `{"html":"<p>a<script>alert(1)</script>b</p>"}`, want: "abǀ"},
	vcase{name: "paste/html_bad_link", desc: "javascript: 链接被丢掉，文字保留", md: "ǀ", cmd: "paste", args: `{"html":"<a href=\"javascript:alert(1)\">x</a>"}`, want: "xǀ"},
	vcase{name: "paste/html_web_callout", desc: "网页版复制出来的标注框", md: "ǀ", cmd: "paste", args: `{"html":"<div data-type=\"callout\" icon=\"lucide:rocket\" data-block-color=\"blue_background\"><p>hi</p></div>"}`,
		want: "<callout icon=\"lucide:rocket\" color=\"blue_background\">\nhiǀ\n</callout>"},
	vcase{name: "paste/html_mention", desc: "网页版复制出来的提及与行内公式", md: "ǀ", cmd: "paste", args: `{"html":"<p>see <span data-type=\"mention\" data-kind=\"page\" data-id=\"p1\">T</span> and <span data-type=\"mathInline\" data-latex=\"x\">x</span></p>"}`,
		want: "see <mention-page id=\"p1\"/> and $x$ǀ"},
	vcase{name: "paste/html_details", desc: "<details> 转折叠块", md: "ǀ", cmd: "paste", args: `{"html":"<details><summary>T</summary><p>body</p></details>"}`,
		want: "<details>\n<summary>Tǀ</summary>\nbody\n</details>"},
	vcase{name: "paste/html_data_image", desc: "data: 图片：插入待上传图片块，副作用带 data", md: "ǀ", cmd: "paste", args: `{"html":"<img src=\"data:image/png;base64,AAAA\">"}`,
		check: wantUpload(1, true)},
	vcase{name: "paste/url_on_selection", desc: "选中文字时粘贴网址：加链接", md: "aǂbcǀd", cmd: "paste", args: `{"text":"https://x.com"}`, want: "aǂ[bc](https://x.com)ǀd", wantRule: "link"},
	vcase{name: "paste/url", desc: "光标处粘贴网址：带链接的网址", md: "aǀ", cmd: "paste", args: `{"text":"https://x.com"}`, want: "a[https://x.com](https://x.com)ǀ"},
	vcase{name: "paste/in_code", desc: "代码块里一律按纯文本", md: "```\naǀ\n```", cmd: "paste", args: `{"text":"# x\n- y","html":"<h1>x</h1>"}`, want: "```\na# x\n- yǀ\n```"},
	vcase{name: "paste/in_cell", desc: "单元格里多行粘贴成软换行", md: "| a |\n| - |\n| ǀ |", cmd: "paste", args: `{"text":"x\ny"}`, want: "| a |\n| --- |\n| x<br>yǀ |"},
	vcase{name: "paste/internal_blocks", desc: "本程序复制的块：原样粘贴并换新 id", md: "ǀ", cmd: "paste",
		args: `{"blocks":[{"type":"heading","attrs":{"id":"x1","level":2},"content":[{"type":"text","text":"H"}]},{"type":"paragraph","attrs":{"id":"x2","color":"red"},"content":[{"type":"text","text":"p"}]}]}`,
		want: "## H\n\npǀ {color=\"red\"}", ids: "b1 n2"},
	vcase{name: "paste/internal_inline", desc: "本程序复制的一段文字：并进当前行", md: "aǀb", cmd: "paste",
		args: `{"blocks":[{"type":"paragraph","content":[{"type":"text","text":"X","marks":[{"type":"bold"}]}]}],"inline":true}`, want: "a**X**ǀb"},
	vcase{name: "paste/into_item", desc: "列表项里粘多行：后面的行成为同级新项", md: "- aǀ", cmd: "paste", args: `{"text":"x\ny"}`, want: "- ax\n- yǀ"},
	vcase{name: "paste/files", desc: "粘贴文件：按类型插入占位块，每个文件一个 upload", md: "ǀ", cmd: "paste",
		args:    `{"files":[{"name":"a.png","mime":"image/png","token":"t1"},{"name":"b.pdf","mime":"application/pdf","size":10,"token":"t2"}]}`,
		wantSel: "node:n2/0", ids: "b1 n2", check: wantUpload(2, false)},
	vcase{name: "paste/blocks_selection", desc: "块选择时粘贴：替换选中块", md: "a\n\nb", sel: "blocks:2", cmd: "paste", args: `{"text":"x\ny"}`, want: "a\n\nx\n\nyǀ"},
	vcase{name: "paste/markdown_mention", desc: "增强 Markdown 的提及标签也解析", md: "ǀ", cmd: "paste", args: `{"text":"<mention-page id=\"p1\">T</mention-page> hi\n\nnext"}`,
		want: "<mention-page id=\"p1\"/> hi\n\nnextǀ"},

	// ---------- 剪切 ----------
	vcase{name: "cut/text", desc: "剪切选中文字：结果带剪贴板内容", md: "aǂ**bc**ǀd", cmd: "cut", want: "aǀd", check: wantClipboard("**bc**", "bc")},
	vcase{name: "cut/blocks", desc: "剪切块", md: "# a\n\nb", sel: "blocks:1", cmd: "cut", want: "ǀb", check: wantClipboard("# a", "a")},
	vcase{name: "cut/collapsed", desc: "没选中内容：什么都不剪", md: "aǀ", cmd: "cut", noop: true},
)
