import Foundation
import LemonNoteShared

#if canImport(LemonNoteCore)
import LemonNoteCore
#elseif canImport(Mobilecore)
import Mobilecore
#endif

#if canImport(LemonNoteCore) || canImport(Mobilecore)
/// 进程内核心（gomobile bind 的 mobile/mobilecore，docs/desktop.md §19.2）：
/// `Start(configJSON, listener)`、`Send(line)`、`Stop()`；核心经 `Listener.OnMessage(line)` 回消息（任意线程）。
/// 消息就是 §4 的 NDJSON 行，所以 RPC 客户端与桌面端一致。
nonisolated final class MobileCoreTransport: NSObject, RPCTransport, MobilecoreListenerProtocol, @unchecked Sendable {
    private let config: String
    private let lock = NSLock()
    private var onLine: (@Sendable (String) -> Void)?
    private var onClose: (@Sendable (String) -> Void)?

    init(config: JSON) {
        self.config = config.encoded()
    }

    static var isAvailable: Bool { true }

    func open(onLine: @escaping @Sendable (String) -> Void, onClose: @escaping @Sendable (String) -> Void) throws {
        lock.lock()
        self.onLine = onLine
        self.onClose = onClose
        lock.unlock()
        var err: NSError?
        let ok = MobilecoreStart(config, self, &err)
        if let err { throw CoreError(code: "core_not_ready", message: err.localizedDescription) }
        if !ok { throw CoreError(code: "core_not_ready", message: "mobilecore.Start") }
    }

    func onMessage(_ line: String?) {
        lock.lock(); let cb = onLine; lock.unlock()
        guard let line else { return }
        // 一次回调可能带多行（实现细节不保证），按行拆开
        if line.contains("\n") {
            for l in line.split(separator: "\n") { cb?(String(l)) }
        } else {
            cb?(line)
        }
    }

    func send(_ line: String) {
        MobilecoreSend(line)
    }

    func close() {
        MobilecoreStop()
        lock.lock(); let cb = onClose; onLine = nil; onClose = nil; lock.unlock()
        cb?("stopped")
    }
}
#else
/// 这个构建没有带核心（Frameworks/LemonNoteCore.xcframework 不存在时）：界面照常编译，启动时提示。
nonisolated final class MobileCoreTransport: RPCTransport, @unchecked Sendable {
    init(config: JSON) {}
    static var isAvailable: Bool { false }
    func open(onLine: @escaping @Sendable (String) -> Void, onClose: @escaping @Sendable (String) -> Void) throws {
        throw CoreError(code: "core_not_ready", message: tr("ios.core.missing"))
    }
    func send(_ line: String) {}
    func close() {}
}
#endif
