import AVFoundation
import LemonNoteShared
import PhotosUI
import UIKit

/// 块级原子节点的原生视图（spec §5.2：图片、文件、视频音频、书签、嵌入、分隔线、子页面、页面链接、内嵌数据库、公式、
/// Mermaid、Graphviz、图表、思维导图、白板、目录、面包屑）。重内容照核心的 Scene 画（§12、§19.3）。
class AtomView: UIView {
    var node: JSON
    let blockID: String
    let path: [Int]
    weak var editor: EditorController?
    let editable: Bool

    init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        self.node = node
        self.blockID = blockID
        self.path = path
        self.editor = editor
        self.editable = editable
        super.init(frame: .zero)
        ResourceCounter.inc("view.atom")
        let lp = UILongPressGestureRecognizer(target: self, action: #selector(longPress(_:)))
        addGestureRecognizer(lp)
    }

    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.dec("view.atom") }

    var attrs: JSON { node["attrs"] }

    func update(node n: JSON, block: BlockDoc) {
        if n != node { node = n; refresh() }
    }

    func refresh() {}
    func releaseResources() {}

    @objc private func longPress(_ g: UILongPressGestureRecognizer) {
        guard g.state == .began, let e = editor, let host = parentViewController else { return }
        let items = e.blockMenu(blockID) + extraMenu()
        let menu = Menus.build(items)
        // 用操作表呈现长按菜单
        let a = UIAlertController(title: nil, message: nil, preferredStyle: .actionSheet)
        func add(_ els: [UIMenuElement]) {
            for el in els {
                if let m = el as? UIMenu { add(m.children); continue }
                guard let act = el as? UIAction else { continue }
                a.addAction(UIAlertAction(title: act.title, style: act.attributes.contains(.destructive) ? .destructive : .default) { _ in
                    act.performWithSender(nil, target: nil)
                })
            }
        }
        add(menu.children)
        a.addAction(UIAlertAction(title: tr("common.cancel"), style: .cancel))
        a.popoverPresentationController?.sourceView = self
        a.popoverPresentationController?.sourceRect = CGRect(x: g.location(in: self).x, y: g.location(in: self).y, width: 1, height: 1)
        host.present(a, animated: true)
    }

    /// 子类附加的长按菜单项。
    func extraMenu() -> [MenuItem] { [] }

    func setAttrs(_ a: JSON) { editor?.setAttrs(blockID: blockID, path: path, attrs: a) }

    static func make(for n: JSON, nodeType: String, block: BlockDoc, path: [Int], editor: EditorController?, editable: Bool) -> AtomView {
        let args = (n, block.id, path, editor, editable)
        switch nodeType {
        case "horizontalRule": return DividerAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "image": return ImageAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "fileBlock", "video", "audio": return FileAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "bookmark", "embed": return BookmarkAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "childPage", "linkToPage": return PageLinkAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "childDatabase": return DatabaseAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "mathBlock", "mermaid", "graphviz", "chart", "mindmap", "whiteboard":
            return SceneAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "tableOfContents": return TocAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "breadcrumb": return BreadcrumbAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "table": return TableAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        case "syncedRef": return SyncedRefAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        default: return UnknownAtom(node: args.0, blockID: args.1, path: args.2, editor: args.3, editable: args.4)
        }
    }
}

/// 卡片样式（文件、书签、页面链接等共用）。
func cardRow(icon: String, title: String, sub: String?, trailing: String? = nil) -> UIView {
    let v = UIView()
    v.backgroundColor = .clear
    v.layer.cornerRadius = 6
    v.layer.borderWidth = 1
    v.layer.borderColor = C.border.cgColor
    let iv = UIImageView(image: Icon.image(icon, size: 20))
    iv.tintColor = C.text2
    iv.setContentHuggingPriority(.required, for: .horizontal)
    let t = UILabel(title, font: Theme.shared.ui(15, .medium), color: C.text, lines: 2)
    let s = UILabel(sub ?? "", font: Theme.shared.ui(13), color: C.text3, lines: 2)
    s.isHidden = (sub ?? "").isEmpty
    var views: [UIView] = [iv, vstack([t, s], spacing: 2)]
    if let trailing {
        let tr = UIImageView(image: Icon.image(trailing, size: 16))
        tr.tintColor = C.text3
        tr.setContentHuggingPriority(.required, for: .horizontal)
        views.append(tr)
    }
    let row = hstack(views, spacing: 10)
    v.addSubview(row)
    row.pin(to: v, insets: UIEdgeInsets(top: 10, left: 12, bottom: 10, right: 12))
    v.isUserInteractionEnabled = false
    return v
}

final class DividerAtom: AtomView {
    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        let line = UIView()
        line.backgroundColor = C.border
        addSubview(line)
        line.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            heightAnchor.constraint(equalToConstant: 22),
            line.leadingAnchor.constraint(equalTo: leadingAnchor), line.trailingAnchor.constraint(equalTo: trailingAnchor),
            line.centerYAnchor.constraint(equalTo: centerYAnchor), line.heightAnchor.constraint(equalToConstant: 1),
        ])
        isAccessibilityElement = true
        accessibilityLabel = tr("editor.divider")
    }
    required init?(coder: NSCoder) { fatalError() }
}

/// 图片：按显示尺寸解码（§14.8），点开原生预览；空图片块显示上传入口。
final class ImageAtom: AtomView {
    private let imageView = UIImageView()
    private let caption = UILabel()
    private var aspect: NSLayoutConstraint?
    private let uploadButton = UIButton(type: .system)
    private var loadedKey = ""

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        imageView.contentMode = .scaleAspectFit
        imageView.clipsToBounds = true
        imageView.layer.cornerRadius = 4
        imageView.backgroundColor = C.bgSoft
        imageView.isUserInteractionEnabled = true
        imageView.addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(open)))
        caption.font = Theme.shared.ui(13)
        caption.textColor = C.text3
        caption.numberOfLines = 0
        caption.textAlignment = .center
        var cfg = UIButton.Configuration.gray()
        cfg.image = Icon.image("image", size: 18)
        cfg.imagePadding = 8
        cfg.title = tr("ios.image.upload")
        uploadButton.configuration = cfg
        uploadButton.addAction(UIAction { [weak self] _ in self?.upload() }, for: .touchUpInside)
        let s = vstack([imageView, caption, uploadButton], spacing: 4)
        addSubview(s)
        s.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
        refresh()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func refresh() {
        let src = attrs["src"].str
        let empty = src.isEmpty
        imageView.isHidden = empty
        uploadButton.isHidden = !empty || !editable
        let cap = attrs["alt"].string ?? attrs["title"].str
        caption.text = cap
        caption.isHidden = cap.isEmpty
        accessibilityLabel = cap.isEmpty ? tr("editor.image") : cap
        aspect?.isActive = false
        let w = attrs["width"].double.map { CGFloat($0) }
        let h = attrs["height"].double.map { CGFloat($0) }
        let ratio: CGFloat = (w != nil && h != nil && w! > 0) ? h! / w! : 0.6
        aspect = imageView.heightAnchor.constraint(equalTo: imageView.widthAnchor, multiplier: min(2.5, max(0.15, ratio)))
        aspect?.priority = .defaultHigh
        aspect?.isActive = !empty
        load()
    }

    private func load() {
        let src = attrs["src"].str
        guard !src.isEmpty, loadedKey != src, let s = Session.current else { return }
        loadedKey = src
        let width = max(200, (superview?.bounds.width ?? 360)) * UIScreen.main.scale
        if let fid = fileID(fromSrc: src) {
            Task { [weak self] in
                let img = await ImageLoader.shared.image(ws: s.wsID, fileID: fid, maxPixel: width, owner: self?.editor?.pageID)
                guard let self, self.loadedKey == src, let img else { return }
                self.imageView.image = img
                self.imageView.backgroundColor = .clear
                if self.attrs["height"].isNull, img.size.width > 0 {
                    self.aspect?.isActive = false
                    self.aspect = self.imageView.heightAnchor.constraint(equalTo: self.imageView.widthAnchor, multiplier: min(2.5, img.size.height / img.size.width))
                    self.aspect?.priority = .defaultHigh
                    self.aspect?.isActive = true
                    self.editor?.relayout()
                }
            }
        } else if src.hasPrefix("data:"), let comma = src.firstIndex(of: ","), let d = Data(base64Encoded: String(src[src.index(after: comma)...])) {
            imageView.image = UIImage(data: d)
        } else {
            // 外部图片地址：不在应用里联网加载外部内容，点开用浏览器
            imageView.image = Icon.image("external-link", size: 28)
            imageView.contentMode = .center
        }
    }

    override func releaseResources() {
        imageView.image = nil
        loadedKey = ""
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil { load() }
    }

    @objc private func open() {
        let src = attrs["src"].str
        guard let host = parentViewController, let s = Session.current else { return }
        if let fid = fileID(fromSrc: src) {
            Task { await Attachments.preview(from: host, ws: s.wsID, fileID: fid, name: attrs["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "image.png") }
        } else if let u = URL(string: src), u.scheme?.hasPrefix("http") == true {
            UIApplication.shared.open(u)
        }
    }

    private func upload() {
        editor?.pickMedia(replacing: (blockID, path))
    }

    override func extraMenu() -> [MenuItem] {
        guard editable else { return [] }
        return [
            .item(tr("ios.image.replace"), "image") { [weak self] in self?.upload() },
            .item(tr("editor.captionPlaceholder"), "text") { [weak self] in
                guard let self, let host = self.parentViewController else { return }
                Task {
                    if let t = await Dialog.prompt(host, title: tr("editor.captionPlaceholder"), text: self.attrs["alt"].str) { self.setAttrs(["alt": JSON(t)]) }
                }
            },
            .sub(tr("editor.alignLeft"), "align-left", [
                .item(tr("editor.alignLeft"), "align-left") { [weak self] in self?.setAttrs(["align": "left"]) },
                .item(tr("editor.alignCenter"), "align-center") { [weak self] in self?.setAttrs(["align": "center"]) },
                .item(tr("editor.alignRight"), "align-right") { [weak self] in self?.setAttrs(["align": "right"]) },
            ]),
        ]
    }
}

/// 文件、视频、音频：卡片，点开原生预览（QuickLook，音视频可直接播放）；空块显示上传入口。
final class FileAtom: AtomView {
    private var card: UIView?

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(open)))
        refresh()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func refresh() {
        card?.removeFromSuperview()
        let type = node["type"].str
        let src = attrs["src"].str
        let icon = type == "video" ? "video" : type == "audio" ? "audio" : FileKinds.icon(attrs["name"].str, mime: attrs["mime"].str)
        let name = attrs["name"].string ?? attrs["title"].string ?? (src.isEmpty ? "" : (src as NSString).lastPathComponent)
        let c: UIView
        if src.isEmpty {
            c = cardRow(icon: icon, title: tr(type == "video" ? "editor.video" : type == "audio" ? "editor.audio" : "editor.file"),
                        sub: editable ? tr("ios.file.tap_upload") : nil, trailing: "upload")
        } else {
            let size = attrs["size"].double.map { TimeText.size($0) }
            c = cardRow(icon: icon, title: name.isEmpty ? tr("editor.file") : name, sub: size, trailing: type == "fileBlock" ? "eye" : "arrow-right")
        }
        addSubview(c)
        c.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
        card = c
        isAccessibilityElement = true
        accessibilityLabel = name
        accessibilityTraits = .button
    }

    @objc private func open() {
        let src = attrs["src"].str
        guard let host = parentViewController, let s = Session.current else { return }
        if src.isEmpty {
            if editable { editor?.pickFile(replacing: (blockID, path)) }
            return
        }
        if let fid = fileID(fromSrc: src) {
            let name = attrs["name"].string ?? attrs["title"].string ?? (node["type"].str == "video" ? "video.mp4" : node["type"].str == "audio" ? "audio.m4a" : "file")
            Task { await Attachments.preview(from: host, ws: s.wsID, fileID: fid, name: name) }
        } else if let u = URL(string: src) {
            UIApplication.shared.open(u)
        }
    }

    override func extraMenu() -> [MenuItem] {
        guard editable else { return [] }
        return [.item(tr("ios.file.replace"), "upload") { [weak self] in
            guard let self else { return }
            self.editor?.pickFile(replacing: (self.blockID, self.path))
        }]
    }
}

/// 网页书签与嵌入网页：卡片（标题、摘要、地址），点开用浏览器（§1 唯一例外：用户主动打开外部链接）。
final class BookmarkAtom: AtomView {
    private var card: UIView?

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(open)))
        refresh()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func refresh() {
        card?.removeFromSuperview()
        let url = attrs["url"].str
        let isEmbed = node["type"].str == "embed"
        let c: UIView
        if url.isEmpty {
            c = cardRow(icon: isEmbed ? "globe" : "bookmark", title: tr(isEmbed ? "editor.embed" : "editor.bookmark"), sub: editable ? tr("ios.bookmark.tap_url") : nil, trailing: "link")
        } else {
            let title = attrs["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? URL(string: url)?.host ?? url
            let desc = [attrs["description"].str, url].filter { !$0.isEmpty }.joined(separator: "\n")
            c = cardRow(icon: isEmbed ? "globe" : "bookmark", title: title, sub: desc, trailing: "external-link")
        }
        addSubview(c)
        c.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
        card = c
        isAccessibilityElement = true
        accessibilityLabel = url
        accessibilityTraits = .link
    }

    @objc private func open() {
        let url = attrs["url"].str
        if url.isEmpty {
            guard editable, let host = parentViewController, let s = Session.current else { return }
            Task {
                guard let u = await Dialog.prompt(host, title: tr("editor.linkPlaceholder"), placeholder: "https://", keyboard: .URL), !u.isEmpty else { return }
                let full = u.contains("://") ? u : "https://" + u
                var a: JSON = ["url": JSON(full)]
                if node["type"].str == "bookmark", let r = try? await s.post("/api/unfurl", ["url": JSON(full)]) {
                    a["title"] = r["title"]; a["description"] = r["description"]; a["image"] = r["image"]
                }
                setAttrs(a)
            }
            return
        }
        if let u = URL(string: url) { UIApplication.shared.open(u) }
    }
}

/// 子页面、页面链接：图标 + 标题，点开页面。
final class PageLinkAtom: AtomView {
    private let icon = PageIconView()
    private let title = UILabel()

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        icon.size = 20
        icon.setContentHuggingPriority(.required, for: .horizontal)
        title.font = Theme.shared.content(Theme.shared.bodySize(), weight: .medium)
        title.textColor = C.text
        let arrow = UIImageView(image: Icon.image("arrow-up-right", size: 14))
        arrow.tintColor = C.text3
        arrow.setContentHuggingPriority(.required, for: .horizontal)
        let row = hstack(node["type"].str == "linkToPage" ? [arrow, icon, title, Spacer()] : [icon, title, Spacer()], spacing: 8)
        addSubview(row)
        row.pin(to: self, insets: UIEdgeInsets(top: 6, left: 0, bottom: 6, right: 0))
        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(open)))
        accessibilityTraits = .link
        isAccessibilityElement = true
        refresh()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func refresh() {
        let pid = attrs["pageId"].str
        if let p = Session.current?.pages[pid] {
            icon.set(p.icon, kind: p.kind)
            title.text = p.displayTitle
        } else {
            icon.set(nil)
            title.text = tr("common.loading")
            Task { [weak self] in
                guard let s = Session.current, let r = try? await s.get("/api/pages/\(pid)") else {
                    self?.title.text = tr("share.noAccessOrDeleted")
                    self?.title.textColor = C.text3
                    return
                }
                s.upsert(json: r["page"])
                self?.icon.set(r["page"]["icon"].str, kind: r["page"]["kind"].string ?? "page")
                self?.title.text = PageMeta(r["page"]).displayTitle
            }
        }
        title.attributedText = NSAttributedString(string: title.text ?? "", attributes: [.underlineStyle: NSUnderlineStyle.single.rawValue, .underlineColor: C.borderStrong])
        accessibilityLabel = title.text
    }

    @objc private func open() {
        let pid = attrs["pageId"].str
        if !pid.isEmpty { Router.open(pid) }
    }
}

/// 同步块引用：显示来源，点开来源页面。
final class SyncedRefAtom: AtomView {
    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        let c = cardRow(icon: "refresh", title: tr("ios.synced.ref"), sub: attrs["sourceId"].str, trailing: nil)
        addSubview(c)
        c.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
    }
    required init?(coder: NSCoder) { fatalError() }
}

/// 目录：页面里的标题，点击滚动到那里。
final class TocAtom: AtomView {
    private let stack = vstack([], spacing: 2)

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        addSubview(stack)
        stack.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
        refresh()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func refresh() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let items = DocModel.outline(editor?.blocks ?? [])
        if items.isEmpty {
            stack.addArrangedSubview(UILabel(tr("editor.toc"), font: Theme.shared.ui(14), color: C.text3))
        }
        for it in items {
            let b = UIButton(type: .system)
            b.contentHorizontalAlignment = .leading
            b.setTitle(it.text.isEmpty ? tr("common.untitled") : it.text, for: .normal)
            b.titleLabel?.font = Theme.shared.ui(14)
            b.tintColor = C.text2
            b.contentEdgeInsets = UIEdgeInsets(top: 2, left: CGFloat(it.level - 1) * 16, bottom: 2, right: 0)
            let id = it.id
            b.addAction(UIAction { [weak self] _ in self?.editor?.scrollTo(block: id) }, for: .touchUpInside)
            stack.addArrangedSubview(b)
        }
    }

    override func update(node n: JSON, block: BlockDoc) {
        node = n
        refresh()
    }
}

/// 面包屑：当前页面的上级路径。
final class BreadcrumbAtom: AtomView {
    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        let pid = editor?.pageID ?? ""
        let t = Session.current?.pathText(pid) ?? ""
        let l = UILabel(t.isEmpty ? (Session.current?.pages[pid]?.displayTitle ?? "") : t + " / " + (Session.current?.pages[pid]?.displayTitle ?? ""), font: Theme.shared.ui(14), color: C.text2, lines: 2)
        addSubview(l)
        l.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
    }
    required init?(coder: NSCoder) { fatalError() }
}

final class UnknownAtom: AtomView {
    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        let l = UILabel(node["type"].str, font: Theme.shared.mono(12), color: C.text3)
        addSubview(l)
        l.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
    }
    required init?(coder: NSCoder) { fatalError() }
}

/// 表格：单元格是文字叶子，横向可滚动（手机上表格横向滚动）。
final class TableAtom: AtomView {
    private let scroll = UIScrollView()
    private let grid = UIStackView()
    private var heightC: NSLayoutConstraint?

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        scroll.showsHorizontalScrollIndicator = true
        addSubview(scroll)
        scroll.pin(to: self, insets: UIEdgeInsets(top: 4, left: 0, bottom: 4, right: 0))
        grid.axis = .vertical
        grid.spacing = 0
        scroll.addSubview(grid)
        grid.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            grid.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            grid.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            grid.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            grid.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
            grid.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError() }

    /// 由 BlockCell 调用：建出单元格的文本视图并登记到单元格的叶子表。
    func build(leaves: [TextLeaf], register: (Int, LeafTextView) -> Void, style: (TextLeaf) -> LeafStyle) {
        grid.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let rows = node["content"].arrayValue
        for (ri, row) in rows.enumerated() {
            let r = UIStackView()
            r.axis = .horizontal
            r.alignment = .fill
            r.spacing = 0
            for (ci, cell) in row["content"].arrayValue.enumerated() {
                let header = cell["type"].str == "tableHeader" || ri == 0
                let box = UIView()
                box.layer.borderWidth = 0.5
                box.layer.borderColor = C.border.cgColor
                box.backgroundColor = header ? C.bgSoft : .clear
                let width = CGFloat(cell["attrs"]["colwidth"][0].double ?? 150)
                box.widthAnchor.constraint(equalToConstant: max(80, width)).isActive = true
                let v = vstack([], spacing: 0)
                for lf in leaves where lf.path.count >= 2 && lf.path[0] == ri && lf.path[1] == ci {
                    let tv = LeafTextView()
                    tv.editor = editor
                    tv.delegate = editor
                    tv.blockID = blockID
                    tv.leaf = lf.index
                    tv.isEditable = editable
                    var st = style(lf)
                    if header { st.level = 0 }
                    tv.style = st
                    register(lf.index, tv)
                    v.addArrangedSubview(tv)
                    editor?.render(tv, leaf: lf)
                    if header, let f = tv.font { tv.font = UIFont.systemFont(ofSize: f.pointSize, weight: .semibold) }
                }
                box.addSubview(v)
                v.pin(to: box, insets: UIEdgeInsets(top: 4, left: 8, bottom: 4, right: 8))
                r.addArrangedSubview(box)
            }
            grid.addArrangedSubview(r)
        }
    }

    override func extraMenu() -> [MenuItem] {
        guard editable else { return [] }
        let e = editor, b = blockID
        return [.sub(tr("editor.table"), "table", [
            .item(tr("ios.table.add_row"), "plus") { e?.command("table_add_row", blockID: b) },
            .item(tr("ios.table.add_col"), "plus") { e?.command("table_add_column", blockID: b) },
            .item(tr("ios.table.del_row"), "minus") { e?.command("table_delete_row", blockID: b) },
            .item(tr("ios.table.del_col"), "minus") { e?.command("table_delete_column", blockID: b) },
        ])]
    }
}

/// 内嵌数据库（childDatabase）：标题 + 视图（高度有上限，内部可滚动）。
final class DatabaseAtom: AtomView {
    private var dbView: DatabaseView?

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        let pid = attrs["pageId"].str
        let title = UIButton(type: .system)
        title.contentHorizontalAlignment = .leading
        title.setImage(Icon.image("database", size: 16), for: .normal)
        title.setTitle("  " + (Session.current?.pages[pid]?.displayTitle ?? tr("editor.database")), for: .normal)
        title.titleLabel?.font = Theme.shared.ui(16, .semibold)
        title.tintColor = C.text
        title.addAction(UIAction { _ in Router.open(pid) }, for: .touchUpInside)
        let v = DatabaseView(databaseID: pid, viewID: attrs["viewId"].string, editable: editable, inline: true)
        dbView = v
        let s = vstack([title, v], spacing: 4)
        addSubview(s)
        s.pin(to: self, insets: UIEdgeInsets(top: 6, left: 0, bottom: 6, right: 0))
        v.heightAnchor.constraint(equalToConstant: 380).isActive = true
    }

    required init?(coder: NSCoder) { fatalError() }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil { dbView?.loadIfNeeded() }
    }

    override func releaseResources() { dbView?.releaseResources() }
}
