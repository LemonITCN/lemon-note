import AppKit

/// 页面预览浮窗（§14.6）：按住 Cmd 悬停 400 ms 后在链接下方显示目标页面的标题与前若干块（只读，同一套块视图原生绘制）；
/// 鼠标移出或松开 Cmd 关闭。同一时间只有一个。
enum PagePreview {
    private static var pending: Task<Void, Never>?
    private static var panel: PopupPanel?
    private static var current = ""

    static func hover(_ id: String, rect: NSRect, in view: NSView) {
        if id == current, panel != nil || pending != nil { return }
        cancel()
        current = id
        pending = Task { @MainActor [weak view] in
            try? await Task.sleep(nanoseconds: 400_000_000)
            guard !Task.isCancelled, let view, view.window != nil else { return }
            guard let r = try? await API.get("/api/pages/\(id)") else { return }
            guard !Task.isCancelled, current == id else { return }
            show(r, rect: rect, in: view)
            pending = nil
        }
    }

    static func cancel() {
        pending?.cancel()
        pending = nil
        current = ""
        if let p = panel { panel = nil; (p.contentView?.subviews.first as? PreviewContent)?.doc.teardown(); p.dismiss() }
    }

    private static func show(_ r: JSON, rect: NSRect, in view: NSView) {
        let blocks = Array(r["blocks"].arrayValue.prefix(12))
        let c = PreviewContent(title: r["page"]["title"].str, icon: r["page"]["icon"].str, blocks: blocks, pageID: r["page"]["id"].str)
        let size = NSSize(width: 420, height: min(380, c.preferredHeight))
        c.frame = NSRect(origin: .zero, size: size)
        let p = PopupPanel(content: c, size: size)
        panel = p
        p.show(below: rect, of: view, makeKey: false)
    }

    final class PreviewContent: FlippedView {
        let doc: StaticDocView
        private let title: NSTextField
        private let iconView = PageIconView()
        private(set) var preferredHeight: CGFloat = 0

        init(title t: String, icon: String, blocks: [JSON], pageID: String) {
            doc = StaticDocView(blocks: blocks, pageID: pageID)
            title = NSTextField.label(t.isEmpty ? tr("common.untitled") : t, font: Theme.font(17, .semibold))
            super.init(frame: NSRect(x: 0, y: 0, width: 420, height: 300))
            iconView.icon = icon
            addSubview(iconView)
            addSubview(title)
            addSubview(doc)
            preferredHeight = 58 + doc.height(forWidth: 380) + 16
            ResourceCounter.shared.inc("page_preview")
        }
        required init?(coder: NSCoder) { fatalError() }
        deinit { ResourceCounter.shared.dec("page_preview") }

        override func layout() {
            super.layout()
            let hasIcon = !iconView.icon.isEmpty
            iconView.isHidden = !hasIcon
            iconView.frame = NSRect(x: 20, y: 16, width: 26, height: 26)
            title.frame = NSRect(x: hasIcon ? 52 : 20, y: 18, width: bounds.width - (hasIcon ? 72 : 40), height: 24)
            doc.frame = NSRect(x: 20, y: 52, width: bounds.width - 40, height: max(0, bounds.height - 60))
        }
    }
}
