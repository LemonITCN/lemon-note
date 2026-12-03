import LemonNoteShared
import UIKit

/// 界面外壳要提供的导航能力（手机外壳与平板外壳各实现一份，§19.3）。
protocol Shell: AnyObject {
    func openPage(_ id: String, block: String?)
    func openHome()
    func openSearch()
    func openInbox()
    func toggleAgent(_ open: Bool?)
    func showSidebar()
    func openSettings(_ section: String?)
    func present(_ vc: UIViewController)
    var currentPageID: String? { get }
    var hostController: UIViewController { get }
}

/// 全局导航入口（页面链接、收件箱、智能体 ui_open、快速切换都经这里）。
enum Router {
    static weak var shell: Shell?

    static func open(_ id: String, block: String? = nil) { shell?.openPage(id, block: block) }
    static func home() { shell?.openHome() }
    static func search() { shell?.openSearch() }
    static func settings(_ section: String? = nil) { shell?.openSettings(section) }
    static func agent(_ open: Bool? = true) { shell?.toggleAgent(open) }
    static var host: UIViewController? { shell?.hostController }

    /// 新建页面并打开（底部「新建」、侧栏加号）。
    static func newPage(parent: String? = nil) {
        guard let s = Session.current else { return }
        Task {
            do {
                let m = try await s.createPage(parentID: parent)
                open(m.id)
            } catch { Toast.error(error) }
        }
    }
}

/// 根控制器：核心启动中 → 失败（可重试）→ 没有工作区（欢迎页，添加服务器）→ 需要登录 → 主界面。
final class RootViewController: UIViewController {
    private var child: UIViewController?
    private var shellKind = ""

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        AppCore.shared.stateChanged.observe(self) { [weak self] _ in self?.route() }
        Session.switched.observe(self) { [weak self] _ in self?.showMain(force: true) }
        Theme.shared.changed.observe(self) { [weak self] in self?.view.backgroundColor = C.bg }
        route()
    }

    override func traitCollectionDidChange(_ previous: UITraitCollection?) {
        super.traitCollectionDidChange(previous)
        if previous?.horizontalSizeClass != traitCollection.horizontalSizeClass, Session.current != nil { showMain(force: false) }
    }

    private func setChild(_ vc: UIViewController) {
        if let c = child {
            c.willMove(toParent: nil)
            c.view.removeFromSuperview()
            c.removeFromParent()
        }
        addChild(vc)
        view.addSubview(vc.view)
        vc.view.frame = view.bounds
        vc.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        vc.didMove(toParent: self)
        child = vc
        setNeedsStatusBarAppearanceUpdate()
    }

    override var childForStatusBarStyle: UIViewController? { child }

    func route() {
        switch AppCore.shared.state {
        case .idle, .starting:
            shellKind = ""
            setChild(StatusViewController(state: .loading))
        case .failed(let msg):
            shellKind = ""
            setChild(StatusViewController(state: .failed(msg)))
        case .ready:
            Task { await chooseWorkspace() }
        }
    }

    private func chooseWorkspace() async {
        let list = (try? await AppCore.shared.call("ws.list"))?["workspaces"].arrayValue.map { Workspace($0) } ?? []
        let servers = list.filter { $0.kind == "server" }
        guard !servers.isEmpty else {
            shellKind = ""
            setChild(UINavigationController(rootViewController: WelcomeViewController()))
            return
        }
        let active = AppCore.shared.hello["active_ws"].str
        let ws = servers.first { $0.id == active } ?? servers[0]
        if ws.needsLogin {
            shellKind = ""
            setChild(UINavigationController(rootViewController: LoginViewController(workspace: ws, onDone: { [weak self] in
                Task { await self?.activate(ws) }
            })))
            return
        }
        await activate(ws)
    }

    func activate(_ ws: Workspace) async {
        _ = try? await AppCore.shared.call("ws.activate", ["ws": JSON(ws.id)])
        Session.current?.stop()
        let s = Session(workspace: ws)
        Session.activate(s)
        await s.start()
        s.on("auth_required", owner: self) { [weak self, weak s] _ in
            guard let self else { return }
            var w = ws
            if let s { w.server = s.server }
            self.shellKind = ""
            self.setChild(UINavigationController(rootViewController: LoginViewController(workspace: w, onDone: { [weak self] in
                Task { await self?.activate(ws) }
            })))
        }
    }

    private func showMain(force: Bool) {
        guard Session.current != nil else { return }
        let kind = traitCollection.horizontalSizeClass == .regular ? "pad" : "phone"
        if !force && kind == shellKind { return }
        let reopen = Router.shell?.currentPageID
        shellKind = kind
        let shell: UIViewController & Shell = kind == "pad" ? PadShellController() : PhoneShellController()
        setChild(shell)
        Router.shell = shell
        if let reopen { shell.openPage(reopen, block: nil) }
        ClientTools.install()
    }
}

/// 启动中 / 启动失败。
final class StatusViewController: UIViewController {
    enum Kind { case loading; case failed(String) }
    private let kind: Kind

    init(state: Kind) {
        kind = state
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        let logo = UIImageView(image: UIImage(named: "AppIcon") ?? Icon.image("logo", size: 56))
        logo.layer.cornerRadius = 14
        logo.clipsToBounds = true
        logo.translatesAutoresizingMaskIntoConstraints = false
        logo.widthAnchor.constraint(equalToConstant: 64).isActive = true
        logo.heightAnchor.constraint(equalToConstant: 64).isActive = true
        var views: [UIView] = [logo]
        switch kind {
        case .loading:
            let sp = UIActivityIndicatorView(style: .medium)
            sp.startAnimating()
            views.append(sp)
        case .failed(let msg):
            views.append(UILabel(tr("ios.core.failed"), font: Theme.shared.ui(17, .semibold), color: C.text))
            let l = UILabel(msg, font: Theme.shared.ui(14), color: C.text2, lines: 0)
            l.textAlignment = .center
            views.append(l)
            if MobileCoreTransport.isAvailable {
                views.append(makeButton(tr("common.retry"), style: "primary") { Task { await AppCore.shared.restart() } })
            }
        }
        let s = vstack(views, spacing: 16, align: .center)
        view.addSubview(s)
        s.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            s.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            s.centerYAnchor.constraint(equalTo: view.centerYAnchor),
            s.leadingAnchor.constraint(greaterThanOrEqualTo: view.leadingAnchor, constant: 32),
        ])
    }
}
