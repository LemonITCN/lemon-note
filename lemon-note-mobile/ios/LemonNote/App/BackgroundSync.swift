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

    /// 对每个有外箱的云端工作区发 sync.now，等到外箱清空或时间用完。
    static func flushOutboxes(deadline: Date) async {
        guard AppCore.shared.isReady, let list = try? await AppCore.shared.call("ws.list") else { return }
        let ids = list["workspaces"].arrayValue.filter { $0["kind"].str == "server" }.map { $0["id"].str }
        var waiting: [String] = []
        for id in ids {
            let st = SyncStatus((try? await AppCore.shared.call("sync.status", ["ws": JSON(id)])) ?? .null)
            if st.pending > 0 {
                _ = try? await AppCore.shared.call("sync.now", ["ws": JSON(id)])
                waiting.append(id)
            }
        }
        while !waiting.isEmpty, Date() < deadline, !Task.isCancelled {
            try? await Task.sleep(nanoseconds: 700_000_000)
            var still: [String] = []
            for id in waiting {
                let st = SyncStatus((try? await AppCore.shared.call("sync.status", ["ws": JSON(id)])) ?? .null)
                if st.pending > 0 && st.state != "offline" && st.state != "error" { still.append(id) }
            }
            waiting = still
        }
    }
}
