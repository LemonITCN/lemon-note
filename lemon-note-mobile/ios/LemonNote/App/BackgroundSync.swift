import BackgroundTasks
import LemonNoteShared
import UIKit

/// 后台补传（§19.2）：进入后台时用 beginBackgroundTask 刷完外箱；另登记 BGAppRefreshTask 定期唤醒推送。
enum BackgroundSync {
    static let taskID = "cn.lemonit.note.refresh"

    static func register() {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: taskID, using: .main) { task in
            MainActor.assumeIsolated {
                guard let t = task as? BGAppRefreshTask else { task.setTaskCompleted(success: false); return }
                handle(t)
            }
        }
    }

    static func schedule() {
        let r = BGAppRefreshTaskRequest(identifier: taskID)
        r.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        try? BGTaskScheduler.shared.submit(r)
    }

    static func handle(_ task: BGAppRefreshTask) {
        schedule()
        let work = Task {
            if !AppCore.shared.isReady { await AppCore.shared.start() }
            await flushOutboxes(deadline: Date().addingTimeInterval(25))
            task.setTaskCompleted(success: true)
        }
        task.expirationHandler = { work.cancel() }
    }

    /// 把所有云端工作区的外箱推到服务器（核心的 sync.flush_all，§19.2）；没推完（或调用失败）再排一次后台刷新。
    static func flushOutboxes(deadline: Date) async {
        guard AppCore.shared.isReady else { return }
        let ms = max(1000, Int(deadline.timeIntervalSinceNow * 1000) - 500)
        do {
            let r = try await AppCore.shared.call("sync.flush_all", ["timeout_ms": JSON(ms)], timeout: Double(ms) / 1000 + 2)
            if !r["done"].boolValue { schedule() }
        } catch {
            schedule()
        }
    }
}
