import AppKit

/// 智能体运行事件流（§4.2）：核心 agent.watch 登记后逐条推送（经 ws.event 的 run_event，正文 text、思考 reasoning 都是增量），
/// watch_end 时运行还没结束就按最后的 seq 重新订阅；核心没有 agent.watch 时（开发桥接）用 api.stream，再不行每秒拉一次会话。
final class AgentStream {
    private var run = ""
    private var conversation = ""
    private var lastSeq = 0
    private var finished = false
    private var sid = ""
    private var poll: Task<Void, Never>?
    private let onEvent: (JSON) -> Void
    private let onEnd: () -> Void

    init(onEvent: @escaping (JSON) -> Void, onEnd: @escaping () -> Void) {
        self.onEvent = onEvent
        self.onEnd = onEnd
        Workspaces.shared.event.on(self) { [weak self] msg in
            guard let self, msg["type"].str == "run_event", !self.run.isEmpty, msg["data"]["run_id"].str == self.run else { return }
            let d = msg["data"]
            if let s = d["seq"].int { self.lastSeq = max(self.lastSeq, s) }
            if d["type"].str == "watch_end" {
                // 订阅结束但运行还没完：从最后的 seq 接着订
                if !self.finished { self.watch() }
                return
            }
            if d["type"].str == "run_done" { self.finished = true }
            var ev: JSON = ["type": d["type"], "data": d["data"]]
            if d["seq"].isNumber { ev["seq"] = d["seq"] }
            self.onEvent(ev)
        }
        Core.shared.on("api.stream", owner: self) { [weak self] p in
            guard let self, p["stream"].str == self.sid, let d = try? JSON.parse(p["data"].str) else { return }
            self.onEvent(d)
        }
        Core.shared.on("api.stream.end", owner: self) { [weak self] p in
            guard let self, p["stream"].str == self.sid else { return }
            self.sid = ""
            self.onEnd()
        }
    }

    func open(run: String, after: Int, conversation: String) {
        close()
        self.run = run
        self.conversation = conversation
        lastSeq = after
        finished = false
        if Core.shared.supports("agent.watch") { watch(); return }
        if Core.shared.bridged {
            Task {
                if let r = try? await Core.shared.call("api.stream", ["ws": JSON(Workspaces.shared.activeID), "path": JSON("/api/agent/runs/\(run)/events"), "query": ["after": JSON(String(after))]]) {
                    sid = r["stream"].str
                }
            }
            return
        }
        // 兜底：每秒取一次会话，运行结束时给一个 run_done
        poll = Task { @MainActor [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_000_000_000)
                guard let self, let r = try? await API.get("/api/agent/conversations/\(conversation)") else { continue }
                self.onEvent(["type": "poll", "data": r])
                if r["active_run"].isNull { self.onEvent(["type": "run_done", "data": ["status": "done"]]); self.onEnd(); break }
            }
        }
    }

    private func watch() {
        let p: JSON = ["ws": JSON(Workspaces.shared.activeID), "run_id": JSON(run), "after": JSON(lastSeq), "conversation_id": JSON(conversation)]
        Task { [weak self] in
            do { _ = try await Core.shared.call("agent.watch", p) } catch let e as CoreError where e.code == "not_found" {
                // 运行已经不存在（结束且清理了）：按结束处理
                self?.finished = true
                self?.onEvent(["type": "run_done", "data": ["status": "done"]])
            } catch {}
        }
    }

    func close() {
        if !run.isEmpty, Core.shared.supports("agent.watch") {
            let r = run
            Task { _ = try? await Core.shared.call("agent.unwatch", ["ws": JSON(Workspaces.shared.activeID), "run_id": JSON(r)]) }
        }
        run = ""
        if !sid.isEmpty { let s = sid; Task { _ = try? await Core.shared.call("api.stream.cancel", ["stream": JSON(s)]) } }
        sid = ""
        poll?.cancel()
        poll = nil
    }
}

/// 智能体面板（§14.4「智能体」，同网页版 components/agent/*）：会话列表、流式消息（Markdown 原生渲染）、思考、工具调用卡片、
/// 计划卡片、提问 / 确认卡片、权限模式、模型与思考等级、停止、撤销本轮、引用（页面树拖入、选中文字「添加到聊天」）。
final class AgentPanel: ColorView, NSTextViewDelegate {
    weak var main: MainWindowController?
    private let header = FlippedView()
    private let titleLabel = NSTextField.label("", font: Theme.font(14, .semibold))
    private let scroll = NSScrollView()
    private let list = FlippedView()
    private let input = AgentInputView()
    private let refsBar = FlippedView()
    private let modeButton = TextButton("")
    private let modelButton = TextButton("")
    private let sendButton = GhostIconButton("send", size: 16, tooltip: tr("agent.send"))
    private var conversations: [JSON] = []
    private var convID = ClientSettings.shared.ui("agent_conv").str
    private var messages: [JSON] = []
    private var settings: JSON = ["model": "", "effort": "high", "mode": "ask_destructive"]
    private var models: [JSON] = []
    private var defaultModel = ""
    private var providerReady = true
    private var providerError = ""
    private var refs: [JSON] = []
    private var runID = ""
    private var running = false
    private var live: (text: String, reasoning: String, tools: [JSON], notice: String) = ("", "", [], "")
    private var interactions: [JSON] = []
    private var todos: [JSON] = []
    private var checkpoint: JSON = .null
    private var context: (Int, Int) = (0, 160000)
    private var lastSeq = 0
    private var stream: AgentStream!
    private var rows: [NSView] = []
    private let renderThrottle = Throttler(ms: 100)
    private var headerButtons: [GhostIconButton] = []

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg")
        borderColor = Palette.color("border")
        borderEdges = .maxX
        stream = AgentStream(onEvent: { [weak self] e in self?.handle(e) }, onEnd: { [weak self] in self?.streamEnded() })
        addSubview(header)
        header.addSubview(titleLabel)
        let newB = GhostIconButton("plus", size: 15, tooltip: tr("agent.newChat")) { [weak self] in self?.newConversation() }
        let histB = GhostIconButton("history", size: 15, tooltip: tr("agent.history")) { [weak self] in self?.showHistory() }
        let closeB = GhostIconButton("close", size: 15, tooltip: tr("common.close")) { [weak self] in self?.main?.toggleAgent() }
        headerButtons = [closeB, histB, newB]
        headerButtons.forEach { header.addSubview($0) }
        scroll.documentView = list
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false
        addSubview(scroll)
        addSubview(refsBar)
        input.text.delegate = self
        input.onSubmit = { [weak self] in self?.send() }
        addSubview(input)
        modeButton.font = Theme.font(12)
        modeButton.onClick = { [weak self] in self?.modeMenu() }
        modelButton.font = Theme.font(12)
        modelButton.onClick = { [weak self] in self?.modelMenu() }
        sendButton.onClick = { [weak self] in guard let self else { return }; if self.running { self.stop() } else { self.send() } }
        for v in [modeButton, modelButton, sendButton] as [NSView] { addSubview(v) }
        registerForDraggedTypes([SidebarView.pageType])
        ResourceCounter.shared.inc("agent_panel")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("agent_panel") }

    func activate() {
        Task {
            await loadModels()
            await loadList()
            if !convID.isEmpty { await open(convID) } else { render() }
        }
        window?.makeFirstResponder(input.text)
    }

    func teardown() {
        stream.close()
        rows.forEach { ($0 as? MessageRow)?.teardown(); $0.removeFromSuperview() }
        rows = []
    }

    func workspaceChanged() {
        stream.close()
        convID = ""
        messages = []
        runID = ""
        running = false
        activate()
    }

    func addReference(_ r: JSON) {
        let key = { (x: JSON) in x["kind"].str + ":" + x["id"].str + ":" + String(x["text"].str.prefix(40)) }
        if !refs.contains(where: { key($0) == key(r) }) { refs.append(r) }
        renderRefs()
        window?.makeFirstResponder(input.text)
    }

    // MARK: 布局

    override func layout() {
        super.layout()
        let w = bounds.width
        header.frame = NSRect(x: 0, y: 0, width: w, height: 48)
        titleLabel.frame = NSRect(x: 16, y: 16, width: w - 130, height: 20)
        for (i, b) in headerButtons.enumerated() { b.frame = NSRect(x: w - 38 - CGFloat(i) * 32, y: 12, width: 28, height: 28) }
        let inputH = min(200, max(56, input.text.intrinsicHeight + 20))
        let refsH: CGFloat = refs.isEmpty ? 0 : 30
        let bottom: CGFloat = 36
        let inputY = bounds.height - bottom - inputH - 8
        input.frame = NSRect(x: 12, y: inputY, width: w - 24, height: inputH)
        refsBar.frame = NSRect(x: 12, y: inputY - refsH, width: w - 24, height: refsH)
        let by = bounds.height - bottom + 4
        modeButton.frame = NSRect(x: 10, y: by, width: modeButton.intrinsicContentSize.width, height: 26)
        modelButton.frame = NSRect(x: modeButton.frame.maxX + 4, y: by, width: min(w - 160, modelButton.intrinsicContentSize.width), height: 26)
        sendButton.frame = NSRect(x: w - 40, y: by, width: 28, height: 28)
        scroll.frame = NSRect(x: 0, y: 48, width: w, height: max(0, refsBar.frame.minY - 52))
        layoutList()
    }

    private func layoutList() {
        let w = scroll.contentSize.width
        var y: CGFloat = 8
        for r in rows {
            let h = (r as? MessageRow)?.height(forWidth: w - 24) ?? r.fittingSize.height
            r.frame = NSRect(x: 12, y: y, width: w - 24, height: h)
            y += h + 10
        }
        list.frame = NSRect(x: 0, y: 0, width: w, height: max(scroll.contentSize.height, y + 8))
    }

    private func scrollToBottom() {
        list.scroll(NSPoint(x: 0, y: max(0, list.frame.height - scroll.contentSize.height)))
    }

    func textDidChange(_ notification: Notification) { needsLayout = true }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        Palette.color("border").setFill()
        NSRect(x: 0, y: 47, width: bounds.width, height: 1).fill()
        // 上下文用量
        if context.0 > 0 {
            let pct = min(1, CGFloat(context.0) / CGFloat(max(1, context.1)))
            let r = NSRect(x: bounds.width - 66, y: bounds.height - 29, width: 16, height: 16)
            Palette.color("border").setStroke(); let c = NSBezierPath(ovalIn: r); c.lineWidth = 2; c.stroke()
            let p = NSBezierPath()
            p.appendArc(withCenter: NSPoint(x: r.midX, y: r.midY), radius: 8, startAngle: 90, endAngle: 90 - 360 * pct, clockwise: true)
            (pct > 0.85 ? Palette.color("warning") : Palette.color("accent")).setStroke(); p.lineWidth = 2; p.stroke()
        }
    }

    // MARK: 数据

    private func loadModels() async {
        guard let r = try? await API.get("/api/agent/models") else { providerReady = false; return }
        providerReady = r["ready"].bool ?? true
        providerError = r["error"].str
        models = r["models"].arrayValue
        defaultModel = r["default"].str
        updateButtons()
    }

    private func loadList() async {
        conversations = (try? await API.get("/api/agent/conversations"))?["conversations"].arrayValue ?? []
    }

    private func open(_ id: String) async {
        stream.close()
        guard let r = try? await API.get("/api/agent/conversations/\(id)") else { convID = ""; render(); return }
        convID = id
        ClientSettings.shared.setUI("agent_conv", JSON(id))
        messages = r["messages"].arrayValue
        titleLabel.stringValue = r["conversation"]["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("agent.newChat")
        for k in ["model", "effort", "mode"] where !r["conversation"]["settings"][k].str.isEmpty { settings[k] = r["conversation"]["settings"][k] }
        todos = r["todos"].arrayValue
        context.0 = r["context"].intValue
        let last = r["checkpoints"].arrayValue.filter { $0["reverted_at"].isNull }.last
        checkpoint = r["active_run"].isNull ? (last ?? .null) : .null
        if r["active_run"].isObject {
            runID = r["active_run"]["id"].str
            running = true
            interactions = r["active_run"]["pending"].arrayValue
            lastSeq = r["active_run"]["resume_from"].intValue
            stream.open(run: runID, after: lastSeq, conversation: id)
        } else { running = false }
        if !Users.loaded { await Users.load() }
        updateButtons()
        render()
        scrollToBottom()
    }

    private func newConversation() {
        stream.close()
        convID = ""
        ClientSettings.shared.setUI("agent_conv", "")
        messages = []
        todos = []
        checkpoint = .null
        running = false
        live = ("", "", [], "")
        titleLabel.stringValue = tr("agent.newChat")
        render()
        window?.makeFirstResponder(input.text)
    }

    private func showHistory() {
        Task {
            await loadList()
            var items: [NSMenuItem] = conversations.prefix(40).map { c in
                menuItem((c["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("agent.newChat")) + "  ·  " + Fmt.relative(c["updated_at"].double ?? 0), checked: c["id"].str == convID) { [weak self] in Task { await self?.open(c["id"].str) } }
            }
            if items.isEmpty { items.append(menuItem(tr("mac.common.empty"), enabled: false)) }
            if !convID.isEmpty {
                items.append(.separator())
                items.append(menuItem(tr("common.rename"), icon: "edit") { [weak self] in
                    Task {
                        guard let self, let t = await Dialogs.prompt(tr("common.rename"), value: self.titleLabel.stringValue, in: self.window) else { return }
                        _ = try? await API.patch("/api/agent/conversations/\(self.convID)", ["title": JSON(t)])
                        self.titleLabel.stringValue = t
                    }
                })
                items.append(menuItem(tr("common.delete"), icon: "trash", danger: true) { [weak self] in
                    Task {
                        guard let self, await Dialogs.confirm(tr("common.delete"), message: self.titleLabel.stringValue, danger: true, in: self.window) else { return }
                        _ = try? await API.del("/api/agent/conversations/\(self.convID)")
                        self.newConversation()
                    }
                })
            }
            NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: bounds.width - 160, y: 44), in: self)
        }
    }

    // MARK: 发送、停止、回应、撤销

    private func send() {
        let text = input.text.string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty || !refs.isEmpty else { return }
        guard providerReady else { Toast.show(tr("agent.noProvider"), kind: "error", in: window); return }
        input.text.string = ""
        let sendRefs = refs
        refs = []
        renderRefs()
        needsLayout = true
        Task {
            do {
                if convID.isEmpty {
                    let r = try await API.post("/api/agent/conversations", ["settings": settings])
                    convID = r["conversation"]["id"].str
                    ClientSettings.shared.setUI("agent_conv", JSON(convID))
                }
                let r = try await API.post("/api/agent/conversations/\(convID)/messages", ["text": JSON(text), "refs": .array(sendRefs), "images": [],
                    "model": settings["model"], "effort": settings["effort"], "mode": settings["mode"], "current_page": JSON(main?.workbench.activePage?.pageID ?? "")])
                if !running || r["run_id"].str != runID {
                    messages.append(r["message"])
                    runID = r["run_id"].str
                    running = true
                    checkpoint = .null
                    live = ("", "", [], "")
                    lastSeq = 0
                    stream.open(run: runID, after: 0, conversation: convID)
                }
                updateButtons()
                render()
                scrollToBottom()
            } catch { Toast.error(error, in: window); input.text.string = text }
        }
    }

    private func stop() { Task { _ = try? await API.post("/api/agent/runs/\(runID)/stop") } }

    func respond(_ id: String, _ body: JSON) {
        var b = body
        b["id"] = JSON(id)
        Task {
            do { try await API.post("/api/agent/runs/\(runID)/respond", b); interactions.removeAll { $0["id"].str == id }; render() } catch { Toast.error(error, in: window) }
        }
    }

    private func revert() {
        let id = checkpoint["id"].str
        Task {
            do {
                let r = try await API.post("/api/agent/checkpoints/\(id)/revert")
                Toast.success(tr("agent.reverted", ["n": String(r["restored"].int ?? r["pages"].intValue)]), in: window)
                checkpoint = .null
                render()
            } catch { Toast.error(error, in: window) }
        }
    }

    // MARK: 事件（同网页版 stores/agent.ts handle）

    private func handle(_ ev: JSON) {
        let type = ev["type"].str
        let d = ev["data"]
        if let s = ev["seq"].int { if s <= lastSeq { return }; lastSeq = s }
        switch type {
        case "poll":
            messages = d["messages"].arrayValue
            todos = d["todos"].arrayValue
        case "user_message": if !messages.contains(where: { $0["id"] == d["id"] }) { messages.append(d) }
        case "assistant_start": live = ("", "", [], "")
        case "text": live.text += d["text"].str
        case "reasoning": live.reasoning += d["text"].str
        case "step_reset": live = ("", "", [], live.notice)
        case "retry": live.notice = d["error"].str
        case "tool_start": live.tools.append(["call_id": d["call_id"], "name": d["name"], "title": d["title"], "status": "preparing"])
        case "tool_call":
            if let i = live.tools.firstIndex(where: { $0["call_id"] == d["call_id"] }) { live.tools[i]["args"] = d["args"]; live.tools[i]["status"] = "running" } else {
                live.tools.append(["call_id": d["call_id"], "name": d["name"], "title": d["title"], "args": d["args"], "status": "running"])
            }
        case "tool_result":
            if let i = live.tools.firstIndex(where: { $0["call_id"] == d["call_id"] }) { live.tools[i]["status"] = d["status"]; live.tools[i]["text"] = d["text"] }
            clientTool(d)
        case "message_saved":
            Task {
                if let r = try? await API.get("/api/agent/conversations/\(convID)") { messages = r["messages"].arrayValue; titleLabel.stringValue = r["conversation"]["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? titleLabel.stringValue }
                if d["role"].str == "assistant" { live = ("", "", [], "") }
                render()
            }
            return
        case "approval", "question":
            if !interactions.contains(where: { $0["id"] == d["id"] }) { var x = d; x["kind"] = JSON(type); interactions.append(x) }
        case "interaction_done": interactions.removeAll { $0["id"] == d["id"] }
        case "todos": todos = d.arrayValue
        case "usage": context = (d["context"].intValue, d["budget"].int ?? context.1); needsDisplay = true
        case "notice": live.notice = d["text"].str
        case "compaction_start": live.notice = tr("agent.compacting")
        case "compaction_done": live.notice = ""
        case "run_done":
            running = false
            interactions = []
            if d["status"].str == "error" { Toast.show(d["error"].string ?? tr("io.failedToast"), kind: "error", in: window) }
            if !d["checkpoint_id"].str.isEmpty { checkpoint = ["id": d["checkpoint_id"], "pages": d["changed_pages"]] }
            stream.close()
            Task {
                if let r = try? await API.get("/api/agent/conversations/\(convID)") { messages = r["messages"].arrayValue }
                live = ("", "", [], "")
                updateButtons()
                render()
            }
            return
        default: break
        }
        renderThrottle.call { [weak self] in self?.render(); self?.scrollToBottom() }
    }

    private func streamEnded() { if running { Task { await open(convID) } } }

    /// 智能体专用的界面工具（ui_open：打开页面 / 定位块，§7.6）。
    private func clientTool(_ d: JSON) {
        guard d["name"].str == "ui_open", d["status"].str == "done" else { return }
        let a = d["data"].isObject ? d["data"] : d["args"]
        if !a["page_id"].str.isEmpty { main?.workbench.openPage(a["page_id"].str, block: a["block_id"].string) }
    }

    // MARK: 渲染

    private func render() {
        rows.forEach { ($0 as? MessageRow)?.teardown(); $0.removeFromSuperview() }
        rows = []
        if messages.isEmpty && !running {
            let w = NSTextField.wrapping(providerReady ? tr("agent.welcome") : (providerError.isEmpty ? tr("agent.noProvider") : providerError), font: Theme.font(13.5), color: Palette.color("text-3"), width: 300)
            rows.append(padded(w, NSEdgeInsets(top: 20, left: 4, bottom: 0, right: 4)))
        }
        for m in messages where m["role"].str != "tool" { rows.append(MessageRow(message: m, panel: self)) }
        if running {
            var parts: [JSON] = []
            if !live.reasoning.isEmpty { parts.append(["type": "reasoning", "text": JSON(live.reasoning)]) }
            for t in live.tools { parts.append(["type": "tool_call", "name": t["name"], "title": t["title"], "args": t["args"], "status": t["status"]]) }
            if !live.text.isEmpty { parts.append(["type": "text", "text": JSON(live.text)]) }
            let notice = live.notice.isEmpty ? tr("agent.working") : live.notice
            parts.append(["type": "status", "text": JSON(notice)])
            rows.append(MessageRow(message: ["id": "live", "role": "assistant", "parts": .array(parts)], panel: self))
        }
        if !todos.isEmpty { rows.append(MessageRow(message: ["id": "todos", "role": "plan", "parts": .array(todos)], panel: self)) }
        for it in interactions { rows.append(InteractionCard(it, panel: self)) }
        if !checkpoint.isNull && !running {
            let b = TextButton(tr("agent.revert") + "  ·  " + tr("agent.changedPages", ["n": String(checkpoint["pages"].intValue)]), icon: "undo") { [weak self] in self?.revert() }
            b.font = Theme.font(12.5)
            rows.append(b)
        }
        rows.forEach { list.addSubview($0) }
        layoutList()
    }

    private func renderRefs() {
        refsBar.subviews.forEach { $0.removeFromSuperview() }
        var x: CGFloat = 0
        for (i, r) in refs.enumerated() {
            let t = TextButton((r["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? String(r["text"].str.prefix(20))) + "  ×", icon: r["kind"].str == "selection" ? "quote" : (r["kind"].str == "database" ? "database" : "page"))
            t.font = Theme.font(12)
            t.onClick = { [weak self] in self?.refs.remove(at: i); self?.renderRefs() }
            let w = min(200, t.intrinsicContentSize.width)
            t.frame = NSRect(x: x, y: 2, width: w, height: 26)
            refsBar.addSubview(t)
            x += w + 4
        }
        needsLayout = true
    }

    private func updateButtons() {
        let modes = ["plan": "agent.modePlan", "ask_all": "agent.modeAskAll", "ask_destructive": "agent.modeAskDestructive", "auto": "agent.modeAuto"]
        modeButton.title = tr(modes[settings["mode"].str] ?? "agent.modeAskDestructive")
        let m = models.first { $0["id"].str == (settings["model"].str.isEmpty ? defaultModel : settings["model"].str) }
        modelButton.title = (m?["name"].string ?? tr("agent.model")) + " · " + tr("agent.effort" + effortKey(settings["effort"].str))
        sendButton.icon = running ? "stop" : "send"
        sendButton.toolTip = running ? tr("agent.stop") : tr("agent.send")
        needsLayout = true
    }

    private func effortKey(_ e: String) -> String {
        ["none": "None", "minimal": "Min", "low": "Low", "medium": "Mid", "high": "High", "xhigh": "XHigh", "max": "Max"][e] ?? "High"
    }

    private func modeMenu() {
        let items = [("plan", "agent.modePlan"), ("ask_all", "agent.modeAskAll"), ("ask_destructive", "agent.modeAskDestructive"), ("auto", "agent.modeAuto")].map { k, l in
            menuItem(tr(l), checked: settings["mode"].str == k) { [weak self] in self?.setSetting("mode", k) }
        }
        NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: modeButton.frame.minX, y: modeButton.frame.minY), in: self)
    }

    private func modelMenu() {
        var items: [NSMenuItem] = []
        items.append(menuItem(tr("settings.autoPick"), checked: settings["model"].str.isEmpty) { [weak self] in self?.setSetting("model", "") })
        for m in models { items.append(menuItem(m["name"].string ?? m["id"].str, checked: settings["model"].str == m["id"].str) { [weak self] in self?.setSetting("model", m["id"].str) }) }
        items.append(.separator())
        let m = models.first { $0["id"].str == (settings["model"].str.isEmpty ? defaultModel : settings["model"].str) }
        let efforts = m?["efforts"].stringArray.isEmpty == false ? m!["efforts"].stringArray : ["low", "medium", "high"]
        for e in efforts { items.append(menuItem(tr("agent.effort") + "：" + tr("agent.effort" + effortKey(e)), checked: settings["effort"].str == e) { [weak self] in self?.setSetting("effort", e) }) }
        NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: modelButton.frame.minX, y: modelButton.frame.minY), in: self)
    }

    private func setSetting(_ k: String, _ v: String) {
        settings[k] = JSON(v)
        updateButtons()
        if !convID.isEmpty { let id = convID; let s = settings; Task { _ = try? await API.patch("/api/agent/conversations/\(id)", ["settings": s]) } }
    }

    // 从页面树拖页面进来：作为引用
    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation { .copy }
    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        guard let id = sender.draggingPasteboard.string(forType: SidebarView.pageType), !id.hasPrefix("file:") else { return false }
        let m = Workspaces.shared.session?.meta(id)
        addReference(["kind": JSON(m?.isDatabase == true ? "database" : "page"), "id": JSON(id), "title": JSON(m?.displayTitle ?? ""), "icon": JSON(m?.icon ?? "")])
        return true
    }
}

/// 输入框：回车发送，Shift+回车换行。
final class AgentInputView: ColorView {
    let text = AgentTextView()
    var onSubmit: (() -> Void)?
    private let sv = NSScrollView()

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg")
        borderColor = Palette.color("border-strong")
        cornerRadius = 8
        text.font = Theme.font(14)
        text.isRichText = false
        text.drawsBackground = false
        text.textContainerInset = NSSize(width: 6, height: 8)
        text.placeholder = tr("agent.placeholder")
        text.onSubmit = { [weak self] in self?.onSubmit?() }
        text.isVerticallyResizable = true
        text.autoresizingMask = [.width]
        sv.documentView = text
        sv.drawsBackground = false
        sv.hasVerticalScroller = true
        sv.autohidesScrollers = true
        pin(sv, insets: NSEdgeInsets(top: 2, left: 4, bottom: 2, right: 4))
    }
    required init?(coder: NSCoder) { fatalError() }
}

final class AgentTextView: NSTextView {
    var placeholder = ""
    var onSubmit: (() -> Void)?
    var intrinsicHeight: CGFloat {
        guard let lm = layoutManager, let tc = textContainer else { return 36 }
        lm.ensureLayout(for: tc)
        return lm.usedRect(for: tc).height + 16
    }
    override func insertNewline(_ sender: Any?) {
        if hasMarkedText() || NSEvent.modifierFlags.contains(.shift) { super.insertNewline(sender) } else { onSubmit?() }
    }
    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        if string.isEmpty && !hasMarkedText() {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (placeholder as NSString).draw(in: bounds.insetBy(dx: 10, dy: 8), withAttributes: a)
        }
    }
}

/// 一条消息：用户气泡（含引用）、助手正文（Markdown 原生渲染）、思考（折叠）、工具调用行、计划卡片。
final class MessageRow: FlippedView {
    private weak var panel: AgentPanel?
    private var items: [NSView] = []
    private var docs: [StaticDocView] = []
    let role: String

    init(message m: JSON, panel: AgentPanel) {
        self.panel = panel
        role = m["role"].str
        super.init(frame: .zero)
        build(m)
    }
    required init?(coder: NSCoder) { fatalError() }

    func teardown() { docs.forEach { $0.teardown() } }

    private func build(_ m: JSON) {
        if role == "plan" {
            let card = ColorView(color: Palette.color("bg-soft"))
            card.cornerRadius = 8
            var vs: [NSView] = [NSTextField.label(tr("agent.plan"), font: Theme.font(12.5, .semibold), color: Palette.color("text-2"))]
            for t in m["parts"].arrayValue {
                let st = t["status"].str
                let icon = st == "completed" ? "check" : (st == "in_progress" ? "dot" : "minus")
                let l = NSTextField.label(t["content"].str, font: Theme.font(13), color: st == "completed" ? Palette.color("text-3") : Palette.color("text"))
                vs.append(hstack([NSImageView(image: Icons.image(icon, size: 13, color: st == "in_progress" ? Palette.color("accent") : Palette.color("text-3"))), l], spacing: 6))
            }
            card.pin(vstack(vs, spacing: 5), insets: NSEdgeInsets(top: 10, left: 12, bottom: 10, right: 12))
            items.append(card)
            items.forEach(addSubview)
            return
        }
        for p in m["parts"].arrayValue {
            switch p["type"].str {
            case "text":
                if role == "user" {
                    let bubble = ColorView(color: Palette.color("bg-soft"))
                    bubble.cornerRadius = 10
                    let l = NSTextField.wrapping(p["text"].str, font: Theme.font(14), width: 300)
                    bubble.pin(l, insets: NSEdgeInsets(top: 8, left: 12, bottom: 8, right: 12))
                    items.append(bubble)
                    for r in p["refs"].arrayValue + m["meta"]["refs"].arrayValue {
                        let chip = NSTextField.label("↳ " + (r["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? String(r["text"].str.prefix(30))), font: Theme.font(12), color: Palette.color("text-3"))
                        items.append(chip)
                    }
                } else {
                    let d = StaticDocView(blocks: [])
                    d.onHeightChange = { [weak self] in self?.superview?.superview?.superview?.needsLayout = true; (self?.panel)?.needsLayout = true }
                    docs.append(d)
                    items.append(d)
                    let text = p["text"].str
                    Task { await d.setMarkdown(text) }
                }
            case "reasoning":
                let t = TextButton(tr("agent.thinking"), icon: "chevron-right")
                t.font = Theme.font(12.5)
                t.color = Palette.color("text-3")
                let detail = NSTextField.wrapping(p["text"].str, font: Theme.font(12.5), color: Palette.color("text-3"), width: 300)
                detail.isHidden = true
                t.onClick = { [weak self, weak detail, weak t] in detail?.isHidden.toggle(); t?.icon = detail?.isHidden == false ? "chevron-down" : "chevron-right"; self?.panel?.needsLayout = true }
                items.append(t)
                items.append(detail)
            case "tool_call":
                let st = p["status"].string ?? "done"
                let label = p["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? p["name"].str
                let icon = st == "error" || st == "denied" ? "error" : (st == "running" || st == "preparing" ? "clock" : "check")
                let row = ColorView(color: Palette.color("bg-soft"))
                row.cornerRadius = 6
                let summary = Self.toolSummary(p)
                row.pin(hstack([NSImageView(image: Icons.image(icon, size: 13, color: st == "error" ? Palette.color("danger") : Palette.color("text-3"))),
                                NSTextField.label(label + (summary.isEmpty ? "" : "  " + summary), font: Theme.font(12.5), color: Palette.color("text-2"))], spacing: 6),
                        insets: NSEdgeInsets(top: 5, left: 8, bottom: 5, right: 8))
                items.append(row)
            case "tool_result": continue
            case "status":
                let s = NSTextField.label(p["text"].str, font: Theme.font(12.5), color: Palette.color("text-3"))
                items.append(hstack([spinner(), s], spacing: 6))
                (items.last?.subviews.first as? NSProgressIndicator)?.startAnimation(nil)
            default: continue
            }
        }
        items.forEach(addSubview)
    }

    static func toolSummary(_ p: JSON) -> String {
        let a = p["args"]
        for k in ["title", "query", "page_id", "url", "q"] where !a[k].str.isEmpty { return String(a[k].str.prefix(40)) }
        return ""
    }

    func height(forWidth w: CGFloat) -> CGFloat {
        var y: CGFloat = 0
        for v in items where !v.isHidden {
            let h: CGFloat
            if let d = v as? StaticDocView { h = d.height(forWidth: w) } else if let t = v as? NSTextField, t.cell?.wraps == true { t.preferredMaxLayoutWidth = w - 24; h = t.fittingSize.height } else { h = max(20, v.fittingSize.height) }
            y += h + 6
        }
        return max(20, y)
    }

    override func layout() {
        super.layout()
        var y: CGFloat = 0
        let w = bounds.width
        for v in items where !v.isHidden {
            var h: CGFloat
            var x: CGFloat = 0
            var vw = w
            if let d = v as? StaticDocView { h = d.height(forWidth: w) } else if role == "user", v is ColorView {
                let s = v.fittingSize
                vw = min(w * 0.85, max(60, s.width)); h = s.height; x = w - vw
            } else if let t = v as? NSTextField, t.cell?.wraps == true { t.preferredMaxLayoutWidth = w - 24; h = t.fittingSize.height } else { h = max(20, v.fittingSize.height) }
            if role == "user", let l = v as? NSTextField, l.cell?.wraps == false { x = w - min(w, l.fittingSize.width); vw = min(w, l.fittingSize.width) }
            v.frame = NSRect(x: x, y: y, width: vw, height: h)
            y += h + 6
        }
    }
}

/// 确认 / 提问卡片（同网页版 InteractionCard.vue）。
final class InteractionCard: ColorView {
    init(_ it: JSON, panel: AgentPanel) {
        super.init(frame: .zero)
        color = Palette.color("bg-soft")
        borderColor = Palette.color("accent")
        cornerRadius = 8
        var vs: [NSView] = []
        let id = it["id"].str
        if it["kind"].str == "approval" {
            vs.append(NSTextField.label(tr("agent.approveTitle"), font: Theme.font(13, .semibold)))
            vs.append(NSTextField.wrapping((it["title"].string ?? it["name"].str) + "\n" + String(it["args"].pretty().prefix(400)), font: Theme.font(12), color: Palette.color("text-2"), width: 300))
            let reason = NSTextField.input("", placeholder: tr("agent.denyReason"))
            vs.append(reason)
            vs.append(hstack([
                Button(title: tr("agent.allow"), primary: true) { [weak panel] in panel?.respond(id, ["approve": true]) },
                Button(title: tr("agent.alwaysAllow")) { [weak panel] in panel?.respond(id, ["approve": true, "always": true]) },
                Button(title: tr("agent.deny")) { [weak panel, weak reason] in panel?.respond(id, ["approve": false, "answer": JSON(reason?.stringValue ?? "")]) },
            ], spacing: 6))
        } else {
            var answers: [String: JSON] = [:]
            for q in it["questions"].arrayValue {
                let qid = q["id"].string ?? q["question"].str
                vs.append(NSTextField.wrapping(q["question"].str, font: Theme.font(13, .semibold), width: 300))
                let multi = q["multi"].boolValue || q["type"].str == "multi"
                for o in q["options"].arrayValue {
                    let label = o.string ?? o["label"].str
                    let b = multi ? NSButton(checkboxWithTitle: label, target: nil, action: nil) : NSButton(radioButtonWithTitle: label, target: nil, action: nil)
                    let t = ClosureTarget { [weak b] in
                        if multi { var cur = answers[qid]?.stringArray ?? []; if b?.state == .on { cur.append(label) } else { cur.removeAll { $0 == label } }; answers[qid] = JSON(cur) } else { answers[qid] = JSON(label) }
                    }
                    objc_setAssociatedObject(b, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
                    b.target = t; b.action = #selector(ClosureTarget.fire(_:))
                    vs.append(b)
                }
                let other = NSTextField.input("", placeholder: tr("agent.otherAnswer"))
                let t = ClosureTarget { [weak other] in if let s = other?.stringValue, !s.isEmpty { answers[qid] = JSON(s) } }
                objc_setAssociatedObject(other, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
                other.target = t; other.action = #selector(ClosureTarget.fire(_:))
                vs.append(other)
            }
            vs.append(Button(title: tr("agent.submit"), primary: true) { [weak panel] in
                var o = JSONObject()
                for (k, v) in answers { o[k] = v }
                panel?.respond(id, ["answers": .object(o)])
            })
        }
        let v = vstack(vs, spacing: 6)
        pin(v, insets: NSEdgeInsets(top: 10, left: 12, bottom: 10, right: 12))
    }
    required init?(coder: NSCoder) { fatalError() }
}
