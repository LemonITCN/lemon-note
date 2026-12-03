import ImageIO
import LemonNoteShared
import QuickLook
import UIKit
import UniformTypeIdentifiers

/// 附件位图：经核心 api.download 取到本机路径（副本里已有就直接给），按显示尺寸解码（不解码原图到内存），
/// LRU 上限 32 MB（§19.3 手机上限）；离开页面时按页面释放（§14.8）。
final class ImageLoader {
    static let shared = ImageLoader()

    private let cache = LRUCache<String, UIImage>(limit: 32 * 1024 * 1024)
    private var owners: [String: Set<String>] = [:]
    private var inflight: [String: Task<UIImage?, Never>] = [:]
    private var paths: [String: String] = [:]

    func image(ws: String, fileID: String, maxPixel: CGFloat, owner: String? = nil) async -> UIImage? {
        let px = Int(max(32, min(4096, maxPixel)).rounded(.up) / 64 + 1) * 64
        let key = "\(ws)|\(fileID)|\(px)"
        if let owner { owners[owner, default: []].insert(key) }
        if let im = cache.get(key) { return im }
        if let t = inflight[key] { return await t.value }
        let t = Task<UIImage?, Never> { [weak self] in
            guard let path = await self?.localPath(ws: ws, fileID: fileID) else { return nil }
            let im = await Task.detached(priority: .userInitiated) { ImageLoader.decode(path: path, maxPixel: CGFloat(px)) }.value
            return im
        }
        inflight[key] = t
        let im = await t.value
        inflight[key] = nil
        if let im, let cg = im.cgImage {
            cache.set(key, im, cost: cg.bytesPerRow * cg.height)
            ResourceCounter.inc("bitmap.decoded")
        }
        return im
    }

    /// 取附件的本机路径（api.download，§4.2）。
    func localPath(ws: String, fileID: String) async -> String? {
        let k = ws + "|" + fileID
        if let p = paths[k], FileManager.default.fileExists(atPath: p) { return p }
        guard let r = try? await AppCore.shared.call("api.download", ["ws": JSON(ws), "file_id": JSON(fileID)]) else { return nil }
        let p = r["path"].str
        guard !p.isEmpty else { return nil }
        paths[k] = p
        return p
    }

    nonisolated static func decode(path: String, maxPixel: CGFloat) -> UIImage? {
        let url = URL(fileURLWithPath: path) as CFURL
        guard let src = CGImageSourceCreateWithURL(url, [kCGImageSourceShouldCache: false] as CFDictionary) else { return nil }
        let opts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixel,
        ]
        guard let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary) else { return nil }
        return UIImage(cgImage: cg)
    }

    /// 原图尺寸（排版占位用，不解码）。
    nonisolated static func pixelSize(path: String) -> CGSize? {
        guard let src = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil),
              let p = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
              let w = p[kCGImagePropertyPixelWidth] as? CGFloat, let h = p[kCGImagePropertyPixelHeight] as? CGFloat else { return nil }
        return CGSize(width: w, height: h)
    }

    /// 页面关闭：释放这个页面用过的位图。
    func release(owner: String) {
        guard let keys = owners.removeValue(forKey: owner) else { return }
        let stillUsed = owners.values.reduce(into: Set<String>()) { $0.formUnion($1) }
        for k in keys where !stillUsed.contains(k) { cache.remove(k) }
    }

    func purge() {
        cache.removeAll()
        owners.removeAll()
    }

    var bytes: Int { cache.total }
    var count: Int { cache.count }
}

/// 附件：上传（相册、相机、文件）与原生预览（QuickLook，§6.6 / §19.3）。
enum Attachments {
    /// 上传本机文件为附件（api.upload），返回与 POST /api/files 相同的结构。
    static func upload(ws: String, url: URL, pageID: String?, name: String? = nil) async throws -> JSON {
        var p: JSON = ["ws": JSON(ws), "local_path": JSON(url.path)]
        if let pageID { p["page_id"] = JSON(pageID) }
        if let name { p["name"] = JSON(name) }
        let r = try await AppCore.shared.call("api.upload", p, timeout: 600)
        return r["file"].isObject ? r["file"] : r
    }

    /// 写临时文件（相册、相机得到的是数据）。
    static func temp(_ data: Data, name: String) throws -> URL {
        let dir = AppCore.tempDir.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let u = dir.appendingPathComponent(name)
        try data.write(to: u)
        return u
    }

    /// 预览附件：取到本机后复制成带原文件名的临时文件（QuickLook 按扩展名判断类型）。
    static func preview(from vc: UIViewController, ws: String, fileID: String, name: String) async {
        guard let path = await ImageLoader.shared.localPath(ws: ws, fileID: fileID) else {
            Toast.show(tr("ios.file.unavailable"), .error)
            return
        }
        let src = URL(fileURLWithPath: path)
        var target = src
        if src.lastPathComponent != name, !name.isEmpty {
            let dir = AppCore.tempDir.appendingPathComponent("preview-" + fileID, isDirectory: true)
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let dst = dir.appendingPathComponent(name.replacingOccurrences(of: "/", with: "_"))
            if !FileManager.default.fileExists(atPath: dst.path) {
                try? FileManager.default.linkItem(at: src, to: dst)
                if !FileManager.default.fileExists(atPath: dst.path) { try? FileManager.default.copyItem(at: src, to: dst) }
            }
            if FileManager.default.fileExists(atPath: dst.path) { target = dst }
        }
        let ql = QLPreviewController()
        let ds = PreviewSource(url: target)
        ql.dataSource = ds
        objc_setAssociatedObject(ql, &PreviewSource.key, ds, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        vc.present(ql, animated: true)
    }
}

final class PreviewSource: NSObject, QLPreviewControllerDataSource {
    nonisolated(unsafe) static var key: UInt8 = 0
    let url: URL
    init(url: URL) { self.url = url }
    func numberOfPreviewItems(in controller: QLPreviewController) -> Int { 1 }
    func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> QLPreviewItem { url as NSURL }
}
