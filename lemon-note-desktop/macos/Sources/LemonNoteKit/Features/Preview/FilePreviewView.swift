import AppKit
import AVKit
import PDFKit
import Quartz

/// 文件预览标签（§6.6、§13.7）：图片、PDF、纯文本与代码、音视频用原生预览（PDFKit / AVKit / QuickLook），
/// 其余显示「用默认程序打开」「在访达中显示」。只有当前标签的预览存活，切走即释放。
final class FilePreviewView: FlippedView, TabContent {
    let tab: TabItem
    private let bar = ToolbarView(height: 40)
    private var content: NSView?
    private var path: String?
    private var message = tr("mac.common.loading")
    private var player: AVPlayerView?

    init(tab: TabItem) {
        self.tab = tab
        super.init(frame: .zero)
        addSubview(bar)
        bar.translatesAutoresizingMaskIntoConstraints = true
        bar.add(NSTextField.label(tab.title, font: Theme.font(14, .semibold)))
        bar.flexible()
        bar.add(TextButton(tr("mac.file.openDefault"), icon: "external-link") { [weak self] in if let p = self?.path { NSWorkspace.shared.open(URL(fileURLWithPath: p)) } })
        bar.add(TextButton(tr("mac.file.reveal"), icon: "folder") { [weak self] in if let p = self?.path { NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: p)]) } })
        bar.add(TextButton(tr("io.download"), icon: "download") { [weak self] in guard let self else { return }; FileActions.saveAs(self.tab.target, name: self.tab.title, in: self.window) })
        ResourceCounter.shared.inc("file_preview")
        Task { await load() }
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("file_preview") }

    private func load() async {
        do {
            let p = try await API.download(tab.target)
            path = p
            if tab.title.isEmpty || tab.title == tab.target || tab.title == "file" {
                tab.title = (p as NSString).lastPathComponent
                (superview as? TabGroupView)?.tabUpdated()
            }
            show(p)
        } catch {
            message = errorText(error)
            needsDisplay = true
        }
    }

    private func show(_ p: String) {
        let ext = (p as NSString).pathExtension.lowercased()
        let url = URL(fileURLWithPath: p)
        let v: NSView
        switch ext {
        case "pdf":
            let pv = PDFView()
            pv.document = PDFDocument(url: url)
            pv.autoScales = true
            pv.backgroundColor = Palette.color("bg-sunken")
            v = pv
        case "png", "jpg", "jpeg", "gif", "webp", "heic", "bmp", "tiff", "tif":
            let iv = NSImageView()
            iv.imageScaling = .scaleProportionallyDown
            iv.animates = ext == "gif"
            // 按显示尺寸解码（§14.8）
            let scale = window?.backingScaleFactor ?? 2
            if ext == "gif" { iv.image = NSImage(contentsOf: url) } else if let cg = BitmapCache.decode(path: p, maxPixel: max(bounds.width, bounds.height, 1200) * scale) {
                iv.image = NSImage(cgImage: cg, size: NSSize(width: CGFloat(cg.width) / scale, height: CGFloat(cg.height) / scale))
            }
            v = iv
        case "mp4", "mov", "m4v", "webm", "mp3", "m4a", "wav", "aac", "flac", "ogg":
            let pv = AVPlayerView()
            pv.player = AVPlayer(url: url)
            pv.controlsStyle = .floating
            player = pv
            v = pv
        case "txt", "md", "markdown", "json", "csv", "tsv", "log", "yaml", "yml", "xml", "toml", "ini", "conf", "sh", "py", "js", "ts", "go", "rs", "swift", "java", "kt", "c", "h", "cpp", "cs", "sql", "html", "css", "rb", "php":
            let tv = NSTextView()
            tv.isEditable = false
            tv.font = .monospacedSystemFont(ofSize: 13, weight: .regular)
            tv.textColor = Palette.color("text")
            tv.backgroundColor = Palette.color("bg")
            tv.textContainerInset = NSSize(width: 24, height: 20)
            let data = (try? Data(contentsOf: url, options: .mappedIfSafe)) ?? Data()
            let text = String(decoding: data.prefix(4 << 20), as: UTF8.self)
            tv.string = text
            highlight(tv, ext: ext)
            let sv = NSScrollView()
            sv.documentView = tv
            sv.hasVerticalScroller = true
            tv.autoresizingMask = [.width]
            tv.isVerticallyResizable = true
            v = sv
        default:
            // Office、压缩包等：QuickLook 能预览就预览
            if let ql = QLPreviewView(frame: bounds, style: .normal) {
                ql.previewItem = url as NSURL
                v = ql
            } else {
                message = tr("mac.preview.unsupported")
                needsDisplay = true
                return
            }
        }
        content = v
        addSubview(v)
        needsLayout = true
    }

    private func highlight(_ tv: NSTextView, ext: String) {
        let text = tv.string
        guard text.utf16.count < 400_000 else { return }
        Task {
            let r = try? await Core.shared.call("code.tokens", ["lang": JSON(ext), "text": JSON(text)])
            guard let ts = tv.textStorage else { return }
            ts.beginEditing()
            for t in r?["tokens"].arrayValue ?? [] {
                let a = t[0].intValue, l = t[1].intValue
                guard a + l <= ts.length else { continue }
                ts.addAttribute(.foregroundColor, value: Palette.syntax(t[2].str), range: NSRange(location: a, length: l))
            }
            ts.endEditing()
        }
    }

    override func layout() {
        super.layout()
        bar.frame = NSRect(x: 0, y: 0, width: bounds.width, height: 40)
        content?.frame = NSRect(x: 0, y: 40, width: bounds.width, height: max(0, bounds.height - 40))
    }

    override func draw(_ dirtyRect: NSRect) {
        Palette.color("bg").setFill()
        dirtyRect.fill()
        if content == nil {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text-3")]
            let s = (message as NSString).size(withAttributes: a)
            (message as NSString).draw(at: NSPoint(x: (bounds.width - s.width) / 2, y: bounds.height / 2), withAttributes: a)
        }
    }

    func saveState() {}

    func teardown() {
        player?.player?.pause()
        player?.player = nil
        (content as? QLPreviewView)?.close()
        (content as? PDFView)?.document = nil
        (content as? NSImageView)?.image = nil
        content?.removeFromSuperview()
        content = nil
    }

    func focusContent() {}
}
