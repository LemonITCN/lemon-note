using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 图谱画布（§12.9）：核心 graph.get 给出节点坐标、大小、颜色与连线（力导向布局在核心），这里原生绘制；
/// 平移（拖空白处）、缩放（滚轮）、悬停高亮邻居、点击打开页面（Ctrl 新标签）、拖动节点（松手后带 pinned 重新布局）。
/// 只画视口里的节点与连线；标题在放大到一定程度或悬停时才画。
/// </summary>
internal sealed class GraphCanvas : FrameworkElement, IDisposable
{
    private readonly string ws;
    private readonly string scope;
    private readonly string pageId;
    private List<(string Id, string Title, string Kind, Point P, double R, Color Color, double LabelZoom)> nodes = new();
    private List<(int A, int B)> edges = new();
    private Dictionary<string, int> index = new(StringComparer.Ordinal);
    private Dictionary<int, HashSet<int>> adj = new();
    private double ox, oy, zoom = 1;
    /// <summary>换主题重新取节点颜色时保持当前视图（不重新适配窗口）</summary>
    private bool keepView;
    private int hover = -1, dragNode = -1;
    private Point down, last;
    private bool panning, moved;
    private readonly JObj pinned = new();
    public JObj Filters = Json.O("show_orphans", true, "show_attachments", false, "show_tags", false, "show_unresolved", false);
    public int Depth = 2;
    private CancellationTokenSource? cts;
    private readonly CountedResource counted = new("scene");
    public string Status = "";
    public event Action? StatusChanged;

    public GraphCanvas(string ws, string scope, string pageId)
    {
        this.ws = ws;
        this.scope = scope;
        this.pageId = pageId;
        ClipToBounds = true;
        Focusable = true;
        Theme.Changed.Watch(this, () =>
        {
            if (!IsLoaded || nodes.Count == 0) { InvalidateVisual(); return; }
            keepView = true;
            Ui.Run(Load);
        });
        Loaded += (_, _) => Ui.Run(Load);
    }

    public async Task Load()
    {
        cts?.Cancel();
        var my = cts = new CancellationTokenSource();
        Status = L.T("common.loading");
        StatusChanged?.Invoke();
        try
        {
            var args = Json.O("ws", ws, "scope", scope, "depth", Depth, "filters", Filters, "size", Json.O("w", Math.Max(300, ActualWidth), "h", Math.Max(300, ActualHeight)));
            if (scope == "local") args["page_id"] = pageId;
            if (pinned.Count > 0) args["pinned"] = pinned;
            // 节点颜色由核心按主题与强调色给（§12.9），所以请求带上当前值，切换主题时重新取
            var r = await Core.Obj("graph.get", Render.Stamp(args), my.Token);
            if (my.IsCancellationRequested) return;
            var list = r.ArrOrEmpty("nodes").Objs().Select(n => (n.Str("id"), n.Str("title"), n.Str("kind", "page"), new Point(n.Num("x"), n.Num("y")), Math.Max(2, n.Num("r", 4)), Colors2.Parse(n.Str("color"), Theme.Text3), n.Has("label_zoom") ? n.Num("label_zoom") : 0.7)).ToList();
            nodes = list;
            index = new Dictionary<string, int>(StringComparer.Ordinal);
            for (var i = 0; i < nodes.Count; i++) index[nodes[i].Id] = i;
            edges = r.ArrOrEmpty("edges").Objs().Select(e => (index.TryGetValue(e.Str("a"), out var a) ? a : -1, index.TryGetValue(e.Str("b"), out var b) ? b : -1)).Where(e => e.Item1 >= 0 && e.Item2 >= 0).ToList();
            adj = new Dictionary<int, HashSet<int>>();
            foreach (var (a, b) in edges)
            {
                if (!adj.TryGetValue(a, out var sa)) adj[a] = sa = new HashSet<int>();
                if (!adj.TryGetValue(b, out var sb)) adj[b] = sb = new HashSet<int>();
                sa.Add(b);
                sb.Add(a);
            }
            if (pinned.Count == 0 && !keepView) FitView(r.Obj("bounds"));
            keepView = false;
            Status = L.T("win.graph.count", "nodes", nodes.Count, "edges", edges.Count);
            StatusChanged?.Invoke();
            InvalidateVisual();
        }
        catch (OperationCanceledException) { }
        catch (CoreError e) when (e.Code == "not_implemented")
        {
            Status = L.T("win.visual.unavailable");
            StatusChanged?.Invoke();
        }
        catch (Exception e)
        {
            Status = Errors.Text(e);
            StatusChanged?.Invoke();
        }
    }

    private void FitView(JObj? bounds)
    {
        if (nodes.Count == 0) return;
        double x0, y0, x1, y1;
        if (bounds != null && bounds.Num("w", bounds.Num("width")) > 0)
        {
            x0 = bounds.Num("x");
            y0 = bounds.Num("y");
            x1 = x0 + bounds.Num("w", bounds.Num("width"));
            y1 = y0 + bounds.Num("h", bounds.Num("height"));
        }
        else
        {
            x0 = nodes.Min(n => n.P.X);
            y0 = nodes.Min(n => n.P.Y);
            x1 = nodes.Max(n => n.P.X);
            y1 = nodes.Max(n => n.P.Y);
        }
        var w = Math.Max(1, ActualWidth);
        var h = Math.Max(1, ActualHeight);
        zoom = Math.Max(0.05, Math.Min(3, Math.Min(w / Math.Max(1, x1 - x0 + 80), h / Math.Max(1, y1 - y0 + 80))));
        ox = (x0 + x1) / 2 - w / 2 / zoom;
        oy = (y0 + y1) / 2 - h / 2 / zoom;
    }

    private Point ToScreen(Point p) => new((p.X - ox) * zoom, (p.Y - oy) * zoom);
    private Point ToWorld(Point s) => new(ox + s.X / zoom, oy + s.Y / zoom);

    protected override void OnRender(DrawingContext dc)
    {
        dc.DrawRectangle(Theme.BrushOf(Theme.Bg), null, new Rect(0, 0, ActualWidth, ActualHeight));
        if (nodes.Count == 0) return;
        var view = new Rect(-40, -40, ActualWidth + 80, ActualHeight + 80);
        var focus = hover >= 0 ? hover : dragNode;
        var neighbors = focus >= 0 && adj.TryGetValue(focus, out var ns) ? ns : null;
        var dim = focus >= 0;
        var line = Theme.PenOf(Colors2.WithAlpha(Theme.Text3, dim ? 0.15 : 0.45), Math.Max(0.5, zoom * 0.8));
        var hot = Theme.PenOf(Theme.Accent, Math.Max(1, zoom * 1.2));
        foreach (var (a, b) in edges)
        {
            var pa = ToScreen(nodes[a].P);
            var pb = ToScreen(nodes[b].P);
            if (!view.Contains(pa) && !view.Contains(pb)) continue;
            dc.DrawLine(focus >= 0 && (a == focus || b == focus) ? hot : line, pa, pb);
        }
        var ppd = VisualTreeHelper.GetDpi(this).PixelsPerDip;
        for (var i = 0; i < nodes.Count; i++)
        {
            var n = nodes[i];
            var p = ToScreen(n.P);
            if (!view.Contains(p)) continue;
            var on = i == focus || neighbors?.Contains(i) == true;
            var color = n.Id == pageId ? Theme.Accent : n.Kind == "unresolved" ? Theme.Text3 : n.Color;
            var r = Math.Max(2.5, n.R * Math.Max(0.6, Math.Min(2, zoom)));
            dc.DrawEllipse(Theme.BrushOf(dim && !on ? Colors2.WithAlpha(color, 0.3) : color), n.Kind == "tag" ? Theme.PenOf(Theme.Bg, 1) : null, p, r, r);
            // 标题按核心给的 label_zoom 显示（§12.9）：缩放 ≥ 它才画，0 总是画；悬停与相邻节点总是画
            if (zoom >= n.LabelZoom || on || i == focus)
            {
                var ft = new FormattedText(n.Title.Length > 0 ? n.Title : L.T("common.untitled"), CultureInfo.CurrentUICulture, FlowDirection.LeftToRight, new Typeface(Theme.UiFont, FontStyles.Normal, i == focus ? FontWeights.SemiBold : FontWeights.Normal, FontStretches.Normal), 12, Theme.BrushOf(dim && !on ? Theme.Text3 : Theme.Text2), ppd);
                dc.DrawText(ft, new Point(p.X - ft.Width / 2, p.Y + r + 3));
            }
        }
    }

    private int NodeAt(Point s)
    {
        for (var i = nodes.Count - 1; i >= 0; i--)
        {
            var p = ToScreen(nodes[i].P);
            var r = Math.Max(6, nodes[i].R * zoom + 3);
            if ((p - s).Length <= r) return i;
        }
        return -1;
    }

    protected override void OnMouseMove(MouseEventArgs e)
    {
        base.OnMouseMove(e);
        var s = e.GetPosition(this);
        if (e.LeftButton == MouseButtonState.Pressed && IsMouseCaptured)
        {
            var d = s - last;
            last = s;
            if ((s - down).Length > 3) moved = true;
            if (dragNode >= 0)
            {
                var n = nodes[dragNode];
                nodes[dragNode] = (n.Id, n.Title, n.Kind, ToWorld(s), n.R, n.Color, n.LabelZoom);
            }
            else if (panning)
            {
                ox -= d.X / zoom;
                oy -= d.Y / zoom;
            }
            InvalidateVisual();
            return;
        }
        var h = NodeAt(s);
        if (h != hover)
        {
            hover = h;
            Cursor = h >= 0 ? Cursors.Hand : Cursors.Arrow;
            ToolTip = h >= 0 ? nodes[h].Title : null;
            InvalidateVisual();
        }
    }

    protected override void OnMouseLeftButtonDown(MouseButtonEventArgs e)
    {
        base.OnMouseLeftButtonDown(e);
        Focus();
        down = last = e.GetPosition(this);
        moved = false;
        dragNode = NodeAt(down);
        panning = dragNode < 0;
        CaptureMouse();
        e.Handled = true;
    }

    protected override void OnMouseLeftButtonUp(MouseButtonEventArgs e)
    {
        base.OnMouseLeftButtonUp(e);
        if (!IsMouseCaptured) return;
        ReleaseMouseCapture();
        if (dragNode >= 0)
        {
            var n = nodes[dragNode];
            if (moved)
            {
                pinned[n.Id] = Json.A(Math.Round(n.P.X, 1), Math.Round(n.P.Y, 1));
                Ui.Run(Load);
            }
            else if (n.Kind is "page") MainWindow.Instance?.Workbench.OpenPage(ws, n.Id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
            else if (n.Kind == "tag") SearchDialog.Show("#" + n.Title);
            else if (n.Kind == "file") MainWindow.Instance?.Workbench.OpenFile("file:" + n.Id, n.Title);
        }
        dragNode = -1;
        panning = false;
    }

    protected override void OnMouseWheel(MouseWheelEventArgs e)
    {
        base.OnMouseWheel(e);
        var s = e.GetPosition(this);
        var before = ToWorld(s);
        zoom = Math.Max(0.05, Math.Min(6, zoom * (e.Delta > 0 ? 1.15 : 1 / 1.15)));
        ox = before.X - s.X / zoom;
        oy = before.Y - s.Y / zoom;
        InvalidateVisual();
        e.Handled = true;
    }

    protected override void OnMouseLeave(MouseEventArgs e)
    {
        base.OnMouseLeave(e);
        if (hover < 0) return;
        hover = -1;
        InvalidateVisual();
    }

    public void ResetPins()
    {
        pinned.Keys.ToList().ForEach(k => pinned.Remove(k));
        Ui.Run(Load);
    }

    public void Dispose()
    {
        cts?.Cancel();
        Theme.Changed.Unwatch(this);
        nodes = new List<(string, string, string, Point, double, Color, double)>();
        edges = new List<(int, int)>();
        counted.Dispose();
    }
}

/// <summary>图谱的筛选（§12.9：标签、文件夹、孤立页面、附件、标签节点、未解析链接）</summary>
internal static class GraphFilters
{
    public static UIElement Build(GraphCanvas g, bool local)
    {
        var f = g.Filters;
        CheckBox C(string key, string label) => K.Check(L.T(label), f.Bool(key), v =>
        {
            f[key] = v;
            Ui.Run(g.Load);
        });
        var tags = new Field(string.Join(" ", f.Strs("tags")), L.T("win.graph.filterTags"));
        tags.Submitted += () =>
        {
            f["tags"] = Json.A(tags.Text.Split(new[] { ' ', ',' }, StringSplitOptions.RemoveEmptyEntries).Select(t => t.TrimStart('#')));
            Ui.Run(g.Load);
        };
        var folders = new Field(string.Join(" ", f.Strs("folders")), L.T("win.graph.filterFolders"));
        folders.Submitted += () =>
        {
            f["folders"] = Json.A(folders.Text.Split(new[] { ',' }, StringSplitOptions.RemoveEmptyEntries).Select(t => t.Trim()));
            Ui.Run(g.Load);
        };
        var depth = local ? K.Combo(new[] { ("1", "1"), ("2", "2"), ("3", "3"), ("4", "4") }, g.Depth.ToString(), v =>
        {
            g.Depth = int.TryParse(v, out var n) ? n : 2;
            Ui.Run(g.Load);
        }, 60) : null;
        return K.Col(8,
            local ? K.FormRow(L.T("win.graph.depth"), depth!, labelWidth: 80) : null,
            tags, folders,
            C("show_orphans", "win.graph.orphans"), C("show_attachments", "win.graph.attachments"), C("show_tags", "win.graph.tags"), C("show_unresolved", "win.graph.unresolved"),
            K.Link(L.T("win.graph.resetLayout"), g.ResetPins));
    }
}

/// <summary>全库图谱标签页（§12.9：一个标签页）</summary>
internal sealed class GraphTab : Border, ITabView
{
    private readonly GraphCanvas canvas;
    private readonly CountedResource counted = new("tab");
    private readonly TextBlock status = K.Faint("");

    public GraphTab(Workbench wb, TabState t)
    {
        canvas = new GraphCanvas(t.Ws, "all", "");
        if (t.Target.Length > 0 && Json.TryParse(t.Target, out var parsed) && parsed is JObj saved)
        {
            if (saved.Obj("filters") is { } fl) canvas.Filters = fl;
            else if (saved.Str("query").Length > 0 && Json.TryParse(saved.Str("query"), out var q) && q is JObj qf) canvas.Filters = qf;
        }
        canvas.StatusChanged += OnStatus;
        var filters = new Border { Child = GraphFilters.Build(canvas, false), Padding = new Thickness(12), Width = 220, Visibility = Visibility.Collapsed, BorderThickness = new Thickness(1, 0, 0, 0) };
        filters.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        filters.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
        var bar = K.Row(8, K.Icon("graph", 16, TK.Text2), K.Semi(L.T("win.graph.title")), status, K.Spacer(),
            K.ToolButton(L.T("win.graph.filters"), "filter", () => filters.Visibility = filters.Visibility == Visibility.Visible ? Visibility.Collapsed : Visibility.Visible),
            K.IconButton("star", L.T("win.bookmark.add"), () => Ui.Run(async () =>
            {
                try
                {
                    await Workspaces.Store(t.Ws).AddBookmark("graph", query: Json.Stringify(canvas.Filters), title: L.T("win.graph.title"));
                    Toast.Success(L.T("win.bookmark.added"));
                }
                catch (Exception e) { Toast.Error(e); }
            }), 16, 28),
            K.IconButton("refresh", L.T("win.refresh"), () => Ui.Run(canvas.Load), 16, 28));
        bar.Height = 44;
        bar.Margin = new Thickness(14, 0, 10, 0);
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        Grid.SetColumnSpan(bar, 2);
        g.Children.Add(bar);
        Grid.SetRow(canvas, 1);
        g.Children.Add(canvas);
        Grid.SetRow(filters, 1);
        Grid.SetColumn(filters, 1);
        g.Children.Add(filters);
        Child = g;
        SetResourceReference(BackgroundProperty, TK.Bg);
    }

    private void OnStatus() => status.Text = canvas.Status;

    public FrameworkElement Element => this;
    public void Save(TabState state) => state.Target = Json.Stringify(Json.O("filters", canvas.Filters));
    public void FocusContent() => canvas.Focus();

    public void Dispose()
    {
        canvas.StatusChanged -= OnStatus;
        canvas.Dispose();
        counted.Dispose();
    }
}

/// <summary>右侧面板的局部图谱（以当前页面为中心，深度可调）</summary>
internal sealed class LocalGraphView : Border, IDisposable
{
    private readonly GraphCanvas canvas;
    private readonly TextBlock status = K.Faint("", 12);

    public LocalGraphView(string ws, string pageId)
    {
        canvas = new GraphCanvas(ws, "local", pageId);
        canvas.StatusChanged += OnStatus;
        var filters = new Border { Child = GraphFilters.Build(canvas, true), Padding = new Thickness(10), Visibility = Visibility.Collapsed };
        var head = K.Row(4, status, K.Spacer(), K.IconButton("filter", L.T("win.graph.filters"), () => filters.Visibility = filters.Visibility == Visibility.Visible ? Visibility.Collapsed : Visibility.Visible, 15, 26),
            K.IconButton("graph", L.T("win.graph.title"), () => MainWindow.Instance?.Workbench.OpenGraph(), 15, 26));
        head.Margin = new Thickness(10, 4, 6, 4);
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.Children.Add(head);
        Grid.SetRow(filters, 1);
        g.Children.Add(filters);
        Grid.SetRow(canvas, 2);
        g.Children.Add(canvas);
        Child = g;
    }

    private void OnStatus() => status.Text = canvas.Status;

    public void Dispose()
    {
        canvas.StatusChanged -= OnStatus;
        canvas.Dispose();
    }
}
