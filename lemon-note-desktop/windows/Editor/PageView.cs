using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 页面标签（§14.4「页面」，网页版 components/page/PageView.vue）：顶栏（面包屑、保存状态、协作者头像、分享、评论、右侧面板、「…」），
/// 封面、图标、标题、属性（普通页面 §13.1 / 数据库行），正文编辑器或整页数据库；回收站、锁定、外部改动、冲突横条；查找替换（Ctrl+F）。
/// 标签切走或关闭时整个视图释放，只留滚动位置与选区（§13.8、§14.8）。
/// </summary>
internal sealed class PageView : Grid, ITabView
{
    private static readonly List<PageView> Live = new();
    /// <summary>当前（获得焦点的格子里）的页面换了或内容变了：右侧面板据此刷新</summary>
    public static readonly Observable Current = new();

    private readonly Workbench wb;
    private readonly TabState tab;
    public string Ws { get; }
    public string PageId { get; }
    private readonly WsStore store;
    public JObj? Data { get; private set; }
    public PageEditor? Editor { get; private set; }
    private DatabaseView? database;
    private RowProperties? rowProps;
    private PagePropertiesView? pageProps;
    private readonly Border topBar = new();
    private readonly StackPanel banners = new();
    private readonly Border body = new();
    private readonly FindBar find;
    private readonly List<IDisposable> subs = new();
    private readonly CountedResource counted = new("page_view");
    private TextBox? titleBox;
    private DispatcherTimerLite? titleTimer;
    private bool disposed;
    private readonly CancellationTokenSource cts = new();

    public PageView(Workbench wb, TabState t)
    {
        this.wb = wb;
        tab = t;
        Ws = t.Ws;
        PageId = t.Target;
        store = Workspaces.Store(Ws);
        SetResourceReference(BackgroundProperty, TK.Bg);
        RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        Children.Add(topBar);
        Grid.SetRow(banners, 1);
        Children.Add(banners);
        find = new FindBar(this);
        Grid.SetRow(find, 2);
        Children.Add(find);
        Grid.SetRow(body, 3);
        Children.Add(body);
        body.Child = K.Center(K.Spin(20));
        Live.Add(this);
        subs.Add(store.Subscribe("page:" + PageId));
        subs.Add(store.On("page", OnPageMeta));
        subs.Add(store.On("external", OnExternal));
        subs.Add(store.On("vault.conflict", d => { if (d.Str("page_id") == PageId) ShowBanner("warning", L.T("win.page.conflictBanner"), null); }));
        subs.Add(store.On("comments", d => { if (d.Str("page_id") == PageId) Current.Notify(); }));
        Ui.Run(Load);
    }

    public FrameworkElement Element => this;
    public string Title => Data?.Obj("page")?.Str("title") ?? tab.Title;
    public JObj Flags => Data?.ObjOrEmpty("flags") ?? new JObj();
    public string Role => Data?.Str("role") ?? "";
    public bool Trashed => Data?.Obj("page")?.Num("trashed_at") > 0;
    public bool CanEdit => WsStore.RoleAtLeast(Role, "editor") && !Flags.Bool("locked") && !Trashed;
    public bool SmallText => Flags.Bool("small_text");
    public bool IsDatabase => Data?.Obj("page")?.Str("kind") == "database";
    public string SpaceId => Data?.Obj("page")?.Str("space_id") ?? "";

    // ================= 载入 =================

    private async Task Load()
    {
        if (disposed) return;
        try
        {
            var r = await Api.Get(Ws, $"/api/pages/{PageId}", ct: cts.Token);
            if (disposed) return;
            Data = r;
            var page = r.ObjOrEmpty("page");
            store.Upsert(page);
            store.RevealPath(PageId);
            if (store.CurrentSpaceId != page.Str("space_id") && store.Spaces.Any(s => s.Space.Str("id") == page.Str("space_id"))) store.SetSpace(page.Str("space_id"));
            wb.UpdateTab(tab, page.Str("title"), page.Str("icon"));
            Api.Fire(Ws, "POST", $"/api/pages/{PageId}/visit");
            Build();
            Current.Notify();
        }
        catch (OperationCanceledException) { }
        catch (Exception e)
        {
            if (disposed) return;
            var notFound = e is CoreError { Status: 404 } || Errors.Code(e) is "not_found";
            var offline = Errors.Code(e) is "not_cached" or "server_offline";
            body.Child = K.Center(K.Col(10,
                K.Icon(offline ? "cloud" : "warning", 28, TK.Text3),
                K.Muted(notFound ? L.T("page.notFound") : offline ? L.T("win.page.notCached") : Errors.Text(e), 14, true),
                K.Button(L.T("common.retry"), () => Ui.Run(Load), "refresh")));
        }
    }

    /// <summary>重新从引擎载入（历史版本恢复后、外部文件改动后）</summary>
    public void Reload()
    {
        var scroll = Editor?.ScrollOffset ?? 0;
        DisposeContent();
        body.Child = K.Center(K.Spin(20));
        tab.Scroll = scroll;
        Ui.Run(Load);
    }

    private void DisposeContent()
    {
        if (Editor != null)
        {
            Editor.SaveStateChanged.Unwatch(this);
            Editor.PeersChanged.Unwatch(this);
            Editor.Dispose();
            Editor = null;
        }
        database?.Dispose();
        database = null;
        rowProps?.Dispose();
        rowProps = null;
        pageProps?.Dispose();
        pageProps = null;
        body.Child = null;
    }

    private void Build()
    {
        if (Data == null) return;
        DisposeContent();
        BuildTopBar();
        BuildBanners();
        var header = BuildHeader();
        if (IsDatabase)
        {
            database = new DatabaseView(Ws, PageId, "", false, this);
            var col = K.Col(0, header, database);
            var sv = K.Scroll(col);
            body.Child = sv;
            return;
        }
        Editor = new PageEditor(this, Ws, PageId, SpaceId, Data.ArrOrEmpty("blocks"), CanEdit);
        Editor.SetFullWidth(Flags.Bool("full_width") || Settings.DefaultFullWidth && !Flags.Has("full_width"));
        Editor.SetHeader(header);
        Editor.SaveStateChanged.Watch(this, BuildTopBar);
        Editor.PeersChanged.Watch(this, () => Ui.Coalesce(topBar, BuildTopBar));
        body.Child = Editor;
        if (tab.Scroll > 0)
        {
            var s = tab.Scroll;
            Ui.Post(() => Editor?.Panel.SetVerticalOffset(s), System.Windows.Threading.DispatcherPriority.Loaded);
        }
        if (tab.Anchor.Length > 0)
        {
            var a = tab.Anchor;
            tab.Anchor = "";
            Ui.Post(() => Editor?.Reveal(a), System.Windows.Threading.DispatcherPriority.Loaded);
        }
        else if (tab.Sel is { } sel) Ui.Post(() => Editor?.ApplySelection(sel), System.Windows.Threading.DispatcherPriority.Loaded);
        else if (Title.Length == 0 && CanEdit && Data.ArrOrEmpty("blocks").Count == 0) Ui.Post(() => { titleBox?.Focus(); Keyboard.Focus(titleBox); }, System.Windows.Threading.DispatcherPriority.Loaded);
    }

    // ================= 顶栏 =================

    private void BuildTopBar()
    {
        if (Data == null) return;
        var crumbs = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
        var list = Data.ArrOrEmpty("breadcrumbs").Objs().Select(PageMeta.From).ToList();
        var page = PageMeta.From(Data.ObjOrEmpty("page"));
        if (list.Count == 0 || list[list.Count - 1].Id != page.Id) list.Add(page);
        // 太长时只留第一个和最后两个
        var shown = list.Count > 4 ? new List<PageMeta?> { list[0], null, list[list.Count - 2], list[list.Count - 1] } : list.Cast<PageMeta?>().ToList();
        for (var i = 0; i < shown.Count; i++)
        {
            if (i > 0) crumbs.Children.Add(K.Margin(K.Text("/", 13.5, TK.Text3), 2, 0, 2, 0));
            var p = shown[i];
            if (p == null)
            {
                crumbs.Children.Add(K.Text("…", 13.5, TK.Text3));
                continue;
            }
            var b = new Btn { Child = K.Row(5, PageIcon.Make(p.Icon, p.Kind, 15), K.Text(p.DisplayTitle, 13.5, TK.Text2)), Padding = new Thickness(5, 3, 5, 3), CornerRadius = new CornerRadius(4), MaxWidth = 220 };
            var id = p.Id;
            b.Click += () => wb.OpenPage(Ws, id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
            if (MainWindow.Instance?.Sidebar is { } sb) b.ContextMenu = K.Menu(sb.PageMenu(p));
            crumbs.Children.Add(b);
        }
        var right = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
        var state = Editor?.SaveState ?? "saved";
        if (state != "saved") right.Children.Add(K.Margin(K.Text(state switch { "saving" => L.T("win.page.saving"), "offline" => L.T("win.page.savedOffline"), _ => L.T("win.page.saveFailed") }, 12.5, state == "error" ? TK.Danger : TK.Text3), 0, 0, 10, 0));
        else if (Data.Obj("page") is { } pg && pg.Num("updated_at") > 0) right.Children.Add(K.Margin(K.Faint(L.T("page.lastEdited") + " " + Fmt.Relative(pg.Num("updated_at")), 12.5), 0, 0, 10, 0));
        // 协作者头像（§8.3：在线且打开同一页面的人，点头像跳到对方光标）
        if (Editor != null)
            foreach (var peer in Editor.Peers.Take(5))
            {
                var name = peer.Str("name", "?");
                var color = Colors2.Parse(peer.Str("color"), Theme.Accent);
                var av = new Border { Width = 24, Height = 24, CornerRadius = new CornerRadius(12), Background = Theme.BrushOf(color), Margin = new Thickness(-4, 0, 0, 0), BorderThickness = new Thickness(2), Child = K.Center(new TextBlock { Text = name.Substring(0, 1).ToUpperInvariant(), Foreground = Brushes.White, FontSize = 11, FontWeight = FontWeights.SemiBold }), Cursor = Cursors.Hand };
                av.SetResourceReference(Border.BorderBrushProperty, TK.Bg);
                K.Tip(av, name);
                var user = peer.Str("user");
                av.MouseLeftButtonUp += (_, _) => Editor?.JumpToPeer(user);
                right.Children.Add(av);
            }
        var w = Workspaces.Get(Ws);
        if (w != null && (w.IsServer || w.Hosted)) right.Children.Add(K.Margin(K.ToolButton(L.T("page.share"), null, ShowShare), 8, 0, 0, 0));
        right.Children.Add(K.IconButton("comment", L.T("comments.title"), () => MainWindow.Instance?.ToggleRight("comments"), 17, 30));
        right.Children.Add(K.IconButton("panel-right", L.T("win.cmd.toggleRight"), () => MainWindow.Instance?.ToggleRight(), 17, 30));
        right.Children.Add(K.IconButton(store.IsFavorite(PageId) ? "star-filled" : "star", store.IsFavorite(PageId) ? L.T("win.bookmark.remove") : L.T("win.bookmark.add"), ToggleFavorite, 17, 30));
        Btn? more = null;
        more = K.IconButton("more", L.T("common.more"), () => K.ShowMenuBelow(more!, MoreMenu()), 17, 30);
        right.Children.Add(more);
        var g = new Grid { Height = 44, Margin = new Thickness(12, 0, 10, 0) };
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        g.Children.Add(new ScrollViewer { Content = crumbs, HorizontalScrollBarVisibility = ScrollBarVisibility.Hidden, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled, VerticalAlignment = VerticalAlignment.Center });
        Grid.SetColumn(right, 1);
        g.Children.Add(right);
        topBar.Child = g;
    }

    private List<MenuSpec?> MoreMenu()
    {
        var f = Flags;
        var editor = WsStore.RoleAtLeast(Role, "editor");
        return new List<MenuSpec?>
        {
            new(L.T("page.fullWidth"), () => ToggleFlag("full_width"), "full-width", Checked: f.Bool("full_width")),
            new(L.T("page.smallText"), () => ToggleFlag("small_text"), "small-text", Checked: f.Bool("small_text")),
            MenuSpec.Head(L.T("page.font")),
            new(L.T("page.fontDefault"), () => SetFlag("font", "default"), "font", Checked: f.Str("font") is "" or "default"),
            new(L.T("page.fontSerif"), () => SetFlag("font", "serif"), "font", Checked: f.Str("font") == "serif"),
            new(L.T("page.fontMono"), () => SetFlag("font", "mono"), "font", Checked: f.Str("font") == "mono"),
            MenuSpec.Sep,
            new(f.Bool("locked") ? L.T("page.unlock") : L.T("page.lock"), () => ToggleFlag("locked"), f.Bool("locked") ? "unlock" : "lock", Enabled: editor),
            new(L.T("page.history"), ShowHistory, "history"),
            new(L.T("win.find.title"), () => ShowFind(false), "search", "Ctrl+F"),
            new(L.T("editor.addToChat"), AddToChat, "assistant"),
            new(L.T("page.copyLink"), CopyLink, "link"),
            new(L.T("io.export"), ShowExport, "download"),
            new(L.T("io.import"), () => ImportDialog.Show(Ws, PageId), "upload", Enabled: CanEdit),
            new(L.T("win.template.insert"), () => Ui.Run(Templates.InsertIntoActive), "template", Enabled: CanEdit),
            Workspaces.Get(Ws)?.IsVault == true ? new(L.T("win.page.reveal"), RevealInExplorer, "folder") : null,
            CanEdit ? new(L.T("page.duplicate"), Duplicate, "duplicate") : null,
            CanEdit ? new(L.T("page.moveTo"), MoveTo, "move") : null,
            CanEdit ? MenuSpec.Sep : null,
            CanEdit ? new(L.T("page.moveToTrash"), Trash, "trash", Danger: true) : null,
        };
    }

    // ================= 横条 =================

    private void BuildBanners()
    {
        banners.Children.Clear();
        if (Trashed)
            ShowBanner("warning", L.T("page.trashed"), K.Row(6,
                K.Button(L.T("page.restore"), () => Ui.Run(Restore), "undo"),
                WsStore.RoleAtLeast(Role, "editor") ? K.Button(L.T("page.deleteForever"), () => Ui.Run(Purge), null, BtnKind.Danger) : null));
        else if (Flags.Bool("locked")) ShowBanner("lock", L.T("page.locked"), WsStore.RoleAtLeast(Role, "editor") ? K.Link(L.T("page.unlock"), () => ToggleFlag("locked")) : null);
        else if (!WsStore.RoleAtLeast(Role, "editor") && Role.Length > 0) ShowBanner("eye", L.T("page.readOnly"), null);
    }

    public void ShowBanner(string icon, string text, UIElement? action)
    {
        var row = K.Row(10, K.Icon(icon, 16, TK.Text2), K.Grow(K.Text(text, 13.5, TK.Text, wrap: true)), action);
        var b = K.Box(row, TK.BgSoft, 0, TK.Border, new Thickness(20, 8, 16, 8), new Thickness(0, 1, 0, 1));
        var close = K.IconButton("close", L.T("common.close"), () => banners.Children.Remove(b), 13, 24);
        row.Children.Add(close);
        banners.Children.Add(b);
    }

    // ================= 头部：封面、图标、标题、属性 =================

    private FrameworkElement BuildHeader()
    {
        var page = Data!.ObjOrEmpty("page");
        var editable = CanEdit;
        var full = Flags.Bool("full_width");
        var col = new StackPanel();
        var cover = page.Str("cover");
        if (cover.Length > 0) col.Children.Add(Cover(cover, editable));
        var inner = new StackPanel { MaxWidth = full ? double.PositiveInfinity : Theme.ContentWidth, Margin = new Thickness(full ? Theme.FullWidthPadding : 56, 0, full ? Theme.FullWidthPadding : 56, 0) };
        inner.HorizontalAlignment = full ? HorizontalAlignment.Stretch : HorizontalAlignment.Center;
        inner.Width = full ? double.NaN : Theme.ContentWidth;
        var icon = page.Str("icon");
        var top = cover.Length > 0 ? Theme.TitleTopWithCover : Theme.TitleTop;
        if (icon.Length > 0)
        {
            var ib = new Btn { Width = Theme.PageIconSize, Height = Theme.PageIconSize, CornerRadius = new CornerRadius(6), Child = PageIcon.Make(icon, page.Str("kind"), Theme.PageIconSize * 0.9), HorizontalAlignment = HorizontalAlignment.Left, Margin = new Thickness(0, cover.Length > 0 ? -Theme.PageIconSize / 2 : top - 10, 0, 4) };
            ib.Click += () => { if (editable) IconPicker.Show(ib, Ws, SetIcon); };
            inner.Children.Add(ib);
            top = 4;
        }
        // 悬停时显示：添加图标、添加封面、添加评论
        var actions = K.Row(2,
            icon.Length == 0 && editable ? K.ToolButton(L.T("page.addIcon"), "sparkle", () => SetIcon(DefaultIcon())) : null,
            cover.Length == 0 && editable ? K.ToolButton(L.T("page.addCover"), "image", () => SetCover("gradient:1")) : null,
            K.ToolButton(L.T("comments.add"), "comment", () => StartComment(Json.O("page", true))));
        actions.Opacity = 0;
        actions.Margin = new Thickness(-6, top, 0, 4);
        inner.Children.Add(actions);
        titleBox = new TextBox
        {
            Text = page.Str("title"), FontSize = Theme.TitleSize, FontWeight = FontWeights.Bold, TextWrapping = TextWrapping.Wrap, BorderThickness = new Thickness(0),
            Background = Brushes.Transparent, Padding = new Thickness(0), IsReadOnly = !editable, AcceptsReturn = false, Margin = new Thickness(0, 0, 0, 8),
        };
        titleBox.SetResourceReference(TextBox.ForegroundProperty, TK.Text);
        titleBox.SetResourceReference(TextBox.CaretBrushProperty, TK.Text);
        titleBox.SetResourceReference(TextBox.FontFamilyProperty, TK.ContentFont);
        titleBox.Template = TitleTemplate();
        var ph = new TextBlock { Text = L.T("page.untitled"), FontSize = Theme.TitleSize, FontWeight = FontWeights.Bold, IsHitTestVisible = false };
        ph.SetResourceReference(TextBlock.ForegroundProperty, TK.Text3);
        ph.Visibility = titleBox.Text.Length == 0 ? Visibility.Visible : Visibility.Collapsed;
        titleBox.TextChanged += (_, _) =>
        {
            ph.Visibility = titleBox.Text.Length == 0 ? Visibility.Visible : Visibility.Collapsed;
            titleTimer?.Cancel();
            titleTimer = DispatcherTimerLite.After(500, () => Ui.Run(SaveTitle));
        };
        titleBox.PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Enter || e.Key == Key.Down && titleBox.CaretIndex == titleBox.Text.Length)
            {
                e.Handled = true;
                Ui.Run(SaveTitle);
                if (Editor?.Blocks.FirstOrDefault() is { } first && Editor.Panel.ViewOf(BlockLedger.IdOf(first)) is TopBlockView v && v.VisibleLeaves().FirstOrDefault() is { } leaf) leaf.FocusAt(0);
            }
        };
        var titleGrid = new Grid();
        titleGrid.Children.Add(titleBox);
        titleGrid.Children.Add(ph);
        inner.Children.Add(titleGrid);
        // 属性：数据库行的属性表 / 普通页面的属性（§13.1）
        if (page.Str("database_id").Length > 0)
        {
            rowProps = new RowProperties(Ws, Data!, editable, () => Ui.Run(async () =>
            {
                try { Data = await Api.Get(Ws, $"/api/pages/{PageId}"); }
                catch { }
            }));
            inner.Children.Add(rowProps);
        }
        else if (!IsDatabase)
        {
            pageProps = new PagePropertiesView(Ws, PageId, Data!.ObjOrEmpty("props"), editable, props => Ui.Run(async () =>
            {
                try
                {
                    var r = await Api.Patch(Ws, $"/api/pages/{PageId}", Json.O("props", props));
                    if (Data != null && r.Obj("props") is { } p) Data["props"] = p;
                }
                catch (Exception e) { Toast.Error(e); }
            }));
            inner.Children.Add(pageProps);
        }
        col.Children.Add(inner);
        col.MouseEnter += (_, _) => actions.Opacity = 1;
        col.MouseLeave += (_, _) => actions.Opacity = 0;
        col.Margin = new Thickness(0, 0, 0, 6);
        return col;
    }

    private static ControlTemplate? titleTemplate;

    private static ControlTemplate TitleTemplate()
    {
        if (titleTemplate != null) return titleTemplate;
        var t = new ControlTemplate(typeof(TextBox));
        var sv = new FrameworkElementFactory(typeof(ScrollViewer), "PART_ContentHost");
        sv.SetValue(ScrollViewer.FocusableProperty, false);
        sv.SetValue(ScrollViewer.VerticalScrollBarVisibilityProperty, ScrollBarVisibility.Disabled);
        sv.SetValue(ScrollViewer.HorizontalScrollBarVisibilityProperty, ScrollBarVisibility.Disabled);
        t.VisualTree = sv;
        t.Seal();
        titleTemplate = t;
        return t;
    }

    private static string DefaultIcon() => "icon:page";

    private FrameworkElement Cover(string cover, bool editable)
    {
        var host = new Grid { Height = 200 };
        if (cover.StartsWith("gradient:", StringComparison.Ordinal) || cover.StartsWith("#", StringComparison.Ordinal))
        {
            var n = cover.StartsWith("gradient:", StringComparison.Ordinal) && int.TryParse(cover.Substring(9), out var gi) ? gi : 1;
            var pairs = new[] { ("#f6d365", "#fda085"), ("#a1c4fd", "#c2e9fb"), ("#d4fc79", "#96e6a1"), ("#e0c3fc", "#8ec5fc"), ("#fbc2eb", "#a6c1ee"), ("#434343", "#000000"), ("#89f7fe", "#66a6ff"), ("#fdfbfb", "#ebedee") };
            var (c1, c2) = pairs[(Math.Max(1, n) - 1) % pairs.Length];
            host.Background = cover.StartsWith("#", StringComparison.Ordinal) ? Theme.BrushOf(Colors2.Parse(cover)) : new LinearGradientBrush(Colors2.Parse(c1), Colors2.Parse(c2), 30) { MappingMode = BrushMappingMode.RelativeToBoundingBox };
        }
        else
        {
            var img = new Image { Stretch = Stretch.UniformToFill, VerticalAlignment = VerticalAlignment.Center };
            var y = Flags.Num("cover_offset", 0.5);
            img.RenderTransformOrigin = new Point(0.5, y);
            ImageLoader.Load(img, Ws, cover.StartsWith("http", StringComparison.Ordinal) ? cover : cover.StartsWith("file:", StringComparison.Ordinal) || cover.StartsWith("lemon://", StringComparison.Ordinal) ? cover : "file:" + cover, 1600, Editor?.BitmapOwner ?? (object)this);
            host.ClipToBounds = true;
            host.Children.Add(img);
        }
        if (editable)
        {
            Btn? change = null;
            change = K.ToolButton(L.T("page.changeCover"), null, () => CoverPicker.Show(change!, Ws, PageId, SetCover));
            var remove = K.ToolButton(L.T("page.removeCover"), null, () => SetCover(""));
            var bar = K.Box(K.Row(2, change, remove), TK.Elevated, 5, TK.Border, new Thickness(2));
            bar.HorizontalAlignment = HorizontalAlignment.Right;
            bar.VerticalAlignment = VerticalAlignment.Bottom;
            bar.Margin = new Thickness(0, 0, 24, 12);
            bar.Visibility = Visibility.Hidden;
            host.Children.Add(bar);
            host.MouseEnter += (_, _) => bar.Visibility = Visibility.Visible;
            host.MouseLeave += (_, _) => bar.Visibility = Visibility.Hidden;
        }
        return host;
    }

    private async Task SaveTitle()
    {
        titleTimer?.Cancel();
        if (titleBox == null || Data == null) return;
        var t = titleBox.Text;
        if (t == Title) return;
        try
        {
            var r = await Api.Patch(Ws, $"/api/pages/{PageId}", Json.O("title", t));
            if (r.Obj("page") is { } p)
            {
                Data["page"] = p;
                store.Upsert(p);
                wb.UpdateTab(tab, p.Str("title"), p.Str("icon"));
                Current.Notify();
            }
        }
        catch (Exception e) { Toast.Error(e); }
    }

    private void SetIcon(string icon) => Ui.Run(() => Patch(Json.O("icon", icon)));
    private void SetCover(string cover) => Ui.Run(() => Patch(Json.O("cover", cover)));

    private async Task Patch(JObj body)
    {
        try
        {
            var r = await Api.Patch(Ws, $"/api/pages/{PageId}", body);
            if (Data == null) return;
            if (r.Obj("page") is { } p)
            {
                Data["page"] = p;
                store.Upsert(p);
                wb.UpdateTab(tab, p.Str("title"), p.Str("icon"));
            }
            if (r.Obj("flags") is { } f) Data["flags"] = f;
            Rebuild();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    /// <summary>头部或开关变了：保持滚动位置重建</summary>
    private void Rebuild()
    {
        if (Editor != null)
        {
            tab.Scroll = Editor.ScrollOffset;
            Editor.SetEditable(CanEdit);
            Editor.SetFullWidth(Flags.Bool("full_width"));
            Editor.SetHeader(BuildHeader());
            BuildTopBar();
            BuildBanners();
            return;
        }
        Build();
    }

    public void ToggleFlag(string flag) => SetFlag(flag, !Flags.Bool(flag));

    private void SetFlag(string flag, object value)
    {
        var f = Flags.Clone();
        f[flag] = value;
        Ui.Run(() => Patch(Json.O("flags", f)));
    }

    // ================= 实时 =================

    private void OnPageMeta(JObj d)
    {
        var meta = d.Obj("meta");
        if (meta == null || meta.Str("id") != PageId || Data == null) return;
        var page = Data.ObjOrEmpty("page");
        var titleChanged = page.Str("title") != meta.Str("title");
        foreach (var k in new[] { "title", "icon", "updated_at", "trashed_at", "cover" }) if (meta.Has(k)) page[k] = meta[k];
        if (titleChanged && titleBox != null && !titleBox.IsKeyboardFocusWithin) titleBox.Text = meta.Str("title");
        wb.UpdateTab(tab, meta.Str("title"), meta.Str("icon"));
        Ui.Coalesce(topBar, BuildTopBar);
    }

    /// <summary>外部编辑器改了这个页面的文件（§7.3）：重新载入并提示</summary>
    private void OnExternal(JObj p)
    {
        if (!p.ArrOrEmpty("pages").Strs().Contains(PageId)) return;
        if (Editor?.Dirty == true) ShowBanner("warning", L.T("win.page.externalConflict"), K.Link(L.T("page.history"), ShowHistory));
        Reload();
        Ui.After(300, () => ShowBanner("refresh", L.T("win.page.reloadedFromDisk"), null));
    }

    public void OnContentChanged() => Ui.Coalesce(Current, Current.Notify, System.Windows.Threading.DispatcherPriority.ContextIdle);

    public void OnFocusBlock(string blockId)
    {
        if (!ReferenceEquals(wb.ActivePage, this)) return;
        MainWindow.Instance?.Right.OnFocusBlock(blockId);
    }

    // ================= 操作 =================

    public void ShowFind(bool replace) => find.Open(replace);
    public void ShowHistory() => HistoryDialog.Show(Ws, PageId, Reload);
    public void ShowShare() => ShareDialog.Show(Ws, PageId);
    public void ShowExport() => ExportDialog.Show(Ws, PageId);
    public void CopyLink() => PageActions.CopyLink(Ws, PageId);

    public void ToggleFavorite() => Ui.Run(async () =>
    {
        try
        {
            await store.SetFavorite(PageId, !store.IsFavorite(PageId));
            BuildTopBar();
        }
        catch (Exception e) { Toast.Error(e); }
    });

    public void Duplicate() => Ui.Run(async () =>
    {
        try
        {
            var m = await store.DuplicatePage(PageId);
            wb.OpenPage(Ws, m.Id);
        }
        catch (Exception e) { Toast.Error(e); }
    });

    public void MoveTo() => MovePageDialog.Show(Ws, PageId);
    public void Trash() => Ui.Run(() => PageActions.Trash(Ws, PageId));
    public void RevealInExplorer() => Core.Fire("ws.reveal", Json.O("ws", Ws, "page_id", PageId));

    public void AddToChat() => MainWindow.Instance?.Agent.AddRef(Json.O("kind", IsDatabase ? "database" : "page", "id", PageId, "title", Title, "icon", Data?.Obj("page")?.Str("icon") ?? ""));

    public void RevealBlock(string blockId) => Editor?.Reveal(blockId);

    /// <summary>开始一条评论：带 block / leaf / from / to / quote 是段落批注，page=true 是页面讨论</summary>
    public void StartComment(JObj draft)
    {
        draft["page_id"] = PageId;
        MainWindow.Instance?.SetRightVisible(true, "comments");
        MainWindow.Instance?.Right.StartCommentDraft(draft);
    }

    /// <summary>评论面板新建了批注线程：在正文里打上标记</summary>
    public void ApplyComment(JObj draft, string threadId) => Editor?.ApplyComment(draft, threadId);

    private async Task Restore()
    {
        try
        {
            await Api.Post(Ws, $"/api/pages/{PageId}/restore");
            await store.LoadTree(SpaceId, true);
            Reload();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    private async Task Purge()
    {
        if (!Dialogs.Confirm(L.T("page.deleteForever"), L.T("trash.confirmDelete"), L.T("page.deleteForever"), true)) return;
        try
        {
            await Api.Delete(Ws, $"/api/trash/{PageId}");
            wb.CloseActive();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    // ================= ITabView =================

    public void Save(TabState state)
    {
        if (Editor != null)
        {
            state.Scroll = Editor.ScrollOffset;
            state.Sel = Editor.CurrentSel();
        }
    }

    public void FocusContent()
    {
        if (Editor?.FocusLeaf is { } l) l.FocusAt(l.Selection.Head);
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        cts.Cancel();
        if (titleTimer != null && titleBox != null && titleBox.Text != Title) Ui.Run(SaveTitle);
        titleTimer?.Cancel();
        Live.Remove(this);
        foreach (var s in subs) s.Dispose();
        subs.Clear();
        find.Dispose();
        DisposeContent();
        ImageLoader.ReleaseOwner(this);
        counted.Dispose();
        Current.Notify();
    }

    /// <summary>退出前：所有页面立即提交</summary>
    public static void FlushAll()
    {
        foreach (var p in Live.ToList())
        {
            if (p.Editor == null) continue;
            try { Ui.Wait(p.Editor.Flush(), 5000); }
            catch (Exception e) { Log.Error("退出前提交失败：" + e.Message); }
        }
    }
}

/// <summary>查找替换条（Ctrl+F / Ctrl+H，客户端专属）：区分大小写、上一个下一个、替换、全部替换</summary>
internal sealed class FindBar : Border, IDisposable
{
    private readonly PageView page;
    private readonly Field query = new("", "");
    private readonly Field replace = new("", "");
    private readonly TextBlock count = K.Faint("");
    private readonly CheckBox matchCase;
    private readonly Flex replaceRow;
    private List<(string Block, int Leaf, int From, int To)> matches = new();
    private int current = -1;

    public FindBar(PageView page)
    {
        this.page = page;
        Visibility = Visibility.Collapsed;
        query.Placeholder = L.T("win.find.placeholder");
        replace.Placeholder = L.T("win.find.replaceWith");
        matchCase = K.Check(L.T("win.find.matchCase"), false, _ => Run());
        query.Changed += _ => Run();
        query.Submitted += () => Step(1);
        query.Escaped += Close;
        replace.Escaped += Close;
        query.Box.PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Enter && Keyboard.Modifiers.HasFlag(ModifierKeys.Shift)) { Step(-1); e.Handled = true; }
        };
        query.Width = 240;
        replace.Width = 240;
        var findRow = K.Row(6, K.Icon("search", 15, TK.Text3), query, count, K.IconButton("arrow-up", L.T("win.find.prev"), () => Step(-1), 15, 26), K.IconButton("arrow-down", L.T("win.find.next"), () => Step(1), 15, 26), matchCase, K.Spacer(), K.IconButton("close", L.T("common.close"), Close, 14, 26));
        replaceRow = K.Row(6, K.Gap(15), replace, K.Button(L.T("win.find.replaceOne"), () => DoReplace(false)), K.Button(L.T("win.find.replaceAll"), () => DoReplace(true)));
        Child = K.Col(6, findRow, replaceRow);
        Padding = new Thickness(16, 6, 12, 6);
        BorderThickness = new Thickness(0, 0, 0, 1);
        SetResourceReference(BorderBrushProperty, TK.Border);
        SetResourceReference(BackgroundProperty, TK.BgSoft);
    }

    public void Open(bool withReplace)
    {
        Visibility = Visibility.Visible;
        replaceRow.Visibility = withReplace && page.CanEdit ? Visibility.Visible : Visibility.Collapsed;
        query.FocusInput();
        Run();
    }

    private void Close()
    {
        Visibility = Visibility.Collapsed;
        matches.Clear();
        page.Editor?.HighlightMatches(matches, -1);
        page.FocusContent();
    }

    private void Run()
    {
        if (page.Editor == null) return;
        matches = page.Editor.FindAll(query.Text, matchCase.IsChecked == true);
        current = matches.Count > 0 ? 0 : -1;
        Show();
    }

    private void Step(int d)
    {
        if (matches.Count == 0) return;
        current = (current + d + matches.Count) % matches.Count;
        Show();
    }

    private void Show()
    {
        count.Text = query.Text.Length == 0 ? "" : matches.Count == 0 ? L.T("win.find.none") : $"{current + 1}/{matches.Count}";
        if (page.Editor == null) return;
        if (current >= 0) page.Editor.GoToMatch(matches[current]);
        page.Editor.HighlightMatches(matches, current);
        query.Box.Focus();
    }

    private void DoReplace(bool all)
    {
        if (page.Editor == null || matches.Count == 0) return;
        var n = page.Editor.Replace(all ? matches : new List<(string, int, int, int)> { matches[Math.Max(0, current)] }, replace.Text);
        if (all) Toast.Success(L.T("win.find.replaced", "n", n));
        Run();
    }

    public void Dispose()
    {
        matches.Clear();
    }
}
