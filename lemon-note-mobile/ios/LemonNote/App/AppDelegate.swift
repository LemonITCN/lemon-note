import BackgroundTasks
import LemonNoteShared
import UIKit

@main
final class AppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        AppCore.loadBundledStrings()
        // 后台刷新任务必须在启动完成前登记（§19.2：BGAppRefreshTask 定期推送外箱）
        BackgroundSync.register()
        NotificationCenter.default.addObserver(forName: UIApplication.didReceiveMemoryWarningNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { MemoryPressure.handle() }
        }
        // 动态字体大小变化：重算字体、重画（§19 Dynamic Type）
        NotificationCenter.default.addObserver(forName: UIContentSizeCategory.didChangeNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { Theme.shared.refresh() }
        }
        Task { await AppCore.shared.start() }
        return true
    }

    func application(_ application: UIApplication, configurationForConnecting connectingSceneSession: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        UISceneConfiguration(name: "Default", sessionRole: connectingSceneSession.role)
    }

    func applicationWillTerminate(_ application: UIApplication) {
        // 核心关闭前刷外箱、写快照（§5.2）
        AppCore.shared.shutdown()
    }
}

/// 内存警告（§19.2）：释放位图、绘制指令缓存，通知核心释放渲染缓存、关闭非当前工作区的引擎。
enum MemoryPressure {
    static let warned = Signal<Void>()

    static func handle() {
        ImageLoader.shared.purge()
        SceneCache.shared.purge()
        Icon.clearCache()
        AppCore.shared.trimMemory()
        warned.emit(())
    }
}
