using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>页面级动作（侧栏、命令面板、页面菜单共用）</summary>
internal static class PageActions
{
    /// <summary>
    /// 新建页面：parentId 为 null 时按仓库设置 new_note_location（§6.7：root / current 当前页面的子页面 / folder 指定文件夹页），
    /// 云端工作区放到空间根（同网页版侧栏的「新建页面」）
    /// </summary>
    public static async Task NewPage(string? parentId = null, string? spaceId = null, bool newTab = false)
    {
        var ws = Workspaces.ActiveId;
        if (ws.Length == 0) return;
        var store = Workspaces.Store(ws);
        if (!store.LoggedIn) return;
        var parent = parentId;
        if (parent == null)
        {
            parent = "";
            if (Workspaces.Active?.IsVault == true)
            {
                try
                {
                    var vs = await Core.Obj("vault.settings.get", Json.O("ws", ws));
                    var s = vs.Obj("settings") ?? vs;
                    switch (s.Str("new_note_location", "current"))
                    {
                        case "current":
                            parent = MainWindow.Instance?.Workbench.ActivePage?.PageId ?? "";
                            break;
                        case "folder":
                            var folder = s.Str("new_note_folder");
                            parent = store.Pages.Values.FirstOrDefault(p => !p.Trashed && p.Title == folder && p.ParentId.Length == 0)?.Id ?? "";
                            break;
                    }
                }
                catch { }
            }
        }
        try
        {
            var p = await store.CreatePage(spaceId ?? store.CurrentSpaceId, parent);
            MainWindow.Instance?.Workbench.OpenPage(ws, p.Id, newTab);
        }
        catch (Exception e) { Toast.Error(e); }
    }

    /// <summary>页面链接：lemon://page/&lt;id&gt;（粘贴回编辑器即页面提及；云端工作区另给网页地址）</summary>
    public static void CopyLink(string ws, string pageId)
    {
        var w = Workspaces.Get(ws);
        var text = w?.IsServer == true && w.Url.Length > 0 ? w.Url.TrimEnd('/') + "/p/" + pageId : "lemon://page/" + pageId;
        Clipboard2.SetText(text);
        Toast.Success(L.T("common.copied"));
    }

    public static async Task Rename(string ws, string pageId)
    {
        var store = Workspaces.Store(ws);
        var cur = store.Page(pageId)?.Title ?? "";
        var name = Dialogs.Prompt(L.T("common.rename"), "", cur);
        if (name == null || name == cur) return;
        try
        {
            var r = await Api.Patch(ws, $"/api/pages/{pageId}", Json.O("title", name));
            if (r.Obj("page") is { } p) store.Upsert(p);
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public static async Task Trash(string ws, string pageId)
    {
        var store = Workspaces.Store(ws);
        var title = store.Page(pageId)?.DisplayTitle ?? L.T("common.untitled");
        if (!Dialogs.Confirm(L.T("page.moveToTrash"), title, L.T("page.moveToTrash"), true)) return;
        try
        {
            await store.TrashPage(pageId);
            var wb = MainWindow.Instance?.Workbench;
            if (wb != null)
                foreach (var g in wb.Groups().ToList())
                    foreach (var t in g.Tabs.Where(t => t.Kind == "page" && t.Target == pageId).ToList()) wb.CloseTab(g, t);
        }
        catch (Exception e) { Toast.Error(e); }
    }
}

/// <summary>日记（§13.6）：打开今天的日记、上一篇 / 下一篇；启动时可自动打开。接口 POST /api/daily {space, date?, direction?, tz}（不存在则按模板建，tz 用 IANA 名）</summary>
internal static class Daily
{
    public static Task OpenToday() => Open(DateTime.Today);

    public static async Task Open(DateTime date, string direction = "")
    {
        var ws = Workspaces.ActiveId;
        var store = Workspaces.ActiveStore;
        if (store == null || !store.LoggedIn) return;
        try
        {
            var body = Json.O("space", store.CurrentSpaceId, "date", date.ToString("yyyy-MM-dd"), "tz", TimeZones.LocalIana());
            if (direction.Length > 0) body["direction"] = direction;
            var r = await Api.Post(ws, "/api/daily", body);
            var page = r.Obj("page") ?? r.Obj("meta") ?? r;
            store.Upsert(page);
            MainWindow.Instance?.Workbench.OpenPage(ws, page.Str("id"));
        }
        catch (CoreError e) when (e.Status == 404 || e.Code is "http_404" or "not_found")
        {
            Toast.Error(L.T("win.daily.unsupported"));
        }
        catch (Exception e) { Toast.Error(e); }
    }

    /// <summary>当前页面是日记时，打开前一天 / 后一天（日期从标题里认 yyyy-MM-dd，认不出就以今天为准）</summary>
    public static async Task OpenAdjacent(int delta)
    {
        var title = MainWindow.Instance?.Workbench.ActivePage?.Title ?? "";
        var m = System.Text.RegularExpressions.Regex.Match(title, @"(\d{4})[-./年](\d{1,2})[-./月](\d{1,2})");
        var d = DateTime.Today;
        if (m.Success && DateTime.TryParse($"{m.Groups[1].Value}-{m.Groups[2].Value}-{m.Groups[3].Value}", out var parsed)) d = parsed;
        // 核心按标题解析日期找最近的一篇（§13.7.1 direction），没有时回 404
        await Open(d, delta < 0 ? "prev" : "next");
    }

    /// <summary>日记设置 open_on_start 开着时，启动后打开今天的日记（GET /api/daily/settings?space=，§15.1）</summary>
    public static async Task OpenOnStartIfConfigured()
    {
        var store = Workspaces.ActiveStore;
        if (store == null || !store.LoggedIn || Settings.StartupOpen == "daily") return;
        try
        {
            var r = await Api.Get(Workspaces.ActiveId, "/api/daily/settings", Json.O("space", store.CurrentSpaceId));
            if ((r.Obj("settings") ?? r).Bool("open_on_start")) await OpenToday();
        }
        catch (Exception e) { Log.Info("读日记设置失败：" + e.Message); }
    }
}

/// <summary>模板（§13.6）：插入模板到当前页面、从模板新建页面。接口 GET /api/templates?space=、POST /api/templates/apply {page, template}</summary>
internal static class Templates
{
    private static async Task<JObj?> Pick()
    {
        var ws = Workspaces.ActiveId;
        var store = Workspaces.ActiveStore;
        if (store == null) return null;
        List<JObj> list;
        try { list = (await Api.Get(ws, "/api/templates", Json.O("space", store.CurrentSpaceId))).ArrOrEmpty("templates").Objs().ToList(); }
        catch (Exception e)
        {
            Toast.Error(e);
            return null;
        }
        if (list.Count == 0)
        {
            Toast.Info(L.T("win.template.none"));
            return null;
        }
        return PickerDialog.Show(L.T("win.template.pick"), list.Select(t => (t, t.Str("title", L.T("common.untitled")), t.Str("icon"))).ToList());
    }

    public static async Task InsertIntoActive()
    {
        var page = MainWindow.Instance?.Workbench.ActivePage;
        if (page == null || !page.CanEdit) return;
        var t = await Pick();
        if (t == null) return;
        try
        {
            if (page.Editor != null) await page.Editor.Flush();
            await Api.Post(page.Ws, "/api/templates/apply", Json.O("page", page.PageId, "template", t.Str("id"), "mode", "append", "tz", TimeZones.LocalIana()));
            page.Reload();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public static async Task NewPageFromTemplate()
    {
        var t = await Pick();
        var store = Workspaces.ActiveStore;
        if (t == null || store == null) return;
        try
        {
            string id;
            try
            {
                var r = await Api.Post(store.Ws, "/api/templates/apply", Json.O("template", t.Str("id"), "new_page", Json.O("space_id", store.CurrentSpaceId, "parent_id", "", "title", ""), "tz", TimeZones.LocalIana()));
                id = r.Obj("page")?.Str("id") ?? r.Str("page_id");
                if (id.Length == 0) throw new CoreError("http_404", "");
                await store.LoadTree(store.CurrentSpaceId, true);
            }
            catch (CoreError e) when (e.Status == 404 || e.Code == "http_404")
            {
                id = (await store.CreatePage(store.CurrentSpaceId, "", "", "", false, t.Str("id"))).Id;
            }
            MainWindow.Instance?.Workbench.OpenPage(store.Ws, id);
        }
        catch (Exception e) { Toast.Error(e); }
    }
}

/// <summary>
/// 浮动的搜索列表窗口（快速切换、命令面板、模板选择共用）：输入框 + 结果列表，上下选、回车确定、Esc 关；
/// 无边框置顶小窗，点到外面就关。
/// </summary>
internal sealed class FloatingList : Dialog
{
    public readonly Field Input;
    public readonly StackPanel Items = new();
    private readonly List<(Btn Row, Action<ModifierKeys> Run)> rows = new();
    private int index;
    private readonly ScrollViewer sv;

    public FloatingList(string placeholder, double width = 620) : base("", width)
    {
        HideFooter();
        Input = new Field("", placeholder, fontSize: 16);
        Input.Box.BorderThickness = new Thickness(0);
        Input.Box.Background = System.Windows.Media.Brushes.Transparent;
        Input.Height = 40;
        sv = new ScrollViewer { Content = Items, MaxHeight = 420, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Focusable = false };
        SetBody(K.Col(6, Input, K.HLine(), sv));
        Body.Padding = new Thickness(10, 0, 10, 10);
        WindowStartupLocation = WindowStartupLocation.Manual;
        Loaded += (_, _) =>
        {
            if (Owner != null)
            {
                Left = Owner.Left + (Owner.ActualWidth - ActualWidth) / 2;
                Top = Owner.Top + Math.Min(140, Owner.ActualHeight * 0.15);
            }
            Input.FocusInput();
        };
        Deactivated += (_, _) => { try { Close(); } catch { } };
        Input.Box.PreviewKeyDown += (_, e) =>
        {
            switch (e.Key)
            {
                case Key.Down: Move(1); e.Handled = true; break;
                case Key.Up: Move(-1); e.Handled = true; break;
                case Key.Enter:
                    e.Handled = true;
                    if (index >= 0 && index < rows.Count)
                    {
                        var run = rows[index].Run;
                        var mods = Keyboard.Modifiers;
                        Close();
                        run(mods);
                    }
                    else EnterWithoutSelection?.Invoke(Keyboard.Modifiers);
                    break;
            }
        };
    }

    public Action<ModifierKeys>? EnterWithoutSelection;

    public void Clear()
    {
        Items.Children.Clear();
        rows.Clear();
        index = 0;
    }

    public void Header(string text) => Items.Children.Add(K.Margin(K.Text(text, 12, TK.Text3, FontWeights.Medium), 8, 8, 8, 2));

    public void Add(FrameworkElement icon, string title, string? sub, string? right, Action<ModifierKeys> run)
    {
        var b = new Btn { Child = K.Row(10, icon, K.Grow(K.Col(0, K.Text(title, 14), sub is { Length: > 0 } ? K.Faint(sub, 12) : null)), right != null ? K.Faint(right, 12) : null), Padding = new Thickness(8, 5, 8, 5), CornerRadius = new CornerRadius(5), ActiveKey = TK.Hover, MinHeight = 34 };
        b.Click += () =>
        {
            var mods = Keyboard.Modifiers;
            Close();
            run(mods);
        };
        rows.Add((b, run));
        Items.Children.Add(b);
        if (rows.Count == 1) Highlight();
    }

    private void Move(int d)
    {
        if (rows.Count == 0) return;
        index = (index + d + rows.Count) % rows.Count;
        Highlight();
    }

    private void Highlight()
    {
        for (var i = 0; i < rows.Count; i++) rows[i].Row.Active = i == index;
        if (index >= 0 && index < rows.Count) rows[index].Row.BringIntoView();
    }

    public void ShowFloating()
    {
        if (Dialog.Suppress) return;
        Show();
    }
}

/// <summary>快速切换（Ctrl+O，§13.5）：模糊匹配标题、别名、路径（拼音首字母也能匹配中文标题，由核心 search mode=titles 做），最近打开的排前；
/// 回车打开、Ctrl+回车新标签打开、Shift+回车不存在则新建</summary>
internal static class QuickSwitcher
{
    public static void Show()
    {
        var ws = Workspaces.ActiveId;
        var store = Workspaces.ActiveStore;
        if (store == null || !store.LoggedIn) return;
        var f = new FloatingList(L.T("win.quick.placeholder"));
        var seq = 0;
        async Task Search()
        {
            var my = ++seq;
            var q = f.Input.Text.Trim();
            List<PageMeta> pages;
            try
            {
                var r = q.Length == 0 ? await Api.Get(ws, "/api/recent") : await Api.Get(ws, "/api/search", Json.O("mode", "titles", "q", q, "limit", "30"));
                pages = r.ArrOrEmpty("pages").Objs().Concat(r.ArrOrEmpty("results").Objs()).Select(o => PageMeta.From(o.Obj("meta") ?? o.Obj("page") ?? o)).Where(p => p.Id.Length > 0).ToList();
            }
            catch
            {
                pages = store.Pages.Values.Where(p => !p.Trashed && Fuzzy.Score(q, p.Title) > 0).OrderByDescending(p => Fuzzy.Score(q, p.Title)).Take(30).ToList();
            }
            if (my != seq) return;
            f.Clear();
            if (q.Length == 0) f.Header(L.T("nav.recent"));
            foreach (var p in pages.Take(30))
            {
                var id = p.Id;
                var path = string.Join(" / ", store.PathTo(id).Select(x => x.DisplayTitle).Take(Math.Max(0, store.PathTo(id).Count - 1)));
                f.Add(PageIcon.Make(p.Icon, p.Kind, 18), p.DisplayTitle, path, null, mods => MainWindow.Instance?.Workbench.OpenPage(ws, id, mods.HasFlag(ModifierKeys.Control)));
            }
            if (q.Length > 0) f.Add(K.Icon("plus", 18, TK.Text2), L.T("win.editor.newPageNamed", "title", q), null, "Shift+Enter", mods => Ui.Run(() => Create(q, mods.HasFlag(ModifierKeys.Control))));
        }
        f.Input.Changed += _ => Ui.Run(Search);
        f.EnterWithoutSelection = mods =>
        {
            var q = f.Input.Text.Trim();
            f.Close();
            if (q.Length > 0) Ui.Run(() => Create(q, mods.HasFlag(ModifierKeys.Control)));
        };
        f.Input.Box.PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Enter && Keyboard.Modifiers.HasFlag(ModifierKeys.Shift))
            {
                e.Handled = true;
                var q = f.Input.Text.Trim();
                f.Close();
                if (q.Length > 0) Ui.Run(() => Create(q, Keyboard.Modifiers.HasFlag(ModifierKeys.Control)));
            }
        };
        Ui.Run(Search);
        f.ShowFloating();
    }

    private static async Task Create(string title, bool newTab)
    {
        var store = Workspaces.ActiveStore;
        if (store == null) return;
        try
        {
            var p = await store.CreatePage(store.CurrentSpaceId, "", title);
            MainWindow.Instance?.Workbench.OpenPage(store.Ws, p.Id, newTab);
        }
        catch (Exception e) { Toast.Error(e); }
    }
}

/// <summary>命令面板（Ctrl+P，§13.5）：全部命令，模糊搜索，最近用过的排前，显示快捷键</summary>
internal static class CommandPalette
{
    public static void Show()
    {
        var f = new FloatingList(L.T("win.cmd.palettePlaceholder"), 560);
        void Render()
        {
            f.Clear();
            var q = f.Input.Text.Trim();
            var list = AppCommands.All.Where(c => c.Enabled == null || c.Enabled()).Select(c => (c, s: Fuzzy.Score(q, c.Name + " " + c.Id))).Where(x => x.s > 0)
                .OrderBy(x => q.Length == 0 ? AppCommands.RecentRank(x.c.Id) : 0).ThenByDescending(x => x.s).ThenBy(x => x.c.Name).Take(60);
            foreach (var (c, _) in list)
            {
                var id = c.Id;
                f.Add(K.Icon("terminal", 16, TK.Text3), c.Name, null, c.Gesture.Length > 0 ? c.Gesture : null, _ => AppCommands.Execute(id));
            }
        }
        f.Input.Changed += _ => Render();
        Render();
        f.ShowFloating();
    }
}

/// <summary>从列表里选一项的模态对话框（模板选择等）</summary>
internal static class PickerDialog
{
    public static T? Show<T>(string title, List<(T Value, string Label, string Icon)> items) where T : class
    {
        if (Dialog.Suppress) return null;
        var d = new Dialog(title, 460);
        T? result = null;
        var search = new Field("", L.T("common.search"));
        var col = new StackPanel();
        void Render()
        {
            col.Children.Clear();
            foreach (var (v, label, icon) in items.Where(x => Fuzzy.Score(search.Text, x.Label) > 0))
            {
                var b = new Btn { Child = K.Row(8, PageIcon.Make(icon, "page", 17), K.Text(label, 14)), Padding = new Thickness(8, 6, 8, 6), CornerRadius = new CornerRadius(5) };
                var val = v;
                b.Click += () =>
                {
                    result = val;
                    d.Accept();
                };
                col.Children.Add(b);
            }
        }
        search.Changed += _ => Render();
        Render();
        d.SetBody(K.Col(8, search, new ScrollViewer { Content = col, MaxHeight = 380, VerticalScrollBarVisibility = ScrollBarVisibility.Auto }));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.Loaded += (_, _) => search.FocusInput();
        d.ShowModal();
        return result;
    }
}
