import Foundation

/// 一个顶层块（spec §5.1）：id、类型、分数索引位置、ProseMirror JSON、版本。
struct BlockDoc {
    var id: String
    var json: JSON
    var position: String
    var version: Int
    var seq: Int
}

/// 编辑器与工作区引擎之间的块级同步（同网页版 blockSync.ts，§11 / §9.7）：
/// 本地改动 150 ms 后（静止时立即）按块 id 与上次确认的状态比对，得出 put / del 操作提交（带 base_version 与 base_seq）。
final class BlockSync {
    struct Known { var version: Int; var seq: Int; var position: String; var json: String; var data: JSON }
    private(set) var known: [String: Known] = [:]
    private let pageID: String
    private var timer: Task<Void, Never>?
    private var inflight = false
    private(set) var pending = false
    private var destroyed = false
    var current: () -> [BlockDoc] = { [] }
    var onState: ((String) -> Void)?
    var onConflict: (() -> Void)?
    var onError: ((Error) -> Void)?
    /// 提交后服务器返回的合并结果（CRDT 合并后的 data，§9.7）
    var onMerged: (([String: JSON]) -> Void)?

    init(pageID: String, initial: [BlockDoc]) {
        self.pageID = pageID
        for b in initial { known[b.id] = Known(version: b.version, seq: b.seq, position: b.position, json: b.json.canonical(), data: b.json) }
    }

    var dirty: Bool { pending || inflight }

    func schedule(immediate: Bool = false) {
        guard !destroyed else { return }
        pending = true
        onState?("saving")
        timer?.cancel()
        let delay: UInt64 = immediate ? 0 : 150_000_000
        timer = Task { @MainActor [weak self] in
            if delay > 0 { try? await Task.sleep(nanoseconds: delay) }
            if Task.isCancelled { return }
            await self?.flush()
        }
    }

    /// 远端改动应用后同步已确认状态（不再当本地改动提交）。
    func acknowledge(_ id: String, json: JSON, position: String, version: Int, seq: Int) {
        known[id] = Known(version: version, seq: seq, position: position, json: json.canonical(), data: json)
    }

    func forget(_ id: String) { known[id] = nil }

    func isDirty(_ id: String, json: JSON) -> Bool {
        guard let k = known[id] else { return true }
        return k.json != json.canonical()
    }

    /// 计算操作：保持相对顺序不变的已有块沿用原位置（最长递增子序列），其余在邻居之间取新位置。
    private func computeOps() -> ([JSON], [String: String], [String: String]) {
        let nodes = current()
        var idxs: [Int] = [], poss: [String] = []
        var seen = Set<String>()
        for (i, n) in nodes.enumerated() {
            if let k = known[n.id], !seen.contains(n.id) { idxs.append(i); poss.append(k.position) }
            seen.insert(n.id)
        }
        let keep = Set(FracIdx.lis(poss).map { idxs[$0] })
        seen.removeAll()
        var positions: [String] = []
        var prev: String?
        for i in nodes.indices {
            let id = nodes[i].id
            var pos: String
            if keep.contains(i), !seen.contains(id) { pos = known[id]!.position } else {
                var next: String?
                for j in (i + 1)..<max(i + 1, nodes.count) where keep.contains(j) { next = known[nodes[j].id]!.position; break }
                pos = FracIdx.between(prev, next)
                if let n = next, pos >= n { pos = FracIdx.between(prev, nil) }
            }
            positions.append(pos)
            prev = pos
            seen.insert(id)
        }
        var ops: [JSON] = []
        var canon: [String: String] = [:]
        var posOut: [String: String] = [:]
        var present = Set<String>()
        for (i, n) in nodes.enumerated() {
            guard !n.id.isEmpty, !present.contains(n.id) else { continue }
            present.insert(n.id)
            let cj = n.json.canonical()
            let k = known[n.id]
            if let k, k.json == cj, k.position == positions[i] { continue }
            var op: JSON = ["op": "put", "id": JSON(n.id), "type": JSON(PM.type(n.json)), "data": n.json, "position": JSON(positions[i]), "base_version": JSON(k?.version ?? 0)]
            // 合并基准（§9.7，防丢字）：上次确认的该块内容优先，其次 base_seq
            if let k { op["base_data"] = k.data }
            if let s = k?.seq, s > 0 { op["base_seq"] = JSON(s) }
            ops.append(op)
            canon[n.id] = cj
            posOut[n.id] = positions[i]
        }
        for (id, k) in known where !present.contains(id) { ops.append(["op": "del", "id": JSON(id), "base_version": JSON(k.version)]) }
        return (ops, canon, posOut)
    }

    /// 立即提交。
    func flush() async {
        timer?.cancel()
        timer = nil
        if inflight {
            // 等进行中的提交结束再来一次
            while inflight { try? await Task.sleep(nanoseconds: 20_000_000) }
            if pending { await flush() }
            return
        }
        guard pending else { return }
        pending = false
        let (ops, canon, positions) = computeOps()
        if ops.isEmpty { onState?("saved"); return }
        inflight = true
        defer { inflight = false }
        do {
            let r = try await API.post("/api/pages/\(pageID)/ops", ["ops": .array(ops)])
            var conflict = false
            var merged: [String: JSON] = [:]
            for res in r["results"].arrayValue {
                let id = res["id"].str
                guard let op = ops.first(where: { $0["id"].str == id }) else { continue }
                if res["conflict"].boolValue { conflict = true }
                if op["op"].str == "del" || res["deleted"].boolValue { known[id] = nil; continue }
                var cj = canon[id] ?? op["data"].canonical()
                var data = op["data"]
                // 服务器做了字符级合并（§9.7）：以合并后的 data 为准
                if res["data"].isObject {
                    cj = res["data"].canonical()
                    data = res["data"]
                    if cj != canon[id] { merged[id] = res["data"] }
                }
                known[id] = Known(version: res["version"].int ?? (known[id]?.version ?? 0) + 1, seq: res["seq"].int ?? known[id]?.seq ?? 0, position: positions[id] ?? "", json: cj, data: data)
            }
            if !merged.isEmpty { onMerged?(merged) }
            if conflict { onConflict?() }
            onState?(pending ? "saving" : "saved")
        } catch {
            pending = true
            let offline = (error as? CoreError).map { $0.code == "server_offline" || $0.code == "network" } ?? false
            onState?(offline ? "offline" : "error")
            onError?(error)
            if !destroyed {
                timer = Task { @MainActor [weak self] in
                    try? await Task.sleep(nanoseconds: offline ? 5_000_000_000 : 3_000_000_000)
                    if Task.isCancelled { return }
                    await self?.flush()
                }
            }
            return
        }
        if pending { schedule() }
    }

    func destroy() {
        destroyed = true
        timer?.cancel()
        timer = nil
    }
}
