import AppKit

/// 自测（§14.8、§17）：
/// - `--selftest-ui <输出目录>`：打开测试仓库、遍历页面、打开 / 关闭同一个大页面 50 次、切换工作区 20 次，输出资源计数与内存差，写 report.json；
/// - `--screenshots <输出目录>`：离屏渲染主要界面导出 PNG（cacheDisplay，不截屏、不上屏）。
/// 窗口绝不上屏（激活策略 .prohibited）。
enum SelfTest {
    static func log(_ s: String) { FileHandle.standardError.write(Data(("[selftest] " + s + "\n").utf8)) }

    static func fail(_ s: String) {
        log("FAIL " + s)
        exit(2)
    }

    /// 等待；先投一个空事件：无界面自测时没有用户事件，事件循环的自动释放池一直不排空，会把内存差算大（真实使用中每个事件都会排空）
    static func wait(_ seconds: Double) async {
        if let e = NSEvent.otherEvent(with: .applicationDefined, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil, subtype: 0, data1: 0, data2: 0) {
            NSApp.postEvent(e, atStart: false)
        }
        try? await Task.sleep(nanoseconds: UInt64(seconds * 1e9))
    }

    /// 等到条件成立（最多 timeout 秒）。
    static func until(_ timeout: Double, _ cond: () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            await wait(0.05)
        }
        return cond()
    }

    /// 把视图渲染成 PNG（离屏，§17：不用截屏工具）。
    /// 切换应用外观（同用户在设置里改外观：走 Theme 的统一入口），等重内容按新主题重新排版
    static func setTheme(dark: Bool) async {
        Theme.applyAppearance(dark ? "dark" : "light")
        await wait(2.5)
    }

    /// 把视图渲染成 PNG（离屏，§17：不用截屏工具）。按应用当前外观画，不单独改窗口外观（否则重内容与页面主题不一致）。
    static func png(_ v: NSView, to path: String) {
        v.layoutSubtreeIfNeeded()
        v.displayIfNeeded()
        guard let rep = v.bitmapImageRepForCachingDisplay(in: v.bounds) else { return }
        NSApp.effectiveAppearance.performAsCurrentDrawingAppearance { v.cacheDisplay(in: v.bounds, to: rep) }
        if let d = rep.representation(using: .png, properties: [:]) { try? d.write(to: URL(fileURLWithPath: path)) }
    }

    /// 按顺序在深 / 浅色下各出一张（LEMON_NOTE_SHOT_ORDER=dark-first 时先深后浅），结束时回到浅色
    static func shotBoth(_ v: NSView, _ base: String) async {
        let darkFirst = ProcessInfo.processInfo.environment["LEMON_NOTE_SHOT_ORDER"] == "dark-first"
        for dark in darkFirst ? [true, false] : [false, true] {
            await setTheme(dark: dark)
            png(v, to: base + (dark ? "-dark.png" : ".png"))
        }
        if darkFirst == false { await setTheme(dark: false) }
    }

    /// 主题一致性断言：可见的重内容块的排版结果与当前主题一致（浅色：文字 / 主色偏深、背景偏浅；深色相反）
    static func themeCheck(_ w: MainWindowController, dark: Bool) -> JSON {
        guard let e = w.workbench.activePage?.editor else { return ["ok": false, "error": "no editor"] }
        var bad: [JSON] = []
        var checked = 0
        func visit(_ v: NSView) {
            if let h = v as? SceneHolder, let sc = h.scene, v.window != nil {
                checked += 1
                let ink = sc.inkLuminance(), bg = sc.backgroundLuminance()
                let inkOK = ink.map { dark ? $0 > 0.45 : $0 < 0.55 } ?? true
                let bgOK = bg.map { dark ? $0 < 0.5 : $0 > 0.5 } ?? true
                if !inkOK || !bgOK { bad.append(["view": JSON(String(describing: type(of: v))), "ink": JSON(Double(ink ?? -1)), "bg": JSON(Double(bg ?? -1))]) }
            }
            v.subviews.forEach(visit)
        }
        visit(e)
        return ["ok": JSON(bad.isEmpty && checked > 0), "dark": JSON(dark), "checked": JSON(checked), "bad": .array(bad)]
    }

    static func activateFirst(_ w: MainWindowController) async -> Bool {
        let ws = Workspaces.shared
        let target = ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_WS"].flatMap { id in ws.items.first { $0.id == id || $0.path == id }?.id } ?? ws.items.first?.id
        guard let id = target else { return false }
        do { try await ws.activate(id) } catch { log("activate: \(errorText(error))"); return false }
        return await until(10) { ws.session?.pages.isEmpty == false }
    }

    /// 页面树里正文最长的页面（大页面测试用）。
    static func bigPage() async -> String? {
        guard let s = Workspaces.shared.session else { return nil }
        if let p = ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_PAGE"] { return p }
        var best: (String, Int)?
        for m in s.pages.values.filter({ !$0.isFile && !$0.isDatabase && $0.databaseID.isEmpty }).prefix(80) {
            guard let r = try? await API.get("/api/pages/\(m.id)") else { continue }
            let n = r["blocks"].arrayValue.count
            if n > (best?.1 ?? -1) { best = (m.id, n) }
        }
        return best?.0
    }

    // MARK: 截图

    static func screenshots(outDir: String, window w: MainWindowController) async {
        try? FileManager.default.createDirectory(atPath: outDir, withIntermediateDirectories: true)
        let root = w.window!.contentView!
        w.window?.setContentSize(NSSize(width: 1320, height: 840))
        guard await activateFirst(w) else { fail("no workspace") ; return }
        await wait(1)
        let pages = ProcessInfo.processInfo.environment["LEMON_NOTE_SHOT_PAGES"]?.split(separator: ",").map(String.init) ?? []
        var list = pages
        if list.isEmpty, let big = await bigPage() { list.append(big) }
        for (i, id) in list.enumerated() {
            w.workbench.openPage(id)
            await wait(2.5)
            await shotBoth(root, "\(outDir)/page-\(i + 1)")
            log("page \(id) → page-\(i + 1).png")
            // LEMON_NOTE_SHOT_SCROLL=n：再往下滚 n 屏各出一张（看长页面下方的重内容）
            if let n = Int(ProcessInfo.processInfo.environment["LEMON_NOTE_SHOT_SCROLL"] ?? ""), let pv = w.workbench.activePage,
               let sv = pv.subviews.compactMap({ $0 as? NSScrollView }).first {
                for k in 1...max(1, n) {
                    // 最后一张滚到最底部；中间按屏滚，都夹在文档范围内（同用户滚动）
                    let maxY = max(0, (sv.documentView?.frame.height ?? 0) - sv.contentView.bounds.height)
                    let y = k == n ? maxY : min(maxY, CGFloat(k) * (sv.contentView.bounds.height - 80))
                    sv.contentView.scroll(to: NSPoint(x: 0, y: y))
                    sv.reflectScrolledClipView(sv.contentView)
                    await wait(2)
                    await shotBoth(root, "\(outDir)/page-\(i + 1)-s\(k)")
                }
                sv.contentView.scroll(to: .zero)
            }
        }
        if let extra = ProcessInfo.processInfo.environment["LEMON_NOTE_SHOT_EXTRA"] {
            for k in extra.split(separator: ",") {
                switch k {
                case "graph": w.workbench.openGraph(); await wait(2); png(root, to: "\(outDir)/graph.png")
                case "right":
                    for t in ["outline", "backlinks", "info", "comments", "graph"] { w.showRightPanel(t); await wait(1.2); png(root, to: "\(outDir)/right-\(t).png") }
                case "agent": w.toggleAgent(); await wait(1.5); png(root, to: "\(outDir)/agent.png"); w.toggleAgent()
                case "split": w.workbench.split(.horizontal); await wait(1.5); png(root, to: "\(outDir)/split.png")
                case "mindmap":
                    // 思维导图编辑器：示例数据（自测夹具），四种布局各出一张
                    let data: JSON = ["layout": "logicalStructure", "root": ["text": "柠檬笔记", "children": [
                        ["text": "编辑器", "children": [["text": "块列表"], ["text": "TextKit"], ["text": "撤销栈"]]],
                        ["text": "重内容", "children": [["text": "公式"], ["text": "Mermaid"], ["text": "白板"]]],
                        ["text": "同步", "children": [["text": "外箱"], ["text": "拒收列表"]]], ["text": "设置"]]]]
                    let mw = MindmapWindow(data: data, editable: true) { _ in }
                    for l in ["logical", "mind", "org", "tree"] {
                        mw.canvas.edit("set_layout", ["layout": JSON(l)])
                        await wait(0.8)
                        mw.canvas.fit()
                        mw.canvas.command("add_child")
                        await wait(0.6)
                        mw.canvas.commitText()
                        if let v = mw.window?.contentView { png(v, to: "\(outDir)/mindmap-\(l).png") }
                    }
                    mw.close()
                case "whiteboard":
                    let wb = WhiteboardWindow(data: ["type": "excalidraw", "elements": []], title: "白板", editable: true) { _ in }
                    wb.window?.setContentSize(NSSize(width: 1200, height: 800))
                    let c = wb.canvas
                    for a in [["type": "rectangle", "x": 40, "y": 40, "width": 220, "height": 120] as JSON, ["type": "ellipse", "x": 320, "y": 60, "width": 180, "height": 110],
                              ["type": "diamond", "x": 560, "y": 40, "width": 160, "height": 140], ["type": "arrow", "x": 260, "y": 100, "points": [[0, 0], [60, 10]]],
                              ["type": "text", "x": 60, "y": 220, "text": "白板文字 Whiteboard"], ["type": "freedraw", "x": 360, "y": 240, "points": [[0, 0], [20, 30], [50, 10], [80, 40], [120, 5]]]] {
                        c.edit("add", a)
                        await wait(0.3)
                    }
                    c.fit()
                    await wait(1)
                    if let v = wb.window?.contentView { await shotBoth(v, "\(outDir)/whiteboard") }
                    wb.close()
                case "prefs":
                    // 设置窗口逐页出图（离屏）
                    let c = PreferencesWindowController(offscreen: true)
                    PreferencesWindowController.shared = c
                    await c.setWorkspace(Workspaces.shared.activeID)
                    for id in c.pageIDs() {
                        c.select(id)
                        await wait(1.2)
                        if let v = c.window?.contentView { png(v, to: "\(outDir)/prefs-\(id).png") }
                    }
                    c.close()
                default: break
                }
            }
        }
        log("done")
        exit(0)
    }

    // MARK: 内存与资源（§14.8）

    /// 调试：LEMON_NOTE_TEST_HEAP=1 时用系统 heap 工具把本进程的堆按类型统计写到文件（找泄漏用）。
    static func heapDump(_ path: String) {
        guard ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_HEAP"] != nil else { return }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/heap")
        p.arguments = ["-s", String(ProcessInfo.processInfo.processIdentifier)]
        FileManager.default.createFile(atPath: path, contents: nil)
        p.standardOutput = FileHandle(forWritingAtPath: path)
        p.standardError = FileHandle.nullDevice
        try? p.run()
        p.waitUntilExit()
        // LEMON_NOTE_TEST_TRACE=<类名>：取该类最后一个实例，用 leaks --traceTree 打出谁引用着它
        if let cls = ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_TRACE"], path.hasSuffix("after.txt") {
            let pid = String(ProcessInfo.processInfo.processIdentifier)
            func runTool(_ exe: String, _ args: [String]) -> String {
                let q = Process()
                q.executableURL = URL(fileURLWithPath: exe)
                q.arguments = args
                let pipe = Pipe()
                q.standardOutput = pipe
                q.standardError = FileHandle.nullDevice
                try? q.run()
                let d = pipe.fileHandleForReading.readDataToEndOfFile()
                q.waitUntilExit()
                return String(decoding: d, as: UTF8.self)
            }
            let addrs = runTool("/usr/bin/heap", ["-addresses=" + cls, pid]).split(separator: "\n").compactMap { l -> String? in
                guard let r = l.range(of: "0x[0-9a-f]+", options: .regularExpression) else { return nil }
                return String(l[r])
            }
            var out = "addresses: \(addrs.count)\n"
            for a in addrs.suffix(3) { out += runTool("/usr/bin/leaks", ["--traceTree=" + a, pid]) + "\n-----\n" }
            try? out.write(toFile: path.replacingOccurrences(of: "after.txt", with: "trace.txt"), atomically: true, encoding: .utf8)
        }
    }

    /// 滚到页面最底部后检查：可见区里至少有一个块视图，最后一个块的底边在视口内（页尾留白约三分之一屏）。
    static func bottomCheck(_ w: MainWindowController) async -> JSON {
        guard let pv = w.workbench.activePage, let e = pv.editor, let sv = e.enclosingScrollView else { return ["ok": false, "error": "no editor"] }
        for _ in 0..<3 {
            let maxY = max(0, (sv.documentView?.frame.height ?? 0) - sv.contentView.bounds.height)
            sv.contentView.scroll(to: NSPoint(x: 0, y: maxY))
            sv.reflectScrolledClipView(sv.contentView)
            await wait(1.2)   // 重内容异步排版、实测高度后文档会变矮，再滚一次到底
        }
        let p = e.visibilityProbe()
        let ok = p.visibleViews > 0 && p.lastHasView && p.lastBottom <= p.viewport.maxY + 0.5 && p.lastBottom >= p.viewport.minY
        return ["ok": JSON(ok), "visible_views": JSON(p.visibleViews), "last_bottom": JSON(Double(p.lastBottom)),
                "viewport": [JSON(Double(p.viewport.minY)), JSON(Double(p.viewport.maxY))], "last_visible": JSON(p.lastHasView)]
    }

    static func run(outDir: String, window w: MainWindowController) async {
        try? FileManager.default.createDirectory(atPath: outDir, withIntermediateDirectories: true)
        w.window?.setContentSize(NSSize(width: 1320, height: 840))
        guard await activateFirst(w) else { fail("no workspace"); return }
        await wait(1)
        var report: JSON = ["ui": "macos", "version": JSON(AppInfo.version)]
        // 遍历页面：每个都打开一次（检查不崩、能加载）
        let s = Workspaces.shared.session!
        let all = s.pages.values.filter { !$0.isFile }.map { $0.id }.sorted()
        var opened = 0
        for id in all.prefix(Int(ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_LIMIT"] ?? "60") ?? 60) {
            w.workbench.openPage(id)
            await wait(0.25)
            opened += 1
        }
        report["pages_opened"] = JSON(opened)
        w.workbench.closeActiveTab()
        await wait(0.5)
        guard let big = await bigPage() else { fail("no page"); return }
        // 主题一致性断言：深 → 浅 → 深，各在页首和页尾抽查可见重内容（LEMON_NOTE_TEST_THEME_PAGE，缺省用最大页面）
        var themeResults: [JSON] = []
        var themeOK = true
        let themePage = ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_THEME_PAGE"] ?? big
        w.workbench.openPage(themePage, newTab: true)
        await wait(2)
        if let e = w.workbench.activePage?.editor, let sv = e.enclosingScrollView {
            for dark in [true, false, true] {
                await setTheme(dark: dark)
                for bottomPos in [false, true] {
                    let y = bottomPos ? max(0, (sv.documentView?.frame.height ?? 0) - sv.contentView.bounds.height) : 0
                    sv.contentView.scroll(to: NSPoint(x: 0, y: y))
                    sv.reflectScrolledClipView(sv.contentView)
                    await wait(2)
                    var r = themeCheck(w, dark: dark)
                    r["at"] = JSON(bottomPos ? "bottom" : "top")
                    if !r["ok"].boolValue && r["checked"].intValue > 0 { themeOK = false }
                    log("theme \(r.encoded())")
                    themeResults.append(r)
                }
            }
        }
        Theme.applyAppearance(ClientSettings.shared.theme)
        await wait(1)
        w.workbench.closeActiveTab()
        await wait(0.5)
        // 滚到底断言：最大页面，另加 LEMON_NOTE_TEST_BOTTOM_PAGES 列出的页面（例如重内容展示页）
        var bottom: [JSON] = []
        var bottomOK = true
        for id in [big] + (ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_BOTTOM_PAGES"] ?? "").split(separator: ",").map(String.init) {
            w.workbench.openPage(id, newTab: true)
            await wait(2)
            var r = await bottomCheck(w)
            r["page"] = JSON(id)
            if !r["ok"].boolValue { bottomOK = false }
            log("bottom \(id): \(r.encoded())")
            bottom.append(r)
            w.workbench.closeActiveTab()
            await wait(0.5)
        }
        // 先热身一次，再量基线
        w.workbench.openPage(big, newTab: true)
        await wait(1.5)
        w.workbench.closeActiveTab()
        await wait(1)
        autoreleasepool {}
        heapDump(outDir + "/heap-before.txt")
        ResourceCounter.relieve()
        let base = ResourceCounter.footprintMB()
        let baseHeap = ResourceCounter.heapInUseMB()
        let baseCounts = ResourceCounter.shared.snapshot()
        let t0 = Date()
        let rounds = Int(ProcessInfo.processInfo.environment["LEMON_NOTE_TEST_ROUNDS"] ?? "50") ?? 50
        for i in 0..<rounds {
            w.workbench.openPage(big, newTab: true)
            await wait(0.6)
            // 滚到底再回来，让虚拟化建 / 拆块视图
            if let pv = w.workbench.activePage, let sv = pv.subviews.compactMap({ $0 as? NSScrollView }).first {
                sv.contentView.scroll(to: NSPoint(x: 0, y: (sv.documentView?.frame.height ?? 0)))
                await wait(0.1)
                sv.contentView.scroll(to: .zero)
            }
            w.workbench.closeActiveTab()
            await wait(0.3)
            if i % 10 == 9 { log("open/close \(i + 1)/\(rounds)  mem \(String(format: "%.1f", ResourceCounter.footprintMB())) MB") }
        }
        await wait(2)
        heapDump(outDir + "/heap-after.txt")
        ResourceCounter.relieve()
        let after = ResourceCounter.footprintMB()
        let afterHeap = ResourceCounter.heapInUseMB()
        let afterCounts = ResourceCounter.shared.snapshot()
        report["open_close"] = ["page": JSON(big), "times": JSON(rounds), "seconds": JSON(Date().timeIntervalSince(t0)), "mem_before_mb": JSON(base), "mem_after_mb": JSON(after),
                                "mem_diff_mb": JSON(after - base), "heap_before_mb": JSON(baseHeap), "heap_after_mb": JSON(afterHeap), "heap_diff_mb": JSON(afterHeap - baseHeap), "counts_before": JSON(baseCounts.mapValues { JSON($0) }), "counts_after": JSON(afterCounts.mapValues { JSON($0) })]
        log(String(format: "open/close ×%d: 内存 %.1f → %.1f MB (差 %.1f MB)，堆 %.1f → %.1f MB (差 %.1f MB)", rounds, base, after, after - base, baseHeap, afterHeap, afterHeap - baseHeap))
        // 切换工作区 20 次：只有一个工作区时先在临时目录建一个小仓库当第二个（自测夹具，测完从列表移除）
        var temp = ""
        if Workspaces.shared.items.count < 2 {
            let dir = (NSTemporaryDirectory() as NSString).appendingPathComponent("lemon-note-selftest-vault")
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            if let r = try? await Core.shared.call("ws.open_vault", ["path": JSON(dir), "create": true]) { temp = r["ws"]["id"].string ?? r["ws"].str }
            await Workspaces.shared.reload()
        }
        let firstID = Workspaces.shared.activeID
        let wsIDs = [firstID] + Workspaces.shared.items.map { $0.id }.filter { $0 != firstID }.prefix(1)
        func round(_ i: Int) async {
            let id = wsIDs[i % max(1, wsIDs.count)]
            try? await Workspaces.shared.activate(id)
            _ = await until(10) { Workspaces.shared.session != nil }
            if let p = Workspaces.shared.session?.pages.values.first(where: { !$0.isFile })?.id { w.workbench.openPage(p) }
            await wait(0.8)
        }
        for i in 0..<2 { await round(i + 1) }   // 热身：两个工作区各打开一次
        await wait(1)
        ResourceCounter.relieve()
        let wbase = ResourceCounter.footprintMB()
        let wbaseHeap = ResourceCounter.heapInUseMB()
        for i in 0..<20 {
            await round(i + 1)
        }
        await wait(2)
        ResourceCounter.relieve()
        let wafter = ResourceCounter.footprintMB()
        let wafterHeap = ResourceCounter.heapInUseMB()
        report["switch_ws"] = ["times": 20, "workspaces": JSON(wsIDs.count), "mem_before_mb": JSON(wbase), "mem_after_mb": JSON(wafter), "mem_diff_mb": JSON(wafter - wbase), "heap_diff_mb": JSON(wafterHeap - wbaseHeap),
                               "counts_after": JSON(ResourceCounter.shared.snapshot().mapValues { JSON($0) })]
        log(String(format: "switch ws ×20: 内存 %.1f → %.1f MB (差 %.1f MB)，堆差 %.1f MB", wbase, wafter, wafter - wbase, wafterHeap - wbaseHeap))
        if !temp.isEmpty {
            try? await Workspaces.shared.activate(firstID)
            _ = try? await Core.shared.call("ws.remove", ["ws": JSON(temp), "delete_files": false])
            // 自测自己在临时目录建的小仓库，测完删掉
            try? FileManager.default.removeItem(atPath: (NSTemporaryDirectory() as NSString).appendingPathComponent("lemon-note-selftest-vault"))
        }
        report["bottom_check"] = .array(bottom)
        report["theme_check"] = .array(themeResults)
        let pass = (after - base) < 10 && (wafter - wbase) < 10 && bottomOK && themeOK
        report["pass"] = JSON(pass)
        report["missing_strings"] = JSON(Array(L10n.missing).sorted())
        try? report.pretty().write(toFile: outDir + "/report.json", atomically: true, encoding: .utf8)
        log(pass ? "PASS" : (!themeOK ? "FAIL（重内容与当前主题不一致）" : bottomOK ? "FAIL（内存差超过 10 MB）" : "FAIL（滚到底时视口里没有块 / 最后一个块不在视口内）"))
        exit(pass ? 0 : 1)
    }
}
