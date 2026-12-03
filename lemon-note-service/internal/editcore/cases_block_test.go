package editcore

import "testing"

// 斜杠菜单、转换为、颜色 / 对齐 / 属性、待办与折叠、复制 / 删除 / 移动块、拖动、表格、加号、插入块。

func wantSideEffect(kind, field, value string) func(t *testing.T, r *Result) {
	return func(t *testing.T, r *Result) {
		for _, s := range r.SideEffects {
			if s.Kind != kind {
				continue
			}
			got := ""
			switch field {
			case "block":
				got = s.Block
			case "accept":
				got = s.Accept
			case "picker":
				got = s.Picker
			case "page_id":
				got = s.PageID
			case "title":
				got = s.Title
			case "attr":
				got = s.Attr
			}
			if got != value {
				t.Errorf("副作用 %s.%s 期望 %q，实际 %q", kind, field, value, got)
			}
			return
		}
		t.Errorf("缺少副作用 %s", kind)
	}
}

var _ = addCases(
	// ---------- 斜杠菜单 ----------
	vcase{name: "slash/h1", desc: "/ 菜单选一级标题：删掉 /查询 并转换当前块", md: "/hǀ", cmd: "slash", args: `{"key":"h1"}`, want: "# ǀ", ids: "b1"},
	vcase{name: "slash/h2_keep_text", desc: "行里有文字时转换整行（Notion）", md: "abc /h2ǀ", cmd: "slash", args: `{"key":"h2"}`, want: "## abc ǀ"},
	vcase{name: "slash/bullet", desc: "转无序列表", md: "/ǀ", cmd: "slash", args: `{"key":"bullet"}`, want: "- ǀ", ids: "b1"},
	vcase{name: "slash/numbered", desc: "转有序列表", md: "/numǀ", cmd: "slash", args: `{"key":"numbered"}`, want: "1. ǀ"},
	vcase{name: "slash/todo", desc: "转待办", md: "/ǀ", cmd: "slash", args: `{"key":"todo"}`, want: "- [ ] ǀ"},
	vcase{name: "slash/quote", desc: "转引用", md: "/ǀ", cmd: "slash", args: `{"key":"quote"}`, want: "> ǀ"},
	vcase{name: "slash/callout", desc: "转标注框（灰底、info 图标，与网页版相同）", md: "/ǀ", cmd: "slash", args: `{"key":"callout"}`,
		want: "<callout icon=\"icon:info\" color=\"gray_background\">\nǀ\n</callout>"},
	vcase{name: "slash/toggle", desc: "转折叠块（展开）", md: "/ǀ", cmd: "slash", args: `{"key":"toggle"}`,
		want: "<details open>\n<summary>ǀ</summary>\n<empty-block/>\n</details>"},
	vcase{name: "slash/toggle_h2", desc: "转二级折叠标题", md: "T/ǀ", cmd: "slash", args: `{"key":"toggle_h2","range":{"from":1,"to":2}}`,
		want: "<details heading=\"2\" open>\n<summary>Tǀ</summary>\n<empty-block/>\n</details>"},
	vcase{name: "slash/code", desc: "转代码块", md: "/cǀ", cmd: "slash", args: `{"key":"code"}`, want: "```\nǀ\n```"},
	vcase{name: "slash/divider_empty", desc: "空行插入分隔线：替换空行，光标进入下面的新行", md: "/ǀ", cmd: "slash", args: `{"key":"divider"}`,
		want: "---\n\nǀ", ids: "b1 n2"},
	vcase{name: "slash/divider_after_text", desc: "有文字的行插入分隔线：插在下面", md: "ab /dǀ", cmd: "slash", args: `{"key":"divider"}`,
		want: "ab\n\n---\n\nǀ", ids: "b1 n1 n2"},
	vcase{name: "slash/divider_next_empty", desc: "下面已有空行：光标进入它", md: "/ǀ\n\n<empty-block/>", cmd: "slash", args: `{"key":"divider"}`,
		want: "---\n\nǀ", ids: "b1 b2"},
	vcase{name: "slash/image", desc: "插入图片：选中并让界面选文件", md: "/imgǀ", cmd: "slash", args: `{"key":"image"}`,
		wantSel: "node:b1/", wantSE: "choose_file", check: wantSideEffect("choose_file", "accept", "image")},
	vcase{name: "slash/file", desc: "插入附件", md: "/ǀ", cmd: "slash", args: `{"key":"file"}`, wantSel: "node:b1/", check: wantSideEffect("choose_file", "accept", "file")},
	vcase{name: "slash/video", desc: "插入视频", md: "/ǀ", cmd: "slash", args: `{"key":"video"}`, wantSel: "node:b1/", check: wantSideEffect("choose_file", "accept", "video")},
	vcase{name: "slash/bookmark", desc: "插入网页书签：让界面填网址", md: "/ǀ", cmd: "slash", args: `{"key":"bookmark"}`, wantSel: "node:b1/", check: wantSideEffect("edit_node", "attr", "url")},
	vcase{name: "slash/table", desc: "插入 3×3 表格（第一行表头），光标进第一格", md: "/ǀ", cmd: "slash", args: `{"key":"table"}`,
		want: "| ǀ |  |  |\n| --- | --- | --- |\n|  |  |  |\n|  |  |  |"},
	vcase{name: "slash/columns2", desc: "插入两栏，光标进第一栏", md: "/ǀ", cmd: "slash", args: `{"key":"columns2"}`,
		want: "<columns>\n<column>\nǀ\n</column>\n<column>\n<empty-block/>\n</column>\n</columns>"},
	vcase{name: "slash/math", desc: "插入公式块：选中并打开编辑", md: "/ǀ", cmd: "slash", args: `{"key":"math"}`,
		wantSel: "node:b1/", check: wantSideEffect("edit_node", "attr", "latex")},
	vcase{name: "slash/mermaid", desc: "插入 Mermaid（默认示例与网页版相同）", md: "/ǀ", cmd: "slash", args: `{"key":"mermaid"}`,
		want: "```mermaid\nflowchart LR\n  A[开始] --> B{判断}\n  B -->|是| C[处理]\n  B -->|否| D[结束]\n```", wantSel: "node:b1/"},
	vcase{name: "slash/graphviz", desc: "插入 Graphviz", md: "/ǀ", cmd: "slash", args: `{"key":"graphviz"}`,
		want: "```dot\ndigraph G {\n  rankdir=LR\n  A -> B -> C\n}\n```"},
	vcase{name: "slash/toc", desc: "插入目录", md: "/ǀ", cmd: "slash", args: `{"key":"toc"}`, want: "<toc/>\n\nǀ"},
	vcase{name: "slash/synced", desc: "插入同步块原件，光标进去", md: "/ǀ", cmd: "slash", args: `{"key":"synced"}`, want: "<synced-block id=\"b1\">\nǀ\n</synced-block>"},
	vcase{name: "slash/page", desc: "子页面：删掉 /page，让界面建页面后插入", md: "a/pageǀ", cmd: "slash", args: `{"key":"page","range":{"from":1,"to":6}}`,
		want: "aǀ", wantSE: "create_page"},
	vcase{name: "slash/database", desc: "数据库：让界面建数据库后插入", md: "/ǀ", cmd: "slash", args: `{"key":"database"}`, want: "ǀ", wantSE: "create_database"},
	vcase{name: "slash/link", desc: "页面链接：打开页面选择器", md: "/linkǀ", cmd: "slash", args: `{"key":"link"}`, want: "ǀ",
		wantSE: "open_picker", check: wantSideEffect("open_picker", "picker", "link_to_page")},
	vcase{name: "slash/date", desc: "/日期 插入今天的日期提及", md: "x /dateǀ", cmd: "slash", args: `{"key":"date","date":"2026-12-03"}`,
		want: "x <mention-date date=\"2026-12-03\"/> ǀ"},
	vcase{name: "slash/inline_math", desc: "插入空的行内公式并打开编辑", md: "a/ǀ", cmd: "slash", args: `{"key":"inline_math","range":{"from":1,"to":2}}`,
		wantSE: "edit_node"},
	vcase{name: "slash/in_empty_item", desc: "空列表项插入分隔线：替换这一项", md: "- a\n- /ǀ", cmd: "slash", args: `{"key":"divider"}`,
		want: "- a\n\n---\n\nǀ"},
	vcase{name: "slash/in_item_with_text", desc: "有文字的列表项插入图片：列表在此后拆开", md: "- aǀ\n- b", cmd: "slash", args: `{"key":"image"}`,
		want: "- a\n\n![]()\n\n- b"},
	vcase{name: "slash/unknown", desc: "未知菜单项报错", md: "/ǀ", cmd: "slash", args: `{"key":"nope"}`, wantErr: true},

	// ---------- 转换为 ----------
	vcase{name: "turn_into/to_h1", desc: "段落转一级标题，id 不变", md: "abǀ", cmd: "turn_into", args: `{"type":"h1"}`, want: "# abǀ", ids: "b1"},
	vcase{name: "turn_into/h2_to_text", desc: "标题转正文", md: "## abǀ", cmd: "turn_into", args: `{"type":"text"}`, want: "abǀ"},
	vcase{name: "turn_into/to_bullet", desc: "段落转列表，顶层 id 留给列表", md: "abǀ", cmd: "turn_into", args: `{"type":"bullet"}`, want: "- abǀ", ids: "b1"},
	vcase{name: "turn_into/to_todo", desc: "段落转待办", md: "abǀ", cmd: "turn_into", args: `{"type":"todo"}`, want: "- [ ] abǀ"},
	vcase{name: "turn_into/to_quote", desc: "段落转引用", md: "abǀ", cmd: "turn_into", args: `{"type":"quote"}`, want: "> abǀ", ids: "b1"},
	vcase{name: "turn_into/to_callout", desc: "段落转标注框", md: "abǀ", cmd: "turn_into", args: `{"type":"callout"}`,
		want: "<callout icon=\"icon:info\" color=\"gray_background\">\nabǀ\n</callout>"},
	vcase{name: "turn_into/to_toggle", desc: "段落转折叠块：文字成为标题", md: "abǀ", cmd: "turn_into", args: `{"type":"toggle"}`,
		want: "<details open>\n<summary>abǀ</summary>\n<empty-block/>\n</details>"},
	vcase{name: "turn_into/to_code", desc: "转代码块：格式去掉，只留文字", md: "**a**bǀ", cmd: "turn_into", args: `{"type":"code"}`, want: "```\nabǀ\n```"},
	vcase{name: "turn_into/keep_color", desc: "转换保留块颜色", md: "abǀ {color=\"blue\"}", cmd: "turn_into", args: `{"type":"h2"}`, want: "## abǀ {color=\"blue\"}"},
	vcase{name: "turn_into/item_to_text", desc: "中间列表项转正文：列表在此拆开", md: "- a\n- bǀ\n- c", cmd: "turn_into", args: `{"type":"text"}`,
		want: "- a\n\nbǀ\n\n- c"},
	vcase{name: "turn_into/item_to_numbered", desc: "只转换这一项", md: "- a\n- bǀ\n- c", cmd: "turn_into", args: `{"type":"numbered"}`,
		want: "- a\n\n1. bǀ\n\n- c"},
	vcase{name: "turn_into/item_same", desc: "已经是该类型：不动", md: "- aǀ", cmd: "turn_into", args: `{"type":"bullet"}`, want: "- aǀ", noop: true},
	vcase{name: "turn_into/item_children_kept", desc: "列表项转折叠块：子块成为折叠内容", md: "- aǀ\n  - x", cmd: "turn_into", args: `{"type":"toggle"}`,
		want: "<details open>\n<summary>aǀ</summary>\n- x\n</details>"},
	vcase{name: "turn_into/toggle_to_text", desc: "折叠块转正文：内容提到后面", md: "<details open>\n<summary>Tǀ</summary>\n\nbody\n</details>", cmd: "turn_into", args: `{"type":"text"}`,
		want: "Tǀ\n\nbody", ids: "b1 n2"},
	vcase{name: "turn_into/quote_to_text", desc: "引用（第一段）转正文：拆掉引用", md: "> abǀ", cmd: "turn_into", args: `{"type":"text"}`, want: "abǀ", ids: "b1"},
	vcase{name: "turn_into/quote_to_callout", desc: "引用转标注框，内容不动", md: "> abǀ", cmd: "turn_into", args: `{"type":"callout"}`,
		want: "<callout icon=\"icon:info\" color=\"gray_background\">\nabǀ\n</callout>"},
	vcase{name: "turn_into/code_to_text", desc: "代码转正文：换行变软换行", md: "```\na\nbǀ\n```", cmd: "turn_into", args: `{"type":"text"}`, want: "a<br>bǀ"},
	vcase{name: "turn_into/heading_to_toggle_h1", desc: "标题转一级折叠标题", md: "# Tǀ", cmd: "turn_into", args: `{"type":"toggle_h1"}`,
		want: "<details heading=\"1\" open>\n<summary>Tǀ</summary>\n<empty-block/>\n</details>"},
	vcase{name: "turn_into/blocks_to_bullets", desc: "多个段落转列表：合成一个列表", md: "a\n\nb", sel: "blocks:1,2", cmd: "turn_into", args: `{"type":"bullet"}`,
		want: "- a\n- b", wantSel: "blocks:b1", ids: "b1"},
	vcase{name: "turn_into/blocks_list_type", desc: "整个列表换类型", md: "- a\n- b", sel: "blocks:1", cmd: "turn_into", args: `{"type":"numbered"}`,
		want: "1. a\n2. b", wantSel: "blocks:b1"},
	vcase{name: "turn_into/blocks_list_to_text", desc: "整个列表转正文：每项一段", md: "- a\n- b", sel: "blocks:1", cmd: "turn_into", args: `{"type":"text"}`,
		want: "a\n\nb", ids: "b1 n2"},
	vcase{name: "turn_into/invalid", desc: "不支持的类型报错", md: "aǀ", cmd: "turn_into", args: `{"type":"page"}`, wantErr: true},

	// ---------- 颜色、对齐、属性 ----------
	vcase{name: "set_color/text", desc: "段落文字色", md: "abǀ", cmd: "set_color", args: `{"color":"red"}`, want: "abǀ {color=\"red\"}"},
	vcase{name: "set_color/background", desc: "段落背景色", md: "abǀ", cmd: "set_color", args: `{"color":"yellow_background"}`, want: "abǀ {color=\"yellow_background\"}"},
	vcase{name: "set_color/clear", desc: "清除颜色", md: "abǀ {color=\"red\"}", cmd: "set_color", args: `{"color":null}`, want: "abǀ"},
	vcase{name: "set_color/item", desc: "列表项：给项里的段落着色", md: "- abǀ", cmd: "set_color", args: `{"color":"blue"}`, want: "- abǀ {color=\"blue\"}"},
	vcase{name: "set_color/toggle", desc: "折叠标题：给折叠块着色", md: "<details open>\n<summary>Tǀ</summary>\n\nx\n</details>", cmd: "set_color", args: `{"color":"green"}`,
		check: func(t *testing.T, r *Result) {
			if attrStr(&r.Blocks[0], "color") != "green" {
				t.Errorf("折叠块颜色没设上：%v", r.Blocks[0].Attrs)
			}
		}},
	vcase{name: "set_color/blocks", desc: "块选择：每个可着色块", md: "a\n\n---\n\nb", sel: "blocks:1,2,3", cmd: "set_color", args: `{"color":"gray"}`,
		want: "a {color=\"gray\"}\n\n---\n\nb {color=\"gray\"}", wantSel: "blocks:b1,b2,b3"},
	vcase{name: "set_color/invalid", desc: "不支持的颜色报错", md: "aǀ", cmd: "set_color", args: `{"color":"#ff0000"}`, wantErr: true},
	vcase{name: "set_align/center", desc: "段落居中", md: "abǀ", cmd: "set_align", args: `{"align":"center"}`,
		check: func(t *testing.T, r *Result) {
			if attrStr(&r.Blocks[0], "textAlign") != "center" {
				t.Errorf("没有居中：%v", r.Blocks[0].Attrs)
			}
		}},
	vcase{name: "set_align/image", desc: "图片对齐", md: "![x](a.png)", sel: "node:1/", cmd: "set_align", args: `{"align":"right"}`, wantSel: "node:b1/",
		check: func(t *testing.T, r *Result) {
			if attrStr(&r.Blocks[0], "align") != "right" {
				t.Errorf("图片没有右对齐：%v", r.Blocks[0].Attrs)
			}
		}},
	vcase{name: "set_attrs/image_src", desc: "上传完成写回图片地址", md: "![](x)", sel: "node:1/", cmd: "set_attrs", args: `{"attrs":{"src":"lemon://file/f1","width":480}}`,
		want: "![](lemon://file/f1){width=480}", wantSel: "node:b1/"},
	vcase{name: "set_attrs/code_language", desc: "改代码语言", md: "```\naǀ\n```", cmd: "set_attrs", args: `{"attrs":{"language":"go"}}`, want: "```go\naǀ\n```"},
	vcase{name: "set_attrs/callout_icon", desc: "标注框里改图标：作用于标注框", md: "<callout icon=\"icon:info\">\nhiǀ\n</callout>", cmd: "set_attrs", args: `{"attrs":{"icon":"lucide:rocket"}}`,
		want: "<callout icon=\"lucide:rocket\">\nhiǀ\n</callout>"},
	vcase{name: "set_attrs/child_page", desc: "建好子页面后写回 pageId", md: "<page id=\"\">x</page>", sel: "node:1/", cmd: "set_attrs", args: `{"attrs":{"pageId":"p9"}}`,
		check: func(t *testing.T, r *Result) {
			if attrStr(&r.Blocks[0], "pageId") != "p9" {
				t.Errorf("pageId 没写回：%v", r.Blocks[0].Attrs)
			}
		}},
	vcase{name: "set_attrs/not_allowed", desc: "节点没有这个属性：报错", md: "aǀ", cmd: "set_attrs", args: `{"attrs":{"src":"x"}}`, wantErr: true},

	// ---------- 待办、折叠 ----------
	vcase{name: "toggle_task/check", desc: "勾选待办", md: "- [ ] aǀ", cmd: "toggle_task", want: "- [x] aǀ"},
	vcase{name: "toggle_task/uncheck", desc: "取消勾选", md: "- [x] aǀ", cmd: "toggle_task", want: "- [ ] aǀ"},
	vcase{name: "toggle_task/nested", desc: "只改光标所在的那一项", md: "- [ ] a\n  - [ ] bǀ", cmd: "toggle_task", want: "- [ ] a\n  - [x] bǀ"},
	vcase{name: "toggle_task/blocks", desc: "块选择：没全勾就全部勾上", md: "- [x] a\n- [ ] b", sel: "blocks:1", cmd: "toggle_task", want: "- [x] a\n- [x] b"},
	vcase{name: "toggle_task/not_task", desc: "不是待办：不动", md: "aǀ", cmd: "toggle_task", want: "aǀ", noop: true},
	vcase{name: "toggle_open/close", desc: "收起折叠块，光标在内容里时移到标题末尾", md: "<details open>\n<summary>T</summary>\n\nxǀ\n</details>", cmd: "toggle_open",
		want: "<details>\n<summary>Tǀ</summary>\nx\n</details>"},
	vcase{name: "toggle_open/open", desc: "展开折叠块", md: "<details>\n<summary>Tǀ</summary>\n\nx\n</details>", cmd: "toggle_open",
		want: "<details open>\n<summary>Tǀ</summary>\nx\n</details>"},

	// ---------- 复制块 ----------
	vcase{name: "duplicate/paragraph", desc: "复制段落，光标进副本同一位置", md: "aǀb", cmd: "duplicate", want: "ab\n\naǀb", ids: "b1 n1"},
	vcase{name: "duplicate/item", desc: "列表项复制为同级项", md: "- aǀ\n- b", cmd: "duplicate", want: "- a\n- aǀ\n- b"},
	vcase{name: "duplicate/blocks", desc: "块选择：复制全部放在后面并选中副本", md: "a\n\nb\n\nc", sel: "blocks:1,2", cmd: "duplicate",
		want: "a\n\nb\n\na\n\nb\n\nc", wantSel: "blocks:n1,n2"},
	vcase{name: "duplicate/child_page", desc: "复制子页面块：让界面复制页面", md: "<page id=\"p1\">T</page>", sel: "node:1/", cmd: "duplicate",
		wantSel: "node:n1/", wantSE: "duplicate_page", check: wantSideEffect("duplicate_page", "page_id", "p1")},
	vcase{name: "duplicate/image", desc: "复制图片", md: "![x](a.png)", sel: "node:1/", cmd: "duplicate", want: "![x](a.png)\n\n![x](a.png)", wantSel: "node:n1/"},

	// ---------- 删除块 ----------
	vcase{name: "delete_blocks/unit", desc: "删除光标所在块，光标到上一块末尾", md: "a\n\nbǀ\n\nc", cmd: "delete_blocks", want: "aǀ\n\nc", ids: "b1 b3"},
	vcase{name: "delete_blocks/only", desc: "删光了：留一个空段落", md: "aǀ", cmd: "delete_blocks", want: "ǀ", ids: "n1"},
	vcase{name: "delete_blocks/item", desc: "删除列表项", md: "- a\n- bǀ", cmd: "delete_blocks", want: "- aǀ"},
	vcase{name: "delete_blocks/first", desc: "删第一块：光标到下一块开头", md: "a\n\nb", sel: "blocks:1", cmd: "delete_blocks", want: "ǀb", ids: "b2"},
	vcase{name: "delete_blocks/column_last", desc: "删掉一列里唯一的块：只剩一列时拆掉分栏", md: "<columns>\n<column>\n\nxǀ\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>", cmd: "delete_blocks",
		want: "ǀy"},

	// ---------- 上移下移 ----------
	vcase{name: "move/up", desc: "上移", md: "a\n\nbǀ", cmd: "move_up", want: "bǀ\n\na", ids: "b2 b1"},
	vcase{name: "move/down", desc: "下移", md: "aǀ\n\nb", cmd: "move_down", want: "b\n\naǀ"},
	vcase{name: "move/up_first", desc: "第一块上移不动", md: "aǀ\n\nb", cmd: "move_up", want: "aǀ\n\nb", noop: true},
	vcase{name: "move/up_item", desc: "列表项上移", md: "- a\n- bǀ", cmd: "move_up", want: "- bǀ\n- a"},
	vcase{name: "move/up_first_item", desc: "第一项上移：越过列表前一块", md: "x\n\n- aǀ\n- b", cmd: "move_up", want: "- aǀ\n\nx\n\n- b"},
	vcase{name: "move/up_out_of_toggle", desc: "折叠内容第一块上移：移到折叠块前", md: "<details open>\n<summary>T</summary>\n\nxǀ\n\ny\n</details>", cmd: "move_up",
		want: "xǀ\n\n<details open>\n<summary>T</summary>\ny\n</details>"},
	vcase{name: "move/blocks_down", desc: "块选择整体下移", md: "a\n\nb\n\nc", sel: "blocks:1,2", cmd: "move_down", want: "c\n\na\n\nb", wantSel: "blocks:b1,b2"},
	vcase{name: "move/with_before", desc: "与窗口外的上一块交换", md: "a\n\nbǀ", edge: "<", cmd: "move_up", want: "bǀ\n\na"},

	// ---------- 拖动 ----------
	vcase{name: "move_to/before", desc: "拖到某块前面", md: "a\n\nb\n\nc", sel: "blocks:3", cmd: "move_to", args: `{"target":"b1","side":"before"}`,
		want: "c\n\na\n\nb", wantSel: "blocks:b3"},
	vcase{name: "move_to/after", desc: "拖到某块后面", md: "a\n\nb\n\nc", sel: "blocks:1", cmd: "move_to", args: `{"target":"b2","side":"after"}`,
		want: "b\n\na\n\nc"},
	vcase{name: "move_to/right", desc: "拖到右边：并排成两栏，分栏沿用目标 id", md: "a\n\nb", sel: "blocks:2", cmd: "move_to", args: `{"target":"b1","side":"right"}`,
		want: "<columns>\n<column>\na\n</column>\n<column>\nb\n</column>\n</columns>", ids: "b1", wantSel: "blocks:b1"},
	vcase{name: "move_to/left", desc: "拖到左边", md: "a\n\nb", sel: "blocks:2", cmd: "move_to", args: `{"target":"b1","side":"left"}`,
		want: "<columns>\n<column>\nb\n</column>\n<column>\na\n</column>\n</columns>"},
	vcase{name: "move_to/new_column", desc: "拖到分栏某一列旁边：新增一列", md: "<columns>\n<column>\n\nx\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>\n\nz", sel: "blocks:2", cmd: "move_to",
		args: `{"target":"b1","leaf":1,"side":"right"}`,
		want: "<columns>\n<column>\nx\n</column>\n<column>\ny\n</column>\n<column>\nz\n</column>\n</columns>"},
	vcase{name: "move_to/into_column", desc: "拖进分栏的某一列（放在某块下面）", md: "<columns>\n<column>\n\nx\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>\n\nz", sel: "blocks:2", cmd: "move_to",
		args: `{"target":"b1","leaf":0,"side":"after"}`,
		want: "<columns>\n<column>\nx\n\nz\n</column>\n<column>\ny\n</column>\n</columns>"},
	vcase{name: "move_to/between_items", desc: "段落拖到列表项之间：列表在此拆开", md: "- a\n- b\n\nc", sel: "blocks:2", cmd: "move_to", args: `{"target":"b1","leaf":0,"side":"after"}`,
		want: "- a\n\nc\n\n- b"},
	vcase{name: "move_to/item_out", desc: "把列表项拖出列表：包进同类型列表", md: "1. a\n2. bǀ\n\nc", cmd: "move_to", args: `{"target":"b2","side":"after"}`,
		want: "1. a\n\nc\n\n1. bǀ"},
	vcase{name: "move_to/page", desc: "拖到页面树节点：从本页删除，交给界面追加到那个页面", md: "a\n\nb", sel: "blocks:2", cmd: "move_to", args: `{"page_id":"p2"}`,
		want: "aǀ", wantSE: "move_to_page", check: wantSideEffect("move_to_page", "page_id", "p2")},
	vcase{name: "move_to/self", desc: "拖到自己身上：不动", md: "a\n\nb", sel: "blocks:1", cmd: "move_to", args: `{"target":"b1","side":"after"}`, noop: true},

	// ---------- 表格 ----------
	vcase{name: "table/add_row_after", desc: "在下面加一行", md: "| a | b |\n| - | - |\n| cǀ | d |", cmd: "table", args: `{"op":"add_row_after"}`,
		want: "| a | b |\n| --- | --- |\n| cǀ | d |\n|  |  |"},
	vcase{name: "table/add_row_before", desc: "在上面加一行", md: "| a | b |\n| - | - |\n| cǀ | d |", cmd: "table", args: `{"op":"add_row_before"}`,
		want: "| a | b |\n| --- | --- |\n|  |  |\n| cǀ | d |"},
	vcase{name: "table/add_col_before", desc: "在左边加一列（表头行加表头格）", md: "| a | b |\n| - | - |\n| c | dǀ |", cmd: "table", args: `{"op":"add_col_before"}`,
		want: "| a |  | b |\n| --- | --- | --- |\n| c |  | dǀ |"},
	vcase{name: "table/delete_row", desc: "删除当前行", md: "| a | b |\n| - | - |\n| cǀ | d |\n| e | f |", cmd: "table", args: `{"op":"delete_row"}`,
		want: "| a | b |\n| --- | --- |\n| ǀe | f |"},
	vcase{name: "table/delete_col", desc: "删除当前列", md: "| a | b |\n| - | - |\n| c | dǀ |", cmd: "table", args: `{"op":"delete_col"}`,
		want: "| a |\n| --- |\n| ǀc |"},
	vcase{name: "table/delete_last_row", desc: "删掉最后一行：整个表格删除", md: "| aǀ |\n| - |", cmd: "table", args: `{"op":"delete_row"}`, want: "ǀ", ids: "n1"},
	vcase{name: "table/delete_table", desc: "删除表格，光标到上一块", md: "x\n\n| aǀ |\n| - |", cmd: "table", args: `{"op":"delete_table"}`, want: "xǀ", ids: "b1"},
	vcase{name: "table/toggle_header_row", desc: "切换标题行", md: "| a | b |\n| - | - |\n| cǀ | d |", cmd: "table", args: `{"op":"toggle_header_row"}`,
		check: func(t *testing.T, r *Result) {
			if r.Blocks[0].Content[0].Content[0].Type != tTableCell {
				t.Errorf("标题行没有取消")
			}
		}},
	vcase{name: "table/not_in_table", desc: "不在表格里：不动", md: "aǀ", cmd: "table", args: `{"op":"add_row_after"}`, want: "aǀ", noop: true},

	// ---------- 加号、插入块 ----------
	vcase{name: "add_below/text", desc: "加号：下面插入「/」段落并打开斜杠菜单", md: "aǀ\n\nb", cmd: "add_below", want: "a\n\n/ǀ\n\nb", wantSE: "open_slash",
		check: wantSideEffect("open_slash", "block", "n1")},
	vcase{name: "add_below/blocks", desc: "块选择时插在最后一块下面", md: "a\n\nb", sel: "blocks:1,2", cmd: "add_below", want: "a\n\nb\n\n/ǀ"},
	vcase{name: "insert_block/child_page", desc: "界面建好子页面后插入：空行时替换", md: "ǀ", cmd: "insert_block", args: `{"node":{"type":"childPage","attrs":{"pageId":"p1"}}}`,
		want: "<page id=\"p1\"/>", wantSel: "node:b1/", ids: "b1"},
	vcase{name: "insert_block/after_text", desc: "有文字时插在下面", md: "aǀ", cmd: "insert_block", args: `{"node":{"type":"childDatabase","attrs":{"pageId":"d1","viewId":"v1"}}}`,
		wantSel: "node:n1/", ids: "b1 n1"},
	vcase{name: "insert_block/bad_type", desc: "不能插入行内节点", md: "aǀ", cmd: "insert_block", args: `{"node":{"type":"text","text":"x"}}`, wantErr: true},
)

// 同步块、标注框里的情形。
var _ = addCases(
	vcase{name: "synced/split", desc: "同步块原件里回车：在同步块里新建段落", md: "<synced-block id=\"s1\">\nabǀcd\n</synced-block>", cmd: "split",
		want: "<synced-block id=\"b1\">\nab\n\nǀcd\n</synced-block>"},
	vcase{name: "synced/backspace_first", desc: "同步块第一块行首退格：不把内容并出同步块", md: "x\n\n<synced-block id=\"s1\">\nǀab\n</synced-block>", cmd: "backspace", noop: true},
	vcase{name: "synced/backspace_inside", desc: "同步块里第二块退格与第一块合并", md: "<synced-block id=\"s1\">\na\n\nǀb\n</synced-block>", cmd: "backspace",
		want: "<synced-block id=\"b1\">\naǀb\n</synced-block>"},
	vcase{name: "synced/after_backspace", desc: "同步块后面的段落退格：整体选中同步块", md: "<synced-block id=\"s1\">\na\n</synced-block>\n\nǀx", cmd: "backspace",
		wantSel: "blocks:b1"},
	vcase{name: "synced/delete_into", desc: "同步块前面的段落行尾删除：不把同步块内容拉出来", md: "xǀ\n\n<synced-block id=\"s1\">\na\n</synced-block>", cmd: "delete",
		wantSel: "blocks:b2"},
	vcase{name: "synced/indent_into", desc: "段落缩进进上面的同步块原件", md: "<synced-block id=\"s1\">\na\n</synced-block>\n\nǀb", cmd: "indent",
		want: "<synced-block id=\"b1\">\na\n\nǀb\n</synced-block>"},
	vcase{name: "synced/outdent_out", desc: "同步块里的块取消缩进：移到同步块后面", md: "<synced-block id=\"s1\">\na\n\nǀb\n</synced-block>", cmd: "outdent",
		want: "<synced-block id=\"b1\">\na\n</synced-block>\n\nǀb"},
	vcase{name: "synced/ref_delete", desc: "选中同步块引用后退格删除", md: "a\n\n<synced-block source=\"s1\"/>", sel: "node:2/", cmd: "backspace", want: "aǀ", ids: "b1"},
	vcase{name: "synced/paste", desc: "同步块里粘贴多行", md: "<synced-block id=\"s1\">\nǀ\n</synced-block>", cmd: "paste", args: `{"text":"x\ny"}`,
		want: "<synced-block id=\"b1\">\nx\n\nyǀ\n</synced-block>"},
	vcase{name: "callout/indent_into", desc: "段落缩进进上面的标注框", md: "<callout icon=\"icon:info\">\na\n</callout>\n\nǀb", cmd: "indent",
		want: "<callout icon=\"icon:info\">\na\n\nǀb\n</callout>"},
	vcase{name: "callout/outdent_middle", desc: "标注框中间的块移出：标注框拆成两段", md: "<callout icon=\"icon:info\">\na\n\nǀb\n\nc\n</callout>", cmd: "outdent",
		want: "<callout icon=\"icon:info\">\na\n</callout>\n\nǀb\n\n<callout icon=\"icon:info\">\nc\n</callout>"},
	vcase{name: "callout/turn_bullet", desc: "标注框第一块转列表：整个标注框转换，其余块成为列表项子块", md: "<callout icon=\"icon:info\">\naǀ\n\nb\n</callout>", cmd: "turn_into", args: `{"type":"bullet"}`,
		want: "- aǀ\n\n  b", ids: "b1"},
	vcase{name: "callout/input_quote_rule", desc: "标注框里的段落可以用快捷输入转列表", md: "<callout icon=\"icon:info\">\n1.ǀ\n</callout>", cmd: "input", args: `{"text":" "}`,
		want: "<callout icon=\"icon:info\">\n1. ǀ\n</callout>", wantRule: "ordered_list"},
	vcase{name: "column/split", desc: "分栏里回车在这一列里新建段落", md: "<columns>\n<column>\n\naǀ\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>", cmd: "split",
		want: "<columns>\n<column>\na\n\nǀ\n</column>\n<column>\ny\n</column>\n</columns>"},
	vcase{name: "column/delete_end", desc: "分栏一列末尾删除：不并入下一列", md: "<columns>\n<column>\n\naǀ\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>", cmd: "delete", noop: true},
	vcase{name: "column/indent_list", desc: "分栏里的列表项缩进", md: "<columns>\n<column>\n\n- a\n- ǀb\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>", cmd: "indent",
		want: "<columns>\n<column>\n- a\n  - ǀb\n</column>\n<column>\ny\n</column>\n</columns>"},
	vcase{name: "column/image_node_delete", desc: "删除分栏里的图片（节点选区用路径定位）", md: "<columns>\n<column>\n\n![x](a.png)\n\nk\n\n</column>\n<column>\n\ny\n\n</column>\n</columns>", sel: "node:1/0.0", cmd: "delete_blocks",
		want: "<columns>\n<column>\nǀk\n</column>\n<column>\ny\n</column>\n</columns>"},
	vcase{name: "quote/split_middle", desc: "引用里回车在引用里拆开", md: "> aǀb", cmd: "split", want: "> a\n>\n> ǀb"},
	vcase{name: "quote/turn_h1_inner", desc: "引用第二段转标题：只转这一段", md: "> a\n>\n> bǀ", cmd: "turn_into", args: `{"type":"h1"}`, want: "> a\n>\n> # bǀ"},
	vcase{name: "toggle/indent_into_body", desc: "折叠内容里的列表项缩进", md: "<details open>\n<summary>T</summary>\n\n- a\n- ǀb\n</details>", cmd: "indent",
		want: "<details open>\n<summary>T</summary>\n- a\n  - ǀb\n</details>"},
	vcase{name: "toggle/paste_title", desc: "折叠标题里粘贴单行", md: "<details open>\n<summary>Tǀ</summary>\n\nx\n</details>", cmd: "paste", args: `{"text":"YZ"}`,
		want: "<details open>\n<summary>TYZǀ</summary>\nx\n</details>"},
	vcase{name: "task/split_nested", desc: "嵌套待办拆开", md: "- [ ] a\n  - [x] bǀc", cmd: "split", want: "- [ ] a\n  - [x] b\n  - [ ] ǀc"},
	vcase{name: "task/backspace_nested_empty", desc: "空的嵌套待办回车取消缩进", md: "- [ ] a\n  - [ ] ǀ", cmd: "split", want: "- [ ] a\n- [ ] ǀ"},
	vcase{name: "cell/backspace_join_breaks", desc: "单元格里软换行后退格删除软换行", md: "| a |\n| - |\n| x<br>ǀy |", cmd: "backspace", want: "| a |\n| --- |\n| xǀy |"},
	vcase{name: "cell/delete_end_noop", desc: "单元格末尾删除不并入下一格", md: "| a | b |\n| - | - |\n| xǀ | y |", cmd: "delete", noop: true},
)
