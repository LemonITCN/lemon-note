using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 数据库视图（网页版 DatabaseView.vue + ViewBar.vue）：整页数据库 inline=false（标题由页面头部显示），正文里的内嵌数据库块 inline=true
/// （上方显示可点的数据库标题）。视图标签栏（点当前视图：重命名、换布局、删除；「+」新建视图）、右侧工具（搜索、筛选、排序、分组、属性、布局选项、新建），
/// 下面是当前视图。释放时解除实时订阅、释放子视图与本数据库用过的位图（§14.8）。
/// </summary>
internal sealed class DatabaseView : Border, IDisposable
{
    private readonly string ws;
    private readonly string databaseId;
    private readonly bool inline;
    private readonly PageView? host;
    private readonly DbState db;
    private readonly Region bar;
    private readonly Border body = new();
    private readonly CountedResource counted = new("block_view");
    private DbViewBase? current;
    private string currentKey = "";
    private bool searching;
    private Field? searchField;
    private bool disposed;

    /// <summary>位图缓存的所有者（画廊封面）：释放时一起释放</summary>
    public readonly object BitmapOwner = new();

    public DatabaseView(string ws, string databaseId, string viewId, bool inline, PageView? host)
    {
        this.ws = ws;
        this.databaseId = databaseId;
        this.inline = inline;
        this.host = host;
        db = new DbState(ws, databaseId, viewId);
        bar = new Region(BuildBar, false);
        var col = new Grid();
        col.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        col.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        col.Children.Add(bar);
        Grid.SetRow(body, 1);
        body.Margin = new Thickness(0, 6, 0, 0);
        col.Children.Add(body);
        Child = col;
        Margin = inline ? new Thickness(0, 4, 0, 8) : new Thickness(0);
        db.Changed.Watch(this, () => Ui.Coalesce(this, Refresh));
        Theme.Changed.Watch(this, () => Ui.Coalesce(this, Refresh));
        body.Child = K.Margin(K.Spin(), 8);
        // 内嵌在正文里时：数据库里的按键（回车、退格、方向键）到这里为止，不再冒泡给编辑器当成正文编辑
        KeyDown += (_, e) =>
        {
            if (inline && Keyboard.FocusedElement is DependencyObject d && IsDescendant(d)) e.Handled = true;
        };
        Ui.Run(async () =>
        {
            await Workspaces.Store(ws).LoadUsers();
            await db.Load();
        });
    }

    public DbState State => db;

    private bool IsDescendant(DependencyObject d)
    {
        for (var x = d; x != null; x = VisualTreeHelper.GetParent(x) ?? LogicalTreeHelper.GetParent(x))
            if (ReferenceEquals(x, this)) return true;
        return false;
    }

    private void Refresh()
    {
        if (disposed) return;
        bar.Refresh();
        if (db.Error.Length > 0 && db.Views.Count == 0)
        {
            DisposeCurrent();
            body.Child = K.Box(K.Row(8, K.Icon("warning", 15, TK.Warning), K.Grow(K.Text(db.Error, 13.5, TK.Text2, wrap: true)), K.Link(L.T("common.retry"), () => Ui.Run(db.Load))), TK.BgSoft, Theme.RadiusM, null, new Thickness(12));
            return;
        }
        if (db.Loading && db.Views.Count == 0) return;
        // 视图换了或布局换了才换子视图；其他变化（筛选、列宽、可见属性）子视图跟着查询结果重建
        var key = db.ViewId + "|" + db.ViewType;
        if (key != currentKey || current == null)
        {
            DisposeCurrent();
            currentKey = key;
            current = db.ViewType switch
            {
                "board" => new DbBoardView(db, this),
                "list" => new DbListView(db, this),
                "gallery" => new DbGalleryView(db, this),
                "calendar" => new DbCalendarView(db, this),
                "timeline" => new DbTimelineView(db, this),
                "chart" => new DbChartView(db, this),
                _ => new DbTableView(db, this),
            };
            body.Child = current;
        }
        else current.Rebuild();
    }

    private void DisposeCurrent()
    {
        if (current == null) return;
        body.Child = null;
        current.Dispose();
        current = null;
        currentKey = "";
    }

    // ================= 视图栏 =================

    private UIElement BuildBar()
    {
        var tabs = new WrapPanel { VerticalAlignment = VerticalAlignment.Center };
        if (inline && db.Page != null)
        {
            var title = db.Title.Length > 0 ? db.Title : L.T("common.untitled");
            var tl = new Btn { Child = K.Row(6, PageIcon.Make(db.Page.Str("icon"), "database", 18), K.Text(title, 17, TK.Text, FontWeights.SemiBold)), Padding = new Thickness(2, 2, 8, 2), CornerRadius = new CornerRadius(Theme.RadiusS), Margin = new Thickness(0, 0, 0, 4) };
            tl.Click += () => DbKit.OpenRow(ws, databaseId);
            K.Tip(tl, L.T("common.open"));
            return K.Col(0, tl, BarRow(tabs));
        }
        return BarRow(tabs);
    }

    private FrameworkElement BarRow(WrapPanel tabs)
    {
        foreach (var v in db.Views)
        {
            var vid = v.Str("id");
            var on = vid == db.View?.Str("id");
            var b = new Btn
            {
                Child = K.Row(5, K.Icon(DbKit.ViewIcon(v.Str("type")), 15, on ? TK.Text : TK.Text3), K.Text(v.Str("name").Length > 0 ? v.Str("name") : DbKit.ViewName(v.Str("type")), 13.5, on ? TK.Text : TK.Text2, on ? FontWeights.Medium : FontWeights.Normal)),
                Padding = new Thickness(7, 0, 8, 0), Height = 30, CornerRadius = new CornerRadius(Theme.RadiusS),
            };
            if (on)
            {
                // 当前视图下面一道横线（同 Notion）
                var g = new Grid();
                var line = new Border { Height = 2, VerticalAlignment = VerticalAlignment.Bottom, Margin = new Thickness(6, 0, 6, 0) };
                line.SetResourceReference(Border.BackgroundProperty, TK.Text);
                g.Children.Add(b);
                g.Children.Add(line);
                b.Click += () => { if (db.CanEdit) K.ShowMenuBelow(b, ViewMenu(v)); };
                tabs.Children.Add(g);
            }
            else
            {
                b.Click += () => db.SelectView(vid);
                b.ContextMenu = db.CanEdit ? K.Menu(ViewMenu(v)) : null;
                tabs.Children.Add(b);
            }
        }
        if (db.CanEdit)
        {
            Btn? add = null;
            add = K.IconButton("plus", L.T("win.db.newView"), () => K.ShowMenuBelow(add!, DbKit.ViewTypes.Select(t => (MenuSpec?)new MenuSpec(DbKit.ViewName(t), () => Ui.Run(() => db.AddView(t, DbKit.ViewName(t))), DbKit.ViewIcon(t)))), 15, 28);
            tabs.Children.Add(add);
        }

        var tools = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
        // 搜索
        if (searching)
        {
            searchField ??= new Field(db.Search, L.T("common.search")) { Width = 180 };
            searchField.Changed -= OnSearch;
            searchField.Changed += OnSearch;
            searchField.Escaped -= CloseSearch;
            searchField.Escaped += CloseSearch;
            searchField.Margin = new Thickness(0, 0, 4, 0);
            Region.Detach(searchField);
            tools.Children.Add(searchField);
        }
        else tools.Children.Add(K.IconButton("search", L.T("common.search"), () =>
        {
            searching = true;
            bar.Refresh();
            Ui.Post(() => searchField?.FocusInput(), System.Windows.Threading.DispatcherPriority.Input);
        }, 15, 28));
        var cfg = db.ViewConfig;
        var fcount = (cfg.Obj("filter")?.Arr("and") ?? cfg.Obj("filter")?.Arr("or"))?.Count ?? 0;
        var scount = cfg.ArrOrEmpty("sorts").Count;
        Btn? filterBtn = null, sortBtn = null, groupBtn = null, propsBtn = null, layoutBtn = null;
        filterBtn = ToolWithCount("filter", L.T("win.db.filter"), fcount, () => FilterEditor.Show(db, filterBtn!));
        sortBtn = ToolWithCount("sort", L.T("win.db.sort"), scount, () => SortEditor.Show(db, sortBtn!));
        tools.Children.Add(filterBtn);
        tools.Children.Add(sortBtn);
        if (db.ViewType is not ("calendar" or "timeline" or "chart"))
        {
            var gp = db.Prop(cfg.ObjOrEmpty("group_by").Str("prop"));
            groupBtn = ToolWithCount("group", L.T("db.groupBy") + (gp != null ? "：" + gp.Str("name") : ""), gp != null ? 1 : 0, () => K.ShowMenuBelow(groupBtn!, GroupMenu()));
            tools.Children.Add(groupBtn);
        }
        propsBtn = K.IconButton("eye", L.T("db.properties"), () => VisibleEditor.Show(db, propsBtn!), 15, 28);
        tools.Children.Add(propsBtn);
        layoutBtn = K.IconButton("settings", L.T("db.layout"), () => LayoutOptions(layoutBtn!), 15, 28);
        tools.Children.Add(layoutBtn);
        if (db.CanEdit)
        {
            var nb = K.Button(L.T("db.newRow"), () => Ui.Run(NewRow), "plus", BtnKind.Primary, height: 28);
            nb.Margin = new Thickness(6, 0, 0, 0);
            tools.Children.Add(nb);
        }
        var g2 = new Grid();
        g2.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        g2.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        g2.Children.Add(tabs);
        Grid.SetColumn(tools, 1);
        g2.Children.Add(tools);
        var box = new Border { Child = g2, BorderThickness = new Thickness(0, 0, 0, 1), Padding = new Thickness(0, 0, 0, 2) };
        box.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        return box;
    }

    private void OnSearch(string q)
    {
        db.Search = q.Trim();
        db.Requery(250);
    }

    private void CloseSearch()
    {
        searching = false;
        if (db.Search.Length > 0)
        {
            db.Search = "";
            db.Requery(0);
        }
        if (searchField != null) searchField.Text = "";
        bar.Refresh();
    }

    private static Btn ToolWithCount(string icon, string tip, int n, Action click)
    {
        var b = new Btn { Height = 28, CornerRadius = new CornerRadius(Theme.RadiusS), Padding = new Thickness(6, 0, 6, 0), NormalKey = n > 0 ? TK.AccentSoft : null };
        b.SetResourceReference(TextElement2.ForegroundProperty, n > 0 ? TK.Accent : TK.Text2);
        b.Child = n > 0 ? K.Row(4, K.Icon(icon, 15), K.Label(n.ToString(), 12.5)) : K.Icon(icon, 15);
        b.Click += click;
        b.UpdateLook();
        K.Tip(b, tip);
        return b;
    }

    private List<MenuSpec?> ViewMenu(JObj v)
    {
        var vid = v.Str("id");
        var items = new List<MenuSpec?>
        {
            new(L.T("common.rename"), () =>
            {
                var n = Dialogs.Prompt(L.T("common.rename"), "", v.Str("name"));
                if (n == null) return;
                db.SelectView(vid);
                Ui.Run(() => db.UpdateView(new JObj(), name: n));
            }, "edit"),
            MenuSpec.Head(L.T("db.layout")),
        };
        foreach (var t in DbKit.ViewTypes)
        {
            var tt = t;
            items.Add(new MenuSpec(DbKit.ViewName(t), () =>
            {
                db.SelectView(vid);
                var patch = new JObj();
                // 换成看板时没有分组就按第一个状态 / 单选属性分组；换成日历、时间线时没有日期属性就用第一个日期属性
                if (tt == "board" && db.ViewConfig.Obj("group_by") == null && (db.Props.FirstOrDefault(p => p.Str("type") == "status") ?? db.Props.FirstOrDefault(p => p.Str("type") == "select")) is { } gp) patch["group_by"] = Json.O("prop", gp.Str("id"));
                if (tt is "calendar" or "timeline" && db.ViewConfig.Str("date_prop").Length == 0 && db.Props.FirstOrDefault(p => p.Str("type") == "date") is { } dp) patch["date_prop"] = dp.Str("id");
                Ui.Run(() => db.UpdateView(patch, type: tt));
            }, DbKit.ViewIcon(t), Checked: v.Str("type") == t));
        }
        items.Add(MenuSpec.Sep);
        items.Add(new MenuSpec(L.T("db.deleteView"), () =>
        {
            if (Dialogs.Confirm(L.T("db.deleteView"), v.Str("name"), L.T("common.delete"), true)) Ui.Run(() => db.DeleteView(vid));
        }, "trash", Enabled: db.Views.Count > 1, Danger: true));
        return items;
    }

    private List<MenuSpec?> GroupMenu()
    {
        var cur = db.ViewConfig.ObjOrEmpty("group_by");
        var items = new List<MenuSpec?> { new(L.T("common.none"), () => Ui.Run(() => db.UpdateView(Json.O("group_by", null))), Checked: cur.Str("prop").Length == 0) };
        foreach (var p in db.Props.Where(p => DbKit.Groupable(p.Str("type"))))
        {
            var pid = p.Str("id");
            items.Add(new MenuSpec(p.Str("name"), () => Ui.Run(() => db.UpdateView(Json.O("group_by", Json.O("prop", pid)))), DbKit.TypeIcon(p.Str("type")), Checked: cur.Str("prop") == pid));
        }
        var gp = db.Prop(cur.Str("prop"));
        if (gp != null)
        {
            items.Add(MenuSpec.Sep);
            if (gp.Str("type") == "date")
            {
                foreach (var by in new[] { "day", "week", "month", "year" })
                {
                    var b = by;
                    items.Add(new MenuSpec(L.T("win.db.by." + by), () => { var g = cur.Clone(); g["by"] = b; Ui.Run(() => db.UpdateView(Json.O("group_by", g))); }, Checked: cur.Str("by", "month") == by));
                }
                items.Add(MenuSpec.Sep);
            }
            items.Add(new MenuSpec(L.T("win.db.hideEmpty"), () => { var g = cur.Clone(); g["hide_empty"] = !cur.Bool("hide_empty"); Ui.Run(() => db.UpdateView(Json.O("group_by", g))); }, Checked: cur.Bool("hide_empty")));
        }
        return items;
    }

    /// <summary>布局选项：表格换行；看板 / 画廊的卡片封面与大小；日历、时间线的日期属性（时间线还可选结束日期属性）</summary>
    private void LayoutOptions(FrameworkElement anchor)
    {
        var cfg = db.ViewConfig;
        var col = new StackPanel();
        var en = db.CanEdit;
        void Row(string label, FrameworkElement c)
        {
            c.IsEnabled = en;
            col.Children.Add(K.FormRow(label, c, labelWidth: 100));
        }
        var type = db.ViewType;
        Row(L.T("db.layout"), K.Combo(DbKit.ViewTypes.Select(t => (t, DbKit.ViewName(t))), type, v => Ui.Run(() => db.UpdateView(new JObj(), type: v)), 150));
        if (type == "table")
            Row(L.T("win.db.wrap"), K.Check("", cfg.Bool("wrap"), v => Ui.Run(() => db.UpdateView(Json.O("wrap", v ? true : null)))));
        if (type is "gallery" or "board")
        {
            var covers = new List<(string, string)> { ("none", L.T("common.none")) };
            covers.AddRange(db.Props.Where(p => p.Str("type") == "files").Select(p => (p.Str("id"), p.Str("name"))));
            Row(L.T("win.db.cardCover"), K.Combo(covers, cfg.Str("card_cover", type == "gallery" ? db.Props.FirstOrDefault(p => p.Str("type") == "files")?.Str("id") ?? "none" : "none"), v => Ui.Run(() => db.UpdateView(Json.O("card_cover", v))), 150));
            Row(L.T("win.db.cardSize"), K.Combo(new[] { ("small", L.T("win.db.size.small")), ("medium", L.T("win.db.size.medium")), ("large", L.T("win.db.size.large")) }, cfg.Str("card_size", "medium"), v => Ui.Run(() => db.UpdateView(Json.O("card_size", v))), 150));
        }
        if (type is "calendar" or "timeline")
        {
            var dates = db.Props.Where(p => p.Str("type") is "date" or "created_time" or "last_edited_time").Select(p => (p.Str("id"), p.Str("name"))).ToList();
            Row(L.T("db.dateProp"), K.Combo(dates, cfg.Str("date_prop", dates.FirstOrDefault().Item1 ?? ""), v => Ui.Run(() => db.UpdateView(Json.O("date_prop", v))), 150));
            if (type == "timeline")
            {
                var ends = new List<(string, string)> { ("", L.T("win.db.sameProp")) };
                ends.AddRange(db.Props.Where(p => p.Str("type") == "date").Select(p => (p.Str("id"), p.Str("name"))));
                Row(L.T("db.endDate"), K.Combo(ends, cfg.Str("end_prop"), v => Ui.Run(() => db.UpdateView(Json.O("end_prop", v.Length > 0 ? v : null))), 150));
            }
        }
        DbPopup.Show(anchor, col, 300);
    }

    /// <summary>新建行（同网页版：表格里直接新建；其他视图新建后打开行页面）</summary>
    private async Task NewRow()
    {
        JObj? props = null;
        if (db.ViewType == "board" && db.Groups is { Count: > 0 } gs && DbGroupValue.For(db, gs[0].Str("key")) is var (pid, val) && pid.Length > 0) props = Json.O(pid, val);
        var r = await db.AddRow(props);
        if (r != null && db.ViewType != "table") DbKit.OpenRow(ws, r.Str("id"));
    }

    /// <summary>重新载入（页面恢复历史版本、外部改动后由页面调用）</summary>
    public void Reload() => Ui.Run(db.Load);

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        db.Changed.Unwatch(this);
        Theme.Changed.Unwatch(this);
        DisposeCurrent();
        db.Dispose();
        if (searchField != null)
        {
            searchField.Changed -= OnSearch;
            searchField.Escaped -= CloseSearch;
        }
        ImageLoader.ReleaseOwner(BitmapOwner);
        counted.Dispose();
    }
}
