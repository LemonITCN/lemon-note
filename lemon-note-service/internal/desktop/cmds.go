package desktop

import (
	"context"
	"encoding/json"
	"strings"
)

// cmd.list（docs/desktop.md §13.5、§14.6）：命令面板的全部命令与三端默认快捷键。快捷键写法：Mod 在 macOS 是 Cmd、
// 在 Windows / Linux 是 Ctrl；Alt 在 macOS 是 Option；多个键用 +，组合键序列用空格。用户改过的快捷键在客户端设置 shortcuts 里，
// 返回时已合并（user: true），并标出冲突（conflicts）。

type command struct {
	ID       string `json:"id"`
	Zh       string `json:"zh"`
	En       string `json:"en"`
	Category string `json:"category"`
	Key      string `json:"key,omitempty"`     // 默认快捷键（三端通用写法）
	KeyMac   string `json:"key_mac,omitempty"` // 只在 macOS 不同时
	NeedPage bool   `json:"needs_page,omitempty"`
	Mobile   bool   `json:"mobile,omitempty"` // 移动端也有
}

var commands = []command{
	// 导航
	{ID: "nav.quick_switch", Zh: "快速切换", En: "Quick switcher", Category: "nav", Key: "Mod+O", Mobile: true},
	{ID: "nav.command_palette", Zh: "命令面板", En: "Command palette", Category: "nav", Key: "Mod+P"},
	{ID: "nav.search", Zh: "搜索", En: "Search", Category: "nav", Key: "Mod+Shift+F", Mobile: true},
	{ID: "nav.back", Zh: "后退", En: "Back", Category: "nav", Key: "Mod+[", KeyMac: "Mod+["},
	{ID: "nav.forward", Zh: "前进", En: "Forward", Category: "nav", Key: "Mod+]"},
	{ID: "nav.daily_today", Zh: "打开今天的日记", En: "Open today's daily note", Category: "nav", Key: "Mod+Shift+D", Mobile: true},
	{ID: "nav.daily_prev", Zh: "上一篇日记", En: "Previous daily note", Category: "nav", NeedPage: true},
	{ID: "nav.daily_next", Zh: "下一篇日记", En: "Next daily note", Category: "nav", NeedPage: true},
	{ID: "nav.graph", Zh: "打开图谱", En: "Open graph view", Category: "nav", Key: "Mod+G"},
	{ID: "nav.inbox", Zh: "收件箱", En: "Inbox", Category: "nav", Mobile: true},
	{ID: "nav.trash", Zh: "回收站", En: "Trash", Category: "nav", Mobile: true},
	{ID: "nav.settings", Zh: "设置", En: "Settings", Category: "nav", Key: "Mod+,", Mobile: true},
	{ID: "nav.switch_workspace", Zh: "切换工作区", En: "Switch workspace", Category: "nav", Key: "Mod+Shift+O"},
	// 标签与窗口
	{ID: "tab.new", Zh: "新建标签", En: "New tab", Category: "tab", Key: "Mod+T"},
	{ID: "tab.close", Zh: "关闭标签", En: "Close tab", Category: "tab", Key: "Mod+W"},
	{ID: "tab.reopen", Zh: "恢复关闭的标签", En: "Reopen closed tab", Category: "tab", Key: "Mod+Shift+T"},
	{ID: "tab.next", Zh: "下一个标签", En: "Next tab", Category: "tab", Key: "Ctrl+Tab"},
	{ID: "tab.prev", Zh: "上一个标签", En: "Previous tab", Category: "tab", Key: "Ctrl+Shift+Tab"},
	{ID: "tab.pin", Zh: "固定标签", En: "Pin tab", Category: "tab"},
	{ID: "tab.split_right", Zh: "向右分屏", En: "Split right", Category: "tab", Key: "Mod+\\"},
	{ID: "tab.split_down", Zh: "向下分屏", En: "Split down", Category: "tab", Key: "Mod+Shift+\\"},
	{ID: "view.toggle_sidebar", Zh: "显示 / 隐藏侧栏", En: "Toggle sidebar", Category: "view", Key: "Mod+Shift+L", KeyMac: "Mod+\\"},
	{ID: "view.toggle_right_panel", Zh: "显示 / 隐藏右侧面板", En: "Toggle right panel", Category: "view", Key: "Mod+Shift+R"},
	{ID: "view.outline", Zh: "大纲", En: "Outline", Category: "view", NeedPage: true},
	{ID: "view.backlinks", Zh: "反向链接", En: "Backlinks", Category: "view", NeedPage: true},
	{ID: "view.outgoing", Zh: "出链", En: "Outgoing links", Category: "view", NeedPage: true},
	{ID: "view.tags", Zh: "标签", En: "Tags", Category: "view"},
	{ID: "view.local_graph", Zh: "局部图谱", En: "Local graph", Category: "view", NeedPage: true},
	{ID: "view.page_info", Zh: "页面信息", En: "Page info", Category: "view", NeedPage: true},
	{ID: "view.comments", Zh: "评论", En: "Comments", Category: "view", NeedPage: true, Mobile: true},
	{ID: "view.agent", Zh: "智能体", En: "Agent", Category: "view", Key: "Mod+J", Mobile: true},
	{ID: "view.zoom_in", Zh: "放大", En: "Zoom in", Category: "view", Key: "Mod+="},
	{ID: "view.zoom_out", Zh: "缩小", En: "Zoom out", Category: "view", Key: "Mod+-"},
	{ID: "view.zoom_reset", Zh: "实际大小", En: "Actual size", Category: "view", Key: "Mod+0"},
	// 页面
	{ID: "page.new", Zh: "新建页面", En: "New page", Category: "page", Key: "Mod+N", Mobile: true},
	{ID: "page.new_from_template", Zh: "从模板新建页面", En: "New page from template", Category: "page"},
	{ID: "page.insert_template", Zh: "插入模板", En: "Insert template", Category: "page", NeedPage: true},
	{ID: "page.duplicate", Zh: "创建副本", En: "Duplicate page", Category: "page", NeedPage: true},
	{ID: "page.move", Zh: "移动到", En: "Move to", Category: "page", Key: "Mod+Shift+M", NeedPage: true, Mobile: true},
	{ID: "page.trash", Zh: "移到回收站", En: "Move to trash", Category: "page", NeedPage: true, Mobile: true},
	{ID: "page.favorite", Zh: "加入书签", En: "Bookmark", Category: "page", NeedPage: true, Mobile: true},
	{ID: "page.copy_link", Zh: "复制链接", En: "Copy link", Category: "page", Key: "Mod+Alt+L", NeedPage: true, Mobile: true},
	{ID: "page.history", Zh: "历史版本", En: "Page history", Category: "page", NeedPage: true, Mobile: true},
	{ID: "page.share", Zh: "分享", En: "Share", Category: "page", NeedPage: true, Mobile: true},
	{ID: "page.export_markdown", Zh: "导出 Markdown", En: "Export as Markdown", Category: "page", NeedPage: true},
	{ID: "page.export_html", Zh: "导出 HTML", En: "Export as HTML", Category: "page", NeedPage: true},
	{ID: "page.full_width", Zh: "全宽", En: "Full width", Category: "page", NeedPage: true},
	{ID: "page.small_text", Zh: "小字号", En: "Small text", Category: "page", NeedPage: true},
	{ID: "page.lock", Zh: "锁定页面", En: "Lock page", Category: "page", NeedPage: true, Mobile: true},
	{ID: "page.reveal", Zh: "在文件管理器中显示", En: "Reveal in file manager", Category: "page", NeedPage: true},
	{ID: "page.open_external", Zh: "用默认程序打开", En: "Open in default app", Category: "page", NeedPage: true},
	{ID: "page.open_in_browser", Zh: "在浏览器中打开", En: "Open in browser", Category: "page", NeedPage: true},
	// 编辑
	{ID: "edit.undo", Zh: "撤销", En: "Undo", Category: "edit", Key: "Mod+Z", NeedPage: true, Mobile: true},
	{ID: "edit.redo", Zh: "重做", En: "Redo", Category: "edit", Key: "Mod+Shift+Z", NeedPage: true, Mobile: true},
	{ID: "edit.find", Zh: "查找", En: "Find", Category: "edit", Key: "Mod+F", NeedPage: true},
	{ID: "edit.replace", Zh: "查找替换", En: "Find and replace", Category: "edit", Key: "Mod+H", KeyMac: "Mod+Alt+F", NeedPage: true},
	{ID: "edit.bold", Zh: "加粗", En: "Bold", Category: "edit", Key: "Mod+B", NeedPage: true, Mobile: true},
	{ID: "edit.italic", Zh: "斜体", En: "Italic", Category: "edit", Key: "Mod+I", NeedPage: true, Mobile: true},
	{ID: "edit.underline", Zh: "下划线", En: "Underline", Category: "edit", Key: "Mod+U", NeedPage: true, Mobile: true},
	{ID: "edit.strike", Zh: "删除线", En: "Strikethrough", Category: "edit", Key: "Mod+Shift+S", NeedPage: true, Mobile: true},
	{ID: "edit.code", Zh: "行内代码", En: "Inline code", Category: "edit", Key: "Mod+E", NeedPage: true, Mobile: true},
	{ID: "edit.math", Zh: "行内公式", En: "Inline equation", Category: "edit", Key: "Mod+Shift+E", NeedPage: true},
	{ID: "edit.link", Zh: "添加链接", En: "Add link", Category: "edit", Key: "Mod+K", NeedPage: true, Mobile: true},
	{ID: "edit.clear_format", Zh: "清除格式", En: "Clear formatting", Category: "edit", Key: "Mod+\\", KeyMac: "Mod+Shift+\\", NeedPage: true},
	{ID: "edit.heading1", Zh: "一级标题", En: "Heading 1", Category: "edit", Key: "Mod+Alt+1", NeedPage: true},
	{ID: "edit.heading2", Zh: "二级标题", En: "Heading 2", Category: "edit", Key: "Mod+Alt+2", NeedPage: true},
	{ID: "edit.heading3", Zh: "三级标题", En: "Heading 3", Category: "edit", Key: "Mod+Alt+3", NeedPage: true},
	{ID: "edit.paragraph", Zh: "正文", En: "Text", Category: "edit", Key: "Mod+Alt+0", NeedPage: true},
	{ID: "edit.todo", Zh: "待办", En: "To-do", Category: "edit", Key: "Mod+Alt+4", NeedPage: true},
	{ID: "edit.bullet", Zh: "无序列表", En: "Bulleted list", Category: "edit", Key: "Mod+Alt+5", NeedPage: true},
	{ID: "edit.numbered", Zh: "有序列表", En: "Numbered list", Category: "edit", Key: "Mod+Alt+6", NeedPage: true},
	{ID: "edit.toggle", Zh: "折叠列表", En: "Toggle list", Category: "edit", Key: "Mod+Alt+7", NeedPage: true},
	{ID: "edit.code_block", Zh: "代码块", En: "Code block", Category: "edit", Key: "Mod+Alt+8", NeedPage: true},
	{ID: "edit.duplicate_block", Zh: "复制块", En: "Duplicate block", Category: "edit", Key: "Mod+D", NeedPage: true},
	{ID: "edit.delete_block", Zh: "删除块", En: "Delete block", Category: "edit", NeedPage: true},
	{ID: "edit.move_up", Zh: "上移", En: "Move up", Category: "edit", Key: "Mod+Shift+Up", NeedPage: true},
	{ID: "edit.move_down", Zh: "下移", En: "Move down", Category: "edit", Key: "Mod+Shift+Down", NeedPage: true},
	{ID: "edit.indent", Zh: "缩进", En: "Indent", Category: "edit", Key: "Tab", NeedPage: true, Mobile: true},
	{ID: "edit.outdent", Zh: "取消缩进", En: "Outdent", Category: "edit", Key: "Shift+Tab", NeedPage: true, Mobile: true},
	{ID: "edit.select_all_blocks", Zh: "全选", En: "Select all", Category: "edit", Key: "Mod+A", NeedPage: true},
	{ID: "edit.comment", Zh: "添加评论", En: "Comment", Category: "edit", Key: "Mod+Shift+M", NeedPage: true, Mobile: true},
	{ID: "edit.copy_markdown", Zh: "复制为 Markdown", En: "Copy as Markdown", Category: "edit", Key: "Mod+Shift+C", NeedPage: true},
	{ID: "edit.paste_plain", Zh: "粘贴为纯文本", En: "Paste as plain text", Category: "edit", Key: "Mod+Shift+V", NeedPage: true},
	{ID: "edit.add_to_chat", Zh: "添加到聊天", En: "Add to chat", Category: "edit", Key: "Mod+L", NeedPage: true},
	// 工作区与仓库
	{ID: "ws.open_vault", Zh: "打开文件夹作为仓库", En: "Open folder as vault", Category: "ws"},
	{ID: "ws.new_vault", Zh: "新建仓库", En: "New vault", Category: "ws"},
	{ID: "ws.import_obsidian", Zh: "导入 Obsidian 库", En: "Import Obsidian vault", Category: "ws"},
	{ID: "ws.add_server", Zh: "添加服务器", En: "Add server", Category: "ws", Mobile: true},
	{ID: "ws.import", Zh: "导入", En: "Import", Category: "ws"},
	{ID: "sync.now", Zh: "立即同步", En: "Sync now", Category: "ws", Mobile: true},
	{ID: "sync.pause", Zh: "暂停同步", En: "Pause sync", Category: "ws", Mobile: true},
	{ID: "app.quit", Zh: "退出", En: "Quit", Category: "app", Key: "Mod+Q"},
}

// mCmdList cmd.list {} → {commands: [...], categories: {id: {zh, en}}}；key 已按当前界面换成本平台写法并合并用户改过的快捷键。
func (c *Core) mCmdList(ctx context.Context, p json.RawMessage) (any, error) {
	ui := c.uiName()
	user, _ := c.client.get("shortcuts").(map[string]any)
	type out struct {
		command
		Default  string   `json:"default"`
		User     bool     `json:"user,omitempty"`
		Conflict []string `json:"conflicts,omitempty"`
	}
	list := make([]out, 0, len(commands))
	byKey := map[string][]string{}
	for _, cmd := range commands {
		if c.isMobile() && !cmd.Mobile {
			continue
		}
		def := cmd.Key
		if ui == "macos" && cmd.KeyMac != "" {
			def = cmd.KeyMac
		}
		o := out{command: cmd, Default: def}
		o.Key = def
		o.KeyMac = ""
		if v, ok := user[cmd.ID].(string); ok {
			o.Key, o.User = v, true
		}
		if o.Key != "" {
			k := strings.ToLower(o.Key)
			byKey[k] = append(byKey[k], cmd.ID)
		}
		list = append(list, o)
	}
	for i := range list {
		if list[i].Key == "" {
			continue
		}
		for _, id := range byKey[strings.ToLower(list[i].Key)] {
			if id != list[i].ID {
				list[i].Conflict = append(list[i].Conflict, id)
			}
		}
	}
	cats := map[string]map[string]string{
		"nav": {"zh": "导航", "en": "Navigation"}, "tab": {"zh": "标签与分屏", "en": "Tabs & splits"}, "view": {"zh": "视图", "en": "View"},
		"page": {"zh": "页面", "en": "Page"}, "edit": {"zh": "编辑", "en": "Editing"}, "ws": {"zh": "工作区", "en": "Workspace"}, "app": {"zh": "应用", "en": "App"},
	}
	return map[string]any{"commands": list, "categories": cats, "mod": modName(ui)}, nil
}

func modName(ui string) string {
	if ui == "macos" || ui == "ios" {
		return "Cmd"
	}
	return "Ctrl"
}
