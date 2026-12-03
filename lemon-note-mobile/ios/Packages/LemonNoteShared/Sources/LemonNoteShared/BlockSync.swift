import Foundation

/// 块级同步的账本（同网页版 components/editor/blockSync.ts 的 computeOps，另加 §9.7 的 base_seq）：
/// 记住每个块上次被服务器确认的位置、序号与内容，按当前块列表算出 put / del 操作。纯逻辑，界面负责定时与提交。
public struct SyncLedger {
    public struct Known: Equatable {
        public var seq: Int
        public var position: String
        public var json: String
        /// 上次确认的块内容：put 的合并基准 base_data（§9.7：副本引擎上只认 base_data，不带基准会把别人刚合并进来的字当成删掉）
        public var data: JSON
    }

    public struct Op: Equatable {
        public var op: String // put | del
        public var id: String
        public var type: String
        public var data: JSON
        public var position: String
        public var baseSeq: Int
        public var canonical: String
        /// 合并基准：上次确认的内容（新块没有）
        public var baseData: JSON? = nil

        public var body: JSON {
            if op == "del" { return ["op": "del", "id": JSON(id), "base_version": JSON(baseSeq), "base_seq": JSON(baseSeq)] }
            var b: JSON = ["op": "put", "id": JSON(id), "type": JSON(type), "data": data, "position": JSON(position),
                           "base_version": JSON(baseSeq), "base_seq": JSON(baseSeq)]
            if let baseData { b["base_data"] = baseData }
            return b
        }
    }

    public private(set) var known: [String: Known] = [:]

    public init(_ blocks: [BlockDoc] = []) {
        for b in blocks { known[b.id] = Known(seq: b.seq, position: b.position, json: b.data.canonical(), data: b.data) }
    }

    public func known(_ id: String) -> Known? { known[id] }

    /// 本地内容与服务器确认的不同（新建未提交的块也算）。
    public func isDirty(_ b: BlockDoc) -> Bool {
        guard let k = known[b.id] else { return true }
        return k.json != b.data.canonical()
    }

    /// 按块列表分配位置：保持相对顺序不变的已有块沿用原位置，其余在前后之间取新位置。
    public func positions(_ blocks: [BlockDoc]) -> [String] {
        var idxs: [Int] = []
        var poss: [String] = []
        var seen = Set<String>()
        for (i, b) in blocks.enumerated() {
            if let k = known[b.id], !seen.contains(b.id) { idxs.append(i); poss.append(k.position) }
            seen.insert(b.id)
        }
        let keep = Set(FracIndex.lis(poss).map { idxs[$0] })
        seen.removeAll()
        var out: [String] = []
        var prev: String? = nil
        for i in 0..<blocks.count {
            let id = blocks[i].id
            let pos: String
            if keep.contains(i), !seen.contains(id), let k = known[id] {
                pos = k.position
            } else {
                var next: String? = nil
                for j in (i + 1)..<max(i + 1, blocks.count) where keep.contains(j) { next = known[blocks[j].id]?.position; break }
                pos = FracIndex.safeBetween(prev, next)
            }
            out.append(pos)
            prev = pos
            seen.insert(id)
        }
        return out
    }

    /// 当前块列表相对账本的操作。
    public func computeOps(_ blocks: [BlockDoc]) -> [Op] {
        let pos = positions(blocks)
        var ops: [Op] = []
        var present = Set<String>()
        for (i, b) in blocks.enumerated() {
            guard !b.id.isEmpty, !present.contains(b.id) else { continue }
            present.insert(b.id)
            let cj = b.data.canonical()
            let k = known[b.id]
            if let k, k.json == cj, k.position == pos[i] { continue }
            ops.append(Op(op: "put", id: b.id, type: b.data["type"].string ?? b.type, data: b.data, position: pos[i], baseSeq: k?.seq ?? 0, canonical: cj,
                          baseData: k?.data))
        }
        for (id, k) in known where !present.contains(id) {
            ops.append(Op(op: "del", id: id, type: "", data: .null, position: k.position, baseSeq: k.seq, canonical: "", baseData: nil))
        }
        return ops
    }

    /// 服务器确认了一个操作。merged：服务器合并后的内容（§9.7），没有时就是提交的内容。
    public mutating func confirm(_ op: Op, seq: Int, merged: JSON?, deleted: Bool) {
        if op.op == "del" || deleted { known[op.id] = nil; return }
        let d = merged ?? op.data
        known[op.id] = Known(seq: seq, position: op.position, json: d.canonical(), data: d)
    }

    /// 远端推来的块变化（已经应用到本地）。
    public mutating func applyRemote(id: String, deleted: Bool, data: JSON?, position: String?, seq: Int) {
        if deleted { known[id] = nil; return }
        let d = data ?? known[id]?.data ?? .null
        known[id] = Known(seq: seq, position: position ?? known[id]?.position ?? "", json: d.canonical(), data: d)
    }

    public mutating func forget(_ id: String) { known[id] = nil }
}

/// edit.apply 结果合进页面块列表（§11）。
public enum EditMerge {
    /// doc：页面当前块；input：交给 edit.apply 的块 id（连续）；before / after：上下文块 id；
    /// result：返回的块（按顺序，替换输入范围；上下文块出现在结果里表示被改了）；removed：被删掉的块 id。
    public static func apply(doc: [BlockDoc], input: [String], before: String?, after: String?, result: [JSON], removed: [String]) -> [BlockDoc] {
        let removedSet = Set(removed)
        let resultIDs = result.map { $0["attrs"]["id"].str }
        let resultSet = Set(resultIDs)
        var span = input
        if let b = before { span.insert(b, at: 0) }
        if let a = after { span.append(a) }
        let spanSet = Set(span)
        guard let start = doc.firstIndex(where: { spanSet.contains($0.id) }) else {
            // 范围里的块都不在了（并发删除）：结果追加到末尾
            return doc.filter { !removedSet.contains($0.id) } + result.map { block(from: $0, old: nil) }
        }
        var end = start
        for (i, b) in doc.enumerated() where spanSet.contains(b.id) { end = i }
        let old = Dictionary(doc.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        var middle: [BlockDoc] = []
        // 没被改也没被删的前置上下文留在最前
        if let b = before, !resultSet.contains(b), !removedSet.contains(b), let ob = old[b] { middle.append(ob) }
        for r in result { middle.append(block(from: r, old: old[r["attrs"]["id"].str])) }
        if let a = after, !resultSet.contains(a), !removedSet.contains(a), let oa = old[a] { middle.append(oa) }
        // 范围内既不在结果里也没被删的输入块（核心没提到）：保留
        for id in input where !resultSet.contains(id) && !removedSet.contains(id) {
            if let ob = old[id], !middle.contains(where: { $0.id == id }) { middle.append(ob) }
        }
        var out = Array(doc[..<start])
        out += middle
        out += doc[(end + 1)...].filter { !removedSet.contains($0.id) && !resultSet.contains($0.id) }
        return out.filter { !removedSet.contains($0.id) || resultSet.contains($0.id) }
    }

    static func block(from data: JSON, old: BlockDoc?) -> BlockDoc {
        var d = data
        var id = d["attrs"]["id"].str
        if id.isEmpty { id = newBlockID(); d["attrs"]["id"] = JSON(id) }
        return BlockDoc(id: id, type: d["type"].str, position: old?.position ?? "", data: d, seq: old?.seq ?? 0)
    }
}

/// 通用撤销栈：连续同类操作在合并窗口内并成一步（§14.5：连续输入 500 ms 内合并），有上限。
public struct UndoStack<Entry> {
    public struct Item {
        public var entry: Entry
        public var key: String?
        public var at: Date
    }

    public private(set) var undoItems: [Item] = []
    public private(set) var redoItems: [Item] = []
    public let limit: Int
    public let window: TimeInterval

    public init(limit: Int = 200, window: TimeInterval = 0.5) {
        self.limit = limit
        self.window = window
    }

    public var canUndo: Bool { !undoItems.isEmpty }
    public var canRedo: Bool { !redoItems.isEmpty }

    /// 记一步。key 相同且在合并窗口内时调用 merge 把新的并进上一步。
    public mutating func push(_ e: Entry, key: String? = nil, now: Date = Date(), merge: ((inout Entry, Entry) -> Void)? = nil) {
        redoItems.removeAll()
        if let key, let merge, var last = undoItems.last, last.key == key, now.timeIntervalSince(last.at) <= window {
            merge(&last.entry, e)
            last.at = now
            undoItems[undoItems.count - 1] = last
            return
        }
        undoItems.append(Item(entry: e, key: key, at: now))
        if undoItems.count > limit { undoItems.removeFirst(undoItems.count - limit) }
    }

    /// 打断合并（光标移动、切换块后，下一次输入另起一步）。
    public mutating func breakCoalescing() {
        if var last = undoItems.last { last.key = nil; undoItems[undoItems.count - 1] = last }
    }

    public mutating func popUndo() -> Entry? {
        guard let it = undoItems.popLast() else { return nil }
        redoItems.append(it)
        return it.entry
    }

    public mutating func popRedo() -> Entry? {
        guard let it = redoItems.popLast() else { return nil }
        undoItems.append(it)
        return it.entry
    }

    public mutating func clear() { undoItems.removeAll(); redoItems.removeAll() }
}
