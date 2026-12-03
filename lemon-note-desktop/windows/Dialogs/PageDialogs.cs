using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>历史版本（网页版 HistoryPanel.vue）：左侧版本列表（时间、原因、人），右侧只读预览，恢复前确认</summary>
internal static class HistoryDialog
{
    public static void Show(string ws, string pageId, Action onRestored)
    {
        var d = new Dialog(L.T("history.title"), 920, 620, resizable: true);
        var list = new StackPanel();
        var preview = new StackPanel { Margin = new Thickness(20, 12, 20, 12) };
        var sel = "";
        Btn? restore = null;
        var store = Workspaces.Store(ws);
        var g = new Grid();
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(260) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        var left = K.Box(K.Scroll(list), TK.BgSoft, 0, TK.Border, new Thickness(4), new Thickness(0, 0, 1, 0));
        g.Children.Add(left);
        var right = K.Scroll(preview);
        Grid.SetColumn(right, 1);
        g.Children.Add(right);
        d.SetBody(g);
        d.Body.Padding = new Thickness(0);
        d.AddButton(L.T("common.close"), d.Cancel);
        restore = d.AddButton(L.T("history.restore"), () => Ui.Run(async () =>
        {
            if (sel.Length == 0) return;
            if (!Dialogs.Confirm(L.T("history.restore"), L.T("win.dlg.historyRestoreConfirm"), L.T("history.restore"))) return;
            try
            {
                await Api.Post(ws, $"/api/pages/{pageId}/versions/{sel}/restore");
                Toast.Success(L.T("history.restored"));
                d.Accept();
                onRestored();
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Primary);
        restore.IsEnabled = false;
        async Task Pick(string id)
        {
            sel = id;
            restore!.IsEnabled = true;
            preview.Children.Clear();
            preview.Children.Add(K.Spin());
            try
            {
                var r = await Api.Get(ws, $"/api/pages/{pageId}/versions/{id}");
                preview.Children.Clear();
                var v = r.Obj("version") ?? r;
                var title = v.Str("title", r.Obj("page")?.Str("title") ?? "");
                preview.Children.Add(K.Title(title.Length > 0 ? title : L.T("common.untitled"), 24));
                var blocks = (v.Arr("blocks") ?? r.ArrOrEmpty("blocks")).Objs().Select(b => b.Obj("data") ?? b).ToList();
                foreach (var b in blocks) preview.Children.Add(ReadOnlyBlock(b));
                if (blocks.Count == 0) preview.Children.Add(K.Faint(L.T("common.none")));
            }
            catch (Exception e)
            {
                preview.Children.Clear();
                preview.Children.Add(K.Error(Errors.Text(e)));
            }
        }
        d.Loaded += (_, _) => Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Get(ws, $"/api/pages/{pageId}/versions");
                var versions = r.ArrOrEmpty("versions").Objs().ToList();
                if (versions.Count == 0) list.Children.Add(K.Margin(K.Faint(L.T("history.empty")), 12));
                foreach (var v in versions)
                {
                    var reason = v.Str("reason", "auto");
                    var reasonText = L.Has("history.reasons." + reason) ? L.T("history.reasons." + reason) : reason;
                    var b = DK.Row(K.Col(2, K.Text(Fmt.Date(v.Num("created_at"), true), 13.5, TK.Text), K.Faint(reasonText + " · " + store.UserName(v.Str("created_by")), 12)));
                    var id = v.Str("id");
                    b.Click += () =>
                    {
                        foreach (var c in list.Children.OfType<Btn>()) DK.Mark(c, false);
                        DK.Mark(b, true);
                        Ui.Run(() => Pick(id));
                    };
                    list.Children.Add(b);
                }
            }
            catch (Exception e) { list.Children.Add(K.Margin(K.Error(Errors.Text(e)), 12)); }
        });
        d.ShowModal();
    }

    /// <summary>只读的块（历史预览、对比）：文字按块类型给字号，图等显示类型名</summary>
    public static FrameworkElement ReadOnlyBlock(JObj b)
    {
        var type = b.Str("type");
        var text = Leaves.ReadableText(b);
        var size = type == "heading" ? (b.Obj("attrs")?.Int("level", 1) ?? 1) switch { 1 => 24.0, 2 => 20.0, _ => 17.0 } : 14.5;
        if (text.Length == 0 && !Leaves.IsTextBlock(type)) text = "[" + (L.Has("editor." + type) ? L.T("editor." + type) : type) + "]";
        var t = K.Text(text, size, Leaves.IsTextBlock(type) || type.EndsWith("List", StringComparison.Ordinal) ? TK.Text : TK.Text3, type == "heading" ? FontWeights.SemiBold : FontWeights.Normal, wrap: true, mono: type == "codeBlock");
        t.Margin = new Thickness(0, type == "heading" ? 12 : 3, 0, 3);
        return t;
    }
}

/// <summary>导出（网页版 ExportDialog.vue）：Markdown / HTML、含子页面；接口取到后保存到用户选的位置</summary>
internal static class ExportDialog
{
    public static void Show(string ws, string pageId)
    {
        var d = new Dialog(L.T("io.exportTitle"), 460);
        var format = new Segmented(new[] { ("md", "Markdown"), ("html", "HTML") }, "md");
        var children = K.Check(L.T("io.includeChildren"), true);
        d.SetBody(K.Col(12, K.FormRow(L.T("io.format"), K.Left(format), labelWidth: 90), K.Row(4, children, K.Info(L.T("io.exportTip")))));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("io.download"), () => Ui.Run(async () =>
        {
            var title = Workspaces.Store(ws).Page(pageId)?.DisplayTitle ?? "page";
            var ext = format.Value == "html" ? ".html" : ".md";
            var path = Pickers.SaveFile(L.T("io.exportTitle"), Safe(title) + (children.IsChecked == true ? ".zip" : ext), "*.*|*.*", d);
            if (path == null) return;
            try
            {
                // 核心把响应体流式写到本机文件夹（api.save {ws, path, query, to, name} → {path, size}）；核心没有这个方法时退回取文本写文件
                // 保存对话框里已经确认覆盖：先删掉旧文件，免得核心按重名另存为「 (2)」
                if (File.Exists(path)) File.Delete(path);
                try
                {
                    var r = await Core.Obj("api.save", Json.O("ws", ws, "path", $"/api/pages/{pageId}/export", "query", Json.O("format", format.Value, "children", children.IsChecked == true ? "1" : "0"),
                        "to", IOPath.GetDirectoryName(path), "name", IOPath.GetFileName(path)));
                    if (r.Str("path").Length > 0) path = r.Str("path");
                }
                catch (CoreError e) when (e.Code is "not_implemented" or "unsupported")
                {
                    var r = await Api.Raw(ws, "GET", $"/api/pages/{pageId}/export", null, Json.O("format", format.Value, "children", "0"));
                    File.WriteAllText(path, r as string ?? Json.Stringify(r), new System.Text.UTF8Encoding(false));
                }
                Toast.Success(L.T("common.saved"));
                d.Accept();
                Shell.Reveal(path);
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Primary);
        d.ShowModal();
    }

    private static string Safe(string s)
    {
        foreach (var c in IOPath.GetInvalidFileNameChars()) s = s.Replace(c, '_');
        return s.Length > 80 ? s.Substring(0, 80) : s;
    }
}

/// <summary>
/// 导入（§7.8、网页版 ImportDialog.vue）：Obsidian 库 / Notion 导出包 / Markdown / CSV，来源直接选本机路径（不走上传），
/// import.start 起后台任务，进度走 ws.task 事件（Tasks 统一显示），可以关窗口在后台继续。Notion API 导入走服务器接口。
/// </summary>
internal static class ImportDialog
{
    public static void Show(string ws, string? parentId)
    {
        if (ws.Length == 0) return;
        var d = new Dialog(L.T("io.importTitle"), 560);
        var kind = "obsidian";
        var path = new Field("", L.T("win.dlg.importPath"));
        var token = new PasswordField(L.T("io.token"));
        var root = new Field("", L.T("io.rootPagePh"));
        var store = Workspaces.Store(ws);
        var target = parentId ?? "";
        var targetText = K.Text(target.Length == 0 ? L.T("io.spaceRoot") : store.Page(target)?.DisplayTitle ?? target, 13.5);
        var tip = K.Text("", 12.5, TK.Text2, wrap: true);
        var pathRow = new Flex { Horizontal = true, Spacing = 6 };
        var browse = K.Button(L.T("win.dlg.browse"), () =>
        {
            var p = kind is "obsidian" or "markdown" ? Pickers.Folder(L.T("io.source"), null, d) ?? Pickers.OpenFile(L.T("io.source"), "*.zip;*.md|*.zip;*.md", d)
                : Pickers.OpenFile(L.T("io.source"), kind == "csv" ? "CSV|*.csv" : "ZIP|*.zip", d);
            if (p != null) path.Text = p;
        });
        pathRow.Children.Add(K.Grow(path));
        pathRow.Children.Add(browse);
        var apiRows = K.Col(8, K.FormRow(L.T("io.token"), token, labelWidth: 110), K.FormRow(L.T("io.rootPage"), root, L.T("io.tips.rootPage"), labelWidth: 110));
        void Render()
        {
            tip.Text = L.T("io.tips." + kind);
            pathRow.Visibility = kind == "notion_api" ? Visibility.Collapsed : Visibility.Visible;
            apiRows.Visibility = kind == "notion_api" ? Visibility.Visible : Visibility.Collapsed;
        }
        var choices = DK.Choices(new (string, string, string, string?)[]
        {
            ("obsidian", "folder", L.T("io.sources.obsidian"), null), ("notion_zip", "archive", L.T("io.sources.notion_zip"), null),
            ("notion_api", "plug", L.T("io.sources.notion_api"), null), ("markdown", "markdown", L.T("io.sources.markdown"), null), ("csv", "table", L.T("io.sources.csv"), null),
        }, kind, v => { kind = v; Render(); });
        var pickTarget = K.Link(L.T("win.dlg.change"), () =>
        {
            var picked = PagePicker.Pick(ws, L.T("io.target"), allowRoot: true);
            if (picked == null) return;
            target = picked;
            targetText.Text = target.Length == 0 ? L.T("io.spaceRoot") : store.Page(target)?.DisplayTitle ?? target;
        });
        d.SetBody(K.Col(12, K.Text(L.T("io.source"), 13, TK.Text2), choices, tip, pathRow, apiRows, K.FormRow(L.T("io.target"), K.Row(8, targetText, pickTarget), labelWidth: 90)));
        Render();
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("io.start"), () => Ui.Run(async () =>
        {
            d.ClearError();
            try
            {
                if (kind == "notion_api")
                {
                    var r = await Api.Post(ws, "/api/import/notion-api", Json.O("token", token.Password, "root_page_id", root.Text.Trim(), "space_id", store.CurrentSpaceId, "parent_id", target));
                    Tasks.Watch(ws, r.Obj("job")?.Str("id") ?? r.Str("job"), "import");
                }
                else
                {
                    if (path.Text.Trim().Length == 0) { d.ShowError(L.T("win.dlg.importPath")); return; }
                    var r = await Core.Obj("import.start", Json.O("ws", ws, "kind", kind, "source_path", path.Text.Trim(), "parent_id", target, "space_id", store.CurrentSpaceId));
                    Tasks.Watch(ws, r.Str("task", r.Obj("job")?.Str("id") ?? ""), "import");
                }
                Toast.Info(L.T("io.background"));
                d.Accept();
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Primary);
        d.ShowModal();
    }
}

/// <summary>选一个页面（导入目标、移动到）：搜索标题，可选空间根</summary>
internal static class PagePicker
{
    /// <summary>返回页面 id；选空间根返回 ""；取消返回 null</summary>
    public static string? Pick(string ws, string title, bool allowRoot, string? exclude = null)
    {
        if (Dialog.Suppress) return null;
        var store = Workspaces.Store(ws);
        var d = new Dialog(title, 480);
        string? result = null;
        var search = new Field("", L.T("io.searchPages"));
        var col = new StackPanel();
        void Render()
        {
            col.Children.Clear();
            if (allowRoot)
            {
                var r = DK.Row(K.Row(8, K.Icon("home", 16, TK.Text2), K.Text(L.T("io.spaceRoot"), 14)));
                r.Click += () => { result = ""; d.Accept(); };
                col.Children.Add(r);
            }
            var q = search.Text.Trim();
            var excluded = new HashSet<string>();
            if (exclude != null)
            {
                excluded.Add(exclude);
                bool Under(PageMeta p) { var seen = new HashSet<string>(); for (var x = p; x != null && seen.Add(x.Id); x = store.Page(x.ParentId)) if (x.Id == exclude) return true; return false; }
                foreach (var p in store.Pages.Values) if (Under(p)) excluded.Add(p.Id);
            }
            foreach (var p in store.Pages.Values.Where(p => !p.Trashed && p.DatabaseId.Length == 0 && !excluded.Contains(p.Id) && Fuzzy.Score(q, p.Title) > 0).OrderByDescending(p => q.Length > 0 ? Fuzzy.Score(q, p.Title) : p.UpdatedAt).Take(60))
            {
                var path = string.Join(" / ", store.PathTo(p.Id).Select(x => x.DisplayTitle).Reverse().Skip(1).Reverse());
                var b = DK.Row(K.Row(8, PageIcon.Make(p.Icon, p.Kind, 16), K.Col(0, K.Text(p.DisplayTitle, 14), path.Length > 0 ? K.Faint(path, 12) : null)));
                var id = p.Id;
                b.Click += () => { result = id; d.Accept(); };
                col.Children.Add(b);
            }
            if (col.Children.Count == 0) col.Children.Add(K.Margin(K.Faint(L.T("io.noPages")), 8));
        }
        search.Changed += _ => Render();
        Render();
        d.SetBody(K.Col(8, search, new ScrollViewer { Content = col, Height = 380, VerticalScrollBarVisibility = ScrollBarVisibility.Auto }));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.Loaded += (_, _) => search.FocusInput();
        d.ShowModal();
        return result;
    }
}

/// <summary>移动到（同 Notion「移动到」）</summary>
internal static class MovePageDialog
{
    public static void Show(string ws, string pageId)
    {
        var target = PagePicker.Pick(ws, L.T("page.moveTo"), allowRoot: true, exclude: pageId);
        if (target == null) return;
        var store = Workspaces.Store(ws);
        Ui.Run(async () =>
        {
            try
            {
                var last = store.Children(store.Page(pageId)?.SpaceId ?? store.CurrentSpaceId, target).Where(p => p.Id != pageId).LastOrDefault();
                await store.MovePage(pageId, store.Page(pageId)?.SpaceId ?? store.CurrentSpaceId, target, last?.Id ?? "");
                if (target.Length > 0) store.ToggleExpanded(target, true);
                Toast.Success(L.T("win.dlg.moved"));
            }
            catch (Exception e) { Toast.Error(e); }
        });
    }
}

/// <summary>回收站（网页版 TrashPanel.vue）：按标题筛选，恢复，彻底删除（二次确认）</summary>
internal static class TrashDialog
{
    public static void Show(string ws, string spaceId)
    {
        var d = new Dialog(L.T("trash.title"), 560, 560, resizable: true);
        var q = new Field("", L.T("trash.searchPlaceholder"));
        var list = new StackPanel();
        List<PageMeta> items = new();
        var store = Workspaces.Store(ws);
        void Render()
        {
            list.Children.Clear();
            var shown = items.Where(p => q.Text.Length == 0 || p.Title.IndexOf(q.Text, StringComparison.OrdinalIgnoreCase) >= 0).ToList();
            if (shown.Count == 0) list.Children.Add(DK.Empty("trash", L.T("trash.empty")));
            foreach (var p in shown)
            {
                var id = p.Id;
                var row = K.Row(8, PageIcon.Make(p.Icon, p.Kind, 17), K.Grow(K.Col(0, K.Text(p.DisplayTitle, 14), K.Faint(Fmt.Relative(p.Raw.Num("trashed_at")), 12))),
                    K.IconButton("undo", L.T("page.restore"), () => Ui.Run(async () =>
                    {
                        try
                        {
                            await Api.Post(ws, $"/api/pages/{id}/restore");
                            items.RemoveAll(x => x.Id == id);
                            await store.LoadTree(spaceId, true);
                            Render();
                        }
                        catch (Exception e) { d.ShowError(e); }
                    }), 16, 28),
                    K.IconButton("trash", L.T("page.deleteForever"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.Confirm(L.T("page.deleteForever"), L.T("trash.confirmDelete"), L.T("page.deleteForever"), true)) return;
                        try
                        {
                            await Api.Delete(ws, $"/api/trash/{id}");
                            items.RemoveAll(x => x.Id == id);
                            Render();
                        }
                        catch (Exception e) { d.ShowError(e); }
                    }), 16, 28, fg: TK.Danger));
                var b = DK.Row(row, () => { d.Accept(); MainWindow.Instance?.Workbench.OpenPage(ws, id); });
                list.Children.Add(b);
            }
        }
        q.Changed += _ => Render();
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.Children.Add(q);
        var sv = K.Scroll(list);
        sv.Margin = new Thickness(0, 8, 0, 0);
        Grid.SetRow(sv, 1);
        g.Children.Add(sv);
        d.SetBody(g);
        d.AddButton(L.T("common.close"), d.Cancel);
        d.Loaded += (_, _) => Ui.Run(async () =>
        {
            try
            {
                items = (await Api.Get(ws, $"/api/spaces/{spaceId}/trash")).ArrOrEmpty("pages").Objs().Select(PageMeta.From).OrderByDescending(p => p.Raw.Num("trashed_at")).ToList();
                Render();
            }
            catch (Exception e) { d.ShowError(e); }
        });
        d.ShowModal();
    }
}

/// <summary>收件箱（网页版 InboxButton.vue）：分享给我、评论回复、@ 提及；点开跳到页面并标为已读，可全部已读</summary>
internal static class InboxPopup
{
    public static void Show(FrameworkElement anchor, string ws)
    {
        var store = Workspaces.Store(ws);
        var list = new StackPanel();
        var readAll = K.Link(L.T("inbox.readAll"), () => { });
        var head = K.Row(6, K.Semi(L.T("inbox.title")), K.Spacer(), readAll);
        head.Margin = new Thickness(14, 10, 12, 8);
        var col = K.Col(0, head, K.HLine(), new ScrollViewer { Content = list, MaxHeight = 460, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Padding = new Thickness(4) });
        Popup? pop = null;
        async Task Load()
        {
            list.Children.Clear();
            try
            {
                var r = await Api.Get(ws, "/api/notifications", Json.O("limit", "50"));
                store.Unread = r.Int("unread");
                store.SideChanged.Notify();
                var items = r.ArrOrEmpty("items").Objs().ToList();
                if (items.Count == 0) list.Children.Add(DK.Empty("inbox", L.T("inbox.empty")));
                foreach (var it in items)
                {
                    var name = it.Str("actor_name");
                    var text = it.Str("kind") switch
                    {
                        "share" => L.T("inbox.share", "name", name, "role", L.T("share.roles." + it.Obj("detail")?.Str("role", "viewer"))),
                        "comment" => L.T("inbox.comment", "name", name),
                        "mention" => L.T("inbox.mention", "name", name),
                        _ => it.Str("kind"),
                    };
                    var unread = it.Num("read_at") <= 0;
                    var dot = K.Dot(unread ? Theme.Accent : System.Windows.Media.Colors.Transparent, 7);
                    dot.VerticalAlignment = VerticalAlignment.Top;
                    dot.Margin = new Thickness(0, 6, 0, 0);
                    var excerpt = it.Obj("detail")?.Str("excerpt") ?? "";
                    var body = K.Col(3, K.Text(text, 13.5, TK.Text, wrap: true),
                        K.Row(4, PageIcon.Make(it.Str("page_icon"), it.Str("page_kind", "page"), 14), K.Text(it.Str("page_title").Length > 0 ? it.Str("page_title") : L.T("common.untitled"), 12.5, TK.Text2)),
                        excerpt.Length > 0 ? K.Text(excerpt, 12.5, TK.Text3) : null);
                    var id = it.Str("id");
                    var page = it.Str("page_id");
                    var b = DK.Row(K.Row(8, dot, K.Grow(body), K.Top(K.Faint(Fmt.Relative(it.Num("created_at")), 11.5))), () =>
                    {
                        if (pop != null) pop.IsOpen = false;
                        if (unread) Api.Fire(ws, "POST", "/api/notifications/read", Json.O("ids", Json.A(id)));
                        store.Unread = Math.Max(0, store.Unread - (unread ? 1 : 0));
                        store.SideChanged.Notify();
                        if (page.Length > 0) MainWindow.Instance?.Workbench.OpenPage(ws, page);
                    }, 8);
                    list.Children.Add(b);
                }
            }
            catch (Exception e) { list.Children.Add(K.Margin(K.Error(Errors.Text(e)), 12)); }
        }
        readAll.Click += () => Ui.Run(async () =>
        {
            try { await Api.Post(ws, "/api/notifications/read", Json.O("all", true)); }
            catch { }
            await Load();
        });
        var sub = store.On("notifications", _ => Ui.Run(Load));
        pop = Pop.Show(anchor, col, PlacementMode.Right, 360, () => sub.Dispose(), 8, 0);
        Ui.Run(Load);
    }
}

/// <summary>新建共享空间（网页版 NewSpaceDialog.vue）</summary>
internal static class NewSpaceDialog
{
    public static void Show(string ws)
    {
        var name = Dialogs.Prompt(L.T("nav.newSpace"), L.T("common.name"), "", L.T("common.create"));
        if (name == null) return;
        Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Post(ws, "/api/spaces", Json.O("name", name));
                var store = Workspaces.Store(ws);
                await store.LoadSpaces();
                var id = r.Obj("space")?.Str("id") ?? r.Str("id");
                if (id.Length > 0) store.SetSpace(id);
            }
            catch (Exception e) { Toast.Error(e); }
        });
    }
}

/// <summary>
/// 图标选择（网页版 IconPicker.vue）：核心图标库（按名字搜索）+ 9 种颜色、文字 / 表情输入、上传图片（file:附件 id）、移除。
/// 结果写法：icon:名字[/颜色]、字符本身、file:附件 id、空串（移除）。
/// </summary>
internal static class IconPicker
{
    public static void Show(FrameworkElement anchor, string ws, Action<string> picked)
    {
        var search = new Field("", L.T("common.search"));
        var grid = new WrapPanel();
        var color = "";
        var colors = new WrapPanel { Margin = new Thickness(0, 4, 0, 4) };
        Popup? pop = null;
        void Done(string v)
        {
            if (pop != null) pop.IsOpen = false;
            picked(v);
        }
        void Render()
        {
            grid.Children.Clear();
            var q = search.Text.Trim().ToLowerInvariant();
            foreach (var name in IconSet.Names.Where(n => !n.StartsWith("file-", StringComparison.Ordinal) && (q.Length == 0 || n.Contains(q))).Take(240))
            {
                var iv = K.Icon(name, 20, TK.Text2);
                if (color.Length > 0 && Theme.NamedColor(color) is { } c) iv.Foreground = Theme.BrushOf(c);
                var b = new Btn { Width = 32, Height = 32, CornerRadius = new CornerRadius(5), Child = iv };
                K.Tip(b, name);
                var n = name;
                b.Click += () => Done("icon:" + n + (color.Length > 0 ? "/" + color : ""));
                grid.Children.Add(b);
            }
        }
        foreach (var c in new[] { "" }.Concat(Theme.ColorNames))
        {
            var cc = c;
            var sw = new Border { Width = 16, Height = 16, CornerRadius = new CornerRadius(8), Background = Theme.BrushOf(c.Length == 0 ? Theme.Text2 : Theme.NamedColor(c) ?? Theme.Text2) };
            var b = new Btn { Width = 24, Height = 24, CornerRadius = new CornerRadius(12), Child = K.Center(sw) };
            b.Click += () => { color = cc; Render(); };
            colors.Children.Add(b);
        }
        var text = new Field("", L.T("win.dlg.iconText"));
        text.Submitted += () => { if (text.Text.Trim().Length > 0) Done(text.Text.Trim()); };
        search.Changed += _ => Render();
        Render();
        var col = K.Col(6,
            K.Row(6, K.Grow(search), K.ToolButton(L.T("win.dlg.upload"), "upload", () => Ui.Run(async () =>
            {
                var f = await AtomViews.PickAndUpload(new BlockContext { Ws = ws }, L.T("win.file.images") + "|*.png;*.jpg;*.jpeg;*.gif;*.webp;*.svg");
                if (f != null) Done("file:" + f.Str("id"));
            })), K.ToolButton(L.T("common.remove"), "trash", () => Done(""))),
            colors,
            new ScrollViewer { Content = grid, Height = 260, VerticalScrollBarVisibility = ScrollBarVisibility.Auto },
            K.Row(6, K.Grow(text), K.Info(L.T("win.dlg.iconTextTip"))));
        col.Margin = new Thickness(10);
        pop = Pop.Show(anchor, col, PlacementMode.Bottom, 380);
        search.FocusInput();
    }
}

/// <summary>封面（网页版 PageCover.vue）：8 种渐变、上传图片、移除</summary>
internal static class CoverPicker
{
    public static void Show(FrameworkElement anchor, string ws, string pageId, Action<string> picked)
    {
        var grid = new WrapPanel();
        Popup? pop = null;
        var pairs = new[] { ("#f6d365", "#fda085"), ("#a1c4fd", "#c2e9fb"), ("#d4fc79", "#96e6a1"), ("#e0c3fc", "#8ec5fc"), ("#fbc2eb", "#a6c1ee"), ("#434343", "#000000"), ("#89f7fe", "#66a6ff"), ("#fdfbfb", "#ebedee") };
        for (var i = 0; i < pairs.Length; i++)
        {
            var n = i + 1;
            var sw = new Border { Width = 72, Height = 44, CornerRadius = new CornerRadius(4), Background = new System.Windows.Media.LinearGradientBrush(Colors2.Parse(pairs[i].Item1), Colors2.Parse(pairs[i].Item2), 30) };
            var b = new Btn { Child = sw, Padding = new Thickness(3), CornerRadius = new CornerRadius(5) };
            b.Click += () => { if (pop != null) pop.IsOpen = false; picked("gradient:" + n); };
            grid.Children.Add(b);
        }
        var col = K.Col(8, K.Text(L.T("win.dlg.gradients"), 12.5, TK.Text3), grid, K.Row(6,
            K.Button(L.T("win.dlg.uploadImage"), () => Ui.Run(async () =>
            {
                var f = await AtomViews.PickAndUpload(new BlockContext { Ws = ws, PageId = pageId }, L.T("win.file.images") + "|*.png;*.jpg;*.jpeg;*.gif;*.webp");
                if (pop != null) pop.IsOpen = false;
                if (f != null) picked("file:" + f.Str("id"));
            }), "upload"),
            K.Button(L.T("page.removeCover"), () => { if (pop != null) pop.IsOpen = false; picked(""); })));
        col.Margin = new Thickness(12);
        pop = Pop.Show(anchor, col, PlacementMode.Bottom, 340);
    }
}

/// <summary>
/// 普通页面的属性（§13.1）：显示在标题下方，可增删改、改类型（text / list / number / checkbox / date / datetime / tags / aliases）。
/// 改完把整个 props 交回（PATCH /api/pages/{id} {props}）。
/// </summary>
internal sealed class PagePropertiesView : Border, IDisposable
{
    private readonly string ws, pageId;
    private JObj props;
    private readonly bool canEdit;
    private readonly Action<JObj> onChange;
    private readonly StackPanel rows = new();
    private bool expanded = true;

    private static readonly string[] Types = { "text", "list", "number", "checkbox", "date", "datetime", "tags", "aliases" };

    public PagePropertiesView(string ws, string pageId, JObj props, bool canEdit, Action<JObj> onChange)
    {
        this.ws = ws;
        this.pageId = pageId;
        this.props = props.Clone();
        this.canEdit = canEdit;
        this.onChange = onChange;
        Child = rows;
        Margin = new Thickness(0, 0, 0, 6);
        Build();
    }

    public void Update(JObj p)
    {
        props = p.Clone();
        Build();
    }

    private void Build()
    {
        rows.Children.Clear();
        if (props.Count == 0)
        {
            if (canEdit)
            {
                var add = K.ToolButton(L.T("win.dlg.addProperty"), "plus", AddProperty);
                add.Opacity = 0.7;
                add.HorizontalAlignment = HorizontalAlignment.Left;
                rows.Children.Add(add);
            }
            return;
        }
        var head = K.ToolButton(L.T("win.dlg.properties") + " · " + props.Count, expanded ? "chevron-down" : "chevron-right", () => { expanded = !expanded; Build(); });
        head.HorizontalAlignment = HorizontalAlignment.Left;
        rows.Children.Add(head);
        if (!expanded) return;
        foreach (var key in props.Keys.ToList())
        {
            var p = props.Obj(key) ?? Json.O("type", "text", "value", props[key]);
            var type = p.Str("type", "text");
            var icon = type switch { "number" => "number", "checkbox" => "checkbox", "date" or "datetime" => "calendar", "tags" => "tags", "aliases" => "link", "list" => "list", _ => "text" };
            Btn? nameBtn = null;
            nameBtn = new Btn { Child = K.Row(6, K.Icon(icon, 15, TK.Text3), K.Text(key, 13.5, TK.Text2)), Width = 150, Height = 30, Padding = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(4) };
            var k = key;
            nameBtn.Click += () =>
            {
                if (!canEdit) return;
                var items = new List<MenuSpec?> { MenuSpec.Head(L.T("db.type")) };
                foreach (var t in Types) items.Add(new MenuSpec(L.T("win.dlg.propType." + t), () => SetType(k, t), Checked: t == type));
                items.Add(MenuSpec.Sep);
                items.Add(new MenuSpec(L.T("common.rename"), () => Rename(k), "edit"));
                items.Add(new MenuSpec(L.T("common.delete"), () => { props.Remove(k); Commit(); }, "trash", Danger: true));
                K.ShowMenuBelow(nameBtn!, items);
            };
            var g = new Grid { MinHeight = 32 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.Children.Add(nameBtn);
            var editor = ValueEditor(k, type, p["value"]);
            Grid.SetColumn(editor, 1);
            g.Children.Add(editor);
            rows.Children.Add(g);
        }
        if (canEdit)
        {
            var add = K.ToolButton(L.T("win.dlg.addProperty"), "plus", AddProperty);
            add.Opacity = 0.7;
            add.HorizontalAlignment = HorizontalAlignment.Left;
            rows.Children.Add(add);
        }
    }

    private FrameworkElement ValueEditor(string key, string type, object? value)
    {
        switch (type)
        {
            case "checkbox":
                return K.Left(K.Check("", Json.AsBool(value), v => SetValue(key, v)));
            case "list":
            case "tags":
            case "aliases":
            {
                var vals = (value as JArr)?.Strs() ?? (value is string s && s.Length > 0 ? new List<string> { s } : new List<string>());
                var f = new Field(string.Join(", ", vals), L.T("win.dlg.listPh"));
                f.Box.IsReadOnly = !canEdit;
                f.Box.LostKeyboardFocus += (_, _) => SetValue(key, Json.A(f.Text.Split(new[] { ',', '，' }, StringSplitOptions.RemoveEmptyEntries).Select(x => x.Trim().TrimStart('#')).Where(x => x.Length > 0)));
                return f;
            }
            case "date":
            case "datetime":
            {
                var dp = new DatePicker { IsEnabled = canEdit, VerticalAlignment = VerticalAlignment.Center, HorizontalAlignment = HorizontalAlignment.Left, MinWidth = 160 };
                if (value is string ds && DateTime.TryParse(ds, out var dt)) dp.SelectedDate = dt;
                dp.SelectedDateChanged += (_, _) => SetValue(key, dp.SelectedDate?.ToString(type == "date" ? "yyyy-MM-dd" : "yyyy-MM-ddTHH:mm:ss"));
                return dp;
            }
            default:
            {
                var f = new Field(Json.AsString(value), L.T("common.none"));
                f.Box.IsReadOnly = !canEdit;
                f.Box.LostKeyboardFocus += (_, _) =>
                {
                    if (type == "number") SetValue(key, double.TryParse(f.Text, System.Globalization.NumberStyles.Float, System.Globalization.CultureInfo.InvariantCulture, out var n) ? n : null);
                    else SetValue(key, f.Text);
                };
                f.Submitted += () => Keyboard.ClearFocus();
                return f;
            }
        }
    }

    private void SetValue(string key, object? value)
    {
        var p = props.Obj(key) ?? Json.O("type", "text");
        if (Json.DeepEquals(Json.Normalize(p["value"]), Json.Normalize(value))) return;
        p["value"] = value;
        props[key] = p;
        Commit();
    }

    private void SetType(string key, string type)
    {
        var p = props.Obj(key) ?? new JObj();
        p["type"] = type;
        if (type is "list" or "tags" or "aliases" && p["value"] is not JArr) p["value"] = p["value"] is string s && s.Length > 0 ? Json.A(s) : new JArr();
        if (type == "checkbox") p["value"] = Json.AsBool(p["value"]);
        if (type == "number") p["value"] = Json.AsNumber(p["value"]);
        props[key] = p;
        Commit();
    }

    private void Rename(string key)
    {
        var n = Dialogs.Prompt(L.T("common.rename"), "", key);
        if (n == null || n == key || props.Has(n)) return;
        var copy = new JObj();
        foreach (var kv in props) copy[kv.Key == key ? n : kv.Key] = kv.Value;
        props = copy;
        Commit();
    }

    private void AddProperty()
    {
        var n = Dialogs.Prompt(L.T("win.dlg.addProperty"), L.T("common.name"), "");
        if (n == null || props.Has(n)) return;
        props[n] = Json.O("type", n is "tags" ? "tags" : n is "aliases" ? "aliases" : "text", "value", n is "tags" or "aliases" ? new JArr() : "");
        Commit();
    }

    private void Commit()
    {
        Build();
        onChange(props.Clone());
    }

    public void Dispose() => rows.Children.Clear();
}

/// <summary>
/// 评论（网页版 CommentsPanel.vue）：段落批注线程（带引用原文，点击定位到正文）与页面讨论；回复、编辑、删除、解决 / 重新打开、显示已解决；
/// 实时消息 comments 来了就重新载入。新建批注时先建线程，再请编辑器在原文上打评论标记。
/// </summary>
internal sealed class CommentsPanel : Border, IDisposable
{
    private readonly string ws, pageId;
    private readonly PageView? page;
    private readonly StackPanel list = new();
    private readonly List<IDisposable> subs = new();
    private bool showResolved;
    private JObj? draft;
    private string active = "";
    private List<JObj> threads = new();
    private readonly CountedResource counted = new("block_view");

    public CommentsPanel(string ws, string pageId, PageView? page)
    {
        this.ws = ws;
        this.pageId = pageId;
        this.page = page;
        var resolved = K.Check(L.T("comments.showResolved"), false, v => { showResolved = v; Render(); });
        var head = K.Row(8, K.Semi(L.T("comments.title")), K.Spacer(), resolved);
        head.Margin = new Thickness(12, 8, 12, 4);
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.Children.Add(head);
        var sv = K.Scroll(list);
        sv.Padding = new Thickness(8, 0, 8, 8);
        Grid.SetRow(sv, 1);
        g.Children.Add(sv);
        var box = new Field("", L.T("comments.addPage"), multiline: true);
        box.MinHeight = 60;
        box.Box.PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Enter && Keyboard.Modifiers.HasFlag(ModifierKeys.Control))
            {
                e.Handled = true;
                var t = box.Text.Trim();
                if (t.Length == 0) return;
                box.Text = "";
                Ui.Run(() => Post(Json.O("body", t)));
            }
        };
        var bottom = K.Box(K.Col(6, box, K.Row(6, K.Spacer(), K.Primary(L.T("comments.send"), () =>
        {
            var t = box.Text.Trim();
            if (t.Length == 0) return;
            box.Text = "";
            Ui.Run(() => Post(Json.O("body", t)));
        }))), null, 0, TK.Border, new Thickness(10, 8, 10, 10), new Thickness(0, 1, 0, 0));
        Grid.SetRow(bottom, 2);
        g.Children.Add(bottom);
        Child = g;
        subs.Add(Workspaces.Store(ws).On("comments", d => { if (d.Str("page_id") == pageId) Ui.Run(Load); }));
        Ui.Run(Load);
    }

    public void StartDraft(JObj d)
    {
        if (d.Bool("page"))
        {
            draft = null;
            Render();
            return;
        }
        draft = d;
        Render();
    }

    public void Reveal(string threadId)
    {
        active = threadId;
        Render();
    }

    private async Task Load()
    {
        try
        {
            threads = (await Api.Get(ws, $"/api/pages/{pageId}/comments", Json.O("resolved", "1"))).ArrOrEmpty("threads").Objs().ToList();
            Render();
        }
        catch (Exception e)
        {
            list.Children.Clear();
            list.Children.Add(K.Margin(K.Error(Errors.Text(e)), 8));
        }
    }

    private async Task Post(JObj body)
    {
        try
        {
            var r = await Api.Post(ws, $"/api/pages/{pageId}/comments", body);
            var thread = r.Obj("thread");
            if (draft != null && thread != null && body.Has("anchor")) page?.ApplyComment(draft, thread.Str("id"));
            draft = null;
            await Load();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    private void Render()
    {
        list.Children.Clear();
        var store = Workspaces.Store(ws);
        if (draft != null)
        {
            var quote = draft.Str("quote");
            var box = new Field("", L.T("comments.placeholder"), multiline: true) { MinHeight = 60 };
            void Send()
            {
                var t = box.Text.Trim();
                if (t.Length == 0) return;
                Ui.Run(() => Post(Json.O("block_id", draft!.Str("block"), "anchor", quote, "body", t)));
            }
            box.Box.PreviewKeyDown += (_, e) =>
            {
                if (e.Key == Key.Enter && Keyboard.Modifiers.HasFlag(ModifierKeys.Control)) { e.Handled = true; Send(); }
                else if (e.Key == Key.Escape) { e.Handled = true; draft = null; Render(); }
            };
            var card = K.Box(K.Col(8, Quote(quote), box, K.Row(6, K.Spacer(), K.Button(L.T("common.cancel"), () => { draft = null; Render(); }), K.Primary(L.T("comments.send"), Send))), TK.Elevated, 6, TK.Accent, new Thickness(10));
            card.Margin = new Thickness(0, 6, 0, 6);
            list.Children.Add(card);
            Ui.Post(() => box.FocusInput(), System.Windows.Threading.DispatcherPriority.Loaded);
        }
        var shown = threads.Where(t => showResolved || t.Num("resolved_at") <= 0).ToList();
        if (shown.Count == 0 && draft == null) list.Children.Add(DK.Empty("comment", L.T("comments.empty")));
        foreach (var th in shown) list.Children.Add(Thread(th, store));
    }

    private static FrameworkElement Quote(string q)
    {
        var t = K.Text(q, 13, TK.Text2, wrap: true);
        return new Border { Child = t, BorderThickness = new Thickness(2, 0, 0, 0), Padding = new Thickness(8, 0, 0, 0), BorderBrush = Theme.BrushOf(Theme.Warning) };
    }

    private FrameworkElement Thread(JObj th, WsStore store)
    {
        var id = th.Str("id");
        var resolved = th.Num("resolved_at") > 0;
        var col = new StackPanel();
        if (th.Str("anchor").Length > 0)
        {
            var q = Quote(th.Str("anchor"));
            q.Cursor = Cursors.Hand;
            q.MouseLeftButtonUp += (_, _) =>
            {
                active = id;
                if (th.Str("block_id").Length > 0) page?.RevealBlock(th.Str("block_id"));
            };
            col.Children.Add(q);
        }
        else col.Children.Add(K.Faint(L.T("comments.pageComment"), 12));
        foreach (var c in th.ArrOrEmpty("comments").Objs())
        {
            var cid = c.Str("id");
            var mine = c.Str("created_by") == store.UserId;
            var bodyText = K.Text(c.Str("body"), 13.5, TK.Text, wrap: true);
            var meta = K.Row(6, DK.Avatar(store.UserName(c.Str("created_by")), 22), K.Text(store.UserName(c.Str("created_by")), 13, TK.Text, FontWeights.Medium), K.Faint(Fmt.Relative(c.Num("created_at")) + (c.Num("updated_at") > c.Num("created_at") + 1000 ? " · " + L.T("comments.edited") : ""), 11.5), K.Spacer(),
                mine ? K.IconButton("more", L.T("common.more"), () => { }, 14, 22) : null);
            if (mine && meta.Children[meta.Children.Count - 1] is Btn more)
                more.Click += () => K.ShowMenuBelow(more, new MenuSpec?[]
                {
                    new(L.T("common.edit"), () =>
                    {
                        var n = Dialogs.Prompt(L.T("common.edit"), "", c.Str("body"));
                        if (n != null) Ui.Run(async () => { try { await Api.Patch(ws, $"/api/comments/{cid}", Json.O("body", n)); await Load(); } catch (Exception e) { Toast.Error(e); } });
                    }, "edit"),
                    new(L.T("common.delete"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.Confirm(L.T("comments.deleteTitle"), c.Str("body"), L.T("common.delete"), true)) return;
                        try { await Api.Delete(ws, $"/api/comments/{cid}"); await Load(); }
                        catch (Exception e) { Toast.Error(e); }
                    }), "trash", Danger: true),
                });
            col.Children.Add(K.Margin(K.Col(4, meta, K.Margin(bodyText, 28, 0, 0, 0)), 0, 8, 0, 0));
        }
        if (resolved) col.Children.Add(K.Faint(L.T("comments.resolvedBy", "name", store.UserName(th.Str("resolved_by"))), 12));
        var reply = new Field("", L.T("comments.reply"));
        reply.Submitted += () =>
        {
            var t = reply.Text.Trim();
            if (t.Length == 0) return;
            reply.Text = "";
            Ui.Run(() => Post(Json.O("thread_id", id, "body", t)));
        };
        col.Children.Add(K.Margin(K.Row(6, K.Grow(reply), K.IconButton(resolved ? "undo" : "check", resolved ? L.T("comments.reopen") : L.T("comments.resolve"), () => Ui.Run(async () =>
        {
            try
            {
                await Api.Post(ws, $"/api/comment-threads/{id}/resolve", Json.O("resolved", !resolved));
                await Load();
            }
            catch (Exception e) { Toast.Error(e); }
        }), 15, 28)), 0, 8, 0, 0));
        var card = K.Box(col, TK.Elevated, 6, id == active ? TK.Accent : TK.Border, new Thickness(10));
        card.Margin = new Thickness(0, 6, 0, 6);
        card.Opacity = resolved ? 0.7 : 1;
        return card;
    }

    public void Dispose()
    {
        foreach (var s in subs) s.Dispose();
        subs.Clear();
        list.Children.Clear();
        counted.Dispose();
    }
}
