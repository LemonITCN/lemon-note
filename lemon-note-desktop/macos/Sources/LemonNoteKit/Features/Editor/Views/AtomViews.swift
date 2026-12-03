import AppKit
import AVKit

/// 原子块视图工厂（spec §5.2 的原子节点）。
enum AtomFactory {
    static func make(_ n: JSON, block: BlockView) -> AtomView? {
        let v: AtomBase
        switch PM.type(n) {
        case "horizontalRule": v = DividerAtom(n)
        case "image": v = ImageAtom(n)
        case "fileBlock": v = FileAtom(n)
        case "video", "audio": v = MediaAtom(n)
        case "bookmark": v = BookmarkAtom(n)
        case "embed": v = EmbedAtom(n)
        case "mathBlock": v = SourceSceneAtom(n, method: "render.math", sourceKey: "latex")
        case "mermaid": v = SourceSceneAtom(n, method: "render.mermaid", sourceKey: "code")
        case "graphviz": v = SourceSceneAtom(n, method: "render.graphviz", sourceKey: "code")
        case "chart": v = SourceSceneAtom(n, method: "render.chart", sourceKey: "data")
        case "mindmap": v = MindmapAtom(n)
        case "whiteboard": v = WhiteboardAtom(n)
        case "childPage", "linkToPage": v = PageRefAtom(n)
        case "childDatabase": v = DatabaseAtom(n)
        case "tableOfContents": v = TocAtom(n)
        case "breadcrumb": v = BreadcrumbAtom(n)
        default: v = UnknownAtom(n)
        }
        v.block = block
        v.didAttach()
        return v
    }
}

/// 原子块基类：选中外框、可编辑判断、改属性后通知所属块。
class AtomBase: FlippedView, AtomView {
    var node: JSON
    weak var block: BlockView?
    var selected = false { didSet { needsDisplay = true } }
    var editable: Bool { block?.ctx?.editable ?? false }
    var pageID: String { block?.ctx?.pageID ?? "" }

    init(_ n: JSON) {
        node = n
        super.init(frame: .zero)
        // 主题 / 强调色变了：重内容按新主题重新请求，其余重画
        Theme.changed.on(self) { [weak self] in self?.themeChanged() }
        ResourceCounter.shared.inc("atom_view")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("atom_view") }

    func didAttach() {}
    func update(_ n: JSON) { let old = node; node = n; if old != n { nodeChanged(old) } }
    func nodeChanged(_ old: JSON) { needsLayout = true; needsDisplay = true }
    func height(forWidth w: CGFloat) -> CGFloat { 32 }
    func setSelected(_ s: Bool) { selected = s }
    func releaseResources() {}
    /// 主题或强调色变化（Theme.styleDidChange）
    func themeChanged() { needsDisplay = true }

    /// 改属性并提交。
    func setAttrs(_ kv: [String: JSON]) {
        var n = node
        for (k, v) in kv { n = PM.setAttr(n, k, v) }
        node = n
        block?.atomChanged(self, n)
        nodeChanged(n)
    }

    func drawSelection() {
        guard selected else { return }
        Palette.color("accent").withAlphaComponent(0.16).setFill()
        NSBezierPath(roundedRect: bounds, xRadius: 6, yRadius: 6).fill()
    }

    override func mouseDown(with event: NSEvent) {
        if let b = block { b.ctx?.atomSelected(b, path: b.atoms.first { $0.view === self }?.path ?? []) }
        click(event)
    }

    func click(_ event: NSEvent) {}

    /// 打开编辑（回车、斜杠菜单插入后）：默认触发上传占位条，各子类覆盖。
    func openEditor() { subviews.compactMap { $0 as? PlaceholderBar }.first?.onClick?() }

    /// 选本机文件上传（§4.2 api.upload）。
    func pickAndUpload(types: [String], _ done: @escaping (JSON) -> Void) {
        let p = NSOpenPanel()
        p.allowsMultipleSelection = false
        if !types.isEmpty { p.allow(extensions: types) }
        guard p.runModal() == .OK, let u = p.url else { return }
        upload(u, done)
    }

    func upload(_ u: URL, _ done: @escaping (JSON) -> Void) {
        Task {
            do { done(try await API.upload(u.path, page: pageID)) } catch { Toast.error(error, in: window) }
        }
    }
}

/// 空白占位（上传图片 / 文件、填链接）：浅灰底的按钮条。
final class PlaceholderBar: HoverButton {
    var icon: String
    var title: String
    init(icon: String, title: String, onClick: @escaping () -> Void) {
        self.icon = icon
        self.title = title
        super.init(frame: .zero)
        self.onClick = onClick
        radius = 4
        hoverColor = Palette.color("bg-active")
    }
    required init?(coder: NSCoder) { fatalError() }
    override func draw(_ dirtyRect: NSRect) {
        Palette.color("bg-sunken").setFill()
        NSBezierPath(roundedRect: bounds, xRadius: 4, yRadius: 4).fill()
        super.draw(dirtyRect)
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        Icons.draw(icon, in: NSRect(x: 14, y: (bounds.height - 18) / 2, width: 18, height: 18), color: Palette.color("text-3"), ctx: ctx)
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text-3")]
        let s = (title as NSString).size(withAttributes: a)
        (title as NSString).draw(at: NSPoint(x: 42, y: (bounds.height - s.height) / 2), withAttributes: a)
    }
}

// MARK: - 分隔线

final class DividerAtom: AtomBase {
    override func height(forWidth w: CGFloat) -> CGFloat { 29 }
    override func draw(_ dirtyRect: NSRect) {
        drawSelection()
        (selected ? Palette.color("accent") : Palette.color("border-strong")).setFill()
        NSRect(x: 2, y: bounds.midY, width: bounds.width - 4, height: 1).fill()
    }
}

// MARK: - 图片（按显示尺寸解码，§14.8）

final class ImageAtom: AtomBase {
    private var image: NSImage?
    private var loadingKey = ""
    private var placeholder: PlaceholderBar?
    private var caption: NSTextField?
    private var resizing: (side: CGFloat, startX: CGFloat, startW: CGFloat)?
    private var hovering = false { didSet { needsDisplay = true } }
    private var aspect: CGFloat = 0.6

    override func didAttach() {
        rebuild()
        load()
    }

    override func nodeChanged(_ old: JSON) {
        if old["attrs"]["src"] != node["attrs"]["src"] { image = nil; rebuild(); load() }
        caption?.stringValue = node["attrs"]["title"].str
        needsLayout = true
        needsDisplay = true
    }

    private var src: String { node["attrs"]["src"].str }

    private func rebuild() {
        placeholder?.removeFromSuperview(); placeholder = nil
        caption?.removeFromSuperview(); caption = nil
        if src.isEmpty {
            let p = PlaceholderBar(icon: "image", title: tr("editor.image")) { [weak self] in
                guard let self, self.editable else { return }
                self.pickAndUpload(types: ["png", "jpg", "jpeg", "gif", "webp", "heic", "svg", "bmp", "tiff"]) { f in
                    self.setAttrs(["src": JSON("lemon://file/" + f["id"].str), "alt": f["name"]])
                }
            }
            addSubview(p)
            placeholder = p
        } else if !node["attrs"]["title"].str.isEmpty || editable {
            let c = NSTextField(string: node["attrs"]["title"].str)
            c.isBordered = false
            c.drawsBackground = false
            c.font = Theme.font(13)
            c.textColor = Palette.color("text-2")
            c.placeholderString = editable ? tr("editor.captionPlaceholder") : ""
            c.isEditable = editable
            c.focusRingType = .none
            c.target = self
            c.action = #selector(captionChanged)
            addSubview(c)
            caption = c
        }
    }

    @objc private func captionChanged() { setAttrs(["title": JSON(caption?.stringValue ?? "")]) }

    private func displayWidth(_ w: CGFloat) -> CGFloat {
        if let x = node["attrs"]["width"].double, x > 0 { return min(w, CGFloat(x)) }
        if let im = image { return min(w, im.size.width) }
        return w
    }

    override func height(forWidth w: CGFloat) -> CGFloat {
        if src.isEmpty { return 46 }
        let dw = displayWidth(w)
        let h = image.map { dw * $0.size.height / max(1, $0.size.width) } ?? dw * aspect
        return ceil(h) + 10 + (caption != nil ? 26 : 0)
    }

    override func layout() {
        super.layout()
        placeholder?.frame = NSRect(x: 0, y: 4, width: bounds.width, height: 38)
        if let c = caption { c.frame = NSRect(x: imageRect.minX, y: imageRect.maxY + 4, width: max(120, imageRect.width), height: 20) }
    }

    private var imageRect: NSRect {
        let dw = displayWidth(bounds.width)
        let h = image.map { dw * $0.size.height / max(1, $0.size.width) } ?? dw * aspect
        var x: CGFloat = 0
        switch node["attrs"]["align"].string ?? "center" {
        case "left": x = 0
        case "right": x = bounds.width - dw
        default: x = (bounds.width - dw) / 2
        }
        return NSRect(x: x, y: 5, width: dw, height: h)
    }

    private func load() {
        guard !src.isEmpty else { return }
        let key = src + "|" + pageID
        if let im = BitmapCache.shared.get(key) { image = im; return }
        loadingKey = key
        let s = src
        let page = pageID
        Task { [weak self] in
            var path: String?
            if let id = API.fileID(s) { path = try? await API.download(id) } else if let u = URL(string: s), u.scheme?.hasPrefix("http") == true {
                path = await RemoteFiles.fetch(u)
            } else if s.hasPrefix("/") { path = s }
            guard let self, let path, self.loadingKey == key else { return }
            let maxPx = (self.window?.backingScaleFactor ?? 2) * min(1400, max(400, self.bounds.width))
            let cg = await Task.detached { BitmapCache.decode(path: path, maxPixel: maxPx) }.value
            guard let cg else { return }
            let scale = self.window?.backingScaleFactor ?? 2
            // 原始尺寸按点计（解码后的像素除以屏幕倍率）
            var size = NSSize(width: CGFloat(cg.width) / scale, height: CGFloat(cg.height) / scale)
            if let src = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil),
               let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
               let w = props[kCGImagePropertyPixelWidth] as? CGFloat, let h = props[kCGImagePropertyPixelHeight] as? CGFloat, w > 0 {
                size = NSSize(width: w / 2, height: h / 2)
            }
            let im = NSImage(cgImage: cg, size: size)
            BitmapCache.shared.put(key, im, page: page)
            self.image = im
            self.block?.atomResized()
            self.needsDisplay = true
        }
    }

    override func draw(_ dirtyRect: NSRect) {
        guard !src.isEmpty else { return }
        let r = imageRect
        if let im = image {
            NSGraphicsContext.saveGraphicsState()
            NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).addClip()
            im.draw(in: r)
            NSGraphicsContext.restoreGraphicsState()
        } else {
            Palette.color("bg-sunken").setFill()
            NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill()
        }
        if selected {
            Palette.color("accent").setStroke()
            let p = NSBezierPath(roundedRect: r.insetBy(dx: -1, dy: -1), xRadius: 5, yRadius: 5)
            p.lineWidth = 2
            p.stroke()
        }
        if hovering && editable {
            // 左右缩放把手
            for x in [r.minX + 8, r.maxX - 14] {
                let h = NSRect(x: x, y: r.midY - 22, width: 6, height: 44)
                NSColor.black.withAlphaComponent(0.5).setFill()
                NSBezierPath(roundedRect: h, xRadius: 3, yRadius: 3).fill()
            }
        }
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let r = imageRect
        if editable, abs(p.x - r.minX) < 16 || abs(p.x - r.maxX) < 16, p.y > r.minY, p.y < r.maxY {
            resizing = (p.x < r.midX ? -1 : 1, p.x, r.width)
            return
        }
        if event.clickCount == 2, let id = API.fileID(src) {
            LemonNoteApp.delegate?.main?.workbench.openFile(id, name: node["attrs"]["alt"].string ?? "image", newTab: true)
            return
        }
        super.mouseDown(with: event)
    }

    override func mouseDragged(with event: NSEvent) {
        guard let rz = resizing else { return }
        let p = convert(event.locationInWindow, from: nil)
        let w = max(80, min(bounds.width, rz.startW + (p.x - rz.startX) * rz.side * 2))
        node = PM.setAttr(node, "width", JSON(Int(w)))
        block?.atomResized()
        needsDisplay = true
    }

    override func mouseUp(with event: NSEvent) {
        if resizing != nil { resizing = nil; setAttrs(["width": node["attrs"]["width"]]) }
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let m = NSMenu(items: [])
        if let id = API.fileID(src) {
            m.addItem(menuItem(tr("mac.file.preview"), icon: "eye") { LemonNoteApp.delegate?.main?.workbench.openFile(id, name: self.node["attrs"]["alt"].string ?? "image", newTab: true) })
            m.addItem(menuItem(tr("io.download"), icon: "download") { FileActions.saveAs(id, name: self.node["attrs"]["alt"].string ?? "image.png", in: self.window) })
        }
        if editable {
            m.addItem(.separator())
            for (k, l) in [("left", "editor.alignLeft"), ("center", "editor.alignCenter"), ("right", "editor.alignRight")] {
                m.addItem(menuItem(tr(l), icon: "align-" + k, checked: (node["attrs"]["align"].string ?? "center") == k) { self.setAttrs(["align": JSON(k)]) })
            }
            m.addItem(menuItem(tr("mac.image.original"), icon: "expand") { self.setAttrs(["width": .null]) })
            m.addItem(menuItem(tr("mac.image.replace"), icon: "refresh") {
                self.pickAndUpload(types: ["png", "jpg", "jpeg", "gif", "webp", "heic"]) { f in self.setAttrs(["src": JSON("lemon://file/" + f["id"].str), "alt": f["name"]]) }
            })
        }
        return m
    }

    override func releaseResources() {
        image = nil
        loadingKey = ""
    }
}

/// 网络图片（书签、外链图片）取到缓存目录。
enum RemoteFiles {
    static func fetch(_ u: URL) async -> String? {
        let dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("LemonNoteDesktop/remote")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let name = String(u.absoluteString.hashValue, radix: 16) + "." + (u.pathExtension.isEmpty ? "img" : u.pathExtension)
        let dst = dir.appendingPathComponent(name)
        if FileManager.default.fileExists(atPath: dst.path) { return dst.path }
        guard let (tmp, resp) = try? await URLSession.shared.download(from: u), (resp as? HTTPURLResponse)?.statusCode ?? 200 < 400 else { return nil }
        try? FileManager.default.moveItem(at: tmp, to: dst)
        return dst.path
    }
}

/// 附件的常用动作。
enum FileActions {
    static func saveAs(_ id: String, name: String, in window: NSWindow?) {
        let p = NSSavePanel()
        p.nameFieldStringValue = name
        guard p.runModal() == .OK, let u = p.url else { return }
        Task {
            do { _ = try await API.download(id, to: u.path); Toast.success(tr("mac.file.saved"), in: window) } catch { Toast.error(error, in: window) }
        }
    }
}

// MARK: - 文件

final class FileAtom: AtomBase {
    private var hovering = false { didSet { needsDisplay = true } }
    private var placeholder: PlaceholderBar?

    override func didAttach() { rebuild() }
    override func nodeChanged(_ old: JSON) { rebuild(); needsDisplay = true }

    private func rebuild() {
        placeholder?.removeFromSuperview(); placeholder = nil
        if node["attrs"]["src"].str.isEmpty {
            let p = PlaceholderBar(icon: "paperclip", title: tr("editor.file")) { [weak self] in
                guard let self, self.editable else { return }
                self.pickAndUpload(types: []) { f in self.setAttrs(["src": JSON("lemon://file/" + f["id"].str), "name": f["name"], "size": f["size"], "mime": f["mime"]]) }
            }
            addSubview(p)
            placeholder = p
        }
    }

    override func height(forWidth w: CGFloat) -> CGFloat { node["attrs"]["src"].str.isEmpty ? 46 : 36 }
    override func layout() { super.layout(); placeholder?.frame = NSRect(x: 0, y: 4, width: bounds.width, height: 38) }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func draw(_ dirtyRect: NSRect) {
        guard placeholder == nil, let ctx = NSGraphicsContext.current?.cgContext else { return }
        if hovering || selected { (selected ? Palette.color("accent-soft") : Palette.color("bg-hover")).setFill(); NSBezierPath(roundedRect: bounds.insetBy(dx: 0, dy: 2), xRadius: 4, yRadius: 4).fill() }
        let name = node["attrs"]["name"].string ?? "file"
        Icons.draw(Icons.fileIcon(name), in: NSRect(x: 6, y: (bounds.height - 18) / 2, width: 18, height: 18), color: Palette.color("text-2"), ctx: ctx)
        let a: [NSAttributedString.Key: Any] = [.font: Theme.contentFont(15), .foregroundColor: Palette.color("text")]
        let s = (name as NSString).size(withAttributes: a)
        (name as NSString).draw(at: NSPoint(x: 32, y: (bounds.height - s.height) / 2), withAttributes: a)
        let size = Fmt.size(node["attrs"]["size"].double ?? 0)
        let sa: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text-3")]
        (size as NSString).draw(at: NSPoint(x: 40 + s.width, y: (bounds.height - 15) / 2), withAttributes: sa)
    }

    override func click(_ event: NSEvent) {
        guard event.clickCount == 2 || !editable, let id = API.fileID(node["attrs"]["src"].str) else { return }
        LemonNoteApp.delegate?.main?.workbench.openFile(id, name: node["attrs"]["name"].string ?? "file", newTab: true)
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        guard let id = API.fileID(node["attrs"]["src"].str) else { return nil }
        let name = node["attrs"]["name"].string ?? "file"
        return NSMenu(items: [
            menuItem(tr("mac.file.preview"), icon: "eye") { LemonNoteApp.delegate?.main?.workbench.openFile(id, name: name, newTab: true) },
            menuItem(tr("mac.file.openDefault"), icon: "external-link") { Task { if let p = try? await API.download(id) { NSWorkspace.shared.open(URL(fileURLWithPath: p)) } } },
            menuItem(tr("io.download"), icon: "download") { FileActions.saveAs(id, name: name, in: self.window) },
        ])
    }
}

// MARK: - 音视频（AVKit；点播放才建播放器，不常驻内存）

final class MediaAtom: AtomBase {
    private var player: AVPlayerView?
    private var placeholder: PlaceholderBar?
    private var isAudio: Bool { PM.type(node) == "audio" }

    override func didAttach() { rebuild() }
    override func nodeChanged(_ old: JSON) { if old["attrs"]["src"] != node["attrs"]["src"] { releaseResources(); rebuild() } }

    private func rebuild() {
        placeholder?.removeFromSuperview(); placeholder = nil
        if node["attrs"]["src"].str.isEmpty {
            let p = PlaceholderBar(icon: isAudio ? "audio" : "video", title: tr(isAudio ? "editor.audio" : "editor.video")) { [weak self] in
                guard let self, self.editable else { return }
                self.pickAndUpload(types: self.isAudio ? ["mp3", "m4a", "wav", "aac", "flac", "ogg"] : ["mp4", "mov", "m4v", "webm"]) { f in self.setAttrs(["src": JSON("lemon://file/" + f["id"].str), "title": f["name"]]) }
            }
            addSubview(p)
            placeholder = p
        }
    }

    override func height(forWidth w: CGFloat) -> CGFloat {
        if node["attrs"]["src"].str.isEmpty { return 46 }
        return isAudio ? 54 : (w * 9 / 16).rounded() + 8
    }

    override func layout() {
        super.layout()
        placeholder?.frame = NSRect(x: 0, y: 4, width: bounds.width, height: 38)
        player?.frame = bounds.insetBy(dx: 0, dy: 4)
    }

    override func draw(_ dirtyRect: NSRect) {
        guard placeholder == nil, player == nil, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let r = bounds.insetBy(dx: 0, dy: 4)
        (isAudio ? Palette.color("bg-sunken") : NSColor.black.withAlphaComponent(0.85)).setFill()
        NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill()
        let c: NSColor = isAudio ? Palette.color("text-2") : .white
        let play = NSRect(x: isAudio ? 14 : r.midX - 22, y: r.midY - (isAudio ? 12 : 22), width: isAudio ? 24 : 44, height: isAudio ? 24 : 44)
        let p = NSBezierPath()
        p.move(to: NSPoint(x: play.minX + play.width * 0.3, y: play.minY + play.height * 0.2))
        p.line(to: NSPoint(x: play.minX + play.width * 0.3, y: play.maxY - play.height * 0.2))
        p.line(to: NSPoint(x: play.maxX - play.width * 0.15, y: play.midY))
        p.close()
        c.setFill(); p.fill()
        let title = node["attrs"]["title"].string ?? ""
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: c]
        (title as NSString).draw(at: NSPoint(x: isAudio ? 48 : r.minX + 12, y: isAudio ? r.midY - 8 : r.maxY - 26), withAttributes: a)
        _ = ctx
    }

    override func click(_ event: NSEvent) {
        guard player == nil, let id = API.fileID(node["attrs"]["src"].str) ?? (node["attrs"]["src"].str.hasPrefix("http") ? "" : nil) else { return }
        Task {
            var url: URL?
            if id.isEmpty { url = URL(string: node["attrs"]["src"].str) } else if let p = try? await API.download(id) { url = URL(fileURLWithPath: p) }
            guard let url else { return }
            let v = AVPlayerView()
            v.controlsStyle = .inline
            v.player = AVPlayer(url: url)
            addSubview(v)
            player = v
            needsLayout = true
            v.player?.play()
            ResourceCounter.shared.inc("media_player")
        }
    }

    override func releaseResources() {
        if let p = player {
            p.player?.pause()
            p.player = nil
            p.removeFromSuperview()
            player = nil
            ResourceCounter.shared.dec("media_player")
        }
    }
}

// MARK: - 网页书签与嵌入（不嵌 WebView：卡片 + 在浏览器中打开）

class LinkCardAtom: AtomBase {
    var field: NSTextField?
    var hovering = false { didSet { needsDisplay = true } }

    override func didAttach() { rebuild() }
    override func nodeChanged(_ old: JSON) { rebuild(); needsDisplay = true }

    func rebuild() {
        field?.removeFromSuperview(); field = nil
        if node["attrs"]["url"].str.isEmpty && editable {
            let f = NSTextField.input("", placeholder: tr("mac.bookmark.urlPlaceholder"))
            f.target = self
            f.action = #selector(submit)
            addSubview(f)
            field = f
        }
    }

    @objc func submit() {
        var u = field?.stringValue.trimmingCharacters(in: .whitespaces) ?? ""
        guard !u.isEmpty else { return }
        if !u.contains("://") { u = "https://" + u }
        setAttrs(["url": JSON(u)])
        fetchMeta(u)
    }

    func fetchMeta(_ u: String) {}

    override func openEditor() { if let f = field { window?.makeFirstResponder(f) } }

    override func layout() { super.layout(); field?.frame = NSRect(x: 0, y: 8, width: min(bounds.width, 480), height: 26) }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func click(_ event: NSEvent) {
        if let u = URL(string: node["attrs"]["url"].str), !node["attrs"]["url"].str.isEmpty, event.clickCount == 2 || !editable { NSWorkspace.shared.open(u) }
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let url = node["attrs"]["url"].str
        guard !url.isEmpty else { return nil }
        return NSMenu(items: [
            menuItem(tr("mac.link.openBrowser"), icon: "external-link") { if let u = URL(string: url) { NSWorkspace.shared.open(u) } },
            menuItem(tr("page.copyLink"), icon: "link") { Clipboard.copy(url) },
        ])
    }

    func host(_ u: String) -> String { URL(string: u)?.host ?? u }
}

final class BookmarkAtom: LinkCardAtom {
    override func didAttach() {
        super.didAttach()
        if !node["attrs"]["url"].str.isEmpty && node["attrs"]["title"].str.isEmpty && editable { fetchMeta(node["attrs"]["url"].str) }
    }

    override func fetchMeta(_ u: String) {
        Task {
            guard let r = try? await API.post("/api/unfurl", ["url": JSON(u)]) else { return }
            setAttrs(["title": JSON(r["title"].str), "description": JSON(r["description"].str), "image": JSON(r["image"].str)])
        }
    }

    override func height(forWidth w: CGFloat) -> CGFloat { node["attrs"]["url"].str.isEmpty ? 42 : 96 }

    override func draw(_ dirtyRect: NSRect) {
        let url = node["attrs"]["url"].str
        guard !url.isEmpty, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let r = bounds.insetBy(dx: 0, dy: 4)
        (hovering ? Palette.color("bg-hover") : Palette.color("bg")).setFill()
        let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6)
        p.fill()
        (selected ? Palette.color("accent") : Palette.color("border")).setStroke()
        p.lineWidth = 1
        p.stroke()
        let title = node["attrs"]["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? host(url)
        let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
        (title as NSString).draw(in: NSRect(x: r.minX + 14, y: r.minY + 12, width: r.width - 28, height: 20), withAttributes: ta)
        let da: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3"), .paragraphStyle: truncating]
        (node["attrs"]["description"].str as NSString).draw(in: NSRect(x: r.minX + 14, y: r.minY + 34, width: r.width - 28, height: 18), withAttributes: da)
        Icons.draw("globe", in: NSRect(x: r.minX + 14, y: r.maxY - 24, width: 13, height: 13), color: Palette.color("text-2"), ctx: ctx)
        let ua: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-2"), .paragraphStyle: truncating]
        (url as NSString).draw(in: NSRect(x: r.minX + 32, y: r.maxY - 26, width: r.width - 46, height: 18), withAttributes: ua)
    }
}

final class EmbedAtom: LinkCardAtom {
    override func height(forWidth w: CGFloat) -> CGFloat { node["attrs"]["url"].str.isEmpty ? 42 : 64 }

    override func draw(_ dirtyRect: NSRect) {
        let url = node["attrs"]["url"].str
        guard !url.isEmpty, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let r = bounds.insetBy(dx: 0, dy: 4)
        Palette.color("bg-sunken").setFill()
        NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill()
        Icons.draw("globe", in: NSRect(x: r.minX + 14, y: r.midY - 10, width: 20, height: 20), color: Palette.color("text-2"), ctx: ctx)
        let ta: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
        (host(url) as NSString).draw(in: NSRect(x: r.minX + 44, y: r.minY + 10, width: r.width - 180, height: 20), withAttributes: ta)
        let ua: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3"), .paragraphStyle: truncating]
        (url as NSString).draw(in: NSRect(x: r.minX + 44, y: r.minY + 30, width: r.width - 180, height: 18), withAttributes: ua)
        let open = tr("mac.link.openBrowser")
        let oa: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("accent")]
        let s = (open as NSString).size(withAttributes: oa)
        (open as NSString).draw(at: NSPoint(x: r.maxX - s.width - 16, y: r.midY - s.height / 2), withAttributes: oa)
    }

    override func click(_ event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if p.x > bounds.width - 140, let u = URL(string: node["attrs"]["url"].str) { NSWorkspace.shared.open(u); return }
        super.click(event)
    }
}

// MARK: - 页面链接与子页面

final class PageRefAtom: AtomBase {
    private var hovering = false { didSet { needsDisplay = true } }
    private var pageRef: String { node["attrs"]["pageId"].str }

    override func height(forWidth w: CGFloat) -> CGFloat { 32 }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if hovering || selected { (selected ? Palette.color("accent-soft") : Palette.color("bg-hover")).setFill(); NSBezierPath(roundedRect: bounds.insetBy(dx: 0, dy: 1), xRadius: 4, yRadius: 4).fill() }
        let m = Workspaces.shared.session?.meta(pageRef)
        let isLink = PM.type(node) == "linkToPage"
        PageIconView.drawIcon(m?.icon.isEmpty == false ? m!.icon : (m?.isDatabase == true ? "database" : "page"), in: NSRect(x: 4, y: (bounds.height - 20) / 2, width: 20, height: 20), color: Palette.color("text-2"), ctx: ctx)
        if isLink {
            Icons.draw("arrow-up-right", in: NSRect(x: 16, y: bounds.height / 2 + 1, width: 9, height: 9), color: Palette.color("text-2"), ctx: ctx, lineWidth: 2.2)
        }
        let title = pageRef.isEmpty ? tr("share.noAccess") : (m?.displayTitle ?? node["attrs"]["title"].string ?? tr("common.untitled"))
        let a: [NSAttributedString.Key: Any] = [.font: Theme.contentFont(Theme.contentSize, weight: .medium), .foregroundColor: Palette.color("text"),
                                                .underlineStyle: NSUnderlineStyle.single.rawValue, .underlineColor: Palette.color("border-strong")]
        let s = (title as NSString).size(withAttributes: a)
        (title as NSString).draw(at: NSPoint(x: 32, y: (bounds.height - s.height) / 2), withAttributes: a)
    }

    override func click(_ event: NSEvent) {
        guard !pageRef.isEmpty else { return }
        block?.ctx?.openPage(pageRef, newTab: event.modifierFlags.contains(.command))
    }
}

// MARK: - 目录与面包屑

final class TocAtom: AtomBase {
    private var items: [(Int, String, String)] = []

    private func refresh() {
        items = (block?.ctx as? PageEditorView)?.headings() ?? []
    }

    override func height(forWidth w: CGFloat) -> CGFloat {
        refresh()
        return max(28, CGFloat(items.count) * 26 + 8)
    }

    override func draw(_ dirtyRect: NSRect) {
        drawSelection()
        if items.isEmpty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text-3")]
            (tr("mac.toc.empty") as NSString).draw(at: NSPoint(x: 4, y: 6), withAttributes: a)
            return
        }
        for (i, (l, t, _)) in items.enumerated() {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.contentFont(14), .foregroundColor: Palette.color("text-2"), .underlineStyle: NSUnderlineStyle.single.rawValue,
                                                    .underlineColor: Palette.color("border")]
            (t as NSString).draw(at: NSPoint(x: 4 + CGFloat(l - 1) * 22, y: 4 + CGFloat(i) * 26 + 3), withAttributes: a)
        }
    }

    override func click(_ event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let i = Int((p.y - 4) / 26)
        if let it = items[safe: i] { (block?.ctx as? PageEditorView)?.reveal(block: it.2, flash: true) }
    }
}

final class BreadcrumbAtom: AtomBase {
    override func height(forWidth w: CGFloat) -> CGFloat { 30 }
    override func draw(_ dirtyRect: NSRect) {
        drawSelection()
        guard let s = Workspaces.shared.session else { return }
        var chain: [PageMeta] = []
        var p = pageID
        while let m = s.meta(p) { chain.insert(m, at: 0); p = m.parentID; if p.isEmpty || chain.count > 20 { break } }
        let text = chain.map { $0.displayTitle }.joined(separator: "  /  ")
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text-2"), .paragraphStyle: truncating]
        (text as NSString).draw(in: NSRect(x: 4, y: 6, width: bounds.width - 8, height: 20), withAttributes: a)
    }
}

final class UnknownAtom: AtomBase {
    override func height(forWidth w: CGFloat) -> CGFloat { 30 }
    override func draw(_ dirtyRect: NSRect) {
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
        (("<" + PM.type(node) + ">") as NSString).draw(at: NSPoint(x: 4, y: 6), withAttributes: a)
    }
}

// MARK: - 代码语言选择

enum CodeLanguageMenu {
    static let languages = ["", "bash", "c", "cpp", "csharp", "css", "dart", "diff", "dockerfile", "go", "graphql", "html", "java", "javascript", "json", "kotlin", "lua",
                            "markdown", "objectivec", "perl", "php", "powershell", "python", "r", "ruby", "rust", "scala", "scss", "shell", "sql", "swift", "toml",
                            "typescript", "xml", "yaml"]
    static func show(from view: NSView, at rect: NSRect, _ pick: @escaping (String) -> Void) {
        let m = NSMenu(items: languages.map { l in menuItem(l.isEmpty ? "Plain Text" : l) { pick(l) } })
        m.popUp(positioning: nil, at: NSPoint(x: rect.minX, y: rect.maxY), in: view)
    }
}
