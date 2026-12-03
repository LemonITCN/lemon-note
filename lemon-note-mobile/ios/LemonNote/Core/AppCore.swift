import Foundation
import LemonNoteShared
import UIKit

/// 简单的观察者：owner 释放后自动失效（§14.8：订阅随视图控制器释放）。
final class Signal<T> {
    private struct Entry { weak var owner: AnyObject?; let fn: (T) -> Void }
    private var list: [Entry] = []

    func observe(_ owner: AnyObject, _ fn: @escaping (T) -> Void) {
        list.append(Entry(owner: owner, fn: fn))
    }

    func emit(_ v: T) {
        list.removeAll { $0.owner == nil }
        for e in list { e.fn(v) }
    }

    func remove(_ owner: AnyObject) { list.removeAll { $0.owner === owner || $0.owner == nil } }
    var count: Int { list.filter { $0.owner != nil }.count }
}

/// 进程内核心（mobilecore）与它的 RPC 客户端（docs/desktop.md §4、§19.2）。
/// 启动：拼配置（数据目录、缓存目录、语言、钥匙串里的密钥）→ Start → core.hello → 文案、图标、颜色表。
final class AppCore {
    static let shared = AppCore()

    enum State: Equatable {
        case idle
        case starting
        case ready
        case failed(String)
    }

    private(set) var state: State = .idle
    let stateChanged = Signal<State>()
    private(set) var rpc: RPCClient?
    private(set) var hello: JSON = .null
    /// 本次运行的客户端设置（core.settings）
    private(set) var settings: JSON = .null

    private init() {}

    var isReady: Bool { state == .ready }

    static var dataDir: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("LemonNote", isDirectory: true)
        try? FileManager.default.createDirectory(at: base, withIntermediateDirectories: true)
        // 数据目录不进 iCloud 备份（副本可以从服务器重建；未同步的外箱在本机，丢了只影响本机）
        var u = base
        var rv = URLResourceValues()
        rv.isExcludedFromBackup = true
        try? u.setResourceValues(rv)
        return base
    }

    static var cacheDir: URL {
        let base = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("LemonNote", isDirectory: true)
        try? FileManager.default.createDirectory(at: base, withIntermediateDirectories: true)
        return base
    }

    nonisolated static var tempDir: URL {
        let u = FileManager.default.temporaryDirectory.appendingPathComponent("LemonNote", isDirectory: true)
        try? FileManager.default.createDirectory(at: u, withIntermediateDirectories: true)
        return u
    }

    /// 界面语言：客户端设置 > 系统语言（中文系统 zh-CN，其余 en）。
    static var preferredLang: String {
        if let l = UserDefaults.standard.string(forKey: "ln.lang"), l == "en" || l == "zh-CN" { return l }
        let sys = Locale.preferredLanguages.first ?? "zh"
        return sys.hasPrefix("zh") ? "zh-CN" : "en"
    }

    static var deviceName: String { UIDevice.current.name }

    /// 先用应用包里的文案兜底（核心就绪前的界面、核心缺失时的提示）。
    static func loadBundledStrings() {
        let lang = preferredLang
        func layer(_ name: String) -> [String: String] {
            guard let u = Bundle.main.url(forResource: name, withExtension: "json", subdirectory: "strings"),
                  let d = try? Data(contentsOf: u) else { return [:] }
            return L10n.parseFlat(d)
        }
        var layers = [layer("web.zh-CN"), layer("desktop.zh-CN"), layer("ios.zh-CN")]
        if lang == "en" { layers += [layer("web.en"), layer("desktop.en"), layer("ios.en")] }
        L10n.loadLayers(layers, lang: lang)
    }

    static func bundledIOSStrings(lang: String) -> [String: String] {
        func layer(_ name: String) -> [String: String] {
            guard let u = Bundle.main.url(forResource: name, withExtension: "json", subdirectory: "strings"),
                  let d = try? Data(contentsOf: u) else { return [:] }
            return L10n.parseFlat(d)
        }
        var m = layer("ios.zh-CN")
        if lang == "en" { for (k, v) in layer("ios.en") { m[k] = v } }
        return m
    }

    func start() async {
        if state == .starting || state == .ready { return }
        setState(.starting)
        let config: JSON = [
            "ui": "ios",
            "data_dir": JSON(AppCore.dataDir.path),
            "cache_dir": JSON(AppCore.cacheDir.path),
            "temp_dir": JSON(AppCore.tempDir.path),
            "lang": JSON(AppCore.preferredLang),
            "hostname": JSON(AppCore.deviceName),
            "secrets": JSON(Keychain.all().mapValues { JSON($0) }),
        ]
        let client = RPCClient(transport: MobileCoreTransport(config: config))
        client.onStateChange = { [weak self] s in
            if case .closed(let why) = s, self?.state == .ready { self?.setState(.failed(why)) }
        }
        do {
            try client.start()
            rpc = client
            client.on("secrets.changed", owner: self) { p in
                let key = p["key"].str
                guard !key.isEmpty else { return }
                Keychain.set(key, p["value"].string)
            }
            client.on("core.fatal", owner: self) { [weak self] p in self?.setState(.failed(p["message"].str)) }
            let dark = UITraitCollection.current.userInterfaceStyle == .dark
            hello = try await client.call("core.hello", [
                "ui": "ios",
                "ui_version": JSON(AppInfo.version),
                "os_version": JSON("iOS " + UIDevice.current.systemVersion + " " + AppInfo.deviceModel),
                "lang": JSON(AppCore.preferredLang),
                "theme": JSON(dark ? "dark" : "light"),
                "metrics": FontMetrics.json(size: 15),
            ], timeout: 30)
            settings = hello["settings"]
            await loadResources(lang: hello["lang"].string ?? AppCore.preferredLang)
            setState(.ready)
        } catch {
            rpc = nil
            setState(.failed(errorText(error)))
        }
    }

    /// 文案、图标、两套颜色表。
    func loadResources(lang: String) async {
        guard let rpc else { return }
        if let s = try? await rpc.call("core.strings", ["lang": JSON(lang)]) {
            var m: [String: String] = [:]
            for (k, v) in s["strings"].object?.pairs ?? [] { if let t = v.string { m[k] = t } }
            // 核心的文案表还没合并 ios.<lang>.json 时，用应用包里的同一份补上缺的键
            for (k, v) in AppCore.bundledIOSStrings(lang: lang) where m[k] == nil { m[k] = v }
            if !m.isEmpty { L10n.load(m, lang: s["lang"].string ?? lang, hash: s["hash"].str) }
        }
        if let i = try? await rpc.call("core.icons") { IconSet.shared.load(i) }
        let accent = Theme.shared.accent
        let light = try? await rpc.call("core.palette", ["theme": "light", "accent": JSON(accent)])
        let dark = try? await rpc.call("core.palette", ["theme": "dark", "accent": JSON(accent)])
        Theme.shared.apply(light: light ?? .null, dark: dark ?? .null)
        Icon.clearCache()
    }

    func restart() async {
        rpc?.stop()
        rpc = nil
        setState(.idle)
        await start()
    }

    private func setState(_ s: State) {
        state = s
        stateChanged.emit(s)
    }

    // MARK: 调用

    func call(_ method: String, _ params: JSON = [:], timeout: Double? = nil) async throws -> JSON {
        guard let rpc else { throw CoreError(code: "core_not_ready", message: tr("errors.core_not_ready")) }
        return try await rpc.call(method, params, timeout: timeout)
    }

    func on(_ event: String, owner: AnyObject, _ fn: @escaping (JSON) -> Void) {
        rpc?.on(event, owner: owner, fn)
    }

    /// 系统深浅色或强调色变了：通知核心（之后的绘制指令按新主题出），重新取颜色表。
    func themeChanged(dark: Bool) {
        guard let rpc else { return }
        rpc.fire("core.set_theme", ["theme": JSON(dark ? "dark" : "light")])
    }

    /// 收到内存警告：核心释放渲染缓存、关闭非当前工作区的引擎（§19.2）。
    func trimMemory() {
        rpc?.fire("core.trim_memory", ["level": "critical"])
    }

    func shutdown() {
        rpc?.fire("core.shutdown")
    }
}

/// 应用自身的信息。
enum AppInfo {
    static var version: String { (Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String) ?? "0.0.0" }
    static var build: String { (Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String) ?? "dev" }
    static var deviceModel: String {
        var sys = utsname()
        uname(&sys)
        return withUnsafePointer(to: &sys.machine) { $0.withMemoryRebound(to: CChar.self, capacity: 1) { String(cString: $0) } }
    }
    static var isPad: Bool { UIDevice.current.userInterfaceIdiom == .pad }
}
