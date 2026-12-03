using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shell;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 侧栏（§14.2、网页版 components/layout/Sidebar.vue + TreeNode.vue）：工作区切换器（同 Notion）与同步状态点；搜索 / 日记 / 收件箱 / 设置；
/// 书签（分组）；与我共享；空间与页面树（懒加载、拖动排序与改父级、也能拖进分屏 / 标签栏、右键菜单、散落文件）；导入、回收站。
/// </summary>
internal sealed class Sidebar : Border
{
    private readonly MainWindow main;
    private readonly Region header;
    private readonly Region quick;
    private readonly Region sections;
    private readonly StackPanel treeHost = new();
    private readonly Region bottom;
    private WsStore? store;
    private readonly Dictionary<string, bool> sectionOpen = new(StringComparer.Ordinal) { ["bookmarks"] = true, ["shared"] = true };

    public Sidebar(MainWindow main)
    {
        this.main = main;
        SetResourceReference(BackgroundProperty, TK.BgSoft);
        header = new Region(BuildHeader).On(Workspaces.Changed, Workspaces.ActiveChanged);
        quick = new Region(BuildQuick, false);
        sections = new Region(BuildSections, false);
        bottom = new Region(BuildBottom, false);
        var scrollContent = K.Col(0, quick, sections, treeHost);
        scrollContent.Margin = new Thickness(0, 0, 0, 12);
        var sv = K.Scroll(scrollContent);
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.Children.Add(header);
        Grid.SetRow(sv, 1);
        g.Children.Add(sv);
        Grid.SetRow(bottom, 2);
        g.Children.Add(bottom);
        Child = g;
        Workspaces.ActiveChanged.Watch(this, Attach);
        Settings.Changed.Watch(this, () => { quick.Invalidate(); RebuildTree(); });
        Loaded += (_, _) => Attach();
        AllowDrop = true;
    }

    private void Attach()
    {
        var s = Workspaces.ActiveStore;
        if (ReferenceEquals(s, store) && s != null)
        {
            Refresh();
            return;
        }
        if (store != null)
        {
            store.TreeChanged.Unwatch(this);
            store.SideChanged.Unwatch(this);
            store.SpacesChanged.Unwatch(this);
            store.SessionChanged.Unwatch(this);
        }
        store = s;
        if (s != null)
        {
            s.TreeChanged.Watch(this, () => Ui.Coalesce(treeHost, RebuildTree));
            s.SideChanged.Watch(this, () => { quick.Invalidate(); sections.Invalidate(); });
            s.SpacesChanged.Watch(this, () => { sections.Invalidate(); RebuildTree(); });
            s.SessionChanged.Watch(this, Refresh);
            if (!s.Loaded) Ui.Run(s.Init);
        }
        Refresh();
    }

    private void Refresh()
    {
        header.Invalidate();
        quick.Invalidate();
        sections.Invalidate();
        bottom.Invalidate();
        RebuildTree();
    }

    // ================= 顶部：工作区切换器 =================

    private UIElement BuildHeader()
    {
        var w = Workspaces.Active;
        var name = w?.DisplayName ?? L.T("win.ws.none");
        var avatar = new Border { Width = 22, Height = 22, CornerRadius = new CornerRadius(5), Child = K.Center(K.Text(name.Length > 0 ? name.Substring(0, 1).ToUpperInvariant() : "?", 12, null, FontWeights.SemiBold)) };
        avatar.SetResourceReference(Border.BackgroundProperty, TK.Accent);
        avatar.SetResourceReference(TextElement2.ForegroundProperty, TK.AccentText);
        if (w != null && w.Icon.Length > 0)
        {
            avatar.Background = Brushes.Transparent;
            avatar.Child = PageIcon.Make(w.Icon, "page", 20);
        }
        var title = K.Text(name, 14, TK.Text, FontWeights.SemiBold);
        var dot = w != null ? SyncDot(w) : null;
        var btn = new Btn { Child = K.Row(8, avatar, K.Grow(title), dot, K.Icon("chevron-down", 14, TK.Text3)), Height = 32, Padding = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(6) };
        btn.Click += () => ShowSwitcher(btn);
        var newBtn = K.IconButton("new-page", L.T("nav.newPage") + " (Ctrl+N)", () => Ui.Run(() => PageActions.NewPage()), 17, 28);
        var row = K.Row(4, K.Grow(btn), newBtn);
        // 顶部 40 px 在标题栏区域里：空白处拖动窗口，按钮可点
        return K.Pad(row, 8, 6, 8, 4);
    }

    /// <summary>同步状态点（§8.3）：已同步不显示；同步中转圈；离线灰色云朵带斜线；出错红点</summary>
    public static FrameworkElement? SyncDot(Workspace w)
    {
        if (!(w.IsServer || w.Hosted) && w.State != "error") return null;
        var state = w.IsServer && w.ServerState is "offline" or "connecting" or "auth_required" ? w.ServerState : w.SyncState;
        FrameworkElement? e = w.State == "error" ? K.Dot(Theme.Danger, 8) : state switch
        {
            "syncing" or "connecting" => K.Spin(12),
            "auth_required" => K.Dot(Theme.Warning, 8),
            "offline" => K.Icon("cloud-off", 15, TK.Text3) is var off && IconSet.Has("cloud-off") ? off : K.Icon("cloud", 15, TK.Text3),
            "error" => K.Dot(Theme.Danger, 8),
            _ => w.Pending > 0 ? K.Icon("cloud-up", 15, TK.Text3) : null,
        };
        if (e == null) return null;
        var host = new Border { Child = e, Background = Brushes.Transparent, VerticalAlignment = VerticalAlignment.Center, Cursor = Cursors.Hand };
        K.Tip(host, SyncText.Of(w));
        host.MouseLeftButtonUp += (_, ev) =>
        {
            ev.Handled = true;
            if (w.SyncState == "error" || w.State == "error" || w.Sync.Int("conflicts") > 0) SyncIssuesDialog.Show(w.Id);
            else SettingsWindow.Open("sync");
        };
        return host;
    }

    private void ShowSwitcher(FrameworkElement anchor)
    {
        var items = new List<MenuSpec?> { MenuSpec.Head(L.T("win.ws.title")) };
        foreach (var w in Workspaces.Items)
        {
            var id = w.Id;
            var label = w.DisplayName + (w.IsServer ? " · " + SafeHost(w.Url) : "");
            items.Add(new MenuSpec(label, () => Ui.Run(() => Workspaces.Activate(id)), w.IsServer ? "cloud" : "folder", Checked: id == Workspaces.ActiveId,
                Gesture: w.IsServer || w.Hosted ? SyncText.Of(w) : null));
        }
        items.Add(MenuSpec.Sep);
        items.Add(new MenuSpec(L.T("win.ws.openVault"), () => Ui.Run(WorkspaceActions.PickAndOpenVault), "folder"));
        items.Add(new MenuSpec(L.T("win.ws.newVault"), () => Ui.Run(WorkspaceActions.PickAndCreateVault), "plus"));
        items.Add(new MenuSpec(L.T("win.ws.importObsidian"), () => Ui.Run(WorkspaceActions.ImportObsidian), "download"));
        items.Add(new MenuSpec(L.T("win.ws.addServer"), () => Ui.Run(WorkspaceActions.AddServer), "server"));
        items.Add(MenuSpec.Sep);
        if (Workspaces.Active is { } cur)
        {
            items.Add(new MenuSpec(L.T("win.ws.settings"), () => SettingsWindow.Open("workspace"), "settings"));
            if (cur.IsVault) items.Add(new MenuSpec(L.T("win.ws.reveal"), () => Core.Fire("ws.reveal", Json.O("ws", cur.Id)), "folder"));
            if (cur.IsVault && !cur.Hosted) items.Add(new MenuSpec(L.T("win.ws.host"), () => Ui.Run(() => WorkspaceActions.Host(cur.Id)), "cloud-up"));
            if (cur.Hosted) items.Add(new MenuSpec(L.T("win.ws.unhost"), () => Ui.Run(() => WorkspaceActions.Unhost(cur.Id)), "cloud"));
            items.Add(new MenuSpec(L.T("win.ws.remove"), () => Ui.Run(() => WorkspaceActions.Remove(cur.Id)), "trash", Danger: true));
        }
        K.ShowMenuBelow(anchor, items);
    }

    private static string SafeHost(string url)
    {
        try { return new Uri(url).Host; }
        catch { return url; }
    }

    // ================= 快捷入口 =================

    private UIElement BuildQuick()
    {
        var col = K.Col(0,
            Item("search", L.T("nav.search"), QuickSwitcher.Show, "Ctrl+O"),
            Item("calendar", L.T("win.daily.today"), () => Ui.Run(() => Daily.OpenToday())),
            store?.LoggedIn == true && Workspaces.Active?.IsServer == true ? InboxItem() : null,
            Item("settings", L.T("nav.settings"), () => SettingsWindow.Open("")));
        col.Margin = new Thickness(0, 2, 0, 8);
        return col;
    }

    private FrameworkElement InboxItem()
    {
        var unread = store?.Unread ?? 0;
        Btn? b = null;
        b = Item("inbox", L.T("inbox.title"), () => InboxPopup.Show(b!, Workspaces.ActiveId), badge: unread > 0 ? (unread > 99 ? "99+" : unread.ToString()) : null);
        return b;
    }

    public static Btn Item(string icon, string text, Action click, string? gesture = null, string? badge = null)
    {
        var parts = new List<UIElement?> { K.Icon(icon, 17, TK.Text2), K.Grow(K.Text(text, Theme.UiSize, TK.Text2)) };
        if (badge != null)
        {
            var bd = new Border { MinWidth = 18, Height = 18, CornerRadius = new CornerRadius(9), Padding = new Thickness(5, 0, 5, 0), Child = K.Center(K.Text(badge, 11, null)) };
            bd.SetResourceReference(Border.BackgroundProperty, TK.Accent);
            bd.SetResourceReference(TextElement2.ForegroundProperty, TK.AccentText);
            parts.Add(bd);
        }
        var b = new Btn { Child = K.Row(8, parts), Height = Theme.RowHeight, Padding = new Thickness(Theme.TreeRowPad, 0, Theme.TreeRowPad, 0), Margin = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(Theme.TreeRowRadius) };
        b.Click += click;
        K.Tip(b, gesture != null ? text + " (" + gesture + ")" : null);
        return b;
    }

    private static FrameworkElement SectionHeader(string text, bool open, Action toggle, UIElement? extra = null)
    {
        var b = new Btn { Child = K.Row(4, K.Text(text, 12.5, TK.Text3, FontWeights.Medium), K.Icon(open ? "chevron-down" : "chevron-right", 12, TK.Text3)), Padding = new Thickness(8, 2, 8, 2), CornerRadius = new CornerRadius(4), HorizontalAlignment = HorizontalAlignment.Left };
        b.Click += toggle;
        var row = K.Row(2, b, K.Spacer(), extra);
        row.Margin = new Thickness(6, 10, 8, 2);
        return row;
    }

    // ================= 书签、与我共享 =================

    private UIElement BuildSections()
    {
        var col = new StackPanel();
        var s = store;
        if (s == null) return col;
        if (s.NeedsLogin)
        {
            col.Children.Add(K.Margin(K.Col(8, K.Muted(L.T("win.auth.needLogin"), 13, true), K.Primary(L.T("login.submit"), () => LoginDialog.Show(s.Ws))), 14, 12, 14, 0));
            return col;
        }
        if (s.LoadError.Length > 0) col.Children.Add(K.Margin(K.Col(6, K.Error(s.LoadError), K.Link(L.T("common.retry"), () => Ui.Run(s.Reload))), 14, 8, 14, 0));
        var bookmarks = BuildBookmarks(s);
        if (bookmarks.Count > 0)
        {
            var open = sectionOpen["bookmarks"];
            col.Children.Add(SectionHeader(L.T("win.bookmarks"), open, () => { sectionOpen["bookmarks"] = !open; sections.Invalidate(); }));
            if (open) foreach (var b in bookmarks) col.Children.Add(b);
        }
        if (s.Shared.Count > 0)
        {
            var open = sectionOpen["shared"];
            col.Children.Add(SectionHeader(L.T("nav.shared"), open, () => { sectionOpen["shared"] = !open; sections.Invalidate(); }));
            if (open) foreach (var p in s.Shared) col.Children.Add(PageLink(p, 0));
        }
        return col;
    }

    /// <summary>书签（§13.4）：有分组时按分组列；书签可以是页面、标题块、搜索条件、图谱视图</summary>
    private List<UIElement> BuildBookmarks(WsStore s)
    {
        var list = new List<UIElement>();
        if (s.BookmarkItems.Count == 0)
        {
            foreach (var p in s.Favorites) list.Add(PageLink(p, 0));
            return list;
        }
        var groups = s.BookmarkGroups.OrderBy(g => g.Str("position"), StringComparer.Ordinal).ToList();
        foreach (var item in s.BookmarkItems.Where(i => i.Str("group_id").Length == 0).OrderBy(i => i.Str("position"), StringComparer.Ordinal)) list.Add(BookmarkRow(s, item, 0));
        foreach (var g in groups)
        {
            var gid = g.Str("id");
            var key = "bm:" + gid;
            var open = !sectionOpen.TryGetValue(key, out var o) || o;
            var gb = new Btn { Child = K.Row(6, K.Icon(open ? "chevron-down" : "chevron-right", 13, TK.Text3), K.Icon("folder", 16, TK.Text2), K.Text(g.Str("name"), Theme.UiSize, TK.Text2)), Height = Theme.RowHeight, Padding = new Thickness(8, 0, 8, 0), Margin = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(5) };
            gb.Click += () => { sectionOpen[key] = !open; sections.Invalidate(); };
            gb.ContextMenu = K.Menu(new MenuSpec?[]
            {
                new(L.T("common.rename"), () => Ui.Run(() => Bookmarks.RenameGroup(s, g)), "edit"),
                new(L.T("common.delete"), () => Ui.Run(() => Bookmarks.DeleteGroup(s, g)), "trash", Danger: true),
            });
            list.Add(gb);
            if (open) foreach (var item in s.BookmarkItems.Where(i => i.Str("group_id") == gid).OrderBy(i => i.Str("position"), StringComparer.Ordinal)) list.Add(BookmarkRow(s, item, 1));
        }
        return list;
    }

    private UIElement BookmarkRow(WsStore s, JObj item, int depth)
    {
        var kind = item.Str("kind", "page");
        var target = item.Obj("target") ?? new JObj();
        var pageId = WsStore.BookmarkPage(item);
        string icon, title;
        Action open;
        switch (kind)
        {
            case "block":
            case "heading":
                icon = "h2";
                title = item.Str("title", target.Str("title"));
                if (title.Length == 0) title = s.Page(pageId)?.DisplayTitle ?? item.Obj("meta")?.Str("title") ?? "";
                var blockId = WsStore.BookmarkBlock(item);
                open = () => main.Workbench.OpenPage(s.Ws, pageId, Keyboard.Modifiers.HasFlag(ModifierKeys.Control), blockId);
                break;
            case "search":
                icon = "search";
                title = item.Str("title", target.Str("query"));
                open = () => SearchDialog.Show(target.Str("query"));
                break;
            case "graph":
                icon = "graph";
                title = item.Str("title", L.T("win.graph.title"));
                open = () => main.Workbench.Open(new TabState { Kind = "graph", Target = Json.Stringify(Json.O("query", target.Str("query"))), Title = title }, true);
                break;
            default:
                var p = s.Page(pageId) ?? (item.Obj("meta") is { } pm ? PageMeta.From(pm) : item.Obj("page") is { } po ? PageMeta.From(po) : null);
                if (p != null) return PageLink(p, depth, item);
                icon = "page";
                title = item.Str("title", L.T("common.untitled"));
                open = () => main.Workbench.OpenPage(s.Ws, pageId, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
                break;
        }
        var b = new Btn { Child = K.Row(8, K.Icon(icon, 16, TK.Text2), K.Grow(K.Text(title, Theme.UiSize, TK.Text2))), Height = Theme.RowHeight, Padding = new Thickness(10 + depth * Theme.TreeIndent, 0, 8, 0), Margin = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(5) };
        b.Click += open;
        b.ContextMenu = K.Menu(Bookmarks.ItemMenu(s, item));
        return b;
    }

    private Btn PageLink(PageMeta p, int depth, JObj? bookmark = null)
    {
        var b = new Btn { Child = K.Row(8, PageIcon.Make(p.Icon, p.Kind, 16), K.Grow(K.Text(p.DisplayTitle, Theme.UiSize, TK.Text2))), Height = Theme.RowHeight, Padding = new Thickness(10 + depth * Theme.TreeIndent, 0, 8, 0), Margin = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(5) };
        var id = p.Id;
        b.Click += () => main.Workbench.OpenPage(Workspaces.ActiveId, id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
        b.MouseDown += (_, e) =>
        {
            if (e.ChangedButton != MouseButton.Middle) return;
            e.Handled = true;
            main.Workbench.OpenPage(Workspaces.ActiveId, id, true);
        };
        if (store != null) b.ContextMenu = K.Menu(bookmark != null ? Bookmarks.ItemMenu(store, bookmark) : PageMenu(p));
        return b;
    }

    // ================= 页面树 =================

    private void RebuildTree()
    {
        treeHost.Children.Clear();
        var s = store;
        if (s == null || !s.LoggedIn) return;
        var sp = s.CurrentSpace;
        if (sp == null) return;
        var space = sp.Value.Space;
        var canEdit = WsStore.RoleAtLeast(sp.Value.Role, "editor");
        // 空间标题（多个空间时可切换）
        var spaceName = space.Str("name");
        var title = new Btn { Child = K.Row(4, K.Text(spaceName.Length > 0 ? spaceName : L.T("nav.pages"), 12.5, TK.Text3, FontWeights.Medium), s.Spaces.Count > 1 ? K.Icon("chevron-down", 12, TK.Text3) : null), Padding = new Thickness(8, 2, 8, 2), CornerRadius = new CornerRadius(4), HorizontalAlignment = HorizontalAlignment.Left };
        title.Click += () =>
        {
            var items = new List<MenuSpec?>();
            foreach (var (o, _) in s.Spaces)
            {
                var sid = o.Str("id");
                items.Add(new MenuSpec(o.Str("name"), () => s.SetSpace(sid), o.Str("kind") == "personal" ? "user" : "users", Checked: sid == s.CurrentSpaceId));
            }
            if (Workspaces.Active?.IsServer == true)
            {
                items.Add(MenuSpec.Sep);
                items.Add(new MenuSpec(L.T("nav.newSpace"), () => NewSpaceDialog.Show(s.Ws), "plus"));
                items.Add(new MenuSpec(L.T("settings.spaces"), () => SettingsWindow.Open("spaces"), "settings"));
            }
            K.ShowMenuBelow(title, items);
        };
        var add = canEdit ? K.IconButton("plus", L.T("nav.newPage"), () => Ui.Run(() => PageActions.NewPage(parentId: "")), 14, 22) : null;
        var head = K.Row(2, title, K.Spacer(), add);
        head.Margin = new Thickness(6, 10, 8, 2);
        head.AllowDrop = true;
        head.DragOver += (_, e) =>
        {
            if (!e.Data.GetDataPresent(TabDrag.PageFormat) || !canEdit) return;
            e.Effects = DragDropEffects.Move;
            e.Handled = true;
        };
        head.Drop += (_, e) =>
        {
            if (e.Data.GetData(TabDrag.PageFormat) is not string id) return;
            e.Handled = true;
            var roots = s.Children(space.Str("id"), "").Where(x => x.Id != id).ToList();
            Ui.Run(async () =>
            {
                try { await s.MovePage(id, space.Str("id"), "", roots.LastOrDefault()?.Id ?? ""); }
                catch (Exception ex) { Toast.Error(ex); }
            });
        };
        treeHost.Children.Add(head);
        var rootsList = s.Children(space.Str("id"), "");
        foreach (var p in rootsList) AddNode(s, p, 0, canEdit);
        foreach (var f in s.FilesOf("root:" + space.Str("id"))) treeHost.Children.Add(FileRow(s, f, 0));
        if (rootsList.Count == 0 && canEdit)
        {
            var b = Item("plus", L.T("nav.newPage"), () => Ui.Run(() => PageActions.NewPage(parentId: "")));
            treeHost.Children.Add(b);
        }
        if (!s.Loaded) treeHost.Children.Add(K.Margin(K.Spin(), 20, 8, 0, 0));
    }

    private void AddNode(WsStore s, PageMeta p, int depth, bool canEdit)
    {
        var open = s.Expanded.Contains(p.Id);
        treeHost.Children.Add(new TreeRow(main, s, p, depth, canEdit, open, PageMenu));
        if (!open) return;
        var kids = s.Children(p.SpaceId, p.Id);
        foreach (var c in kids) AddNode(s, c, depth + 1, canEdit);
        var files = Settings.Data.Bool("show_all_files", true) ? s.FilesOf(p.Id) : new List<LooseFile>();
        foreach (var f in files) treeHost.Children.Add(FileRow(s, f, depth + 1));
        if (kids.Count == 0 && files.Count == 0)
        {
            var none = K.Text(L.T("common.none"), 12.5, TK.Text3);
            none.Margin = new Thickness(32 + (depth + 1) * Theme.TreeIndent, 4, 0, 4);
            treeHost.Children.Add(none);
        }
    }

    private FrameworkElement FileRow(WsStore s, LooseFile f, int depth)
    {
        var b = new Btn { Child = K.Row(6, K.Gap(20), K.Icon(FileIcons.For(f.Name), 16, TK.Text3), K.Grow(K.Text(f.Name, Theme.UiSize, TK.Text2))), Height = Theme.RowHeight, Padding = new Thickness(6 + depth * Theme.TreeIndent, 0, 8, 0), Margin = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(Theme.TreeRowRadius) };
        var target = f.Path.Length > 0 && Workspaces.Active?.IsVault == true ? IOPath.Combine(Workspaces.Active.Path, f.Path) : "file:" + f.Id;
        b.Click += () => main.Workbench.OpenFile(target, f.Name, Keyboard.Modifiers.HasFlag(ModifierKeys.Control) || true);
        b.ContextMenu = K.Menu(new MenuSpec?[]
        {
            new(L.T("common.open"), () => main.Workbench.OpenFile(target, f.Name), "eye"),
            new(L.T("win.file.openDefault"), () => Ui.Run(() => FileActions.OpenExternal(s.Ws, f.Id, target)), "external-link"),
            Workspaces.Active?.IsVault == true ? new(L.T("win.ws.revealFile"), () => Core.Fire("ws.reveal", Json.O("ws", s.Ws, "path", f.Path)), "folder") : null,
        });
        K.Tip(b, f.Name + (f.Size > 0 ? " · " + Fmt.Bytes(f.Size) : ""));
        return b;
    }

    /// <summary>页面右键菜单（树、书签、面包屑共用）</summary>
    public List<MenuSpec?> PageMenu(PageMeta p)
    {
        var s = store ?? Workspaces.ActiveStore!;
        var canEdit = WsStore.RoleAtLeast(s.SpaceRole(p.SpaceId), "editor");
        var fav = s.IsFavorite(p.Id);
        var id = p.Id;
        return new List<MenuSpec?>
        {
            new(L.T("win.tab.openNew"), () => main.Workbench.OpenPage(s.Ws, id, true), "plus", "Ctrl+Click"),
            new(L.T("win.pane.openRight"), () => main.Workbench.Split(main.Workbench.ActiveGroup, "right", new TabState { Ws = s.Ws, Kind = "page", Target = id }), "columns"),
            MenuSpec.Sep,
            new(fav ? L.T("win.bookmark.remove") : L.T("win.bookmark.add"), () => Ui.Run(() => s.SetFavorite(id, !fav)), fav ? "star-filled" : "star"),
            new(L.T("page.copyLink"), () => PageActions.CopyLink(s.Ws, id), "link"),
            new(L.T("editor.addToChat"), () => main.Agent.AddRef(Json.O("kind", p.IsDatabase ? "database" : "page", "id", id, "title", p.Title, "icon", p.Icon)), "assistant"),
            canEdit ? MenuSpec.Sep : null,
            canEdit ? new(L.T("common.rename"), () => Ui.Run(() => PageActions.Rename(s.Ws, id)), "edit") : null,
            canEdit ? new(L.T("page.duplicate"), () => Ui.Run(async () =>
            {
                try
                {
                    var m = await s.DuplicatePage(id);
                    main.Workbench.OpenPage(s.Ws, m.Id);
                }
                catch (Exception e) { Toast.Error(e); }
            }), "duplicate") : null,
            canEdit ? new(L.T("page.moveTo"), () => MovePageDialog.Show(s.Ws, id), "move") : null,
            Workspaces.Active?.IsVault == true ? new(L.T("win.page.reveal"), () => Core.Fire("ws.reveal", Json.O("ws", s.Ws, "page_id", id)), "folder") : null,
            canEdit ? MenuSpec.Sep : null,
            canEdit ? new(L.T("page.moveToTrash"), () => Ui.Run(() => PageActions.Trash(s.Ws, id)), "trash", Danger: true) : null,
        };
    }

    // ================= 底部 =================

    private UIElement BuildBottom()
    {
        var s = store;
        var canEdit = s?.CurrentSpace is { } sp && WsStore.RoleAtLeast(sp.Role, "editor");
        var col = K.Col(0,
            canEdit ? Item("upload", L.T("io.import"), () => ImportDialog.Show(Workspaces.ActiveId, null)) : null,
            s?.LoggedIn == true ? Item("trash", L.T("nav.trash"), () => TrashDialog.Show(Workspaces.ActiveId, s.CurrentSpaceId)) : null);
        var b = K.Box(col, null, 0, TK.Border, new Thickness(0, 6, 0, 8), new Thickness(0, 1, 0, 0));
        return b;
    }
}

/// <summary>页面树的一行：展开箭头、图标、标题；悬停显示「…」与「+」；拖动排序与改父级（上 28% 放前面、下 28% 放后面、中间放里面）</summary>
internal sealed class TreeRow : Border
{
    private readonly WsStore s;
    private readonly PageMeta p;
    private readonly bool canEdit;
    private readonly MainWindow main;
    private readonly Border dropLine = new() { Height = 2, IsHitTestVisible = false, Visibility = Visibility.Collapsed };
    private readonly Flex actions;
    private Point press;
    private bool pressed;
    private string dropPos = "";

    public TreeRow(MainWindow main, WsStore s, PageMeta p, int depth, bool canEdit, bool open, Func<PageMeta, List<MenuSpec?>> menu)
    {
        this.main = main;
        this.s = s;
        this.p = p;
        this.canEdit = canEdit;
        Height = Theme.RowHeight;
        Margin = new Thickness(6, 0, 6, 0);
        CornerRadius = new CornerRadius(Theme.TreeRowRadius);
        Cursor = Cursors.Hand;
        Background = Brushes.Transparent;
        var active = main.Workbench.ActiveTab is { Kind: "page" } t && t.Target == p.Id;
        if (active) SetResourceReference(BackgroundProperty, TK.BgActive);
        var hasKids = s.HasChildren(p.Id);
        var twisty = new Btn { Width = 20, Height = 20, CornerRadius = new CornerRadius(4), Child = K.Icon(open ? "chevron-down" : "chevron-right", 14, TK.Text3), Opacity = hasKids ? 1 : 0.45, HoverKey = TK.BgActive };
        twisty.Click += () => s.ToggleExpanded(p.Id);
        var more = K.IconButton("more", L.T("common.more"), () => K.ShowMenuBelow(this, menu(p)), 15, 22);
        var add = canEdit ? K.IconButton("plus", L.T("nav.addSubpage"), () => Ui.Run(() => PageActions.NewPage(parentId: p.Id, spaceId: p.SpaceId)), 15, 22) : null;
        actions = K.Row(0, more, add);
        actions.Visibility = Visibility.Collapsed;
        var title = K.Text(p.DisplayTitle, Theme.UiSize, active ? TK.Text : TK.Text2, active ? FontWeights.Medium : FontWeights.Normal);
        var row = K.Row(4, twisty, PageIcon.Make(p.Icon, p.Kind, 17), K.Grow(title), actions);
        row.Margin = new Thickness(2 + depth * Theme.TreeIndent, 0, 4, 0);
        var g = new Grid();
        g.Children.Add(row);
        dropLine.SetResourceReference(Border.BackgroundProperty, TK.Accent);
        g.Children.Add(dropLine);
        Child = g;
        ContextMenu = K.Menu(menu(p));
        ContextMenuOpening += (_, _) => ContextMenu = K.Menu(menu(p));
        AllowDrop = canEdit;
        K.Tip(this, p.DisplayTitle);
    }

    protected override void OnMouseEnter(MouseEventArgs e)
    {
        base.OnMouseEnter(e);
        actions.Visibility = Visibility.Visible;
        if (!IsActive) SetResourceReference(BackgroundProperty, TK.Hover);
    }

    protected override void OnMouseLeave(MouseEventArgs e)
    {
        base.OnMouseLeave(e);
        actions.Visibility = Visibility.Collapsed;
        if (!IsActive) Background = Brushes.Transparent;
    }

    private bool IsActive => main.Workbench.ActiveTab is { Kind: "page" } t && t.Target == p.Id;

    protected override void OnMouseLeftButtonDown(MouseButtonEventArgs e)
    {
        base.OnMouseLeftButtonDown(e);
        press = e.GetPosition(this);
        pressed = true;
    }

    protected override void OnMouseLeftButtonUp(MouseButtonEventArgs e)
    {
        base.OnMouseLeftButtonUp(e);
        if (!pressed) return;
        pressed = false;
        main.Workbench.OpenPage(s.Ws, p.Id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
    }

    protected override void OnMouseDown(MouseButtonEventArgs e)
    {
        base.OnMouseDown(e);
        if (e.ChangedButton != MouseButton.Middle) return;
        e.Handled = true;
        main.Workbench.OpenPage(s.Ws, p.Id, true);
    }

    protected override void OnMouseMove(MouseEventArgs e)
    {
        base.OnMouseMove(e);
        if (!pressed || e.LeftButton != MouseButtonState.Pressed) return;
        var pt = e.GetPosition(this);
        if (Math.Abs(pt.X - press.X) < SystemParameters.MinimumHorizontalDragDistance && Math.Abs(pt.Y - press.Y) < SystemParameters.MinimumVerticalDragDistance) return;
        pressed = false;
        // 拖动：页面树里改位置、拖到标签栏 / 分屏边缘打开、拖进智能体面板作为引用、拖进正文插入页面链接
        var data = new DataObject();
        data.SetData(TabDrag.PageFormat, p.Id);
        data.SetData(AgentRefs.Format, Json.Stringify(Json.O("kind", p.IsDatabase ? "database" : "page", "id", p.Id, "title", p.Title, "icon", p.Icon)));
        data.SetData(DataFormats.UnicodeText, p.DisplayTitle);
        try { DragDrop.DoDragDrop(this, data, DragDropEffects.Move | DragDropEffects.Copy | DragDropEffects.Link); }
        catch (Exception ex) { Log.Error("拖动页面出错：" + ex.Message); }
    }

    protected override void OnDragOver(DragEventArgs e)
    {
        base.OnDragOver(e);
        if (!canEdit || e.Data.GetData(TabDrag.PageFormat) is not string id || id == p.Id)
        {
            e.Effects = DragDropEffects.None;
            e.Handled = true;
            return;
        }
        var y = e.GetPosition(this).Y;
        dropPos = y < ActualHeight * 0.28 ? "before" : y > ActualHeight * 0.72 ? "after" : "inside";
        dropLine.Visibility = dropPos == "inside" ? Visibility.Collapsed : Visibility.Visible;
        dropLine.VerticalAlignment = dropPos == "before" ? VerticalAlignment.Top : VerticalAlignment.Bottom;
        if (dropPos == "inside")
        {
            SetResourceReference(BackgroundProperty, TK.AccentSoft);
            BorderThickness = new Thickness(1);
            SetResourceReference(BorderBrushProperty, TK.Accent);
        }
        else
        {
            BorderThickness = new Thickness(0);
            if (!IsActive) Background = Brushes.Transparent;
        }
        e.Effects = DragDropEffects.Move;
        e.Handled = true;
    }

    protected override void OnDragLeave(DragEventArgs e)
    {
        base.OnDragLeave(e);
        ClearDrop();
    }

    private void ClearDrop()
    {
        dropLine.Visibility = Visibility.Collapsed;
        BorderThickness = new Thickness(0);
        if (!IsActive) Background = Brushes.Transparent;
    }

    protected override void OnDrop(DragEventArgs e)
    {
        base.OnDrop(e);
        ClearDrop();
        if (e.Data.GetData(TabDrag.PageFormat) is not string id || id == p.Id || !canEdit) return;
        e.Handled = true;
        var pos = dropPos;
        Ui.Run(async () =>
        {
            try
            {
                if (pos == "inside")
                {
                    await s.MovePage(id, p.SpaceId, p.Id);
                    s.ToggleExpanded(p.Id, true);
                    return;
                }
                var sibs = s.Children(p.SpaceId, p.ParentId).Where(x => x.Id != id).ToList();
                var idx = sibs.FindIndex(x => x.Id == p.Id);
                if (pos == "before")
                {
                    var prev = idx > 0 ? sibs[idx - 1] : null;
                    await s.MovePage(id, p.SpaceId, p.ParentId, prev?.Id ?? "", prev == null);
                }
                else await s.MovePage(id, p.SpaceId, p.ParentId, p.Id);
            }
            catch (Exception ex) { Toast.Error(ex); }
        });
    }
}
