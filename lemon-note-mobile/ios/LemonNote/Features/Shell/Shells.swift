import LemonNoteShared
import UIKit

/// 页面打开 / 关闭的广播（侧栏高亮当前页、最近访问）。
enum PageEvents {
    static let opened = Signal<String>()
}

// MARK: - 手机外壳

/// 手机布局（§19.3，参考 Notion 手机版）：底部「首页 / 搜索 / 收件箱 / 新建」，页面树是从左侧滑出的抽屉，页面全屏编辑；
/// 智能体全屏弹出。
final class PhoneShellController: UIViewController, Shell, UITabBarControllerDelegate {
    private let tabs = UITabBarController()
    private let sidebar = SidebarViewController()
    private let dim = UIControl()
    private var drawerOpen = false
    private var drawerLeading: NSLayoutConstraint!
    private let drawerWidth: CGFloat = 300

    var hostController: UIViewController { tabs.selectedViewController ?? self }

    var currentPageID: String? {
        ((tabs.selectedViewController as? UINavigationController)?.topViewController as? PageViewController)?.pageID
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        let home = nav(HomeViewController(), title: tr("nav.home"), icon: "home")
        let search = nav(SearchViewController(), title: tr("nav.search"), icon: "search")
        let inbox = nav(InboxViewController(), title: tr("inbox.title"), icon: "inbox")
        let newVC = UIViewController()
        newVC.tabBarItem = UITabBarItem(title: tr("common.create"), image: Icon.image("new-page", size: 24), tag: 9)
        tabs.viewControllers = [home, search, inbox, newVC]
        tabs.delegate = self
        let ap = UITabBarAppearance()
        ap.configureWithDefaultBackground()
        tabs.tabBar.standardAppearance = ap
        tabs.tabBar.scrollEdgeAppearance = ap
        tabs.tabBar.tintColor = C.text
        addChild(tabs)
        view.addSubview(tabs.view)
        tabs.view.frame = view.bounds
        tabs.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        tabs.didMove(toParent: self)

        dim.backgroundColor = C.overlay
        dim.alpha = 0
        dim.isHidden = true
        dim.addAction(UIAction { [weak self] _ in self?.setDrawer(false) }, for: .touchUpInside)
        view.addSubview(dim)
        dim.pin(to: view)

        addChild(sidebar)
        view.addSubview(sidebar.view)
        sidebar.didMove(toParent: self)
        sidebar.onNavigate = { [weak self] in self?.setDrawer(false) }
        let sv = sidebar.view!
        sv.translatesAutoresizingMaskIntoConstraints = false
        sv.layer.shadowColor = UIColor.black.cgColor
        sv.layer.shadowOpacity = 0.18
        sv.layer.shadowRadius = 16
        drawerLeading = sv.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: -drawerWidth - 20)
        NSLayoutConstraint.activate([
            drawerLeading, sv.topAnchor.constraint(equalTo: view.topAnchor), sv.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            sv.widthAnchor.constraint(equalToConstant: drawerWidth).withPriority(.defaultHigh),
            sv.widthAnchor.constraint(lessThanOrEqualTo: view.widthAnchor, multiplier: 0.86),
        ])
        let edge = UIScreenEdgePanGestureRecognizer(target: self, action: #selector(edgePan(_:)))
        edge.edges = .left
        view.addGestureRecognizer(edge)
        let pan = UIPanGestureRecognizer(target: self, action: #selector(closePan(_:)))
        sv.addGestureRecognizer(pan)
        Theme.shared.changed.observe(self) { [weak self] in
            self?.view.backgroundColor = C.bg
            self?.dim.backgroundColor = C.overlay
        }
    }

    private func nav(_ root: UIViewController, title: String, icon: String) -> UINavigationController {
        let n = UINavigationController(rootViewController: root)
        n.tabBarItem = UITabBarItem(title: title, image: Icon.image(icon, size: 24), tag: 0)
        n.navigationBar.tintColor = C.text2
        return n
    }

    func tabBarController(_ tabBarController: UITabBarController, shouldSelect viewController: UIViewController) -> Bool {
        if viewController.tabBarItem.tag == 9 {
            Router.newPage()
            return false
        }
        return true
    }

    // MARK: 抽屉

    func setDrawer(_ open: Bool) {
        drawerOpen = open
        dim.isHidden = false
        view.endEditing(true)
        if open { sidebar.rebuild() }
        drawerLeading.constant = open ? 0 : -drawerWidth - 20
        UIView.animate(withDuration: Theme.shared.animationDuration, delay: 0, options: [.curveEaseOut]) {
            self.dim.alpha = open ? 1 : 0
            self.view.layoutIfNeeded()
        } completion: { _ in
            self.dim.isHidden = !open
        }
        UIAccessibility.post(notification: .screenChanged, argument: open ? sidebar.view : nil)
    }

    @objc private func edgePan(_ g: UIScreenEdgePanGestureRecognizer) {
        let x = g.translation(in: view).x
        switch g.state {
        case .began:
            dim.isHidden = false
            sidebar.rebuild()
        case .changed:
            drawerLeading.constant = min(0, -drawerWidth - 20 + x)
            dim.alpha = min(1, x / drawerWidth)
        default:
            setDrawer(x > drawerWidth / 3 || g.velocity(in: view).x > 500)
        }
    }

    @objc private func closePan(_ g: UIPanGestureRecognizer) {
        let x = min(0, g.translation(in: view).x)
        switch g.state {
        case .changed:
            drawerLeading.constant = x
            dim.alpha = 1 + x / drawerWidth
        case .ended, .cancelled:
            setDrawer(!(x < -drawerWidth / 3 || g.velocity(in: view).x < -500))
        default: break
        }
    }

    // MARK: Shell

    private var currentNav: UINavigationController? { tabs.selectedViewController as? UINavigationController }

    func openPage(_ id: String, block: String?) {
        if drawerOpen { setDrawer(false) }
        presentedViewController?.dismiss(animated: true)
        guard let nav = currentNav else { return }
        if let top = nav.topViewController as? PageViewController, top.pageID == id {
            if let block { top.scrollTo(block: block) }
            return
        }
        let vc = PageViewController(pageID: id, focusBlock: block)
        vc.hidesBottomBarWhenPushed = true
        nav.pushViewController(vc, animated: true)
        // 只保留最近 8 层，旧的页面释放（§14.8：不可见的页面只留轻量状态）
        if nav.viewControllers.count > 9 {
            var vcs = nav.viewControllers
            vcs.removeSubrange(1..<(vcs.count - 8))
            nav.setViewControllers(vcs, animated: false)
        }
    }

    func openHome() {
        tabs.selectedIndex = 0
        currentNav?.popToRootViewController(animated: true)
    }

    func openSearch() {
        tabs.selectedIndex = 1
        currentNav?.popToRootViewController(animated: false)
        (currentNav?.topViewController as? SearchViewController)?.focus()
    }

    func openInbox() {
        tabs.selectedIndex = 2
        currentNav?.popToRootViewController(animated: true)
    }

    func toggleAgent(_ open: Bool?) {
        if open == false {
            if presentedViewController is AgentNavigationController { dismiss(animated: true) }
            return
        }
        let vc = AgentNavigationController(rootViewController: AgentViewController())
        vc.modalPresentationStyle = .fullScreen
        hostController.present(vc, animated: true)
    }

    func showSidebar() { setDrawer(true) }

    func openSettings(_ section: String?) {
        if drawerOpen { setDrawer(false) }
        hostController.presentSheet(SettingsViewController(section: section), medium: false)
    }

    func present(_ vc: UIViewController) {
        if drawerOpen { setDrawer(false) }
        vc.modalPresentationStyle = .fullScreen
        hostController.present(vc, animated: true)
    }
}

final class AgentNavigationController: UINavigationController {}

// MARK: - 平板外壳

/// 平板布局（§19.3 同桌面 §14.2）：最左竖条（智能体、搜索、首页、侧栏开关、收件箱、设置）→ 智能体面板（展开时挤窄右侧）
/// → 侧栏（页面树）→ 主区（页面）→ 右侧面板（大纲 / 反链 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息，由页面打开）。无多标签分屏。
final class PadShellController: UIViewController, Shell {
    private let rail = UIStackView()
    private let railView = UIView()
    private let agentHost = UIView()
    private let sidebar = SidebarViewController()
    private let main = UINavigationController(rootViewController: HomeViewController())
    private let rightHost = UIView()
    private var agentVC: AgentViewController?
    private var rightVC: UIViewController?
    private var agentWidth: NSLayoutConstraint!
    private var sidebarWidth: NSLayoutConstraint!
    private var rightWidth: NSLayoutConstraint!
    private let agentButton = IconButton("assistant", size: 20, label: tr("nav.assistant"))
    private let inboxButton = IconButton("inbox", size: 20, label: tr("inbox.title"))
    private var sidebarOpen = UserDefaults.standard.object(forKey: "ln.pad.sidebar") as? Bool ?? true

    var hostController: UIViewController { main.topViewController ?? self }
    var currentPageID: String? { (main.topViewController as? PageViewController)?.pageID }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        buildRail()
        for v in [railView, agentHost, rightHost] { v.translatesAutoresizingMaskIntoConstraints = false; view.addSubview(v) }
        addChild(sidebar)
        sidebar.view.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(sidebar.view)
        sidebar.didMove(toParent: self)
        addChild(main)
        main.view.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(main.view)
        main.didMove(toParent: self)
        main.navigationBar.tintColor = C.text2
        agentHost.backgroundColor = C.bg
        agentHost.clipsToBounds = true
        rightHost.backgroundColor = C.bg
        rightHost.clipsToBounds = true
        let sep1 = separator(), sep2 = separator(), sep3 = separator(), sep4 = separator()
        agentWidth = agentHost.widthAnchor.constraint(equalToConstant: 0)
        sidebarWidth = sidebar.view.widthAnchor.constraint(equalToConstant: sidebarOpen ? 280 : 0)
        rightWidth = rightHost.widthAnchor.constraint(equalToConstant: 0)
        NSLayoutConstraint.activate([
            railView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            railView.topAnchor.constraint(equalTo: view.topAnchor),
            railView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            railView.widthAnchor.constraint(equalToConstant: 56),
            sep1.leadingAnchor.constraint(equalTo: railView.trailingAnchor),
            agentHost.leadingAnchor.constraint(equalTo: sep1.trailingAnchor),
            agentHost.topAnchor.constraint(equalTo: view.topAnchor), agentHost.bottomAnchor.constraint(equalTo: view.bottomAnchor), agentWidth,
            sep2.leadingAnchor.constraint(equalTo: agentHost.trailingAnchor),
            sidebar.view.leadingAnchor.constraint(equalTo: sep2.trailingAnchor),
            sidebar.view.topAnchor.constraint(equalTo: view.topAnchor), sidebar.view.bottomAnchor.constraint(equalTo: view.bottomAnchor), sidebarWidth,
            sep3.leadingAnchor.constraint(equalTo: sidebar.view.trailingAnchor),
            main.view.leadingAnchor.constraint(equalTo: sep3.trailingAnchor),
            main.view.topAnchor.constraint(equalTo: view.topAnchor), main.view.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            sep4.leadingAnchor.constraint(equalTo: main.view.trailingAnchor),
            rightHost.leadingAnchor.constraint(equalTo: sep4.trailingAnchor),
            rightHost.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            rightHost.topAnchor.constraint(equalTo: view.topAnchor), rightHost.bottomAnchor.constraint(equalTo: view.bottomAnchor), rightWidth,
        ])
        for s in [sep1, sep2, sep3, sep4] {
            NSLayoutConstraint.activate([s.topAnchor.constraint(equalTo: view.topAnchor), s.bottomAnchor.constraint(equalTo: view.bottomAnchor), s.widthAnchor.constraint(equalToConstant: 1 / UIScreen.main.scale)])
        }
        sep2.isHidden = true
        Session.current?.unreadChanged.observe(self) { [weak self] n in self?.inboxButton.active = n > 0 }
        Theme.shared.changed.observe(self) { [weak self] in
            self?.view.backgroundColor = C.bg
            self?.railView.backgroundColor = C.bgSoft
        }
        addKeyCommand(UIKeyCommand(title: tr("nav.search"), action: #selector(cmdSearch), input: "k", modifierFlags: .command))
        addKeyCommand(UIKeyCommand(title: tr("ios.quick_switch"), action: #selector(cmdSwitch), input: "o", modifierFlags: .command))
        addKeyCommand(UIKeyCommand(title: tr("ios.command_palette"), action: #selector(cmdPalette), input: "p", modifierFlags: .command))
        addKeyCommand(UIKeyCommand(title: tr("nav.assistant"), action: #selector(cmdAgent), input: "j", modifierFlags: .command))
        addKeyCommand(UIKeyCommand(title: tr("nav.collapse"), action: #selector(cmdSidebar), input: "\\", modifierFlags: .command))
    }

    private func separator() -> UIView {
        let v = UIView()
        v.backgroundColor = C.border
        v.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(v)
        return v
    }

    private func buildRail() {
        railView.backgroundColor = C.bgSoft
        rail.axis = .vertical
        rail.alignment = .center
        rail.spacing = 10
        let logo = UIButton(type: .system)
        logo.setImage(Icon.image("logo", size: 24, lineWidth: 1.5), for: .normal)
        logo.tintColor = C.text
        logo.addAction(UIAction { _ in Router.home() }, for: .touchUpInside)
        agentButton.addAction(UIAction { [weak self] _ in self?.toggleAgent(nil) }, for: .touchUpInside)
        agentButton.layer.borderWidth = 1
        agentButton.layer.borderColor = C.borderStrong.cgColor
        let items: [UIView] = [
            logo, agentButton,
            IconButton("search", label: tr("nav.search")) { Router.search() },
            IconButton("home", label: tr("nav.home")) { Router.home() },
            IconButton("sidebar", label: tr("nav.collapse")) { [weak self] in self?.toggleSidebar() },
            Spacer(),
            inboxButton,
            IconButton("settings", label: tr("nav.settings")) { Router.settings() },
        ]
        inboxButton.addAction(UIAction { [weak self] _ in self?.openInbox() }, for: .touchUpInside)
        for v in items { rail.addArrangedSubview(v) }
        (items[5] as? Spacer)?.setContentHuggingPriority(.init(1), for: .vertical)
        railView.addSubview(rail)
        rail.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            rail.topAnchor.constraint(equalTo: railView.safeAreaLayoutGuide.topAnchor, constant: 10),
            rail.bottomAnchor.constraint(equalTo: railView.safeAreaLayoutGuide.bottomAnchor, constant: -12),
            rail.centerXAnchor.constraint(equalTo: railView.centerXAnchor),
        ])
    }

    @objc private func cmdSearch() { openSearch() }
    @objc private func cmdSwitch() { present(UINavigationController(rootViewController: QuickSwitcherViewController())) }
    @objc private func cmdPalette() { present(UINavigationController(rootViewController: CommandPaletteViewController())) }
    @objc private func cmdAgent() { toggleAgent(nil) }
    @objc private func cmdSidebar() { toggleSidebar() }

    func toggleSidebar() {
        sidebarOpen.toggle()
        UserDefaults.standard.set(sidebarOpen, forKey: "ln.pad.sidebar")
        sidebarWidth.constant = sidebarOpen ? 280 : 0
        UIView.animate(withDuration: Theme.shared.animationDuration) { self.view.layoutIfNeeded() }
    }

    /// 右侧面板（页面打开；同一个位置给智能体之外的辅助面板，§13.3）。
    func setRightPanel(_ vc: UIViewController?) {
        if let old = rightVC {
            old.willMove(toParent: nil)
            old.view.removeFromSuperview()
            old.removeFromParent()
        }
        rightVC = vc
        if let vc {
            addChild(vc)
            rightHost.addSubview(vc.view)
            vc.view.pin(to: rightHost)
            vc.didMove(toParent: self)
        }
        rightWidth.constant = vc == nil ? 0 : 340
        UIView.animate(withDuration: Theme.shared.animationDuration) { self.view.layoutIfNeeded() }
    }

    var rightPanel: UIViewController? { rightVC }

    // MARK: Shell

    func openPage(_ id: String, block: String?) {
        presentedViewController?.dismiss(animated: true)
        if let top = main.topViewController as? PageViewController, top.pageID == id {
            if let block { top.scrollTo(block: block) }
            return
        }
        main.pushViewController(PageViewController(pageID: id, focusBlock: block), animated: true)
        if main.viewControllers.count > 9 {
            var vcs = main.viewControllers
            vcs.removeSubrange(1..<(vcs.count - 8))
            main.setViewControllers(vcs, animated: false)
        }
    }

    func openHome() {
        main.popToRootViewController(animated: true)
        setRightPanel(nil)
    }

    func openSearch() { present(UINavigationController(rootViewController: SearchViewController())) }

    func openInbox() {
        let vc = InboxViewController()
        hostController.presentSheet(vc)
    }

    func toggleAgent(_ open: Bool?) {
        let want = open ?? (agentVC == nil)
        agentButton.active = want
        if want, agentVC == nil {
            let a = AgentViewController()
            let nav = UINavigationController(rootViewController: a)
            addChild(nav)
            agentHost.addSubview(nav.view)
            nav.view.pin(to: agentHost)
            nav.didMove(toParent: self)
            agentVC = a
            agentWidth.constant = min(420, view.bounds.width * 0.36)
        } else if !want, let a = agentVC, let nav = a.navigationController {
            nav.willMove(toParent: nil)
            nav.view.removeFromSuperview()
            nav.removeFromParent()
            agentVC = nil
            agentWidth.constant = 0
        }
        UIView.animate(withDuration: Theme.shared.animationDuration) { self.view.layoutIfNeeded() }
    }

    func showSidebar() { if !sidebarOpen { toggleSidebar() } }

    func openSettings(_ section: String?) {
        let vc = SettingsViewController(section: section)
        let nav = UINavigationController(rootViewController: vc)
        nav.modalPresentationStyle = .formSheet
        nav.preferredContentSize = CGSize(width: 760, height: 680)
        hostController.present(nav, animated: true)
    }

    func present(_ vc: UIViewController) {
        vc.modalPresentationStyle = .formSheet
        hostController.present(vc, animated: true)
    }
}
