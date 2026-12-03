namespace LemonNote;

/// <summary>
/// 工作区（docs/desktop.md §5）：一个本地仓库或一个服务器账号。列表来自 core.hello / ws.list，状态由 ws.state、sync.state 事件更新。
/// </summary>
internal sealed class Workspace
{
    public string Id = "";
    public string Kind = "vault";
    public string Name = "";
    public string Path = "";
    public string Url = "";
    public string Icon = "";
    public string CacheMode = "";
    public string Folder = "";
    public string State = "closed";
    public string Error = "";
    public JObj Sync = new();
    public JObj Raw = new();
    /// <summary>服务器连接状态（§4.2 server.state / ws.list 的 server 字段）：{state: connected|connecting|offline|auth_required, stage, user, username, error, seq}</summary>
    public JObj Server = new();
    public long ServerSeq = -1;
    public string ServerState => Server.Str("state");
    /// <summary>服务器要求重新登录（令牌失效或还没登录）</summary>
    public bool AuthRequired => IsServer && ServerState == "auth_required";

    public bool IsVault => Kind == "vault";
    public bool IsServer => Kind == "server";
    /// <summary>本地仓库托管到了服务器（§8.4，vault.json.settings.remote 不为空）</summary>
    public bool Hosted => Raw.Obj("remote") != null || Raw.Str("hosted_from").Length > 0 || Raw.Str("server_ws").Length > 0;
    public bool Ready => State == "ready";
    public string SyncState => Sync.Str("state");
    public int Pending => Sync.Int("pending");

    public static Workspace From(JObj o)
    {
        var w = new Workspace();
        w.Update(o);
        return w;
    }

    public void Update(JObj o)
    {
        Raw = o;
        Id = o.Str("id", Id);
        Kind = o.Str("kind", Kind);
        Name = o.Str("name", Name);
        Path = o.Str("path", Path);
        Url = o.Str("url", Url);
        Icon = o.Str("icon", Icon);
        CacheMode = o.Str("cache_mode", CacheMode);
        Folder = o.Str("folder", Folder);
        if (o.Has("state")) State = o.Str("state");
        if (o.Obj("sync") is { } s) Sync = s;
        if (o.Obj("server") is { } sv) ApplyServer(sv);
    }

    /// <summary>更新服务器连接状态；seq 不大于已收到的丢弃（§4.2）。返回是否采用</summary>
    public bool ApplyServer(JObj sv)
    {
        var seq = sv.Has("seq") ? sv.Long("seq") : ServerSeq;
        if (sv.Has("seq") && seq <= ServerSeq) return false;
        ServerSeq = seq;
        Server = sv;
        return true;
    }

    /// <summary>显示名：没有名字时用文件夹名或服务器主机名</summary>
    public string DisplayName
    {
        get
        {
            if (Name.Length > 0) return Name;
            if (IsVault && Path.Length > 0) return IOPath.GetFileName(Path.TrimEnd('\\', '/'));
            try { return new Uri(Url).Host; }
            catch { return Url; }
        }
    }
}

internal static class Workspaces
{
    public static readonly List<Workspace> Items = new();
    public static string ActiveId = "";
    public static readonly Observable Changed = new();
    /// <summary>当前工作区换了（侧栏、标签全部跟着换）</summary>
    public static readonly Observable ActiveChanged = new();
    private static readonly Dictionary<string, WsStore> Stores = new(StringComparer.Ordinal);

    public static Workspace? Active => Get(ActiveId);
    public static Workspace? Get(string id) => Items.FirstOrDefault(w => w.Id == id);

    /// <summary>工作区的会话状态（页面树、空间、用户）；切走 5 分钟后核心关引擎，界面这里也释放（§5.2、§14.8）</summary>
    public static WsStore Store(string id)
    {
        if (!Stores.TryGetValue(id, out var s)) Stores[id] = s = new WsStore(id);
        return s;
    }

    public static WsStore? ActiveStore => ActiveId.Length > 0 ? Store(ActiveId) : null;

    public static void ReleaseStore(string id)
    {
        if (!Stores.TryGetValue(id, out var s)) return;
        s.Dispose();
        Stores.Remove(id);
    }

    public static void Load(JArr list, string active)
    {
        var seen = new HashSet<string>();
        foreach (var o in list.Objs())
        {
            var id = o.Str("id");
            seen.Add(id);
            if (Get(id) is { } w) w.Update(o);
            else Items.Add(Workspace.From(o));
        }
        Items.RemoveAll(w => !seen.Contains(w.Id));
        foreach (var gone in Stores.Keys.Where(k => !seen.Contains(k)).ToList()) ReleaseStore(gone);
        var prev = ActiveId;
        if (active.Length > 0 && seen.Contains(active)) ActiveId = active;
        else if (!seen.Contains(ActiveId)) ActiveId = Items.FirstOrDefault()?.Id ?? "";
        Changed.Notify();
        if (prev != ActiveId) ActiveChanged.Notify();
    }

    public static async Task Refresh()
    {
        var r = await Core.Obj("ws.list", new JObj());
        Load(r.ArrOrEmpty("workspaces"), r.Str("active", ActiveId));
    }

    /// <summary>切换当前工作区（核心启动它的引擎；界面先切，状态由 ws.state 事件更新）</summary>
    public static async Task Activate(string id)
    {
        if (id == ActiveId && Active?.Ready == true) return;
        var prev = ActiveId;
        ActiveId = id;
        ActiveChanged.Notify();
        Changed.Notify();
        try { await Core.Call("ws.activate", Json.O("ws", id)); }
        catch (Exception e)
        {
            Toast.Error(e);
            if (Get(prev) != null && prev != id)
            {
                ActiveId = prev;
                ActiveChanged.Notify();
            }
        }
        // 切走的工作区：界面先释放它的页面树等缓存（核心 5 分钟后关引擎，§5.2）
        if (prev.Length > 0 && prev != id) Ui.After(5 * 60 * 1000, () => { if (ActiveId != prev) ReleaseStore(prev); });
    }

    public static void OnState(JObj p)
    {
        var w = Get(p.Str("ws"));
        if (w == null)
        {
            Ui.Run(Refresh);
            return;
        }
        var was = w.State;
        w.State = p.Str("state", w.State);
        w.Error = p.Str("error");
        Changed.Notify();
        if (w.State == "ready" && was != "ready" && Stores.TryGetValue(w.Id, out var s)) Ui.Run(s.Reload);
    }

    /// <summary>server.state {ws, seq, state, stage, user, username, error}：只记在 Server 上，不动引擎状态 State</summary>
    public static void OnServerState(JObj p)
    {
        var w = Get(p.Str("ws"));
        if (w == null)
        {
            Ui.Run(Refresh);
            return;
        }
        var was = w.ServerState;
        if (!w.ApplyServer(p)) return;
        Changed.Notify();
        if (!Stores.TryGetValue(w.Id, out var s)) return;
        // 重新连上（尤其是从需要登录变成已连接）时重新取账号与页面树；变成需要登录时清掉账号，界面显示登录入口
        if (w.ServerState == "connected" && was != "connected" && (was == "auth_required" || !s.LoggedIn)) Ui.Run(s.Reload);
        else if (w.ServerState == "auth_required" && was != "auth_required") s.OnAuthRequired();
    }

    public static void OnSync(JObj p)
    {
        var w = Get(p.Str("ws"));
        if (w == null) return;
        w.Sync = p;
        Changed.Notify();
    }

    /// <summary>引擎实时消息（ws.event，内容同网页版 WebSocket 消息，§4.2）</summary>
    public static void OnEvent(JObj p)
    {
        var id = p.Str("ws");
        if (Stores.TryGetValue(id, out var s)) s.OnMessage(p.Obj("msg") ?? new JObj());
    }

    /// <summary>外部编辑器改了仓库文件（§7.3），已读回</summary>
    public static readonly Observable ExternalChanged = new();
    public static JObj LastExternal = new();

    public static void OnExternalChange(JObj p)
    {
        LastExternal = p;
        if (Stores.TryGetValue(p.Str("ws"), out var s)) s.OnExternal(p);
        ExternalChanged.Notify();
    }

    /// <summary>所有工作区里待上传的改动数（退出前提示，§14.6）</summary>
    public static int TotalPending => Items.Where(w => w.IsServer || w.Hosted).Sum(w => w.Pending);
}
