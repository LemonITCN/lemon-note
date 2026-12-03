import AppKit

// Notion 式的轻量控件：侧栏行、悬停底色按钮、页面图标绘制、文字按钮、弹出层容器。尺寸颜色全部按 §14.3。

/// 悬停时浅色底的可点区域（侧栏条目、顶栏文字按钮）。
open class HoverButton: FlippedView {
    public var onClick: (() -> Void)?
    public var onRightClick: ((NSEvent) -> Void)?
    public var isActive = false { didSet { needsDisplay = true } }
    public var radius: CGFloat = 5
    public var hoverColor: NSColor = Palette.color("bg-hover")
    public var activeColor: NSColor = Palette.color("bg-active")
    var hovering = false { didSet { if oldValue != hovering { needsDisplay = true; hoverChanged() } } }
    private var pressed = false

    open func hoverChanged() {}

    open override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    open override func mouseEntered(with event: NSEvent) { hovering = true }
    open override func mouseExited(with event: NSEvent) { hovering = false }
    open override func mouseDown(with event: NSEvent) { pressed = true; needsDisplay = true }
    open override func mouseUp(with event: NSEvent) {
        pressed = false
        needsDisplay = true
        if bounds.contains(convert(event.locationInWindow, from: nil)) { onClick?() }
    }
    open override func rightMouseDown(with event: NSEvent) { onRightClick?(event) }
    open override func draw(_ dirtyRect: NSRect) {
        if isActive || pressed { activeColor.setFill(); NSBezierPath(roundedRect: bounds, xRadius: radius, yRadius: radius).fill() } else if hovering {
            hoverColor.setFill(); NSBezierPath(roundedRect: bounds, xRadius: radius, yRadius: radius).fill()
        }
    }
    open override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

/// 侧栏的一行：图标 + 文字（+ 右侧附加），行高 28，左右内边距 8，圆角 5。
public final class SidebarRow: HoverButton {
    public var icon: String { didSet { needsDisplay = true } }
    public var title: String { didSet { needsDisplay = true } }
    public var badge = 0 { didSet { needsDisplay = true } }
    public var iconColor: NSColor?
    public var titleColor: NSColor = Palette.color("text-2")
    public var trailing: [NSView] = [] { didSet { oldValue.forEach { $0.removeFromSuperview() }; trailing.forEach(addSubview); needsLayout = true } }
    public var showTrailingOnHover = false

    public init(icon: String, title: String, onClick: (() -> Void)? = nil) {
        self.icon = icon
        self.title = title
        super.init(frame: .zero)
        self.onClick = onClick
        setAccessibilityRole(.button)
        setAccessibilityLabel(title)
    }
    public required init?(coder: NSCoder) { fatalError() }

    public override var intrinsicContentSize: NSSize { NSSize(width: NSView.noIntrinsicMetric, height: Theme.rowHeight) }

    public override func hoverChanged() { if showTrailingOnHover { trailing.forEach { $0.isHidden = !hovering } } }

    public override func layout() {
        super.layout()
        var x = bounds.width - 4
        for v in trailing.reversed() {
            let s = v.fittingSize
            let w = max(s.width, 20)
            x -= w
            v.frame = NSRect(x: x, y: (bounds.height - min(bounds.height, max(20, s.height))) / 2, width: w, height: min(bounds.height, max(20, s.height)))
            x -= 2
        }
        if showTrailingOnHover { trailing.forEach { $0.isHidden = !hovering } }
    }

    public override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        let h = bounds.height
        let iconRect = NSRect(x: 8, y: (h - 18) / 2, width: 18, height: 18)
        if let ctx = NSGraphicsContext.current?.cgContext {
            PageIconView.drawIcon(icon, in: iconRect, color: iconColor ?? Palette.color("text-2"), ctx: ctx)
        }
        let f = Theme.font
        let col = isActive || hovering ? Palette.color("text") : titleColor
        let trailingW = trailing.filter { !$0.isHidden }.reduce(0) { $0 + max(20, $1.fittingSize.width) + 2 }
        let maxW = bounds.width - 34 - 8 - trailingW - (badge > 0 ? 28 : 0)
        let attrs: [NSAttributedString.Key: Any] = [.font: f, .foregroundColor: col, .paragraphStyle: truncating]
        let sz = (title as NSString).size(withAttributes: attrs)
        (title as NSString).draw(in: NSRect(x: 34, y: (h - sz.height) / 2, width: max(0, maxW), height: sz.height), withAttributes: attrs)
        if badge > 0 {
            let s = badge > 99 ? "99+" : String(badge)
            let ba: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 10.5, weight: .semibold), .foregroundColor: NSColor.white]
            let bs = (s as NSString).size(withAttributes: ba)
            let w = max(16, bs.width + 8)
            let r = NSRect(x: bounds.width - w - 8 - trailingW, y: (h - 16) / 2, width: w, height: 16)
            Palette.color("danger").setFill()
            NSBezierPath(roundedRect: r, xRadius: 8, yRadius: 8).fill()
            (s as NSString).draw(at: NSPoint(x: r.midX - bs.width / 2, y: r.midY - bs.height / 2), withAttributes: ba)
        }
    }
}

let truncating: NSParagraphStyle = {
    let p = NSMutableParagraphStyle()
    p.lineBreakMode = .byTruncatingTail
    return p
}()

/// 页面图标：emoji 字符、"lucide:<名>" / 图标名、"file:<路径>" 或空（按页面类型画默认图标）。
public final class PageIconView: NSView {
    public var icon: String = "" { didSet { needsDisplay = true } }
    public var kind: String = "page" { didSet { needsDisplay = true } }
    public var color: NSColor?

    public override var isFlipped: Bool { true }

    public override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let name = icon.isEmpty ? (kind == "database" ? "database" : (kind == "file" ? "file" : "page")) : icon
        PageIconView.drawIcon(name, in: bounds, color: color ?? Palette.color("text-2"), ctx: ctx)
    }

    /// 画页面图标：emoji 按字绘制，其余当图标名。
    static func drawIcon(_ icon: String, in rect: NSRect, color: NSColor, ctx: CGContext) {
        var name = icon
        var color = color
        if name.hasPrefix("lucide:") { name = String(name.dropFirst(7)) }
        if name.hasPrefix("icon:") {
            name = String(name.dropFirst(5))
            // 「icon:名/颜色」：带颜色的自绘图标
            if let slash = name.lastIndex(of: "/") {
                color = Palette.color("c-" + name[name.index(after: slash)...])
                name = String(name[..<slash])
            }
        }
        if isEmoji(name) {
            let f = NSFont.systemFont(ofSize: rect.height * 0.82)
            let a: [NSAttributedString.Key: Any] = [.font: f]
            let s = (name as NSString).size(withAttributes: a)
            NSGraphicsContext.saveGraphicsState()
            (name as NSString).draw(at: NSPoint(x: rect.midX - s.width / 2, y: rect.midY - s.height / 2), withAttributes: a)
            NSGraphicsContext.restoreGraphicsState()
            return
        }
        let lw: CGFloat = rect.width > 40 ? 1.2 : 1.6
        Icons.draw(Icons.has(name) ? name : "page", in: rect.insetBy(dx: rect.width * 0.04, dy: rect.height * 0.04), color: color, ctx: ctx, lineWidth: lw)
    }

    static func isEmoji(_ s: String) -> Bool {
        guard let f = s.unicodeScalars.first, !s.isEmpty, s.count <= 2 else { return false }
        return f.properties.isEmojiPresentation || (f.properties.isEmoji && f.value > 0x238C) || s.unicodeScalars.count > 1 && f.properties.isEmoji
    }
}

/// 纯文字的小按钮（顶栏「分享」、属性「添加」等）：悬停浅底。
public final class TextButton: HoverButton {
    public var title: String { didSet { invalidateIntrinsicContentSize(); needsDisplay = true } }
    public var icon: String?
    public var font: NSFont = Theme.font(13.5)
    public var color: NSColor = Palette.color("text-2")

    public init(_ title: String, icon: String? = nil, onClick: (() -> Void)? = nil) {
        self.title = title
        self.icon = icon
        super.init(frame: .zero)
        self.onClick = onClick
        radius = 4
        setAccessibilityRole(.button)
        setAccessibilityLabel(title)
    }
    public required init?(coder: NSCoder) { fatalError() }

    public override var intrinsicContentSize: NSSize {
        let w = (title as NSString).size(withAttributes: [.font: font]).width
        return NSSize(width: ceil(w) + 14 + (icon != nil ? 20 : 0), height: 28)
    }

    public override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        var x: CGFloat = 7
        if let icon, let ctx = NSGraphicsContext.current?.cgContext {
            Icons.draw(icon, in: NSRect(x: x, y: (bounds.height - 15) / 2, width: 15, height: 15), color: hovering ? Palette.color("text") : color, ctx: ctx)
            x += 20
        }
        let a: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: hovering ? Palette.color("text") : color]
        let s = (title as NSString).size(withAttributes: a)
        (title as NSString).draw(at: NSPoint(x: x, y: (bounds.height - s.height) / 2), withAttributes: a)
    }
}

/// 图标按钮（Notion 式，悬停浅底，图标 text-2 色）。
public final class GhostIconButton: HoverButton {
    public var icon: String { didSet { needsDisplay = true } }
    public var size: CGFloat
    public var tint: NSColor?
    public var isOn = false { didSet { needsDisplay = true } }

    public init(_ icon: String, size: CGFloat = 16, tooltip: String = "", onClick: (() -> Void)? = nil) {
        self.icon = icon
        self.size = size
        super.init(frame: NSRect(x: 0, y: 0, width: size + 12, height: size + 12))
        self.onClick = onClick
        radius = 5
        toolTip = tooltip.nilIfEmpty
        setAccessibilityRole(.button)
        setAccessibilityLabel(tooltip)
    }
    public required init?(coder: NSCoder) { fatalError() }

    public override var intrinsicContentSize: NSSize { NSSize(width: size + 12, height: size + 12) }

    public override func draw(_ dirtyRect: NSRect) {
        if isOn { Palette.color("bg-active").setFill(); NSBezierPath(roundedRect: bounds, xRadius: radius, yRadius: radius).fill() }
        super.draw(dirtyRect)
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let c = tint ?? (hovering || isOn ? Palette.color("text") : Palette.color("text-2"))
        Icons.draw(icon, in: NSRect(x: (bounds.width - size) / 2, y: (bounds.height - size) / 2, width: size, height: size), color: c, ctx: ctx)
    }
}

/// 弹出层（bg-elev、阴影、圆角 6）：用 NSPanel 显示任意内容视图，点外面或 Esc 关闭。
public final class PopupPanel: NSPanel {
    public var onClose: (() -> Void)?
    private var monitor: Any?
    private var resignObserver: Any?
    public let box = ColorView()

    public init(content: NSView, size: NSSize) {
        super.init(contentRect: NSRect(origin: .zero, size: size), styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        isFloatingPanel = true
        level = .popUpMenu
        backgroundColor = .clear
        isOpaque = false
        hasShadow = true
        isReleasedWhenClosed = false
        becomesKeyOnlyIfNeeded = false
        box.color = Palette.color("bg-elev")
        box.cornerRadius = 6
        box.borderColor = Palette.color("border")
        box.frame = NSRect(origin: .zero, size: size)
        box.autoresizingMask = [.width, .height]
        content.frame = box.bounds
        content.autoresizingMask = [.width, .height]
        box.addSubview(content)
        contentView = box
        ResourceCounter.shared.inc("popup")
    }

    deinit { ResourceCounter.shared.dec("popup") }

    public override var canBecomeKey: Bool { true }

    /// 在某个视图的某个矩形下方显示（屏幕边缘自动翻到上方）。
    public func show(below rect: NSRect, of view: NSView, makeKey: Bool = true) {
        guard let win = view.window else { return }
        let r = win.convertToScreen(view.convert(rect, to: nil))
        var origin = NSPoint(x: r.minX, y: r.minY - frame.height - 4)
        if let scr = win.screen?.visibleFrame {
            if origin.y < scr.minY { origin.y = r.maxY + 4 }
            origin.x = min(max(scr.minX + 4, origin.x), scr.maxX - frame.width - 4)
        }
        setFrameOrigin(origin)
        win.addChildWindow(self, ordered: .above)
        if makeKey { makeKeyAndOrderFront(nil) } else { orderFront(nil) }
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .keyDown]) { [weak self] e in
            guard let self else { return e }
            if e.type == .keyDown {
                if e.keyCode == 53 { self.dismiss(); return nil }
                return e
            }
            if e.window !== self { self.dismiss() }
            return e
        }
        resignObserver = NotificationCenter.default.addObserver(forName: NSWindow.didResignKeyNotification, object: win, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { if self?.isKeyWindow == false && makeKey == false { self?.dismiss() } }
        }
    }

    public func dismiss() {
        if let m = monitor { NSEvent.removeMonitor(m); monitor = nil }
        if let o = resignObserver { NotificationCenter.default.removeObserver(o); resignObserver = nil }
        parent?.removeChildWindow(self)
        orderOut(nil)
        let cb = onClose
        onClose = nil
        cb?()
    }
}

/// 简单的列表弹出菜单项（斜杠菜单、提及、命令面板共用的行）。
public struct PickItem {
    public var id: String
    public var title: String
    public var subtitle: String = ""
    public var icon: String = ""
    public var group: String = ""
    public var shortcut: String = ""
    public var payload: JSON = .null
    public init(id: String, title: String, subtitle: String = "", icon: String = "", group: String = "", shortcut: String = "", payload: JSON = .null) {
        self.id = id; self.title = title; self.subtitle = subtitle; self.icon = icon; self.group = group; self.shortcut = shortcut; self.payload = payload
    }
}

/// 可键盘选择的列表（自绘，行高 28，分组标题 24）。
public final class PickList: FlippedView {
    public var items: [PickItem] = [] { didSet { index = items.isEmpty ? -1 : 0; relayout() } }
    public var index = 0 { didSet { needsDisplay = true; scrollToIndex() } }
    public var onPick: ((PickItem) -> Void)?
    public var emptyText = ""
    public var rowH: CGFloat = 30
    private var rows: [(CGFloat, Int?, String)] = [] // y, 项下标（nil = 分组标题）, 标题

    public func relayout() {
        rows.removeAll()
        var y: CGFloat = 4
        var lastGroup = ""
        for (i, it) in items.enumerated() {
            if !it.group.isEmpty && it.group != lastGroup {
                rows.append((y, nil, it.group))
                y += 26
                lastGroup = it.group
            }
            rows.append((y, i, ""))
            y += rowH
        }
        let h = max(y + 4, items.isEmpty ? 40 : 0)
        setFrameSize(NSSize(width: superview?.bounds.width ?? frame.width, height: h))
        needsDisplay = true
    }

    public func move(_ d: Int) {
        guard !items.isEmpty else { return }
        index = (index + d + items.count) % items.count
    }

    public func pickCurrent() { if items.indices.contains(index) { onPick?(items[index]) } }

    private func scrollToIndex() {
        guard let r = rows.first(where: { $0.1 == index }) else { return }
        scrollToVisible(NSRect(x: 0, y: r.0 - 4, width: 10, height: rowH + 8))
    }

    public override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let r = rows.last(where: { $0.1 != nil && p.y >= $0.0 && p.y < $0.0 + rowH }), let i = r.1, i != index { index = i }
    }

    public override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .activeAlways, .inVisibleRect], owner: self))
    }

    public override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let r = rows.last(where: { $0.1 != nil && p.y >= $0.0 && p.y < $0.0 + rowH }), let i = r.1 { index = i; onPick?(items[i]) }
    }

    public override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if items.isEmpty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (emptyText as NSString).draw(at: NSPoint(x: 14, y: 12), withAttributes: a)
            return
        }
        for (y, i, g) in rows {
            if y > dirtyRect.maxY || y + rowH < dirtyRect.minY { continue }
            guard let i else {
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(11.5, .medium), .foregroundColor: Palette.color("text-3")]
                (g as NSString).draw(at: NSPoint(x: 14, y: y + 8), withAttributes: a)
                continue
            }
            let it = items[i]
            let r = NSRect(x: 4, y: y, width: bounds.width - 8, height: rowH)
            if i == index { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill() }
            var x: CGFloat = 12
            if !it.icon.isEmpty {
                let box = NSRect(x: x, y: y + (rowH - 22) / 2, width: 22, height: 22)
                if it.subtitle.isEmpty == false || it.group.isEmpty == false {
                    Palette.color("bg").setFill()
                    let bp = NSBezierPath(roundedRect: box, xRadius: 4, yRadius: 4)
                    bp.fill()
                    Palette.color("border").setStroke()
                    bp.lineWidth = 1
                    bp.stroke()
                }
                PageIconView.drawIcon(it.icon, in: box.insetBy(dx: 3, dy: 3), color: Palette.color("text-2"), ctx: ctx)
                x += 30
            }
            let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
            let sa: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3"), .paragraphStyle: truncating]
            let keyW: CGFloat = it.shortcut.isEmpty ? 0 : 70
            let ts = (it.title as NSString).size(withAttributes: ta)
            let titleW = min(ts.width + 2, bounds.width - x - 12 - keyW)
            (it.title as NSString).draw(in: NSRect(x: x, y: y + (rowH - ts.height) / 2, width: titleW, height: ts.height), withAttributes: ta)
            if !it.subtitle.isEmpty {
                let sx = x + titleW + 8
                (it.subtitle as NSString).draw(in: NSRect(x: sx, y: y + (rowH - ts.height) / 2 + 1, width: max(0, bounds.width - sx - 12 - keyW), height: ts.height), withAttributes: sa)
            }
            if !it.shortcut.isEmpty {
                let ks = (it.shortcut as NSString).size(withAttributes: sa)
                (it.shortcut as NSString).draw(at: NSPoint(x: bounds.width - ks.width - 14, y: y + (rowH - ks.height) / 2), withAttributes: sa)
            }
        }
    }
}

/// 一个带滚动的 PickList 外壳（弹出层里用）。
public final class PickListView: NSView {
    public let list = PickList()
    public let scroll = NSScrollView()
    public init() {
        super.init(frame: .zero)
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.documentView = list
        scroll.frame = bounds
        scroll.autoresizingMask = [.width, .height]
        addSubview(scroll)
    }
    public required init?(coder: NSCoder) { fatalError() }
    public override func layout() {
        super.layout()
        list.frame.size.width = scroll.contentSize.width
        list.relayout()
    }
}
