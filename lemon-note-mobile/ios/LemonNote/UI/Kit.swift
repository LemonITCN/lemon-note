import LemonNoteShared
import UIKit

// MARK: - 轻提示（§14.6：底部居中，3 秒消失）

enum Toast {
    enum Kind { case info, success, error }

    private static weak var current: UIView?

    static func show(_ text: String, _ kind: Kind = .info) {
        guard let win = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first else { return }
        current?.removeFromSuperview()
        let v = UIView()
        v.backgroundColor = C.text.resolvedColor(with: win.traitCollection)
        v.layer.cornerRadius = 10
        v.layer.shadowColor = UIColor.black.cgColor
        v.layer.shadowOpacity = 0.18
        v.layer.shadowRadius = 12
        v.layer.shadowOffset = CGSize(width: 0, height: 4)
        let stack = UIStackView()
        stack.axis = .horizontal
        stack.spacing = 8
        stack.alignment = .center
        if kind != .info {
            let iv = UIImageView(image: Icon.image(kind == .error ? "error" : "success", size: 16))
            iv.tintColor = kind == .error ? C.danger : C.success
            stack.addArrangedSubview(iv)
        }
        let l = UILabel()
        l.text = text
        l.numberOfLines = 3
        l.font = Theme.shared.ui(14, .medium)
        l.textColor = C.bg.resolvedColor(with: win.traitCollection)
        stack.addArrangedSubview(l)
        v.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        v.translatesAutoresizingMaskIntoConstraints = false
        win.addSubview(v)
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: v.leadingAnchor, constant: 14),
            stack.trailingAnchor.constraint(equalTo: v.trailingAnchor, constant: -14),
            stack.topAnchor.constraint(equalTo: v.topAnchor, constant: 10),
            stack.bottomAnchor.constraint(equalTo: v.bottomAnchor, constant: -10),
            v.centerXAnchor.constraint(equalTo: win.centerXAnchor),
            v.widthAnchor.constraint(lessThanOrEqualTo: win.widthAnchor, constant: -40),
            v.bottomAnchor.constraint(equalTo: win.keyboardLayoutGuide.topAnchor, constant: -24),
        ])
        current = v
        v.alpha = 0
        UIView.animate(withDuration: Theme.shared.animationDuration) { v.alpha = 1 }
        UIAccessibility.post(notification: .announcement, argument: text)
        DispatchQueue.main.asyncAfter(deadline: .now() + 3) {
            UIView.animate(withDuration: Theme.shared.animationDuration, animations: { v.alpha = 0 }) { _ in v.removeFromSuperview() }
        }
    }

    static func error(_ e: Error) {
        if let c = e as? CoreError, c.isCanceled { return }
        if e is CancellationError { return }
        show(errorText(e), .error)
    }
}

// MARK: - 对话框

enum Dialog {
    /// 二次确认。
    static func confirm(_ vc: UIViewController, title: String, message: String? = nil, ok: String? = nil, danger: Bool = false) async -> Bool {
        await withCheckedContinuation { c in
            let a = UIAlertController(title: title, message: message, preferredStyle: .alert)
            a.addAction(UIAlertAction(title: tr("common.cancel"), style: .cancel) { _ in c.resume(returning: false) })
            a.addAction(UIAlertAction(title: ok ?? tr("common.confirm"), style: danger ? .destructive : .default) { _ in c.resume(returning: true) })
            vc.present(a, animated: true)
        }
    }

    /// 单行输入。
    static func prompt(_ vc: UIViewController, title: String, message: String? = nil, text: String = "", placeholder: String = "",
                       secure: Bool = false, keyboard: UIKeyboardType = .default) async -> String? {
        await withCheckedContinuation { c in
            let a = UIAlertController(title: title, message: message, preferredStyle: .alert)
            a.addTextField { f in
                f.text = text
                f.placeholder = placeholder
                f.isSecureTextEntry = secure
                f.keyboardType = keyboard
                f.clearButtonMode = .whileEditing
            }
            a.addAction(UIAlertAction(title: tr("common.cancel"), style: .cancel) { _ in c.resume(returning: nil) })
            a.addAction(UIAlertAction(title: tr("common.ok"), style: .default) { [weak a] _ in c.resume(returning: a?.textFields?.first?.text ?? "") })
            vc.present(a, animated: true)
        }
    }

    /// 操作表（选择一项），返回下标。
    static func choose(_ vc: UIViewController, title: String?, options: [String], source: UIView? = nil, destructive: Int? = nil) async -> Int? {
        await withCheckedContinuation { c in
            let a = UIAlertController(title: title, message: nil, preferredStyle: .actionSheet)
            for (i, o) in options.enumerated() {
                a.addAction(UIAlertAction(title: o, style: i == destructive ? .destructive : .default) { _ in c.resume(returning: i) })
            }
            a.addAction(UIAlertAction(title: tr("common.cancel"), style: .cancel) { _ in c.resume(returning: nil) })
            if let pop = a.popoverPresentationController {
                pop.sourceView = source ?? vc.view
                pop.sourceRect = source?.bounds ?? CGRect(x: vc.view.bounds.midX, y: vc.view.bounds.midY, width: 1, height: 1)
            }
            vc.present(a, animated: true)
        }
    }
}

// MARK: - 菜单

/// 菜单项（同网页版 Menu.vue 的 items：label、icon、checked、danger、disabled、separator、heading）。
struct MenuItem {
    var title: String
    var icon: String?
    var checked = false
    var danger = false
    var disabled = false
    var children: [MenuItem]? = nil
    var inline = false
    var run: (() -> Void)?

    static func item(_ title: String, _ icon: String? = nil, checked: Bool = false, danger: Bool = false, disabled: Bool = false, _ run: @escaping () -> Void) -> MenuItem {
        MenuItem(title: title, icon: icon, checked: checked, danger: danger, disabled: disabled, run: run)
    }

    static func sub(_ title: String, _ icon: String? = nil, _ children: [MenuItem]) -> MenuItem {
        MenuItem(title: title, icon: icon, children: children)
    }

    /// 一组无标题的分隔项（UIMenu 的 displayInline）。
    static func group(_ children: [MenuItem]) -> MenuItem {
        MenuItem(title: "", children: children, inline: true)
    }
}

enum Menus {
    static func build(_ items: [MenuItem], title: String = "") -> UIMenu {
        UIMenu(title: title, children: items.map(element))
    }

    static func element(_ it: MenuItem) -> UIMenuElement {
        if let kids = it.children {
            return UIMenu(title: it.title, image: it.icon.map { Icon.image($0, size: 18) }, options: it.inline ? .displayInline : [], children: kids.map(element))
        }
        var attrs: UIMenuElement.Attributes = []
        if it.danger { attrs.insert(.destructive) }
        if it.disabled { attrs.insert(.disabled) }
        let run = it.run
        return UIAction(title: it.title, image: it.icon.map { Icon.image($0, size: 18) }, attributes: attrs, state: it.checked ? .on : .off) { _ in run?() }
    }
}

// MARK: - 文本与布局小工具

extension UILabel {
    convenience init(_ text: String = "", font: UIFont, color: UIColor = C.text, lines: Int = 1) {
        self.init()
        self.text = text
        self.font = font
        self.textColor = color
        self.numberOfLines = lines
        self.adjustsFontForContentSizeCategory = true
    }
}

extension UIView {
    func pin(to v: UIView, insets: UIEdgeInsets = .zero, safe: Bool = false) {
        translatesAutoresizingMaskIntoConstraints = false
        let g: (top: NSLayoutYAxisAnchor, bottom: NSLayoutYAxisAnchor, lead: NSLayoutXAxisAnchor, trail: NSLayoutXAxisAnchor) =
            safe ? (v.safeAreaLayoutGuide.topAnchor, v.safeAreaLayoutGuide.bottomAnchor, v.safeAreaLayoutGuide.leadingAnchor, v.safeAreaLayoutGuide.trailingAnchor)
                 : (v.topAnchor, v.bottomAnchor, v.leadingAnchor, v.trailingAnchor)
        NSLayoutConstraint.activate([
            topAnchor.constraint(equalTo: g.top, constant: insets.top),
            bottomAnchor.constraint(equalTo: g.bottom, constant: -insets.bottom),
            leadingAnchor.constraint(equalTo: g.lead, constant: insets.left),
            trailingAnchor.constraint(equalTo: g.trail, constant: -insets.right),
        ])
    }

    var parentViewController: UIViewController? {
        var r: UIResponder? = self
        while let n = r?.next { if let vc = n as? UIViewController { return vc }; r = n }
        return nil
    }
}

func hstack(_ views: [UIView], spacing: CGFloat = 8, align: UIStackView.Alignment = .center) -> UIStackView {
    let s = UIStackView(arrangedSubviews: views)
    s.axis = .horizontal
    s.spacing = spacing
    s.alignment = align
    return s
}

func vstack(_ views: [UIView], spacing: CGFloat = 8, align: UIStackView.Alignment = .fill) -> UIStackView {
    let s = UIStackView(arrangedSubviews: views)
    s.axis = .vertical
    s.spacing = spacing
    s.alignment = align
    return s
}

/// 弹性空白（stack view 里撑开）。
final class Spacer: UIView {
    override init(frame: CGRect) {
        super.init(frame: frame)
        setContentHuggingPriority(.init(1), for: .horizontal)
        setContentCompressionResistancePriority(.init(1), for: .horizontal)
    }
    required init?(coder: NSCoder) { fatalError() }
}

/// 主按钮 / 次按钮（同网页版 Btn.vue 的 primary / default / danger）。
func makeButton(_ title: String, style: String = "default", icon: String? = nil, action: @escaping () -> Void) -> UIButton {
    var cfg: UIButton.Configuration
    switch style {
    case "primary":
        cfg = .filled()
        cfg.baseBackgroundColor = C.accent
        cfg.baseForegroundColor = .white
    case "danger":
        cfg = .tinted()
        cfg.baseBackgroundColor = C.danger
        cfg.baseForegroundColor = C.danger
    case "plain":
        cfg = .plain()
        cfg.baseForegroundColor = C.accent
    default:
        cfg = .gray()
        cfg.baseForegroundColor = C.text
    }
    cfg.title = title
    cfg.cornerStyle = .medium
    if let icon { cfg.image = Icon.image(icon, size: 16); cfg.imagePadding = 6 }
    cfg.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { a in
        var a = a
        a.font = Theme.shared.ui(15, .medium)
        return a
    }
    let b = UIButton(configuration: cfg, primaryAction: UIAction { _ in action() })
    return b
}

/// 圆角输入框。
func makeField(placeholder: String, text: String = "", secure: Bool = false, keyboard: UIKeyboardType = .default) -> UITextField {
    let f = UITextField()
    f.placeholder = placeholder
    f.text = text
    f.isSecureTextEntry = secure
    f.keyboardType = keyboard
    f.autocapitalizationType = .none
    f.autocorrectionType = .no
    f.font = Theme.shared.ui(16)
    f.adjustsFontForContentSizeCategory = true
    f.borderStyle = .none
    f.backgroundColor = C.bgSoft
    f.layer.cornerRadius = 8
    f.layer.borderWidth = 1
    ThemedLayers.border(f.layer, C.borderStrong)
    f.leftView = UIView(frame: CGRect(x: 0, y: 0, width: 12, height: 10))
    f.leftViewMode = .always
    f.clearButtonMode = .whileEditing
    f.heightAnchor.constraint(greaterThanOrEqualToConstant: 46).isActive = true
    return f
}

// MARK: - 二维码（核心 qr.encode / totp_setup 的 {size, bits}，Lemi §4.4）

final class QRView: UIView {
    private var size = 0
    private var bits: [UInt8] = []

    func set(_ qr: JSON) {
        size = qr["size"].intValue
        bits = Data(base64Encoded: qr["bits"].str).map { [UInt8]($0) } ?? []
        backgroundColor = .white
        setNeedsDisplay()
    }

    override func draw(_ rect: CGRect) {
        guard size > 0, let ctx = UIGraphicsGetCurrentContext() else { return }
        let n = CGFloat(size + 8)
        let cell = min(bounds.width, bounds.height) / n
        ctx.setFillColor(UIColor.white.cgColor)
        ctx.fill(bounds)
        ctx.setFillColor(UIColor.black.cgColor)
        for y in 0..<size {
            for x in 0..<size {
                let i = y * size + x
                guard i / 8 < bits.count else { continue }
                if bits[i / 8] & (1 << (7 - UInt8(i % 8))) != 0 {
                    ctx.fill(CGRect(x: (CGFloat(x) + 4) * cell, y: (CGFloat(y) + 4) * cell, width: cell + 0.5, height: cell + 0.5))
                }
            }
        }
    }
}

// MARK: - 空状态

final class EmptyStateView: UIView {
    init(icon: String, text: String) {
        super.init(frame: .zero)
        let iv = UIImageView(image: Icon.image(icon, size: 28))
        iv.tintColor = C.text3
        let l = UILabel(text, font: Theme.shared.ui(14), color: C.text3, lines: 0)
        l.textAlignment = .center
        let s = vstack([iv, l], spacing: 10, align: .center)
        addSubview(s)
        s.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            s.centerXAnchor.constraint(equalTo: centerXAnchor), s.centerYAnchor.constraint(equalTo: centerYAnchor),
            s.leadingAnchor.constraint(greaterThanOrEqualTo: leadingAnchor, constant: 24),
        ])
    }

    required init?(coder: NSCoder) { fatalError() }
}

// MARK: - 「i」说明气泡（§1：说明放 i 按钮的弹出气泡）

final class InfoButton: UIButton, UIPopoverPresentationControllerDelegate {
    private let text: String

    init(_ text: String) {
        self.text = text
        super.init(frame: .zero)
        setImage(Icon.image("info", size: 16), for: .normal)
        tintColor = C.text3
        accessibilityLabel = text
        addAction(UIAction { [weak self] _ in self?.showTip() }, for: .touchUpInside)
    }

    required init?(coder: NSCoder) { fatalError() }

    private func showTip() {
        guard let host = parentViewController else { return }
        let vc = UIViewController()
        let l = UILabel(text, font: Theme.shared.ui(14), color: C.text, lines: 0)
        vc.view.addSubview(l)
        l.pin(to: vc.view, insets: UIEdgeInsets(top: 14, left: 14, bottom: 14, right: 14))
        let w = min(300, host.view.bounds.width - 40)
        let h = l.sizeThatFits(CGSize(width: w - 28, height: .greatestFiniteMagnitude)).height + 28
        vc.preferredContentSize = CGSize(width: w, height: h)
        vc.modalPresentationStyle = .popover
        vc.popoverPresentationController?.sourceView = self
        vc.popoverPresentationController?.sourceRect = bounds
        vc.popoverPresentationController?.delegate = self
        vc.view.backgroundColor = C.bgElev
        host.present(vc, animated: true)
    }

    func adaptivePresentationStyle(for controller: UIPresentationController, traitCollection: UITraitCollection) -> UIModalPresentationStyle { .none }
}

extension UIViewController {
    /// 以底部弹出面板呈现（手机上是可拖的半屏 / 全屏面板，平板上是表单）。
    func presentSheet(_ vc: UIViewController, medium: Bool = true, large: Bool = true, grabber: Bool = true) {
        let nav = vc as? UINavigationController ?? UINavigationController(rootViewController: vc)
        if let s = nav.sheetPresentationController {
            var d: [UISheetPresentationController.Detent] = []
            if medium { d.append(.medium()) }
            if large { d.append(.large()) }
            s.detents = d
            s.prefersGrabberVisible = grabber
            s.prefersScrollingExpandsWhenScrolledToEdge = false
        }
        nav.modalPresentationStyle = traitCollection.horizontalSizeClass == .regular ? .formSheet : .pageSheet
        present(nav, animated: true)
    }

    func closeButton() -> UIBarButtonItem {
        UIBarButtonItem(image: Icon.image("close", size: 18), primaryAction: UIAction { [weak self] _ in self?.dismiss(animated: true) })
    }
}
