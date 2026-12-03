import AppKit

// 临时占位：逐个替换成真实实现。




final class PreferencesWindowController { static func show(page: String) {} }
enum MindmapFallback { static func edit(_ p: JSON) -> JSON { p["data"] } }
enum WhiteboardFallback { static func edit(_ p: JSON) -> JSON { ["data": p["data"]] }; static func hit(_ p: JSON) -> JSON { [:] } }
enum MindmapEditor { static func open(data: JSON, editable: Bool, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {} }
enum WhiteboardEditor { static func open(data: JSON, title: String, editable: Bool, pageID: String, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {} }
enum WhiteboardGeometry {
    static func bounds(_ els: [JSON]) -> CGRect? { nil }
    static func drawPreview(_ els: [JSON], in r: NSRect, ctx: CGContext) {}
}

