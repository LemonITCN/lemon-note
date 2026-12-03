import AppKit

/// 一个标签组：标签栏 + 内容区。只有当前标签的内容视图存活（§13.8）。
final class TabGroupView: FlippedView {
    weak var workbench: Workbench?
    private(set) var tabs: [TabItem] = []
    private(set) var activeIndex = 0
    private(set) var content: (NSView & TabContent)?
    let tabBar = TabBarView()
    private let dropOverlay = DropOverlay()
    var wasActive = false

    var activeTab: TabItem? { tabs[safe: activeIndex] }
    var isFocused: Bool { workbench?.activeGroup === self }

    init() {
        super.init(frame: .zero)
        tabBar.group = self
        addSubview(tabBar)
        dropOverlay.isHidden = true
        addSubview(dropOverlay)
        registerForDraggedTypes([SidebarView.pageType, TabBarView.tabType])
        ResourceCounter.shared.inc("tab_group")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("tab_group") }

    override func layout() {
        super.layout()
        tabBar.frame = NSRect(x: 0, y: 0, width: bounds.width, height: Theme.tabBarHeight)
        content?.frame = NSRect(x: 0, y: Theme.tabBarHeight, width: bounds.width, height: max(0, bounds.height - Theme.tabBarHeight))
        dropOverlay.frame = bounds
    }

    func load(_ items: [TabItem], active: Int) {
        tabs = items
        activeIndex = min(max(0, active), max(0, items.count - 1))
        tabBar.needsDisplay = true
    }

    /// 布局恢复后显示当前标签。
    func showActive() { if !tabs.isEmpty { mountActive() } }

    func add(_ t: TabItem, select: Bool) {
        let at = min(tabs.count, activeIndex + 1)
        tabs.insert(t, at: tabs.isEmpty ? 0 : at)
        if select { self.select(tabs.isEmpty ? 0 : (tabs.count == 1 ? 0 : at)) }
        tabBar.needsDisplay = true
        workbench?.saveLayout()
    }

    func select(_ i: Int) {
        guard tabs.indices.contains(i) else { return }
        if content != nil && i == activeIndex && content?.tab === tabs[i] { workbench?.setActive(self); return }
        unmount()
        activeIndex = i
        mountActive()
        workbench?.setActive(self)
        workbench?.tabChanged()
        tabBar.needsDisplay = true
    }

    /// 在当前标签里前往另一个位置（记录后退历史）。
    func navigate(to item: TabItem) {
        guard let t = activeTab else { add(item, select: true); return }
        if t.kind == item.kind && t.target == item.target {
            if !item.state["block"].isNull { (content as? PageViewController)?.reveal(block: item.state["block"].str) }
            workbench?.setActive(self)
            return
        }
        content?.saveState()
        t.back.append(t.location.merging(state: t.state))
        t.forward.removeAll()
        replace(t, with: item)
    }

    private func replace(_ t: TabItem, with item: TabItem) {
        unmount()
        t.kind = item.kind
        t.target = item.target
        t.title = item.title
        t.icon = item.icon
        t.state = item.state
        t.focusTitle = item.focusTitle
        mountActive()
        workbench?.setActive(self)
        workbench?.tabChanged()
        tabBar.needsDisplay = true
        workbench?.saveLayout()
    }

    func goBack() {
        guard let t = activeTab, let prev = t.back.popLast() else { return }
        content?.saveState()
        t.forward.append(t.location.merging(state: t.state))
        let x = TabItem.from(prev)
        x.state = prev["state"]
        replace(t, with: x)
    }

    func goForward() {
        guard let t = activeTab, let next = t.forward.popLast() else { return }
        content?.saveState()
        t.back.append(t.location.merging(state: t.state))
        let x = TabItem.from(next)
        x.state = next["state"]
        replace(t, with: x)
    }

    func cycle(_ d: Int) { if !tabs.isEmpty { select((activeIndex + d + tabs.count) % tabs.count) } }

    func togglePin() {
        guard let t = activeTab else { return }
        t.pinned.toggle()
        // 固定的标签排在最前
        tabs.sort { $0.pinned && !$1.pinned }
        activeIndex = tabs.firstIndex { $0 === t } ?? 0
        tabBar.needsDisplay = true
        workbench?.saveLayout()
    }

    func remove(_ t: TabItem) {
        guard let i = tabs.firstIndex(where: { $0 === t }) else { return }
        let wasActive = i == activeIndex
        if wasActive { unmount() }
        tabs.remove(at: i)
        if i < activeIndex || activeIndex >= tabs.count { activeIndex = max(0, activeIndex - 1) }
        if wasActive && !tabs.isEmpty { mountActive(); workbench?.tabChanged() }
        tabBar.needsDisplay = true
    }

    func move(from: Int, to: Int) {
        guard tabs.indices.contains(from), from != to else { return }
        let t = tabs.remove(at: from)
        let dst = min(max(0, to), tabs.count)
        tabs.insert(t, at: dst)
        if activeIndex == from { activeIndex = dst } else if from < activeIndex && dst >= activeIndex { activeIndex -= 1 } else if from > activeIndex && dst <= activeIndex { activeIndex += 1 }
        tabBar.needsDisplay = true
        workbench?.saveLayout()
    }

    func removeAll() {
        unmount()
        tabs.removeAll()
        activeIndex = 0
        tabBar.needsDisplay = true
    }

    /// 外观变了：当前标签内容按新的字号 / 密度重建（保留滚动位置与选区，§14.7）
    func remount() {
        guard content != nil else { return }
        unmount()
        mountActive()
    }

    private func unmount() {
        guard let c = content else { return }
        c.saveState()
        c.teardown()
        c.removeFromSuperview()
        content = nil
    }

    private func mountActive() {
        guard let t = activeTab else { return }
        let c: NSView & TabContent
        switch t.kind {
        case "page": c = PageViewController(tab: t)
        case "graph": c = GraphTabView(tab: t)
        case "file": c = FilePreviewView(tab: t)
        default: c = WelcomeView(tab: t)
        }
        content = c
        addSubview(c, positioned: .below, relativeTo: dropOverlay)
        needsLayout = true
        layoutSubtreeIfNeeded()
    }

    /// 内容视图改了标题 / 图标（页面改名）。
    func tabUpdated() { tabBar.needsDisplay = true }

    override func mouseDown(with event: NSEvent) { workbench?.setActive(self); super.mouseDown(with: event) }

    // MARK: 拖放：边缘分屏、中间打开

    private func zone(_ p: NSPoint) -> DropZone {
        let r = bounds
        let ex = r.width * 0.22, ey = r.height * 0.22
        if p.x < ex { return .left }
        if p.x > r.width - ex { return .right }
        if p.y < Theme.tabBarHeight + ey { return p.y < Theme.tabBarHeight ? .center : .top }
        if p.y > r.height - ey { return .bottom }
        return .center
    }

    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation { draggingUpdated(sender) }
    override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation {
        guard payload(sender) != nil else { return [] }
        dropOverlay.zone = zone(convert(sender.draggingLocation, from: nil))
        dropOverlay.isHidden = false
        return .move
    }
    override func draggingExited(_ sender: NSDraggingInfo?) { dropOverlay.isHidden = true }
    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        dropOverlay.isHidden = true
        guard let p = payload(sender) else { return false }
        workbench?.drop(p, on: self, zone: zone(convert(sender.draggingLocation, from: nil)))
        return true
    }

    private func payload(_ s: NSDraggingInfo) -> String? {
        if let t = s.draggingPasteboard.string(forType: TabBarView.tabType) { return "tab:" + t }
        return s.draggingPasteboard.string(forType: SidebarView.pageType)
    }
}

/// 拖动时显示将要落下的区域（半透明强调色）。
final class DropOverlay: NSView {
    var zone: DropZone = .center { didSet { needsDisplay = true } }
    override var isFlipped: Bool { true }
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
    override func draw(_ dirtyRect: NSRect) {
        let b = bounds
        let top = Theme.tabBarHeight
        let r: NSRect
        switch zone {
        case .center: r = NSRect(x: 0, y: top, width: b.width, height: b.height - top)
        case .left: r = NSRect(x: 0, y: top, width: b.width / 2, height: b.height - top)
        case .right: r = NSRect(x: b.width / 2, y: top, width: b.width / 2, height: b.height - top)
        case .top: r = NSRect(x: 0, y: top, width: b.width, height: (b.height - top) / 2)
        case .bottom: r = NSRect(x: 0, y: top + (b.height - top) / 2, width: b.width, height: (b.height - top) / 2)
        }
        Palette.color("accent-soft").setFill()
        NSBezierPath(roundedRect: r.insetBy(dx: 4, dy: 4), xRadius: 6, yRadius: 6).fill()
    }
}

/// 标签栏（高 36）：标签（图标 + 标题，悬停显示关闭）、「+」新标签；拖动排序、拖出分屏、中键关闭、右键菜单。
final class TabBarView: FlippedView, NSDraggingSource {
    static let tabType = NSPasteboard.PasteboardType("cn.lemonit.lemonnote.tab")
    weak var group: TabGroupView?
    private var frames: [NSRect] = []
    private var hover: Int?
    private var hoverClose = false
    private var dragStart: NSPoint?
    private var dragIndex: Int?
    private var plusRect = NSRect.zero

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }

    private func computeFrames() {
        guard let g = group else { frames = []; return }
        let n = g.tabs.count
        // 左边给红绿灯留位置：侧栏收起且是最左边的组时
        let left: CGFloat = leftInset
        let avail = bounds.width - left - 40
        let pinnedW: CGFloat = 40
        let pinnedN = g.tabs.filter { $0.pinned }.count
        let w = n == pinnedN ? 0 : min(220, max(80, (avail - CGFloat(pinnedN) * pinnedW) / CGFloat(max(1, n - pinnedN))))
        var x = left
        frames = g.tabs.map { t in
            let tw = t.pinned ? pinnedW : w
            let r = NSRect(x: x, y: 6, width: tw, height: bounds.height - 6)
            x += tw + 1
            return r
        }
        plusRect = NSRect(x: x + 4, y: 8, width: 26, height: 24)
    }

    private var leftInset: CGFloat {
        guard let main = LemonNoteApp.delegate?.main, let g = group, let w = window else { return 8 }
        let origin = g.convert(NSPoint.zero, to: nil)
        _ = w
        // 组的左边贴着竖条且侧栏收起：避开红绿灯
        if main.shell.sidebarCollapsed && !main.shell.agentOpen && origin.x <= Theme.railWidth + 2 { return 30 }
        return 8
    }

    private func closeRect(_ r: NSRect) -> NSRect { NSRect(x: r.maxX - 24, y: r.midY - 9, width: 18, height: 18) }

    override func draw(_ dirtyRect: NSRect) {
        computeFrames()
        Palette.color("bg-soft").setFill()
        bounds.fill()
        Palette.color("border").setFill()
        NSRect(x: 0, y: bounds.height - 1, width: bounds.width, height: 1).fill()
        guard let g = group, let ctx = NSGraphicsContext.current?.cgContext else { return }
        for (i, t) in g.tabs.enumerated() {
            let r = frames[i]
            let active = i == g.activeIndex
            if active {
                let p = NSBezierPath(roundedRect: NSRect(x: r.minX, y: r.minY, width: r.width, height: r.height + 6), xRadius: 6, yRadius: 6)
                Palette.color("bg").setFill()
                p.fill()
                Palette.color("border").setStroke()
                p.lineWidth = 1
                p.stroke()
                Palette.color("bg").setFill()
                NSRect(x: r.minX + 0.5, y: bounds.height - 1, width: r.width - 1, height: 1).fill()
            } else if hover == i {
                Palette.color("bg-hover").setFill()
                NSBezierPath(roundedRect: r.insetBy(dx: 1, dy: 2), xRadius: 5, yRadius: 5).fill()
            } else if i + 1 != g.activeIndex && i < g.tabs.count - 1 {
                Palette.color("border").setFill()
                NSRect(x: r.maxX, y: r.minY + 8, width: 1, height: r.height - 16).fill()
            }
            let iconR = NSRect(x: r.minX + (t.pinned ? (r.width - 16) / 2 : 10), y: r.midY - 8, width: 16, height: 16)
            PageIconView.drawIcon(t.icon.isEmpty ? "page" : t.icon, in: iconR, color: Palette.color("text-2"), ctx: ctx)
            if t.pinned { continue }
            let showClose = hover == i || active
            let title = t.title.isEmpty ? tr("common.untitled") : t.title
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: active ? Palette.color("text") : Palette.color("text-2"), .paragraphStyle: truncating]
            let s = (title as NSString).size(withAttributes: a)
            (title as NSString).draw(in: NSRect(x: iconR.maxX + 6, y: r.midY - s.height / 2, width: r.width - 32 - (showClose ? 26 : 8), height: s.height), withAttributes: a)
            if showClose {
                let cr = closeRect(r)
                if hover == i && hoverClose { Palette.color("bg-active").setFill(); NSBezierPath(roundedRect: cr, xRadius: 4, yRadius: 4).fill() }
                Icons.draw("close", in: cr.insetBy(dx: 4, dy: 4), color: Palette.color("text-3"), ctx: ctx)
            }
        }
        if hover == -1 { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: plusRect, xRadius: 5, yRadius: 5).fill() }
        Icons.draw("plus", in: plusRect.insetBy(dx: 6, dy: 5), color: Palette.color("text-3"), ctx: ctx)
    }

    private func index(at p: NSPoint) -> Int? { frames.firstIndex { $0.contains(p) } }

    override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let i = index(at: p) ?? (plusRect.contains(p) ? -1 : nil)
        let c = i.map { $0 >= 0 && closeRect(frames[$0]).contains(p) } ?? false
        if i != hover || c != hoverClose { hover = i; hoverClose = c; needsDisplay = true }
    }
    override func mouseExited(with event: NSEvent) { hover = nil; needsDisplay = true }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if event.clickCount == 2 && index(at: p) == nil && !plusRect.contains(p) {
            window?.performZoom(nil)
            return
        }
        if plusRect.contains(p) { group?.workbench?.setActive(group!); group?.workbench?.newTab(); return }
        guard let i = index(at: p), let g = group else {
            window?.performDrag(with: event)
            return
        }
        if closeRect(frames[i]).contains(p) && !g.tabs[i].pinned { g.workbench?.close(g.tabs[i], in: g); return }
        g.select(i)
        dragStart = p
        dragIndex = i
    }

    override func otherMouseDown(with event: NSEvent) {
        // 中键关闭
        let p = convert(event.locationInWindow, from: nil)
        if event.buttonNumber == 2, let i = index(at: p), let g = group { g.workbench?.close(g.tabs[i], in: g) }
    }

    override func mouseDragged(with event: NSEvent) {
        guard let s = dragStart, let i = dragIndex, let g = group else { return }
        let p = convert(event.locationInWindow, from: nil)
        if abs(p.y - s.y) > 14 {
            // 拖出标签栏：交给系统拖放（可落到别的组或边缘分屏）
            dragStart = nil
            let item = NSPasteboardItem()
            item.setString(g.tabs[i].id, forType: TabBarView.tabType)
            let di = NSDraggingItem(pasteboardWriter: item)
            let img = NSImage(size: frames[i].size, flipped: true) { r in
                Palette.color("bg-elev").setFill(); NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill()
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text")]
                (g.tabs[i].title as NSString).draw(at: NSPoint(x: 12, y: 8), withAttributes: a)
                return true
            }
            di.setDraggingFrame(frames[i], contents: img)
            beginDraggingSession(with: [di], event: event, source: self)
            return
        }
        // 标签栏内左右拖动排序
        if let j = index(at: NSPoint(x: p.x, y: frames[i].midY)), j != i {
            g.move(from: i, to: j)
            dragIndex = j
        }
    }

    override func mouseUp(with event: NSEvent) { dragStart = nil; dragIndex = nil }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation { context == .withinApplication ? .move : [] }

    override func menu(for event: NSEvent) -> NSMenu? {
        guard let g = group, let i = index(at: convert(event.locationInWindow, from: nil)) else { return nil }
        let t = g.tabs[i]
        let m = NSMenu(items: [])
        m.addItem(menuItem(tr("mac.tab.close")) { g.workbench?.close(t, in: g) })
        m.addItem(menuItem(tr("mac.tab.closeOthers")) { for x in g.tabs where x !== t && !x.pinned { g.workbench?.close(x, in: g) } })
        m.addItem(menuItem(t.pinned ? tr("mac.tab.unpin") : tr("mac.tab.pin"), icon: "pin") { g.select(i); g.togglePin() })
        m.addItem(.separator())
        m.addItem(menuItem(tr("mac.cmd.split_right"), icon: "columns") { g.select(i); g.workbench?.split(.horizontal) })
        m.addItem(menuItem(tr("mac.cmd.split_down")) { g.select(i); g.workbench?.split(.vertical) })
        return m
    }
}

extension JSON {
    func merging(state: JSON) -> JSON { var j = self; j["state"] = state; return j }
}
