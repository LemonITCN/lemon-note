import LemonNoteShared
import UIKit

/// 表单式设置页的通用构件：分组 + 行（文字、输入框、开关、选择菜单、按钮、说明），设置中心与管理员页面共用。
enum FormRow {
    case info(String, String, icon: String? = nil)
    case text(String, String, placeholder: String = "", secure: Bool = false, keyboard: UIKeyboardType = .default, set: (String) -> Void)
    case textArea(String, String, placeholder: String = "", set: (String) -> Void)
    case toggle(String, Bool, tip: String? = nil, enabled: Bool = true, set: (Bool) -> Void)
    case choice(String, String, items: [MenuItem])
    case button(String, icon: String? = nil, style: String = "default", run: () -> Void)
    case nav(String, detail: String? = nil, icon: String? = nil, open: () -> UIViewController)
    case note(String)
    case custom(() -> UIView)
}

struct FormSection {
    var title: String?
    var footer: String?
    var rows: [FormRow]
    init(_ title: String?, footer: String? = nil, _ rows: [FormRow]) {
        self.title = title
        self.footer = footer
        self.rows = rows
    }

    init(footer: String?, _ rows: [FormRow]) {
        self.init(nil, footer: footer, rows)
    }

    init(_ rows: [FormRow]) {
        self.init(nil, footer: nil, rows)
    }
}

class FormViewController: UITableViewController {
    var sections: [FormSection] = [] { didSet { tableView.reloadData() } }

    init() { super.init(style: .insetGrouped) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        tableView.keyboardDismissMode = .interactive
        if presentingViewController != nil, navigationController?.viewControllers.first === self { navigationItem.leftBarButtonItem = closeButton() }
        Task { await reload() }
    }

    /// 子类覆盖：加载数据后给 sections 赋值。
    func reload() async {}

    override func numberOfSections(in tableView: UITableView) -> Int { sections.count }
    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { sections[section].rows.count }
    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? { sections[section].title }
    override func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? { sections[section].footer }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = UITableViewCell(style: .default, reuseIdentifier: nil)
        var cfg = c.defaultContentConfiguration()
        switch sections[indexPath.section].rows[indexPath.row] {
        case .info(let t, let d, let icon):
            cfg.text = t
            cfg.secondaryText = d
            cfg.secondaryTextProperties.numberOfLines = 0
            cfg.prefersSideBySideTextAndSecondaryText = d.count < 30
            if let icon { cfg.image = Icon.image(icon, size: 18) }
            c.selectionStyle = .none
        case .text(let t, let v, let ph, let secure, let kb, let set):
            let f = UITextField()
            f.text = v
            f.placeholder = ph.isEmpty ? t : ph
            f.isSecureTextEntry = secure
            f.keyboardType = kb
            f.autocapitalizationType = .none
            f.autocorrectionType = .no
            f.textAlignment = .right
            f.font = Theme.shared.ui(15)
            f.addAction(UIAction { [weak f] _ in set(f?.text ?? "") }, for: .editingChanged)
            let l = UILabel(t, font: Theme.shared.ui(15), color: C.text)
            l.setContentHuggingPriority(.required, for: .horizontal)
            let row = hstack([l, f], spacing: 10)
            c.contentView.addSubview(row)
            row.pin(to: c.contentView, insets: UIEdgeInsets(top: 10, left: 16, bottom: 10, right: 16))
            c.selectionStyle = .none
            return c
        case .textArea(let t, let v, let ph, let set):
            let tv = UITextView()
            tv.text = v.isEmpty ? "" : v
            tv.font = Theme.shared.ui(15)
            tv.isScrollEnabled = false
            tv.backgroundColor = .clear
            tv.accessibilityLabel = t
            let holder = TextAreaDelegate(set)
            tv.delegate = holder
            objc_setAssociatedObject(tv, &TextAreaDelegate.key, holder, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
            let phl = UILabel(ph, font: Theme.shared.ui(15), color: C.text3, lines: 0)
            phl.isHidden = !v.isEmpty
            holder.placeholder = phl
            c.contentView.addSubview(tv)
            tv.pin(to: c.contentView, insets: UIEdgeInsets(top: 6, left: 12, bottom: 6, right: 12))
            tv.heightAnchor.constraint(greaterThanOrEqualToConstant: 90).isActive = true
            tv.addSubview(phl)
            phl.translatesAutoresizingMaskIntoConstraints = false
            phl.leadingAnchor.constraint(equalTo: tv.leadingAnchor, constant: 4).isActive = true
            phl.topAnchor.constraint(equalTo: tv.topAnchor, constant: 8).isActive = true
            phl.widthAnchor.constraint(equalTo: tv.widthAnchor, constant: -8).isActive = true
            c.selectionStyle = .none
            return c
        case .toggle(let t, let on, let tip, let enabled, let set):
            cfg.text = t
            let sw = UISwitch()
            sw.isOn = on
            sw.isEnabled = enabled
            sw.addAction(UIAction { [weak sw] _ in set(sw?.isOn ?? false) }, for: .valueChanged)
            if let tip {
                let s = hstack([InfoButton(tip), sw], spacing: 6)
                s.frame = CGRect(x: 0, y: 0, width: 90, height: 32)
                c.accessoryView = s
            } else {
                c.accessoryView = sw
            }
            c.selectionStyle = .none
        case .choice(let t, let v, let items):
            cfg.text = t
            cfg.secondaryText = v
            cfg.prefersSideBySideTextAndSecondaryText = true
            let b = UIButton(type: .system)
            b.setImage(Icon.image("chevron-down", size: 14), for: .normal)
            b.showsMenuAsPrimaryAction = true
            b.menu = Menus.build(items)
            b.frame = CGRect(x: 0, y: 0, width: 44, height: 44)
            c.accessoryView = b
        case .button(let t, let icon, let style, _):
            cfg.text = t
            if let icon { cfg.image = Icon.image(icon, size: 18) }
            cfg.textProperties.color = style == "danger" ? C.danger : C.accent
            cfg.imageProperties.tintColor = style == "danger" ? C.danger : C.accent
        case .nav(let t, let d, let icon, _):
            cfg.text = t
            cfg.secondaryText = d
            cfg.prefersSideBySideTextAndSecondaryText = true
            if let icon { cfg.image = Icon.image(icon, size: 18); cfg.imageProperties.tintColor = C.text2 }
            c.accessoryType = .disclosureIndicator
        case .note(let t):
            cfg.text = t
            cfg.textProperties.color = C.text2
            cfg.textProperties.font = Theme.shared.ui(13)
            c.selectionStyle = .none
        case .custom(let make):
            let v = make()
            c.contentView.addSubview(v)
            v.pin(to: c.contentView, insets: UIEdgeInsets(top: 8, left: 16, bottom: 8, right: 16))
            c.selectionStyle = .none
            return c
        }
        c.contentConfiguration = cfg
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch sections[indexPath.section].rows[indexPath.row] {
        case .button(_, _, _, let run): run()
        case .nav(_, _, _, let open): navigationController?.pushViewController(open(), animated: true)
        default: break
        }
    }

    func session() -> Session? { Session.current }
}

final class TextAreaDelegate: NSObject, UITextViewDelegate {
    nonisolated(unsafe) static var key: UInt8 = 0
    let set: (String) -> Void
    weak var placeholder: UILabel?
    init(_ set: @escaping (String) -> Void) { self.set = set }
    func textViewDidChange(_ textView: UITextView) {
        set(textView.text)
        placeholder?.isHidden = !textView.text.isEmpty
        if let tv = textView.superview?.superview?.superview as? UITableView { UIView.performWithoutAnimation { tv.performBatchUpdates(nil) } }
    }
}
