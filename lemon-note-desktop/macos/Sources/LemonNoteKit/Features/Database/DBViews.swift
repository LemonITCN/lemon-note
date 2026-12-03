import AppKit

// 数据库的七种视图，全部原生自绘（同网页版 TableView / BoardView / GalleryView / CalendarView / TimelineView / DbChart）。
// 只画可见区域；行在滚到底时分页加载（DBModel.loadMore）。

// MARK: - 表格

final class DBTableView: FlippedView, DBBody {
    weak var dv: DatabaseView?
    private let rowH: CGFloat = 34
    private let headH: CGFloat = 34
    private var cols: [(JSON, CGFloat, CGFloat)] = [] // 属性, x, 宽
    private var layoutRows: [(kind: Int, y: CGFloat, h: CGFloat, row: JSON?, group: JSON?)] = [] // kind 0 行 1 分组标题 2 新建
    private var collapsed = Set<String>()
    private var hoverRow: String?
    private var resize: (Int, CGFloat, CGFloat)?
    /// 列太多时左右滚动（触控板横向滚动 / Shift+滚轮）
    private var offsetX: CGFloat = 0

    init(_ dv: DatabaseView) {
        self.dv = dv
        super.init(frame: .zero)
        ResourceCounter.shared.inc("db_body")
    }

    override func scrollWheel(with event: NSEvent) {
        let dx = event.modifierFlags.contains(.shift) && event.scrollingDeltaX == 0 ? event.scrollingDeltaY : event.scrollingDeltaX
        if abs(dx) > abs(event.scrollingDeltaY) || event.modifierFlags.contains(.shift), tableWidth > bounds.width {
            offsetX = max(0, min(tableWidth - bounds.width, offsetX - dx))
            needsDisplay = true
        } else { super.scrollWheel(with: event) }
    }

    private func local(_ e: NSEvent) -> NSPoint { var p = convert(e.locationInWindow, from: nil); p.x += offsetX; return p }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_body") }

    private var db: DBModel? { dv?.db }
    private var wrap: Bool { db?.config["wrap"].boolValue ?? false }

    func reload() { computeLayout(); needsDisplay = true }

    private func computeLayout() {
        guard let db else { return }
        var x: CGFloat = 0
        cols = db.visibleProps.map { p in
            let w = db.width(p["id"].str)
            defer { x += w }
            return (p, x, w)
        }
        layoutRows = []
        var y = headH
        func addRows(_ rows: [JSON]) {
            for r in rows {
                var h = rowH
                if wrap, let t = cols.first?.0 { let s = DBValue.text(t, r) as NSString; h = max(rowH, ceil(s.boundingRect(with: NSSize(width: cols[0].2 - 16, height: 1000), options: .usesLineFragmentOrigin, attributes: [.font: Theme.font(14)]).height) + 14) }
                layoutRows.append((0, y, h, r, nil)); y += h
            }
        }
        if let gs = db.groups {
            for g in gs {
                layoutRows.append((1, y, 38, nil, g)); y += 38
                if !collapsed.contains(g["key"].str) { addRows(g["rows"].arrayValue) }
            }
        } else { addRows(db.rows) }
        if dv?.canEdit == true { layoutRows.append((2, y, rowH, nil, nil)); y += rowH }
        if db.hasMore { layoutRows.append((3, y, rowH, nil, nil)); y += rowH }
    }

    var tableWidth: CGFloat { (cols.last.map { $0.1 + $0.2 } ?? 0) + 34 }

    func height(forWidth w: CGFloat) -> CGFloat {
        if layoutRows.isEmpty { computeLayout() }
        return (layoutRows.last.map { $0.y + $0.h } ?? headH) + 4
    }

    override func draw(_ dirtyRect0: NSRect) {
        guard let db, let ctx = NSGraphicsContext.current?.cgContext else { return }
        ctx.saveGState()
        defer {
            ctx.restoreGState()
            // 横向滚动条提示
            if tableWidth > bounds.width {
                let vis = visibleRect
                let w = bounds.width * bounds.width / tableWidth
                Palette.color("border-strong").setFill()
                NSBezierPath(roundedRect: NSRect(x: offsetX / tableWidth * bounds.width, y: min(bounds.height, vis.maxY) - 5, width: w, height: 3), xRadius: 1.5, yRadius: 1.5).fill()
            }
        }
        ctx.translateBy(x: -offsetX, y: 0)
        let dirtyRect = dirtyRect0.offsetBy(dx: offsetX, dy: 0)
        let border = Palette.color("border")
        let tw = tableWidth
        // 表头
        if dirtyRect.minY < headH {
            border.setFill()
            NSRect(x: 0, y: 0, width: tw, height: 1).fill()
            NSRect(x: 0, y: headH - 1, width: tw, height: 1).fill()
            for (i, (p, x, w)) in cols.enumerated() {
                Icons.draw(DBValue.typeIcons[p["type"].str] ?? "text", in: NSRect(x: x + 8, y: headH / 2 - 7, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx)
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text-2"), .paragraphStyle: truncating]
                (p["name"].str as NSString).draw(in: NSRect(x: x + 28, y: headH / 2 - 9, width: w - 34, height: 18), withAttributes: a)
                if i > 0 { NSRect(x: x, y: 0, width: 1, height: headH).fill() }
            }
            if dv?.canEdit == true {
                let x = cols.last.map { $0.1 + $0.2 } ?? 0
                Icons.draw("plus", in: NSRect(x: x + 9, y: headH / 2 - 8, width: 16, height: 16), color: Palette.color("text-3"), ctx: ctx)
            }
        }
        let wrapStyle = wrap
        for lr in layoutRows where lr.y + lr.h >= dirtyRect.minY && lr.y <= dirtyRect.maxY {
            switch lr.kind {
            case 0:
                guard let row = lr.row else { continue }
                if hoverRow == row["id"].str { Palette.color("bg-hover").setFill(); NSRect(x: 0, y: lr.y, width: tw, height: lr.h).fill() }
                for (i, (p, x, w)) in cols.enumerated() {
                    let cell = NSRect(x: x + 8, y: lr.y + (wrapStyle ? 7 : 0), width: w - 16, height: wrapStyle ? lr.h - 14 : lr.h)
                    if p["type"].str == "title" {
                        let icon = row["icon"].str
                        var tr2 = cell
                        if !icon.isEmpty { PageIconView.drawIcon(icon, in: NSRect(x: cell.minX, y: lr.y + (rowH - 16) / 2, width: 16, height: 16), color: Palette.color("text-2"), ctx: ctx); tr2.origin.x += 20; tr2.size.width -= 20 }
                        let t = row["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
                        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14, .medium), .foregroundColor: row["title"].str.isEmpty ? Palette.color("text-3") : Palette.color("text"), .paragraphStyle: wrapStyle ? NSParagraphStyle.default : truncating]
                        let sz = (t as NSString).size(withAttributes: a)
                        (t as NSString).draw(in: wrapStyle ? tr2 : NSRect(x: tr2.minX, y: lr.y + (rowH - sz.height) / 2, width: tr2.width - (hoverRow == row["id"].str ? 52 : 0), height: sz.height), withAttributes: a)
                        if hoverRow == row["id"].str {
                            // 「打开」
                            let o = NSRect(x: x + w - 56, y: lr.y + 7, width: 48, height: 20)
                            Palette.color("bg-elev").setFill(); NSBezierPath(roundedRect: o, xRadius: 4, yRadius: 4).fill()
                            border.setStroke(); NSBezierPath(roundedRect: o, xRadius: 4, yRadius: 4).stroke()
                            let oa: [NSAttributedString.Key: Any] = [.font: Theme.font(11.5, .medium), .foregroundColor: Palette.color("text-2")]
                            (tr("common.open") as NSString).draw(at: NSPoint(x: o.minX + 10, y: o.minY + 3), withAttributes: oa)
                        }
                    } else {
                        DBValue.draw(p, row, in: cell, wrap: wrapStyle)
                    }
                    if i > 0 { border.setFill(); NSRect(x: x, y: lr.y, width: 1, height: lr.h).fill() }
                }
                border.setFill()
                NSRect(x: 0, y: lr.y + lr.h - 1, width: tw, height: 1).fill()
            case 1:
                guard let g = lr.group else { continue }
                let open = !collapsed.contains(g["key"].str)
                Icons.draw(open ? "chevron-down" : "chevron-right", in: NSRect(x: 2, y: lr.y + 12, width: 14, height: 14), color: Palette.color("text-2"), ctx: ctx)
                let label = g["label"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("db.noValue")
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text")]
                let s = (label as NSString).size(withAttributes: a)
                let tagR = NSRect(x: 22, y: lr.y + 9, width: s.width + 14, height: 20)
                (Palette.named((g["color"].string ?? "gray") + "_background") ?? Palette.color("cb-gray")).setFill()
                NSBezierPath(roundedRect: tagR, xRadius: 4, yRadius: 4).fill()
                (label as NSString).draw(at: NSPoint(x: tagR.minX + 7, y: tagR.midY - s.height / 2), withAttributes: a)
                let ca: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3")]
                (String(g["count"].intValue) as NSString).draw(at: NSPoint(x: tagR.maxX + 8, y: lr.y + 12), withAttributes: ca)
            case 2:
                Icons.draw("plus", in: NSRect(x: 8, y: lr.y + 10, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx)
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text-3")]
                (tr("db.newRow") as NSString).draw(at: NSPoint(x: 28, y: lr.y + 8), withAttributes: a)
            default:
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("accent")]
                (tr("mac.db.loadMore", ["n": String(db.total - db.rows.count)]) as NSString).draw(at: NSPoint(x: 8, y: lr.y + 9), withAttributes: a)
            }
        }
    }

    // 滚到附近时自动取下一页
    override func viewWillDraw() {
        super.viewWillDraw()
        if let db, db.hasMore, let last = layoutRows.last, visibleRect.maxY > last.y - 600 { db.loadMore() }
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }

    private func rowAt(_ p: NSPoint) -> (kind: Int, y: CGFloat, h: CGFloat, row: JSON?, group: JSON?)? { layoutRows.first { p.y >= $0.y && p.y < $0.y + $0.h } }

    override func mouseMoved(with event: NSEvent) {
        let p = local(event)
        let id = rowAt(p)?.row?["id"].str
        if id != hoverRow { hoverRow = id; needsDisplay = true }
        // 列边缘：拖动改宽
        if p.y < headH, cols.contains(where: { abs($0.1 + $0.2 - p.x) < 4 }) { NSCursor.resizeLeftRight.set() } else { NSCursor.arrow.set() }
    }
    override func mouseExited(with event: NSEvent) { hoverRow = nil; needsDisplay = true }

    override func mouseDown(with event: NSEvent) {
        guard let dv, let db else { return }
        let p = local(event)
        if p.y < headH {
            if let i = cols.firstIndex(where: { abs($0.1 + $0.2 - p.x) < 4 }), dv.canEdit { resize = (i, p.x, cols[i].2); return }
            if let c = cols.first(where: { p.x >= $0.1 && p.x < $0.1 + $0.2 }) { headerMenu(c.0, rect: NSRect(x: c.1 - offsetX, y: 0, width: c.2, height: headH)); return }
            if dv.canEdit, p.x >= (cols.last.map { $0.1 + $0.2 } ?? 0) { dv.editProperty(nil, from: self, at: NSRect(x: p.x, y: 0, width: 30, height: headH)) }
            return
        }
        guard let lr = rowAt(p) else { return }
        switch lr.kind {
        case 1: if let k = lr.group?["key"].str { if collapsed.contains(k) { collapsed.remove(k) } else { collapsed.insert(k) }; reload(); dv.relayout() }
        case 2: dv.newRow()
        case 3: db.loadMore()
        default:
            guard let row = lr.row, let c = cols.first(where: { p.x >= $0.1 && p.x < $0.1 + $0.2 }) else { return }
            if c.0["type"].str == "title" {
                if p.x > c.1 + c.2 - 60 || event.clickCount == 2 || !dv.canEdit { dv.openRow(row["id"].str, newTab: event.modifierFlags.contains(.command)); return }
            }
            if c.0["type"].str == "url", !dv.canEdit || event.modifierFlags.contains(.command), let u = URL(string: DBValue.raw(c.0, row).str) { NSWorkspace.shared.open(u); return }
            if c.0["type"].str == "relation", event.modifierFlags.contains(.command), let first = DBValue.raw(c.0, row).arrayValue.first { dv.openRow(first.str); return }
            dv.editCell(row, c.0, from: self, rect: NSRect(x: c.1 - offsetX, y: lr.y, width: max(c.2, 240), height: lr.h))
        }
    }

    override func mouseDragged(with event: NSEvent) {
        guard let (i, x0, w0) = resize else { return }
        let x = local(event).x
        let w = max(80, w0 + x - x0)
        cols[i].2 = w
        var acc: CGFloat = 0
        for k in cols.indices { cols[k].1 = acc; acc += cols[k].2 }
        needsDisplay = true
    }

    override func mouseUp(with event: NSEvent) {
        guard let (i, _, _) = resize, let db else { return }
        resize = nil
        var widths = db.config["widths"].isObject ? db.config["widths"] : [:]
        widths[cols[i].0["id"].str] = JSON(Double(cols[i].2))
        db.updateView(["widths": widths])
    }

    override func rightMouseDown(with event: NSEvent) {
        guard let dv, dv.canEdit, let row = rowAt(local(event))?.row else { return }
        let m = NSMenu(items: [
            menuItem(tr("common.open"), icon: "external-link") { dv.openRow(row["id"].str) },
            menuItem(tr("mac.tab.openNew"), icon: "plus") { dv.openRow(row["id"].str, newTab: true) },
            menuItem(tr("page.duplicate"), icon: "duplicate") { Task { _ = try? await Workspaces.shared.session?.duplicate(row["id"].str); dv.db.requery(0) } },
            menuItem(tr("page.moveToTrash"), icon: "trash", danger: true) { Task { try? await Workspaces.shared.session?.trash(row["id"].str); dv.db.requery(0) } },
        ])
        NSMenu.popUpContextMenu(m, with: event, for: self)
    }

    private func headerMenu(_ p: JSON, rect: NSRect) {
        guard let dv, let db else { return }
        let pid = p["id"].str
        var items: [NSMenuItem] = []
        if dv.canEdit { items.append(menuItem(tr("db.editProperty"), icon: "edit") { dv.editProperty(pid, from: self, at: rect) }) }
        items.append(menuItem(tr("db.asc"), icon: "arrow-up") { db.updateView(["sorts": [["prop": JSON(pid), "dir": "asc"]]]) })
        items.append(menuItem(tr("db.desc"), icon: "arrow-down") { db.updateView(["sorts": [["prop": JSON(pid), "dir": "desc"]]]) })
        if p["type"].str != "title" {
            items.append(menuItem(tr("db.hide"), icon: "eye-off") {
                let all = db.schema.map { $0["id"].str }
                let cur = db.config["visible"].stringArray.isEmpty ? all : db.config["visible"].stringArray
                db.updateView(["visible": JSON(cur.filter { $0 != pid })])
            })
            if dv.canEdit {
                items.append(.separator())
                items.append(menuItem(tr("db.deleteProperty"), icon: "trash", danger: true) {
                    Task {
                        guard await Dialogs.confirm(tr("db.deleteProperty"), message: p["name"].str, danger: true, in: self.window) else { return }
                        await db.saveSchema(db.schema.filter { $0["id"].str != pid })
                    }
                })
            }
        }
        NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: rect.minX, y: rect.maxY), in: self)
    }
}

// MARK: - 看板

final class DBBoardView: FlippedView, DBBody, NSDraggingSource {
    weak var dv: DatabaseView?
    private var columns: [(JSON, NSRect)] = []
    private var cards: [(JSON, NSRect, String)] = [] // 行, 框, 分组 key
    private var addRects: [(NSRect, String)] = []
    private let colW: CGFloat = 260
    private var dropCol: String?

    init(_ dv: DatabaseView) {
        self.dv = dv
        super.init(frame: .zero)
        registerForDraggedTypes([NSPasteboard.PasteboardType("cn.lemonit.lemonnote.row")])
        ResourceCounter.shared.inc("db_body")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_body") }

    private var groupProp: JSON? { dv.flatMap { d in d.db.prop(d.db.config["group_by"]["prop"].str) } }

    func reload() { computeLayout(); needsDisplay = true }

    private func cardHeight(_ row: JSON) -> CGFloat {
        guard let db = dv?.db else { return 40 }
        let n = db.visibleProps.filter { $0["type"].str != "title" && !DBValue.text($0, row).isEmpty }.count
        return 40 + CGFloat(min(n, 6)) * 24
    }

    private func computeLayout() {
        columns = []; cards = []; addRects = []
        guard let db = dv?.db, let gs = db.groups else { return }
        var x: CGFloat = 0
        for g in gs {
            var y: CGFloat = 36
            for r in g["rows"].arrayValue {
                let h = cardHeight(r)
                cards.append((r, NSRect(x: x, y: y, width: colW - 12, height: h), g["key"].str))
                y += h + 8
            }
            if dv?.canEdit == true { addRects.append((NSRect(x: x, y: y, width: colW - 12, height: 30), g["key"].str)); y += 30 }
            columns.append((g, NSRect(x: x - 4, y: 0, width: colW - 4, height: y + 8)))
            x += colW
        }
    }

    func height(forWidth w: CGFloat) -> CGFloat {
        if dv?.db.groups == nil { return 60 }
        if columns.isEmpty { computeLayout() }
        return (columns.map { $0.1.maxY }.max() ?? 60) + 8
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let db = dv?.db, let ctx = NSGraphicsContext.current?.cgContext else { return }
        if db.groups == nil {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (tr("db.boardNeedsGroup") as NSString).draw(at: NSPoint(x: 4, y: 20), withAttributes: a)
            return
        }
        for (g, r) in columns {
            if dropCol == g["key"].str { Palette.color("accent-soft").setFill(); NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill() }
            let label = g["label"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("db.noValue")
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text")]
            let s = (label as NSString).size(withAttributes: a)
            let tagR = NSRect(x: r.minX + 4, y: 8, width: s.width + 14, height: 20)
            (Palette.named((g["color"].string ?? "gray") + "_background") ?? Palette.color("cb-gray")).setFill()
            NSBezierPath(roundedRect: tagR, xRadius: 4, yRadius: 4).fill()
            (label as NSString).draw(at: NSPoint(x: tagR.minX + 7, y: tagR.midY - s.height / 2), withAttributes: a)
            let ca: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3")]
            (String(g["count"].intValue) as NSString).draw(at: NSPoint(x: tagR.maxX + 8, y: 11), withAttributes: ca)
        }
        for (row, r, _) in cards where r.intersects(dirtyRect) {
            let p = NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5)
            Palette.color("bg").setFill(); p.fill()
            Palette.color("border-strong").setStroke(); p.lineWidth = 1; p.stroke()
            let t = row["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
            var tx = r.minX + 10
            if !row["icon"].str.isEmpty { PageIconView.drawIcon(row["icon"].str, in: NSRect(x: tx, y: r.minY + 11, width: 16, height: 16), color: Palette.color("text-2"), ctx: ctx); tx += 20 }
            let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(14, .medium), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
            (t as NSString).draw(in: NSRect(x: tx, y: r.minY + 10, width: r.maxX - tx - 8, height: 20), withAttributes: ta)
            var y = r.minY + 38
            for p in db.visibleProps where p["type"].str != "title" && p["id"] != groupProp?["id"] && !DBValue.text(p, row).isEmpty {
                if y > r.maxY - 20 { break }
                DBValue.draw(p, row, in: NSRect(x: r.minX + 10, y: y, width: r.width - 20, height: 22), font: Theme.font(12.5))
                y += 24
            }
        }
        for (r, _) in addRects {
            Icons.draw("plus", in: NSRect(x: r.minX + 6, y: r.minY + 8, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx)
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (tr("db.newRow") as NSString).draw(at: NSPoint(x: r.minX + 24, y: r.minY + 6), withAttributes: a)
        }
    }

    private var downCard: (JSON, NSPoint)?

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let a = addRects.first(where: { $0.0.contains(p) }), let gp = groupProp {
            dv?.newRow(props: groupValue(gp, key: a.1).map { [gp["id"].str: $0] } ?? [:], openAfter: true)
            return
        }
        if let c = cards.first(where: { $0.1.contains(p) }) { downCard = (c.0, p) }
    }

    override func mouseDragged(with event: NSEvent) {
        guard let (row, start) = downCard, dv?.canEdit == true else { return }
        let p = convert(event.locationInWindow, from: nil)
        guard hypot(p.x - start.x, p.y - start.y) > 5, let c = cards.first(where: { $0.0["id"] == row["id"] }) else { return }
        downCard = nil
        let item = NSPasteboardItem()
        item.setString(row["id"].str, forType: NSPasteboard.PasteboardType("cn.lemonit.lemonnote.row"))
        let di = NSDraggingItem(pasteboardWriter: item)
        let img = NSImage(size: c.1.size, flipped: true) { r in
            Palette.color("bg-elev").setFill(); NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5).fill()
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14, .medium), .foregroundColor: Palette.color("text")]
            (row["title"].str as NSString).draw(at: NSPoint(x: 10, y: 10), withAttributes: a)
            return true
        }
        di.setDraggingFrame(c.1, contents: img)
        beginDraggingSession(with: [di], event: event, source: self)
    }

    override func mouseUp(with event: NSEvent) {
        if let (row, _) = downCard { dv?.openRow(row["id"].str, newTab: event.modifierFlags.contains(.command)) }
        downCard = nil
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation { .move }

    override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation {
        let p = convert(sender.draggingLocation, from: nil)
        let k = columns.first { $0.1.insetBy(dx: -4, dy: -400).contains(NSPoint(x: p.x, y: $0.1.midY)) }?.0["key"].str
        if k != dropCol { dropCol = k; needsDisplay = true }
        return .move
    }
    override func draggingExited(_ sender: NSDraggingInfo?) { dropCol = nil; needsDisplay = true }
    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        defer { dropCol = nil; needsDisplay = true }
        guard let id = sender.draggingPasteboard.string(forType: NSPasteboard.PasteboardType("cn.lemonit.lemonnote.row")), let key = dropCol, let gp = groupProp, let db = dv?.db else { return false }
        // 落在哪张卡片之后
        let p = convert(sender.draggingLocation, from: nil)
        let colCards = cards.filter { $0.2 == key && $0.0["id"].str != id }
        let after = colCards.last { $0.1.midY < p.y }?.0["id"].str
        db.moveRow(id, after: after ?? colCards.first.map { _ in nil } ?? nil, extra: [gp["id"].str: groupValue(gp, key: key) ?? .null])
        return true
    }

    /// 分组 key → 属性值（单选 / 状态是选项 id，多选是数组，复选框是布尔）。
    private func groupValue(_ gp: JSON, key: String) -> JSON? {
        if key.isEmpty || key == "__empty" { return .null }
        switch gp["type"].str {
        case "multi_select", "person": return JSON([key])
        case "checkbox": return JSON(key == "true")
        default: return JSON(key)
        }
    }
}

// MARK: - 画廊与列表

final class DBGalleryView: FlippedView, DBBody {
    weak var dv: DatabaseView?
    let list: Bool
    private var items: [(JSON, NSRect)] = []
    private var heads: [(JSON, NSRect)] = []
    private var addRect = NSRect.zero
    private var covers: [String: NSImage] = [:]

    init(_ dv: DatabaseView, list: Bool) {
        self.dv = dv
        self.list = list
        super.init(frame: .zero)
        ResourceCounter.shared.inc("db_body")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_body") }

    func reload() { computeLayout(bounds.width > 0 ? bounds.width : 700); needsDisplay = true }

    private var coverProp: String { dv?.db.config["card_cover"].str ?? "" }

    private func computeLayout(_ w: CGFloat) {
        items = []; heads = []
        guard let db = dv?.db else { return }
        var y: CGFloat = 0
        let groups: [JSON] = db.groups ?? [["key": "", "rows": .array(db.rows)]]
        for g in groups {
            if db.groups != nil { heads.append((g, NSRect(x: 0, y: y, width: w, height: 34))); y += 36 }
            if list {
                for r in g["rows"].arrayValue { items.append((r, NSRect(x: 0, y: y, width: w, height: 36))); y += 36 }
            } else {
                let cw: CGFloat = (dv?.db.config["card_size"].str == "large") ? 320 : (dv?.db.config["card_size"].str == "small" ? 180 : 240)
                let n = max(1, Int((w + 12) / (cw + 12)))
                let realW = (w - CGFloat(n - 1) * 12) / CGFloat(n)
                let hasCover = !coverProp.isEmpty
                let ch: CGFloat = (hasCover ? 140 : 0) + 40 + CGFloat(min(4, db.visibleProps.count - 1)) * 22
                for (i, r) in g["rows"].arrayValue.enumerated() {
                    let rect = NSRect(x: CGFloat(i % n) * (realW + 12), y: y + CGFloat(i / n) * (ch + 12), width: realW, height: ch)
                    items.append((r, rect))
                }
                let rowsN = (g["rows"].arrayValue.count + n - 1) / n
                y += CGFloat(rowsN) * (ch + 12)
            }
        }
        if dv?.canEdit == true { addRect = NSRect(x: 0, y: y + 2, width: 160, height: 30); y += 34 } else { addRect = .zero }
        frame.size.height = y
    }

    func height(forWidth w: CGFloat) -> CGFloat { computeLayout(w); return max(40, (addRect == .zero ? items.last?.1.maxY ?? 0 : addRect.maxY) + 6) }

    override func layout() { super.layout(); computeLayout(bounds.width) }

    private func cover(_ row: JSON) -> NSImage? {
        let id = row["id"].str
        if let c = covers[id] { return c }
        var src = ""
        if coverProp == "page_cover" { src = row["cover"].str } else if let f = row["props"][coverProp].arrayValue.first { src = f["src"].string ?? ("lemon://file/" + f["id"].str) }
        guard let fid = API.fileID(src) else { return nil }
        covers[id] = NSImage()
        Task { [weak self] in
            guard let p = try? await API.download(fid), let cg = BitmapCache.decode(path: p, maxPixel: 640) else { return }
            self?.covers[id] = NSImage(cgImage: cg, size: NSSize(width: cg.width, height: cg.height))
            self?.needsDisplay = true
        }
        return nil
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let db = dv?.db, let ctx = NSGraphicsContext.current?.cgContext else { return }
        for (g, r) in heads {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13, .medium), .foregroundColor: Palette.color("text-2")]
            ((g["label"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("db.noValue")) + "  " + String(g["count"].intValue) as NSString).draw(at: NSPoint(x: r.minX + 2, y: r.minY + 8), withAttributes: a)
        }
        for (row, r) in items where r.intersects(dirtyRect) {
            let t = row["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
            if list {
                PageIconView.drawIcon(row["icon"].str.isEmpty ? "page" : row["icon"].str, in: NSRect(x: r.minX + 4, y: r.midY - 8, width: 16, height: 16), color: Palette.color("text-2"), ctx: ctx)
                let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(14, .medium), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
                (t as NSString).draw(in: NSRect(x: r.minX + 28, y: r.midY - 9, width: r.width * 0.5, height: 20), withAttributes: ta)
                var x = r.maxX
                for p in db.visibleProps.reversed() where p["type"].str != "title" {
                    let s = DBValue.text(p, row)
                    if s.isEmpty { continue }
                    let w = min(160, (s as NSString).size(withAttributes: [.font: Theme.font(12.5)]).width + 30)
                    x -= w
                    if x < r.minX + r.width * 0.55 { break }
                    DBValue.draw(p, row, in: NSRect(x: x, y: r.minY, width: w - 8, height: r.height), font: Theme.font(12.5))
                }
                Palette.color("border").setFill(); NSRect(x: r.minX, y: r.maxY - 1, width: r.width, height: 1).fill()
                continue
            }
            let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6)
            Palette.color("bg").setFill(); p.fill()
            var y = r.minY
            if !coverProp.isEmpty {
                let cr = NSRect(x: r.minX, y: r.minY, width: r.width, height: 140)
                NSGraphicsContext.saveGraphicsState()
                NSBezierPath(roundedRect: cr, xRadius: 6, yRadius: 6).addClip()
                if let im = cover(row), im.size.width > 0 {
                    let s = max(cr.width / im.size.width, cr.height / im.size.height)
                    im.draw(in: NSRect(x: cr.midX - im.size.width * s / 2, y: cr.midY - im.size.height * s / 2, width: im.size.width * s, height: im.size.height * s), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
                } else { Palette.color("bg-sunken").setFill(); cr.fill() }
                NSGraphicsContext.restoreGraphicsState()
                y += 140
            }
            let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(14, .medium), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
            (t as NSString).draw(in: NSRect(x: r.minX + 10, y: y + 10, width: r.width - 20, height: 20), withAttributes: ta)
            y += 36
            for pp in db.visibleProps where pp["type"].str != "title" {
                if y > r.maxY - 20 { break }
                if DBValue.text(pp, row).isEmpty { continue }
                DBValue.draw(pp, row, in: NSRect(x: r.minX + 10, y: y, width: r.width - 20, height: 20), font: Theme.font(12.5))
                y += 22
            }
            Palette.color("border-strong").setStroke(); p.lineWidth = 1; p.stroke()
        }
        if addRect != .zero {
            Icons.draw("plus", in: NSRect(x: addRect.minX + 4, y: addRect.minY + 8, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx)
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (tr("db.newRow") as NSString).draw(at: NSPoint(x: addRect.minX + 24, y: addRect.minY + 6), withAttributes: a)
        }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if addRect.contains(p) { dv?.newRow(openAfter: true); return }
        if let it = items.first(where: { $0.1.contains(p) }) { dv?.openRow(it.0["id"].str, newTab: event.modifierFlags.contains(.command)) }
    }
}

// MARK: - 日历

final class DBCalendarView: FlippedView, DBBody {
    weak var dv: DatabaseView?
    private var month = Calendar.current.date(from: Calendar.current.dateComponents([.year, .month], from: Date()))!
    private var cells: [(Date, NSRect)] = []
    private var chips: [(JSON, NSRect)] = []
    private var nav: [(String, NSRect)] = []

    init(_ dv: DatabaseView) {
        self.dv = dv
        super.init(frame: .zero)
        ResourceCounter.shared.inc("db_body")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_body") }

    func reload() { needsDisplay = true }
    func height(forWidth w: CGFloat) -> CGFloat { 40 + 28 + 6 * 110 }

    private var dateProp: JSON? { dv.flatMap { d in d.db.prop(d.db.config["date_prop"].str) ?? d.db.schema.first { $0["type"].str == "date" } } }

    private func startDate(_ row: JSON) -> Date? {
        guard let p = dateProp else { return nil }
        var s: String
        switch p["type"].str {
        case "created_time": return Date(timeIntervalSince1970: (row["created_at"].double ?? 0) / 1000)
        case "last_edited_time": return Date(timeIntervalSince1970: (row["updated_at"].double ?? 0) / 1000)
        default:
            let v = row["props"][p["id"].str]
            s = v.string ?? v["start"].str
        }
        let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
        return f.date(from: String(s.prefix(10)))
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let db = dv?.db, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let cal = Calendar.current
        let mf = DateFormatter(); mf.dateFormat = L10n.lang == "en" ? "MMMM yyyy" : "yyyy年M月"
        let ha: [NSAttributedString.Key: Any] = [.font: Theme.font(15, .semibold), .foregroundColor: Palette.color("text")]
        (mf.string(from: month) as NSString).draw(at: NSPoint(x: 2, y: 8), withAttributes: ha)
        nav = []
        var nx = bounds.width
        for (k, label) in [("next", "chevron-right"), ("today", ""), ("prev", "chevron-left")] {
            let w: CGFloat = k == "today" ? 56 : 28
            nx -= w + 4
            let r = NSRect(x: nx, y: 6, width: w, height: 26)
            nav.append((k, r))
            if k == "today" {
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-2")]
                (tr("db.today") as NSString).draw(at: NSPoint(x: r.minX + 10, y: r.minY + 5), withAttributes: a)
            } else { Icons.draw(label, in: r.insetBy(dx: 7, dy: 6), color: Palette.color("text-2"), ctx: ctx) }
        }
        let top: CGFloat = 40
        let cw = bounds.width / 7
        let wf = DateFormatter(); wf.locale = Locale(identifier: L10n.lang == "en" ? "en_US" : "zh_CN")
        let sym = wf.veryShortWeekdaySymbols ?? []
        let firstWeekday = cal.firstWeekday
        for i in 0..<7 {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3")]
            ((sym[safe: (i + firstWeekday - 1) % 7] ?? "") as NSString).draw(at: NSPoint(x: CGFloat(i) * cw + 8, y: top + 6), withAttributes: a)
        }
        let wd = cal.component(.weekday, from: month)
        let offset = (wd - firstWeekday + 7) % 7
        let start = cal.date(byAdding: .day, value: -offset, to: month)!
        cells = []; chips = []
        var byDay: [String: [JSON]] = [:]
        let df = DateFormatter(); df.dateFormat = "yyyy-MM-dd"
        for r in db.allRows { if let d = startDate(r) { byDay[df.string(from: d), default: []].append(r) } }
        Palette.color("border").setFill()
        for i in 0..<42 {
            let d = cal.date(byAdding: .day, value: i, to: start)!
            let r = NSRect(x: CGFloat(i % 7) * cw, y: top + 28 + CGFloat(i / 7) * 110, width: cw, height: 110)
            cells.append((d, r))
            Palette.color("border").setFill()
            NSRect(x: r.minX, y: r.minY, width: r.width, height: 1).fill()
            NSRect(x: r.minX, y: r.minY, width: 1, height: r.height).fill()
            let inMonth = cal.isDate(d, equalTo: month, toGranularity: .month)
            let isToday = cal.isDateInToday(d)
            let num = String(cal.component(.day, from: d))
            let na: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5, isToday ? .semibold : .regular), .foregroundColor: isToday ? NSColor.white : (inMonth ? Palette.color("text-2") : Palette.color("text-3"))]
            let ns = (num as NSString).size(withAttributes: na)
            let nr = NSRect(x: r.maxX - ns.width - 14, y: r.minY + 6, width: ns.width + 8, height: 18)
            if isToday { Palette.color("danger").setFill(); NSBezierPath(roundedRect: nr, xRadius: 9, yRadius: 9).fill() }
            (num as NSString).draw(at: NSPoint(x: nr.minX + 4, y: nr.minY + 1), withAttributes: na)
            var cy = r.minY + 28
            for row in byDay[df.string(from: d)] ?? [] {
                if cy > r.maxY - 22 { break }
                let cr = NSRect(x: r.minX + 4, y: cy, width: r.width - 8, height: 20)
                Palette.color("bg-elev").setFill()
                let cp = NSBezierPath(roundedRect: cr, xRadius: 4, yRadius: 4); cp.fill()
                Palette.color("border-strong").setStroke(); cp.stroke()
                let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
                ((row["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")) as NSString).draw(in: cr.insetBy(dx: 6, dy: 2), withAttributes: ta)
                chips.append((row, cr))
                cy += 23
            }
        }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let n = nav.first(where: { $0.1.contains(p) }) {
            let cal = Calendar.current
            switch n.0 {
            case "prev": month = cal.date(byAdding: .month, value: -1, to: month)!
            case "next": month = cal.date(byAdding: .month, value: 1, to: month)!
            default: month = cal.date(from: cal.dateComponents([.year, .month], from: Date()))!
            }
            needsDisplay = true
            return
        }
        if let c = chips.first(where: { $0.1.contains(p) }) { dv?.openRow(c.0["id"].str); return }
        if event.clickCount == 2, let c = cells.first(where: { $0.1.contains(p) }), let dp = dateProp, dp["type"].str == "date", dv?.canEdit == true {
            let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
            dv?.newRow(props: [dp["id"].str: ["start": JSON(f.string(from: c.0))]], openAfter: true)
        }
    }
}

// MARK: - 时间线

final class DBTimelineView: FlippedView, DBBody {
    weak var dv: DatabaseView?
    private var dayW: CGFloat = 28
    private var origin = Calendar.current.date(byAdding: .day, value: -14, to: Calendar.current.startOfDay(for: Date()))!
    private var bars: [(JSON, NSRect)] = []
    private let labelW: CGFloat = 220

    init(_ dv: DatabaseView) {
        self.dv = dv
        super.init(frame: .zero)
        ResourceCounter.shared.inc("db_body")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_body") }

    func reload() { needsDisplay = true }
    func height(forWidth w: CGFloat) -> CGFloat { 44 + CGFloat(max(3, dv?.db.allRows.count ?? 0)) * 34 + 10 }

    private func range(_ row: JSON) -> (Date, Date)? {
        guard let db = dv?.db, let p = db.prop(db.config["date_prop"].str) ?? db.schema.first(where: { $0["type"].str == "date" }) else { return nil }
        let v = row["props"][p["id"].str]
        let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
        guard let s = f.date(from: String((v.string ?? v["start"].str).prefix(10))) else { return nil }
        var e = f.date(from: String(v["end"].str.prefix(10))) ?? s
        if let ep = db.prop(db.config["end_prop"].str) { let ev = row["props"][ep["id"].str]; e = f.date(from: String((ev.string ?? ev["start"].str).prefix(10))) ?? e }
        return (s, max(s, e))
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let db = dv?.db, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let cal = Calendar.current
        let days = Int((bounds.width - labelW) / dayW) + 1
        let df = DateFormatter(); df.dateFormat = "d"
        let mf = DateFormatter(); mf.dateFormat = L10n.lang == "en" ? "MMM" : "M月"
        for i in 0..<days {
            let d = cal.date(byAdding: .day, value: i, to: origin)!
            let x = labelW + CGFloat(i) * dayW
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(11), .foregroundColor: cal.isDateInToday(d) ? Palette.color("danger") : Palette.color("text-3")]
            if cal.component(.day, from: d) == 1 || i == 0 { (mf.string(from: d) as NSString).draw(at: NSPoint(x: x + 2, y: 4), withAttributes: a) }
            (df.string(from: d) as NSString).draw(at: NSPoint(x: x + 6, y: 22), withAttributes: a)
            if cal.isDateInWeekend(d) { Palette.color("bg-soft").setFill(); NSRect(x: x, y: 40, width: dayW, height: bounds.height - 40).fill() }
            if cal.isDateInToday(d) { Palette.color("danger").setFill(); NSRect(x: x + dayW / 2, y: 40, width: 1, height: bounds.height - 40).fill() }
        }
        Palette.color("border").setFill()
        NSRect(x: 0, y: 40, width: bounds.width, height: 1).fill()
        NSRect(x: labelW - 1, y: 0, width: 1, height: bounds.height).fill()
        bars = []
        for (i, row) in db.allRows.enumerated() {
            let y = 44 + CGFloat(i) * 34
            if y > dirtyRect.maxY { break }
            let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
            ((row["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")) as NSString).draw(in: NSRect(x: 6, y: y + 7, width: labelW - 14, height: 20), withAttributes: ta)
            guard let (s, e) = range(row) else { continue }
            let sd = cal.dateComponents([.day], from: origin, to: s).day ?? 0
            let ed = cal.dateComponents([.day], from: origin, to: e).day ?? 0
            let r = NSRect(x: labelW + CGFloat(sd) * dayW + 2, y: y + 5, width: CGFloat(ed - sd + 1) * dayW - 4, height: 24)
            let vis = r.intersection(NSRect(x: labelW, y: 0, width: bounds.width - labelW, height: bounds.height))
            guard !vis.isEmpty else { continue }
            Palette.color("accent-soft").setFill()
            NSBezierPath(roundedRect: vis, xRadius: 5, yRadius: 5).fill()
            Palette.color("accent").setStroke()
            NSBezierPath(roundedRect: vis, xRadius: 5, yRadius: 5).stroke()
            bars.append((row, vis))
            _ = ctx
        }
    }

    override func scrollWheel(with event: NSEvent) {
        if abs(event.scrollingDeltaX) > abs(event.scrollingDeltaY) {
            origin = Calendar.current.date(byAdding: .day, value: event.scrollingDeltaX > 0 ? -1 : 1, to: origin)!
            needsDisplay = true
        } else { super.scrollWheel(with: event) }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let b = bars.first(where: { $0.1.contains(p) }) { dv?.openRow(b.0["id"].str); return }
        if p.x < labelW, p.y > 44, let row = dv?.db.allRows[safe: Int((p.y - 44) / 34)] { dv?.openRow(row["id"].str) }
    }
}

// MARK: - 图表视图（核心 render.chart；核心不能绘制时按 /api/charts/query 的结果原生画）

final class DBChartView: FlippedView, DBBody {
    weak var dv: DatabaseView?
    private var scene: Scene?
    private var option: JSON = .null
    private var seq = 0
    private var controls: [(String, NSRect)] = []

    init(_ dv: DatabaseView) {
        self.dv = dv
        super.init(frame: .zero)
        ResourceCounter.shared.inc("db_body")
        Theme.changed.on(self) { [weak self] in self?.reload() }
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_body") }

    private var cfg: JSON { dv?.db.config["chart"] ?? .null }

    func reload() {
        guard let db = dv?.db else { return }
        seq += 1
        let my = seq
        let y: JSON = cfg["y"].str.isEmpty ? [] : [["property": cfg["y"], "agg": JSON(cfg["agg"].string ?? "sum")]]
        let data: JSON = ["type": JSON(cfg["type"].string ?? "bar"), "source": ["kind": "database", "databaseId": JSON(db.id), "viewId": JSON(db.viewID), "x": JSON(cfg["x"].str), "y": y]]
        Task {
            // 先经引擎取 ECharts option，再由核心排版（render.chart 没有 option 时回 bad_request）
            let opt: JSON = (try? await API.post("/api/charts/query", data))?["option"] ?? .null
            let (sc, _) = await SceneCache.shared.render("render.chart", ["data": data, "option": opt, "theme": JSON(Theme.isDark ? "dark" : "light"), "width": JSON(Double(max(400, bounds.width))), "height": 340])
            guard my == seq else { return }
            scene = sc
            option = opt
            needsDisplay = true
        }
    }

    func height(forWidth w: CGFloat) -> CGFloat { 40 + 360 }

    override func draw(_ dirtyRect: NSRect) {
        guard let db = dv?.db, let ctx = NSGraphicsContext.current?.cgContext else { return }
        controls = []
        var x: CGFloat = 0
        let xs = db.schema.filter { ["select", "status", "multi_select", "person", "checkbox", "date", "text", "title", "created_time"].contains($0["type"].str) }
        let ys = db.schema.filter { ["number", "formula", "rollup"].contains($0["type"].str) }
        let items: [(String, String)] = [
            ("type", tr("db.chartTypes." + (cfg["type"].string ?? "bar"))),
            ("x", tr("db.xAxis") + "：" + (db.prop(cfg["x"].str)?["name"].string ?? xs.first?["name"].str ?? "")),
            ("y", tr("db.yAxis") + "：" + (db.prop(cfg["y"].str)?["name"].string ?? tr("db.count"))),
        ] + (cfg["y"].str.isEmpty ? [] : [("agg", tr("db.fn." + (cfg["agg"].string ?? "sum")))])
        for (k, label) in items {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text-2")]
            let s = (label as NSString).size(withAttributes: a)
            let r = NSRect(x: x, y: 4, width: s.width + 26, height: 26)
            let p = NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5)
            Palette.color("border-strong").setStroke(); p.stroke()
            (label as NSString).draw(at: NSPoint(x: r.minX + 8, y: r.midY - s.height / 2), withAttributes: a)
            Icons.draw("chevron-down", in: NSRect(x: r.maxX - 16, y: r.midY - 5, width: 10, height: 10), color: Palette.color("text-3"), ctx: ctx)
            controls.append((k, r))
            x += r.width + 6
        }
        _ = ys
        let area = NSRect(x: 0, y: 40, width: bounds.width, height: 350)
        if let s = scene, s.width > 0 {
            let sc = min(area.width / s.width, area.height / s.height)
            ctx.saveGState(); ctx.translateBy(x: area.minX, y: area.minY); ctx.scaleBy(x: sc, y: sc); s.drawNodes(s.nodes, in: ctx, offsets: [:]); ctx.restoreGState()
        } else if !option.isNull {
            ChartLite.draw(option, type: cfg["type"].string ?? "bar", in: area.insetBy(dx: 8, dy: 8))
        }
    }

    override func mouseDown(with event: NSEvent) {
        guard let db = dv?.db, let c = controls.first(where: { $0.1.contains(convert(event.locationInWindow, from: nil)) }) else { return }
        func set(_ k: String, _ v: JSON) { var c2 = cfg.isObject ? cfg : [:]; c2[k] = v; db.updateView(["chart": c2]); reload() }
        var items: [NSMenuItem] = []
        switch c.0 {
        case "type": items = ["bar", "line", "area", "pie"].map { t in menuItem(tr("db.chartTypes." + t), checked: (cfg["type"].string ?? "bar") == t) { set("type", JSON(t)) } }
        case "x": items = db.schema.filter { ["select", "status", "multi_select", "person", "checkbox", "date", "text", "title", "created_time"].contains($0["type"].str) }.map { p in menuItem(p["name"].str, checked: cfg["x"].str == p["id"].str) { set("x", p["id"]) } }
        case "y": items = [menuItem(tr("db.count"), checked: cfg["y"].str.isEmpty) { set("y", "") }] + db.schema.filter { ["number", "formula", "rollup"].contains($0["type"].str) }.map { p in menuItem(p["name"].str, checked: cfg["y"].str == p["id"].str) { set("y", p["id"]) } }
        default: items = ["sum", "average", "min", "max", "median"].map { a in menuItem(tr("db.fn." + a), checked: (cfg["agg"].string ?? "sum") == a) { set("agg", JSON(a)) } }
        }
        NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: c.1.minX, y: c.1.maxY), in: self)
    }
}

/// ECharts option 的极简原生绘制（核心 render.chart 不可用时的兜底；柱 / 折线 / 面积 / 饼）。
enum ChartLite {
    static func draw(_ opt: JSON, type: String, in r: NSRect) {
        let series = opt["series"].arrayValue
        let cats = opt["xAxis"]["data"].arrayValue.map { $0.str }
        let colors = ["c-blue", "c-green", "c-orange", "c-purple", "c-pink", "c-yellow", "c-red", "c-brown"].map { Palette.color($0) }
        let la: [NSAttributedString.Key: Any] = [.font: Theme.font(11), .foregroundColor: Palette.color("text-3")]
        if type == "pie" || series.first?["type"].str == "pie" {
            let data = series.first?["data"].arrayValue ?? []
            let total = data.reduce(0.0) { $0 + ($1["value"].double ?? $1.double ?? 0) }
            guard total > 0 else { return }
            let c = NSPoint(x: r.midX - 80, y: r.midY)
            let rad = min(r.width, r.height) / 2 - 10
            var a0: CGFloat = 90
            for (i, d) in data.enumerated() {
                let v = CGFloat(d["value"].double ?? d.double ?? 0) / CGFloat(total) * 360
                let p = NSBezierPath()
                p.move(to: c)
                p.appendArc(withCenter: c, radius: rad, startAngle: a0, endAngle: a0 - v, clockwise: true)
                p.close()
                colors[i % colors.count].setFill(); p.fill()
                (("\(d["name"].str)  \(d["value"].str)") as NSString).draw(at: NSPoint(x: r.maxX - 150, y: r.minY + CGFloat(i) * 18), withAttributes: la)
                a0 -= v
            }
            return
        }
        let values = series.map { $0["data"].arrayValue.map { CGFloat($0.double ?? $0["value"].double ?? 0) } }
        let maxV = max(1, values.flatMap { $0 }.max() ?? 1)
        let plot = NSRect(x: r.minX + 40, y: r.minY + 10, width: r.width - 50, height: r.height - 40)
        Palette.color("border").setFill()
        for i in 0...4 {
            let y = plot.maxY - plot.height * CGFloat(i) / 4
            NSRect(x: plot.minX, y: y, width: plot.width, height: 1).fill()
            (JSON.formatNumber(Double(maxV) * Double(i) / 4) as NSString).draw(at: NSPoint(x: r.minX, y: y - 7), withAttributes: la)
        }
        let n = max(1, cats.count)
        let slot = plot.width / CGFloat(n)
        for (si, vals) in values.enumerated() {
            let col = colors[si % colors.count]
            if type == "line" || type == "area" || series[si]["type"].str == "line" {
                let p = NSBezierPath()
                for (i, v) in vals.enumerated() {
                    let pt = NSPoint(x: plot.minX + slot * (CGFloat(i) + 0.5), y: plot.maxY - plot.height * v / maxV)
                    if i == 0 { p.move(to: pt) } else { p.line(to: pt) }
                }
                col.setStroke(); p.lineWidth = 2; p.stroke()
                if type == "area" { let a = p.copy() as! NSBezierPath; a.line(to: NSPoint(x: plot.minX + slot * (CGFloat(vals.count) - 0.5), y: plot.maxY)); a.line(to: NSPoint(x: plot.minX + slot * 0.5, y: plot.maxY)); a.close(); col.withAlphaComponent(0.2).setFill(); a.fill() }
            } else {
                let bw = slot * 0.6 / CGFloat(values.count)
                for (i, v) in vals.enumerated() {
                    let h = plot.height * v / maxV
                    col.setFill()
                    NSBezierPath(roundedRect: NSRect(x: plot.minX + slot * CGFloat(i) + slot * 0.2 + bw * CGFloat(si), y: plot.maxY - h, width: bw, height: h), xRadius: 2, yRadius: 2).fill()
                }
            }
        }
        for (i, c) in cats.enumerated() where n <= 24 || i % (n / 12 + 1) == 0 {
            let s = (c as NSString).size(withAttributes: la)
            (c as NSString).draw(at: NSPoint(x: plot.minX + slot * (CGFloat(i) + 0.5) - min(s.width, slot) / 2, y: plot.maxY + 6), withAttributes: la)
        }
    }
}
