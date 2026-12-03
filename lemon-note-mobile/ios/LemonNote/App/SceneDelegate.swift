import LemonNoteShared
import UIKit

final class SceneDelegate: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    private var bgTask: UIBackgroundTaskIdentifier = .invalid

    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options connectionOptions: UIScene.ConnectionOptions) {
        guard let ws = scene as? UIWindowScene else { return }
        let w = UIWindow(windowScene: ws)
        w.rootViewController = RootViewController()
        w.tintColor = C.accent
        window = w
        w.makeKeyAndVisible()
        Theme.shared.applyMode()
    }

    func sceneDidEnterBackground(_ scene: UIScene) {
        // 进入后台：先把编辑器里没提交的块交给核心，再在后台时间里刷完外箱（§19.2）
        PageSessionRegistry.flushAll()
        bgTask = UIApplication.shared.beginBackgroundTask(withName: "ln.outbox") { [weak self] in
            guard let self else { return }
            UIApplication.shared.endBackgroundTask(self.bgTask)
            self.bgTask = .invalid
        }
        Task {
            await BackgroundSync.flushOutboxes(deadline: Date().addingTimeInterval(25))
            if bgTask != .invalid {
                UIApplication.shared.endBackgroundTask(bgTask)
                bgTask = .invalid
            }
        }
        BackgroundSync.schedule()
    }

    func sceneWillEnterForeground(_ scene: UIScene) {
        if let s = Session.current { Task { await s.refreshAll() } }
    }

    func windowScene(_ windowScene: UIWindowScene, didUpdate previousCoordinateSpace: UICoordinateSpace, interfaceOrientation previousInterfaceOrientation: UIInterfaceOrientation,
                     traitCollection previousTraitCollection: UITraitCollection) {
        let dark = windowScene.traitCollection.userInterfaceStyle == .dark
        if dark != (previousTraitCollection.userInterfaceStyle == .dark) {
            AppCore.shared.themeChanged(dark: dark)
            SceneCache.shared.purge()
            Theme.shared.applyMode()
        }
    }
}
