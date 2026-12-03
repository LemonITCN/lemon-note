#if os(macOS)
import XCTest
@testable import LemonNoteShared

/// 与真核心联调（同一套 NDJSON 协议，§4；iOS 上是进程内 mobilecore，这里在 Mac 上拉起 `lemon-note desktop --rpc stdio`）。
/// 设置环境变量 LEMON_NOTE_CORE 指向编好的 lemon-note 程序时才跑：
///   go build -o /tmp/lemon-note ./cmd/lemon-note && LEMON_NOTE_CORE=/tmp/lemon-note swift test
@MainActor
final class CoreIntegrationTests: XCTestCase {
    private func client() throws -> (RPCClient, URL) {
        guard let bin = ProcessInfo.processInfo.environment["LEMON_NOTE_CORE"], FileManager.default.isExecutableFile(atPath: bin) else {
            throw XCTSkip("没有设置 LEMON_NOTE_CORE")
        }
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("ln-core-" + UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let c = RPCClient(transport: ProcessTransport(binary: bin, args: ["desktop", "--rpc", "stdio", "--data", dir.path, "--lang", "zh-CN"]))
        try c.start()
        return (c, dir)
    }

    func testHelloStringsAndMarkdown() async throws {
        let (c, dir) = try client()
        defer { c.stop(); try? FileManager.default.removeItem(at: dir) }
        let hello = try await c.call("core.hello", ["ui": "ios", "ui_version": "test", "lang": "zh-CN", "theme": "light", "metrics": FontMetrics.json()], timeout: 60)
        XCTAssertEqual(hello["protocol"].intValue, 1)
        XCTAssertEqual(hello["mobile"].bool, true, "ui=ios 应进入移动模式（§19.2）")
        let strings = try await c.call("core.strings", ["lang": "zh-CN"])
        XCTAssertGreaterThan(strings["strings"].object?.count ?? 0, 100)
        XCTAssertEqual(strings["strings"]["common.ok"].str, "确定")
        // 桌面专属方法在移动模式回 unsupported
        do {
            _ = try await c.call("ws.open_vault", ["path": JSON(dir.path)])
            XCTFail("移动模式不应能打开本地仓库")
        } catch let e as CoreError {
            XCTAssertEqual(e.code, "unsupported")
        }
        // 增强 Markdown 往返，块的叶子编号与界面一致
        let parsed = try await c.call("md.parse", ["text": "# 标题\n\n- 一\n  - 一.1\n- 二\n"])
        let blocks = parsed["blocks"].arrayValue
        XCTAssertEqual(blocks.count, 2)
        let list = blocks[1]["data"].isObject ? blocks[1]["data"] : blocks[1]
        XCTAssertEqual(DocModel.leaves(list).map { DocModel.plainText(DocModel.node(list, at: $0.path)) }, ["一", "一.1", "二"])
        let ws = try await c.call("ws.list")
        XCTAssertTrue(ws["workspaces"].isArray)
        _ = try? await c.call("core.trim_memory", ["level": "critical"])
    }

    /// 编辑语义接上后（§11）用它的测试向量核对界面侧的结果合并与叶子编号：向量里的结果应用到窗口后与 expect.blocks 一致。
    func testEditcoreVectorsIfAvailable() async throws {
        let (c, dir) = try client()
        defer { c.stop(); try? FileManager.default.removeItem(at: dir) }
        _ = try await c.call("core.hello", ["ui": "ios", "lang": "zh-CN", "theme": "light"], timeout: 60)
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("../../../../../../lemon-note-service/internal/editcore/testdata").standardized
        guard let files = try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil).filter({ $0.pathExtension == "json" }), !files.isEmpty else {
            throw XCTSkip("没有 editcore 测试向量")
        }
        var checked = 0
        for f in files.sorted(by: { $0.path < $1.path }) {
            let doc = try JSON.parse(Data(contentsOf: f))
            for v in doc["vectors"].arrayValue where !v["expect"].isNull {
                let input = v["input"]
                let r: JSON
                do { r = try await c.call("edit.apply", input) } catch let e as CoreError where e.code == "not_implemented" {
                    throw XCTSkip("这个核心构建没有接上编辑语义（edit.apply）")
                }
                // 界面侧合并：窗口 before + blocks + after 被结果整体替换（§11.1）
                var window: [BlockDoc] = []
                if input["before"].isObject { window.append(BlockDoc(json: ["data": input["before"]])) }
                window += input["blocks"].arrayValue.map { BlockDoc(json: ["data": $0]) }
                if input["after"].isObject { window.append(BlockDoc(json: ["data": input["after"]])) }
                let merged = EditMerge.apply(doc: window, input: input["blocks"].arrayValue.map { $0["attrs"]["id"].str },
                                             before: input["before"]["attrs"]["id"].string, after: input["after"]["attrs"]["id"].string,
                                             result: r["blocks"].arrayValue, removed: r["removed"].stringArray)
                let want = v["expect"]["blocks"].arrayValue.map { $0.canonical() }
                XCTAssertEqual(merged.map { $0.data.canonical() }, want, "\(f.lastPathComponent) / \(v["name"].str)")
                // 选区的叶子编号在界面的展开里存在
                let sel = v["expect"]["sel"]
                if sel["kind"].str == "text", let b = merged.first(where: { $0.id == sel["block"].str }) {
                    XCTAssertLessThan(sel["leaf"].intValue, DocModel.leaves(b.data).count, "\(v["name"].str) 叶子编号")
                }
                checked += 1
            }
        }
        XCTAssertGreaterThan(checked, 100)
    }
}
#endif

/// 不需要核心：用编辑语义的测试向量（§11.7）核对界面侧的「结果合进页面」与叶子编号。
final class EditVectorTests: XCTestCase {
    func testMergeExpectedResultsIntoPage() throws {
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("../../../../../../lemon-note-service/internal/editcore/testdata").standardized
        guard let files = try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil).filter({ $0.pathExtension == "json" }), !files.isEmpty else {
            throw XCTSkip("没有 editcore 测试向量")
        }
        var checked = 0
        for f in files {
            let doc = try JSON.parse(Data(contentsOf: f))
            for v in doc["vectors"].arrayValue where !v["expect"].isNull {
                let input = v["input"], expect = v["expect"]
                // 页面：窗口前后各放一个无关块，检查它们不受影响
                let pre = BlockDoc(id: "zzpre", type: "paragraph", position: "", data: ["type": "paragraph", "attrs": ["id": "zzpre"]], seq: 1)
                let post = BlockDoc(id: "zzpost", type: "paragraph", position: "", data: ["type": "paragraph", "attrs": ["id": "zzpost"]], seq: 1)
                var page: [BlockDoc] = [pre]
                if input["before"].isObject { page.append(BlockDoc(json: ["data": input["before"]])) }
                page += input["blocks"].arrayValue.map { BlockDoc(json: ["data": $0]) }
                if input["after"].isObject { page.append(BlockDoc(json: ["data": input["after"]])) }
                page.append(post)
                let merged = EditMerge.apply(doc: page, input: input["blocks"].arrayValue.map { $0["attrs"]["id"].str },
                                             before: input["before"]["attrs"]["id"].string, after: input["after"]["attrs"]["id"].string,
                                             result: expect["blocks"].arrayValue, removed: expect["removed"].stringArray)
                let got = merged.map { $0.data.canonical() }
                let want = [pre.data.canonical()] + expect["blocks"].arrayValue.map { $0.canonical() } + [post.data.canonical()]
                XCTAssertEqual(got, want, "\(f.lastPathComponent) / \(v["name"].str)")
                let sel = expect["sel"]
                if sel["kind"].str == "text", let b = merged.first(where: { $0.id == sel["block"].str }) {
                    let leaves = DocModel.leaves(b.data)
                    XCTAssertLessThan(sel["leaf"].intValue, leaves.count, "\(v["name"].str) 叶子编号")
                    if sel["leaf"].intValue < leaves.count {
                        let len = Inline.length(Inline.items(leaves[sel["leaf"].intValue].content))
                        XCTAssertLessThanOrEqual(sel["head"].intValue, len, "\(v["name"].str) 偏移")
                    }
                }
                checked += 1
            }
        }
        XCTAssertGreaterThan(checked, 300)
    }
}
