import AppKit
import Darwin

/// 「资源计数」诊断（docs/desktop.md §14.8）：统计存活的页面视图、块视图、文本视图、Scene、位图、标签等数量。
/// 各类在 init 里 inc、deinit 里 dec；deinit 不在主线程隔离里，所以计数器是带锁的 nonisolated 类型。
/// 「关于 → 诊断」与 --selftest-ui 读它判断有没有泄漏。
nonisolated public final class ResourceCounter: @unchecked Sendable {
    public static let shared = ResourceCounter()
    private let lock = NSLock()
    private var counts: [String: Int] = [:]
    private var bytes: [String: Int] = [:]

    public func inc(_ kind: String, bytes b: Int = 0) {
        lock.lock(); counts[kind, default: 0] += 1; if b > 0 { bytes[kind, default: 0] += b }; lock.unlock()
    }

    public func dec(_ kind: String, bytes b: Int = 0) {
        lock.lock(); counts[kind, default: 0] -= 1; if b > 0 { bytes[kind, default: 0] -= b }; lock.unlock()
    }

    public func reset(kind: String) { lock.lock(); counts[kind] = 0; lock.unlock() }

    public func snapshot() -> [String: Int] { lock.lock(); defer { lock.unlock() }; return counts }
    public func byteSnapshot() -> [String: Int] { lock.lock(); defer { lock.unlock() }; return bytes }

    public func count(_ kind: String) -> Int { lock.lock(); defer { lock.unlock() }; return counts[kind] ?? 0 }

    /// 进程常驻内存（phys_footprint，与活动监视器「内存」一致）。
    public static func footprintMB() -> Double {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<natural_t>.size)
        let kr = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count) }
        }
        guard kr == KERN_SUCCESS else { return 0 }
        return Double(info.phys_footprint) / 1_048_576
    }

    /// 堆上正在使用的字节（所有 malloc 区）。
    public static func heapInUseMB() -> Double {
        var st = malloc_statistics_t()
        malloc_zone_statistics(nil, &st)
        return Double(st.size_in_use) / 1_048_576
    }

    /// 把空闲的堆页还给系统（「释放内存」与自测量内存前用；不影响正在使用的对象）。
    public static func relieve() { malloc_zone_pressure_relief(nil, 0) }

    /// 诊断里显示的文本。
    public func report() -> String {
        let c = snapshot()
        let b = byteSnapshot()
        var lines = c.keys.sorted().map { k -> String in
            let extra = (b[k] ?? 0) > 0 ? String(format: "  (%.1f MB)", Double(b[k]!) / 1_048_576) : ""
            return "\(k): \(c[k]!)\(extra)"
        }
        lines.append(String(format: "memory: %.1f MB (heap in use %.1f MB)", ResourceCounter.footprintMB(), ResourceCounter.heapInUseMB()))
        return lines.joined(separator: "\n")
    }
}

/// 位图缓存（§14.8：按显示尺寸解码、LRU 总量 ≤ 64 MB、离开页面立即释放该页面的位图）。
public final class BitmapCache {
    public static let shared = BitmapCache()
    private struct Entry { let image: NSImage; let bytes: Int; var page: String; var used: UInt64 }
    private var entries: [String: Entry] = [:]
    private var total = 0
    private var clock: UInt64 = 0
    public let limit = 64 << 20

    public func get(_ key: String) -> NSImage? {
        guard var e = entries[key] else { return nil }
        clock += 1
        e.used = clock
        entries[key] = e
        return e.image
    }

    public func put(_ key: String, _ image: NSImage, page: String) {
        let px = image.representations.first.map { $0.pixelsWide * $0.pixelsHigh } ?? Int(image.size.width * image.size.height * 4)
        let bytes = max(1, px * 4)
        if let old = entries[key] { total -= old.bytes; ResourceCounter.shared.dec("bitmap", bytes: old.bytes) }
        clock += 1
        entries[key] = Entry(image: image, bytes: bytes, page: page, used: clock)
        total += bytes
        ResourceCounter.shared.inc("bitmap", bytes: bytes)
        while total > limit, let victim = entries.min(by: { $0.value.used < $1.value.used })?.key { drop(victim) }
    }

    private func drop(_ key: String) {
        guard let e = entries.removeValue(forKey: key) else { return }
        total -= e.bytes
        ResourceCounter.shared.dec("bitmap", bytes: e.bytes)
    }

    /// 离开页面：释放这个页面的全部位图。
    public func releasePage(_ page: String) {
        for (k, e) in entries where e.page == page { drop(k) }
    }

    public func clear() { for k in Array(entries.keys) { drop(k) } }

    /// 按显示尺寸解码图片（不把原图整张解进内存）。
    nonisolated public static func decode(path: String, maxPixel: CGFloat) -> CGImage? {
        guard let src = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil) else { return nil }
        let opts: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
                                     kCGImageSourceThumbnailMaxPixelSize: max(32, Int(maxPixel)), kCGImageSourceShouldCacheImmediately: true]
        return CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary)
    }
}
