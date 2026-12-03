import LemonNoteShared
import UIKit

/// 图标图片：核心下发的同一套 SVG 路径（§12.2），用 CoreGraphics 画成 UIImage。
/// 不带颜色时生成模板图（跟随 tintColor）；自带颜色的图标（数据库类型等）保持原色。
enum Icon {
    private static let cache = NSCache<NSString, UIImage>()

    static func image(_ name: String, size: CGFloat = 18, color: UIColor? = nil, lineWidth: CGFloat = 1.6) -> UIImage {
        // 带颜色的图标颜色会画死在位图里：键用按当前深浅色解析后的颜色值（动态颜色的 hashValue 不随主题变）
        let rgba = color.map { RGBA($0) } ?? RGBA(0, 0, 0)
        let key = "\(name)|\(size)|\(lineWidth)|\(color == nil ? "t" : rgba.hex)|\(IconSet.shared.generation)" as NSString
        if let im = cache.object(forKey: key) { return im }
        let fmt = UIGraphicsImageRendererFormat.preferred()
        let r = UIGraphicsImageRenderer(size: CGSize(width: size, height: size), format: fmt)
        var im = r.image { ctx in
            IconSet.shared.draw(name, in: CGRect(x: 0, y: 0, width: size, height: size), color: rgba, ctx: ctx.cgContext, lineWidth: lineWidth)
        }
        if color == nil && !IconSet.shared.hasOwnColor(name) { im = im.withRenderingMode(.alwaysTemplate) }
        im.accessibilityIdentifier = name
        cache.setObject(im, forKey: key)
        return im
    }

    static func clearCache() { cache.removeAllObjects() }
}

extension RGBA {
    init(_ c: UIColor) {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        // 按应用实际显示的深浅色解析（UITraitCollection.current 在绘制回调之外不可靠，也不含应用内覆盖）
        let traits = UITraitCollection(userInterfaceStyle: Theme.shared.effectiveDark ? .dark : .light)
        c.resolvedColor(with: traits).getRed(&r, green: &g, blue: &b, alpha: &a)
        self.init(r, g, b, a)
    }
}

/// 图标按钮（44 点触控区，图标 20 点，悬停 / 按下有底色）。
final class IconButton: UIButton {
    var iconName: String { didSet { refresh() } }
    var iconSize: CGFloat { didSet { refresh() } }
    var active = false { didSet { tintColor = active ? C.accent : (tint ?? C.text2) } }
    private var tint: UIColor?

    init(_ name: String, size: CGFloat = 20, label: String? = nil, tint: UIColor? = nil, action: (() -> Void)? = nil) {
        iconName = name
        iconSize = size
        self.tint = tint
        super.init(frame: .zero)
        tintColor = tint ?? C.text2
        accessibilityLabel = label
        if let label { toolTip = label }
        if let action { addAction(UIAction { _ in action() }, for: .touchUpInside) }
        translatesAutoresizingMaskIntoConstraints = false
        widthAnchor.constraint(greaterThanOrEqualToConstant: 36).isActive = true
        heightAnchor.constraint(equalToConstant: 36).isActive = true
        layer.cornerRadius = 6
        refresh()
        Theme.shared.changed.observe(self) { [weak self] in self?.refresh() }
    }

    required init?(coder: NSCoder) { fatalError() }

    func refresh() {
        setImage(Icon.image(iconName, size: iconSize), for: .normal)
    }

    override var isHighlighted: Bool {
        didSet { backgroundColor = isHighlighted ? C.bgActive : .clear }
    }
}

/// 页面图标（§13、网页版 PageIcon.vue）：默认图标 / 自绘图标（可带颜色）/ 用户输入的字符 / 图片。
final class PageIconView: UIView {
    private let imageView = UIImageView()
    private let label = UILabel()
    private var loadingID: String?

    var size: CGFloat = 18 { didSet { invalidateIntrinsicContentSize() } }

    override init(frame: CGRect) {
        super.init(frame: frame)
        imageView.contentMode = .scaleAspectFit
        imageView.tintColor = C.text2
        label.textAlignment = .center
        label.adjustsFontSizeToFitWidth = true
        addSubview(imageView)
        addSubview(label)
    }

    required init?(coder: NSCoder) { fatalError() }

    override var intrinsicContentSize: CGSize { CGSize(width: size, height: size) }

    override func layoutSubviews() {
        super.layoutSubviews()
        imageView.frame = bounds
        label.frame = bounds
    }

    func set(_ icon: String?, kind: String = "page", ws: String? = nil) {
        label.isHidden = true
        imageView.isHidden = false
        imageView.layer.cornerRadius = 0
        imageView.clipsToBounds = false
        loadingID = nil
        switch PageIconSpec(icon) {
        case .none:
            imageView.image = Icon.image(kind == "database" ? "database" : "page", size: size)
            imageView.tintColor = C.text2
        case .svg(let name, let color):
            imageView.image = Icon.image(name, size: size)
            imageView.tintColor = Theme.shared.blockColor(color) ?? C.text2
        case .text(let t):
            imageView.isHidden = true
            label.isHidden = false
            label.text = t
            label.font = .systemFont(ofSize: size * 0.86)
        case .image(let src):
            imageView.image = nil
            imageView.layer.cornerRadius = 3
            imageView.clipsToBounds = true
            imageView.contentMode = .scaleAspectFill
            let fid = fileID(fromSrc: src)
            loadingID = fid
            guard let fid, let ws = ws ?? Session.current?.wsID else { return }
            Task { [weak self] in
                let img = await ImageLoader.shared.image(ws: ws, fileID: fid, maxPixel: (self?.size ?? 18) * UIScreen.main.scale)
                guard let self, self.loadingID == fid else { return }
                self.imageView.image = img
            }
        }
    }
}

/// 首字母头像（协作者、评论、用户列表）。
final class AvatarView: UILabel {
    init(size: CGFloat = 24) {
        super.init(frame: CGRect(x: 0, y: 0, width: size, height: size))
        textAlignment = .center
        font = .systemFont(ofSize: size * 0.46, weight: .semibold)
        layer.cornerRadius = size / 2
        clipsToBounds = true
        translatesAutoresizingMaskIntoConstraints = false
        widthAnchor.constraint(equalToConstant: size).isActive = true
        heightAnchor.constraint(equalToConstant: size).isActive = true
        backgroundColor = C.accentSoft
        textColor = C.accent
    }

    required init?(coder: NSCoder) { fatalError() }

    func set(name: String, color: UIColor? = nil) {
        text = String(name.trimmingCharacters(in: .whitespaces).prefix(1)).uppercased()
        if let color { backgroundColor = color; textColor = .white } else { backgroundColor = C.accentSoft; textColor = C.accent }
    }
}
