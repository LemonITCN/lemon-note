import Foundation

/// 绘制环境（§12.3）：生效的深浅色与强调色。每个 render.* 请求都把它显式写进参数（不依赖核心的 core.set_theme 全局状态），
/// 所以核心的结果缓存与界面的缓存键都天然按主题、强调色区分；深浅色或强调色变了，旧结果不会被拿来用。
public struct RenderEnv: Equatable, Sendable {
    public var dark: Bool
    public var accent: String

    public init(dark: Bool, accent: String) {
        self.dark = dark
        self.accent = accent
    }

    public var theme: String { dark ? "dark" : "light" }

    /// 把 theme / accent 写进参数（覆盖调用方可能带着的旧值）。
    public func stamp(_ params: JSON) -> JSON {
        var p = params.isObject ? params : JSON.object(JSONObject())
        p["theme"] = JSON(theme)
        if accent.isEmpty { p.remove("accent") } else { p["accent"] = JSON(accent) }
        return p
    }
}

/// 绘制结果缓存（Scene、位图等）：键 = 方法 + 已写入绘制环境的参数（键排序编码）；
/// 绘制环境变了（深浅色、强调色）整体清空，避免旧主题的结果继续占内存。
public final class RenderCache<Value>: @unchecked Sendable {
    private let lru: LRUCache<String, Value>
    public private(set) var env: RenderEnv?

    public init(limit: Int) { lru = LRUCache(limit: limit) }

    /// 给定环境下的请求参数与缓存键。
    public static func request(_ method: String, _ params: JSON, env: RenderEnv) -> (key: String, params: JSON) {
        let p = env.stamp(params)
        return (method + "|" + p.canonical(), p)
    }

    public func get(_ key: String) -> Value? { lru.get(key) }
    public func set(_ key: String, _ v: Value, cost: Int) { lru.set(key, v, cost: cost) }

    /// 设置当前绘制环境；和之前不同时清空并返回 true（调用方据此让可见的重内容重画）。
    @discardableResult
    public func setEnv(_ e: RenderEnv) -> Bool {
        if env == e { return false }
        let had = env != nil
        env = e
        if had { lru.removeAll(where: { _ in true }) }
        return had
    }

    public func removeAll() { lru.removeAll(where: { _ in true }) }
    public var count: Int { lru.count }
}
