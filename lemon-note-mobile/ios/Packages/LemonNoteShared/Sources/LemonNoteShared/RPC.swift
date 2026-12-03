import Foundation

/// 核心或服务端返回的错误（docs/desktop.md §4.1：code / message / status / extra）。
public struct CoreError: Error, Sendable, CustomStringConvertible, Equatable {
    public let code: String
    public let message: String
    public let status: Int
    public let extra: JSON

    public init(code: String, message: String = "", status: Int = 0, extra: JSON = .null) {
        self.code = code
        self.message = message
        self.status = status
        self.extra = extra
    }

    public init(json e: JSON) {
        self.init(code: e["code"].str.isEmpty ? "error" : e["code"].str, message: e["message"].str, status: e["status"].intValue, extra: e["extra"])
    }

    public var description: String { message.isEmpty ? code : message }
    public var isCanceled: Bool { code == "canceled" }
    /// 离线类错误：界面不弹错误，只在同步状态里体现。
    public var isOffline: Bool { code == "server_offline" || code == "not_cached" || code == "network" }
}

/// 把任意错误变成给人看的一句话：优先用 errors.<code> 词条，其次服务端说明（同网页版 errorText）。
public func errorText(_ e: Error) -> String {
    if let c = e as? CoreError {
        let key = "errors." + c.code
        if L10n.lang == "en", L10n.has(key) { return tr(key) }
        if !c.message.isEmpty { return c.message }
        return L10n.has(key) ? tr(key) : c.code
    }
    if e is CancellationError { return tr("errors.canceled") }
    return (e as NSError).localizedDescription
}

/// RPC 的传输层：桌面端是核心进程的标准输入输出，移动端是进程内的 gomobile 绑定（docs/desktop.md §19.2）。
/// 收到的每一行原样交给 onLine（任意线程）；传输结束时调用 onClose。
public protocol RPCTransport: AnyObject, Sendable {
    func open(onLine: @escaping @Sendable (String) -> Void, onClose: @escaping @Sendable (String) -> Void) throws
    func send(_ line: String)
    func close()
}

/// 取消请求用的编号（任意线程分配，从 2^40 起，与主线程的普通请求编号不撞）。
final class CancelIDs: @unchecked Sendable {
    private let lock = NSLock()
    private var next: Int = 1 << 40
    func take() -> Int {
        lock.lock(); defer { lock.unlock() }
        next += 1
        return next
    }
}

/// NDJSON RPC 客户端（docs/desktop.md §4.1）：请求一律 async/await；后台线程收消息并解析，切回主线程派发；
/// Task 取消即发 cancel。事件处理按 owner 弱引用登记，owner 释放后自动失效（§14.8）。
@MainActor
public final class RPCClient {
    public enum State: Equatable, Sendable {
        case idle
        case open
        case closed(String)
    }

    public private(set) var state: State = .idle
    public var onStateChange: ((State) -> Void)?
    /// 每条事件（诊断面板、自测用）
    public var onAnyEvent: ((String, JSON) -> Void)?

    private let transport: RPCTransport
    private var nextID = 1
    private var pending: [Int: CheckedContinuation<JSON, Error>] = [:]
    private struct Handler { weak var owner: AnyObject?; let token: Int; let fn: (JSON) -> Void }
    private var handlers: [String: [Handler]] = [:]
    private var nextToken = 1
    private let cancelIDs = CancelIDs()

    public init(transport: RPCTransport) {
        self.transport = transport
    }

    /// 打开传输。之后才能 call。
    public func start() throws {
        try transport.open(onLine: { [weak self] line in
            guard !line.isEmpty else { return }
            let msg: JSON
            do { msg = try JSON.parse(line) } catch { return }
            DispatchQueue.main.async {
                MainActor.assumeIsolated { self?.dispatch(msg) }
            }
        }, onClose: { [weak self] reason in
            DispatchQueue.main.async {
                MainActor.assumeIsolated { self?.closed(reason) }
            }
        })
        setState(.open)
    }

    public func stop() {
        transport.close()
        closed("stopped")
    }

    private func closed(_ reason: String) {
        guard state != .closed(reason) else { return }
        let waiting = pending
        pending.removeAll()
        let err = CoreError(code: "core_not_ready", message: reason)
        for (_, c) in waiting { c.resume(throwing: err) }
        setState(.closed(reason))
    }

    private func setState(_ s: State) {
        state = s
        onStateChange?(s)
    }

    /// 进行中的请求数（诊断用）。
    public var pendingCount: Int { pending.count }

    /// 调用一个核心方法。Task 被取消时发 cancel（核心回 canceled）。timeout 秒后回 timeout。
    @discardableResult
    public func call(_ method: String, _ params: JSON = [:], timeout: Double? = nil) async throws -> JSON {
        if Task.isCancelled { throw CancellationError() }
        guard state == .open else { throw CoreError(code: "core_not_ready", message: tr("errors.core_not_ready")) }
        let id = nextID
        nextID += 1
        var req: JSON = ["id": JSON(id), "m": JSON(method)]
        req["p"] = params
        let line = req.encoded()
        let transport = self.transport
        let cancelIDs = self.cancelIDs
        var timer: DispatchWorkItem?
        if let t = timeout {
            let w = DispatchWorkItem { [weak self] in
                MainActor.assumeIsolated {
                    guard let self, let c = self.pending.removeValue(forKey: id) else { return }
                    transport.send("{\"id\":\(cancelIDs.take()),\"m\":\"cancel\",\"p\":{\"target\":\(id)}}")
                    c.resume(throwing: CoreError(code: "timeout", message: tr("errors.timeout")))
                }
            }
            timer = w
            DispatchQueue.main.asyncAfter(deadline: .now() + t, execute: w)
        }
        defer { timer?.cancel() }
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<JSON, Error>) in
                pending[id] = c
                transport.send(line)
            }
        } onCancel: {
            transport.send("{\"id\":\(cancelIDs.take()),\"m\":\"cancel\",\"p\":{\"target\":\(id)}}")
        }
    }

    /// 不等结果的调用（失败忽略）。
    public func fire(_ method: String, _ params: JSON = [:]) {
        Task { _ = try? await call(method, params) }
    }

    func dispatch(_ msg: JSON) {
        if let ev = msg["ev"].string {
            let p = msg["p"]
            onAnyEvent?(ev, p)
            emit(ev, p)
            return
        }
        guard let id = msg["id"].int, let c = pending.removeValue(forKey: id) else { return }
        let e = msg["e"]
        if !e.isNull { c.resume(throwing: CoreError(json: e)) } else { c.resume(returning: msg["r"]) }
    }

    /// 本地派发一个事件（测试、以及界面内部转发用）。
    public func emit(_ ev: String, _ p: JSON) {
        guard var list = handlers[ev] else { return }
        list.removeAll { $0.owner == nil }
        handlers[ev] = list
        for h in list { h.fn(p) }
    }

    /// 订阅核心事件，owner 释放后自动失效；返回的令牌可用于提前取消。
    @discardableResult
    public func on(_ event: String, owner: AnyObject, _ fn: @escaping (JSON) -> Void) -> Int {
        let tok = nextToken
        nextToken += 1
        handlers[event, default: []].append(Handler(owner: owner, token: tok, fn: fn))
        return tok
    }

    public func off(_ token: Int) {
        for (k, v) in handlers { handlers[k] = v.filter { $0.token != token } }
    }

    /// 某个 owner 的全部订阅（释放视图控制器前调用）。
    public func off(owner: AnyObject) {
        for (k, v) in handlers { handlers[k] = v.filter { $0.owner !== owner && $0.owner != nil } }
    }

    /// 存活的事件订阅数（「资源计数」诊断用，§14.8）。
    public var handlerCount: Int { handlers.values.reduce(0) { $0 + $1.filter { $0.owner != nil }.count } }
}

/// 测试与预览用的内存传输：请求交给 handler 同步回答。
public final class MockTransport: RPCTransport, @unchecked Sendable {
    public typealias Handler = @Sendable (_ method: String, _ params: JSON) -> Result<JSON, CoreError>
    private let lock = NSLock()
    private var onLine: (@Sendable (String) -> Void)?
    private let handler: Handler
    public private(set) var sent: [JSON] = []

    public init(handler: @escaping Handler) { self.handler = handler }

    public func open(onLine: @escaping @Sendable (String) -> Void, onClose: @escaping @Sendable (String) -> Void) throws {
        lock.lock(); self.onLine = onLine; lock.unlock()
    }

    public func send(_ line: String) {
        guard let req = try? JSON.parse(line) else { return }
        lock.lock(); sent.append(req); let cb = onLine; lock.unlock()
        let m = req["m"].str
        if m == "cancel" { return }
        let id = req["id"].intValue
        let r = handler(m, req["p"])
        var resp: JSON = ["id": JSON(id)]
        switch r {
        case .success(let v): resp["r"] = v
        case .failure(let e): resp["e"] = ["code": JSON(e.code), "message": JSON(e.message)]
        }
        let text = resp.encoded()
        DispatchQueue.global().async { cb?(text) }
    }

    /// 模拟核心推一个事件。
    public func push(event: String, _ p: JSON) {
        lock.lock(); let cb = onLine; lock.unlock()
        let text = JSON.obj([("ev", JSON(event)), ("p", p)]).encoded()
        DispatchQueue.global().async { cb?(text) }
    }

    public func close() {}
}
