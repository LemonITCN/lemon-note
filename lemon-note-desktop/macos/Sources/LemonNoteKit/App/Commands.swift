import AppKit

/// 一条命令（cmd.list，§13.5）：id、名字、分类、默认快捷键、是否需要当前页面。
struct CommandInfo {
    let id: String
    let name: String
    let category: String
    let defaultShortcut: String
    let needsPage: Bool
}

/// 命令表与快捷键：核心 cmd.list 给默认表，用户在「设置 → 快捷键」改的存客户端设置 shortcuts。
/// 菜单栏、命令面板、快捷键设置页都从这里取，执行统一交给主窗口 run(command:)。
final class CommandRegistry {
    static let shared = CommandRegistry()
    private(set) var commands: [CommandInfo] = []
    let changed = Signal<Void>()
    /// 最近用过的命令（命令面板排前）
    private(set) var recent: [String] = []

    func load() async {
        let r = (try? await Core.shared.call("cmd.list")) ?? .null
        var list = r["commands"].arrayValue
        if list.isEmpty { list = UIFallback.commands }
        commands = list.map { CommandInfo(id: $0["id"].str, name: $0["name"].string ?? tr("mac.cmd." + $0["id"].str), category: $0["category"].str,
                                          defaultShortcut: $0["shortcut"].str, needsPage: $0["needs_page"].boolValue) }
        // 核心的命令表里没有、但菜单要用的客户端命令，用界面兜底的那份补上
        for c in UIFallback.commands where !commands.contains(where: { $0.id == c["id"].str }) {
            commands.append(CommandInfo(id: c["id"].str, name: c["name"].str, category: c["category"].str, defaultShortcut: c["shortcut"].str, needsPage: c["needs_page"].boolValue))
        }
        recent = ClientSettings.shared.ui("recent_commands").stringArray
        changed.emit()
    }

    func info(_ id: String) -> CommandInfo? { commands.first { $0.id == id } }

    /// 生效的快捷键（用户设置优先，空串表示取消）。
    func shortcut(_ id: String) -> String {
        let user = ClientSettings.shared.shortcuts[id]
        if let s = user.string { return s }
        return info(id)?.defaultShortcut ?? ""
    }

    func setShortcut(_ id: String, _ s: String?) {
        var sc = ClientSettings.shared.shortcuts
        if !sc.isObject { sc = [:] }
        sc[id] = s.map { JSON($0) } ?? .null
        if s == nil, case .object(var o) = sc { o[id] = nil; sc = .object(o) }
        ClientSettings.shared.update(["shortcuts": sc])
        changed.emit()
        NSApp.mainMenu = MainMenu.build()
    }

    /// 与已有快捷键冲突的命令。
    func conflict(_ s: String, except id: String) -> CommandInfo? {
        guard !s.isEmpty else { return nil }
        return commands.first { $0.id != id && shortcut($0.id) == s }
    }

    func noteUsed(_ id: String) {
        recent.removeAll { $0 == id }
        recent.insert(id, at: 0)
        recent = Array(recent.prefix(20))
        ClientSettings.shared.setUI("recent_commands", JSON(recent))
    }

    // MARK: 快捷键文本 ⇄ 菜单键

    /// "mod+shift+p" → (键, 修饰键)
    static func parse(_ s: String) -> (String, NSEvent.ModifierFlags)? {
        guard !s.isEmpty else { return nil }
        var parts = s.lowercased().split(separator: "+").map(String.init)
        // 「mod+\\」「mod+shift++」之类：键本身是加号
        if s.hasSuffix("++") { parts = parts.filter { !$0.isEmpty } + ["+"] }
        guard let key = parts.last else { return nil }
        var m: NSEvent.ModifierFlags = []
        for p in parts.dropLast() {
            switch p {
            case "mod", "cmd", "meta": m.insert(.command)
            case "ctrl", "control": m.insert(.control)
            case "shift": m.insert(.shift)
            case "alt", "option", "opt": m.insert(.option)
            default: break
            }
        }
        let k: String
        switch key {
        case "enter", "return": k = "\r"
        case "tab": k = "\t"
        case "backspace": k = String(UnicodeScalar(8))
        case "delete": k = String(UnicodeScalar(127))
        case "esc", "escape": k = "\u{1b}"
        case "space": k = " "
        case "up": k = String(UnicodeScalar(NSUpArrowFunctionKey)!)
        case "down": k = String(UnicodeScalar(NSDownArrowFunctionKey)!)
        case "left": k = String(UnicodeScalar(NSLeftArrowFunctionKey)!)
        case "right": k = String(UnicodeScalar(NSRightArrowFunctionKey)!)
        default: k = key
        }
        return (k, m)
    }

    /// 显示用：⌘⇧P
    static func display(_ s: String) -> String {
        guard !s.isEmpty else { return "" }
        var out = ""
        let parts = s.lowercased().split(separator: "+").map(String.init)
        for p in parts.dropLast() {
            switch p {
            case "ctrl", "control": out += "⌃"
            case "alt", "option", "opt": out += "⌥"
            case "shift": out += "⇧"
            case "mod", "cmd", "meta": out += "⌘"
            default: break
            }
        }
        let key = s.hasSuffix("++") ? "+" : (parts.last ?? "")
        switch key {
        case "enter", "return": out += "↩"
        case "tab": out += "⇥"
        case "backspace": out += "⌫"
        case "delete": out += "⌦"
        case "esc", "escape": out += "⎋"
        case "space": out += "␣"
        case "up": out += "↑"
        case "down": out += "↓"
        case "left": out += "←"
        case "right": out += "→"
        default: out += key.uppercased()
        }
        return out
    }

    /// 按键事件 → 快捷键文本（设置页录制快捷键用）。
    static func from(event e: NSEvent) -> String? {
        let mods = e.modifierFlags.intersection(.deviceIndependentFlagsMask)
        guard let chars = e.charactersIgnoringModifiers?.lowercased(), !chars.isEmpty else { return nil }
        var key: String
        switch e.keyCode {
        case 36: key = "enter"
        case 48: key = "tab"
        case 51: key = "backspace"
        case 117: key = "delete"
        case 53: return nil
        case 49: key = "space"
        case 126: key = "up"
        case 125: key = "down"
        case 123: key = "left"
        case 124: key = "right"
        default: key = chars
        }
        var parts: [String] = []
        if mods.contains(.command) { parts.append("mod") }
        if mods.contains(.control) { parts.append("ctrl") }
        if mods.contains(.option) { parts.append("alt") }
        if mods.contains(.shift) { parts.append("shift") }
        guard !parts.isEmpty || key.count > 1 else { return nil }
        parts.append(key)
        return parts.joined(separator: "+")
    }
}

/// 菜单项执行命令（主窗口 run(command:)）。
final class CommandTarget: NSObject {
    static let shared = CommandTarget()
    @objc func run(_ sender: NSMenuItem) {
        guard let id = sender.representedObject as? String else { return }
        LemonNoteApp.delegate?.main?.run(command: id)
    }
}

func commandItem(_ id: String, title: String? = nil) -> NSMenuItem {
    let reg = CommandRegistry.shared
    let i = NSMenuItem(title: title ?? reg.info(id)?.name ?? tr("mac.cmd." + id), action: #selector(CommandTarget.run(_:)), keyEquivalent: "")
    i.target = CommandTarget.shared
    i.representedObject = id
    if let (k, m) = CommandRegistry.parse(reg.shortcut(id)) {
        i.keyEquivalent = k
        i.keyEquivalentModifierMask = m
    }
    return i
}
