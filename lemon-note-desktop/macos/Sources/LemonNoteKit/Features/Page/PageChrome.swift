import AppKit

/// 页面顶栏（高 44，同网页版 PageView 顶栏）：后退前进 · 面包屑 · 锁定 · 保存状态 · 最后编辑 · 协作者头像 · 分享 · 评论 · 书签 · 历史 · 更多。
final class PageTopBar: ColorView {
    weak var page: PageViewController?
    private var crumbs: [(NSRect, String)] = []
    private let back = GhostIconButton("chevron-left", size: 16, tooltip: tr("mac.cmd.go_back"))
    private let forward = GhostIconButton("chevron-right", size: 16, tooltip: tr("mac.cmd.go_forward"))
    private let share = TextButton(tr("page.share"))
    private let comment = GhostIconButton("comment", size: 16, tooltip: tr("comments.title"))
    private let star = GhostIconButton("star", size: 16, tooltip: tr("page.favorite"))
    private let history = GhostIconButton("history", size: 16, tooltip: tr("page.history"))
    private let more = GhostIconButton("more", size: 16, tooltip: tr("common.more"))
    private var avatars: [JSON] = []
    private var hoverCrumb: String?
    private var rightEdge: CGFloat = 0

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg")
        back.onClick = { [weak self] in (self?.superview?.superview as? TabGroupView)?.goBack() }
        forward.onClick = { [weak self] in (self?.superview?.superview as? TabGroupView)?.goForward() }
        share.onClick = { [weak self] in self?.page?.showShare() }
        comment.onClick = { LemonNoteApp.delegate?.main?.toggleRightPanel(tab: "comments") }
        star.onClick = { [weak self] in self?.page?.toggleBookmark() }
        history.onClick = { [weak self] in self?.page?.showHistory() }
        more.onClick = { [weak self] in
            guard let self, let m = self.page?.moreMenu() else { return }
            m.popUp(positioning: nil, at: NSPoint(x: self.more.frame.minX, y: self.more.frame.maxY + 2), in: self)
        }
        for v in [back, forward, share, comment, star, history, more] as [NSView] { addSubview(v) }
    }
    required init?(coder: NSCoder) { fatalError() }

    func update() {
        guard let p = page else { return }
        let fav = Workspaces.shared.session?.isFavorite(p.pageID) ?? false
        star.icon = fav ? "star-filled" : "star"
        star.tint = fav ? Palette.color("c-yellow") : nil
        star.toolTip = fav ? tr("page.unfavorite") : tr("page.favorite")
        let isServer = Workspaces.shared.active?.isVault == false
        share.isHidden = !isServer
        needsLayout = true
        needsDisplay = true
    }

    func setCollaborators(_ list: [JSON]) {
        var seen = Set<String>()
        avatars = list.filter { seen.insert($0["name"].str).inserted }
        needsLayout = true
        needsDisplay = true
    }

    override func layout() {
        super.layout()
        let h = bounds.height
        back.frame = NSRect(x: 10, y: (h - 28) / 2, width: 28, height: 28)
        forward.frame = NSRect(x: 40, y: (h - 28) / 2, width: 28, height: 28)
        var x = bounds.width - 10
        for v in [more, history, star, comment] {
            x -= 28
            v.frame = NSRect(x: x, y: (h - 28) / 2, width: 28, height: 28)
            x -= 2
        }
        if !share.isHidden {
            let w = share.intrinsicContentSize.width
            x -= w
            share.frame = NSRect(x: x, y: (h - 28) / 2, width: w, height: 28)
            x -= 6
        }
        rightEdge = x - CGFloat(min(avatars.count, 5)) * 22
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        guard let p = page, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let h = bounds.height
        var x: CGFloat = 76
        crumbs = []
        var items: [(String, String, String)] = p.data["breadcrumbs"].arrayValue.map { ($0["id"].str, $0["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), $0["icon"].string ?? ($0["kind"].str == "database" ? "database" : "")) }
        items.append((p.pageID, p.titleText.isEmpty ? tr("common.untitled") : p.titleText, p.data["page"]["icon"].str))
        // 右侧：保存状态、最后编辑、协作者头像
        var right = rightEdge
        let ra: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text-3")]
        for (i, a) in avatars.prefix(5).enumerated() {
            let r = NSRect(x: rightEdge + CGFloat(i) * 22 + 2, y: (h - 24) / 2, width: 24, height: 24)
            (NSColor(css: a["color"].str) ?? Palette.color("c-blue")).setFill()
            NSBezierPath(ovalIn: r).fill()
            Palette.color("bg").setStroke()
            let ring = NSBezierPath(ovalIn: r); ring.lineWidth = 2; ring.stroke()
            let ch = String(a["name"].str.prefix(1)).uppercased()
            let ia: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 11, weight: .semibold), .foregroundColor: NSColor.white]
            let s = (ch as NSString).size(withAttributes: ia)
            (ch as NSString).draw(at: NSPoint(x: r.midX - s.width / 2, y: r.midY - s.height / 2), withAttributes: ia)
        }
        let status = p.saveLabel.isEmpty ? (tr("page.lastEdited") + " " + Fmt.relative(p.data["page"]["updated_at"].double ?? 0)) : p.saveLabel
        let ss = (status as NSString).size(withAttributes: ra)
        if right - ss.width - 12 > 260 {
            right -= ss.width + 12
            (status as NSString).draw(at: NSPoint(x: right, y: (h - ss.height) / 2), withAttributes: ra)
        }
        let maxX = right - 8
        // 放不下时折叠中间的层级（同 Notion：第一层 … 最后两层）
        let ca: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5)]
        func width(_ t: String) -> CGFloat { min(180, (t as NSString).size(withAttributes: ca).width) + 26 + 12 }
        while items.count > 3 && 76 + items.reduce(0, { $0 + width($1.1) }) > maxX {
            if items[1].0 == "…" { items.remove(at: 2) } else { items[1] = ("…", "…", "more") }
        }
        // 还放不下（窄分屏）：从前面去掉，至少保留「…」与当前页面；当前页面标题按剩余宽度截断
        while items.count > 2 && 76 + items.reduce(0, { $0 + width($1.1) }) > maxX {
            items.remove(at: 0)
            if items[0].0 != "…" { items.insert(("…", "…", "more"), at: 0); items.remove(at: 1) }
        }
        for (i, (id, title, icon)) in items.enumerated() {
            let last = i == items.count - 1
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: last ? Palette.color("text") : Palette.color("text-2"), .paragraphStyle: truncating]
            var tw = min(180, (title as NSString).size(withAttributes: a).width)
            if last { tw = max(30, min(tw, maxX - x - 26)) }
            let w = tw + 26
            if x + w > maxX { break }
            let r = NSRect(x: x, y: (h - 26) / 2, width: w, height: 26)
            if hoverCrumb == id && !last { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill() }
            if id == "…" {
                (title as NSString).draw(in: NSRect(x: x + 6, y: (h - 17) / 2, width: tw, height: 18), withAttributes: a)
            } else {
                PageIconView.drawIcon(icon.isEmpty ? "page" : icon, in: NSRect(x: x + 5, y: h / 2 - 8, width: 16, height: 16), color: Palette.color("text-2"), ctx: ctx)
                (title as NSString).draw(in: NSRect(x: x + 24, y: (h - 17) / 2, width: tw, height: 18), withAttributes: a)
            }
            crumbs.append((r, id))
            x += w
            if !last {
                let sa: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text-3")]
                ("/" as NSString).draw(at: NSPoint(x: x + 2, y: (h - 17) / 2), withAttributes: sa)
                x += 12
            }
        }
        if p.flags["locked"].boolValue, x + 20 < maxX { Icons.draw("lock", in: NSRect(x: x + 4, y: h / 2 - 7, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx) }
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let h = crumbs.first { $0.0.contains(p) }?.1
        if h != hoverCrumb { hoverCrumb = h; needsDisplay = true }
    }
    override func mouseExited(with event: NSEvent) { hoverCrumb = nil; needsDisplay = true }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let c = crumbs.first(where: { $0.0.contains(p) }), c.1 == "…", let pg = page {
            // 折叠的中间层级：弹菜单
            let mid = pg.data["breadcrumbs"].arrayValue
            NSMenu(items: mid.map { b in menuItem(b["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), icon: "page") { LemonNoteApp.delegate?.main?.workbench.openPage(b["id"].str) } })
                .popUp(positioning: nil, at: NSPoint(x: c.0.minX, y: c.0.maxY), in: self)
            return
        }
        if let c = crumbs.first(where: { $0.0.contains(p) }), c.1 != page?.pageID {
            LemonNoteApp.delegate?.main?.workbench.openPage(c.1, newTab: event.modifierFlags.contains(.command))
            return
        }
        if event.clickCount == 2 { window?.performZoom(nil) } else { window?.performDrag(with: event) }
    }
}

/// 页面头：封面、图标、「添加图标 / 封面 / 属性」、标题、页面属性（§13.1）或数据库行属性。
final class PageHeaderView: FlippedView, NSTextViewDelegate {
    weak var page: PageViewController?
    var contentX: CGFloat = 96
    var contentWidth: CGFloat = 708
    var editable = true { didSet { titleView.isEditable = editable } }
    private var cover = ""
    private var icon = ""
    private var coverImage: NSImage?
    private let titleView = TitleTextView()
    private let iconView = PageIconView()
    private var actions: [TextButton] = []
    private var coverButtons: [TextButton] = []
    private var props: PagePropsView?
    private var rowProps: RowPropsView?
    private var hovering = false { didSet { updateHover() } }
    private var coverHeight: CGFloat { cover.isEmpty ? 0 : 260 }

    var title: String {
        get { titleView.string }
        set { if titleView.string != newValue { titleView.string = newValue; page?.headerChanged() } }
    }
    var isEditingTitle: Bool { window?.firstResponder === titleView }

    static let gradients: [[String]] = [["#f6d365", "#fda085"], ["#a1c4fd", "#c2e9fb"], ["#d4fc79", "#96e6a1"], ["#e0c3fc", "#8ec5fc"], ["#fbc2eb", "#a6c1ee"],
                                        ["#434343", "#000000"], ["#89f7fe", "#66a6ff"], ["#fdfbfb", "#ebedee"]]

    override init(frame: NSRect) {
        super.init(frame: frame)
        titleView.delegate = self
        titleView.font = Theme.contentFont(Theme.pageTitleSize, weight: .bold)
        titleView.textColor = Palette.color("text")
        titleView.drawsBackground = false
        titleView.isRichText = false
        titleView.allowsUndo = true
        titleView.textContainerInset = NSSize(width: 0, height: 4)
        titleView.textContainer?.lineFragmentPadding = 2
        titleView.isVerticallyResizable = false
        titleView.focusRingType = .none
        titleView.placeholder = tr("page.untitled")
        titleView.onReturn = { [weak self] in self?.page?.titleReturn() }
        titleView.onDown = { [weak self] in self?.page?.titleReturn() }
        addSubview(titleView)
        addSubview(iconView)
        for (k, icon) in [("icon", "sparkle"), ("cover", "image"), ("prop", "list")] {
            let b = TextButton(tr(k == "icon" ? "page.addIcon" : (k == "cover" ? "page.addCover" : "mac.page.addProperty")), icon: icon)
            b.font = Theme.font(13)
            b.color = Palette.color("text-3")
            b.onClick = { [weak self, weak b] in if let b { self?.action(k, from: b) } }
            b.isHidden = true
            addSubview(b)
            actions.append(b)
        }
        for (k, l) in [("change", "page.changeCover"), ("remove", "page.removeCover")] {
            let b = TextButton(tr(l))
            b.font = Theme.font(12)
            b.hoverColor = Palette.color("bg-elev")
            b.onClick = { [weak self, weak b] in if let b { self?.coverAction(k, from: b) } }
            b.isHidden = true
            addSubview(b)
            coverButtons.append(b)
        }
    }
    required init?(coder: NSCoder) { fatalError() }

    func teardown() { coverImage = nil; rowProps?.teardown() }

    func configure(_ d: JSON) {
        let p = d["page"]
        if !isEditingTitle { titleView.string = p["title"].str }
        icon = p["icon"].str
        iconView.icon = icon
        iconView.kind = p["kind"].str
        iconView.isHidden = icon.isEmpty
        if p["cover"].str != cover { cover = p["cover"].str; loadCover() }
        let isRow = !p["database_id"].isNull && !p["database_id"].str.isEmpty
        if isRow {
            props?.removeFromSuperview(); props = nil
            if rowProps == nil {
                let r = RowPropsView(databaseID: p["database_id"].str, rowID: p["id"].str, editable: page?.canEdit ?? false)
                r.onHeightChange = { [weak self] in self?.page?.headerChanged() }
                addSubview(r)
                rowProps = r
            }
        } else if p["kind"].str != "database" {
            let pp = d["props"]
            if props == nil && pp.isObject && !pp.keys.isEmpty || props != nil {
                if props == nil { let v = PagePropsView(); v.onChange = { [weak self] j in self?.page?.patch(["props": j]) }; v.onHeightChange = { [weak self] in self?.page?.headerChanged() }; addSubview(v); props = v }
                props?.configure(pp, editable: page?.canEdit ?? false)
            }
        }
        titleView.font = Theme.contentFont(Theme.pageTitleSize, weight: .bold, family: d["flags"]["font"].string ?? "default")
        updateHover()
        needsLayout = true
        needsDisplay = true
    }

    func focusTitle() {
        window?.makeFirstResponder(titleView)
        titleView.setSelectedRange(NSRange(location: (titleView.string as NSString).length, length: 0))
    }

    private func loadCover() {
        coverImage = nil
        guard !cover.isEmpty, !cover.hasPrefix("gradient:") else { needsDisplay = true; return }
        let src = cover
        Task { [weak self] in
            var path: String?
            if let id = API.fileID(src) { path = try? await API.download(id) } else if let u = URL(string: src), u.scheme?.hasPrefix("http") == true { path = await RemoteFiles.fetch(u) }
            guard let self, let path, self.cover == src, let cg = BitmapCache.decode(path: path, maxPixel: 2400) else { return }
            self.coverImage = NSImage(cgImage: cg, size: NSSize(width: cg.width, height: cg.height))
            self.needsDisplay = true
        }
    }

    // MARK: 布局

    private var titleTop: CGFloat { cover.isEmpty ? Theme.pageTitleTop : coverHeight + Theme.pageTitleTopWithCover }

    func measure(width: CGFloat) -> CGFloat {
        var y = titleTop
        if !icon.isEmpty { y += cover.isEmpty ? Theme.pageIconSize + 8 : Theme.pageIconSize / 2 + 8 }
        y += 28 // 悬停动作行
        let th = titleHeight(contentWidth)
        y += th + 8
        if let p = props { y += p.height(forWidth: contentWidth) + 8 }
        if let r = rowProps { y += r.height(forWidth: contentWidth) + 12 }
        return ceil(y + 4)
    }

    private func titleHeight(_ w: CGFloat) -> CGFloat {
        guard let lm = titleView.layoutManager, let tc = titleView.textContainer else { return 52 }
        tc.containerSize = NSSize(width: w, height: .greatestFiniteMagnitude)
        lm.ensureLayout(for: tc)
        return max(52, ceil(lm.usedRect(for: tc).height) + 8)
    }

    override func layout() {
        super.layout()
        var y = titleTop
        if !icon.isEmpty {
            let iy = cover.isEmpty ? y : coverHeight - Theme.pageIconSize / 2
            iconView.frame = NSRect(x: contentX - 4, y: iy, width: Theme.pageIconSize, height: Theme.pageIconSize)
            y = iy + Theme.pageIconSize + 8
        }
        var ax = contentX - 6
        for b in actions where !b.isHidden {
            let w = b.intrinsicContentSize.width
            b.frame = NSRect(x: ax, y: y, width: w, height: 26)
            ax += w + 4
        }
        y += 28
        let th = titleHeight(contentWidth)
        titleView.frame = NSRect(x: contentX, y: y, width: contentWidth, height: th)
        y += th + 8
        if let p = props { let h = p.height(forWidth: contentWidth); p.frame = NSRect(x: contentX, y: y, width: contentWidth, height: h); y += h + 8 }
        if let r = rowProps { let h = r.height(forWidth: contentWidth); r.frame = NSRect(x: contentX, y: y, width: contentWidth, height: h) }
        var cx = bounds.width - 16
        for b in coverButtons.reversed() {
            let w = b.intrinsicContentSize.width
            cx -= w
            b.frame = NSRect(x: cx, y: coverHeight - 38, width: w, height: 26)
            cx -= 6
        }
    }

    override func draw(_ dirtyRect: NSRect) {
        guard !cover.isEmpty else { return }
        let r = NSRect(x: 0, y: 0, width: bounds.width, height: coverHeight)
        if cover.hasPrefix("gradient:") {
            let i = max(0, (Int(cover.dropFirst(9)) ?? 1) - 1) % Self.gradients.count
            let g = NSGradient(colors: Self.gradients[i].compactMap { NSColor(hex: $0) })
            g?.draw(in: r, angle: -30)
        } else if let im = coverImage {
            // 按比例铺满（居中裁剪）
            let s = max(r.width / im.size.width, r.height / im.size.height)
            let w = im.size.width * s, h = im.size.height * s
            NSGraphicsContext.saveGraphicsState()
            NSBezierPath(rect: r).addClip()
            im.draw(in: NSRect(x: r.midX - w / 2, y: r.midY - h / 2, width: w, height: h), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
            NSGraphicsContext.restoreGraphicsState()
        } else {
            Palette.color("bg-sunken").setFill(); r.fill()
        }
    }

    // MARK: 悬停与动作

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    private func updateHover() {
        let canEdit = page?.canEdit ?? false
        actions[0].isHidden = !(canEdit && hovering && icon.isEmpty)
        actions[1].isHidden = !(canEdit && hovering && cover.isEmpty)
        actions[2].isHidden = !(canEdit && hovering && props == nil && rowProps == nil && page?.isDatabase == false)
        coverButtons.forEach { $0.isHidden = !(canEdit && hovering && !cover.isEmpty) }
        needsLayout = true
    }

    private func action(_ k: String, from v: NSView) {
        switch k {
        case "icon": pickIcon(from: v)
        case "cover": page?.patch(["cover": JSON("gradient:\(Int.random(in: 1...Self.gradients.count))")])
        default:
            let pv = PagePropsView()
            pv.onChange = { [weak self] j in self?.page?.patch(["props": j]) }
            pv.onHeightChange = { [weak self] in self?.page?.headerChanged() }
            addSubview(pv)
            props = pv
            pv.configure([:], editable: true)
            pv.addProperty()
            page?.headerChanged()
        }
    }

    private func pickIcon(from v: NSView) {
        IconPicker.show(from: v, rect: v.bounds, removable: !icon.isEmpty) { [weak self] pick in
            guard let pick else { return }
            self?.page?.patch(["icon": JSON(pick)])
        }
    }

    private func coverAction(_ k: String, from v: NSView) {
        if k == "remove" { page?.patch(["cover": ""]); return }
        var items: [NSMenuItem] = []
        for i in 1...Self.gradients.count { items.append(menuItem("\(tr("page.changeCover")) \(i)", icon: "palette") { [weak self] in self?.page?.patch(["cover": JSON("gradient:\(i)")]) }) }
        items.append(.separator())
        items.append(menuItem(tr("editor.image"), icon: "upload") { [weak self] in
            let p = NSOpenPanel()
            p.allow(extensions: ["png", "jpg", "jpeg", "gif", "webp", "heic"])
            guard p.runModal() == .OK, let u = p.url else { return }
            Task {
                do { let f = try await API.upload(u.path, page: self?.page?.pageID ?? ""); self?.page?.patch(["cover": JSON("lemon://file/" + f["id"].str)]) } catch { Toast.error(error) }
            }
        })
        NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: 0, y: v.bounds.height), in: v)
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if !icon.isEmpty, iconView.frame.contains(p), page?.canEdit == true { pickIcon(from: iconView); return }
        super.mouseDown(with: event)
    }

    func textDidChange(_ notification: Notification) {
        page?.titleChanged(titleView.string)
        page?.headerChanged()
    }
}

/// 页面标题：回车 / 下方向键进入正文；输入法照常；不允许换行。
final class TitleTextView: NSTextView {
    var placeholder = ""
    var onReturn: (() -> Void)?
    var onDown: (() -> Void)?

    override func insertNewline(_ sender: Any?) { if hasMarkedText() { super.insertNewline(sender) } else { onReturn?() } }
    override func insertLineBreak(_ sender: Any?) { onReturn?() }
    override func moveDown(_ sender: Any?) {
        if selectedRange().location >= (string as NSString).length { onDown?() } else { super.moveDown(sender) }
    }
    override func paste(_ sender: Any?) {
        if let s = NSPasteboard.general.string(forType: .string) { insertText(s.replacingOccurrences(of: "\n", with: " "), replacementRange: selectedRange()) }
    }
    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        if string.isEmpty && !hasMarkedText() {
            let a: [NSAttributedString.Key: Any] = [.font: font ?? Theme.font(40, .bold), .foregroundColor: Palette.color("text-3").withAlphaComponent(0.6)]
            (placeholder as NSString).draw(at: NSPoint(x: textContainerOrigin.x + 2, y: textContainerOrigin.y), withAttributes: a)
        }
    }
    override func becomeFirstResponder() -> Bool { needsDisplay = true; return super.becomeFirstResponder() }
}

/// 页面属性（§13.1）：键、类型（text / list / number / checkbox / date / datetime / tags / aliases）、值；可增删改、改类型。
final class PagePropsView: FlippedView, NSTextFieldDelegate {
    private var items: [(String, JSON)] = []
    private var editable = false
    private var rows: [NSView] = []
    var onChange: ((JSON) -> Void)?
    var onHeightChange: (() -> Void)?
    static let types = ["text", "list", "number", "checkbox", "date", "datetime", "tags", "aliases"]

    func configure(_ j: JSON, editable: Bool) {
        self.editable = editable
        items = (j.object?.pairs ?? []).map { ($0.0, $0.1.isObject ? $0.1 : ["type": "text", "value": $0.1]) }
        rebuild()
    }

    private func rebuild() {
        rows.forEach { $0.removeFromSuperview() }
        rows = []
        for (i, (k, v)) in items.enumerated() {
            let row = FlippedView()
            let typeIcon: String
            switch v["type"].str {
            case "number": typeIcon = "number"
            case "checkbox": typeIcon = "checkbox"
            case "date", "datetime": typeIcon = "calendar"
            case "tags": typeIcon = "tags"
            case "aliases", "list": typeIcon = "list"
            default: typeIcon = "text"
            }
            let name = TextButton(k, icon: typeIcon)
            name.font = Theme.font(13.5)
            name.color = Palette.color("text-2")
            name.frame = NSRect(x: 0, y: 2, width: 160, height: 28)
            name.onClick = { [weak self, weak name] in if let name { self?.propMenu(i, from: name) } }
            row.addSubview(name)
            let value: NSView
            if v["type"].str == "checkbox" {
                let cb = NSButton(checkboxWithTitle: "", target: nil, action: nil)
                cb.state = v["value"].boolValue ? .on : .off
                cb.isEnabled = editable
                let t = ClosureTarget { [weak self, weak cb] in self?.setValue(i, JSON(cb?.state == .on)) }
                objc_setAssociatedObject(cb, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
                cb.target = t
                cb.action = #selector(ClosureTarget.fire(_:))
                value = cb
            } else {
                let text: String
                if v["value"].isArray { text = v["value"].arrayValue.map { $0.str }.joined(separator: ", ") } else { text = v["value"].str }
                let f = NSTextField(string: text)
                f.isBordered = false
                f.drawsBackground = false
                f.font = Theme.font(14)
                f.textColor = ["tags", "aliases", "list"].contains(v["type"].str) ? Palette.color("accent") : Palette.color("text")
                f.placeholderString = tr("db.empty")
                f.isEditable = editable
                f.focusRingType = .none
                f.tag = i
                f.delegate = self
                f.target = self
                f.action = #selector(fieldDone(_:))
                value = f
            }
            value.frame = NSRect(x: 168, y: 6, width: 400, height: 22)
            row.addSubview(value)
            addSubview(row)
            rows.append(row)
        }
        if editable {
            let add = TextButton(tr("mac.page.addProperty"), icon: "plus")
            add.font = Theme.font(13)
            add.color = Palette.color("text-3")
            add.onClick = { [weak self] in self?.addProperty() }
            addSubview(add)
            rows.append(add)
        }
        needsLayout = true
        onHeightChange?()
    }

    @objc private func fieldDone(_ f: NSTextField) { commitField(f) }
    func controlTextDidEndEditing(_ obj: Notification) { if let f = obj.object as? NSTextField { commitField(f) } }

    private func commitField(_ f: NSTextField) {
        let i = f.tag
        guard items.indices.contains(i) else { return }
        let t = items[i].1["type"].str
        var v: JSON = JSON(f.stringValue)
        if ["tags", "aliases", "list"].contains(t) { v = JSON(f.stringValue.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }) }
        if t == "number" { v = Double(f.stringValue).map { JSON($0) } ?? .null }
        if items[i].1["value"] != v { setValue(i, v) }
    }

    private func setValue(_ i: Int, _ v: JSON) {
        items[i].1["value"] = v
        save()
    }

    private func save() {
        var o = JSONObject()
        for (k, v) in items { o[k] = v }
        onChange?(.object(o))
    }

    func addProperty() {
        Task {
            guard let name = await Dialogs.prompt(tr("mac.page.addProperty"), placeholder: tr("common.name"), in: window), !name.isEmpty, !items.contains(where: { $0.0 == name }) else { return }
            items.append((name, ["type": JSON(name == "tags" ? "tags" : (name == "aliases" ? "aliases" : "text")), "value": .null]))
            rebuild()
            save()
        }
    }

    private func propMenu(_ i: Int, from v: NSView) {
        guard editable else { return }
        var types: [NSMenuItem] = []
        for t in Self.types {
            types.append(menuItem(tr("mac.prop." + t), checked: items[i].1["type"].str == t) { [weak self] in
                guard let self else { return }
                self.items[i].1["type"] = JSON(t)
                self.rebuild()
                self.save()
            })
        }
        let m = NSMenu(items: [
            submenuItem(tr("db.type"), icon: "settings", types),
            menuItem(tr("common.rename"), icon: "edit") { [weak self] in
                Task {
                    guard let self, let n = await Dialogs.prompt(tr("common.rename"), value: self.items[i].0, in: self.window), !n.isEmpty else { return }
                    self.items[i].0 = n
                    self.rebuild()
                    self.save()
                }
            },
            menuItem(tr("common.delete"), icon: "trash", danger: true) { [weak self] in
                guard let self else { return }
                self.items.remove(at: i)
                self.rebuild()
                self.save()
            },
        ])
        m.popUp(positioning: nil, at: NSPoint(x: 0, y: v.bounds.height), in: v)
    }

    func height(forWidth w: CGFloat) -> CGFloat { CGFloat(rows.count) * 32 + 4 }

    override func layout() {
        super.layout()
        var y: CGFloat = 0
        for r in rows {
            if let b = r as? TextButton { b.frame = NSRect(x: -6, y: y + 2, width: b.intrinsicContentSize.width, height: 28) } else {
                r.frame = NSRect(x: 0, y: y, width: bounds.width, height: 32)
                r.subviews.last?.frame.size.width = bounds.width - 176
            }
            y += 32
        }
    }
}

/// 查找替换条（Cmd+F / Cmd+Alt+F）。
final class FindBar: ColorView, NSSearchFieldDelegate {
    private let field = NSSearchField()
    private let replaceField = NSTextField.input("", placeholder: tr("mac.find.replaceWith"))
    private let count = NSTextField.label("", font: Theme.font(12), color: Palette.color("text-3"))
    private let caseBtn = GhostIconButton("font", size: 14, tooltip: tr("mac.find.caseSensitive"))
    private var replaceRow: NSStackView!
    var onChange: ((String, Bool) -> Void)?
    var onStep: ((Int) -> Void)?
    var onReplace: ((Bool, String) -> Void)?
    var onClose: (() -> Void)?
    var caseSensitive = false
    var query: String { field.stringValue }

    init() {
        super.init(frame: NSRect(x: 0, y: 0, width: 380, height: 40))
        color = Palette.color("bg-elev")
        borderColor = Palette.color("border")
        cornerRadius = 8
        Theme.applyPopShadow(self)
        field.placeholderString = tr("mac.find.placeholder")
        field.delegate = self
        field.sendsSearchStringImmediately = true
        caseBtn.onClick = { [weak self] in guard let self else { return }; self.caseSensitive.toggle(); self.caseBtn.isOn = self.caseSensitive; self.onChange?(self.query, self.caseSensitive) }
        let up = GhostIconButton("chevron-up", size: 14, tooltip: tr("mac.menu.findPrevious")) { [weak self] in self?.onStep?(-1) }
        let down = GhostIconButton("chevron-down", size: 14, tooltip: tr("mac.menu.findNext")) { [weak self] in self?.onStep?(1) }
        let close = GhostIconButton("close", size: 14, tooltip: tr("common.close")) { [weak self] in self?.onClose?() }
        let row1 = hstack([field, count, caseBtn, up, down, close], spacing: 4)
        field.widthAnchor.constraint(equalToConstant: 190).isActive = true
        let r1 = Button(title: tr("mac.find.replace")) { [weak self] in guard let self else { return }; self.onReplace?(false, self.replaceField.stringValue) }
        let r2 = Button(title: tr("mac.find.replaceAll")) { [weak self] in guard let self else { return }; self.onReplace?(true, self.replaceField.stringValue) }
        r1.controlSize = .small; r2.controlSize = .small
        replaceRow = hstack([replaceField, r1, r2], spacing: 4)
        replaceField.widthAnchor.constraint(equalToConstant: 190).isActive = true
        let v = vstack([row1, replaceRow], spacing: 6)
        pin(v, insets: NSEdgeInsets(top: 6, left: 8, bottom: 6, right: 6))
        replaceRow.isHidden = true
    }
    required init?(coder: NSCoder) { fatalError() }

    func setReplace(_ on: Bool) {
        replaceRow.isHidden = !on
        setFrameSize(NSSize(width: 380, height: on ? 72 : 40))
    }

    func focus() { window?.makeFirstResponder(field) }

    func setCount(_ i: Int, _ n: Int) { count.stringValue = n == 0 ? (query.isEmpty ? "" : tr("mac.find.none")) : "\(i)/\(n)" }

    func controlTextDidChange(_ obj: Notification) { onChange?(query, caseSensitive) }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy sel: Selector) -> Bool {
        if sel == #selector(NSResponder.insertNewline(_:)) { onStep?(NSEvent.modifierFlags.contains(.shift) ? -1 : 1); return true }
        if sel == #selector(NSResponder.cancelOperation(_:)) { onClose?(); return true }
        return false
    }
}
