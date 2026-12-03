import AppKit

/// 最左竖条（52px，§14.2）：顶部留红绿灯位置；智能体、搜索、图谱、今天的日记、命令面板；底部设置、帮助。
final class RailView: ColorView {
    weak var main: MainWindowController?
    private var buttons: [String: GhostIconButton] = [:]

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg-soft")
        borderColor = Palette.color("border")
        borderEdges = .maxX
        let items: [(String, String, String)] = [
            ("toggle_agent", "assistant", "nav.assistant"), ("quick_switcher", "search", "mac.cmd.quick_switcher"),
            ("graph_view", "graph", "mac.cmd.graph_view"), ("daily_today", "calendar", "mac.cmd.daily_today"),
            ("command_palette", "terminal", "mac.cmd.command_palette"),
        ]
        for (cmd, icon, label) in items {
            let b = GhostIconButton(icon, size: 19, tooltip: tr(label)) { [weak self] in self?.main?.run(command: cmd) }
            buttons[cmd] = b
            addSubview(b)
        }
        let settings = GhostIconButton("settings", size: 19, tooltip: tr("settings.title")) { PreferencesWindowController.show(page: "appearance") }
        buttons["settings"] = settings
        addSubview(settings)
        let help = GhostIconButton("question", size: 19, tooltip: tr("mac.menu.helpSite")) { LemonNoteApp.delegate?.openHelp(nil) }
        buttons["help"] = help
        addSubview(help)
    }
    required init?(coder: NSCoder) { fatalError() }

    func update() { buttons["toggle_agent"]?.isOn = main?.shell.agentOpen ?? false }

    override func layout() {
        super.layout()
        // 顶部 52 留给红绿灯
        var y: CGFloat = 52
        let s: CGFloat = 34
        for k in ["toggle_agent", "quick_switcher", "graph_view", "daily_today", "command_palette"] {
            buttons[k]?.frame = NSRect(x: (bounds.width - s) / 2, y: y, width: s, height: s)
            y += s + 6
        }
        var by = bounds.height - 12 - s
        for k in ["help", "settings"] {
            buttons[k]?.frame = NSRect(x: (bounds.width - s) / 2, y: by, width: s, height: s)
            by -= s + 6
        }
    }

    override func mouseDown(with event: NSEvent) {
        // 空白处可拖动窗口（透明标题栏）
        window?.performDrag(with: event)
    }
}
