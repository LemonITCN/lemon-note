using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 右侧面板（§13.3）：大纲（标题树，点击跳转，当前位置高亮）/ 反向链接（含未链接提及）/ 出链 / 标签 / 局部图谱 / 评论 / 页面信息（字数、字符数、创建修改时间与人）。
/// 跟着当前格子的页面走；面板关着或切到别的分页时不保留视图（§14.8）。
/// </summary>
internal sealed class RightPanel : Border
{
    private readonly MainWindow main;
    private readonly Flex tabs = new() { Horizontal = true, Spacing = 0 };
    private readonly Border content = new();
    private string tab = "outline";
    private bool visible;
    private PageView? page;
    private IDisposable? disposable;
    private string currentBlock = "";
    private JObj? pendingDraft;

    private static readonly (string Id, string Icon, string Key)[] Tabs =
    {
        ("outline", "toc", "win.right.outline"), ("backlinks", "link", "win.right.backlinks"), ("outgoing", "arrow-up-right", "win.right.outgoing"),
        ("tags", "hash", "win.right.tags"), ("graph", "graph", "win.right.localGraph"), ("comments", "comment", "comments.title"), ("info", "info", "win.right.info"),
    };

    public RightPanel(MainWindow main)
    {
        this.main = main;
        SetResourceReference(BackgroundProperty, TK.Bg);
        tab = UiState.Section("layout").Str("rightTab", "outline");
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        var head = K.Box(tabs, null, 0, TK.Border, new Thickness(8, 4, 8, 4), new Thickness(0, 0, 0, 1));
        head.Height = 40;
        g.Children.Add(head);
        Grid.SetRow(content, 1);
        g.Children.Add(content);
        Child = g;
        PageView.Current.Watch(this, () => Ui.Coalesce(this, Refresh));
        main.Workbench.ActiveChanged.Watch(this, () => Ui.Coalesce(this, Refresh));
        LayoutUpdated += (_, _) => UpdateInset(head);
    }

    private bool inset;

    /// <summary>面板顶部在右上角窗口按钮下面：留出位置</summary>
    private void UpdateInset(Border head)
    {
        if (!visible) return;
        var want = true;
        if (want == inset) return;
        inset = want;
        head.Padding = new Thickness(8, 4, MainWindow.CaptionButtonsWidth + 4, 4);
    }

    public string CurrentTab => tab;

    public void SetVisible(bool on)
    {
        visible = on;
        Refresh();
    }

    public void Show(string t)
    {
        tab = t;
        UiState.Section("layout")["rightTab"] = t;
        UiState.Changed();
        Refresh(force: true);
    }

    public void OnFocusBlock(string blockId)
    {
        currentBlock = blockId;
        if (visible && tab == "outline") Ui.Coalesce(content, () => Refresh(true));
    }

    public void StartCommentDraft(JObj draft)
    {
        pendingDraft = draft;
        Show("comments");
    }

    private void BuildTabs()
    {
        tabs.Children.Clear();
        foreach (var (id, icon, key) in Tabs)
        {
            var b = K.IconButton(icon, L.T(key), () => Show(id), 16, 30, id == tab);
            tabs.Children.Add(b);
        }
    }

    private string shownKey = "";

    private void Refresh() => Refresh(false);

    private void Refresh(bool force)
    {
        BuildTabs();
        if (!visible)
        {
            Release();
            shownKey = "";
            return;
        }
        var p = main.Workbench.ActivePage;
        var key = tab + "|" + (p?.Ws ?? "") + "|" + (p?.PageId ?? "") + "|" + (p?.Data != null);
        // 评论与图谱是有状态的视图：同一个页面不重建
        if (!force && key == shownKey && tab is "comments" or "graph") return;
        if (!force && key == shownKey && tab is "backlinks" or "outgoing" or "tags") return;
        shownKey = key;
        page = p;
        Release();
        if (p == null || p.Data == null)
        {
            content.Child = K.Center(K.Faint(L.T("win.right.noPage")));
            return;
        }
        switch (tab)
        {
            case "outline": content.Child = Outline(p); break;
            case "backlinks": content.Child = Links(p, true); break;
            case "outgoing": content.Child = Links(p, false); break;
            case "tags": content.Child = TagsView(p); break;
            case "graph":
            {
                var g = new LocalGraphView(p.Ws, p.PageId);
                disposable = g;
                content.Child = g;
                break;
            }
            case "comments":
            {
                var c = new CommentsPanel(p.Ws, p.PageId, p);
                disposable = c;
                content.Child = c;
                if (pendingDraft != null && pendingDraft.Str("page_id") == p.PageId) c.StartDraft(pendingDraft);
                pendingDraft = null;
                break;
            }
            default: content.Child = Info(p); break;
        }
    }

    private void Release()
    {
        disposable?.Dispose();
        disposable = null;
        content.Child = null;
    }

    private static ScrollViewer List(UIElement c)
    {
        var sv = K.Scroll(c);
        sv.Padding = new Thickness(8, 8, 8, 16);
        return sv;
    }

    // ---------- 大纲 ----------

    private UIElement Outline(PageView p)
    {
        var col = new StackPanel();
        var items = p.Editor?.Outline() ?? new List<(string Id, int Level, string Text)>();
        if (items.Count == 0) col.Children.Add(K.Margin(K.Faint(L.T("win.right.noHeadings")), 8));
        var minLevel = items.Count > 0 ? items.Min(i => i.Level) : 1;
        // 当前位置：光标所在块之前最近的标题
        var currentHeading = "";
        if (p.Editor != null && currentBlock.Length > 0)
        {
            var ids = p.Editor.Blocks.Select(BlockLedger.IdOf).ToList();
            var at = ids.IndexOf(currentBlock);
            foreach (var it in items) if (ids.IndexOf(it.Id) <= at) currentHeading = it.Id;
        }
        foreach (var (id, level, text) in items)
        {
            var on = id == currentHeading;
            var b = new Btn { Child = K.Text(text.Length > 0 ? text : L.T("common.untitled"), 13.5, on ? TK.Text : TK.Text2, on ? FontWeights.Medium : FontWeights.Normal), Padding = new Thickness(8 + (level - minLevel) * 14, 4, 8, 4), CornerRadius = new CornerRadius(4) };
            if (on) b.NormalKey = TK.Hover;
            b.UpdateLook();
            var bid = id;
            b.Click += () => p.RevealBlock(bid);
            col.Children.Add(b);
        }
        if (p.Editor != null) p.Editor.OutlineChanged.Watch(col, () => Ui.Coalesce(content, () => Refresh(true)));
        return List(col);
    }

    // ---------- 反向链接 / 出链（§13.2） ----------

    private UIElement Links(PageView p, bool back)
    {
        var col = new StackPanel();
        col.Children.Add(K.Spin());
        Ui.Run(async () =>
        {
            JObj r;
            try { r = await Api.Get(p.Ws, $"/api/links/{p.PageId}"); }
            catch (Exception e)
            {
                col.Children.Clear();
                col.Children.Add(K.Margin(K.Error(Errors.Code(e) is "not_found" or "http_404" ? L.T("win.right.linksUnsupported") : Errors.Text(e)), 8));
                return;
            }
            col.Children.Clear();
            var list = r.ArrOrEmpty(back ? "backlinks" : "outgoing").Objs().ToList();
            col.Children.Add(K.Margin(K.Text(L.T(back ? "win.right.linkedCount" : "win.right.outgoingCount", "n", list.Count), 12.5, TK.Text3, FontWeights.Medium), 8, 4, 8, 4));
            foreach (var item in list) col.Children.Add(LinkItem(p, item));
            if (back)
            {
                var unlinked = r.ArrOrEmpty("unlinked").Objs().ToList();
                if (unlinked.Count > 0)
                {
                    col.Children.Add(K.Margin(K.Text(L.T("win.right.unlinked", "n", unlinked.Count), 12.5, TK.Text3, FontWeights.Medium), 8, 14, 8, 4));
                    foreach (var u in unlinked) col.Children.Add(UnlinkedItem(p, u));
                }
            }
        });
        return List(col);
    }

    private UIElement LinkItem(PageView p, JObj item)
    {
        var pageId = item.Str("page", item.Str("target", item.Str("id")));
        var kind = item.Str("kind", "page");
        var title = item.Str("title", L.T("common.untitled"));
        var head = new Btn { Child = K.Row(6, K.Icon(kind == "unresolved" ? "page-empty" : kind == "file" ? "paperclip" : "page", 15, TK.Text2), K.Grow(K.Text(title, 13.5, kind == "unresolved" ? TK.Text3 : TK.Text, FontWeights.Medium))), Padding = new Thickness(8, 4, 8, 4), CornerRadius = new CornerRadius(4) };
        head.Click += () =>
        {
            if (kind == "unresolved") return;
            main.Workbench.OpenPage(p.Ws, pageId, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
        };
        var col = K.Col(2, head);
        if (item.Str("path").Length > 0) col.Children.Add(K.Margin(K.Faint(item.Str("path"), 12), 30, 0, 8, 2));
        foreach (var b in item.ArrOrEmpty("blocks").Objs().Take(5))
        {
            var snip = new Btn { Child = K.Text(b.Str("snippet"), 12.5, TK.Text2, wrap: true), Padding = new Thickness(30, 2, 8, 4), CornerRadius = new CornerRadius(4) };
            var bid = b.Str("id");
            snip.Click += () => main.Workbench.OpenPage(p.Ws, pageId, Keyboard.Modifiers.HasFlag(ModifierKeys.Control), bid);
            col.Children.Add(snip);
        }
        col.Margin = new Thickness(0, 0, 0, 6);
        return col;
    }

    private UIElement UnlinkedItem(PageView p, JObj u)
    {
        var pageId = u.Str("page");
        var store = Workspaces.Store(p.Ws);
        var title = u.Str("title", store.Page(pageId)?.DisplayTitle ?? L.T("common.untitled"));
        var link = K.Link(L.T("win.right.link"), () => Ui.Run(async () =>
        {
            try
            {
                // §15.1：取那一页，在块里把第一处标题或别名换成页面提及，带合并基准经块操作接口提交
                var doc = await Api.Get(p.Ws, $"/api/pages/{pageId}");
                var rows = doc.ArrOrEmpty("blocks").Objs().ToList();
                var blockId = u.Str("block");
                var me = store.Page(p.PageId);
                var label = me?.DisplayTitle ?? p.Title;
                var texts = new List<string> { u.Str("text"), label }.Concat(me?.Raw.Strs("aliases") ?? new List<string>()).ToList();
                JObj? row = null, changed = null;
                foreach (var b in rows.OrderBy(b => b.Str("id") == blockId ? 0 : 1))
                {
                    if (b["data"] is not JObj data) continue;
                    if ((changed = MentionLink.Apply(data, p.PageId, label, texts)) != null) { row = b; break; }
                }
                if (row == null || changed == null) { Refresh(true); return; }
                var op = Json.O("op", "put", "id", row.Str("id"), "type", changed.Str("type", row.Str("type")), "data", changed, "position", row.Str("position"),
                    "base_version", row.Long("version"), "base_data", row["data"]);
                if (row.Long("seq") > 0) op["base_seq"] = row.Long("seq");
                await Api.Post(p.Ws, $"/api/pages/{pageId}/ops", Json.O("ops", Json.A(op)));
                Refresh(true);
            }
            catch (Exception e) { Toast.Error(e); }
        }));
        var open = new Btn { Child = K.Col(2, K.Text(title, 13.5, TK.Text, FontWeights.Medium), K.Text(u.Str("snippet"), 12.5, TK.Text2, wrap: true)), Padding = new Thickness(8, 4, 8, 4), CornerRadius = new CornerRadius(4) };
        open.Click += () => main.Workbench.OpenPage(p.Ws, pageId, false, u.Str("block"));
        return K.Row(4, K.Grow(open), p.CanEdit ? K.Top(K.Margin(link, 0, 6, 8, 0)) : null);
    }

    // ---------- 标签 ----------

    private UIElement TagsView(PageView p)
    {
        var col = new StackPanel();
        col.Children.Add(K.Spin());
        Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Get(p.Ws, "/api/tags", Json.O("space", p.SpaceId));
                col.Children.Clear();
                // 这个页面的标签：属性 tags + 正文里的 #标签
                var mine = new SortedSet<string>(StringComparer.OrdinalIgnoreCase);
                if (p.Data?.Obj("props")?.Obj("tags") is { } tp) foreach (var t in tp.ArrOrEmpty("value").Strs()) mine.Add(t);
                if (p.Editor != null) foreach (var b in p.Editor.Blocks) foreach (var (_, _, tag) in Tags.Find(Leaves.ReadableText(b))) mine.Add(tag);
                if (mine.Count > 0)
                {
                    col.Children.Add(K.Margin(K.Text(L.T("win.right.pageTags"), 12.5, TK.Text3, FontWeights.Medium), 8, 4, 8, 4));
                    var wrap = new WrapPanel { Margin = new Thickness(8, 0, 8, 8) };
                    foreach (var t in mine) wrap.Children.Add(TagChip(t, -1));
                    col.Children.Add(wrap);
                }
                col.Children.Add(K.Margin(K.Text(L.T("win.right.allTags"), 12.5, TK.Text3, FontWeights.Medium), 8, 8, 8, 4));
                void Walk(JArr nodes, int depth)
                {
                    foreach (var n in nodes.Objs())
                    {
                        var name = n.Str("tag", n.Str("name"));
                        var row = TagChip(name, n.Int("count"));
                        row.Margin = new Thickness(8 + depth * 14, 2, 8, 2);
                        col.Children.Add(row);
                        Walk(n.ArrOrEmpty("children"), depth + 1);
                    }
                }
                Walk(r.ArrOrEmpty("tags"), 0);
            }
            catch (Exception e)
            {
                col.Children.Clear();
                col.Children.Add(K.Margin(K.Error(Errors.Text(e)), 8));
            }
        });
        return List(col);
    }

    private static FrameworkElement TagChip(string tag, int count)
    {
        var b = new Btn { Child = K.Row(4, K.Text("#" + tag, 13, TK.Accent), count >= 0 ? K.Faint(count.ToString(), 12) : null), Padding = new Thickness(6, 2, 6, 2), CornerRadius = new CornerRadius(10), NormalKey = TK.AccentSoft, Margin = new Thickness(0, 0, 4, 4), HorizontalAlignment = HorizontalAlignment.Left };
        b.UpdateLook();
        b.Click += () => SearchDialog.Show("#" + tag);
        return b;
    }

    // ---------- 页面信息 ----------

    private UIElement Info(PageView p)
    {
        var page = p.Data!.ObjOrEmpty("page");
        var store = Workspaces.Store(p.Ws);
        var text = p.Editor != null ? string.Join("\n", p.Editor.Blocks.Select(Leaves.ReadableText)) : "";
        var words = WordCount.Count(text);
        var chars = text.Count(c => !char.IsWhiteSpace(c));
        Grid Row(string k, string v) => K.FormRow(k, K.Text(v, 13.5, TK.Text, wrap: true), labelWidth: 110);
        var col = K.Col(0,
            Row(L.T("win.right.words"), words.ToString("N0")),
            Row(L.T("win.right.chars"), chars.ToString("N0")),
            Row(L.T("win.right.blocks"), (p.Editor?.Blocks.Count ?? 0).ToString()),
            Row(L.T("win.right.created"), Fmt.Date(page.Num("created_at"), true) + " · " + store.UserName(page.Str("created_by"))),
            Row(L.T("win.right.updated"), Fmt.Date(page.Num("updated_at"), true) + " · " + store.UserName(page.Str("updated_by"))),
            Workspaces.Get(p.Ws)?.IsVault == true ? K.Link(L.T("win.page.reveal"), p.RevealInExplorer) : null);
        col.Margin = new Thickness(12);
        if (p.Editor != null) p.Editor.OutlineChanged.Watch(col, () => { });
        return List(col);
    }
}

/// <summary>字数统计（同 Obsidian：中日韩文字每个字算一个词，其余按空白与标点分词）</summary>
internal static class WordCount
{
    public static int Count(string s)
    {
        var n = 0;
        var inWord = false;
        foreach (var c in s)
        {
            if (c >= 0x3040 && c <= 0x30ff || c >= 0x3400 && c <= 0x9fff || c >= 0xac00 && c <= 0xd7af || c >= 0xf900 && c <= 0xfaff)
            {
                n++;
                inWord = false;
            }
            else if (char.IsLetterOrDigit(c) || c == '\'' || c == '_')
            {
                if (!inWord) n++;
                inWord = true;
            }
            else inWord = false;
        }
        return n;
    }
}
