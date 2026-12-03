import CoreGraphics
import XCTest
@testable import LemonNoteShared

final class JSONTests: XCTestCase {
    func testParseAndCanonical() throws {
        let j = try JSON.parse(#"{"b":1,"a":{"y":[1,2,{"z":null}],"x":"中文\n"},"c":true}"#)
        XCTAssertEqual(j["a"]["x"].str, "中文\n")
        XCTAssertEqual(j.canonical(), #"{"a":{"x":"中文\n","y":[1,2,{"z":null}]},"b":1,"c":true}"#)
        var k = j
        k["a"]["y"][index: 0] = 9
        XCTAssertEqual(k["a"]["y"][0].intValue, 9)
        k.remove("b")
        XCTAssertTrue(k["b"].isNull)
    }

    func testFoundationBridge() {
        let j = JSON(foundation: ["n": 1.5, "b": true, "s": "x", "a": [1, 2]] as [String: Any])
        XCTAssertEqual(j["n"].double, 1.5)
        XCTAssertEqual(j["b"].bool, true)
        XCTAssertEqual(j["a"].arrayValue.count, 2)
    }
}

final class FracIndexTests: XCTestCase {
    func testVectorsSameAsServer() throws {
        let cases: [(String?, String?, String)] = [
            (nil, nil, "a0"), (nil, "a0", "Zz"), (nil, "Zz", "Zy"), ("a0", nil, "a1"), ("a1", nil, "a2"), ("a0", "a1", "a0V"),
            ("a1", "a2", "a1V"), ("a0V", "a1", "a0l"), ("Zz", "a0", "ZzV"), ("Zz", "a1", "a0"), (nil, "Y00", "Xzzz"), ("bzz", nil, "c000"),
            ("a0", "a0V", "a0G"), ("a0", "a0G", "a08"), ("b125", "b129", "b127"), ("a0", "a1V", "a1"), ("Zz", "a01", "a0"), (nil, "a0V", "a0"), (nil, "b999", "b99"),
        ]
        for (a, b, want) in cases { XCTAssertEqual(try FracIndex.between(a, b), want, "\(String(describing: a)) \(String(describing: b))") }
        XCTAssertEqual(FracIndex.lis(["a", "c", "b", "d"]), [0, 2, 3])
        XCTAssertThrowsError(try FracIndex.between("a1", "a0"))
    }

    func testManyInsertsStaySorted() throws {
        var keys = ["a0"]
        for i in 0..<200 {
            let at = i % (keys.count + 1)
            let k = try FracIndex.between(at == 0 ? nil : keys[at - 1], at == keys.count ? nil : keys[at])
            keys.insert(k, at: at)
        }
        XCTAssertEqual(keys, keys.sorted())
        XCTAssertEqual(Set(keys).count, keys.count)
        XCTAssertTrue(keys.allSatisfy { FracIndex.validate($0) })
    }
}

final class DocModelTests: XCTestCase {
    let list: JSON = try! JSON.parse("""
    {"type":"bulletList","attrs":{"id":"b1"},"content":[
      {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"一"}]},
        {"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"一.1"}]}]}]}]},
      {"type":"listItem","content":[{"type":"paragraph"}]}]}
    """)

    func testLeavesOrder() {
        let ls = DocModel.leaves(list)
        XCTAssertEqual(ls.count, 3)
        XCTAssertEqual(ls[0].path, [0, 0])
        XCTAssertEqual(ls[1].path, [0, 1, 0, 0])
        XCTAssertEqual(ls[2].path, [1, 0])
        XCTAssertEqual(DocModel.plainText(list), "一\n一.1\n")
    }

    func testRenderLinesMarkers() {
        let lines = DocModel.renderLines(list)
        XCTAssertEqual(lines.count, 3)
        XCTAssertEqual(lines[0].marker, .bullet(level: 0))
        XCTAssertEqual(lines[0].indent, 1)
        XCTAssertEqual(lines[1].marker, .bullet(level: 1))
        XCTAssertEqual(lines[1].indent, 2)
        XCTAssertEqual(lines[2].kind, .text(leaf: 2))
    }

    func testClosedToggleHidesBodyButKeepsLeafNumbers() throws {
        let t = try JSON.parse("""
        {"type":"toggle","attrs":{"id":"t","open":false},"content":[{"type":"toggleTitle","content":[{"type":"text","text":"标题"}]},
          {"type":"toggleBody","content":[{"type":"paragraph","content":[{"type":"text","text":"内容"}]}]}]}
        """)
        let lines = DocModel.renderLines(t)
        XCTAssertEqual(lines.count, 1)
        XCTAssertEqual(lines[0].marker, .toggle(open: false, togglePath: []))
        var open = t
        open["attrs"]["open"] = true
        let l2 = DocModel.renderLines(open)
        XCTAssertEqual(l2.count, 2)
        XCTAssertEqual(l2[1].kind, .text(leaf: 1))
    }

    func testPresenceOffsets() {
        // 列表：「一」(1+1) → 「一.1」(1+3) → 空(1)
        XCTAssertEqual(DocModel.blockOffset(list, leaf: 0, offset: 0), 1)
        XCTAssertEqual(DocModel.blockOffset(list, leaf: 1, offset: 2), 2 + 1 + 2)
        XCTAssertEqual(DocModel.blockOffset(list, leaf: 2, offset: 0), 2 + 4 + 1)
        XCTAssertEqual(DocModel.leafOffset(list, 5)?.leaf, 1)
        XCTAssertEqual(DocModel.leafOffset(list, 5)?.offset, 2)
        XCTAssertEqual(DocModel.leafOffset(list, 7)?.leaf, 2)
        let p: JSON = ["type": "paragraph", "content": [["type": "text", "text": "abc"]]]
        XCTAssertEqual(DocModel.blockOffset(p, leaf: 0, offset: 3), 4)
        XCTAssertEqual(DocModel.leafOffset(p, 4)?.offset, 3)
    }

    func testSetLeafContent() {
        let n = DocModel.settingLeafContent(list, leaf: 2, content: [["type": "text", "text": "二"]])
        XCTAssertEqual(DocModel.leaves(n)[2].content.first?["text"].str, "二")
        XCTAssertEqual(DocModel.leaves(n)[0].content.first?["text"].str, "一")
    }

    func testWordCount() {
        let c = DocModel.wordCount("Hello world 你好")
        XCTAssertEqual(c.words, 4)
        XCTAssertEqual(c.chars, 12)
    }
}

final class InlineTests: XCTestCase {
    func testRoundTripMergesAndSortsMarks() {
        let content: [JSON] = [
            ["type": "text", "text": "ab", "marks": [["type": "italic"], ["type": "bold"]]],
            ["type": "text", "text": "c", "marks": [["type": "bold"], ["type": "italic"]]],
            ["type": "mention", "attrs": ["kind": "page", "id": "p1", "label": "页"]],
            ["type": "hardBreak"],
            ["type": "text", "text": "d"],
        ]
        let items = Inline.items(content)
        XCTAssertEqual(Inline.text(items), "abc\u{FFFC}\nd")
        XCTAssertEqual(Inline.length(items), 6)
        let back = Inline.json(items)
        XCTAssertEqual(back.count, 4)
        XCTAssertEqual(back[0]["text"].str, "abc")
        XCTAssertEqual(back[0]["marks"][0]["type"].str, "bold")
    }

    func testTextDiffMapsCursor() {
        let d = TextDiff("hello world", "hello brave world")
        XCTAssertEqual(d.from, 6)
        XCTAssertEqual(d.oldTo, 6)
        XCTAssertEqual(d.newTo, 12)
        XCTAssertEqual(d.map(3), 3)
        XCTAssertEqual(d.map(8), 14)
        XCTAssertTrue(TextDiff("x", "x").isEmpty)
    }
}

final class SyncTests: XCTestCase {
    func block(_ id: String, _ text: String, _ pos: String = "", seq: Int = 1) -> BlockDoc {
        BlockDoc(id: id, type: "paragraph", position: pos,
                 data: ["type": "paragraph", "attrs": ["id": JSON(id)], "content": [["type": "text", "text": JSON(text)]]], seq: seq)
    }

    func testOpsForEditInsertDelete() {
        let a = block("a", "1", "a0"), b = block("b", "2", "a1"), c = block("c", "3", "a2")
        let ledger = SyncLedger([a, b, c])
        XCTAssertTrue(ledger.computeOps([a, b, c]).isEmpty)
        var b2 = b
        b2.data = block("b", "22").data
        let n = block("n", "新")
        let ops = ledger.computeOps([a, n, b2])
        XCTAssertEqual(ops.count, 3)
        let put = ops.first { $0.id == "n" }!
        XCTAssertTrue(put.position > "a0" && put.position < "a1")
        XCTAssertEqual(ops.first { $0.id == "b" }?.baseSeq, 1)
        XCTAssertEqual(ops.first { $0.id == "c" }?.op, "del")
        XCTAssertEqual(put.body["base_seq"].intValue, 0)
        XCTAssertTrue(put.body["base_data"].isNull)
        // 已有块的 put 带上次确认的内容作合并基准（§9.7 base_data）
        let bput = ops.first { $0.id == "b" }!
        XCTAssertEqual(bput.body["base_data"], b.data)
    }

    func testMoveKeepsLongestRun() {
        let bs = (0..<5).map { block("b\($0)", "\($0)", ["a0", "a1", "a2", "a3", "a4"][$0]) }
        let ledger = SyncLedger(bs)
        let moved = [bs[0], bs[2], bs[3], bs[1], bs[4]]
        let ops = ledger.computeOps(moved)
        XCTAssertEqual(ops.count, 1)
        XCTAssertEqual(ops[0].id, "b1")
        XCTAssertTrue(ops[0].position > "a3" && ops[0].position < "a4")
    }

    func testConfirmWithMergedContent() {
        let a = block("a", "1", "a0")
        var ledger = SyncLedger([a])
        var a2 = a
        a2.data = block("a", "12").data
        let op = ledger.computeOps([a2])[0]
        let merged = block("a", "123").data
        ledger.confirm(op, seq: 5, merged: merged, deleted: false)
        XCTAssertEqual(ledger.known("a")?.seq, 5)
        var a3 = a
        a3.data = merged
        XCTAssertFalse(ledger.isDirty(a3))
        XCTAssertTrue(ledger.isDirty(a2))
        // 合并结果成为下一次提交的基准
        var a4 = a3
        a4.data = block("a", "1234").data
        XCTAssertEqual(ledger.computeOps([a4])[0].body["base_data"], merged)
    }

    func testEditMergeSplitAndMergeBack() {
        let a = block("a", "12", "a0"), b = block("b", "34", "a1"), c = block("c", "56", "a2")
        // 回车拆块：b → b + n
        let split = EditMerge.apply(doc: [a, b, c], input: ["b"], before: "a", after: "c",
                                    result: [block("b", "3").data, block("n", "4").data], removed: [])
        XCTAssertEqual(split.map(\.id), ["a", "b", "n", "c"])
        XCTAssertEqual(split[1].position, "a1")
        XCTAssertEqual(split[2].position, "")
        // 行首退格：n 并进 b
        let merged = EditMerge.apply(doc: split, input: ["n"], before: "b", after: "c", result: [block("b", "34").data], removed: ["n"])
        XCTAssertEqual(merged.map(\.id), ["a", "b", "c"])
        XCTAssertEqual(DocModel.plainText(merged[1].data), "34")
    }

    func testUndoStackCoalesces() {
        var s = UndoStack<[String]>(limit: 3, window: 0.5)
        let t0 = Date()
        s.push(["a"], key: "type:b", now: t0) { $0 += $1 }
        s.push(["b"], key: "type:b", now: t0.addingTimeInterval(0.3)) { $0 += $1 }
        s.push(["c"], key: "type:b", now: t0.addingTimeInterval(1.0)) { $0 += $1 }
        XCTAssertEqual(s.undoItems.count, 2)
        XCTAssertEqual(s.popUndo(), ["c"])
        XCTAssertEqual(s.popUndo(), ["a", "b"])
        XCTAssertNil(s.popUndo())
        XCTAssertEqual(s.popRedo(), ["a", "b"])
        for i in 0..<5 { s.push(["\(i)"]) }
        XCTAssertEqual(s.undoItems.count, 3)
        XCTAssertFalse(s.canRedo)
    }
}

final class UtilityTests: XCTestCase {
    func testFuzzy() {
        XCTAssertNotNil(Fuzzy.score("opd", "Open daily note"))
        XCTAssertNil(Fuzzy.score("xyz", "Open daily note"))
        let r = Fuzzy.filter(["插入模板", "打开今天的日记", "日记"], query: "日记") { $0 }
        XCTAssertEqual(r.first, "日记")
    }

    func testLRUEvicts() {
        let c = LRUCache<String, Int>(limit: 10)
        c.set("a", 1, cost: 4)
        c.set("b", 2, cost: 4)
        _ = c.get("a")
        c.set("c", 3, cost: 4)
        XCTAssertNotNil(c.get("a"))
        XCTAssertNil(c.get("b"))
        XCTAssertEqual(c.total, 8)
    }

    func testMarkdownLite() {
        let md = "# 标题\n\n一段 **粗** 与 `code` 和 [链接](https://x.y)\n\n- [ ] 待办\n- [x] 完成\n\n```swift\nlet a = 1\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |"
        let b = MarkdownLite.parse(md)
        XCTAssertEqual(b.count, 5)
        if case .heading(let lv, let s) = b[0] { XCTAssertEqual(lv, 1); XCTAssertEqual(s.first?.text, "标题") } else { XCTFail() }
        if case .paragraph(let s) = b[1] {
            XCTAssertTrue(s.contains { $0.bold && $0.text == "粗" })
            XCTAssertTrue(s.contains { $0.code && $0.text == "code" })
            XCTAssertTrue(s.contains { $0.link == "https://x.y" })
        } else { XCTFail() }
        if case .list(_, let items) = b[2] { XCTAssertEqual(items.map(\.checked), [false, true]) } else { XCTFail() }
        if case .code(let lang, let text) = b[3] { XCTAssertEqual(lang, "swift"); XCTAssertEqual(text, "let a = 1") } else { XCTFail() }
        if case .table(let h, let rows) = b[4] { XCTAssertEqual(h.count, 2); XCTAssertEqual(rows.count, 1) } else { XCTFail() }
    }

    func testL10nPlaceholders() {
        L10n.load(["a.b": "{n} 个页面"], lang: "zh-CN")
        XCTAssertEqual(tr("a.b", ["n": "3"]), "3 个页面")
        XCTAssertEqual(tr("x.missing"), "missing")
    }

    func testPageIconSpec() {
        XCTAssertEqual(PageIconSpec("icon:star/red"), .svg(name: "star", color: "red"))
        XCTAssertEqual(PageIconSpec("file:abc").fileID, "abc")
        XCTAssertEqual(PageIconSpec(""), .none)
        XCTAssertEqual(fileID(fromSrc: "lemon://file/xyz"), "xyz")
    }

    func testPaletteOverrides() {
        let p = Palette(dark: true, accent: "lemon", json: ["bg": "#000000", "shadow-pop": [["x": 0, "y": 2, "blur": 4, "spread": 0, "color": "#00000080"]]])
        XCTAssertEqual(p["bg"], RGBA(0, 0, 0))
        XCTAssertEqual(p["accent"].hex, "#b59a12")
        XCTAssertEqual(p.shadows["shadow-pop"]?.count, 1)
        XCTAssertEqual(p.blockColor("red_background"), RGBA(hex: "#522e2a"))
    }
}

final class SceneTests: XCTestCase {
    func testParseHitAndRender() throws {
        let j = try JSON.parse("""
        {"w":100,"h":60,"bg":"#ffffff","glyphs":{"g1":[["M",0,0],["L",500,0],["L",500,-700],["Z"]]},
         "items":[{"t":"rect","x":10,"y":10,"w":30,"h":20,"fill":"#ff0000","tip":0},
                  {"t":"group","tx":50,"ty":0,"id":"n1","items":[{"t":"circle","cx":10,"cy":10,"r":8,"fill":"#00ff00"}]},
                  {"t":"text","x":50,"y":50,"s":"中文\\nab","size":12,"color":"#000000","anchor":"middle","italic":true,"deco":"underline"},
                  {"t":"path","d":[["M",0,0],["L",10,10]],"stroke":"#000","sw":2,"rough":{"seed":1,"roughness":1}},
                  {"t":"image","src":"file:abc","x":0,"y":40,"w":20,"h":20,"r":4},
                  {"t":"glyph","g":"g1","x":70,"y":50,"size":20,"fill":"#333333"}],
         "tips":[{"title":"x"}]}
        """)
        let s = Scene(j)
        XCTAssertEqual(s.nodes.count, 6)
        XCTAssertEqual(s.hit(CGPoint(x: 20, y: 20))?.tip, 0)
        XCTAssertEqual(s.hit(CGPoint(x: 60, y: 10))?.id, "n1")
        XCTAssertNotNil(s.idBounds["n1"])
        XCTAssertEqual(s.imageSources, ["file:abc"])
        XCTAssertNotNil(s.glyphs["g1"])
        let img = s.render(scale: 1)
        XCTAssertEqual(img?.width, 100)
        XCTAssertEqual(img?.height, 60)
    }

    func testMetricsJSON() {
        let m = FontMetrics.json(size: 14)
        XCTAssertEqual(m["ascii"].arrayValue.count, 95)
        XCTAssertGreaterThan(m["line_height"].double ?? 0, 14)
    }

    func testIconSetDraw() {
        let set = IconSet()
        set.load(["icons": ["plus": ["w": 24, "h": 24, "parts": [["d": [["M", 12, 5], ["L", 12, 19]], "stroke": true]]]]])
        XCTAssertTrue(set.has("plus"))
        let ctx = CGContext(data: nil, width: 24, height: 24, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(),
                            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        set.draw("plus", in: CGRect(x: 0, y: 0, width: 24, height: 24), color: RGBA(0, 0, 0), ctx: ctx)
        set.draw("unknown", in: CGRect(x: 0, y: 0, width: 24, height: 24), color: RGBA(0, 0, 0), ctx: ctx)
    }
}

@MainActor
final class RPCTests: XCTestCase {
    func testCallEventsAndErrors() async throws {
        let t = MockTransport { m, p in
            switch m {
            case "echo": return .success(p)
            default: return .failure(CoreError(code: "bad_request", message: "未知方法"))
            }
        }
        let c = RPCClient(transport: t)
        try c.start()
        let r = try await c.call("echo", ["x": 1])
        XCTAssertEqual(r["x"].intValue, 1)
        do {
            _ = try await c.call("nope")
            XCTFail()
        } catch let e as CoreError {
            XCTAssertEqual(e.code, "bad_request")
        }
        let exp = expectation(description: "event")
        final class Owner {}
        let owner = Owner()
        c.on("sync.state", owner: owner) { p in
            XCTAssertEqual(p["state"].str, "online")
            exp.fulfill()
        }
        t.push(event: "sync.state", ["state": "online"])
        await fulfillment(of: [exp], timeout: 2)
        XCTAssertEqual(c.handlerCount, 1)
        c.off(owner: owner)
        XCTAssertEqual(c.handlerCount, 0)
    }

    func testTimeout() async throws {
        final class Silent: RPCTransport, @unchecked Sendable {
            func open(onLine: @escaping @Sendable (String) -> Void, onClose: @escaping @Sendable (String) -> Void) throws {}
            func send(_ line: String) {}
            func close() {}
        }
        let c = RPCClient(transport: Silent())
        try c.start()
        do {
            _ = try await c.call("slow", [:], timeout: 0.1)
            XCTFail()
        } catch let e as CoreError {
            XCTAssertEqual(e.code, "timeout")
        }
        XCTAssertEqual(c.pendingCount, 0)
    }
}

/// 绘制缓存按主题与强调色区分、环境变了整体失效（macOS 曾出现浅色页面里白板按深色画）。
final class RenderCacheTests: XCTestCase {
    func testKeyIncludesThemeAndAccent() {
        let p: JSON = ["data": ["elements": []], "width": 300]
        let light = RenderCache<Int>.request("render.whiteboard", p, env: RenderEnv(dark: false, accent: "blue"))
        let dark = RenderCache<Int>.request("render.whiteboard", p, env: RenderEnv(dark: true, accent: "blue"))
        let green = RenderCache<Int>.request("render.whiteboard", p, env: RenderEnv(dark: false, accent: "green"))
        XCTAssertNotEqual(light.key, dark.key)
        XCTAssertNotEqual(light.key, green.key)
        XCTAssertEqual(light.params["theme"].str, "light")
        XCTAssertEqual(dark.params["theme"].str, "dark")
        XCTAssertEqual(green.params["accent"].str, "green")
        // 键与参数里的键顺序无关
        let q: JSON = ["width": 300, "data": ["elements": []]]
        XCTAssertEqual(RenderCache<Int>.request("render.whiteboard", q, env: RenderEnv(dark: false, accent: "blue")).key, light.key)
    }

    func testStaleThemeInParamsIsOverridden() {
        // 调用方带着旧主题（例如切换前拼好的参数）也会被当前环境覆盖
        let stale: JSON = ["code": "graph TD; A-->B", "theme": "dark", "accent": "red"]
        let r = RenderCache<Int>.request("render.mermaid", stale, env: RenderEnv(dark: false, accent: "blue"))
        XCTAssertEqual(r.params["theme"].str, "light")
        XCTAssertEqual(r.params["accent"].str, "blue")
        XCTAssertEqual(r.key, RenderCache<Int>.request("render.mermaid", ["code": "graph TD; A-->B"], env: RenderEnv(dark: false, accent: "blue")).key)
    }

    func testEnvChangeInvalidates() {
        let c = RenderCache<String>(limit: 1 << 20)
        XCTAssertFalse(c.setEnv(RenderEnv(dark: false, accent: "blue")), "第一次设置不算变化")
        let k = RenderCache<String>.request("render.mindmap", ["data": ["root": ["text": "a"]]], env: c.env!).key
        c.set(k, "light-scene", cost: 10)
        XCTAssertEqual(c.get(k), "light-scene")
        XCTAssertFalse(c.setEnv(RenderEnv(dark: false, accent: "blue")), "环境没变不清空")
        XCTAssertEqual(c.count, 1)
        XCTAssertTrue(c.setEnv(RenderEnv(dark: true, accent: "blue")))
        XCTAssertEqual(c.count, 0)
        XCTAssertNil(c.get(k))
        c.set(k, "x", cost: 1)
        XCTAssertTrue(c.setEnv(RenderEnv(dark: true, accent: "green")), "强调色变了也失效")
        XCTAssertEqual(c.count, 0)
    }
}
