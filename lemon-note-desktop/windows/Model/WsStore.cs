namespace LemonNote;

/// <summary>页面树里的一项（同网页版 PageMeta）</summary>
internal sealed class PageMeta
{
    public string Id = "", SpaceId = "", ParentId = "", DatabaseId = "", Kind = "page", Title = "", Icon = "", Position = "";
    public bool Trashed, IsTemplate, Inline;
    public double UpdatedAt, CreatedAt;
    public JObj Raw = new();

    public bool IsDatabase => Kind == "database";

    public static PageMeta From(JObj o) => new()
    {
        Raw = o,
        Id = o.Str("id"),
        SpaceId = o.Str("space_id"),
        ParentId = o.Str("parent_id"),
        DatabaseId = o.Str("database_id"),
        Kind = o.Str("kind", "page"),
        Title = o.Str("title"),
        Icon = o.Str("icon"),
        Position = o.Str("position"),
        Trashed = o.Num("trashed_at") > 0,
        IsTemplate = o.Bool("is_template"),
        Inline = o.Bool("inline"),
        UpdatedAt = o.Num("updated_at"),
        CreatedAt = o.Num("created_at"),
    };

    public string DisplayTitle => Title.Length > 0 ? Title : L.T("common.untitled");
}

/// <summary>树里的散落文件（§6.6、§13.7）</summary>
internal sealed class LooseFile
{
    public string Id = "", PageId = "", Name = "", Mime = "", Path = "";
    public double Size;
    public JObj Raw = new();

    public static LooseFile From(JObj o) => new()
    {
        Raw = o, Id = o.Str("id"), PageId = o.Str("page_id"), Name = o.Str("name", o.Str("filename")), Mime = o.Str("mime"), Path = o.Str("path"), Size = o.Num("size"),
    };
}

/// <summary>
/// 一个工作区的会话状态（同网页版 stores/session + stores/workspace）：当前用户、空间、页面树、书签、与我共享、实时消息分发。
/// 实时消息来自 ws.event（核心转发引擎或服务器的 WebSocket 消息）；页面视图经 On(type) 订阅，释放时 Dispose。
/// </summary>
internal sealed class WsStore : IDisposable
{
    public readonly string Ws;
    public JObj Boot = new();
    public JObj? Me;
    public readonly List<(JObj Space, string Role)> Spaces = new();
    public string CurrentSpaceId = "";
    public readonly Dictionary<string, PageMeta> Pages = new(StringComparer.Ordinal);
    public readonly Dictionary<string, List<LooseFile>> Files = new(StringComparer.Ordinal);
    private readonly HashSet<string> loadedSpaces = new(StringComparer.Ordinal);
    public List<PageMeta> Favorites = new();
    public List<PageMeta> Shared = new();
    /// <summary>书签（§13.4）：favorites 接口带 items 时是新格式（kind / target / group_id），否则只有页面</summary>
    public List<JObj> BookmarkItems = new();
    public List<JObj> BookmarkGroups = new();
    public readonly HashSet<string> Expanded;
    public bool Loaded;
    public string LoadError = "";
    public int Unread;
    private readonly Dictionary<string, List<Action<JObj>>> handlers = new(StringComparer.Ordinal);
    private readonly Dictionary<string, int> channels = new(StringComparer.Ordinal);
    private bool disposed;

    public readonly Observable TreeChanged = new();
    public readonly Observable SpacesChanged = new();
    public readonly Observable SideChanged = new();
    public readonly Observable SessionChanged = new();

    public WsStore(string ws)
    {
        Ws = ws;
        Expanded = new HashSet<string>(UiState.Section("expanded").Strs(ws), StringComparer.Ordinal);
    }

    public Workspace? Workspace => Workspaces.Get(Ws);
    public bool LoggedIn => Me != null;
    public bool NeedsLogin => Workspace?.IsServer == true && (Workspace.AuthRequired || Loaded && Me == null);

    /// <summary>服务器说需要重新登录（server.state = auth_required）：清掉账号，侧栏与设置显示登录入口</summary>
    public void OnAuthRequired()
    {
        Me = null;
        SessionChanged.Notify();
        TreeChanged.Notify();
    }
    public string UserId => Me?.Str("id") ?? "";
    public bool IsAdmin => Me?.Str("role") == "admin";

    public (JObj Space, string Role)? CurrentSpace => Spaces.Count == 0 ? null : Spaces.FirstOrDefault(s => s.Space.Str("id") == CurrentSpaceId) is var f && f.Space != null ? f : Spaces[0];

    // ================= 加载 =================

    public async Task Init()
    {
        try
        {
            Boot = await Api.Get(Ws, "/api/bootstrap");
            Me = Boot.Obj("user");
            SessionChanged.Notify();
            if (Me == null)
            {
                Loaded = true;
                LoadError = "";
                TreeChanged.Notify();
                return;
            }
            await LoadSpaces();
            await Task.WhenAll(LoadTree(CurrentSpaceId), LoadSide(), LoadInbox());
            Loaded = true;
            LoadError = "";
        }
        catch (Exception e)
        {
            Loaded = true;
            LoadError = Errors.Text(e);
            Log.Error($"工作区 {Ws} 加载失败：{e.Message}");
        }
        TreeChanged.Notify();
        SideChanged.Notify();
    }

    /// <summary>引擎重启或重连后全部重新拉（断线期间可能漏了变化）</summary>
    public async Task Reload()
    {
        if (disposed) return;
        loadedSpaces.Clear();
        await Init();
    }

    public async Task LoadSpaces()
    {
        var r = await Api.Get(Ws, "/api/spaces");
        Spaces.Clear();
        foreach (var e in r.ArrOrEmpty("spaces").Objs())
        {
            var sp = e.Obj("space") ?? e;
            Spaces.Add((sp, e.Str("role", "owner")));
        }
        var saved = UiState.Section("space").Str(Ws);
        if (CurrentSpaceId.Length == 0 || Spaces.All(s => s.Space.Str("id") != CurrentSpaceId))
            CurrentSpaceId = Spaces.FirstOrDefault(s => s.Space.Str("id") == saved).Space?.Str("id") ?? Spaces.FirstOrDefault().Space?.Str("id") ?? "";
        SpacesChanged.Notify();
    }

    public async Task LoadTree(string spaceId, bool force = false)
    {
        if (spaceId.Length == 0 || loadedSpaces.Contains(spaceId) && !force) return;
        var r = await Api.Get(Ws, $"/api/spaces/{spaceId}/tree", Json.O("files", "1"));
        // 这个空间原来的散落文件（空间根与各页面下）先全部清掉再按新结果填，否则每次重新载入都会把同一批文件再追加一遍
        var oldKeys = new HashSet<string>(Pages.Values.Where(p => p.SpaceId == spaceId).Select(p => p.Id), StringComparer.Ordinal) { "root:" + spaceId };
        foreach (var k in Files.Keys.Where(oldKeys.Contains).ToList()) Files.Remove(k);
        foreach (var id in Pages.Values.Where(p => p.SpaceId == spaceId && p.DatabaseId.Length == 0).Select(p => p.Id).ToList()) Pages.Remove(id);
        foreach (var o in r.ArrOrEmpty("pages").Objs())
        {
            var p = PageMeta.From(o);
            Pages[p.Id] = p;
        }
        foreach (var f in r.ArrOrEmpty("files").Objs().Select(LooseFile.From))
        {
            var key = f.PageId.Length > 0 ? f.PageId : "root:" + spaceId;
            if (!Files.TryGetValue(key, out var list)) Files[key] = list = new List<LooseFile>();
            list.Add(f);
        }
        loadedSpaces.Add(spaceId);
        TreeChanged.Notify();
    }

    public async Task LoadSide()
    {
        var s = Api.Get(Ws, "/api/shared-with-me");
        try
        {
            JObj fr;
            try { fr = await Api.Get(Ws, BookmarkPath()); }
            catch (CoreError e) when (!LegacyBookmarks && (e.Status == 404 || e.Code is "not_found" or "http_404"))
            {
                // 旧服务器没有 /api/bookmarks：退回 /api/favorites
                LegacyBookmarks = true;
                fr = await Api.Get(Ws, BookmarkPath());
            }
            Favorites = fr.ArrOrEmpty("pages").Objs().Select(PageMeta.From).ToList();
            BookmarkItems = fr.ArrOrEmpty("items").Objs().ToList();
            BookmarkGroups = fr.ArrOrEmpty("groups").Objs().ToList();
        }
        catch (Exception e) { Log.Info("取书签失败：" + e.Message); }
        try { Shared = (await s).ArrOrEmpty("pages").Objs().Select(PageMeta.From).ToList(); }
        catch (Exception e) { Log.Info("取与我共享失败：" + e.Message); }
        SideChanged.Notify();
    }

    public async Task LoadInbox()
    {
        try
        {
            var r = await Api.Get(Ws, "/api/notifications", Json.O("limit", "50"));
            Unread = r.Int("unread");
            SideChanged.Notify();
        }
        catch { }
    }

    public void SetSpace(string id)
    {
        CurrentSpaceId = id;
        UiState.Section("space")[Ws] = id;
        UiState.Changed();
        SpacesChanged.Notify();
        TreeChanged.Notify();
        Ui.Run(() => LoadTree(id));
    }

    // ================= 树 =================

    public List<PageMeta> Children(string spaceId, string parentId)
    {
        var list = Pages.Values.Where(p => p.SpaceId == spaceId && p.ParentId == parentId && !p.Trashed && p.DatabaseId.Length == 0).ToList();
        list.Sort((a, b) =>
        {
            var c = string.CompareOrdinal(a.Position, b.Position);
            return c != 0 ? c : string.CompareOrdinal(a.Id, b.Id);
        });
        return list;
    }

    public bool HasChildren(string id) => Pages.Values.Any(p => p.ParentId == id && !p.Trashed && p.DatabaseId.Length == 0) || Files.TryGetValue(id, out var f) && f.Count > 0;

    public List<LooseFile> FilesOf(string pageId) => Files.TryGetValue(pageId, out var l) ? l : new List<LooseFile>();

    public PageMeta? Page(string id) => Pages.TryGetValue(id, out var p) ? p : null;

    public void Upsert(JObj meta)
    {
        var p = PageMeta.From(meta);
        if (p.Id.Length == 0) return;
        Pages[p.Id] = p;
        var fi = Favorites.FindIndex(x => x.Id == p.Id);
        if (fi >= 0)
        {
            if (p.Trashed) Favorites.RemoveAt(fi);
            else Favorites[fi] = p;
            SideChanged.Notify();
        }
        Ui.Coalesce(TreeChanged, TreeChanged.Notify);
    }

    public void ToggleExpanded(string id, bool? open = null)
    {
        var want = open ?? !Expanded.Contains(id);
        if (want) Expanded.Add(id);
        else Expanded.Remove(id);
        UiState.Section("expanded")[Ws] = Json.A(Expanded.Skip(Math.Max(0, Expanded.Count - 500)));
        UiState.Changed();
        TreeChanged.Notify();
    }

    public void RevealPath(string id)
    {
        var p = Page(id);
        var seen = new HashSet<string>();
        var changed = false;
        while (p != null && p.ParentId.Length > 0 && seen.Add(p.ParentId))
        {
            changed |= Expanded.Add(p.ParentId);
            p = Page(p.ParentId);
        }
        if (!changed) return;
        UiState.Section("expanded")[Ws] = Json.A(Expanded);
        UiState.Changed();
        TreeChanged.Notify();
    }

    /// <summary>从页面到空间根的路径（面包屑与「移动到」用）</summary>
    public List<PageMeta> PathTo(string id)
    {
        var list = new List<PageMeta>();
        var seen = new HashSet<string>();
        for (var p = Page(id); p != null && seen.Add(p.Id); p = p.ParentId.Length > 0 ? Page(p.ParentId) : p.DatabaseId.Length > 0 ? Page(p.DatabaseId) : null) list.Insert(0, p);
        return list;
    }

    public async Task<PageMeta> CreatePage(string? spaceId = null, string parentId = "", string title = "", string afterId = "", bool first = false, string templateId = "")
    {
        var r = await Api.Post(Ws, "/api/pages", Json.O("space_id", spaceId ?? CurrentSpaceId, "parent_id", parentId, "title", title, "after_id", afterId, "first", first, "template_id", templateId));
        var meta = r.Obj("meta") ?? r.Obj("page") ?? r;
        Upsert(meta);
        if (parentId.Length > 0) ToggleExpanded(parentId, true);
        return PageMeta.From(meta);
    }

    public async Task<JObj> CreateDatabase(string? spaceId = null, string parentId = "", bool inline = false)
    {
        var r = await Api.Post(Ws, "/api/databases", Json.O("space_id", spaceId ?? CurrentSpaceId, "parent_id", parentId, "title", "", "inline", inline));
        if (r.Obj("page") is { } pg) Upsert(pg);
        return r;
    }

    public async Task<PageMeta> MovePage(string id, string spaceId = "", string parentId = "", string afterId = "", bool first = false)
    {
        var r = await Api.Post(Ws, $"/api/pages/{id}/move", Json.O("space_id", spaceId, "parent_id", parentId, "after_id", afterId, "first", first));
        var meta = r.Obj("meta") ?? r;
        Upsert(meta);
        return PageMeta.From(meta);
    }

    public async Task TrashPage(string id)
    {
        await Api.Delete(Ws, $"/api/pages/{id}");
        if (Page(id) is { } p)
        {
            p.Trashed = true;
            p.Raw["trashed_at"] = (double)DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
        }
        Favorites.RemoveAll(f => f.Id == id);
        TreeChanged.Notify();
        SideChanged.Notify();
    }

    public async Task<PageMeta> DuplicatePage(string id, bool withChildren = true)
    {
        var r = await Api.Post(Ws, $"/api/pages/{id}/duplicate", Json.O("with_children", withChildren, "suffix", ""));
        var meta = r.Obj("meta") ?? r;
        Upsert(meta);
        return PageMeta.From(meta);
    }

    // ================= 书签（§13.4；§15.1 最终口径 /api/bookmarks 与 /api/bookmark-groups，旧服务器 /api/favorites） =================

    /// <summary>服务器只有旧的 /api/favorites 接口（第一次取书签时 404 后置真）</summary>
    public bool LegacyBookmarks;
    public string BookmarkPath(string id = "") => (LegacyBookmarks ? "/api/favorites" : "/api/bookmarks") + (id.Length > 0 ? "/" + id : "");
    public string BookmarkGroupPath(string id = "") => (LegacyBookmarks ? "/api/favorites/groups" : "/api/bookmark-groups") + (id.Length > 0 ? "/" + id : "");

    /// <summary>书签目标里的页面 id（新格式 page_id，旧格式 page）</summary>
    public static string BookmarkPage(JObj item)
    {
        var t = item.Obj("target");
        return t?.Str("page_id", t.Str("page")) is { Length: > 0 } p ? p : item.Str("page_id");
    }

    public static string BookmarkBlock(JObj item)
    {
        var t = item.Obj("target");
        return t?.Str("block_id", t.Str("block")) ?? "";
    }

    private JObj? PageBookmark(string pageId) => BookmarkItems.FirstOrDefault(b => b.Str("kind", "page") == "page" && BookmarkPage(b) == pageId);

    public bool IsFavorite(string id) => Favorites.Any(f => f.Id == id) || PageBookmark(id) != null;

    /// <summary>加书签：kind = page / block / search / graph；页面与块按服务器格式写 page_id / block_id（旧服务器 page / block）</summary>
    public async Task AddBookmark(string kind, string pageId = "", string blockId = "", string query = "", string title = "", string groupId = "")
    {
        var target = new JObj();
        if (pageId.Length > 0) target[LegacyBookmarks ? "page" : "page_id"] = pageId;
        if (blockId.Length > 0) target[LegacyBookmarks ? "block" : "block_id"] = blockId;
        if (query.Length > 0) target["query"] = query;
        if (title.Length > 0 && !LegacyBookmarks) target["title"] = title;
        var body = Json.O("kind", kind, "target", target);
        if (title.Length > 0) body["title"] = title;
        if (groupId.Length > 0) body["group_id"] = groupId;
        await Api.Post(Ws, BookmarkPath(), body);
        await LoadSide();
    }

    public async Task SetFavorite(string id, bool on)
    {
        if (on) await AddBookmark("page", id);
        else
        {
            // 新接口按书签 id 删；旧数据里页面书签的 id 也可以是页面 id
            await Api.Delete(Ws, BookmarkPath(PageBookmark(id)?.Str("id") is { Length: > 0 } bid ? bid : id));
            await LoadSide();
        }
    }

    public string SpaceRole(string spaceId) => Spaces.FirstOrDefault(s => s.Space.Str("id") == spaceId).Role ?? "";

    public static int RoleRank(string r) => r switch { "viewer" => 1, "commenter" => 2, "editor" => 3, "admin" => 4, "owner" => 5, _ => 0 };
    public static bool RoleAtLeast(string r, string need) => RoleRank(r) >= RoleRank(need);

    // ================= 用户目录（提及、人员属性、分享） =================

    private List<JObj>? users;
    private Task<List<JObj>>? usersLoading;

    public List<JObj> Users => users ?? new List<JObj>();

    public async Task<List<JObj>> LoadUsers()
    {
        if (users != null) return users;
        usersLoading ??= Fetch();
        return await usersLoading;

        async Task<List<JObj>> Fetch()
        {
            try { users = (await Api.Get(Ws, "/api/users")).ArrOrEmpty("users").Objs().ToList(); }
            catch { users = new List<JObj>(); }
            usersLoading = null;
            return users;
        }
    }

    public string UserName(string id) => users?.FirstOrDefault(u => u.Str("id") == id)?.Str("display_name") is { Length: > 0 } n ? n : id == UserId ? Me?.Str("display_name") ?? id : id;

    // ================= 实时消息 =================

    /// <summary>订阅某类实时消息（blocks、page、presence、comments …）；返回值 Dispose 取消</summary>
    public IDisposable On(string type, Action<JObj> h)
    {
        if (!handlers.TryGetValue(type, out var list)) handlers[type] = list = new List<Action<JObj>>();
        list.Add(h);
        ResourceCounter.Add("event");
        return new Unsub(() =>
        {
            if (list.Remove(h)) ResourceCounter.Remove("event");
        });
    }

    private sealed class Unsub : IDisposable
    {
        private Action? a;
        public Unsub(Action a) { this.a = a; }
        public void Dispose() { a?.Invoke(); a = null; }
    }

    /// <summary>订阅频道（网页版 realtime.subscribe('page:'+id)）；核心统一用 page.open / page.close {ws, page}（§4.2）；引用计数，最后一个退订才真退</summary>
    public IDisposable Subscribe(string channel)
    {
        channels.TryGetValue(channel, out var n);
        channels[channel] = n + 1;
        if (n == 0) Core.Fire("page.open", Json.O("ws", Ws, "page", PageOfChannel(channel)));
        return new Unsub(() =>
        {
            if (!channels.TryGetValue(channel, out var c)) return;
            if (c <= 1)
            {
                channels.Remove(channel);
                if (!disposed) Core.Fire("page.close", Json.O("ws", Ws, "page", PageOfChannel(channel)));
            }
            else channels[channel] = c - 1;
        });
    }

    /// <summary>经实时连接发消息（presence 等，网页版 realtime.send）</summary>
    public void Send(string type, JObj data) => Core.Fire("ws.send", Json.O("ws", Ws, "type", type, "data", data));

    private static string PageOfChannel(string channel) => channel.StartsWith("page:", StringComparison.Ordinal) ? channel.Substring(5) : channel;

    public void OnMessage(JObj msg)
    {
        var type = msg.Str("type");
        var data = msg.Obj("data") ?? msg;
        switch (type)
        {
            case "page":
                if (data.Obj("meta") is { } meta) Upsert(meta);
                break;
            case "page_removed":
                Pages.Remove(data.Str("id"));
                TreeChanged.Notify();
                break;
            case "tree":
                Ui.Coalesce(this, () => Ui.Run(() => LoadTree(data.Str("space_id", CurrentSpaceId), true)));
                break;
            case "shares":
                Ui.Run(async () =>
                {
                    await LoadSide();
                    await LoadSpaces();
                });
                break;
            case "favorites":
            case "bookmarks":
                Ui.Run(LoadSide);
                break;
            case "notifications":
                Ui.Run(LoadInbox);
                break;
            case "open":
            case "hello":
                Ui.Run(Reload);
                break;
        }
        if (handlers.TryGetValue(type, out var list))
            foreach (var h in list.ToArray())
            {
                try { h(data); }
                catch (Exception e) { Log.Error($"实时消息 {type} 处理出错：{e}"); }
            }
    }

    /// <summary>外部编辑器改了文件（§7.3）：刷新树，打开着的页面自己订阅 external 消息重新载入</summary>
    public void OnExternal(JObj p)
    {
        Ui.Run(() => LoadTree(CurrentSpaceId, true));
        if (handlers.TryGetValue("external", out var list))
            foreach (var h in list.ToArray())
            {
                try { h(p); }
                catch (Exception e) { Log.Error("外部改动处理出错：" + e); }
            }
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        foreach (var l in handlers.Values) ResourceCounter.Remove("event", l.Count);
        handlers.Clear();
        foreach (var ch in channels.Keys) Core.Fire("page.close", Json.O("ws", Ws, "page", PageOfChannel(ch)));
        channels.Clear();
        Pages.Clear();
        Files.Clear();
        users = null;
    }
}
