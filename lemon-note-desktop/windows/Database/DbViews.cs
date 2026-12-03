using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shapes;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 七种视图的公共部分：持有数据库状态与所在的 DatabaseView，查询结果变化时 Rebuild；Dispose 时解除订阅、释放子视图。
/// </summary>
internal abstract class DbViewBase : Border, IDisposable
{
    protected readonly DbState Db;
    protected readonly DatabaseView Host;
    private readonly CountedResource counted = new("block_view");
    protected bool Disposed;

    protected DbViewBase(DbState db, DatabaseView host)
    {
        Db = db;
        Host = host;
        db.ResultChanged.Watch(this, () => Ui.Coalesce(this, SafeRebuild));
    }

    protected void SafeRebuild()
    {
        if (Disposed) return;
        try { Rebuild(); }
        catch (Exception e)
        {
            Log.Error("数据库视图重建出错：" + e);
            Child = K.Margin(K.Error(e.Message), 8);
        }
    }

    public abstract void Rebuild();

    public virtual void Dispose()
    {
        if (Disposed) return;
        Disposed = true;
        Db.ResultChanged.Unwatch(this);
        counted.Dispose();
    }

    /// <summary>行的标题（空标题显示「无标题」）</summary>
    protected static string RowTitle(JObj row) => row.Str("title").Length > 0 ? row.Str("title") : L.T("common.untitled");

    /// <summary>行的图标 + 标题，点了打开行页面（Ctrl 新标签）</summary>
    protected FrameworkElement TitleLink(JObj row, double size = 14, bool wrap = false)
    {
        var t = K.Text(RowTitle(row), size, TK.Text, FontWeights.Medium, wrap: wrap);
        var r = K.Row(6, row.Str("icon").Length > 0 ? PageIcon.Make(row.Str("icon"), "page", size + 1) : null, t);
        return r;
    }
}

/// <summary>行的右键菜单（表格、列表、看板、画廊、日历、时间线共用）</summary>
internal static class DbRowMenu
{
    public static List<MenuSpec?> For(DbState db, JObj row)
    {
        var id = row.Str("id");
        return new List<MenuSpec?>
        {
            new(L.T("common.open"), () => MainWindow.Instance?.Workbench.OpenPage(db.Ws, id), "arrow-up-right"),
            new(L.T("win.tab.openNew"), () => MainWindow.Instance?.Workbench.OpenPage(db.Ws, id, true), "plus", "Ctrl+Click"),
            new(L.T("win.pane.openRight"), () =>
            {
                var wb = MainWindow.Instance?.Workbench;
                wb?.Split(wb.ActiveGroup, "right", new TabState { Ws = db.Ws, Kind = "page", Target = id });
            }, "columns"),
            new(L.T("page.copyLink"), () => PageActions.CopyLink(db.Ws, id), "link"),
            db.CanEdit ? MenuSpec.Sep : null,
            db.CanEdit ? new(L.T("page.duplicate"), () => Ui.Run(async () =>
            {
                try
                {
                    await Api.Post(db.Ws, $"/api/pages/{id}/duplicate", Json.O("with_children", true, "suffix", ""));
                    await db.Query();
                }
                catch (Exception e) { Toast.Error(e); }
            }), "duplicate") : null,
            db.CanEdit ? new(L.T("common.delete"), () =>
            {
                if (Dialogs.Confirm(L.T("win.db.deleteRow"), RowTitleOf(row), L.T("common.delete"), true)) Ui.Run(() => db.DeleteRow(row));
            }, "trash", Danger: true) : null,
        };
    }

    private static string RowTitleOf(JObj row) => row.Str("title").Length > 0 ? row.Str("title") : L.T("common.untitled");
}

/// <summary>拖动中的行（拖放只在本进程内）</summary>
internal static class DbDrag
{
    public const string Format = "LemonNote.DbRow";
    public static JObj? Row;
    public static DbState? Db;

    public static void Start(DependencyObject source, DbState db, JObj row)
    {
        Row = row;
        Db = db;
        var data = new DataObject();
        data.SetData(Format, row.Str("id"));
        data.SetData(TabDrag.PageFormat, row.Str("id"));
        data.SetData(DataFormats.UnicodeText, row.Str("title"));
        try { DragDrop.DoDragDrop(source, data, DragDropEffects.Move | DragDropEffects.Link); }
        catch (Exception e) { Log.Error("拖动行出错：" + e.Message); }
        finally
        {
            Row = null;
            Db = null;
        }
    }

    public static bool Mine(DragEventArgs e, DbState db) => e.Data.GetDataPresent(Format) && Row != null && ReferenceEquals(Db, db);
}

/// <summary>
/// 只建可见行的纵向列表（§14.5 / §14.8：大表格虚拟化）。表格常常放在页面的滚动区里（不是自己滚动），
/// 所以可见范围按「自己 ∩ 所有上层滚动区 ∩ 窗口」算；LayoutUpdated 里发现可见范围变了才重新测量（Loaded 时挂、Unloaded 时摘，免得被布局管理器拖住）。
/// </summary>
internal sealed class DbVirtualList : Panel
{
    public sealed class Item
    {
        public double Height;
        public string Key = "";
        public Func<FrameworkElement> Build = () => new Border();
    }

    private List<Item> items = new();
    private double[] tops = Array.Empty<double>();
    private readonly Dictionary<string, FrameworkElement> live = new(StringComparer.Ordinal);
    private (double Top, double Bottom) visible = (0, 900);
    private bool hooked;
    public double ContentWidth = 600;
    private const double Buffer = 600;

    public DbVirtualList()
    {
        Loaded += (_, _) => Hook(true);
        Unloaded += (_, _) => Hook(false);
    }

    private void Hook(bool on)
    {
        if (on == hooked) return;
        hooked = on;
        if (on) LayoutUpdated += OnLayoutUpdated;
        else LayoutUpdated -= OnLayoutUpdated;
    }

    public void SetItems(List<Item> list)
    {
        items = list;
        tops = new double[list.Count + 1];
        for (var i = 0; i < list.Count; i++) tops[i + 1] = tops[i] + list[i].Height;
        // 数据变了：全部重建（行内容可能变了）
        Children.Clear();
        live.Clear();
        InvalidateMeasure();
    }

    public double TotalHeight => tops.Length > 0 ? tops[tops.Length - 1] : 0;

    /// <summary>第 i 项的顶部（拖放定位用）</summary>
    public double TopOf(int i) => i >= 0 && i < tops.Length ? tops[i] : TotalHeight;

    public int IndexAt(double y)
    {
        for (var i = 0; i < items.Count; i++) if (y < tops[i + 1]) return i;
        return items.Count;
    }

    public Item? ItemAt(int i) => i >= 0 && i < items.Count ? items[i] : null;

    private void OnLayoutUpdated(object? sender, EventArgs e)
    {
        var v = ComputeVisible();
        if (v == null) return;
        var (t, b) = v.Value;
        // 可见范围只要还在已建好的缓冲区里就不动
        if (t >= visible.Top - Buffer / 2 && b <= visible.Bottom + Buffer / 2 && Math.Abs(t - visible.Top) < Buffer) return;
        visible = (t, b);
        InvalidateMeasure();
    }

    private (double, double)? ComputeVisible()
    {
        if (!IsVisible || ActualHeight <= 0) return null;
        var win = Window.GetWindow(this);
        if (win == null) return null;
        try
        {
            var me = TransformToAncestor(win).TransformBounds(new Rect(0, 0, ActualWidth, ActualHeight));
            var clip = new Rect(0, 0, win.ActualWidth, win.ActualHeight);
            for (var d = VisualTreeHelper.GetParent(this); d != null && !ReferenceEquals(d, win); d = VisualTreeHelper.GetParent(d))
            {
                if (d is not ScrollViewer sv || sv.VerticalScrollBarVisibility == ScrollBarVisibility.Disabled) continue;
                var r = sv.TransformToAncestor(win).TransformBounds(new Rect(0, 0, sv.ActualWidth, sv.ActualHeight));
                clip.Intersect(r);
                if (clip.IsEmpty) return (0, 0);
            }
            return (clip.Top - me.Top, clip.Bottom - me.Top);
        }
        catch { return null; }
    }

    protected override Size MeasureOverride(Size available)
    {
        var top = visible.Top - Buffer;
        var bottom = visible.Bottom + Buffer;
        var want = new HashSet<string>(StringComparer.Ordinal);
        for (var i = 0; i < items.Count; i++)
        {
            if (tops[i + 1] < top || tops[i] > bottom) continue;
            var it = items[i];
            want.Add(it.Key);
            if (!live.TryGetValue(it.Key, out var el))
            {
                el = it.Build();
                live[it.Key] = el;
                Children.Add(el);
            }
            el.Measure(new Size(ContentWidth, it.Height));
        }
        foreach (var k in live.Keys.Where(k => !want.Contains(k)).ToList())
        {
            var el = live[k];
            live.Remove(k);
            Children.Remove(el);
            (el as IDisposable)?.Dispose();
        }
        return new Size(ContentWidth, TotalHeight);
    }

    protected override Size ArrangeOverride(Size final)
    {
        for (var i = 0; i < items.Count; i++)
            if (live.TryGetValue(items[i].Key, out var el)) el.Arrange(new Rect(0, tops[i], Math.Max(ContentWidth, final.Width), items[i].Height));
        return new Size(Math.Max(ContentWidth, final.Width), TotalHeight);
    }

    public void Release()
    {
        Hook(false);
        foreach (var el in live.Values) (el as IDisposable)?.Dispose();
        live.Clear();
        Children.Clear();
    }
}

// ============================================================================================
// 表格
// ============================================================================================

/// <summary>
/// 表格视图（网页版 TableView.vue）：列头（点开菜单：属性设置、升序、降序、隐藏；拖右边缘改列宽）、虚拟化的行、
/// 单元格点击编辑、悬停显示拖动把手与「打开」、按手动顺序时拖动排序、分组（可折叠）、底部「新建」与计算行。
/// </summary>
internal sealed class DbTableView : DbViewBase
{
    private readonly DbVirtualList list = new();
    private readonly StackPanel header = new() { Orientation = Orientation.Horizontal };
    private readonly StackPanel footer = new();
    private readonly HashSet<string> collapsed = new(StringComparer.Ordinal);
    private readonly ScrollViewer hscroll;
    private readonly Border dropLine = new() { Height = 2, IsHitTestVisible = false, Visibility = Visibility.Collapsed, VerticalAlignment = VerticalAlignment.Top, HorizontalAlignment = HorizontalAlignment.Left };
    private const double RowH = 34, HeadH = 34, GroupH = 38, Gutter = 28;
    private List<JObj> cols = new();
    private double width;

    public DbTableView(DbState db, DatabaseView host) : base(db, host)
    {
        var body = new Grid();
        body.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        body.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        body.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        var headBorder = K.Box(header, null, 0, TK.Border, null, new Thickness(0, 1, 0, 1));
        body.Children.Add(headBorder);
        var listHost = new Grid();
        listHost.Children.Add(list);
        dropLine.SetResourceReference(Border.BackgroundProperty, TK.Accent);
        listHost.Children.Add(dropLine);
        Grid.SetRow(listHost, 1);
        body.Children.Add(listHost);
        Grid.SetRow(footer, 2);
        body.Children.Add(footer);
        hscroll = new ScrollViewer { Content = body, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        DbCell.ForwardVerticalWheel(hscroll);
        Child = hscroll;
        listHost.AllowDrop = true;
        listHost.DragOver += OnDragOver;
        listHost.DragLeave += (_, _) => dropLine.Visibility = Visibility.Collapsed;
        listHost.Drop += OnDrop;
        Rebuild();
    }

    private double ColWidth(JObj p)
    {
        var w = Db.ViewConfig.ObjOrEmpty("widths").Num(p.Str("id"), 0);
        if (w > 0) return w;
        return p.Str("type") switch { "title" => 260, "checkbox" => 90, _ => 180 };
    }

    /// <summary>按手动顺序显示时才能拖动排序（有排序条件时位置由排序决定）</summary>
    private bool Manual => Db.CanEdit && Db.ViewConfig.ArrOrEmpty("sorts").Count == 0;

    public override void Rebuild()
    {
        cols = Db.VisibleProps;
        width = Gutter + cols.Sum(ColWidth) + 44;
        BuildHeader();
        var items = new List<DbVirtualList.Item>();
        if (Db.Groups is { } groups)
        {
            foreach (var g in groups)
            {
                var key = g.Str("key");
                var open = !collapsed.Contains(key);
                var gg = g;
                items.Add(new DbVirtualList.Item { Height = GroupH, Key = "g:" + key, Build = () => GroupHeader(gg, open) });
                if (!open) continue;
                foreach (var r in g.ArrOrEmpty("rows").Objs())
                {
                    var row = r;
                    items.Add(new DbVirtualList.Item { Height = RowH, Key = "r:" + key + ":" + r.Str("id"), Build = () => RowView(row) });
                }
            }
        }
        else
        {
            foreach (var r in Db.Rows)
            {
                var row = r;
                items.Add(new DbVirtualList.Item { Height = RowH, Key = "r:" + r.Str("id"), Build = () => RowView(row) });
            }
        }
        list.ContentWidth = width;
        list.SetItems(items);
        BuildFooter();
    }

    private void BuildHeader()
    {
        header.Children.Clear();
        header.Children.Add(new Border { Width = Gutter });
        foreach (var p in cols) header.Children.Add(HeaderCell(p));
        if (Db.CanEdit)
        {
            var add = K.IconButton("plus", L.T("db.newProperty"), () => PropertyEditor.Show(Db, null), 15, 30);
            add.Margin = new Thickness(4, 2, 0, 2);
            header.Children.Add(add);
        }
    }

    private FrameworkElement HeaderCell(JObj p)
    {
        var w = ColWidth(p);
        var label = K.Row(6, K.Icon(DbKit.TypeIcon(p.Str("type")), 14, TK.Text3), K.Grow(K.Text(p.Str("name"), 13, TK.Text2)));
        var b = new Btn { Child = label, Padding = new Thickness(8, 0, 8, 0), CornerRadius = new CornerRadius(0), Height = HeadH };
        var pid = p.Str("id");
        b.Click += () => K.ShowMenuBelow(b, new MenuSpec?[]
        {
            new(L.T("db.editProperty"), () => PropertyEditor.Show(Db, pid), "settings", Enabled: Db.CanEdit),
            new(L.T("db.asc"), () => Ui.Run(() => Db.UpdateView(Json.O("sorts", Json.A(Json.O("prop", pid, "dir", "asc"))))), "arrow-up"),
            new(L.T("db.desc"), () => Ui.Run(() => Db.UpdateView(Json.O("sorts", Json.A(Json.O("prop", pid, "dir", "desc"))))), "arrow-down"),
            p.Str("type") != "title" ? new(L.T("db.hide"), () => Ui.Run(() => Db.UpdateView(Json.O("visible", Json.A(cols.Where(c => c.Str("id") != pid).Select(c => c.Str("id")))))), "eye-off") : null,
        });
        var g = new Grid { Width = w, Height = HeadH };
        g.Children.Add(b);
        // 右边缘拖动改列宽（60–800）
        var thumb = new Thumb { Width = 6, HorizontalAlignment = HorizontalAlignment.Right, Cursor = Cursors.SizeWE, Opacity = 0 };
        thumb.Template = ThumbTemplate();
        double start = w;
        thumb.DragStarted += (_, _) => start = g.Width;
        thumb.DragDelta += (_, e) => g.Width = Math.Max(60, Math.Min(800, g.Width + e.HorizontalChange));
        thumb.DragCompleted += (_, _) =>
        {
            if (Math.Abs(g.Width - start) < 1) return;
            var widths = Db.ViewConfig.ObjOrEmpty("widths").Clone();
            widths[pid] = Math.Round(g.Width);
            Ui.Run(() => Db.UpdateView(Json.O("widths", widths)));
        };
        g.Children.Add(thumb);
        var cell = new Border { Child = g, BorderThickness = new Thickness(0, 0, 1, 0) };
        cell.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        return cell;
    }

    private static ControlTemplate? thumbTemplate;

    private static ControlTemplate ThumbTemplate()
    {
        if (thumbTemplate != null) return thumbTemplate;
        var t = new ControlTemplate(typeof(Thumb));
        var f = new FrameworkElementFactory(typeof(Border));
        f.SetValue(Border.BackgroundProperty, Brushes.Transparent);
        t.VisualTree = f;
        t.Seal();
        return thumbTemplate = t;
    }

    private FrameworkElement GroupHeader(JObj g, bool open)
    {
        var key = g.Str("key");
        var label = g.Str("label").Length > 0 ? g.Str("label") : L.T("db.noValue");
        var gp = Db.Prop(Db.ViewConfig.ObjOrEmpty("group_by").Str("prop"));
        FrameworkElement tag = gp != null && gp.Str("type") is "select" or "status" or "multi_select" && g.Str("label").Length > 0
            ? DbCell.Tag(label, g.Str("color", "gray"), gp.Str("type") == "status")
            : K.Text(label, 13.5, TK.Text, FontWeights.SemiBold);
        var b = new Btn { Child = K.Row(6, K.Icon(open ? "chevron-down" : "chevron-right", 14, TK.Text3), tag, K.Text(g.Int("count", g.ArrOrEmpty("rows").Count).ToString(), 12.5, TK.Text3)), Padding = new Thickness(4, 0, 8, 0), Height = 30, CornerRadius = new CornerRadius(Theme.RadiusS), HorizontalAlignment = HorizontalAlignment.Left, VerticalAlignment = VerticalAlignment.Bottom };
        b.Click += () =>
        {
            if (!collapsed.Remove(key)) collapsed.Add(key);
            Rebuild();
        };
        return new Border { Child = b, Padding = new Thickness(0, 4, 0, 4) };
    }

    private FrameworkElement RowView(JObj row)
    {
        var line = new StackPanel { Orientation = Orientation.Horizontal };
        // 左边的拖动把手（悬停才显示）
        var handle = new Border { Width = Gutter, Background = Brushes.Transparent, Child = K.Center(K.Icon("grip", 14, TK.Text3)), Cursor = Manual ? Cursors.SizeAll : Cursors.Arrow, Opacity = 0 };
        if (Manual)
        {
            Point? press = null;
            handle.PreviewMouseLeftButtonDown += (_, e) => { press = e.GetPosition(handle); e.Handled = true; };
            handle.PreviewMouseMove += (_, e) =>
            {
                if (press == null || e.LeftButton != MouseButtonState.Pressed) return;
                var p = e.GetPosition(handle);
                if (Math.Abs(p.Y - press.Value.Y) < SystemParameters.MinimumVerticalDragDistance && Math.Abs(p.X - press.Value.X) < SystemParameters.MinimumHorizontalDragDistance) return;
                press = null;
                DbDrag.Start(handle, Db, row);
            };
            handle.PreviewMouseLeftButtonUp += (_, _) => press = null;
        }
        line.Children.Add(handle);
        foreach (var p in cols) line.Children.Add(Cell(row, p));
        var r = new Border { Child = line, Height = RowH, BorderThickness = new Thickness(0, 0, 0, 1), Background = Brushes.Transparent };
        r.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        r.MouseEnter += (_, _) => { handle.Opacity = 1; r.SetResourceReference(Border.BackgroundProperty, TK.Hover); };
        r.MouseLeave += (_, _) => { handle.Opacity = 0; r.Background = Brushes.Transparent; };
        r.ContextMenu = K.Menu(DbRowMenu.For(Db, row));
        return r;
    }

    private FrameworkElement Cell(JObj row, JObj p)
    {
        var type = p.Str("type");
        var w = ColWidth(p);
        FrameworkElement content;
        if (type == "title")
        {
            var open = new Btn { Child = K.Row(3, K.Icon("arrow-up-right", 12, TK.Text2), K.Text(L.T("common.open"), 11.5, TK.Text2)), Padding = new Thickness(5, 1, 6, 1), CornerRadius = new CornerRadius(Theme.RadiusS), BorderThickness = new Thickness(1), NormalKey = TK.Elevated, Visibility = Visibility.Hidden, VerticalAlignment = VerticalAlignment.Center };
            open.SetResourceReference(Border.BorderBrushProperty, TK.Border);
            open.UpdateLook();
            var id = row.Str("id");
            open.Click += () => DbKit.OpenRow(Db.Ws, id);
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var title = TitleLink(row);
            g.Children.Add(title);
            Grid.SetColumn(open, 1);
            g.Children.Add(open);
            g.MouseEnter += (_, _) => open.Visibility = Visibility.Visible;
            g.MouseLeave += (_, _) => open.Visibility = Visibility.Hidden;
            content = g;
        }
        else content = DbCell.Value(Db, p, row, Db.ViewConfig.Bool("wrap"), 13.5);
        var cell = new Border { Width = w, Padding = new Thickness(8, 0, 8, 0), Child = content, BorderThickness = new Thickness(0, 0, 1, 0), Background = Brushes.Transparent, ClipToBounds = true };
        content.VerticalAlignment = VerticalAlignment.Center;
        cell.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        cell.MouseLeftButtonUp += (_, e) =>
        {
            if (e.OriginalSource is DependencyObject d && IsInsideButton(d, cell)) return;
            e.Handled = true;
            CellEditor.Edit(Db, row, p, cell);
        };
        return cell;
    }

    private static bool IsInsideButton(DependencyObject d, DependencyObject stop)
    {
        for (var x = d; x != null && !ReferenceEquals(x, stop); x = VisualTreeHelper.GetParent(x)) if (x is Btn) return true;
        return false;
    }

    private void BuildFooter()
    {
        footer.Children.Clear();
        if (Db.CanEdit)
        {
            var add = K.ToolButton(L.T("db.newRow"), "plus", () => Ui.Run(async () =>
            {
                // 有分组时新建在第一个分组里（同网页版：分组视图底部只有一个「新建」）
                JObj? props = null;
                if (Db.Groups is { Count: > 0 } gs && DbGroupValue.For(Db, gs[0].Str("key")) is var (pid, val) && pid.Length > 0) props = Json.O(pid, val);
                await Db.AddRow(props);
            }));
            add.Margin = new Thickness(Gutter, 2, 0, 2);
            add.HorizontalAlignment = HorizontalAlignment.Left;
            footer.Children.Add(add);
        }
        var calc = CalcRow();
        var box = new Border { Child = calc, BorderThickness = new Thickness(0, 1, 0, 0) };
        box.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        footer.Children.Add(box);
    }

    /// <summary>底部计算行（config.calculate：属性 → 计算方式；结果在查询结果 calcs 里）</summary>
    public FrameworkElement CalcRow()
    {
        var row = new StackPanel { Orientation = Orientation.Horizontal };
        row.Children.Add(new Border { Width = Gutter });
        var calc = Db.ViewConfig.ObjOrEmpty("calculate");
        var calcs = Db.Result.ObjOrEmpty("calcs");
        foreach (var p in cols)
        {
            var pid = p.Str("id");
            var fn = calc.Str(pid);
            var text = fn.Length == 0 ? "" : L.T("db.fn." + fn) + " " + FormatCalc(calcs[pid], fn, p);
            var b = new Btn { Width = ColWidth(p), Height = 30, Child = K.Text(text, 12.5, TK.Text3), Padding = new Thickness(8, 0, 8, 0), CornerRadius = new CornerRadius(0) };
            b.ToolTip = L.T("db.calc");
            b.Click += () =>
            {
                var items = new List<MenuSpec?> { new(L.T("win.db.calcNone"), () => SetCalc(pid, null), Checked: fn.Length == 0) };
                foreach (var f in DbKit.CalcFns)
                {
                    if (f is "sum" or "average" or "median" or "min" or "max" or "range" && p.Str("type") is not ("number" or "formula" or "rollup")) continue;
                    if (f == "checked" && p.Str("type") != "checkbox") continue;
                    var ff = f;
                    items.Add(new MenuSpec(L.T("db.fn." + f), () => SetCalc(pid, ff), Checked: fn == f));
                }
                K.ShowMenuBelow(b, items);
            };
            row.Children.Add(b);
        }
        return row;
    }

    private void SetCalc(string pid, string? fn)
    {
        var c = Db.ViewConfig.ObjOrEmpty("calculate").Clone();
        if (fn == null) c.Remove(pid);
        else c[pid] = fn;
        Ui.Run(() => Db.UpdateView(Json.O("calculate", c.Count > 0 ? c : null)));
    }

    private static string FormatCalc(object? v, string fn, JObj p) => v switch
    {
        null => "",
        double d when fn is "percent_empty" => (d * (d <= 1 ? 100 : 1)).ToString("0.#", CultureInfo.CurrentCulture) + "%",
        double d when fn is "sum" or "average" or "median" or "min" or "max" or "range" => DbKit.FormatNumber(d, p.Str("format")),
        double d => DbKit.FormatNumber(d, ""),
        _ => Json.AsString(v),
    };

    // ---------- 拖动排序 ----------

    private int dropIndex = -1;

    private void OnDragOver(object sender, DragEventArgs e)
    {
        if (!DbDrag.Mine(e, Db) || !Manual)
        {
            e.Effects = DragDropEffects.None;
            e.Handled = true;
            return;
        }
        var y = e.GetPosition(list).Y;
        var i = list.IndexAt(y);
        if (list.ItemAt(i) is { } it && y - list.TopOf(i) > it.Height / 2) i++;
        dropIndex = i;
        dropLine.Width = width;
        dropLine.Margin = new Thickness(0, Math.Max(0, list.TopOf(i) - 1), 0, 0);
        dropLine.Visibility = Visibility.Visible;
        e.Effects = DragDropEffects.Move;
        e.Handled = true;
    }

    private void OnDrop(object sender, DragEventArgs e)
    {
        dropLine.Visibility = Visibility.Collapsed;
        if (!DbDrag.Mine(e, Db) || DbDrag.Row is not { } row || !Manual) return;
        e.Handled = true;
        // 落点前面最近的一行（跳过分组标题、被拖的行本身）
        string? after = null;
        string groupKey = "";
        for (var i = dropIndex - 1; i >= 0; i--)
        {
            var it = list.ItemAt(i);
            if (it == null) continue;
            if (it.Key.StartsWith("g:", StringComparison.Ordinal))
            {
                groupKey = it.Key.Substring(2);
                break;
            }
            var rid = it.Key.Substring(it.Key.LastIndexOf(':') + 1);
            if (rid == row.Str("id")) continue;
            after ??= rid;
            if (Db.Groups == null) break;
        }
        JObj? extra = null;
        if (Db.Groups is { } groups && groupKey.Length > 0)
        {
            var inGroup = groups.FirstOrDefault(g => g.Str("key") == groupKey)?.ArrOrEmpty("rows").Objs().Any(r => r.Str("id") == row.Str("id")) == true;
            if (!inGroup && DbGroupValue.For(Db, groupKey) is var (pid, val) && pid.Length > 0) extra = Json.O(pid, val);
        }
        Ui.Run(() => Db.MoveRow(row, after, extra));
    }

    public override void Dispose()
    {
        list.Release();
        base.Dispose();
    }
}

/// <summary>把行拖进某个分组时要写的属性值（同网页版 BoardView.valueFor）</summary>
internal static class DbGroupValue
{
    public static (string Prop, object? Value) For(DbState db, string key)
    {
        var p = db.Prop(db.ViewConfig.ObjOrEmpty("group_by").Str("prop"));
        if (p == null) return ("", null);
        object? v = p.Str("type") switch
        {
            "checkbox" => key == "true",
            "multi_select" or "person" or "relation" => key.Length > 0 ? Json.A(key) : new JArr(),
            "select" or "status" => key.Length > 0 ? key : null,
            "date" => key.Length > 0 ? Json.O("start", key) : null,
            _ => key.Length > 0 ? key : null,
        };
        return (p.Str("id"), v);
    }
}

// ============================================================================================
// 列表
// ============================================================================================

/// <summary>列表视图（网页版 GalleryView list 模式）：一行一个条目，标题在左，显示的属性在右（虚拟化）</summary>
internal sealed class DbListView : DbViewBase
{
    private readonly DbVirtualList list = new();
    private const double RowH = 38;

    public DbListView(DbState db, DatabaseView host) : base(db, host)
    {
        Child = list;
        SizeChanged += (_, e) => { if (Math.Abs(e.NewSize.Width - e.PreviousSize.Width) > 2) Ui.Coalesce(this, SafeRebuild); };
        Rebuild();
    }

    public override void Rebuild()
    {
        var shown = Db.VisibleProps.Where(p => p.Str("type") != "title").ToList();
        var items = new List<DbVirtualList.Item>();
        foreach (var r in Db.FlatRows)
        {
            var row = r;
            items.Add(new DbVirtualList.Item
            {
                Height = RowH, Key = r.Str("id"),
                Build = () =>
                {
                    var right = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right };
                    foreach (var p in shown.Where(p => DbKit.HasValue(row, p)).Take(4))
                    {
                        var v = DbCell.Value(Db, p, row, false, 12.5);
                        v.Margin = new Thickness(10, 0, 0, 0);
                        v.MaxWidth = 200;
                        right.Children.Add(v);
                    }
                    var g = new Grid();
                    g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                    g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                    g.Children.Add(TitleLink(row));
                    Grid.SetColumn(right, 1);
                    g.Children.Add(right);
                    var b = new Btn { Child = g, Padding = new Thickness(8, 0, 8, 0), CornerRadius = new CornerRadius(Theme.RadiusS), Height = RowH - 2, Margin = new Thickness(0, 1, 0, 1) };
                    var id = row.Str("id");
                    b.Click += () => DbKit.OpenRow(Db.Ws, id);
                    b.ContextMenu = K.Menu(DbRowMenu.For(Db, row));
                    return b;
                },
            });
        }
        list.ContentWidth = Math.Max(300, ActualWidth > 0 ? ActualWidth : 700);
        list.SetItems(items);
    }

    public override void Dispose()
    {
        list.Release();
        base.Dispose();
    }
}

// ============================================================================================
// 看板
// ============================================================================================

/// <summary>看板视图（网页版 BoardView.vue）：按分组属性一列一组；卡片显示标题与有值的属性；拖动卡片换组或排序；每列底部「新建」</summary>
internal sealed class DbBoardView : DbViewBase
{
    private readonly StackPanel columns = new() { Orientation = Orientation.Horizontal };

    public DbBoardView(DbState db, DatabaseView host) : base(db, host)
    {
        var sv = new ScrollViewer { Content = columns, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        DbCell.ForwardVerticalWheel(sv);
        Child = sv;
        Rebuild();
    }

    public override void Rebuild()
    {
        columns.Children.Clear();
        var groups = Db.Groups;
        if (groups == null)
        {
            columns.Children.Add(K.Margin(K.Muted(L.T("db.boardNeedsGroup"), 13.5, true), 8, 12, 8, 12));
            return;
        }
        var gp = Db.Prop(Db.ViewConfig.ObjOrEmpty("group_by").Str("prop"));
        var cardProps = Db.VisibleProps.Where(p => p.Str("type") != "title" && p.Str("id") != gp?.Str("id")).ToList();
        foreach (var g in groups) columns.Children.Add(Column(g, gp, cardProps));
    }

    private FrameworkElement Column(JObj g, JObj? gp, List<JObj> cardProps)
    {
        var key = g.Str("key");
        var label = g.Str("label").Length > 0 ? g.Str("label") : L.T("db.noValue");
        FrameworkElement tag = gp != null && gp.Str("type") is "select" or "status" or "multi_select" && g.Str("label").Length > 0
            ? DbCell.Tag(label, g.Str("color", "gray"), gp.Str("type") == "status")
            : K.Text(label, 13, TK.Text2, FontWeights.SemiBold);
        var rows = g.ArrOrEmpty("rows").Objs().ToList();
        var head = K.Row(6, tag, K.Text(rows.Count.ToString(), 12.5, TK.Text3), K.Spacer(),
            Db.CanEdit ? K.IconButton("plus", L.T("db.newRow"), () => AddIn(key), 14, 24) : null);
        head.Margin = new Thickness(2, 0, 2, 8);
        var cards = new StackPanel();
        foreach (var r in rows) cards.Children.Add(Card(r, cardProps));
        var dropLine = new Border { Height = 2, Visibility = Visibility.Collapsed, Margin = new Thickness(0, 0, 0, 4) };
        dropLine.SetResourceReference(Border.BackgroundProperty, TK.Accent);
        var add = Db.CanEdit ? K.ToolButton(L.T("db.newRow"), "plus", () => AddIn(key)) : null;
        var col = K.Col(0, head, cards, add);
        var bg = Theme.NamedColor(g.Str("color", "gray") + "_background") ?? Theme.BgSoft;
        var colBox = new Border { Child = col, Width = 264, Padding = new Thickness(8), Margin = new Thickness(0, 0, 10, 0), CornerRadius = new CornerRadius(Theme.RadiusM), Background = Theme.BrushOf(Colors2.WithAlpha(bg, 0.55)), VerticalAlignment = VerticalAlignment.Top, AllowDrop = Db.CanEdit };
        int Index(DragEventArgs e)
        {
            for (var i = 0; i < cards.Children.Count; i++)
            {
                var c = (FrameworkElement)cards.Children[i];
                if (e.GetPosition(c).Y < c.ActualHeight / 2) return i;
            }
            return cards.Children.Count;
        }
        colBox.DragOver += (_, e) =>
        {
            e.Effects = DbDrag.Mine(e, Db) ? DragDropEffects.Move : DragDropEffects.None;
            if (DbDrag.Mine(e, Db))
            {
                var i = Index(e);
                if (dropLine.Parent is Panel pp) pp.Children.Remove(dropLine);
                cards.Children.Insert(Math.Min(i, cards.Children.Count), dropLine);
                dropLine.Visibility = Visibility.Visible;
            }
            e.Handled = true;
        };
        colBox.DragLeave += (_, _) =>
        {
            if (dropLine.Parent is Panel pp) pp.Children.Remove(dropLine);
        };
        colBox.Drop += (_, e) =>
        {
            if (dropLine.Parent is Panel pp) pp.Children.Remove(dropLine);
            if (!DbDrag.Mine(e, Db) || DbDrag.Row is not { } row) return;
            e.Handled = true;
            var i = Index(e);
            var others = rows.Where(r => r.Str("id") != row.Str("id")).ToList();
            var orig = rows.FindIndex(r => r.Str("id") == row.Str("id"));
            if (orig >= 0 && orig < i) i--;
            var after = i <= 0 ? null : others[Math.Min(i, others.Count) - 1].Str("id");
            JObj? extra = null;
            if (orig < 0 && DbGroupValue.For(Db, key) is var (pid, val) && pid.Length > 0) extra = Json.O(pid, val);
            Ui.Run(() => Db.MoveRow(row, after, extra));
        };
        return colBox;
    }

    private void AddIn(string key)
    {
        var (pid, val) = DbGroupValue.For(Db, key);
        Ui.Run(async () => { await Db.AddRow(pid.Length > 0 ? Json.O(pid, val) : null); });
    }

    private FrameworkElement Card(JObj row, List<JObj> cardProps)
    {
        var col = K.Col(5, TitleLink(row, 14, true));
        foreach (var p in cardProps.Where(p => DbKit.HasValue(row, p))) col.Children.Add(DbCell.Value(Db, p, row, true, 12.5));
        var card = new Btn { Child = col, Padding = new Thickness(10, 8, 10, 8), CornerRadius = new CornerRadius(Theme.RadiusM), NormalKey = TK.Elevated, HoverKey = TK.Elevated, BorderKey = TK.Border, HoverBorderKey = TK.BorderStrong, BorderThickness = new Thickness(1), Margin = new Thickness(0, 0, 0, 6) };
        card.UpdateLook();
        var id = row.Str("id");
        card.Click += () => DbKit.OpenRow(Db.Ws, id);
        card.ContextMenu = K.Menu(DbRowMenu.For(Db, row));
        if (Db.CanEdit)
        {
            Point? press = null;
            card.PreviewMouseLeftButtonDown += (_, e) => press = e.GetPosition(card);
            card.PreviewMouseMove += (_, e) =>
            {
                if (press == null || e.LeftButton != MouseButtonState.Pressed) return;
                var p = e.GetPosition(card);
                if (Math.Abs(p.Y - press.Value.Y) < SystemParameters.MinimumVerticalDragDistance && Math.Abs(p.X - press.Value.X) < SystemParameters.MinimumHorizontalDragDistance) return;
                press = null;
                card.ReleaseMouseCapture();
                DbDrag.Start(card, Db, row);
            };
            card.PreviewMouseLeftButtonUp += (_, _) => press = null;
        }
        return card;
    }
}

// ============================================================================================
// 画廊
// ============================================================================================

/// <summary>画廊视图（网页版 GalleryView.vue）：卡片网格，封面取 card_cover 指定的文件属性（没有时第一个文件属性），按显示尺寸解码；一次显示 60 张，「显示更多」再加</summary>
internal sealed class DbGalleryView : DbViewBase
{
    private readonly WrapPanel wrap = new();
    private int limit = 60;

    public DbGalleryView(DbState db, DatabaseView host) : base(db, host)
    {
        Child = wrap;
        Rebuild();
    }

    public override void Rebuild()
    {
        wrap.Children.Clear();
        var size = Db.ViewConfig.Str("card_size", "medium");
        var w = size switch { "small" => 180.0, "large" => 320.0, _ => 240.0 };
        var shown = Db.VisibleProps.Where(p => p.Str("type") != "title").ToList();
        var coverPid = Db.ViewConfig.Str("card_cover");
        var cover = coverPid == "none" ? null : Db.Prop(coverPid) ?? Db.Props.FirstOrDefault(p => p.Str("type") == "files");
        var rows = Db.FlatRows;
        foreach (var r in rows.Take(limit)) wrap.Children.Add(Card(r, shown, cover, w));
        if (rows.Count > limit)
            wrap.Children.Add(K.Margin(K.Button(L.T("win.db.showMore", "n", rows.Count - limit), () =>
            {
                limit += 60;
                Rebuild();
            }), 0, 8, 0, 8));
        if (Db.CanEdit)
        {
            var add = new Btn { Width = w, Height = 60, CornerRadius = new CornerRadius(Theme.RadiusM), BorderThickness = new Thickness(1), BorderKey = TK.Border, Child = K.Center(K.Row(6, K.Icon("plus", 14, TK.Text3), K.Text(L.T("db.newRow"), 13, TK.Text3))), Margin = new Thickness(0, 0, 12, 12), VerticalAlignment = VerticalAlignment.Top };
            add.UpdateLook();
            add.Click += () => Ui.Run(async () =>
            {
                var row = await Db.AddRow();
                if (row != null) DbKit.OpenRow(Db.Ws, row.Str("id"));
            });
            wrap.Children.Add(add);
        }
    }

    private FrameworkElement Card(JObj row, List<JObj> shown, JObj? cover, double w)
    {
        var col = new StackPanel();
        if (cover != null)
        {
            var img = new Image { Stretch = Stretch.UniformToFill, Height = 140 };
            var box = new Border { Height = 140, ClipToBounds = true, CornerRadius = new CornerRadius(Theme.RadiusM, Theme.RadiusM, 0, 0), Child = img };
            box.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
            var f = row.Obj("props")?.Arr(cover.Str("id"))?.Objs().FirstOrDefault();
            if (f != null && f.Str("file_id").Length > 0)
            {
                var dpi = VisualTreeHelper.GetDpi(Application.Current?.MainWindow ?? (Visual)this).DpiScaleX;
                ImageLoader.Load(img, Db.Ws, "file:" + f.Str("file_id"), (int)Math.Ceiling(w * Math.Max(1, dpi)), Host.BitmapOwner);
            }
            col.Children.Add(box);
        }
        var info = K.Col(5, TitleLink(row, 14, true));
        foreach (var p in shown.Where(p => DbKit.HasValue(row, p))) info.Children.Add(DbCell.Value(Db, p, row, true, 12.5));
        info.Margin = new Thickness(10, 8, 10, 10);
        col.Children.Add(info);
        var card = new Btn { Child = col, Width = w, CornerRadius = new CornerRadius(Theme.RadiusM), NormalKey = TK.Elevated, HoverKey = TK.Elevated, BorderKey = TK.Border, HoverBorderKey = TK.BorderStrong, BorderThickness = new Thickness(1), Margin = new Thickness(0, 0, 12, 12), VerticalAlignment = VerticalAlignment.Top, ClipToBounds = true };
        card.UpdateLook();
        var id = row.Str("id");
        card.Click += () => DbKit.OpenRow(Db.Ws, id);
        card.ContextMenu = K.Menu(DbRowMenu.For(Db, row));
        return card;
    }
}

// ============================================================================================
// 日历
// ============================================================================================

/// <summary>日历视图（网页版 CalendarView.vue）：月历 6 周，按日期属性把行放进当天；点空白处在那一天新建；把卡片拖到另一天改日期</summary>
internal sealed class DbCalendarView : DbViewBase
{
    private DateTime cursor = new(DateTime.Today.Year, DateTime.Today.Month, 1);

    public DbCalendarView(DbState db, DatabaseView host) : base(db, host)
    {
        Rebuild();
    }

    private JObj? DateProp => Db.Prop(Db.ViewConfig.Str("date_prop")) ?? Db.Props.FirstOrDefault(p => p.Str("type") == "date");

    private string DateOf(JObj r, JObj dp) => dp.Str("type") switch
    {
        "created_time" => DbKit.Key(Fmt.Local(r.Num("created_at"))),
        "last_edited_time" => DbKit.Key(Fmt.Local(r.Num("updated_at"))),
        _ => DbKit.StartDate(r.Obj("props")?[dp.Str("id")]),
    };

    public override void Rebuild()
    {
        var dp = DateProp;
        if (dp == null)
        {
            Child = K.Margin(K.Muted(L.T("db.needDateProp"), 13.5, true), 8, 12, 8, 12);
            return;
        }
        var byDay = new Dictionary<string, List<JObj>>(StringComparer.Ordinal);
        foreach (var r in Db.FlatRows)
        {
            var k = DateOf(r, dp);
            if (k.Length == 0) continue;
            if (!byDay.TryGetValue(k, out var l)) byDay[k] = l = new List<JObj>();
            l.Add(r);
        }
        var title = K.Text(L.IsZh ? cursor.ToString("yyyy 年 M 月", CultureInfo.InvariantCulture) : cursor.ToString("MMMM yyyy", CultureInfo.GetCultureInfo("en-US")), 15, TK.Text, FontWeights.SemiBold);
        var head = K.Row(4, title, K.Spacer(),
            K.IconButton("chevron-left", L.T("db.prev"), () => Shift(-1), 15, 28),
            K.Button(L.T("db.today"), () => { cursor = new DateTime(DateTime.Today.Year, DateTime.Today.Month, 1); Rebuild(); }, height: 28),
            K.IconButton("chevron-right", L.T("db.next"), () => Shift(1), 15, 28));
        head.Margin = new Thickness(0, 0, 0, 8);
        var grid = new UniformGrid { Columns = 7 };
        foreach (var w in MonthPicker.WeekNames())
        {
            var t = K.Text(w, 12, TK.Text3);
            t.Margin = new Thickness(6, 0, 0, 4);
            grid.Children.Add(t);
        }
        var start = cursor.AddDays(-(((int)cursor.DayOfWeek + 6) % 7));
        var today = DbKit.Key(DateTime.Today);
        var canAdd = Db.CanEdit && dp.Str("type") == "date";
        for (var i = 0; i < 42; i++)
        {
            var d = start.AddDays(i);
            var key = DbKit.Key(d);
            var cellCol = new StackPanel();
            var num = K.Text(d.Day.ToString(), 12.5, d.Month == cursor.Month ? TK.Text2 : TK.Text3, key == today ? FontWeights.Bold : FontWeights.Normal);
            if (key == today)
            {
                num.SetResourceReference(TextBlock.ForegroundProperty, TK.AccentText);
                var badge = new Border { CornerRadius = new CornerRadius(10), Padding = new Thickness(6, 0, 6, 1), Child = num, HorizontalAlignment = HorizontalAlignment.Right };
                badge.SetResourceReference(Border.BackgroundProperty, TK.Accent);
                cellCol.Children.Add(badge);
            }
            else
            {
                num.HorizontalAlignment = HorizontalAlignment.Right;
                cellCol.Children.Add(num);
            }
            if (byDay.TryGetValue(key, out var rows))
            {
                foreach (var r in rows.Take(3)) cellCol.Children.Add(Chip(r));
                if (rows.Count > 3)
                {
                    var more = K.Link(L.T("win.db.more", "n", rows.Count - 3), () => ShowDay(key, rows));
                    more.Margin = new Thickness(2, 2, 0, 0);
                    cellCol.Children.Add(more);
                }
            }
            var cell = new Border { Child = cellCol, MinHeight = 104, Padding = new Thickness(4), BorderThickness = new Thickness(0, 0, 1, 1), Background = Brushes.Transparent, AllowDrop = canAdd };
            cell.SetResourceReference(Border.BorderBrushProperty, TK.Border);
            if (d.Month != cursor.Month) cell.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
            if (canAdd)
            {
                var day = d;
                cell.MouseLeftButtonUp += (_, e) =>
                {
                    if (!ReferenceEquals(e.OriginalSource, cell) && !ReferenceEquals(e.OriginalSource, cellCol)) return;
                    e.Handled = true;
                    Ui.Run(async () =>
                    {
                        var row = await Db.AddRow(Json.O(dp.Str("id"), Json.O("start", DbKit.Key(day))));
                        if (row != null) DbKit.OpenRow(Db.Ws, row.Str("id"));
                    });
                };
                cell.DragOver += (_, e) => { e.Effects = DbDrag.Mine(e, Db) ? DragDropEffects.Move : DragDropEffects.None; e.Handled = true; };
                cell.Drop += (_, e) =>
                {
                    if (!DbDrag.Mine(e, Db) || DbDrag.Row is not { } row) return;
                    e.Handled = true;
                    var old = row.Obj("props")?[dp.Str("id")] as JObj;
                    var nv = Json.O("start", DbKit.Key(day));
                    // 有结束日期的保持时长不变
                    if (old != null && DbKit.ParseDate(old.Str("start")) is { } os && DbKit.ParseDate(old.Str("end")) is { } oe) nv["end"] = DbKit.Key(day.AddDays((oe - os).TotalDays));
                    Ui.Run(() => Db.SetProp(row, dp.Str("id"), nv));
                };
            }
            grid.Children.Add(cell);
        }
        var gridBox = new Border { Child = grid, BorderThickness = new Thickness(1, 1, 0, 0) };
        gridBox.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        Child = K.Col(0, head, gridBox);
    }

    private void Shift(int n)
    {
        cursor = cursor.AddMonths(n);
        Rebuild();
    }

    private FrameworkElement Chip(JObj r)
    {
        var b = new Btn { Child = K.Text(RowTitle(r), 12.5, TK.Text), Padding = new Thickness(6, 2, 6, 2), Margin = new Thickness(0, 2, 0, 0), CornerRadius = new CornerRadius(Theme.RadiusS), NormalKey = TK.Elevated, BorderKey = TK.Border, BorderThickness = new Thickness(1) };
        b.UpdateLook();
        var id = r.Str("id");
        b.Click += () => DbKit.OpenRow(Db.Ws, id);
        b.ContextMenu = K.Menu(DbRowMenu.For(Db, r));
        if (Db.CanEdit)
        {
            Point? press = null;
            b.PreviewMouseLeftButtonDown += (_, e) => press = e.GetPosition(b);
            b.PreviewMouseMove += (_, e) =>
            {
                if (press == null || e.LeftButton != MouseButtonState.Pressed) return;
                var p = e.GetPosition(b);
                if (Math.Abs(p.Y - press.Value.Y) < SystemParameters.MinimumVerticalDragDistance && Math.Abs(p.X - press.Value.X) < SystemParameters.MinimumHorizontalDragDistance) return;
                press = null;
                b.ReleaseMouseCapture();
                DbDrag.Start(b, Db, r);
            };
            b.PreviewMouseLeftButtonUp += (_, _) => press = null;
        }
        return b;
    }

    private void ShowDay(string key, List<JObj> rows)
    {
        var col = K.Col(2, K.Margin(K.Semi(key, 13), 4, 0, 0, 4));
        foreach (var r in rows) col.Children.Add(Chip(r));
        DbPopup.Show(this, K.Scroll(col), 220, PlacementMode.Mouse);
    }
}

// ============================================================================================
// 时间线
// ============================================================================================

/// <summary>时间线视图（网页版 TimelineView.vue）：左侧标题列，右侧按天的横轴（每天 32 px），开始到结束画条；今天一条竖线</summary>
internal sealed class DbTimelineView : DbViewBase
{
    private const double Col = 32, RowH = 34, HeadH = 44, LeftW = 220;

    public DbTimelineView(DbState db, DatabaseView host) : base(db, host)
    {
        Rebuild();
    }

    public override void Rebuild()
    {
        var dp = Db.Prop(Db.ViewConfig.Str("date_prop")) ?? Db.Props.FirstOrDefault(p => p.Str("type") == "date");
        if (dp == null)
        {
            Child = K.Margin(K.Muted(L.T("db.needDateProp"), 13.5, true), 8, 12, 8, 12);
            return;
        }
        var endProp = Db.Prop(Db.ViewConfig.Str("end_prop"));
        var items = new List<(JObj Row, DateTime S, DateTime E)>();
        var undated = new List<JObj>();
        foreach (var r in Db.FlatRows)
        {
            var v = r.Obj("props")?[dp.Str("id")];
            var s = DbKit.ParseDate(DbKit.StartDate(v));
            if (s == null)
            {
                undated.Add(r);
                continue;
            }
            var e = DbKit.ParseDate(endProp != null ? DbKit.StartDate(r.Obj("props")?[endProp.Str("id")]) : DbKit.EndDate(v)) ?? s.Value;
            if (e < s) e = s.Value;
            items.Add((r, s.Value, e));
        }
        DateTime min, max;
        if (items.Count == 0)
        {
            min = DateTime.Today.AddDays(-7);
            max = DateTime.Today.AddDays(21);
        }
        else
        {
            min = items.Min(x => x.S).AddDays(-3);
            max = items.Max(x => x.E).AddDays(4);
        }
        var days = Math.Max(14, (int)Math.Round((max - min).TotalDays));
        double X(DateTime d) => Math.Round((d - min).TotalDays) * Col;
        var canvasW = days * Col;
        var canvasH = HeadH + items.Count * RowH + 8;

        // 横轴
        var canvas = new Canvas { Width = canvasW, Height = canvasH };
        for (var i = 0; i < days; i++)
        {
            var d = min.AddDays(i);
            if (d.DayOfWeek is DayOfWeek.Saturday or DayOfWeek.Sunday)
            {
                var we = new Rectangle { Width = Col, Height = canvasH };
                we.SetResourceReference(Shape.FillProperty, TK.BgSoft);
                Canvas.SetLeft(we, i * Col);
                canvas.Children.Add(we);
            }
            if (d.Day == 1 || i == 0)
            {
                var m = K.Text(L.IsZh ? d.ToString("yyyy 年 M 月", CultureInfo.InvariantCulture) : d.ToString("MMM yyyy", CultureInfo.GetCultureInfo("en-US")), 12, TK.Text2, FontWeights.SemiBold);
                Canvas.SetLeft(m, i * Col + 4);
                Canvas.SetTop(m, 2);
                canvas.Children.Add(m);
            }
            var t = K.Text(d.Day.ToString(), 11.5, TK.Text3);
            t.Width = Col;
            t.TextAlignment = TextAlignment.Center;
            Canvas.SetLeft(t, i * Col);
            Canvas.SetTop(t, 22);
            canvas.Children.Add(t);
        }
        var headLine = new Rectangle { Width = canvasW, Height = 1 };
        headLine.SetResourceReference(Shape.FillProperty, TK.Border);
        Canvas.SetTop(headLine, HeadH - 1);
        canvas.Children.Add(headLine);
        var todayX = X(DateTime.Today) + Col / 2;
        if (todayX >= 0 && todayX <= canvasW)
        {
            var tl = new Rectangle { Width = 2, Height = canvasH - HeadH };
            tl.SetResourceReference(Shape.FillProperty, TK.Danger);
            Canvas.SetLeft(tl, todayX - 1);
            Canvas.SetTop(tl, HeadH);
            canvas.Children.Add(tl);
        }
        var left = new StackPanel { Width = LeftW };
        left.Children.Add(new Border { Height = HeadH, BorderThickness = new Thickness(0, 0, 0, 1), Child = K.Margin(K.Text(dp.Str("name"), 12.5, TK.Text3), 8, 0, 0, 0) });
        ((Border)left.Children[0]).SetResourceReference(Border.BorderBrushProperty, TK.Border);
        for (var i = 0; i < items.Count; i++)
        {
            var (r, s, e) = items[i];
            var bar = new Btn { Width = Math.Max(Col, X(e) - X(s) + Col), Height = RowH - 10, CornerRadius = new CornerRadius(Theme.RadiusS), NormalKey = TK.AccentSoft, HoverKey = TK.AccentSoft, BorderKey = TK.Accent, BorderThickness = new Thickness(1), Child = K.Margin(K.Text(RowTitle(r), 12.5, TK.Text), 6, 0, 6, 0) };
            bar.UpdateLook();
            var id = r.Str("id");
            bar.Click += () => DbKit.OpenRow(Db.Ws, id);
            bar.ContextMenu = K.Menu(DbRowMenu.For(Db, r));
            K.Tip(bar, RowTitle(r) + " · " + DbKit.Key(s) + (e > s ? " → " + DbKit.Key(e) : ""));
            Canvas.SetLeft(bar, X(s));
            Canvas.SetTop(bar, HeadH + i * RowH + 5);
            canvas.Children.Add(bar);
            var lb = new Btn { Child = TitleLink(r, 13), Height = RowH, Padding = new Thickness(8, 0, 8, 0), CornerRadius = new CornerRadius(0) };
            lb.Click += () => DbKit.OpenRow(Db.Ws, id);
            left.Children.Add(lb);
        }
        var sv = new ScrollViewer { Content = canvas, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        DbCell.ForwardVerticalWheel(sv);
        // 打开时滚到今天
        sv.Loaded += (_, _) => sv.ScrollToHorizontalOffset(Math.Max(0, todayX - 120));
        var g = new Grid();
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(LeftW) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        var leftBox = new Border { Child = left, BorderThickness = new Thickness(0, 0, 1, 0) };
        leftBox.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        g.Children.Add(leftBox);
        Grid.SetColumn(sv, 1);
        g.Children.Add(sv);
        var box = new Border { Child = g, BorderThickness = new Thickness(0, 1, 0, 1) };
        box.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        var col = K.Col(8, box);
        if (undated.Count > 0) col.Children.Add(K.Faint(L.T("win.db.undated", "n", undated.Count)));
        Child = col;
    }
}

// ============================================================================================
// 图表
// ============================================================================================

/// <summary>
/// 图表视图（网页版 DbChart.vue）：图表类型、横轴、纵轴与聚合存在视图 config.chart；核心 render.chart 按数据源是数据库取数排版（§12.3），这里照 Scene 画。
/// 宽度变化、主题变化、查询结果变化时（合并 250 ms）重新请求；只保留当前这一份 Scene（§14.8）。
/// </summary>
internal sealed class DbChartView : DbViewBase
{
    private readonly SceneView scene = new() { FitWidth = true, HorizontalAlignment = HorizontalAlignment.Left };
    private readonly Border sceneHost = new() { MinHeight = 360 };
    private readonly Region bar;
    private CountedResource? sceneCount;
    private System.Windows.Threading.DispatcherTimer? timer;
    private int seq;
    private double lastWidth;

    public DbChartView(DbState db, DatabaseView host) : base(db, host)
    {
        bar = new Region(BuildBar);
        sceneHost.Child = scene;
        Child = K.Col(10, bar, sceneHost);
        Theme.Changed.Watch(this, Schedule);
        db.Changed.Watch(this, () => { bar.Invalidate(); Schedule(); });
        SizeChanged += (_, e) =>
        {
            if (Math.Abs(e.NewSize.Width - lastWidth) < 8) return;
            lastWidth = e.NewSize.Width;
            Schedule();
        };
        Schedule();
    }

    private JObj Cfg => Db.ViewConfig.ObjOrEmpty("chart");

    private void Set(string k, object? v)
    {
        var c = Cfg.Clone();
        if (v == null) c.Remove(k);
        else c[k] = v;
        Ui.Run(() => Db.UpdateView(Json.O("chart", c)));
    }

    private UIElement BuildBar()
    {
        var c = Cfg;
        var types = new[] { "bar", "line", "area", "pie" }.Select(t => (t, L.T("db.chartTypes." + t)));
        var xs = Db.Props.Where(p => p.Str("type") is "select" or "status" or "multi_select" or "person" or "checkbox" or "date" or "text" or "title" or "created_time").Select(p => (p.Str("id"), p.Str("name")));
        var ys = new List<(string, string)> { ("", L.T("db.count")) };
        ys.AddRange(Db.Props.Where(p => p.Str("type") is "number" or "formula" or "rollup").Select(p => (p.Str("id"), p.Str("name"))));
        var aggs = new[] { "sum", "average", "min", "max", "count" }.Select(a => (a, L.T("db.fn." + a)));
        var en = Db.CanEdit;
        var typeBox = K.Combo(types, c.Str("type", "bar"), v => Set("type", v), 100);
        var xBox = K.Combo(xs, c.Str("x"), v => Set("x", v), 120);
        var yBox = K.Combo(ys, c.Str("y"), v => Set("y", v.Length > 0 ? v : null), 120);
        var aggBox = K.Combo(aggs, c.Str("agg", "sum"), v => Set("agg", v), 90);
        foreach (var cb in new[] { typeBox, xBox, yBox, aggBox }) cb.IsEnabled = en;
        aggBox.Visibility = c.Str("y").Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        return K.Row(8, K.Faint(L.T("db.type")), typeBox, K.Faint(L.T("db.xAxis")), xBox, K.Faint(L.T("db.yAxis")), yBox, aggBox);
    }

    public override void Rebuild() => Schedule();

    private void Schedule()
    {
        if (Disposed) return;
        timer?.Stop();
        timer = Ui.After(250, () =>
        {
            timer = null;
            Ui.Run(Render);
        });
    }

    private async Task Render()
    {
        if (Disposed) return;
        var my = ++seq;
        var c = Cfg;
        var y = c.Str("y").Length > 0 ? Json.A(Json.O("property", c.Str("y"), "agg", c.Str("agg", "sum"))) : new JArr();
        var spec = Json.O("type", c.Str("type", "bar"), "title", "", "source", Json.O("kind", "database", "databaseId", Db.DbId, "viewId", Db.ViewId, "x", c.Str("x"), "y", y));
        var w = Math.Max(320, ActualWidth > 0 ? ActualWidth : 680);
        try
        {
            var r = await Core.Obj("render.chart", Json.O("data", spec, "ws", Db.Ws, "theme", Theme.ThemeName, "width", Math.Round(w), "height", 360));
            if (my != seq || Disposed) return;
            if (r.Obj("error") is { } err)
            {
                ShowError(err.Str("message", Json.Stringify(err)));
                return;
            }
            var s = r.Obj("scene") ?? r;
            sceneCount ??= new CountedResource("scene");
            scene.Scene = s;
            sceneHost.Child = scene;
        }
        catch (Exception e)
        {
            if (my != seq || Disposed) return;
            ShowError(Errors.Text(e));
        }
    }

    private void ShowError(string msg)
    {
        scene.Scene = null;
        sceneCount?.Dispose();
        sceneCount = null;
        sceneHost.Child = K.Box(K.Row(8, K.Icon("warning", 15, TK.Warning), K.Grow(K.Text(L.T("editor.renderError") + "：" + msg, 13, TK.Text2, wrap: true))), TK.BgSoft, Theme.RadiusM, null, new Thickness(12));
    }

    public override void Dispose()
    {
        if (Disposed) return;
        timer?.Stop();
        timer = null;
        Theme.Changed.Unwatch(this);
        Db.Changed.Unwatch(this);
        scene.Scene = null;
        sceneCount?.Dispose();
        sceneCount = null;
        base.Dispose();
    }
}
