using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Effects;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 编辑器的浮层（§14.3 弹出层：bg-elev、shadow-pop、圆角 6、菜单项高 28）：斜杠菜单、@ 提及与 [[ 链接选择器、浮动格式栏、链接编辑、
/// 块菜单、文本右键菜单、代码语言、行内公式编辑。同一时间只开一个；按键先交给打开着的列表（上下、回车、Esc）。
/// </summary>
internal static class Popups
{
    private static Popup? current;
    private static string kind = "";
    private static PageEditor? ed;
    private static TopBlockView? view;
    private static ILeaf? leaf;
    private static int triggerAt;
    private static bool wikilink;
    private static readonly List<(FrameworkElement Row, Action Run)> rows = new();
    private static int index;
    private static StackPanel? list;
    private static Popup? formatBar;
    private static DispatcherTimerLite? queryTimer;
    private static List<JObj>? slashItems;

    public static void CloseAll()
    {
        Close();
        HideFormatBar();
    }

    private static void Close()
    {
        if (current != null) current.IsOpen = false;
        current = null;
        kind = "";
        rows.Clear();
        list = null;
        queryTimer?.Cancel();
    }

    private static Border Card(UIElement child, double width)
    {
        var b = new Border { Child = child, Width = width, CornerRadius = new CornerRadius(Theme.RadiusM), Padding = new Thickness(4), BorderThickness = new Thickness(1), Margin = new Thickness(0, 0, 14, 14) };
        b.SetResourceReference(Border.BackgroundProperty, TK.Elevated);
        b.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        b.SetResourceReference(TextElement2.ForegroundProperty, TK.Text);
        b.Effect = new DropShadowEffect { BlurRadius = 18, ShadowDepth = 4, Direction = 270, Opacity = Theme.Dark ? 0.45 : 0.16, Color = Colors.Black };
        return b;
    }

    private static Popup Open(FrameworkElement target, Rect at, UIElement content, bool focusable = false)
    {
        // 关掉上一个浮层，但保留调用方刚建好的列表（原来 Close 把 list 清成 null，斜杠菜单与 @ 提及的列表永远是空的）
        var keep = list;
        Close();
        list = keep;
        var p = new Popup
        {
            Child = content, PlacementTarget = target, Placement = PlacementMode.Relative, HorizontalOffset = at.X, VerticalOffset = at.Bottom + 4,
            AllowsTransparency = true, StaysOpen = focusable, PopupAnimation = PopupAnimation.None, Focusable = focusable,
        };
        p.Closed += (_, _) => { if (ReferenceEquals(current, p)) { current = null; kind = ""; } };
        p.IsOpen = true;
        current = p;
        // 可输入的浮层（语言选择、链接、公式）：打开后把焦点放进第一个输入框。
        // 原来各处在 Open 之后才订阅 Opened，而 Opened 在 IsOpen = true 时已经同步触发过，输入框从来没拿到焦点
        if (focusable)
            Ui.Post(() =>
            {
                if (!p.IsOpen) return;
                var box = FirstTextBox(content);
                if (box != null) { box.Focus(); Keyboard.Focus(box); }
            }, System.Windows.Threading.DispatcherPriority.ContextIdle);
        return p;
    }

    private static TextBox? FirstTextBox(DependencyObject root)
    {
        if (root is TextBox t && t.IsEnabled && t.IsVisible) return t;
        var n = VisualTreeHelper.GetChildrenCount(root);
        for (var i = 0; i < n; i++)
            if (FirstTextBox(VisualTreeHelper.GetChild(root, i)) is { } found) return found;
        return null;
    }

    /// <summary>列表浮层的按键：上下选、回车执行、Esc 关；返回 true 表示已处理</summary>
    public static bool HandleKey(PageEditor e, KeyEventArgs k)
    {
        if (current == null || !current.IsOpen || kind is not ("slash" or "mention")) return false;
        switch (k.Key)
        {
            case Key.Down:
                Move(1);
                k.Handled = true;
                return true;
            case Key.Up:
                Move(-1);
                k.Handled = true;
                return true;
            case Key.Enter:
            case Key.Tab:
                if (index >= 0 && index < rows.Count)
                {
                    var run = rows[index].Run;
                    k.Handled = true;
                    run();
                    return true;
                }
                Close();
                return false;
            case Key.Escape:
                Close();
                k.Handled = true;
                return true;
        }
        return false;
    }

    private static void Move(int d)
    {
        if (rows.Count == 0) return;
        index = (index + d + rows.Count) % rows.Count;
        Highlight();
    }

    private static void Highlight()
    {
        for (var i = 0; i < rows.Count; i++)
        {
            if (rows[i].Row is Btn b)
            {
                b.Active = i == index;
                if (i == index) b.BringIntoView();
            }
        }
    }

    /// <summary>打字后：浮层里的查询跟着变；光标离开触发点就关</summary>
    public static void OnTextInput(PageEditor e, TopBlockView v, ILeaf l)
    {
        if (current == null || !ReferenceEquals(l, leaf)) return;
        Requery();
    }

    public static void OnSelectionChanged(PageEditor e, TopBlockView v, ILeaf l)
    {
        if (current != null && kind is "slash" or "mention" && ReferenceEquals(l, leaf))
        {
            var (_, head) = l.Selection;
            if (head <= triggerAt) Close();
            else Requery();
        }
        // 选中了文字：显示浮动格式栏（代码块里不显示，同网页版）
        var (a, h) = l.Selection;
        if (a != h && l.NodeType != "codeBlock" && e.Editable && Mouse.LeftButton != MouseButtonState.Pressed) ShowFormatBar(e, v, l);
        else if (a == h) HideFormatBar();
    }

    private static string Query()
    {
        if (leaf == null) return "";
        var text = leaf.PlainText;
        var (_, head) = leaf.Selection;
        var start = triggerAt + (kind == "mention" && wikilink ? 2 : 1);
        if (head < start || head > text.Length) return "";
        return text.Substring(start, head - start);
    }

    private static void Requery()
    {
        if (kind == "slash") RenderSlash();
        else if (kind == "mention")
        {
            queryTimer?.Cancel();
            queryTimer = DispatcherTimerLite.After(120, () => Ui.Run(RenderMention));
        }
    }

    public static void Reposition()
    {
        if (current == null || leaf == null) return;
        try
        {
            var r = leaf.RectAt(triggerAt);
            current.HorizontalOffset = r.X;
            current.VerticalOffset = r.Bottom + 4;
        }
        catch { }
    }

    // ================= 斜杠菜单 =================

    public static void OpenSlash(PageEditor e, TopBlockView v, ILeaf l, int at)
    {
        ed = e;
        view = v;
        leaf = l;
        triggerAt = at;
        list = new StackPanel();
        var sv = new ScrollViewer { Content = list, MaxHeight = 360, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Focusable = false };
        Open(l.View, l.RectAt(at), Card(sv, 300));
        kind = "slash";
        Ui.Run(async () =>
        {
            await LoadSlashItems();
            RenderSlash();
        });
        RenderSlash();
    }

    /// <summary>斜杠菜单清单（edit.slash_items，带图标、中英文名、关键词、分组、快捷写法）；核心不支持时用与网页版相同的内置清单</summary>
    private static async Task LoadSlashItems()
    {
        if (slashItems != null) return;
        try
        {
            var r = await Core.Obj("edit.slash_items", Json.O("lang", L.Lang));
            slashItems = r.ArrOrEmpty("items").Objs().ToList();
        }
        catch { slashItems = null; }
        if (slashItems == null || slashItems.Count == 0) slashItems = BuiltinSlash();
    }

    private static List<JObj> BuiltinSlash()
    {
        JObj I(string key, string label, string icon, string group, string kw) => Json.O("key", key, "label", L.T(label), "icon", icon, "group", L.T(group), "keywords", kw);
        return new List<JObj>
        {
            I("text", "editor.text", "text", "editor.basic", "text paragraph zhengwen wenben"),
            I("h1", "editor.h1", "h1", "editor.basic", "h1 heading biaoti"),
            I("h2", "editor.h2", "h2", "editor.basic", "h2 heading biaoti"),
            I("h3", "editor.h3", "h3", "editor.basic", "h3 heading biaoti"),
            I("bullet", "editor.bullet", "list-bullet", "editor.basic", "bullet list ul liebiao"),
            I("numbered", "editor.numbered", "list-number", "editor.basic", "number ordered ol youxu"),
            I("todo", "editor.todo", "list-check", "editor.basic", "todo task check daiban"),
            I("toggle", "editor.toggle", "toggle", "editor.basic", "toggle details fold zhedie"),
            I("quote", "editor.quote", "quote", "editor.basic", "quote blockquote yinyong"),
            I("callout", "editor.callout", "callout", "editor.basic", "callout note tip biaozhu"),
            I("divider", "editor.divider", "divider", "editor.basic", "divider hr line fenge"),
            I("page", "editor.page", "page", "editor.basic", "page subpage yemian"),
            I("link", "editor.linkToPage", "arrow-up-right", "editor.basic", "link page lianjie"),
            I("table", "editor.table", "table", "editor.advanced", "table biaoge"),
            I("columns2", "editor.columns", "columns", "editor.advanced", "columns fenlan 2"),
            I("columns3", "editor.columns", "columns", "editor.advanced", "columns fenlan 3"),
            I("code", "editor.code", "code", "editor.advanced", "code daima"),
            I("math", "editor.math", "math", "editor.advanced", "math equation latex gongshi"),
            I("toc", "editor.toc", "toc", "editor.advanced", "toc mulu"),
            I("breadcrumb", "editor.breadcrumb", "arrow-right", "editor.advanced", "breadcrumb"),
            I("database", "editor.database", "database", "editor.advanced", "database table shujuku"),
            I("image", "editor.image", "image", "editor.media", "image picture tupian"),
            I("file", "editor.file", "paperclip", "editor.media", "file attachment wenjian"),
            I("video", "editor.video", "video", "editor.media", "video shipin"),
            I("audio", "editor.audio", "audio", "editor.media", "audio yinpin"),
            I("bookmark", "editor.bookmark", "bookmark", "editor.media", "bookmark url shuqian"),
            I("embed", "editor.embed", "globe", "editor.media", "embed iframe qianru"),
            I("mermaid", "editor.mermaid", "flowchart", "editor.diagrams", "mermaid flowchart sequence gantt liucheng"),
            I("mindmap", "editor.mindmap", "mindmap", "editor.diagrams", "mindmap siwei daotu"),
            I("whiteboard", "editor.whiteboard", "whiteboard", "editor.diagrams", "whiteboard excalidraw draw baiban huatu"),
            I("chart", "editor.chart", "chart", "editor.diagrams", "chart echarts tubiao"),
            I("graphviz", "editor.graphviz", "graph", "editor.diagrams", "graphviz dot graph"),
            I("date", "editor.date", "calendar", "editor.advanced", "date riqi today"),
            I("template", "win.template.insert", "template", "editor.advanced", "template muban"),
        };
    }

    /// <summary>核心的斜杠项（§11.4：name_zh / name_en、group_zh / group_en、keywords 可能是数组）统一成 label / group</summary>
    private static JObj Normalize(JObj it)
    {
        if (it.Has("label")) return it;
        var o = it.Clone();
        o["label"] = L.IsZh ? it.Str("name_zh", it.Str("name_en", it.Str("key"))) : it.Str("name_en", it.Str("key"));
        o["group"] = L.IsZh ? it.Str("group_zh", it.Str("group")) : it.Str("group_en", it.Str("group"));
        if (it["keywords"] is JArr kw) o["keywords"] = string.Join(" ", kw.Strs());
        return o;
    }

    private static void RenderSlash()
    {
        if (list == null) return;
        list.Children.Clear();
        rows.Clear();
        index = 0;
        var q = Query().ToLowerInvariant();
        var items = (slashItems ?? BuiltinSlash()).Select(Normalize).Where(it => q.Length == 0 || it.Str("label").ToLowerInvariant().Contains(q) || it.Str("name_en").ToLowerInvariant().Contains(q) || it.Str("keywords").ToLowerInvariant().Contains(q) || it.Str("key").Contains(q) || it.Str("shortcut").Contains(q)).Take(40).ToList();
        if (items.Count == 0)
        {
            list.Children.Add(K.Margin(K.Faint(L.T("editor.noResults")), 10, 6, 10, 6));
            if (q.Length > 8) Close();
            return;
        }
        var lastGroup = "";
        foreach (var it in items)
        {
            var group = it.Str("group");
            if (group != lastGroup)
            {
                lastGroup = group;
                list.Children.Add(K.Margin(K.Text(group, 11.5, TK.Text3, FontWeights.Medium), 8, 6, 8, 2));
            }
            var label = it.Str("label");
            if (it.Str("key") is "columns2" or "columns3") label += " " + it.Str("key").Substring(7);
            var b = new Btn
            {
                Child = K.Row(10, K.Box(K.Center(K.Icon(it.Str("icon", "text"), 18, TK.Text2)), TK.Bg, 4, TK.Border, new Thickness(3)), K.Grow(K.Text(label, 14)), K.Faint(it.Str("shortcut"), 12)),
                Height = 40, Padding = new Thickness(6, 0, 8, 0), CornerRadius = new CornerRadius(4), ActiveKey = TK.Hover,
            };
            var key = it.Str("key");
            Action run = () => PickSlash(key);
            b.Click += run;
            rows.Add((b, run));
            list.Children.Add(b);
        }
        Highlight();
    }

    private static void PickSlash(string key)
    {
        var e = ed;
        var v = view;
        var l = leaf;
        var from = triggerAt;
        Close();
        if (e == null || v == null || l == null) return;
        var (_, head) = l.Selection;
        if (key == "template")
        {
            // 插入模板：先删掉「/查询」再打开模板列表（§13.6）
            l.Select(from, head);
            if (l is LeafEditor le) ((System.Windows.Controls.RichTextBox)le).Selection.Text = "";
            Ui.Run(Templates.InsertIntoActive);
            return;
        }
        e.Exec(v, "slash", Json.O("key", key), l);
    }

    // ================= @ 提及、[[ 链接 =================

    public static void OpenMention(PageEditor e, TopBlockView v, ILeaf l, int at, bool wiki)
    {
        ed = e;
        view = v;
        leaf = l;
        triggerAt = at;
        wikilink = wiki;
        list = new StackPanel();
        var sv = new ScrollViewer { Content = list, MaxHeight = 360, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Focusable = false };
        Open(l.View, l.RectAt(at), Card(sv, 320));
        kind = "mention";
        Ui.Run(RenderMention);
    }

    private static async Task RenderMention()
    {
        if (list == null || ed == null) return;
        var q = Query();
        if (wikilink && q.EndsWith("]", StringComparison.Ordinal)) q = q.TrimEnd(']');
        var store = Workspaces.Store(ed.Ws);
        var items = new List<JObj>();
        var today = DateTime.Today;
        if (!wikilink)
            foreach (var (label, d) in new[] { (L.IsZh ? "今天" : "Today", today), (L.IsZh ? "明天" : "Tomorrow", today.AddDays(1)), (L.IsZh ? "昨天" : "Yesterday", today.AddDays(-1)) })
                if (q.Length == 0 || label.IndexOf(q, StringComparison.OrdinalIgnoreCase) >= 0) items.Add(Json.O("kind", "date", "label", label, "date", d.ToString("yyyy-MM-dd")));
        if (System.Text.RegularExpressions.Regex.IsMatch(q, @"^\d{4}-\d{2}-\d{2}$")) items.Add(Json.O("kind", "date", "label", q, "date", q));
        List<PageMeta> pages;
        try
        {
            // 快速切换同一个接口（§13.5，模糊匹配标题、别名、拼音首字母）
            var r = await Api.Get(ed.Ws, "/api/search", Json.O("mode", "titles", "q", q, "limit", "10"));
            pages = r.ArrOrEmpty("pages").Objs().Concat(r.ArrOrEmpty("results").Objs()).Select(o => PageMeta.From(o.Obj("meta") ?? o.Obj("page") ?? o)).Where(p => p.Id.Length > 0).ToList();
        }
        catch
        {
            pages = store.Pages.Values.Where(p => !p.Trashed && (q.Length == 0 || p.Title.IndexOf(q, StringComparison.OrdinalIgnoreCase) >= 0)).OrderByDescending(p => p.UpdatedAt).Take(10).ToList();
        }
        if (list == null) return;
        foreach (var p in pages.Take(10)) items.Add(Json.O("kind", "page", "id", p.Id, "label", p.DisplayTitle, "icon", p.Icon, "page_kind", p.Kind));
        if (!wikilink && Workspaces.Get(ed.Ws)?.IsServer == true)
            foreach (var u in (await store.LoadUsers()).Where(u => q.Length == 0 || u.Str("display_name").IndexOf(q, StringComparison.OrdinalIgnoreCase) >= 0 || u.Str("username").IndexOf(q, StringComparison.OrdinalIgnoreCase) >= 0).Take(5))
                items.Add(Json.O("kind", "user", "id", u.Str("id"), "label", u.Str("display_name"), "sub", "@" + u.Str("username")));
        if (q.Trim().Length > 0 && !pages.Any(p => string.Equals(p.Title, q.Trim(), StringComparison.OrdinalIgnoreCase)))
            items.Add(Json.O("kind", "new", "label", L.T("win.editor.newPageNamed", "title", q.Trim())));
        if (list == null) return;
        list.Children.Clear();
        rows.Clear();
        index = 0;
        foreach (var it in items)
        {
            FrameworkElement icon = it.Str("kind") switch
            {
                "date" => K.Icon("calendar", 16, TK.Text2),
                "user" => K.Icon("user", 16, TK.Text2),
                "new" => K.Icon("plus", 16, TK.Text2),
                _ => PageIcon.Make(it.Str("icon"), it.Str("page_kind", "page"), 16),
            };
            var b = new Btn { Child = K.Row(8, icon, K.Grow(K.Text(it.Str("label"), 14)), K.Faint(it.Str("sub", it.Str("kind") == "date" ? it.Str("date") : ""), 12)), Height = Theme.MenuItemHeight + 2, Padding = new Thickness(8, 0, 8, 0), CornerRadius = new CornerRadius(4), ActiveKey = TK.Hover };
            var captured = it;
            Action run = () => PickMention(captured, q);
            b.Click += run;
            rows.Add((b, run));
            list.Children.Add(b);
        }
        if (rows.Count == 0) list.Children.Add(K.Margin(K.Faint(L.T("editor.noResults")), 10, 6, 10, 6));
        Highlight();
    }

    private static void PickMention(JObj it, string q)
    {
        var e = ed;
        var v = view;
        var l = leaf;
        var from = triggerAt;
        var wiki = wikilink;
        Close();
        if (e == null || v == null || l == null) return;
        var (_, head) = l.Selection;
        var text = l.PlainText;
        // [[ 自动配对时光标后面还有 ]]：一起替换掉
        var to = head;
        if (wiki && text.Length >= head + 2 && text.Substring(head, 2) == "]]") to = head + 2;
        Ui.Run(async () =>
        {
            if (it.Str("kind") == "new")
            {
                try
                {
                    var p = await Workspaces.Store(e.Ws).CreatePage(e.SpaceId, Workspaces.Get(e.Ws)?.IsVault == true && Settings.Data.Str("new_note_location") == "root" ? "" : e.PageId, q.Trim());
                    it = Json.O("kind", "page", "id", p.Id, "label", p.DisplayTitle);
                }
                catch (Exception ex)
                {
                    Toast.Error(ex);
                    return;
                }
            }
            if (to > head) l.Select(head, head);
            e.Exec(v, "pick", Json.O("kind", it.Str("kind"), "id", it.Str("id"), "title", it.Str("label"), "date", it.Str("date")), l);
        });
    }

    // ================= 浮动格式栏 =================

    private static void ShowFormatBar(PageEditor e, TopBlockView v, ILeaf l)
    {
        var (a, h) = l.Selection;
        var r = l.RectAt(Math.Min(a, h));
        Btn B(string icon, string tip, Action act)
        {
            var b = K.IconButton(icon, tip, act, 16, 28, fg: TK.Text);
            return b;
        }
        void M(string mark) => e.Exec(v, mark == "mathInline" ? "inline_math" : "toggle_mark", Json.O("mark", mark), l);
        Btn? turn = null;
        turn = new Btn { Child = K.Row(4, K.Text(L.T("editor.turnInto"), 13), K.Icon("chevron-down", 12, TK.Text3)), Height = 28, Padding = new Thickness(8, 0, 6, 0), CornerRadius = new CornerRadius(4) };
        turn.Click += () => K.ShowMenuBelow(turn!, TurnIntoMenu(e, v));
        Btn? color = null;
        color = B("palette", L.T("editor.color"), () => K.ShowMenuBelow(color!, ColorMenu(e, v, l, true)));
        var row = K.Row(1,
            turn, K.VLine(),
            B("bold", L.T("editor.bold") + " (Ctrl+B)", () => M("bold")),
            B("italic", L.T("editor.italic") + " (Ctrl+I)", () => M("italic")),
            B("underline", L.T("editor.underline") + " (Ctrl+U)", () => M("underline")),
            B("strike", L.T("editor.strike") + " (Ctrl+Shift+S)", () => M("strike")),
            B("inline-code", L.T("editor.inlineCode") + " (Ctrl+E)", () => M("code")),
            B("math", L.T("editor.inlineMath") + " (Ctrl+Shift+E)", () => M("mathInline")),
            B("link", L.T("editor.link") + " (Ctrl+K)", () => ShowLinkEditor(e, v, l)),
            color, K.VLine(),
            B("comment", L.T("editor.comment") + " (Ctrl+Shift+M)", () => e.StartCommentFromSelection(v, l)),
            B("assistant", L.T("editor.addToChat"), () =>
            {
                var (sa, sh) = l.Selection;
                var t = l.PlainText;
                var from = Math.Min(sa, sh);
                var to = Math.Min(t.Length, Math.Max(sa, sh));
                MainWindow.Instance?.Agent.AddRef(Json.O("kind", "selection", "id", v.Id, "page_id", e.PageId, "block_ids", Json.A(v.Id), "text", t.Substring(from, to - from), "title", e.Page?.Title ?? ""));
            }));
        row.Height = 32;
        var card = Card(row, double.NaN);
        card.Padding = new Thickness(3);
        if (formatBar == null)
        {
            formatBar = new Popup { AllowsTransparency = true, StaysOpen = true, Placement = PlacementMode.Relative, PopupAnimation = PopupAnimation.None, Focusable = false };
        }
        formatBar.Child = card;
        formatBar.PlacementTarget = l.View;
        formatBar.HorizontalOffset = r.X;
        formatBar.VerticalOffset = r.Y - 46;
        formatBar.IsOpen = true;
        formatLeaf = new WeakReference<ILeaf>(l);
    }

    private static WeakReference<ILeaf>? formatLeaf;

    private static void HideFormatBar()
    {
        if (formatBar != null)
        {
            formatBar.IsOpen = false;
            formatBar.Child = null;
            formatBar.PlacementTarget = null;
        }
        formatLeaf = null;
    }

    /// <summary>转换为（§11.2 turn_into 的类型名）</summary>
    public static List<MenuSpec?> TurnIntoMenu(PageEditor e, TopBlockView v)
    {
        MenuSpec T(string label, string icon, string type) => new(L.T(label), () => e.Exec(v, "turn_into", Json.O("type", type)), icon);
        return new List<MenuSpec?>
        {
            T("editor.text", "text", "text"), T("editor.h1", "h1", "h1"), T("editor.h2", "h2", "h2"), T("editor.h3", "h3", "h3"),
            T("editor.bullet", "list-bullet", "bullet"), T("editor.numbered", "list-number", "numbered"), T("editor.todo", "list-check", "todo"),
            T("editor.toggle", "toggle", "toggle"), new(L.T("win.editor.toggleHeading"), null, "toggle", Sub: new List<MenuSpec>
            {
                T("editor.h1", "h1", "toggle_h1"), T("editor.h2", "h2", "toggle_h2"), T("editor.h3", "h3", "toggle_h3"),
            }),
            T("editor.quote", "quote", "quote"), T("editor.callout", "callout", "callout"), T("editor.code", "code", "code"),
        };
    }

    public static List<MenuSpec?> ColorMenu(PageEditor e, TopBlockView v, ILeaf? l, bool inline)
    {
        var items = new List<MenuSpec?> { MenuSpec.Head(L.T("editor.textColor")) };
        void Apply(string? c, bool bg)
        {
            if (inline && l != null) e.Exec(v, "set_mark", Json.O("mark", bg ? "highlight" : "textColor", "attrs", c == null ? null : Json.O("color", c)), l);
            else e.Exec(v, "set_color", Json.O("color", c == null ? "" : bg ? c + "_background" : c));
        }
        items.Add(new MenuSpec(L.T("colors.default"), () => Apply(null, false), "font"));
        foreach (var c in Theme.ColorNames) items.Add(new MenuSpec(L.T("colors." + c), () => Apply(c, false), "font"));
        items.Add(MenuSpec.Head(L.T("editor.background")));
        items.Add(new MenuSpec(L.T("colors.default"), () => Apply(null, true), "palette"));
        foreach (var c in Theme.ColorNames) items.Add(new MenuSpec(L.T("colors." + c), () => Apply(c, true), "palette"));
        return items;
    }

    // ================= 链接编辑 =================

    public static void ShowLinkEditor(PageEditor e, TopBlockView v, ILeaf l)
    {
        var (a, h) = l.Selection;
        if (a == h) return;
        var field = new Field("", L.T("editor.linkPlaceholder"));
        var r = l.RectAt(Math.Min(a, h));
        void Apply()
        {
            var url = field.Text.Trim();
            Close();
            l.Select(a, h);
            if (url.Length == 0)
            {
                e.Exec(v, "set_link", Json.O("href", ""), l);
                return;
            }
            if (!System.Text.RegularExpressions.Regex.IsMatch(url, "^[a-z]+:", System.Text.RegularExpressions.RegexOptions.IgnoreCase) && !url.StartsWith("/", StringComparison.Ordinal)) url = "https://" + url;
            if (url.StartsWith("javascript:", StringComparison.OrdinalIgnoreCase)) return;
            e.Exec(v, "set_link", Json.O("href", url), l);
        }
        field.Submitted += Apply;
        field.Escaped += Close;
        var card = Card(K.Row(6, K.Grow(field), K.Primary(L.T("common.ok"), Apply)), 360);
        var p = Open(l.View, r, card, focusable: true);
        kind = "link";
        p.Opened += (_, _) => field.FocusInput();
    }

    // ================= 行内公式 =================

    public static void EditInlineMath(PageEditor e, TopBlockView v, JObj node, FrameworkElement anchor)
    {
        var field = new Field(node.Obj("attrs")?.Str("latex") ?? "", "LaTeX", mono: true);
        void Apply()
        {
            var latex = field.Text;
            Close();
            var n = v.Node.Clone();
            // 按引用找到这个行内节点改 latex（同一块里可能有多个公式：按序号找）
            var all = new List<JObj>();
            void Walk(JObj x)
            {
                if (x.Str("type") == "mathInline") all.Add(x);
                foreach (var c in x.ArrOrEmpty("content").Objs()) Walk(c);
            }
            var orig = new List<JObj>();
            void WalkOrig(JObj x)
            {
                if (x.Str("type") == "mathInline") orig.Add(x);
                foreach (var c in x.ArrOrEmpty("content").Objs()) WalkOrig(c);
            }
            Walk(n);
            WalkOrig(v.Node);
            var idx = orig.FindIndex(o => Json.Canonical(o) == Json.Canonical(node));
            if (idx < 0 || idx >= all.Count) return;
            var at = all[idx].Obj("attrs") ?? new JObj();
            at["latex"] = latex;
            all[idx]["attrs"] = at;
            e.CommitNode(v, n, "attrs");
            v.Rebuild(n);
        }
        field.Submitted += Apply;
        field.Escaped += Close;
        var p = Open(anchor, new Rect(0, anchor.ActualHeight - 4, 1, 1), Card(K.Row(6, K.Grow(field), K.Primary(L.T("common.ok"), Apply)), 380), focusable: true);
        kind = "math";
        p.Opened += (_, _) => field.FocusInput();
    }

    // ================= 块菜单、右键菜单 =================

    public static void ShowBlockMenu(PageEditor e, TopBlockView v, FrameworkElement anchor)
    {
        var ids = e.SelectedIds.Count > 0 ? e.SelectedIds : new List<string> { v.Id };
        var items = new List<MenuSpec?>
        {
            new(L.T("editor.turnInto"), null, "refresh", Sub: TurnIntoMenu(e, v).Where(x => x != null).Cast<MenuSpec>().ToList()),
            new(L.T("editor.color"), null, "palette", Sub: ColorMenu(e, v, null, false).Where(x => x != null).Cast<MenuSpec>().ToList()),
            MenuSpec.Sep,
            new(L.T("editor.duplicateBlock"), () => e.DuplicateBlocks(ids), "duplicate", "Ctrl+D"),
            new(L.T("editor.copyBlockLink"), () =>
            {
                Clipboard2.SetText("lemon://page/" + e.PageId + "#" + v.Id);
                Toast.Success(L.T("common.copied"));
            }, "link"),
            new(L.T("win.editor.moveUp"), () => e.MoveBlocks(ids, -1), "arrow-up", "Ctrl+Shift+Up"),
            new(L.T("win.editor.moveDown"), () => e.MoveBlocks(ids, 1), "arrow-down", "Ctrl+Shift+Down"),
            new(L.T("win.bookmark.heading"), () => Ui.Run(() => BookmarkHeading(e, v)), "star", Enabled: v.Node.Str("type") == "heading"),
            new(L.T("editor.comment"), () => e.Page?.StartComment(Json.O("block", v.Id, "leaf", 0, "from", 0, "to", 0, "quote", Leaves.ReadableText(v.Node))), "comment"),
            new(L.T("editor.addToChat"), () => MainWindow.Instance?.Agent.AddRef(Json.O("kind", "selection", "id", v.Id, "page_id", e.PageId, "block_ids", Json.A(ids), "text", Leaves.ReadableText(v.Node), "title", e.Page?.Title ?? "")), "assistant"),
            MenuSpec.Sep,
            new(L.T("editor.deleteBlock"), () => e.DeleteBlocks(ids), "trash", "Del", Danger: true),
        };
        K.ShowMenuBelow(anchor, items);
    }

    private static async Task BookmarkHeading(PageEditor e, TopBlockView v)
    {
        try
        {
            await Workspaces.Store(e.Ws).AddBookmark("block", e.PageId, v.Id, title: Leaves.ReadableText(v.Node));
            Toast.Success(L.T("win.bookmark.added"));
        }
        catch (Exception ex) { Toast.Error(ex); }
    }

    public static void ShowLeafContextMenu(PageEditor e, TopBlockView v, ILeaf l)
    {
        var (a, h) = l.Selection;
        var hasSel = a != h;
        var items = new List<MenuSpec?>();
        // 拼写建议（§14.5：拼写检查、系统查词）
        if (l is LeafEditor le && le.GetSpellingError(le.CaretPosition) is { } err)
        {
            foreach (var s in err.Suggestions.Take(6)) { var sug = s; items.Add(new MenuSpec(sug, () => err.Correct(sug))); }
            items.Add(new MenuSpec(L.T("win.editor.ignoreSpelling"), () => err.IgnoreAll()));
            items.Add(MenuSpec.Sep);
        }
        items.Add(new MenuSpec(L.T("win.editor.cut"), () => ApplicationCommands.Cut.Execute(null, l.View is Grid g ? g.Children[0] as IInputElement : l.View), "close", "Ctrl+X", Enabled: hasSel && e.Editable));
        items.Add(new MenuSpec(L.T("common.copy"), () => ApplicationCommands.Copy.Execute(null, l.View is Grid g2 ? g2.Children[0] as IInputElement : l.View), "copy", "Ctrl+C", Enabled: hasSel));
        items.Add(new MenuSpec(L.T("win.editor.paste"), () => { if (Clipboard.GetDataObject() is { } d) e.Paste(v, l, d); }, "download", "Ctrl+V", Enabled: e.Editable));
        if (hasSel)
        {
            items.Add(MenuSpec.Sep);
            items.Add(new MenuSpec(L.T("editor.link"), () => ShowLinkEditor(e, v, l), "link", "Ctrl+K", Enabled: e.Editable));
            items.Add(new MenuSpec(L.T("editor.comment"), () => e.StartCommentFromSelection(v, l), "comment", "Ctrl+Shift+M"));
            items.Add(new MenuSpec(L.T("editor.addToChat"), () =>
            {
                var t = l.PlainText;
                var from = Math.Min(a, h);
                MainWindow.Instance?.Agent.AddRef(Json.O("kind", "selection", "id", v.Id, "page_id", e.PageId, "block_ids", Json.A(v.Id), "text", t.Substring(from, Math.Min(t.Length, Math.Max(a, h)) - from), "title", e.Page?.Title ?? ""));
            }, "assistant"));
            items.Add(new MenuSpec(L.T("win.editor.searchWeb"), () =>
            {
                var t = l.PlainText;
                var from = Math.Min(a, h);
                Shell.OpenUrl("https://www.bing.com/search?q=" + Uri.EscapeDataString(t.Substring(from, Math.Min(t.Length, Math.Max(a, h)) - from)));
            }, "globe"));
        }
        items.Add(MenuSpec.Sep);
        items.Add(new MenuSpec(L.T("editor.turnInto"), null, "refresh", Sub: TurnIntoMenu(e, v).Where(x => x != null).Cast<MenuSpec>().ToList()));
        var m = K.Menu(items);
        m.PlacementTarget = l.View;
        m.IsOpen = true;
    }

    // ================= 代码语言 =================

    private static readonly string[] Languages =
    {
        "plaintext", "bash", "c", "cpp", "csharp", "css", "diff", "dockerfile", "go", "graphql", "html", "ini", "java", "javascript", "json", "kotlin", "latex", "lua",
        "makefile", "markdown", "nginx", "objectivec", "perl", "php", "powershell", "protobuf", "python", "r", "ruby", "rust", "scala", "scss", "shell", "sql", "swift", "toml",
        "typescript", "vbnet", "xml", "yaml", "mermaid",
    };

    public static void PickLanguage(FrameworkElement anchor, string current, Action<string> picked)
    {
        var field = new Field("", L.T("common.search"));
        var col = new StackPanel();
        void Render()
        {
            col.Children.Clear();
            foreach (var l in Languages.Where(x => field.Text.Length == 0 || x.Contains(field.Text.ToLowerInvariant())))
            {
                var b = new Btn { Child = K.Row(6, K.Text(l, 13.5), K.Spacer(), l == current ? K.Icon("check", 14, TK.Accent) : null), Height = Theme.MenuItemHeight, Padding = new Thickness(8, 0, 8, 0), CornerRadius = new CornerRadius(4) };
                var lang = l;
                b.Click += () =>
                {
                    Close();
                    picked(lang);
                };
                col.Children.Add(b);
            }
        }
        field.Changed += _ => Render();
        field.Submitted += () =>
        {
            var first = Languages.FirstOrDefault(x => x.Contains(field.Text.ToLowerInvariant()));
            Close();
            if (first != null) picked(first);
        };
        field.Escaped += Close;
        Render();
        var p = Open(anchor, new Rect(0, anchor.ActualHeight - 4, 1, 1), Card(K.Col(4, field, new ScrollViewer { Content = col, MaxHeight = 280, VerticalScrollBarVisibility = ScrollBarVisibility.Auto }), 220), focusable: true);
        kind = "lang";
        p.Opened += (_, _) => field.FocusInput();
    }
}

/// <summary>按住 Ctrl 悬停页面链接：页面预览浮窗（§14.6，同 Obsidian 页面预览），只读显示前几块的文字</summary>
internal static class PagePreview
{
    private static Popup? popup;

    public static void Show(FrameworkElement anchor, string ws, string pageId)
    {
        Hide();
        var col = new StackPanel { Width = 380 };
        var card = new Border { Child = new ScrollViewer { Content = col, MaxHeight = 320, VerticalScrollBarVisibility = ScrollBarVisibility.Auto }, Padding = new Thickness(14, 10, 14, 12), CornerRadius = new CornerRadius(Theme.RadiusM), BorderThickness = new Thickness(1), Margin = new Thickness(0, 0, 14, 14) };
        card.SetResourceReference(Border.BackgroundProperty, TK.Elevated);
        card.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        card.Effect = new DropShadowEffect { BlurRadius = 18, ShadowDepth = 4, Direction = 270, Opacity = 0.18, Color = Colors.Black };
        popup = new Popup { Child = card, PlacementTarget = anchor, Placement = PlacementMode.Bottom, AllowsTransparency = true, StaysOpen = false };
        anchor.MouseLeave += OnLeave;
        popup.IsOpen = true;
        col.Children.Add(K.Spin());
        Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Get(ws, $"/api/pages/{pageId}");
                col.Children.Clear();
                var page = r.Obj("page") ?? new JObj();
                col.Children.Add(K.Row(8, PageIcon.Make(page.Str("icon"), page.Str("kind"), 20), K.Title(page.Str("title").Length > 0 ? page.Str("title") : L.T("common.untitled"), 17)));
                foreach (var b in r.ArrOrEmpty("blocks").Objs().Take(12))
                {
                    var text = Leaves.ReadableText(b.Obj("data") ?? new JObj());
                    if (text.Length == 0) continue;
                    var t = K.Text(text.Length > 400 ? text.Substring(0, 400) + "…" : text, b.Str("type") == "heading" ? 15 : 13.5, TK.Text2, b.Str("type") == "heading" ? FontWeights.SemiBold : FontWeights.Normal, wrap: true);
                    t.Margin = new Thickness(0, 6, 0, 0);
                    col.Children.Add(t);
                }
            }
            catch (Exception e)
            {
                col.Children.Clear();
                col.Children.Add(K.Error(Errors.Text(e)));
            }
        });

        void OnLeave(object s, MouseEventArgs e)
        {
            anchor.MouseLeave -= OnLeave;
            Ui.After(250, () => { if (popup?.IsMouseOver != true) Hide(); });
        }
    }

    public static void Hide()
    {
        if (popup == null) return;
        popup.IsOpen = false;
        popup.PlacementTarget = null;
        popup.Child = null;
        popup = null;
    }
}
