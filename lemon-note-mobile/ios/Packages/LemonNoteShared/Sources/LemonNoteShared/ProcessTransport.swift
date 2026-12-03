#if os(macOS)
import Foundation

/// macOS 上的进程传输：拉起 `lemon-note desktop --rpc stdio`，经标准输入输出收发（只用于在 Mac 上跑联调测试；
/// iOS 应用用进程内的 mobilecore，见应用里的 MobileCoreTransport）。
public final class ProcessTransport: RPCTransport, @unchecked Sendable {
    private let binary: String
    private let args: [String]
    private var process: Process?
    private let lock = NSLock()
    private var input: FileHandle?

    public init(binary: String, args: [String]) {
        self.binary = binary
        self.args = args
    }

    public func open(onLine: @escaping @Sendable (String) -> Void, onClose: @escaping @Sendable (String) -> Void) throws {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: binary)
        p.arguments = args
        let inPipe = Pipe(), outPipe = Pipe()
        p.standardInput = inPipe
        p.standardOutput = outPipe
        p.standardError = FileHandle.standardError
        p.terminationHandler = { proc in onClose("exit \(proc.terminationStatus)") }
        try p.run()
        lock.lock()
        process = p
        input = inPipe.fileHandleForWriting
        lock.unlock()
        let fd = outPipe.fileHandleForReading.fileDescriptor
        let t = Thread {
            var buf = [UInt8](repeating: 0, count: 1 << 16)
            var acc: [UInt8] = []
            while true {
                let n = buf.withUnsafeMutableBytes { read(fd, $0.baseAddress, $0.count) }
                if n < 0 && errno == EINTR { continue }
                if n <= 0 { break }
                var start = 0
                for k in 0..<n where buf[k] == 0x0A {
                    acc.append(contentsOf: buf[start..<k])
                    onLine(String(decoding: acc, as: UTF8.self))
                    acc.removeAll(keepingCapacity: true)
                    start = k + 1
                }
                if start < n { acc.append(contentsOf: buf[start..<n]) }
            }
        }
        t.name = "lemon-note.core.stdout"
        t.start()
    }

    public func send(_ line: String) {
        lock.lock(); let h = input; lock.unlock()
        try? h?.write(contentsOf: Data((line + "\n").utf8))
    }

    public func close() {
        lock.lock()
        let h = input
        input = nil
        let p = process
        lock.unlock()
        try? h?.close()
        if let p, p.isRunning {
            DispatchQueue.global().asyncAfter(deadline: .now() + 3) { if p.isRunning { p.terminate() } }
        }
    }
}
#endif
