import AppKit

/// 页面 / 标注框图标选择（同网页版 IconPicker.vue）：自绘图标 + 颜色，或输入任意字符（可以是 emoji，作为页面图标是用户内容）。
final class IconPicker: NSView, NSTextFieldDelegate {
    static let names = ["page", "database", "star", "bookmark", "info", "warning", "question", "success", "error", "calendar", "clock", "home", "user", "users", "folder", "file",
                        "image", "video", "audio", "code", "terminal", "server", "cloud", "globe", "link", "key", "lock", "shield", "chart", "flowchart", "mindmap", "whiteboard", "table",
                        "list-check", "tags", "pin", "mail", "phone", "comment", "sparkle", "logo", "palette", "formula", "math", "history", "inbox", "board", "gallery", "timeline", "graph",
                        "lightbulb"]
    private var color = ""
    private var query = ""
    private let search = NSTextField.input("", placeholder: tr("common.search"))
    private let custom = NSTextField.input("", placeholder: "Aa")
    private var grid: [(NSRect, String)] = []
    private var swatches: [(NSRect, String)] = []
    private var removeRect = NSRect.zero
    var removable = false
    var onPick: ((String?) -> Void)?
    private weak var panel: PopupPanel?
    private var hover: String?

    override var isFlipped: Bool { true }

    static func show(from view: NSView, rect: NSRect, removable: Bool, _ pick: @escaping (String?) -> Void) {
        let v = IconPicker(frame: NSRect(x: 0, y: 0, width: 352, height: 330))
        v.removable = removable
        let p = PopupPanel(content: v, size: v.frame.size)
        v.panel = p
        v.onPick = { [weak p] icon in p?.dismiss(); pick(icon) }
        p.show(below: rect, of: view)
        p.makeFirstResponder(v.search)
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        search.delegate = self
        search.frame = NSRect(x: 12, y: 12, width: removable ? 240 : 328, height: 26)
        addSubview(search)
        custom.frame = NSRect(x: 12, y: frame.height - 38, width: 120, height: 26)
        custom.target = self
        custom.action = #selector(applyCustom)
        addSubview(custom)
        let b = Button(title: tr("common.apply")) { [weak self] in self?.applyCustom() }
        b.frame = NSRect(x: 140, y: frame.height - 39, width: 80, height: 28)
        addSubview(b)
        updateTrackingAreas()
    }
    required init?(coder: NSCoder) { fatalError() }

    @objc private func applyCustom() {
        let s = custom.stringValue.trimmingCharacters(in: .whitespaces)
        guard !s.isEmpty else { return }
        onPick?(String(s.prefix(2)))
    }

    func controlTextDidChange(_ obj: Notification) { query = search.stringValue.lowercased(); needsDisplay = true }

    override func layout() {
        super.layout()
        search.frame.size.width = removable ? 250 : 328
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .activeAlways, .inVisibleRect], owner: self))
    }

    override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let h = grid.first { $0.0.contains(p) }?.1
        if h != hover { hover = h; needsDisplay = true }
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if removable {
            removeRect = NSRect(x: 270, y: 12, width: 70, height: 26)
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-2")]
            (tr("common.remove") as NSString).draw(at: NSPoint(x: removeRect.minX + 12, y: removeRect.minY + 5), withAttributes: a)
        }
        swatches = []
        var x: CGFloat = 12
        for c in [""] + Palette.colorNames {
            let r = NSRect(x: x, y: 48, width: 22, height: 22)
            swatches.append((r, c))
            if c == color { Palette.color("bg-active").setFill(); NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5).fill() }
            (c.isEmpty ? Palette.color("text-2") : Palette.color("c-" + c)).setFill()
            NSBezierPath(ovalIn: r.insetBy(dx: 6, dy: 6)).fill()
            x += 28
        }
        grid = []
        let shown = IconPicker.names.filter { query.isEmpty || $0.contains(query) }
        let cell: CGFloat = 32
        for (i, n) in shown.enumerated() {
            let r = NSRect(x: 12 + CGFloat(i % 10) * cell + 1, y: 80 + CGFloat(i / 10) * cell, width: cell - 2, height: cell - 2)
            grid.append((r, n))
            if hover == n { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5).fill() }
            Icons.draw(n, in: r.insetBy(dx: 6, dy: 6), color: color.isEmpty ? Palette.color("text-2") : Palette.color("c-" + color), ctx: ctx)
        }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if removable && removeRect.contains(p) { onPick?(""); return }
        if let s = swatches.first(where: { $0.0.contains(p) }) { color = s.1; needsDisplay = true; return }
        if let g = grid.first(where: { $0.0.contains(p) }) { onPick?("icon:" + g.1 + (color.isEmpty ? "" : "/" + color)) }
    }
}

extension PageIconView {
    /// 「icon:名/颜色」写法的颜色部分。
    static func iconColor(_ icon: String) -> NSColor? {
        guard icon.hasPrefix("icon:"), let slash = icon.lastIndex(of: "/") else { return nil }
        return Palette.color("c-" + icon[icon.index(after: slash)...])
    }
}
