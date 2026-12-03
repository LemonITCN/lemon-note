import Foundation

/// 客户端设置（core.settings，docs/desktop.md §14.7），由核心保存在客户端数据目录的 client.json。
/// 自由内容（核心只合并第一层）：layouts（按工作区存标签与分屏布局）、recent_pages（按工作区存最近打开的页面），
/// ui（macOS 自己的东西：侧栏宽度、右侧面板、展开的树节点等）。
public final class ClientSettings {
    public static let shared = ClientSettings()
    public private(set) var raw: JSON = [:]
    public let changed = Signal<Void>()

    private init() {}

    public func load(_ j: JSON) {
        raw = j.isObject ? j : [:]
        changed.emit()
    }

    /// 改部分字段：先本地生效，再交给核心保存（核心返回完整设置时以它为准）。
    public func update(_ patch: JSON) {
        var r = raw
        for (k, v) in patch.object?.pairs ?? [] { r[k] = v }
        raw = r
        changed.emit()
        Task { @MainActor in
            if let saved = try? await Core.shared.call("core.settings.set", patch), saved.isObject {
                var merged = self.raw
                for (k, v) in saved.object?.pairs ?? [] { merged[k] = v }
                self.raw = merged
            }
        }
    }

    /// 嵌套字段（editor.font_size 之类）只改其中一项。
    public func update(section: String, key: String, _ v: JSON) {
        var s = raw[section]
        if !s.isObject { s = [:] }
        s[key] = v
        update([section: s] as JSON)
    }

    /// ui 下的一项（各端自由内容）。
    public func ui(_ key: String) -> JSON { raw["ui"][key] }

    public func setUI(_ key: String, _ value: JSON) {
        var u = raw["ui"]
        if !u.isObject { u = [:] }
        u[key] = value
        update(["ui": u])
    }

    /// 第一层合并的自由内容（tabs / layouts）里的一项；值为 null 时删掉它。
    public func setEntry(_ section: String, _ key: String, _ value: JSON) {
        var sec = raw[section]
        if !sec.isObject { sec = [:] }
        sec[key] = value
        var local = raw
        var shown = sec
        if value.isNull { var o = shown.object ?? JSONObject(); o[key] = nil; shown = .object(o) }
        local[section] = shown
        raw = local
        changed.emit()
        var patch = JSONObject()
        var one = JSONObject()
        one[key] = value
        patch[section] = .object(one)
        Task { @MainActor in _ = try? await Core.shared.call("core.settings.set", .object(patch)) }
    }

    // MARK: 字段（docs/desktop.md §14.7；键名与核心 internal/desktop/clientcfg.go 的默认设置一致）
    public var lang: String { raw["lang"].str }
    public var theme: String { raw["theme"].string ?? "system" }
    public var accent: String { raw["appearance"]["accent"].string ?? "blue" }
    /// compact / comfortable（标准）/ spacious
    public var density: String { raw["appearance"]["density"].string ?? "comfortable" }
    public var contentFont: String { raw["appearance"]["font"].string ?? "default" }
    public var contentFontSize: Double { raw["appearance"]["font_size"].double ?? 16 }
    public var reduceMotion: Bool { raw["appearance"]["reduce_motion"].boolValue }
    public var spellcheck: Bool { raw["editor"]["spellcheck"].bool ?? true }
    public var autoPair: Bool { raw["editor"]["auto_pair"].bool ?? true }
    public var smartLists: Bool { raw["editor"]["smart_lists"].bool ?? true }
    public var tabIndent: Bool { raw["editor"]["tab_indent"].bool ?? true }
    public var showHandles: Bool { raw["editor"]["show_block_handles"].bool ?? true }
    public var defaultFullWidth: Bool { raw["editor"]["default_full_width"].bool ?? false }
    /// 关窗：dock（macOS 默认，保留在程序坞）/ menubar（缩到菜单栏）/ quit
    public var closeAction: String { let s = raw["close_action"].str; return s.isEmpty ? "dock" : s }
    /// 启动时打开：last_tabs / daily / page（startup_page = "<ws>:<页面 id>"）
    public var startupOpen: String { raw["startup_open"].string ?? "last_tabs" }
    public var startupPage: String { raw["startup_page"].str }
    public var mcpPort: Int { raw["mcp_port"].int ?? 47310 }
    public var checkUpdate: Bool { raw["check_update"].bool ?? true }
    public var updateChannel: String { raw["update_channel"].string ?? "stable" }
    /// 用户改过的快捷键 {命令 id: "mod+shift+p"}，空串表示取消
    public var shortcuts: JSON { raw["shortcuts"] }
    public var recentVaults: [String] { raw["recent_vaults"].stringArray }
    public var lastWorkspace: String { raw["ui"]["last_ws"].str }
    /// 资源计数调试开关（关于 → 诊断）
    public var resourceCounter: Bool { raw["ui"]["resource_counter"].boolValue }

    public func addRecentVault(_ path: String) {
        var list = recentVaults.filter { $0 != path }
        list.insert(path, at: 0)
        update(["recent_vaults": JSON(Array(list.prefix(12)))])
    }
}
