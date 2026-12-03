using System.IO;
using System.Windows;
using System.Windows.Media;

namespace LemonNote;

/// <summary>
/// 公共核心的生命周期与调用入口（docs/desktop.md §3、§4，做法照 Lemi）：
/// 启动 lemon-note-core.exe desktop --rpc stdio → core.hello 握手 → 取文案、图标、颜色表；崩溃时状态变为 Exited，界面提供「重新启动」；
/// 退出时 core.shutdown，再关标准输入，等不到就结束进程（作业对象兜底）。
/// </summary>
internal static class Core
{
    public enum Phase { Stopped, Starting, Ready, Exited, Failed }

    public static Phase State = Phase.Stopped;
    public static string? Problem;
    public static readonly Observable StateChanged = new();

    private static CoreProcess? proc;
    private static RpcClient? rpc;
    private static int generation;

    public static JObj Hello = new();
    public static string Version => Hello.Str("version");
    public static string DataDir => Hello.Str("data_dir");
    /// <summary>--data 指定的数据目录（自测用临时目录）</summary>
    public static string? DataOverride;
    /// <summary>核心第几次启动（重启后各页面据此重开）</summary>
    public static int Generation => generation;

    /// <summary>核心在 hello 里声明的可选能力（例如 edit.text、api.stream），界面据此决定走不走对应的路</summary>
    public static bool Has(string feature) => Hello.ArrOrEmpty("features").Strs().Contains(feature);

    private static readonly Dictionary<string, List<Action<JObj>>> Handlers = new(StringComparer.Ordinal);

    /// <summary>订阅核心事件（界面线程上调用）；返回值 Dispose 取消订阅（窗口、视图释放时必须 Dispose，§14.8）</summary>
    public static IDisposable On(string ev, Action<JObj> handler)
    {
        if (!Handlers.TryGetValue(ev, out var list)) Handlers[ev] = list = new List<Action<JObj>>();
        list.Add(handler);
        ResourceCounter.Add("event");
        return new Unsub(() =>
        {
            if (list.Remove(handler)) ResourceCounter.Remove("event");
        });
    }

    private sealed class Unsub : IDisposable
    {
        private Action? a;
        public Unsub(Action a) { this.a = a; }
        public void Dispose() { a?.Invoke(); a = null; }
    }

    /// <summary>当前事件订阅数（资源计数用）</summary>
    public static int HandlerCount => Handlers.Values.Sum(l => l.Count);

    private static void Dispatch(string ev, JObj p)
    {
        if (!Handlers.TryGetValue(ev, out var list)) return;
        foreach (var h in list.ToArray())
        {
            try { h(p); }
            catch (Exception e) { Log.Error($"事件 {ev} 处理出错：{e}"); }
        }
    }

    /// <summary>核心路径：环境变量 LEMON_NOTE_CORE，否则界面程序同目录的 lemon-note-core.exe（§3.2）</summary>
    public static string ExePath()
    {
        var env = Environment.GetEnvironmentVariable("LEMON_NOTE_CORE");
        if (!string.IsNullOrEmpty(env)) return env!;
        return IOPath.Combine(AppDomain.CurrentDomain.BaseDirectory, "lemon-note-core.exe");
    }

    public static string ProcessOutput => proc?.StderrText() ?? "";

    /// <summary>启动并握手。失败时 State = Failed、Problem 为原因（不抛异常）。</summary>
    public static async Task<bool> StartAsync(string lang, bool dark)
    {
        State = Phase.Starting;
        Problem = null;
        StateChanged.Notify();
        var exe = ExePath();
        if (!File.Exists(exe))
        {
            Fail(L.T("win.boot.notFound", "path", exe));
            return false;
        }
        try
        {
            var args = new List<string> { "desktop", "--rpc", "stdio", "--lang", lang };
            if (!string.IsNullOrEmpty(DataOverride)) { args.Add("--data"); args.Add(DataOverride!); }
            var p = new CoreProcess(exe, args);
            var r = new RpcClient(p, Ui.Dispatcher);
            var gen = Interlocked.Increment(ref generation);
            r.Event += Dispatch;
            p.Exited += code => Ui.Post(() => OnExited(gen, code));
            proc = p;
            rpc = r;
            Log.Info($"核心已启动（pid {p.Pid}）：{exe}");
            var helloParams = Json.O(
                "ui", "windows",
                "ui_version", AppInfo.Version,
                "os_version", AppInfo.OsVersion,
                "lang", lang,
                "theme", dark ? "dark" : "light",
                "metrics", Metrics());
            if (Updates.InstallKind() is { } kind) helloParams["install_kind"] = kind;
            var hello = await WithTimeout(r.Call("core.hello", helloParams), 60000, "core.hello");
            Hello = hello as JObj ?? new JObj();
            var proto = Hello.Int("protocol", 1);
            if (proto != 1) Log.Info("核心协议版本 " + proto + "，界面按 1 处理");
            await LoadResources(Hello.Str("lang", lang), dark);
            State = Phase.Ready;
            StateChanged.Notify();
            return true;
        }
        catch (Exception e)
        {
            var detail = "";
            try
            {
                var logs = await WithTimeout(rpc?.Call("core.logs", Json.O("tail", 40)) ?? Task.FromResult<object?>(null), 3000, "core.logs") as JObj;
                detail = string.Join("\n", (logs?.ArrOrEmpty("lines") ?? new JArr()).Objs().Select(l => l.Str("text")));
            }
            catch { }
            if (detail.Length == 0) detail = proc?.StderrText(12) ?? "";
            Fail(e.Message + (string.IsNullOrWhiteSpace(detail) ? "" : "\n\n" + detail));
            try { proc?.Dispose(); }
            catch { }
            return false;
        }
    }

    /// <summary>文案、图标、颜色表（握手后与切换语言、主题、强调色时）</summary>
    public static async Task LoadResources(string lang, bool dark)
    {
        var ts = Call("core.strings", Json.O("lang", lang));
        var ti = Call("core.icons", new JObj());
        var tp = Call("core.palette", Json.O("theme", dark ? "dark" : "light", "accent", Theme.AccentName));
        try
        {
            var s = await ts as JObj;
            L.Load(s?.Str("lang", lang) ?? lang, s?.Obj("strings") ?? new JObj());
        }
        catch (Exception e) { Log.Error("取文案失败：" + e.Message); }
        try { IconSet.Load(await ti as JObj ?? new JObj()); }
        catch (Exception e) { Log.Error("取图标失败：" + e.Message); }
        try { Theme.Apply(await tp as JObj, dark); }
        catch (Exception e)
        {
            Log.Error("取颜色表失败：" + e.Message);
            Theme.Apply(null, dark);
        }
    }

    public static async Task ReloadPalette(bool dark)
    {
        try
        {
            await Call("core.set_theme", Json.O("theme", dark ? "dark" : "light", "metrics", Metrics()));
        }
        catch (Exception e) { Log.Error("通知核心切换主题失败：" + e.Message); }
        try { Theme.Apply(await Call("core.palette", Json.O("theme", dark ? "dark" : "light", "accent", Theme.AccentName)) as JObj, dark); }
        catch (Exception e)
        {
            Log.Error("取颜色表失败：" + e.Message);
            Theme.Apply(null, dark);
        }
    }

    private static void Fail(string why)
    {
        Problem = why;
        State = Phase.Failed;
        Log.Error("核心启动失败：" + why);
        StateChanged.Notify();
    }

    private static void OnExited(int gen, int code)
    {
        if (gen != generation || State is Phase.Stopped or Phase.Failed) return;
        State = Phase.Exited;
        Problem = $"exit {code}" + (proc?.StderrText(20) is { Length: > 0 } t ? "\n\n" + t : "");
        Log.Error("核心已退出：" + Problem);
        StateChanged.Notify();
    }

    private static async Task<object?> WithTimeout(Task<object?> t, int ms, string what)
    {
        var done = await Task.WhenAny(t, Task.Delay(ms));
        if (done != t) throw new TimeoutException(what + " 超时");
        return await t;
    }

    /// <summary>这个构建的核心还没实现的方法（回过 not_implemented 的），自测报告与诊断用</summary>
    public static readonly HashSet<string> NotImplemented = new(StringComparer.Ordinal);

    /// <summary>调用核心方法</summary>
    public static async Task<object?> Call(string method, object? p = null, CancellationToken ct = default)
    {
        var r = rpc;
        if (r == null || State is Phase.Exited or Phase.Failed or Phase.Stopped && method != "core.shutdown")
            throw new CoreError("core_not_ready", L.T("win.core.exited"));
        try { return await r.Call(method, p, ct); }
        catch (CoreError e) when (e.Code == "not_implemented" || e.Code == "bad_request" && e.Message.Contains("unknown method"))
        {
            lock (NotImplemented) NotImplemented.Add(method);
            throw;
        }
    }

    public static async Task<JObj> Obj(string method, object? p = null, CancellationToken ct = default)
        => await Call(method, p, ct) as JObj ?? new JObj();

    /// <summary>不关心结果的调用（错误只记日志）</summary>
    public static void Fire(string method, object? p = null)
    {
        _ = Call(method, p).ContinueWith(t =>
        {
            if (t.Exception?.InnerException is CoreError ce && ce.Code is "not_implemented" or "canceled") return;
            if (t.Exception != null) Log.Info($"{method} 失败：{t.Exception.InnerException?.Message}");
        }, TaskScheduler.Default);
    }

    /// <summary>退出：core.shutdown → 关标准输入 → 等最多 8 秒（核心要刷外箱与投影，§5.2）→ 结束进程</summary>
    public static async Task ShutdownAsync()
    {
        var p = proc;
        if (p == null) return;
        State = Phase.Stopped;
        try { await Task.WhenAny(rpc?.Call("core.shutdown", new JObj()) ?? Task.FromResult<object?>(null), Task.Delay(6000)); }
        catch { }
        p.CloseInput();
        await Task.Run(() =>
        {
            if (!p.WaitForExit(8000)) p.Kill();
        });
        p.Dispose();
        proc = null;
        rpc = null;
    }

    /// <summary>同步退出（窗口已关、消息循环即将结束时用）</summary>
    public static void ShutdownBlocking()
    {
        var p = proc;
        if (p == null) return;
        State = Phase.Stopped;
        try { rpc?.Call("core.shutdown", new JObj()).Wait(6000); }
        catch { }
        p.CloseInput();
        if (!p.WaitForExit(8000)) p.Kill();
        p.Dispose();
        proc = null;
        rpc = null;
    }

    /// <summary>崩溃后重新启动（重新握手、重新取资源）</summary>
    public static async Task<bool> RestartAsync(string lang, bool dark)
    {
        try { proc?.Dispose(); }
        catch { }
        proc = null;
        rpc = null;
        return await StartAsync(lang, dark);
    }

    // ---------- 字体度量（hello.metrics）：核心排版图表、Mermaid、公式里的中文、思维导图时用 ----------

    public static JObj Metrics()
    {
        var size = 14.0;
        var m = Json.O("font", "Segoe UI", "size", size);
        try
        {
            var tf = new Typeface(Theme.UiFont, FontStyles.Normal, FontWeights.Normal, FontStretches.Normal);
            if (tf.TryGetGlyphTypeface(out var gt))
            {
                m["line_height"] = Math.Round(Theme.UiFont.LineSpacing * size, 2);
                m["ascent"] = Math.Round(gt.Baseline * size, 2);
                m["descent"] = Math.Round((gt.Height - gt.Baseline) * size, 2);
                var ascii = new JArr();
                double sum = 0;
                for (var c = 32; c <= 126; c++)
                {
                    var w = gt.CharacterToGlyphMap.TryGetValue(c, out var gi) ? gt.AdvanceWidths[gi] * size : size * 0.55;
                    sum += w;
                    ascii.Add(Math.Round(w, 3));
                }
                m["ascii"] = ascii;
                m["default"] = Math.Round(sum / 95, 3);
            }
            m["cjk"] = Math.Round(MeasureText("中", Theme.UiFont, size), 3);
            var mono = new Typeface(Theme.MonoFont, FontStyles.Normal, FontWeights.Normal, FontStretches.Normal);
            var monoName = mono.TryGetGlyphTypeface(out var mgt) ? mgt.FamilyNames.Values.FirstOrDefault() ?? "Consolas" : "Consolas";
            m["mono"] = Json.O("font", monoName, "char", Math.Round(MeasureText("0", Theme.MonoFont, size), 3));
        }
        catch (Exception e) { Log.Error("测量字体失败：" + e.Message); }
        return m;
    }

    private static double MeasureText(string s, FontFamily family, double size)
    {
        var ft = new FormattedText(s, System.Globalization.CultureInfo.InvariantCulture, FlowDirection.LeftToRight,
            new Typeface(family, FontStyles.Normal, FontWeights.Normal, FontStretches.Normal), size, Brushes.Black, 1.0);
        return ft.WidthIncludingTrailingWhitespace;
    }
}

/// <summary>
/// 工作区的 REST 接口（§4.2 api、§4.3 路由）：路径就是网页版用的那一套（/api/…），核心按工作区路由到本地引擎或服务器。
/// 返回响应体；HTTP 状态 ≥ 400 时按服务端错误体 {error:{code,message,extra}} 抛 CoreError（核心直接回 e 时同样是 CoreError）。
/// </summary>
internal static class Api
{
    public static async Task<object?> Raw(string ws, string method, string path, object? body = null, JObj? query = null, string via = "auto", CancellationToken ct = default)
    {
        var p = Json.O("ws", ws, "method", method, "path", path);
        if (query != null && query.Count > 0) p["query"] = query;
        if (body != null) p["body"] = body;
        if (via != "auto") p["via"] = via;
        var r = await Core.Call("api", p, ct) as JObj;
        if (r == null) return null;
        var status = r.Int("status", 200);
        var b = r["body"];
        if (status >= 400)
        {
            var err = (b as JObj)?.Obj("error");
            throw new CoreError(err?.Str("code") is { Length: > 0 } c ? c : "http_" + status, err?.Str("message") is { Length: > 0 } m ? m : $"HTTP {status}", status, err?.Obj("extra"));
        }
        return b;
    }

    public static async Task<JObj> Call(string ws, string method, string path, object? body = null, JObj? query = null, CancellationToken ct = default)
    {
        var v = await Raw(ws, method, path, body, query, "auto", ct);
        return v as JObj ?? new JObj { ["$value"] = v };
    }

    public static Task<JObj> Get(string ws, string path, JObj? query = null, CancellationToken ct = default) => Call(ws, "GET", path, null, query, ct);
    public static Task<JObj> Post(string ws, string path, object? body = null, CancellationToken ct = default) => Call(ws, "POST", path, body ?? new JObj(), null, ct);
    public static Task<JObj> Put(string ws, string path, object? body = null, CancellationToken ct = default) => Call(ws, "PUT", path, body ?? new JObj(), null, ct);
    public static Task<JObj> Patch(string ws, string path, object? body = null, CancellationToken ct = default) => Call(ws, "PATCH", path, body ?? new JObj(), null, ct);
    public static Task<JObj> Delete(string ws, string path, object? body = null, CancellationToken ct = default) => Call(ws, "DELETE", path, body, null, ct);

    /// <summary>不等结果（访问记录等）</summary>
    public static void Fire(string ws, string method, string path, object? body = null)
    {
        _ = Raw(ws, method, path, body).ContinueWith(t => { if (t.Exception != null) Log.Info($"{method} {path} 失败：{t.Exception.InnerException?.Message}"); }, TaskScheduler.Default);
    }

    /// <summary>
    /// 流式接口（智能体运行事件的 SSE，网页版用 EventSource 读 /api/agent/runs/{id}/events）。
    /// 契约 §4.2 没有写流式接口，界面约定：api.stream {ws, path, stream, last_event_id?} 是一个长请求，
    /// 期间核心推事件 api.stream {stream, id, event, data}，流结束时请求返回（{} 或错误）；取消用 cancel。见 §14.9。
    /// </summary>
    public static async Task Stream(string ws, string path, string lastEventId, Action<string, string, string> onEvent, CancellationToken ct)
    {
        var stream = "s" + Interlocked.Increment(ref streamSeq);
        using var sub = Core.On("api.stream", p =>
        {
            if (p.Str("stream") != stream) return;
            onEvent(p.Str("id"), p.Str("event", "message"), p["data"] is string s ? s : Json.Stringify(p["data"]));
        });
        var args = Json.O("ws", ws, "path", path, "stream", stream);
        if (lastEventId.Length > 0) args["last_event_id"] = lastEventId;
        await Core.Call("api.stream", args, ct);
    }

    private static long streamSeq;
}

/// <summary>文件操作的进度（file.progress / update.download 用 op 标识，同 Lemi）</summary>
internal static class FileOps
{
    private static long seq;

    public static string NewOp() => "op" + Interlocked.Increment(ref seq) + "-" + Environment.TickCount;

    public static IDisposable Progress(string op, Action<double, double> onProgress) => Core.On("file.progress", p =>
    {
        if (p.Str("op") != op) return;
        onProgress(p.Num("done"), p.Num("total"));
    });
}
