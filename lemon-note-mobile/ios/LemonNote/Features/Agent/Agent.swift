import LemonNoteShared
import PhotosUI
import UIKit
import UniformTypeIdentifiers

/// 智能体（网页版 stores/agent.ts + components/agent/*，spec §9）：会话列表、流式消息（Markdown 原生渲染）、思考、工具调用、
/// 计划卡片、审批与提问卡片、权限模式、模型与思考档位、停止、撤销本轮、引用（页面、选中的文字）、图片。
/// 云端工作区的智能体直连服务器（§7.6）；运行事件经核心 agent.watch 续传（Lemi §4.6 同款），以 ws.event 的 run_event 推来。
final class AgentViewController: UIViewController, UITableViewDataSource, UITableViewDelegate, UITextViewDelegate {
    private var conversations: [JSON] = []
    private var currentID = UserDefaults.standard.string(forKey: "ln.agent.conv") ?? ""
    private var messages: [JSON] = []
    private var convTitle = ""
    private var settings: JSON = ["model": "", "effort": "high", "mode": "ask_destructive"]
    private var models: [JSON] = []
    private var ready = true
    private var providerError = ""
    private var defaultModel = ""
    private var refs: [JSON] = []
    private var images: [String] = []
    private var runID = ""
    private var running = false
    private var lastSeq = 0
    private var live = (text: "", reasoning: "", tools: [JSON](), notice: "", retry: "", compacting: false, sub: "")
    private var toolStatus: [String: JSON] = [:]
    private var interactions: [JSON] = []
    private var todos: [JSON] = []
    private var lastCheckpoint: (id: String, pages: Int)?
    private var errorText_ = ""
    private var openReasoning = Set<String>()

    private let table = UITableView(frame: .zero, style: .plain)
    private let input = UITextView()
    private let inputPlaceholder = UILabel()
    private let refsRow = UIStackView()
    private let sendButton = IconButton("send", size: 20, label: tr("agent.send"))
    private let modeButton = UIButton(type: .system)
    private let modelButton = UIButton(type: .system)
    private let planView = UILabel()
    private let footer = UIStackView()

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        title = tr("agent.newChat")
        navigationItem.leftBarButtonItem = UIBarButtonItem(image: Icon.image("menu", size: 20), primaryAction: UIAction { [weak self] _ in self?.showList() })
        navigationItem.rightBarButtonItems = [
            UIBarButtonItem(image: Icon.image("close", size: 18), primaryAction: UIAction { _ in Router.agent(false) }),
            UIBarButtonItem(image: Icon.image("plus", size: 20), primaryAction: UIAction { [weak self] _ in self?.newConversation() }),
        ]
        table.dataSource = self
        table.delegate = self
        table.separatorStyle = .none
        table.keyboardDismissMode = .interactive
        table.register(AgentMessageCell.self, forCellReuseIdentifier: "m")
        table.backgroundColor = C.bg
        buildComposer()
        let s = vstack([table, footer], spacing: 0)
        view.addSubview(s)
        s.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            s.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            s.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor),
            s.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor),
            s.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor),
        ])
        Session.current?.on("run_event", owner: self) { [weak self] d in self?.onEvent(d) }
        ChatRefs.added.observe(self) { [weak self] _ in self?.takeRefs() }
        takeRefs()
        Task {
            await loadModels()
            await loadList()
            if !currentID.isEmpty { await open(currentID) }
        }
    }

    deinit {
        let rid = runID
        if !rid.isEmpty, let ws = MainActor.assumeIsolated({ Session.current?.wsID }) {
            MainActor.assumeIsolated { AppCore.shared.rpc?.fire("agent.unwatch", ["ws": JSON(ws), "run_id": JSON(rid)]) }
        }
    }

    private func takeRefs() {
        for r in ChatRefs.take() where !refs.contains(where: { $0["kind"] == r["kind"] && $0["id"] == r["id"] && $0["text"] == r["text"] }) { refs.append(r) }
        renderRefs()
    }

    // MARK: 输入区

    private func buildComposer() {
        footer.axis = .vertical
        footer.spacing = 6
        footer.isLayoutMarginsRelativeArrangement = true
        footer.layoutMargins = UIEdgeInsets(top: 6, left: 12, bottom: 8, right: 12)
        planView.numberOfLines = 0
        planView.font = Theme.shared.ui(13)
        planView.isHidden = true
        refsRow.axis = .horizontal
        refsRow.spacing = 6
        input.font = Theme.shared.ui(15)
        input.isScrollEnabled = false
        input.backgroundColor = C.bgSoft
        input.layer.cornerRadius = 10
        input.layer.borderWidth = 1
        input.layer.borderColor = C.border.cgColor
        input.textContainerInset = UIEdgeInsets(top: 9, left: 8, bottom: 9, right: 8)
        input.delegate = self
        input.heightAnchor.constraint(greaterThanOrEqualToConstant: 40).isActive = true
        input.heightAnchor.constraint(lessThanOrEqualToConstant: 160).isActive = true
        inputPlaceholder.text = tr("ios.agent.placeholder")
        inputPlaceholder.font = Theme.shared.ui(15)
        inputPlaceholder.textColor = C.text3
        input.addSubview(inputPlaceholder)
        inputPlaceholder.translatesAutoresizingMaskIntoConstraints = false
        inputPlaceholder.leadingAnchor.constraint(equalTo: input.leadingAnchor, constant: 13).isActive = true
        inputPlaceholder.topAnchor.constraint(equalTo: input.topAnchor, constant: 9).isActive = true
        sendButton.addAction(UIAction { [weak self] _ in self?.sendOrStop() }, for: .touchUpInside)
        let attach = IconButton("image", size: 20, label: tr("editor.image")) { [weak self] in self?.pickImage() }
        for b in [modeButton, modelButton] {
            b.showsMenuAsPrimaryAction = true
            b.titleLabel?.font = Theme.shared.ui(12)
            b.tintColor = C.text2
        }
        let opts = hstack([modeButton, modelButton, Spacer(), attach], spacing: 10)
        footer.addArrangedSubview(planView)
        footer.addArrangedSubview(refsRow)
        footer.addArrangedSubview(hstack([input, sendButton], spacing: 6, align: .bottom))
        footer.addArrangedSubview(opts)
        refreshComposer()
    }

    func textViewDidChange(_ textView: UITextView) { inputPlaceholder.isHidden = !textView.text.isEmpty }

    private func refreshComposer() {
        sendButton.iconName = running ? "stop" : "send"
        sendButton.tint(running ? C.danger : C.accent)
        let modes = ["plan": "agent.modePlan", "ask_all": "agent.modeAskAll", "ask_destructive": "agent.modeAskDestructive", "auto": "agent.modeAuto"]
        modeButton.setTitle(tr(modes[settings["mode"].str] ?? "agent.modeAskDestructive") + " ▾", for: .normal)
        modeButton.menu = Menus.build(["plan", "ask_all", "ask_destructive", "auto"].map { m in
            .item(tr(modes[m]!), nil, checked: settings["mode"].str == m) { [weak self] in self?.settings["mode"] = JSON(m); self?.saveSettings() }
        })
        let cur = models.first { $0["id"].str == (settings["model"].str.isEmpty ? defaultModel : settings["model"].str) }
        modelButton.setTitle((cur?["name"].string ?? tr("agent.model")) + " · " + effortName(settings["effort"].str) + " ▾", for: .normal)
        var items: [MenuItem] = [.group(models.filter { $0["featured"].bool ?? true }.map { m in
            .item(m["name"].str, nil, checked: m["id"].str == cur?["id"].str) { [weak self] in self?.settings["model"] = m["id"]; self?.saveSettings() }
        })]
        let efforts = cur?["efforts"].stringArray ?? ["none", "low", "medium", "high"]
        items.append(.sub(tr("agent.effort"), "sparkle", efforts.map { e in
            .item(effortName(e), nil, checked: settings["effort"].str == e) { [weak self] in self?.settings["effort"] = JSON(e); self?.saveSettings() }
        }))
        modelButton.menu = Menus.build(items)
        let done = todos.filter { $0["status"].str == "completed" }.count
        planView.isHidden = todos.isEmpty
        let plan = NSMutableAttributedString(string: tr("agent.plan") + " \(done)/\(todos.count)\n", attributes: [.font: Theme.shared.ui(13, .semibold), .foregroundColor: C.text])
        for t in todos {
            let st = t["status"].str
            plan.append(NSAttributedString(string: (st == "completed" ? "☑ " : st == "in_progress" ? "◐ " : "☐ ") + t["content"].str + "\n",
                                           attributes: [.font: Theme.shared.ui(13), .foregroundColor: st == "completed" ? C.text3 : C.text]))
        }
        planView.attributedText = plan
    }

    private func effortName(_ e: String) -> String {
        let m = ["none": "agent.effortNone", "minimal": "agent.effortMin", "low": "agent.effortLow", "medium": "agent.effortMid", "high": "agent.effortHigh",
                 "xhigh": "agent.effortXHigh", "max": "agent.effortMax"]
        return tr(m[e] ?? "agent.effortHigh")
    }

    private func renderRefs() {
        refsRow.arrangedSubviews.forEach { $0.removeFromSuperview() }
        refsRow.isHidden = refs.isEmpty && images.isEmpty
        for (i, r) in refs.enumerated() {
            var cfg = UIButton.Configuration.gray()
            cfg.image = Icon.image(r["kind"].str == "selection" ? "quote" : (r["kind"].str == "database" ? "database" : "page"), size: 13)
            cfg.imagePadding = 4
            var t = AttributedString(String((r["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? r["text"].str).prefix(18)) + "  ×")
            t.font = Theme.shared.ui(12)
            cfg.attributedTitle = t
            cfg.contentInsets = NSDirectionalEdgeInsets(top: 3, leading: 6, bottom: 3, trailing: 6)
            let b = UIButton(configuration: cfg, primaryAction: UIAction { [weak self] _ in self?.refs.remove(at: i); self?.renderRefs() })
            refsRow.addArrangedSubview(b)
        }
        if !images.isEmpty { refsRow.addArrangedSubview(UILabel(tr("ios.agent.images", ["n": String(images.count)]), font: Theme.shared.ui(12), color: C.text2)) }
        refsRow.addArrangedSubview(Spacer())
    }

    private func pickImage() {
        var cfg = PHPickerConfiguration()
        cfg.filter = .images
        cfg.selectionLimit = 4
        let p = PHPickerViewController(configuration: cfg)
        let d = MediaPickerDelegate { [weak self] results in
            guard let s = Session.current else { return }
            for r in results {
                r.itemProvider.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { url, _ in
                    guard let url else { return }
                    let dst = AppCore.tempDir.appendingPathComponent(UUID().uuidString + "-" + url.lastPathComponent)
                    try? FileManager.default.copyItem(at: url, to: dst)
                    DispatchQueue.main.async {
                        MainActor.assumeIsolated {
                            _ = Task {
                                guard let f = try? await Attachments.upload(ws: s.wsID, url: dst, pageID: nil) else { return }
                                self?.images.append(f["id"].str)
                                self?.renderRefs()
                            }
                        }
                    }
                }
            }
        }
        p.delegate = d
        objc_setAssociatedObject(p, &MediaPickerDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        present(p, animated: true)
    }

    // MARK: 数据

    private func api(_ m: String, _ path: String, _ body: JSON = .null) async throws -> JSON {
        guard let s = Session.current else { throw CoreError(code: "core_not_ready") }
        return try await s.api(m, path, body: body, via: "server")
    }

    private func loadModels() async {
        do {
            let r = try await api("GET", "/api/agent/models")
            ready = r["ready"].bool ?? true
            providerError = r["error"].str
            models = r["models"].arrayValue
            defaultModel = r["default"].str
        } catch {
            ready = false
            providerError = errorText(error)
        }
        refreshComposer()
        table.reloadData()
    }

    private func loadList() async {
        conversations = (try? await api("GET", "/api/agent/conversations"))?["conversations"].arrayValue ?? []
    }

    private func open(_ id: String) async {
        resetLive()
        interactions = []
        errorText_ = ""
        lastCheckpoint = nil
        do {
            let r = try await api("GET", "/api/agent/conversations/\(id)")
            currentID = id
            UserDefaults.standard.set(id, forKey: "ln.agent.conv")
            messages = r["messages"].arrayValue
            convTitle = r["conversation"]["title"].str
            title = convTitle.isEmpty ? tr("agent.newChat") : convTitle
            let st = r["conversation"]["settings"]
            settings = ["model": st["model"], "effort": JSON(st["effort"].string ?? "high"), "mode": JSON(st["mode"].string ?? "ask_destructive")]
            todos = r["todos"].arrayValue
            if let last = r["checkpoints"].arrayValue.filter({ $0["reverted_at"].isNull }).last, r["active_run"].isNull {
                let changes = (try? JSON.parse(last["changes"].str)) ?? .null
                lastCheckpoint = (last["id"].str, changes["pages"].object?.count ?? 0)
            }
            if r["active_run"].isObject {
                runID = r["active_run"]["id"].str
                running = true
                interactions = r["active_run"]["pending"].arrayValue
                watch(runID, after: r["active_run"]["resume_from"].intValue)
            } else {
                running = false
            }
        } catch {
            currentID = ""
            messages = []
        }
        refreshComposer()
        reload(scroll: true)
    }

    private func newConversation() {
        unwatch()
        currentID = ""
        UserDefaults.standard.set("", forKey: "ln.agent.conv")
        messages = []
        convTitle = ""
        title = tr("agent.newChat")
        todos = []
        lastCheckpoint = nil
        running = false
        resetLive()
        refreshComposer()
        reload(scroll: false)
    }

    private func resetLive() { live = ("", "", [], "", "", false, "") ; toolStatus = [:] }

    private func saveSettings() {
        refreshComposer()
        guard !currentID.isEmpty else { return }
        Task { _ = try? await api("PATCH", "/api/agent/conversations/\(currentID)", ["settings": settings]) }
    }

    private func sendOrStop() {
        if running {
            Task { _ = try? await api("POST", "/api/agent/runs/\(runID)/stop") }
            return
        }
        let text = input.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty || !images.isEmpty else { return }
        input.text = ""
        inputPlaceholder.isHidden = false
        let sentRefs = refs
        let sentImages = images
        refs = []
        images = []
        renderRefs()
        Task {
            do {
                if currentID.isEmpty {
                    let r = try await api("POST", "/api/agent/conversations", ["settings": settings])
                    currentID = r["conversation"]["id"].str
                    UserDefaults.standard.set(currentID, forKey: "ln.agent.conv")
                }
                let r = try await api("POST", "/api/agent/conversations/\(currentID)/messages", [
                    "text": JSON(text), "refs": .array(sentRefs), "images": .array(sentImages.map { ["file_id": JSON($0)] }),
                    "model": settings["model"], "effort": settings["effort"], "mode": settings["mode"], "current_page": JSON(Router.shell?.currentPageID ?? ""),
                ])
                if !running || r["run_id"].str != runID {
                    messages.append(r["message"])
                    runID = r["run_id"].str
                    running = true
                    lastCheckpoint = nil
                    resetLive()
                    watch(runID, after: 0)
                }
                refreshComposer()
                reload(scroll: true)
                await loadList()
            } catch {
                errorText_ = errorText(error)
                reload(scroll: true)
            }
        }
    }

    private func watch(_ id: String, after: Int) {
        guard let s = Session.current else { return }
        lastSeq = after
        AppCore.shared.rpc?.fire("agent.watch", ["ws": JSON(s.wsID), "run_id": JSON(id), "after": JSON(after), "conversation_id": JSON(currentID)])
    }

    private func unwatch() {
        guard !runID.isEmpty, let s = Session.current else { return }
        AppCore.shared.rpc?.fire("agent.unwatch", ["ws": JSON(s.wsID), "run_id": JSON(runID)])
    }

    /// 运行事件（同网页版 stores/agent.ts 的 handle）。
    private func onEvent(_ d: JSON) {
        let ev = d["event"].isObject ? d["event"] : d
        guard ev["run_id"].string == nil || ev["run_id"].str == runID else { return }
        let seq = ev["seq"].intValue
        if seq > 0 && seq <= lastSeq { return }
        if seq > 0 { lastSeq = seq; watchRetries = 0 }
        let x = ev["data"]
        switch ev["type"].str {
        case "user_message":
            if !messages.contains(where: { $0["id"] == x["id"] }) { messages.append(x) }
        case "assistant_start": live.text = ""; live.reasoning = ""; live.tools = []; live.retry = ""
        // 流式正文与思考逐小段推来（text 是增量，§4.2 agent.watch）：拼接后只合并刷新进行中的那一行
        case "text": live.text += x["text"].str; scheduleLiveRefresh(); return
        case "reasoning": live.reasoning += x["text"].str; scheduleLiveRefresh(); return
        case "watch_end":
            // 订阅结束但没收到 run_done（例如连接中断）：退避后从最后一条续订（1、2、4…最多 30 秒），不轮询
            if running {
                let id = runID, delay = min(30.0, pow(2.0, Double(watchRetries)))
                watchRetries += 1
                DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                    guard let self, self.running, self.runID == id else { return }
                    self.watch(id, after: self.lastSeq)
                }
            }
        case "step_reset": live.text = ""; live.reasoning = ""; live.tools = []
        case "retry": live.retry = "\(x["error"].str)，\(x["wait"].intValue)s"
        case "tool_start": live.tools.append(["call_id": x["call_id"], "name": x["name"], "title": x["title"], "status": "preparing"])
        case "tool_call":
            if let i = live.tools.firstIndex(where: { $0["call_id"] == x["call_id"] }) { live.tools[i]["args"] = x["args"]; live.tools[i]["status"] = "running" } else {
                live.tools.append(["call_id": x["call_id"], "name": x["name"], "title": x["title"], "args": x["args"], "status": "running"])
            }
            toolStatus[x["call_id"].str] = ["status": "running", "title": x["title"]]
        case "tool_result": toolStatus[x["call_id"].str] = ["status": x["status"], "text": x["text"], "duration": x["duration"]]
        case "message_saved":
            Task { await refreshMessages(); if x["role"].str == "assistant" { live.text = ""; live.reasoning = ""; live.tools = [] } }
        case "approval", "question":
            if !interactions.contains(where: { $0["id"] == x["id"] }) { var it = x; it["kind"] = ev["type"]; interactions.append(it) }
        case "interaction_done": interactions.removeAll { $0["id"] == x["id"] }
        case "todos": todos = x.arrayValue; refreshComposer()
        case "notice": live.notice = x["text"].str
        case "compaction_start": live.compacting = true
        case "compaction_done": live.compacting = false
        case "sub_start": live.sub = x["task"].str
        case "sub_progress": live.sub = x["task"].str + " · " + (x["title"].string ?? x["tool"].str)
        case "sub_done": live.sub = ""
        case "run_done":
            running = false
            interactions = []
            if x["status"].str == "error" { errorText_ = x["error"].string ?? tr("errors.internal") }
            if let cp = x["checkpoint_id"].string { lastCheckpoint = (cp, x["changed_pages"].intValue) }
            Task { await refreshMessages(); resetLive(); await loadList(); refreshComposer(); reload(scroll: true) }
        default: break
        }
        refreshComposer()
        reload(scroll: true)
    }

    private func refreshMessages() async {
        guard !currentID.isEmpty, let r = try? await api("GET", "/api/agent/conversations/\(currentID)") else { return }
        messages = r["messages"].arrayValue
        convTitle = r["conversation"]["title"].str
        title = convTitle.isEmpty ? tr("agent.newChat") : convTitle
        reload(scroll: true)
    }

    private func respond(_ id: String, _ body: JSON) {
        Task {
            do {
                var b = body
                b["id"] = JSON(id)
                _ = try await api("POST", "/api/agent/runs/\(runID)/respond", b)
                interactions.removeAll { $0["id"].str == id }
                reload(scroll: false)
            } catch { Toast.error(error) }
        }
    }

    private func revert() {
        guard let cp = lastCheckpoint else { return }
        Task {
            do {
                let r = try await api("POST", "/api/agent/checkpoints/\(cp.id)/revert")
                lastCheckpoint = nil
                Toast.show(tr("agent.reverted", ["n": String(r["pages"].intValue)]), .success)
                reload(scroll: false)
            } catch { Toast.error(error) }
        }
    }

    private func showList() {
        let vc = ConversationListViewController(items: conversations, current: currentID) { [weak self] id in
            Task { await self?.open(id) }
        } onRename: { [weak self] id, t in
            Task { _ = try? await self?.api("PATCH", "/api/agent/conversations/\(id)", ["title": JSON(t)]); await self?.loadList() }
        } onDelete: { [weak self] id in
            Task {
                _ = try? await self?.api("DELETE", "/api/agent/conversations/\(id)")
                if id == self?.currentID { self?.newConversation() }
                await self?.loadList()
            }
        }
        presentSheet(vc)
    }

    // MARK: 列表：消息 + 实时 + 交互卡片 + 尾部（撤销本轮、错误、欢迎）

    private enum Row { case message(JSON), live, interaction(JSON), revert, error, welcome, noProvider }

    private var rows: [Row] {
        if !ready { return [.noProvider] }
        var r: [Row] = messages.filter { $0["role"].str != "tool" }.map { .message($0) }
        if running || !live.text.isEmpty || !live.tools.isEmpty || live.compacting || !live.sub.isEmpty { r.append(.live) }
        r += interactions.map { .interaction($0) }
        if lastCheckpoint != nil && !running { r.append(.revert) }
        if !errorText_.isEmpty { r.append(.error) }
        if messages.isEmpty && !running { r.append(.welcome) }
        return r
    }

    private var liveRefreshPending = false
    private var watchRetries = 0

    /// 流式增量合并到每 50 ms 刷新一次，只重配「进行中」那一行（逐条推送时不整表重载）。
    private func scheduleLiveRefresh() {
        if liveRefreshPending { return }
        liveRefreshPending = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [weak self] in
            guard let self else { return }
            self.liveRefreshPending = false
            let rows = self.rows
            guard let i = rows.firstIndex(where: { if case .live = $0 { return true }; return false }),
                  self.table.numberOfRows(inSection: 0) == rows.count else { self.reload(scroll: true); return }
            UIView.performWithoutAnimation { self.table.reloadRows(at: [IndexPath(row: i, section: 0)], with: .none) }
            self.table.scrollToRow(at: IndexPath(row: rows.count - 1, section: 0), at: .bottom, animated: false)
        }
    }

    private func reload(scroll: Bool) {
        table.reloadData()
        if scroll, !rows.isEmpty { table.scrollToRow(at: IndexPath(row: rows.count - 1, section: 0), at: .bottom, animated: false) }
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { rows.count }

    private var results: [String: JSON] {
        var m: [String: JSON] = [:]
        for msg in messages where msg["role"].str == "tool" { for p in msg["parts"].arrayValue where !p["call_id"].str.isEmpty { m[p["call_id"].str] = p } }
        return m
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "m", for: indexPath) as! AgentMessageCell
        switch rows[indexPath.row] {
        case .message(let m): c.setMessage(m, results: results, live: toolStatus, running: running, openReasoning: openReasoning) { [weak self] key in
            guard let self else { return }
            if self.openReasoning.contains(key) { self.openReasoning.remove(key) } else { self.openReasoning.insert(key) }
            self.table.reloadData()
        }
        case .live: c.setLive(text: live.text, reasoning: live.reasoning, tools: live.tools, status: toolStatus, hints: [live.compacting ? tr("agent.compacting") : "", live.sub, live.retry, live.notice,
                                                                                                                           running && live.text.isEmpty && live.tools.isEmpty ? tr("agent.working") : ""].filter { !$0.isEmpty })
        case .interaction(let it): c.setInteraction(it) { [weak self] body in self?.respond(it["id"].str, body) }
        case .revert: c.setAction(tr("agent.changedPages", ["n": String(lastCheckpoint?.pages ?? 0)]), button: tr("agent.revert")) { [weak self] in self?.revert() }
        case .error: c.setNote(errorText_, danger: true)
        case .welcome: c.setNote(tr("agent.welcome"), danger: false)
        case .noProvider:
            c.setAction(providerError.isEmpty ? tr("agent.noProvider") : providerError, button: Session.current?.me?.isAdmin == true ? tr("settings.ai") : nil) { Router.settings("ai") }
        }
        return c
    }
}

/// 会话列表（网页版 ConversationList.vue）。
final class ConversationListViewController: UITableViewController {
    private let items: [JSON]
    private let current: String
    private let onPick: (String) -> Void
    private let onRename: (String, String) -> Void
    private let onDelete: (String) -> Void

    init(items: [JSON], current: String, onPick: @escaping (String) -> Void, onRename: @escaping (String, String) -> Void, onDelete: @escaping (String) -> Void) {
        self.items = items
        self.current = current
        self.onPick = onPick
        self.onRename = onRename
        self.onDelete = onDelete
        super.init(style: .plain)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("agent.history")
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        tableView.backgroundView = items.isEmpty ? EmptyStateView(icon: "assistant", text: tr("common.none")) : nil
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { items.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        let it = items[indexPath.row]
        var cfg = c.defaultContentConfiguration()
        cfg.text = it["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("agent.newChat")
        cfg.secondaryText = TimeText.relative(it["updated_at"].double ?? 0) + (it["running"].boolValue ? " · " + tr("agent.working") : "")
        c.contentConfiguration = cfg
        c.accessoryType = it["id"].str == current ? .checkmark : .none
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        let id = items[indexPath.row]["id"].str
        dismiss(animated: true) { self.onPick(id) }
    }

    override func tableView(_ tableView: UITableView, trailingSwipeActionsConfigurationForRowAt indexPath: IndexPath) -> UISwipeActionsConfiguration? {
        let it = items[indexPath.row]
        let del = UIContextualAction(style: .destructive, title: tr("common.delete")) { [weak self] _, _, done in self?.onDelete(it["id"].str); self?.dismiss(animated: true); done(true) }
        let ren = UIContextualAction(style: .normal, title: tr("common.rename")) { [weak self] _, _, done in
            guard let self else { done(false); return }
            Task { if let t = await Dialog.prompt(self, title: tr("common.rename"), text: it["title"].str) { self.onRename(it["id"].str, t); self.dismiss(animated: true) }; done(true) }
        }
        return UISwipeActionsConfiguration(actions: [del, ren])
    }
}

/// 一条消息（用户气泡、助手的思考 / 正文 / 工具调用、交互卡片、提示）。
final class AgentMessageCell: UITableViewCell {
    private let stack = vstack([], spacing: 6)

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        selectionStyle = .none
        backgroundColor = .clear
        contentView.addSubview(stack)
        stack.pin(to: contentView, insets: UIEdgeInsets(top: 6, left: 14, bottom: 6, right: 14))
    }

    required init?(coder: NSCoder) { fatalError() }

    private func clear() { stack.arrangedSubviews.forEach { $0.removeFromSuperview() } }

    func setMessage(_ m: JSON, results: [String: JSON], live: [String: JSON], running: Bool, openReasoning: Set<String>, toggle: @escaping (String) -> Void) {
        clear()
        if m["role"].str == "user" {
            let p = m["parts"][0]
            let bubble = PaddedLabel()
            bubble.insets = UIEdgeInsets(top: 8, left: 12, bottom: 8, right: 12)
            bubble.numberOfLines = 0
            bubble.font = Theme.shared.ui(15)
            var t = p["text"].str
            let refs = p["refs"].arrayValue.map { "「" + (($0["title"].string.flatMap { $0.isEmpty ? nil : $0 }) ?? String($0["text"].str.prefix(20))) + "」" }
            if !refs.isEmpty { t = refs.joined(separator: " ") + "\n" + t }
            let imgs = m["parts"].arrayValue.filter { $0["type"].str == "image" }.count
            if imgs > 0 { t += "\n" + tr("ios.agent.images", ["n": String(imgs)]) }
            bubble.text = t
            bubble.backgroundColor = C.accentSoft
            bubble.layer.cornerRadius = 12
            bubble.clipsToBounds = true
            stack.alignment = .trailing
            stack.addArrangedSubview(bubble)
            bubble.widthAnchor.constraint(lessThanOrEqualTo: contentView.widthAnchor, multiplier: 0.85).isActive = true
            return
        }
        stack.alignment = .fill
        for (i, p) in m["parts"].arrayValue.enumerated() {
            switch p["type"].str {
            case "reasoning" where !p["text"].str.isEmpty:
                let key = m["id"].str + "\(i)"
                let b = UIButton(type: .system)
                b.contentHorizontalAlignment = .leading
                b.setImage(Icon.image("sparkle", size: 13), for: .normal)
                b.setTitle(" " + tr("agent.thinking") + (openReasoning.contains(key) ? " ▴" : " ▾"), for: .normal)
                b.titleLabel?.font = Theme.shared.ui(13)
                b.tintColor = C.text3
                b.addAction(UIAction { _ in toggle(key) }, for: .touchUpInside)
                stack.addArrangedSubview(b)
                if openReasoning.contains(key) { stack.addArrangedSubview(UILabel(p["text"].str, font: Theme.shared.ui(13), color: C.text3, lines: 0)) }
            case "text" where !p["text"].str.isEmpty:
                stack.addArrangedSubview(MarkdownView(p["text"].str))
            case "tool_call":
                let r = results[p["call_id"].str]
                let lv = live[p["call_id"].str]
                let status = r.map { $0["status"].string ?? ($0["is_error"].boolValue ? "error" : "done") } ?? lv?["status"].string ?? (running ? "running" : "interrupted")
                stack.addArrangedSubview(ToolRowView(title: p["title"].string ?? p["name"].str, status: status, detail: r?["text"].str ?? lv?["text"].str ?? "", args: p["args"]))
            default: break
            }
        }
        if let err = m["parts"].arrayValue.first(where: { $0["status"].str == "error" && !$0["data"]["error"].isNull })?["data"]["error"].string {
            stack.addArrangedSubview(UILabel(err, font: Theme.shared.ui(13), color: C.danger, lines: 0))
        }
    }

    func setLive(text: String, reasoning: String, tools: [JSON], status: [String: JSON], hints: [String]) {
        clear()
        stack.alignment = .fill
        if !reasoning.isEmpty && text.isEmpty { stack.addArrangedSubview(UILabel(tr("agent.thinking") + " …", font: Theme.shared.ui(13), color: C.text3)) }
        if !text.isEmpty { stack.addArrangedSubview(MarkdownView(text)) }
        for t in tools {
            let st = status[t["call_id"].str]
            stack.addArrangedSubview(ToolRowView(title: t["title"].string ?? t["name"].str, status: st?["status"].string ?? t["status"].str, detail: st?["text"].str ?? "", args: t["args"]))
        }
        for h in hints {
            let sp = UIActivityIndicatorView(style: .medium)
            sp.startAnimating()
            stack.addArrangedSubview(hstack([sp, UILabel(h, font: Theme.shared.ui(13), color: C.text3, lines: 0), Spacer()], spacing: 6))
        }
    }

    func setInteraction(_ it: JSON, respond: @escaping (JSON) -> Void) {
        clear()
        stack.alignment = .fill
        let card = vstack([], spacing: 8)
        card.isLayoutMarginsRelativeArrangement = true
        card.layoutMargins = UIEdgeInsets(top: 10, left: 12, bottom: 10, right: 12)
        card.backgroundColor = C.bgSoft
        card.layer.cornerRadius = 10
        if it["kind"].str == "approval" {
            card.addArrangedSubview(UILabel(tr("agent.approveTitle"), font: Theme.shared.ui(14, .semibold), color: C.text))
            card.addArrangedSubview(UILabel(it["title"].string ?? it["name"].str, font: Theme.shared.ui(14), color: it["destructive"].boolValue ? C.danger : C.text2, lines: 0))
            if !it["args"].isNull { card.addArrangedSubview(UILabel(String(it["args"].pretty().prefix(600)), font: Theme.shared.mono(11), color: C.text3, lines: 0)) }
            card.addArrangedSubview(hstack([
                makeButton(tr("agent.deny"), style: "danger") { respond(["approve": false]) },
                makeButton(tr("agent.alwaysAllow")) { respond(["approve": true, "always": true]) },
                makeButton(tr("agent.allow"), style: "primary") { respond(["approve": true]) },
            ], spacing: 6))
        } else {
            var answers: [Int: [String]] = [:]
            let qs = it["questions"].arrayValue
            for (qi, q) in qs.enumerated() {
                card.addArrangedSubview(UILabel(q["question"].string ?? q["header"].str, font: Theme.shared.ui(14, .semibold), color: C.text, lines: 0))
                let multi = q["multi"].boolValue || q["multiSelect"].boolValue
                for o in q["options"].arrayValue {
                    let label = o["label"].string ?? o.str
                    let b = UIButton(type: .system)
                    b.contentHorizontalAlignment = .leading
                    b.setTitle("○  " + label, for: .normal)
                    b.titleLabel?.numberOfLines = 0
                    b.tintColor = C.text
                    b.addAction(UIAction { [weak b] _ in
                        var cur = answers[qi] ?? []
                        if multi { if let i = cur.firstIndex(of: label) { cur.remove(at: i) } else { cur.append(label) } } else { cur = cur == [label] ? [] : [label] }
                        answers[qi] = cur
                        b?.setTitle((cur.contains(label) ? "●  " : "○  ") + label, for: .normal)
                    }, for: .touchUpInside)
                    card.addArrangedSubview(b)
                }
            }
            card.addArrangedSubview(makeButton(tr("agent.submit"), style: "primary") {
                let lines = qs.enumerated().map { i, q in (q["header"].string ?? q["question"].str) + "：" + (answers[i] ?? []).joined(separator: "、") }
                respond(["answer": JSON(lines.joined(separator: "\n"))])
            })
            card.addArrangedSubview(makeButton(tr("agent.otherAnswer")) { [weak self] in
                guard let host = self?.parentViewController else { return }
                Task { if let t = await Dialog.prompt(host, title: tr("agent.otherAnswer")), !t.isEmpty { respond(["answer": JSON(t)]) } }
            })
        }
        stack.addArrangedSubview(card)
    }

    func setAction(_ text: String, button: String?, run: @escaping () -> Void) {
        clear()
        stack.alignment = .fill
        var views: [UIView] = [UILabel(text, font: Theme.shared.ui(13), color: C.text2, lines: 0), Spacer()]
        if let button { views.append(makeButton(button, style: "plain", icon: "undo", action: run)) }
        stack.addArrangedSubview(hstack(views, spacing: 8))
    }

    func setNote(_ text: String, danger: Bool) {
        clear()
        stack.alignment = .center
        let l = UILabel(text, font: Theme.shared.ui(14), color: danger ? C.danger : C.text3, lines: 0)
        l.textAlignment = .center
        stack.addArrangedSubview(l)
    }
}

/// 工具调用行（网页版 ToolRow.vue）：标题、状态、点开看参数与结果。
final class ToolRowView: UIView {
    init(title: String, status: String, detail: String, args: JSON) {
        super.init(frame: .zero)
        let icon: String = ["done": "check", "error": "error", "denied": "close", "interrupted": "stop"][status] ?? "refresh"
        let iv = UIImageView(image: Icon.image(icon, size: 13))
        iv.tintColor = status == "error" || status == "denied" ? C.danger : (status == "done" ? C.success : C.text3)
        iv.setContentHuggingPriority(.required, for: .horizontal)
        let b = UIButton(type: .system)
        b.contentHorizontalAlignment = .leading
        b.setTitle(title, for: .normal)
        b.titleLabel?.font = Theme.shared.ui(13)
        b.titleLabel?.lineBreakMode = .byTruncatingTail
        b.tintColor = C.text2
        b.addAction(UIAction { [weak self] _ in
            guard let host = self?.parentViewController else { return }
            let vc = UIViewController()
            vc.title = title
            let tv = UITextView()
            tv.isEditable = false
            tv.font = Theme.shared.mono(12)
            tv.text = (args.isNull ? "" : args.pretty() + "\n\n") + detail
            vc.view.addSubview(tv)
            tv.pin(to: vc.view)
            vc.navigationItem.leftBarButtonItem = vc.closeButton()
            host.presentSheet(vc)
        }, for: .touchUpInside)
        let row = hstack([iv, b], spacing: 6)
        addSubview(row)
        row.pin(to: self, insets: UIEdgeInsets(top: 2, left: 8, bottom: 2, right: 0))
        layer.cornerRadius = 6
        backgroundColor = C.bgSoft
    }

    required init?(coder: NSCoder) { fatalError() }
}

/// 智能体消息的 Markdown 原生渲染（§14.4 智能体：流式消息 Markdown 原生渲染）。
final class MarkdownView: UIView {
    init(_ md: String) {
        super.init(frame: .zero)
        let s = vstack([], spacing: 8)
        for b in MarkdownLite.parse(md) {
            switch b {
            case .heading(let lv, let spans):
                s.addArrangedSubview(label(spans, font: Theme.shared.ui([20, 18, 16, 15, 15, 15][min(5, lv - 1)], .semibold)))
            case .paragraph(let spans):
                s.addArrangedSubview(label(spans, font: Theme.shared.ui(15)))
            case .quote(let spans):
                let l = label(spans, font: Theme.shared.ui(15))
                let bar = UIView()
                bar.backgroundColor = C.borderStrong
                bar.widthAnchor.constraint(equalToConstant: 3).isActive = true
                s.addArrangedSubview(hstack([bar, l], spacing: 8, align: .fill))
            case .code(let lang, let text):
                let l = PaddedLabel()
                l.insets = UIEdgeInsets(top: 8, left: 10, bottom: 8, right: 10)
                l.text = text
                l.font = Theme.shared.mono(13)
                l.numberOfLines = 0
                l.backgroundColor = C.codeBg
                l.layer.cornerRadius = 6
                l.clipsToBounds = true
                l.accessibilityHint = lang
                s.addArrangedSubview(l)
            case .list(let ordered, let items):
                for (i, it) in items.enumerated() {
                    let mark = it.checked.map { $0 ? "☑" : "☐" } ?? (ordered ? "\(i + 1)." : "•")
                    let m = UILabel(mark, font: Theme.shared.ui(15), color: C.text2)
                    m.setContentHuggingPriority(.required, for: .horizontal)
                    let row = hstack([m, label(it.spans, font: Theme.shared.ui(15))], spacing: 6, align: .firstBaseline)
                    row.isLayoutMarginsRelativeArrangement = true
                    row.layoutMargins = UIEdgeInsets(top: 0, left: CGFloat(it.level) * 16, bottom: 0, right: 0)
                    s.addArrangedSubview(row)
                }
            case .table(let header, let rows):
                let text = ([header] + rows).map { r in r.map { $0.map(\.text).joined() }.joined(separator: "  |  ") }.joined(separator: "\n")
                let sc = UIScrollView()
                let l = UILabel(text, font: Theme.shared.mono(12), color: C.text, lines: 0)
                sc.addSubview(l)
                l.translatesAutoresizingMaskIntoConstraints = false
                NSLayoutConstraint.activate([
                    l.leadingAnchor.constraint(equalTo: sc.contentLayoutGuide.leadingAnchor), l.trailingAnchor.constraint(equalTo: sc.contentLayoutGuide.trailingAnchor),
                    l.topAnchor.constraint(equalTo: sc.contentLayoutGuide.topAnchor), l.bottomAnchor.constraint(equalTo: sc.contentLayoutGuide.bottomAnchor),
                    sc.heightAnchor.constraint(equalTo: l.heightAnchor),
                ])
                s.addArrangedSubview(sc)
            case .rule:
                let v = UIView()
                v.backgroundColor = C.border
                v.heightAnchor.constraint(equalToConstant: 1).isActive = true
                s.addArrangedSubview(v)
            }
        }
        addSubview(s)
        s.pin(to: self)
    }

    required init?(coder: NSCoder) { fatalError() }

    private func label(_ spans: [MarkdownLite.Span], font: UIFont) -> UIView {
        let tv = UITextView()
        tv.isEditable = false
        tv.isScrollEnabled = false
        tv.backgroundColor = .clear
        tv.textContainerInset = .zero
        tv.textContainer.lineFragmentPadding = 0
        let out = NSMutableAttributedString()
        for sp in spans {
            var f = font
            if sp.code { f = Theme.shared.mono(font.pointSize * 0.9) }
            var traits: UIFontDescriptor.SymbolicTraits = []
            if sp.bold { traits.insert(.traitBold) }
            if sp.italic { traits.insert(.traitItalic) }
            if !traits.isEmpty, let d = f.fontDescriptor.withSymbolicTraits(traits) { f = UIFont(descriptor: d, size: f.pointSize) }
            var a: [NSAttributedString.Key: Any] = [.font: f, .foregroundColor: C.text]
            if sp.code { a[.backgroundColor] = C.codeBg }
            if sp.strike { a[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
            if let l = sp.link {
                // 站内页面链接在应用里打开，外部链接由用户点按后用浏览器打开
                a[.link] = URL(string: l.hasPrefix("/p/") ? "lemonnote://page/" + l.dropFirst(3) : l) as Any
            }
            out.append(NSAttributedString(string: sp.text, attributes: a))
        }
        tv.attributedText = out
        tv.linkTextAttributes = [.foregroundColor: C.accent]
        tv.delegate = LinkDelegate.shared
        return tv
    }
}

/// 智能体消息里的链接：站内页面在应用里打开，其他交给系统。
final class LinkDelegate: NSObject, UITextViewDelegate {
    static let shared = LinkDelegate()
    func textView(_ textView: UITextView, shouldInteractWith URL: URL, in characterRange: NSRange, interaction: UITextItemInteraction) -> Bool {
        if URL.scheme == "lemonnote", URL.host == "page" {
            Router.open(URL.lastPathComponent)
            return false
        }
        if URL.scheme == "lemon", URL.host == "page" {
            Router.open(URL.lastPathComponent)
            return false
        }
        return true
    }
}

extension IconButton {
    func tint(_ c: UIColor) { tintColor = c }
}

