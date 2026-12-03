using System.IO;

namespace LemonNote;

/// <summary>流式生成中的一次工具调用（同网页版 stores/agent.ts 的 LiveTool）</summary>
internal sealed class LiveTool
{
    public string CallId = "", Name = "", Title = "", Status = "preparing", Text = "";
    public object? Args;
    public JObj? Data;
    public double Duration;
}

/// <summary>
/// 一个工作区的智能体会话状态（照搬网页版 stores/agent.ts）：会话列表、当前会话、消息、运行事件流、引用草稿、审批与提问、计划、上下文用量、检查点。
/// 运行事件经 agent.watch 订阅（核心读 SSE /api/agent/runs/{id}/events，经 ws.event 的 run_event 推来）；核心没有这个方法时每秒轮询会话直到运行结束。
/// 全部在界面线程上读写；Dispose 时取消流与定时器（§14.8）。
/// </summary>
internal sealed class AgentStore : IDisposable
{
    public readonly string Ws;
    public readonly Observable Changed = new();

    public List<JObj> Conversations = new();
    public string CurrentId = "";
    public string Title = "";
    public List<JObj> Messages = new();
    public JObj Settings = Json.O("model", "", "effort", "high", "mode", "ask_destructive");
    public List<JObj> Models = new();
    public bool Ready = true;
    public string ProviderError = "";
    public string DefaultModel = "";
    public readonly List<JObj> DraftRefs = new();
    public string RunId = "";
    public bool Running;
    // 流式中的这一步
    public string LiveText = "", LiveReasoning = "", Notice = "", Retry = "", Sub = "";
    public bool LiveActive, Compacting;
    public readonly List<LiveTool> LiveTools = new();
    public readonly Dictionary<string, LiveTool> ToolStatus = new(StringComparer.Ordinal);
    public List<JObj> Interactions = new();
    public List<JObj> Todos = new();
    public double Context;
    public double Budget = 160000;
    /// <summary>本轮的检查点（撤销本轮修改）：id 与改动的页面数</summary>
    public (string Id, int Pages)? LastCheckpoint;
    public string Error = "";

    private CancellationTokenSource? streamCts;
    private System.Windows.Threading.DispatcherTimer? pollTimer;
    private long lastSeq;
    private bool polling;
    private bool disposed;
    private readonly IDisposable clientToolSub;
    private readonly IDisposable clientToolSub2;
    private readonly CountedResource counted = new("agent_store");

    public AgentStore(string ws)
    {
        Ws = ws;
        var store = Workspaces.Store(ws);
        // 智能体专用的界面工具（§7.6）：服务器经实时连接下发 client_tool，界面执行后回 client_tool_result（网页版 lib/clientTools.ts）
        clientToolSub = store.On("client_tool", OnClientTool);
        clientToolSub2 = store.On("agent.client_tool", OnClientTool);
        var saved = UiState.Section("agent").Str("conv:" + ws);
        CurrentId = saved;
    }

    public double ContextPct => Math.Min(100, Math.Round(Context / Math.Max(1, Budget) * 100));
    public JObj? CurrentModel => Models.FirstOrDefault(m => m.Str("id") == (Settings.Str("model").Length > 0 ? Settings.Str("model") : DefaultModel));

    private void Notify() => Ui.Coalesce(Changed, Changed.Notify, System.Windows.Threading.DispatcherPriority.Render);

    // ================= 引用 =================

    /// <summary>加一个引用（同一个对象、同一段文字不重复）；键名统一成服务端的 page_id / block_ids / view_id</summary>
    public void AddRef(JObj raw)
    {
        var r = NormalizeRef(raw);
        string Key(JObj x) => x.Str("kind") + ":" + x.Str("id") + ":" + Cut(x.Str("text"), 40);
        if (DraftRefs.Any(x => Key(x) == Key(r))) return;
        DraftRefs.Add(r);
        Notify();
    }

    public static JObj NormalizeRef(JObj raw)
    {
        var r = new JObj();
        r["kind"] = raw.Str("kind", "page");
        r["id"] = raw.Str("id");
        r.SetIf("title", raw.Str("title"));
        r.SetIf("icon", raw.Str("icon"));
        r.SetIf("page_id", raw.Str("page_id", raw.Str("pageId")));
        var blocks = raw.Arr("block_ids") ?? raw.Arr("blockIds");
        if (blocks is { Count: > 0 }) r["block_ids"] = Json.Clone(blocks);
        r.SetIf("text", raw.Str("text"));
        r.SetIf("view_id", raw.Str("view_id", raw.Str("viewId")));
        return r;
    }

    public void RemoveRef(int i)
    {
        if (i < 0 || i >= DraftRefs.Count) return;
        DraftRefs.RemoveAt(i);
        Notify();
    }

    private static string Cut(string s, int n) => s.Length > n ? s.Substring(0, n) : s;

    // ================= 模型、会话列表 =================

    public async Task LoadModels()
    {
        try
        {
            var r = await Api.Get(Ws, "/api/agent/models");
            Ready = r.Bool("ready", true);
            ProviderError = r.Str("error");
            Models = r.ArrOrEmpty("models").Objs().ToList();
            DefaultModel = r.Str("default");
        }
        catch (Exception e)
        {
            Ready = false;
            ProviderError = Errors.Text(e);
        }
        Notify();
    }

    public async Task LoadList()
    {
        try
        {
            Conversations = (await Api.Get(Ws, "/api/agent/conversations")).ArrOrEmpty("conversations").Objs().ToList();
            Notify();
        }
        catch (Exception e) { Log.Info("取智能体会话列表失败：" + e.Message); }
    }

    private void ResetLive()
    {
        LiveText = LiveReasoning = Notice = Retry = Sub = "";
        LiveActive = Compacting = false;
        LiveTools.Clear();
    }

    private void Remember()
    {
        UiState.Section("agent")["conv:" + Ws] = CurrentId;
        UiState.Changed();
    }

    public async Task Open(string id)
    {
        CloseStream();
        ResetLive();
        Interactions = new List<JObj>();
        Error = "";
        LastCheckpoint = null;
        ToolStatus.Clear();
        if (id.Length == 0)
        {
            CurrentId = "";
            Messages = new List<JObj>();
            Title = "";
            Todos = new List<JObj>();
            Context = 0;
            Running = false;
            RunId = "";
            Remember();
            Notify();
            return;
        }
        var r = await Api.Get(Ws, $"/api/agent/conversations/{id}");
        CurrentId = id;
        Remember();
        var conv = r.ObjOrEmpty("conversation");
        Messages = r.ArrOrEmpty("messages").Objs().ToList();
        Title = conv.Str("title");
        var st = conv["settings"] is string ss && Json.TryParse(ss, out var sv) && sv is JObj so ? so : conv.ObjOrEmpty("settings");
        Settings = Json.O("model", st.Str("model"), "effort", st.Str("effort", "high"), "mode", st.Str("mode", "ask_destructive"));
        Todos = r.ArrOrEmpty("todos").Objs().ToList();
        Context = r.Num("context");
        var last = r.ArrOrEmpty("checkpoints").Objs().Where(c => c.Num("reverted_at") <= 0).LastOrDefault();
        var active = r.Obj("active_run");
        if (last != null && active == null) LastCheckpoint = (last.Str("id"), CheckpointPages(last));
        if (active != null)
        {
            RunId = active.Str("id");
            Running = true;
            Interactions = active.ArrOrEmpty("pending").Objs().ToList();
            Connect(RunId, active.Long("resume_from"), false);
        }
        else
        {
            Running = false;
            RunId = "";
        }
        Notify();
    }

    private static int CheckpointPages(JObj ck)
    {
        var changes = ck["changes"] is string s && Json.TryParse(s, out var v) ? v as JObj : ck.Obj("changes");
        return changes?.Obj("pages")?.Count ?? 0;
    }

    public async Task RefreshMessages()
    {
        if (CurrentId.Length == 0) return;
        try
        {
            var r = await Api.Get(Ws, $"/api/agent/conversations/{CurrentId}");
            Messages = r.ArrOrEmpty("messages").Objs().ToList();
            Title = r.ObjOrEmpty("conversation").Str("title");
            Notify();
        }
        catch (Exception e) { Log.Info("刷新智能体消息失败：" + e.Message); }
    }

    public void NewConversation()
    {
        CloseStream();
        CurrentId = "";
        Messages = new List<JObj>();
        Title = "";
        Todos = new List<JObj>();
        Context = 0;
        LastCheckpoint = null;
        Running = false;
        RunId = "";
        Interactions = new List<JObj>();
        Error = "";
        ToolStatus.Clear();
        ResetLive();
        Remember();
        Notify();
    }

    // ================= 发送与事件流 =================

    /// <summary>发送：没有会话先建；images 是已经上传的附件 id</summary>
    public async Task Send(string text, string currentPage, List<string> images)
    {
        Error = "";
        if (CurrentId.Length == 0)
        {
            var c = await Api.Post(Ws, "/api/agent/conversations", Json.O("settings", Settings.Clone()));
            CurrentId = c.ObjOrEmpty("conversation").Str("id");
            Remember();
        }
        var refs = new JArr(DraftRefs.Select(x => (object?)x.Clone()));
        DraftRefs.Clear();
        var r = await Api.Post(Ws, $"/api/agent/conversations/{CurrentId}/messages", Json.O(
            "text", text, "refs", refs, "images", new JArr(images.Select(id => (object?)Json.O("file_id", id))),
            "model", Settings.Str("model"), "effort", Settings.Str("effort"), "mode", Settings.Str("mode"), "current_page", currentPage));
        var runId = r.Str("run_id");
        if (!Running || runId != RunId)
        {
            if (r.Obj("message") is { } m) Messages.Add(m);
            RunId = runId;
            Running = true;
            LastCheckpoint = null;
            ResetLive();
            Connect(runId, 0, true);
        }
        Notify();
        _ = LoadList();
    }

    private void CloseStream()
    {
        streamCts?.Cancel();
        streamCts?.Dispose();
        streamCts = null;
        StopPolling();
    }

    private void Connect(string runId, long after, bool skipUserEcho)
    {
        CloseStream();
        lastSeq = after;
        var cts = new CancellationTokenSource();
        streamCts = cts;
        Ui.Run(() => StreamLoop(runId, skipUserEcho, cts.Token));
    }

    /// <summary>
    /// 订阅运行事件：agent.watch {ws, run_id, after}（核心读 SSE /api/agent/runs/{id}/events，从 after 之后补发再实时推），
    /// 事件经 ws.event 的 run_event 到达，流结束时核心推 type = watch_end。运行还没结束就断了时按最后的序号重新订阅，
    /// 连续失败几次或核心没有这个方法时改每秒轮询会话。
    /// </summary>
    private async Task StreamLoop(string runId, bool skipUserEcho, CancellationToken ct)
    {
        var failures = 0;
        var store = Workspaces.Store(Ws);
        while (!ct.IsCancellationRequested && Running && RunId == runId && !disposed)
        {
            var ended = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            var sub = store.On("run_event", d =>
            {
                if (d.Str("run_id") != runId || ct.IsCancellationRequested) return;
                if (d.Str("type") == "watch_end")
                {
                    ended.TrySetResult(true);
                    return;
                }
                OnStreamEvent(d, skipUserEcho);
            });
            var reg = ct.Register(() => ended.TrySetCanceled());
            try
            {
                await Core.Call("agent.watch", Json.O("ws", Ws, "run_id", runId, "after", lastSeq), ct);
                failures = 0;
                await ended.Task;
                if (!Running || ct.IsCancellationRequested) return;
                // 流正常结束但没收到 run_done：稍后从最后的序号续上
                await Task.Delay(800, ct);
            }
            catch (OperationCanceledException)
            {
                Core.Fire("agent.unwatch", Json.O("ws", Ws, "run_id", runId));
                return;
            }
            catch (CoreError e) when (e.IsCanceled)
            {
                Core.Fire("agent.unwatch", Json.O("ws", Ws, "run_id", runId));
                return;
            }
            catch (CoreError e) when (e.Code is "not_implemented" or "unsupported" or "core_not_ready" && failures == 0)
            {
                // 核心没有事件订阅：每秒轮询会话
                Log.Info("智能体事件订阅不可用（" + e.Code + "），改为轮询");
                StartPolling();
                return;
            }
            catch (CoreError e) when (e.Status == 404 || e.Code == "not_found")
            {
                // 运行已经结束（服务器只保留进行中的运行）
                FinishFromServer();
                return;
            }
            catch (Exception e)
            {
                failures++;
                Log.Info("智能体事件订阅断开：" + e.Message);
                if (failures > 5)
                {
                    StartPolling();
                    return;
                }
                try { await Task.Delay(Math.Min(8000, 1000 * failures), ct); }
                catch (OperationCanceledException) { return; }
            }
            finally
            {
                reg.Dispose();
                sub.Dispose();
            }
        }
    }

    private void OnStreamEvent(JObj ev, bool skipUserEcho)
    {
        var seq = ev.Long("seq");
        if (seq > 0 && seq <= lastSeq) return;
        if (seq > 0) lastSeq = seq;
        Handle(ev.Str("type"), ev.Obj("data") ?? new JObj(), ev["data"], skipUserEcho);
    }

    private void Handle(string type, JObj d, object? raw, bool skipUserEcho)
    {
        switch (type)
        {
            case "user_message":
                var mid = d.Str("id");
                if (!Messages.Any(m => m.Str("id") == mid) && !(skipUserEcho && Messages.LastOrDefault()?.Str("id") == mid)) Messages.Add(d);
                break;
            case "assistant_start":
                LiveActive = true;
                LiveText = LiveReasoning = Retry = "";
                LiveTools.Clear();
                break;
            case "text": LiveText += d.Str("text"); break;
            case "reasoning": LiveReasoning += d.Str("text"); break;
            case "step_reset":
                LiveText = LiveReasoning = "";
                LiveTools.Clear();
                break;
            case "retry":
                Retry = L.T("win.agent.retry", "error", d.Str("error"), "wait", Math.Round(d.Num("wait")), "n", d.Int("attempt"));
                break;
            case "tool_start":
                LiveTools.Add(new LiveTool { CallId = d.Str("call_id"), Name = d.Str("name"), Title = d.Str("title"), Status = "preparing" });
                break;
            case "tool_call":
            {
                var id = d.Str("call_id");
                var t = LiveTools.FirstOrDefault(x => x.CallId == id);
                if (t != null)
                {
                    t.Args = d["args"];
                    t.Status = "running";
                }
                else LiveTools.Add(new LiveTool { CallId = id, Name = d.Str("name"), Title = d.Str("title"), Args = d["args"], Status = "running" });
                ToolStatus[id] = new LiveTool { CallId = id, Name = d.Str("name"), Title = d.Str("title"), Args = d["args"], Status = "running" };
                break;
            }
            case "tool_result":
            {
                var id = d.Str("call_id");
                if (!ToolStatus.TryGetValue(id, out var st)) ToolStatus[id] = st = new LiveTool { CallId = id, Name = d.Str("name") };
                st.Status = d.Str("status", "done");
                st.Text = d.Str("text");
                st.Data = d.Obj("data");
                st.Duration = d.Num("duration");
                break;
            }
            case "message_saved":
                var role = d.Str("role");
                Ui.Run(async () =>
                {
                    await RefreshMessages();
                    if (role == "assistant")
                    {
                        LiveActive = false;
                        LiveText = LiveReasoning = "";
                        LiveTools.Clear();
                        Notify();
                    }
                });
                break;
            case "approval":
            case "question":
                if (!Interactions.Any(x => x.Str("id") == d.Str("id")))
                {
                    var it = d.Clone();
                    it["kind"] = type;
                    Interactions.Add(it);
                }
                break;
            case "interaction_done":
                Interactions = Interactions.Where(x => x.Str("id") != d.Str("id")).ToList();
                break;
            case "todos":
                Todos = (raw as JArr ?? d.Arr("todos") ?? new JArr()).Objs().ToList();
                break;
            case "usage":
                Context = d.Num("context");
                if (d.Num("budget") > 0) Budget = d.Num("budget");
                break;
            case "notice": Notice = d.Str("text"); break;
            case "compaction_start": Compacting = true; break;
            case "compaction_done": Compacting = false; break;
            case "sub_start": Sub = d.Str("task"); break;
            case "sub_progress": Sub = d.Str("task") + " · " + d.Str("title", d.Str("tool")); break;
            case "sub_done": Sub = ""; break;
            case "run_done":
                Running = false;
                Interactions = new List<JObj>();
                LiveActive = false;
                if (d.Str("status") == "error") Error = d.Str("error", L.T("win.agent.runFailed"));
                if (d.Str("checkpoint_id").Length > 0) LastCheckpoint = (d.Str("checkpoint_id"), d.Int("changed_pages"));
                CloseStream();
                Ui.Run(async () =>
                {
                    await RefreshMessages();
                    ResetLive();
                    Notify();
                });
                _ = LoadList();
                break;
        }
        Notify();
    }

    // ================= 轮询（核心没有流式接口时） =================

    private void StartPolling()
    {
        if (polling || disposed) return;
        polling = true;
        pollTimer = Ui.Every(1000, () => Ui.Run(Poll));
        ResourceCounter.Add("timer");
    }

    private void StopPolling()
    {
        if (pollTimer == null) return;
        pollTimer.Stop();
        pollTimer = null;
        polling = false;
        ResourceCounter.Remove("timer");
    }

    private bool pollBusy;

    private async Task Poll()
    {
        if (pollBusy || CurrentId.Length == 0 || disposed) return;
        pollBusy = true;
        try
        {
            var r = await Api.Get(Ws, $"/api/agent/conversations/{CurrentId}");
            Messages = r.ArrOrEmpty("messages").Objs().ToList();
            Todos = r.ArrOrEmpty("todos").Objs().ToList();
            Context = r.Num("context");
            if (r.Obj("active_run") is { } active)
            {
                Interactions = active.ArrOrEmpty("pending").Objs().ToList();
                LiveActive = false;
            }
            else
            {
                Running = false;
                Interactions = new List<JObj>();
                var last = r.ArrOrEmpty("checkpoints").Objs().Where(c => c.Num("reverted_at") <= 0).LastOrDefault();
                if (last != null) LastCheckpoint = (last.Str("id"), CheckpointPages(last));
                StopPolling();
                ResetLive();
                _ = LoadList();
            }
            Notify();
        }
        catch (Exception e) { Log.Info("轮询智能体会话失败：" + e.Message); }
        finally { pollBusy = false; }
    }

    private void FinishFromServer()
    {
        Running = false;
        Interactions = new List<JObj>();
        ResetLive();
        Ui.Run(async () =>
        {
            if (CurrentId.Length > 0) await Open(CurrentId);
        });
    }

    // ================= 操作 =================

    public async Task Stop()
    {
        if (RunId.Length > 0) await Api.Post(Ws, $"/api/agent/runs/{RunId}/stop");
    }

    public async Task Respond(string id, JObj body)
    {
        body["id"] = id;
        await Api.Post(Ws, $"/api/agent/runs/{RunId}/respond", body);
        Interactions = Interactions.Where(x => x.Str("id") != id).ToList();
        Notify();
    }

    /// <summary>撤销本轮修改，返回恢复的页面数</summary>
    public async Task<int> Revert()
    {
        if (LastCheckpoint is not { } ck) return 0;
        var r = await Api.Post(Ws, $"/api/agent/checkpoints/{ck.Id}/revert");
        LastCheckpoint = null;
        Notify();
        return r.Int("pages");
    }

    public async Task SaveSettings()
    {
        Notify();
        if (CurrentId.Length > 0) await Api.Patch(Ws, $"/api/agent/conversations/{CurrentId}", Json.O("settings", Settings.Clone()));
    }

    public async Task Rename(string id, string title)
    {
        await Api.Patch(Ws, $"/api/agent/conversations/{id}", Json.O("title", title));
        if (id == CurrentId) Title = title;
        await LoadList();
    }

    public async Task Remove(string id)
    {
        await Api.Delete(Ws, $"/api/agent/conversations/{id}");
        if (id == CurrentId) NewConversation();
        await LoadList();
    }

    /// <summary>上传本机图片作为消息里的图片（api.upload，§4.2），返回 (附件 id, 名字)</summary>
    public async Task<(string Id, string Name)> UploadImage(string localPath)
    {
        var r = await Core.Obj("api.upload", Json.O("ws", Ws, "local_path", localPath, "name", Path.GetFileName(localPath)));
        var f = r.Obj("file") ?? r;
        return (f.Str("id"), f.Str("name", Path.GetFileName(localPath)));
    }

    // ================= 界面工具 =================

    private void OnClientTool(JObj d)
    {
        var callId = d.Str("call_id");
        var tool = d.Str("tool");
        var args = d.ObjOrEmpty("args");
        if (tool != "ui_open") return; // render_check 由核心直接用公共引擎检查（§7.6）
        var result = Json.O("ok", true);
        try
        {
            var page = args.Str("page_id");
            var main = MainWindow.Instance;
            if (page.Length == 0 || main == null) result = Json.O("ok", false, "error", "no page");
            else
            {
                main.Workbench.OpenPage(Ws, page, false, args.Str("block_id"));
                var block = args.Str("block_id");
                if (block.Length > 0) Ui.After(600, () => main.Workbench.ActivePage?.RevealBlock(block));
            }
        }
        catch (Exception e) { result = Json.O("ok", false, "error", e.Message); }
        Workspaces.Store(Ws).Send("client_tool_result", Json.O("call_id", callId, "result", result));
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        CloseStream();
        clientToolSub.Dispose();
        clientToolSub2.Dispose();
        counted.Dispose();
    }
}
