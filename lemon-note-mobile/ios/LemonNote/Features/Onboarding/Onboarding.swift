import LemonNoteShared
import UIKit

/// 欢迎页：移动端只连服务器（§19.1），第一次打开时引导添加服务器。
final class WelcomeViewController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        let logo = UIImageView(image: Icon.image("logo", size: 56, lineWidth: 1.4))
        logo.tintColor = C.text
        let title = UILabel(tr("ios.welcome.title"), font: Theme.shared.ui(26, .bold), color: C.text)
        let sub = UILabel(tr("ios.welcome.subtitle"), font: Theme.shared.ui(15), color: C.text2, lines: 0)
        sub.textAlignment = .center
        let add = makeButton(tr("ios.server.add"), style: "primary", icon: "server") { [weak self] in
            self?.navigationController?.pushViewController(AddServerViewController(), animated: true)
        }
        let info = InfoButton(tr("ios.welcome.why_server"))
        let s = vstack([logo, title, hstack([sub, info], spacing: 4), add], spacing: 18, align: .center)
        s.setCustomSpacing(36, after: s.arrangedSubviews[2])
        view.addSubview(s)
        s.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            s.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            s.centerYAnchor.constraint(equalTo: view.centerYAnchor, constant: -40),
            s.leadingAnchor.constraint(greaterThanOrEqualTo: view.leadingAnchor, constant: 32),
            add.widthAnchor.constraint(equalToConstant: 260),
            add.heightAnchor.constraint(equalToConstant: 48),
        ])
    }
}

/// 添加服务器：填地址 → 选缓存模式（§19.1：全部离线可用 / 按需缓存）→ 登录。证书不受信时走指纹确认（Lemi §4.4）。
final class AddServerViewController: UIViewController, UITextFieldDelegate {
    private let urlField = makeField(placeholder: "https://note.example.com", keyboard: .URL)
    private var mode = "ondemand"
    private let fullCard = ModeCard(icon: "cloud", title: tr("ios.cache.full"), detail: tr("ios.cache.full_desc"))
    private let ondemandCard = ModeCard(icon: "cloud-up", title: tr("ios.cache.ondemand"), detail: tr("ios.cache.ondemand_desc"))
    private let limitField = makeField(placeholder: "2048", keyboard: .numberPad)
    private var busy = false
    private var nextButton: UIButton!

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.server.add")
        view.backgroundColor = C.bg
        if navigationController?.viewControllers.first === self { navigationItem.leftBarButtonItem = closeButton() }
        urlField.delegate = self
        urlField.returnKeyType = .next
        urlField.textContentType = .URL
        fullCard.addAction(UIAction { [weak self] _ in self?.setMode("full") }, for: .touchUpInside)
        ondemandCard.addAction(UIAction { [weak self] _ in self?.setMode("ondemand") }, for: .touchUpInside)
        limitField.text = "2048"
        let limitRow = hstack([UILabel(tr("ios.cache.limit"), font: Theme.shared.ui(15), color: C.text2), limitField, InfoButton(tr("ios.cache.limit_tip"))], spacing: 8)
        limitField.widthAnchor.constraint(equalToConstant: 110).isActive = true
        nextButton = makeButton(tr("common.next"), style: "primary") { [weak self] in self?.submit() }
        let cacheTitle = hstack([UILabel(tr("ios.cache.title"), font: Theme.shared.ui(15, .semibold), color: C.text), InfoButton(tr("ios.cache.tip")), Spacer()], spacing: 4)
        let s = vstack([UILabel(tr("ios.server.url"), font: Theme.shared.ui(15, .semibold), color: C.text), urlField, cacheTitle, fullCard, ondemandCard, limitRow, nextButton], spacing: 12)
        s.setCustomSpacing(28, after: urlField)
        s.setCustomSpacing(24, after: limitRow)
        let scroll = UIScrollView()
        scroll.keyboardDismissMode = .interactive
        view.addSubview(scroll)
        scroll.pin(to: view)
        scroll.addSubview(s)
        s.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            s.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 24),
            s.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -24),
            s.centerXAnchor.constraint(equalTo: scroll.frameLayoutGuide.centerXAnchor),
            s.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -40).withPriority(.defaultHigh),
            s.widthAnchor.constraint(lessThanOrEqualToConstant: 520),
            nextButton.heightAnchor.constraint(equalToConstant: 48),
        ])
        setMode(mode)
        urlField.becomeFirstResponder()
    }

    private func setMode(_ m: String) {
        mode = m
        fullCard.isChosen = m == "full"
        ondemandCard.isChosen = m == "ondemand"
        limitField.superview?.isHidden = m != "ondemand"
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool { submit(); return true }

    private func normalizedURL() -> String {
        var u = (urlField.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !u.isEmpty && !u.contains("://") { u = "https://" + u }
        while u.hasSuffix("/") { u.removeLast() }
        return u
    }

    private func submit() {
        let url = normalizedURL()
        guard !url.isEmpty, !busy else { return }
        busy = true
        nextButton.configuration?.showsActivityIndicator = true
        Task {
            defer { busy = false; nextButton.configuration?.showsActivityIndicator = false }
            await add(url: url)
        }
    }

    private func add(url: String) async {
        var p: JSON = ["url": JSON(url), "cache_mode": JSON(mode)]
        if mode == "ondemand" { p["cache_limit_mb"] = JSON(Int(limitField.text ?? "") ?? 2048) }
        do {
            let r = try await AppCore.shared.call("ws.add_server", p, timeout: 60)
            let ws = Workspace(r["ws"].isObject ? r["ws"] : ["id": r["ws"], "kind": "server", "url": JSON(url), "cache_mode": JSON(mode)])
            navigationController?.pushViewController(LoginViewController(workspace: ws, onDone: { [weak self] in self?.finish(ws) }), animated: true)
        } catch let e as CoreError where e.code == "tls_untrusted" {
            // 自签名证书：显示指纹，用户核对后固定（之后证书变化即拒绝）
            let fp = e.extra["fingerprint"].str
            let msg = tr("ios.tls.message", ["fingerprint": fp, "subject": e.extra["subject"].str, "issuer": e.extra["issuer"].str])
            if await Dialog.confirm(self, title: tr("ios.tls.title"), message: msg, ok: tr("ios.tls.trust")) {
                do {
                    _ = try await AppCore.shared.call("server.trust", ["url": JSON(url), "fingerprint": JSON(fp)])
                    await add(url: url)
                } catch { Toast.error(error) }
            }
        } catch {
            Toast.error(error)
        }
    }

    private func finish(_ ws: Workspace) {
        let root = view.window?.rootViewController as? RootViewController
        if presentingViewController != nil {
            dismiss(animated: true) { Task { await root?.activate(ws) } }
        } else {
            Task { await root?.activate(ws) }
        }
    }
}

/// 缓存模式卡片。
final class ModeCard: UIControl {
    var isChosen = false { didSet { refresh() } }
    private let check = UIImageView()

    init(icon: String, title: String, detail: String) {
        super.init(frame: .zero)
        layer.cornerRadius = 10
        layer.borderWidth = 1.5
        let iv = UIImageView(image: Icon.image(icon, size: 22))
        iv.tintColor = C.text2
        let t = UILabel(title, font: Theme.shared.ui(16, .semibold), color: C.text)
        let d = UILabel(detail, font: Theme.shared.ui(13), color: C.text2, lines: 0)
        let text = vstack([t, d], spacing: 3)
        let row = hstack([iv, text, check], spacing: 12, align: .top)
        row.isUserInteractionEnabled = false
        addSubview(row)
        row.pin(to: self, insets: UIEdgeInsets(top: 14, left: 14, bottom: 14, right: 14))
        check.setContentHuggingPriority(.required, for: .horizontal)
        refresh()
        accessibilityTraits = .button
        accessibilityLabel = title
    }

    required init?(coder: NSCoder) { fatalError() }

    private func refresh() {
        layer.borderColor = (isChosen ? C.accent : C.border).resolvedColor(with: traitCollection).cgColor
        backgroundColor = isChosen ? C.accentSoft : C.bgSoft
        check.image = isChosen ? Icon.image("check", size: 18) : nil
        check.tintColor = C.accent
        accessibilityValue = isChosen ? tr("common.enabled") : nil
    }

    override func traitCollectionDidChange(_ previous: UITraitCollection?) {
        super.traitCollectionDidChange(previous)
        refresh()
    }
}

/// 登录（账号口令 + 两步验证，照 Lemi §6）：口令 → 两步验证码 / 首次绑定两步验证（二维码 + 恢复码）/ 必须改口令 → 完成。
/// 设备令牌由核心申请，存在核心用钥匙串里的机密主钥加密的 secrets/ 中（§19.2）。
final class LoginViewController: UIViewController {
    private let workspace: Workspace
    private let onDone: () -> Void
    private var stage = "login"
    private let stack = vstack([], spacing: 12)
    private let user = makeField(placeholder: tr("login.username"))
    private let pass = makeField(placeholder: tr("login.password"), secure: true)
    private let code = makeField(placeholder: "000000", keyboard: .numberPad)
    private let newPass = makeField(placeholder: tr("settings.newPassword"), secure: true)
    private let qr = QRView()
    private var primary: UIButton!
    private var secret = ""
    private var recoveryCodes: [String] = []

    init(workspace: Workspace, onDone: @escaping () -> Void) {
        self.workspace = workspace
        self.onDone = onDone
        super.init(nibName: nil, bundle: nil)
        // 重新登录（auth_required）时带上上次的账号名（§4.2 Workspace.server.username）
        if !workspace.server.username.isEmpty { user.text = workspace.server.username }
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        title = tr("login.title")
        user.textContentType = .username
        user.text = workspace.raw["username"].string
        pass.textContentType = .password
        code.textContentType = .oneTimeCode
        newPass.textContentType = .newPassword
        let scroll = UIScrollView()
        scroll.keyboardDismissMode = .interactive
        view.addSubview(scroll)
        scroll.pin(to: view)
        scroll.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 28),
            stack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -24),
            stack.centerXAnchor.constraint(equalTo: scroll.frameLayoutGuide.centerXAnchor),
            stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -40).withPriority(.defaultHigh),
            stack.widthAnchor.constraint(lessThanOrEqualToConstant: 420),
        ])
        render()
    }

    private func render() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let host = UILabel(workspace.displayName, font: Theme.shared.ui(14), color: C.text3)
        host.textAlignment = .center
        func heading(_ t: String, _ sub: String? = nil) {
            let l = UILabel(t, font: Theme.shared.ui(24, .bold), color: C.text, lines: 0)
            l.textAlignment = .center
            stack.addArrangedSubview(l)
            stack.addArrangedSubview(host)
            if let sub {
                let s = UILabel(sub, font: Theme.shared.ui(14), color: C.text2, lines: 0)
                s.textAlignment = .center
                stack.addArrangedSubview(s)
            }
            stack.setCustomSpacing(24, after: stack.arrangedSubviews.last!)
        }
        switch stage {
        case "mfa":
            heading(tr("login.mfaTitle"), tr("login.mfaHint"))
            code.text = ""
            stack.addArrangedSubview(code)
            primary = makeButton(tr("login.verify"), style: "primary") { [weak self] in self?.submit() }
            code.becomeFirstResponder()
        case "totp_setup":
            heading(tr("settings.twoFactor"), tr("settings.scanQr"))
            qr.translatesAutoresizingMaskIntoConstraints = false
            qr.heightAnchor.constraint(equalToConstant: 200).isActive = true
            qr.widthAnchor.constraint(equalToConstant: 200).isActive = true
            let wrap = vstack([qr], align: .center)
            stack.addArrangedSubview(wrap)
            let sec = UILabel(secret, font: Theme.shared.mono(14), color: C.text2, lines: 0)
            sec.textAlignment = .center
            sec.isUserInteractionEnabled = true
            sec.addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(copySecret)))
            stack.addArrangedSubview(sec)
            stack.addArrangedSubview(UILabel(tr("settings.enterCode"), font: Theme.shared.ui(14), color: C.text2))
            code.text = ""
            stack.addArrangedSubview(code)
            primary = makeButton(tr("settings.enable"), style: "primary") { [weak self] in self?.submit() }
        case "codes":
            heading(tr("settings.recoveryCodes"), tr("settings.recoveryTip"))
            let l = UILabel(recoveryCodes.joined(separator: "\n"), font: Theme.shared.mono(15), color: C.text, lines: 0)
            l.textAlignment = .center
            stack.addArrangedSubview(l)
            stack.addArrangedSubview(makeButton(tr("common.copy"), icon: "copy") { [weak self] in
                UIPasteboard.general.string = self?.recoveryCodes.joined(separator: "\n")
                Toast.show(tr("common.copied"), .success)
            })
            primary = makeButton(tr("common.done"), style: "primary") { [weak self] in self?.onDone() }
        case "must_change_password":
            heading(tr("settings.changePassword"), tr("ios.login.must_change"))
            stack.addArrangedSubview(newPass)
            primary = makeButton(tr("common.save"), style: "primary") { [weak self] in self?.submit() }
        default:
            heading(tr("login.title"))
            stack.addArrangedSubview(user)
            stack.addArrangedSubview(pass)
            primary = makeButton(tr("login.submit"), style: "primary") { [weak self] in self?.submit() }
            if (user.text ?? "").isEmpty { user.becomeFirstResponder() } else { pass.becomeFirstResponder() }
        }
        primary.heightAnchor.constraint(equalToConstant: 48).isActive = true
        stack.addArrangedSubview(primary)
    }

    @objc private func copySecret() {
        UIPasteboard.general.string = secret
        Toast.show(tr("common.copied"), .success)
    }

    private func submit() {
        primary.configuration?.showsActivityIndicator = true
        primary.isEnabled = false
        Task {
            defer { primary.configuration?.showsActivityIndicator = false; primary.isEnabled = true }
            do {
                let ws = JSON(workspace.id)
                switch stage {
                case "mfa":
                    let r = try await AppCore.shared.call("server.mfa", ["ws": ws, "code": JSON(code.text ?? "")])
                    try await advance(r["stage"].string ?? "done")
                case "totp_setup":
                    let r = try await AppCore.shared.call("server.totp_confirm", ["ws": ws, "code": JSON(code.text ?? "")])
                    recoveryCodes = r["recovery_codes"].stringArray
                    if recoveryCodes.isEmpty { try await advance(r["stage"].string ?? "done") } else { stage = "codes"; render() }
                case "must_change_password":
                    let r = try await AppCore.shared.call("server.change_password", ["ws": ws, "old": JSON(pass.text ?? ""), "new": JSON(newPass.text ?? "")])
                    try await advance(r["stage"].string ?? "done")
                default:
                    let r = try await AppCore.shared.call("server.login", ["ws": ws, "username": JSON(user.text ?? ""), "password": JSON(pass.text ?? ""),
                                                                           "device_name": JSON(AppCore.deviceName)], timeout: 60)
                    try await advance(r["stage"].string ?? "done")
                }
            } catch {
                Toast.error(error)
            }
        }
    }

    private func advance(_ next: String) async throws {
        switch next {
        case "totp", "mfa":
            stage = "mfa"
        case "totp_setup":
            let r = try await AppCore.shared.call("server.totp_setup", ["ws": JSON(workspace.id)])
            secret = r["secret"].str
            qr.set(r["qr"])
            stage = "totp_setup"
        case "must_change_password":
            stage = "must_change_password"
        default:
            onDone()
            return
        }
        render()
    }
}

extension NSLayoutConstraint {
    func withPriority(_ p: UILayoutPriority) -> NSLayoutConstraint {
        priority = p
        return self
    }
}
