using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shapes;
using System.Windows.Shell;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>白板块在页面里的缩略图（render.whiteboard 不带视口 = 全部内容），点击进入全屏编辑（§12.7）</summary>
internal sealed class WhiteboardBlockView : VisualBlockBase
{
    private readonly SceneView thumb = new() { FitWidth = true, Interactive = false, HorizontalAlignment = HorizontalAlignment.Center };
    private CancellationTokenSource? cts;

    public WhiteboardBlockView(JObj node, BlockContext ctx) : base(node, ctx, "whiteboard", node.Obj("attrs")?.Str("title") is { Length: > 0 } t ? t : L.T("editor.whiteboard"))
    {
        thumb.Ws = ctx.Ws;
        var host = new Border { Child = thumb, Padding = new Thickness(12), MinHeight = 120, Cursor = Cursors.Hand, Background = Brushes.Transparent, MaxHeight = 420 };
        host.MouseLeftButtonUp += (_, _) => Open();
        Body.Child = host;
        RebuildActions();
        Ui.Run(Render);
    }

    protected override void RebuildActions()
    {
        Actions.Children.Clear();
        Actions.Children.Add(ToolButton(Editable ? "edit" : "eye", Editable ? L.T("common.edit") : L.T("common.open"), Open));
    }

    private void Open() => WhiteboardWindow.Open(Ctx.Ws, Ctx.PageId, Node, n =>
    {
        Node = n;
        Ctx.Commit(n);
        Ui.Run(Render);
    }, !Editable);

    private async Task Render()
    {
        cts?.Cancel();
        var my = cts = new CancellationTokenSource();
        RenderResult r;
        try { r = await LemonNote.Render.Call("render.whiteboard", Json.O("data", Attrs["data"] ?? new JObj(), "theme", Theme.ThemeName), my.Token); }
        catch (OperationCanceledException) { return; }
        if (Disposed || my.IsCancellationRequested) return;
        if (r.Scene == null)
        {
            var count = (Attrs.Obj("data")?.ArrOrEmpty("elements").Count ?? 0);
            ((Border)Body.Child).Child = Placeholder("", r.Unavailable ? L.T("win.visual.unavailable") + " · " + L.T("win.visual.elements", "n", count) : r.Error, !r.Unavailable);
            return;
        }
        ((Border)Body.Child).Child = thumb;
        thumb.Scene = r.Scene;
    }

    public override void Update(JObj node)
    {
        Node = node;
        Ui.Run(Render);
    }

    protected override void OnTheme() => Ui.Run(Render);

    protected override void OnDispose()
    {
        cts?.Cancel();
        thumb.Dispose();
    }
}

/// <summary>
/// 白板全屏编辑窗口（§12.7）：核心负责渲染（手绘风）、命中测试与编辑；界面负责画布平移缩放（视口变化限频 60 fps 重新请求 Scene，核心按视口裁剪）、
/// 工具栏与快捷键（V 选择、R 矩形、D 菱形、O 椭圆、A 箭头、L 线、P 画笔、T 文字、I 图片、E 橡皮）、拖动时的临时外框原生即时跟手，松手再 whiteboard.edit。
/// 撤销重做在窗口内按数据快照做；关闭（或停止编辑 2 秒）时交回节点 JSON。
/// </summary>
internal sealed class WhiteboardWindow : Window
{
    private static WhiteboardWindow? openWindow;
    private readonly string ws, pageId;
    private JObj node;
    private JObj data;
    private readonly Action<JObj> onSave;
    private readonly bool readOnly;
    private readonly SceneView scene = new() { Interactive = false };
    private readonly Canvas overlay = new() { Background = Brushes.Transparent, ClipToBounds = true, Focusable = true, FocusVisualStyle = null };
    private readonly Grid stage = new();
    private readonly Flex tools = new() { Horizontal = true, Spacing = 2 };
    private readonly Flex style = new() { Horizontal = true, Spacing = 4 };
    private readonly TextBlock zoomText = K.Text("100%", 12.5, TK.Text2);
    private readonly CountedResource counted = new("window");
    private string tool = "select";
    private double vx, vy, zoom = 1;
    private List<string> selected = new();
    private readonly List<JObj> undo = new(), redo = new();
    private CancellationTokenSource? renderCts;
    private DateTime lastRender;
    private DispatcherTimerLite? renderTimer, saveTimer;
    private bool dirty;
    private JObj currentStyle = Json.O("strokeColor", "#1e1e1e", "backgroundColor", "transparent", "strokeWidth", 2, "roughness", 1, "fontSize", 20);

    // 拖动状态
    private Point downScreen, lastScreen;
    private string dragMode = "";
    private string handle = "";
    private readonly List<Point> freePoints = new();
    private Shape? temp;
    private bool spaceDown;

    public static void Open(string ws, string pageId, JObj node, Action<JObj> onSave, bool readOnly)
    {
        if (openWindow != null)
        {
            openWindow.Activate();
            return;
        }
        var w = new WhiteboardWindow(ws, pageId, node, onSave, readOnly);
        openWindow = w;
        w.Show();
    }

    private WhiteboardWindow(string ws, string pageId, JObj node, Action<JObj> onSave, bool readOnly)
    {
        this.ws = ws;
        this.pageId = pageId;
        this.node = node;
        this.onSave = onSave;
        this.readOnly = readOnly;
        data = node.Obj("attrs")?.Obj("data")?.Clone() ?? Json.O("type", "excalidraw", "elements", new JArr(), "appState", new JObj(), "files", new JObj());
        if (data.Arr("elements") == null) data["elements"] = new JArr();
        Title = (node.Obj("attrs")?.Str("title") is { Length: > 0 } t ? t : L.T("editor.whiteboard")) + " - " + (L.IsZh ? "柠檬笔记" : "Lemon Note");
        Owner = MainWindow.Instance;
        WindowState = WindowState.Maximized;
        if (AppIcon.Image is { } icon) Icon = icon;
        SetResourceReference(BackgroundProperty, TK.Bg);
        SetResourceReference(FontFamilyProperty, TK.UiFont);
        WindowChrome.SetWindowChrome(this, new WindowChrome { CaptionHeight = 44, ResizeBorderThickness = new Thickness(6), GlassFrameThickness = new Thickness(0, 0, 0, 1), UseAeroCaptionButtons = false });
        currentStyle["strokeColor"] = Theme.Dark ? "#e6e6e3" : "#1e1e1e";
        scene.Ws = ws;
        BuildToolbar();
        stage.Children.Add(scene);
        stage.Children.Add(overlay);
        stage.ClipToBounds = true;
        stage.SetResourceReference(Grid.BackgroundProperty, TK.Bg);
        var root = new Grid();
        root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        var close = K.IconButton("close", L.T("common.close"), Close, 16, 32);
        var bar = K.Box(K.Row(8, K.Icon("whiteboard", 18, TK.Text2), K.Semi(node.Obj("attrs")?.Str("title") is { Length: > 0 } tt ? tt : L.T("editor.whiteboard")), K.Gap(12), tools, K.Gap(8), style, K.Spacer(),
            K.IconButton("undo", L.T("win.visual.undo") + " (Ctrl+Z)", Undo, 16, 30), K.IconButton("redo", L.T("win.visual.redo") + " (Ctrl+Y)", Redo, 16, 30),
            K.IconButton("minus", L.T("win.cmd.zoomOut"), () => ZoomAt(1 / 1.2, Center()), 16, 30), zoomText, K.IconButton("plus", L.T("win.cmd.zoomIn"), () => ZoomAt(1.2, Center()), 16, 30),
            K.IconButton("view:fit", L.T("win.visual.fit"), Fit, 16, 30), K.Gap(8), close), TK.BgSoft, 0, TK.Border, new Thickness(12, 6, 8, 6), new Thickness(0, 0, 0, 1));
        root.Children.Add(bar);
        Grid.SetRow(stage, 1);
        root.Children.Add(stage);
        Content = root;
        overlay.MouseLeftButtonDown += OnDown;
        overlay.MouseMove += OnMove;
        overlay.MouseLeftButtonUp += OnUp;
        overlay.MouseWheel += OnWheel;
        overlay.MouseDown += OnMiddleDown;
        PreviewKeyDown += OnKey;
        KeyUp += OnKeyUp;
        stage.SizeChanged += (_, _) => RequestRender();
        Loaded += (_, _) =>
        {
            Fit();
            overlay.Focus();
        };
        SourceInitialized += (_, _) => Theme.ApplyWindowFrame(this);
        // 全屏编辑窗口也要跟着切换主题重画（原来只有页面里的白板块跟）
        Theme.Changed.Watch(this, () => { Theme.ApplyWindowFrame(this); RequestRender(); });
        Closed += OnClosed;
    }

    // ================= 工具栏 =================

    private static readonly (string Tool, string Icon, string Key, string Shortcut)[] Tools =
    {
        // 工具图标统一用核心的 wb:* 名字（§12.2）
        ("select", "wb:select", "win.visual.tool.select", "V"), ("hand", "wb:hand", "win.visual.tool.hand", "H"), ("rectangle", "wb:rectangle", "win.visual.tool.rect", "R"),
        ("diamond", "wb:diamond", "win.visual.tool.diamond", "D"), ("ellipse", "wb:ellipse", "win.visual.tool.ellipse", "O"), ("arrow", "wb:arrow", "win.visual.tool.arrow", "A"),
        ("line", "wb:line", "win.visual.tool.line", "L"), ("freedraw", "wb:pen", "win.visual.tool.pen", "P"), ("text", "wb:text", "win.visual.tool.text", "T"),
        ("image", "wb:image", "win.visual.tool.image", "I"), ("eraser", "wb:eraser", "win.visual.tool.eraser", "E"),
    };

    private void BuildToolbar()
    {
        tools.Children.Clear();
        if (readOnly) return;
        foreach (var (t, icon, key, sc) in Tools)
        {
            var b = K.IconButton(icon, L.T(key) + " (" + sc + ")", () => SetTool(t), 17, 32, tool == t);
            tools.Children.Add(b);
        }
        BuildStyle();
    }

    private void BuildStyle()
    {
        style.Children.Clear();
        if (readOnly) return;
        Btn? stroke = null, fill = null, width = null, rough = null, more = null;
        string[] palette = { "#1e1e1e", "#e6e6e3", "#e03131", "#2f9e44", "#1971c2", "#f08c00", "#9c36b5", "#868e96" };
        stroke = ColorButton(currentStyle.Str("strokeColor"), L.T("win.visual.stroke"), () => K.ShowMenuBelow(stroke!, palette.Select(c => (MenuSpec?)new MenuSpec(c, () => ApplyStyle("strokeColor", c)))));
        fill = ColorButton(currentStyle.Str("backgroundColor"), L.T("win.visual.fill"), () => K.ShowMenuBelow(fill!, new[] { "transparent", "#ffc9c9", "#b2f2bb", "#a5d8ff", "#ffec99", "#eebefa", "#dee2e6" }.Select(c => (MenuSpec?)new MenuSpec(c == "transparent" ? L.T("common.none") : c, () => ApplyStyle("backgroundColor", c)))));
        width = K.ToolButton(currentStyle.Num("strokeWidth").ToString("0"), null, () => K.ShowMenuBelow(width!, new[] { 1, 2, 4 }.Select(n => (MenuSpec?)new MenuSpec(L.T("win.visual.width" + n), () => ApplyStyle("strokeWidth", n)))));
        K.Tip(width, L.T("win.visual.strokeWidth"));
        rough = K.ToolButton(L.T("win.visual.rough" + currentStyle.Int("roughness")), null, () => K.ShowMenuBelow(rough!, new[] { 0, 1, 2 }.Select(n => (MenuSpec?)new MenuSpec(L.T("win.visual.rough" + n), () => ApplyStyle("roughness", n)))));
        more = K.IconButton("more", L.T("common.more"), () => K.ShowMenuBelow(more!, new MenuSpec?[]
        {
            new(L.T("win.visual.alignLeft"), () => Op("align", Json.O("ids", Json.A(selected), "how", "left")), "align-left", Enabled: selected.Count > 1),
            new(L.T("win.visual.alignCenter"), () => Op("align", Json.O("ids", Json.A(selected), "how", "center")), "align-center", Enabled: selected.Count > 1),
            new(L.T("win.visual.alignRight"), () => Op("align", Json.O("ids", Json.A(selected), "how", "right")), "align-right", Enabled: selected.Count > 1),
            new(L.T("win.visual.alignTop"), () => Op("align", Json.O("ids", Json.A(selected), "how", "top")), "arrow-up", Enabled: selected.Count > 1),
            new(L.T("win.visual.alignBottom"), () => Op("align", Json.O("ids", Json.A(selected), "how", "bottom")), "arrow-down", Enabled: selected.Count > 1),
            new(L.T("win.visual.distributeH"), () => Op("distribute", Json.O("ids", Json.A(selected), "axis", "x")), "columns", Enabled: selected.Count > 2),
            new(L.T("win.visual.distributeV"), () => Op("distribute", Json.O("ids", Json.A(selected), "axis", "y")), "columns", Enabled: selected.Count > 2),
            MenuSpec.Sep,
            new(L.T("win.visual.front"), () => Op("layer", Json.O("ids", Json.A(selected), "to", "front")), "arrow-up", "Ctrl+Shift+]", Enabled: selected.Count > 0),
            new(L.T("win.visual.back"), () => Op("layer", Json.O("ids", Json.A(selected), "to", "back")), "arrow-down", "Ctrl+Shift+[", Enabled: selected.Count > 0),
            new(L.T("win.visual.group"), () => Op("group", Json.O("ids", Json.A(selected))), "folder", "Ctrl+G", Enabled: selected.Count > 1),
            new(L.T("win.visual.ungroup"), () => Op("ungroup", Json.O("ids", Json.A(selected))), "folder", "Ctrl+Shift+G", Enabled: selected.Count > 0),
            new(L.T("page.duplicate"), () => Op("duplicate", Json.O("ids", Json.A(selected))), "duplicate", "Ctrl+D", Enabled: selected.Count > 0),
            new(L.T("common.delete"), () => Op("delete", Json.O("ids", Json.A(selected))), "trash", "Del", Danger: true, Enabled: selected.Count > 0),
        }), 16, 30);
        style.Children.Add(stroke);
        style.Children.Add(fill);
        style.Children.Add(width);
        style.Children.Add(rough);
        style.Children.Add(more);
    }

    private static Btn ColorButton(string color, string tip, Action click)
    {
        var sw = new Border { Width = 16, Height = 16, CornerRadius = new CornerRadius(4), BorderThickness = new Thickness(1), Background = color == "transparent" ? Brushes.Transparent : Theme.BrushOf(Colors2.Parse(color)) };
        sw.SetResourceReference(Border.BorderBrushProperty, TK.BorderStrong);
        var b = new Btn { Width = 30, Height = 30, CornerRadius = new CornerRadius(5), Child = K.Center(sw) };
        b.Click += click;
        K.Tip(b, tip);
        return b;
    }

    private void ApplyStyle(string key, object value)
    {
        currentStyle[key] = value;
        if (selected.Count > 0) Op("set_style", Json.O("ids", Json.A(selected), "style", Json.O(key, value)));
        BuildStyle();
    }

    private void SetTool(string t)
    {
        if (t == "image")
        {
            Ui.Run(InsertImage);
            return;
        }
        tool = t;
        overlay.Cursor = t switch { "select" => Cursors.Arrow, "hand" => Cursors.Hand, "text" => Cursors.IBeam, "eraser" => Cursors.Cross, _ => Cursors.Cross };
        BuildToolbar();
    }

    // ================= 坐标、视口 =================

    private Point ToCanvas(Point screen) => new(vx + screen.X / zoom, vy + screen.Y / zoom);
    private Point ToScreen(Point c) => new((c.X - vx) * zoom, (c.Y - vy) * zoom);
    private Point Center() => new(stage.ActualWidth / 2, stage.ActualHeight / 2);

    private void ZoomAt(double factor, Point screen)
    {
        var before = ToCanvas(screen);
        zoom = Math.Max(0.1, Math.Min(8, zoom * factor));
        vx = before.X - screen.X / zoom;
        vy = before.Y - screen.Y / zoom;
        zoomText.Text = Math.Round(zoom * 100) + "%";
        RequestRender();
        DrawSelection();
    }

    /// <summary>缩放到能看见全部内容</summary>
    private void Fit()
    {
        var b = ContentBounds();
        var w = Math.Max(200, stage.ActualWidth);
        var h = Math.Max(200, stage.ActualHeight);
        if (b.IsEmpty)
        {
            zoom = 1;
            vx = -w / 2;
            vy = -h / 2;
        }
        else
        {
            zoom = Math.Max(0.1, Math.Min(2, Math.Min(w / (b.Width + 120), h / (b.Height + 120))));
            vx = b.X + b.Width / 2 - w / 2 / zoom;
            vy = b.Y + b.Height / 2 - h / 2 / zoom;
        }
        zoomText.Text = Math.Round(zoom * 100) + "%";
        RequestRender();
        DrawSelection();
    }

    private IEnumerable<JObj> Elements => data.ArrOrEmpty("elements").Objs().Where(e => !e.Bool("isDeleted"));

    private static Rect BoundsOf(JObj e)
    {
        var x = e.Num("x");
        var y = e.Num("y");
        var w = e.Num("width");
        var h = e.Num("height");
        if (e.Arr("points") is { Count: > 0 } pts)
        {
            var xs = pts.OfType<JArr>().Select(p => Json.AsNumber(p.Count > 0 ? p[0] : 0)).ToList();
            var ys = pts.OfType<JArr>().Select(p => Json.AsNumber(p.Count > 1 ? p[1] : 0)).ToList();
            if (xs.Count > 0) return new Rect(x + xs.Min(), y + ys.Min(), Math.Max(1, xs.Max() - xs.Min()), Math.Max(1, ys.Max() - ys.Min()));
        }
        return new Rect(Math.Min(x, x + w), Math.Min(y, y + h), Math.Max(1, Math.Abs(w)), Math.Max(1, Math.Abs(h)));
    }

    private Rect ContentBounds()
    {
        Rect? r = null;
        foreach (var e in Elements)
        {
            var b = BoundsOf(e);
            r = r == null ? b : Rect.Union(r.Value, b);
        }
        return r ?? Rect.Empty;
    }

    /// <summary>视口变化后请求新的 Scene：限频 60 fps，旧请求取消</summary>
    private void RequestRender()
    {
        var since = (DateTime.UtcNow - lastRender).TotalMilliseconds;
        renderTimer?.Cancel();
        renderTimer = DispatcherTimerLite.After(since >= 16 ? 0 : (int)(16 - since), () => Ui.Run(RenderNow));
    }

    private async Task RenderNow()
    {
        lastRender = DateTime.UtcNow;
        renderCts?.Cancel();
        var my = renderCts = new CancellationTokenSource();
        var vp = Json.O("x", vx, "y", vy, "zoom", zoom, "w", Math.Max(1, stage.ActualWidth), "h", Math.Max(1, stage.ActualHeight));
        RenderResult r;
        try { r = await Render.Call("render.whiteboard", Json.O("data", data, "theme", Theme.ThemeName, "viewport", vp, "selected", Json.A(selected)), my.Token); }
        catch (OperationCanceledException) { return; }
        if (my.IsCancellationRequested || !IsLoaded) return;
        if (r.Unavailable)
        {
            PageEditor.NotifyMissing("render.whiteboard");
            DrawFallback();
            return;
        }
        if (r.Scene != null) scene.Scene = r.Scene;
    }

    /// <summary>核心还不能渲染白板时：用元素外框画个示意（至少能看见、能选）</summary>
    private void DrawFallback()
    {
        var items = new JArr();
        foreach (var e in Elements)
        {
            var b = BoundsOf(e);
            var p = ToScreen(b.TopLeft);
            items.Add(Json.O("t", "rect", "x", p.X, "y", p.Y, "w", b.Width * zoom, "h", b.Height * zoom, "stroke", e.Str("strokeColor", "#888888"), "sw", 1, "r", 2));
            if (e.Str("text").Length > 0) items.Add(Json.O("t", "text", "x", p.X + 4, "y", p.Y + 4, "s", e.Str("text"), "size", 14 * zoom, "base", "top"));
        }
        scene.Scene = Json.O("w", stage.ActualWidth, "h", stage.ActualHeight, "items", items);
    }

    // ================= 鼠标 =================

    private void OnMiddleDown(object sender, MouseButtonEventArgs e)
    {
        if (e.ChangedButton != MouseButton.Middle) return;
        dragMode = "pan";
        downScreen = lastScreen = e.GetPosition(stage);
        overlay.CaptureMouse();
        e.Handled = true;
    }

    private void OnWheel(object sender, MouseWheelEventArgs e)
    {
        if (Keyboard.Modifiers.HasFlag(ModifierKeys.Control)) ZoomAt(e.Delta > 0 ? 1.1 : 1 / 1.1, e.GetPosition(stage));
        else
        {
            if (Keyboard.Modifiers.HasFlag(ModifierKeys.Shift)) vx -= e.Delta / zoom;
            else vy -= e.Delta / zoom;
            RequestRender();
            DrawSelection();
        }
        e.Handled = true;
    }

    private void OnDown(object sender, MouseButtonEventArgs e)
    {
        overlay.Focus();
        downScreen = lastScreen = e.GetPosition(stage);
        overlay.CaptureMouse();
        var c = ToCanvas(downScreen);
        if (spaceDown || readOnly || tool == "hand")
        {
            dragMode = "pan";
            return;
        }
        if (e.ClickCount == 2)
        {
            Ui.Run(async () =>
            {
                var hit = await Hit(c);
                if (hit.Id.Length > 0) StartText(hit.Id, c);
                else StartText("", c);
            });
            return;
        }
        switch (tool)
        {
            case "select":
                Ui.Run(async () =>
                {
                    var hit = await Hit(c);
                    if (hit.Handle.Length > 0 && selected.Count > 0)
                    {
                        dragMode = "handle";
                        handle = hit.Handle;
                    }
                    else if (hit.Id.Length > 0)
                    {
                        if (Keyboard.Modifiers.HasFlag(ModifierKeys.Shift)) { if (!selected.Remove(hit.Id)) selected.Add(hit.Id); }
                        else if (!selected.Contains(hit.Id)) selected = new List<string> { hit.Id };
                        dragMode = "move";
                    }
                    else
                    {
                        if (!Keyboard.Modifiers.HasFlag(ModifierKeys.Shift)) selected.Clear();
                        dragMode = "marquee";
                    }
                    DrawSelection();
                    RequestRender();
                    BuildStyle();
                });
                break;
            case "eraser":
                dragMode = "erase";
                Ui.Run(() => EraseAt(c));
                break;
            case "text":
                StartText("", c);
                break;
            case "freedraw":
                dragMode = "draw";
                freePoints.Clear();
                freePoints.Add(c);
                temp = new Polyline { StrokeThickness = currentStyle.Num("strokeWidth", 2) * zoom, Stroke = Theme.BrushOf(Colors2.Parse(currentStyle.Str("strokeColor"))), StrokeLineJoin = PenLineJoin.Round };
                overlay.Children.Add(temp);
                break;
            default:
                dragMode = "create";
                temp = tool switch
                {
                    "ellipse" => new Ellipse(),
                    "arrow" or "line" => new Line(),
                    "diamond" => new Polygon(),
                    _ => new Rectangle(),
                };
                temp.Stroke = Theme.BrushOf(Colors2.Parse(currentStyle.Str("strokeColor")));
                temp.StrokeThickness = Math.Max(1, currentStyle.Num("strokeWidth", 2) * zoom);
                temp.StrokeDashArray = new DoubleCollection { 4, 3 };
                overlay.Children.Add(temp);
                break;
        }
    }

    private void OnMove(object sender, MouseEventArgs e)
    {
        if (!overlay.IsMouseCaptured) return;
        var p = e.GetPosition(stage);
        var d = p - lastScreen;
        lastScreen = p;
        switch (dragMode)
        {
            case "pan":
                vx -= d.X / zoom;
                vy -= d.Y / zoom;
                RequestRender();
                DrawSelection();
                break;
            case "move":
            case "handle":
                // 拖动时只移动临时外框，松手再交给核心
                DrawSelection(p - downScreen, dragMode == "handle");
                break;
            case "marquee":
                ShowTempRect(downScreen, p);
                break;
            case "erase":
                Ui.Run(() => EraseAt(ToCanvas(p)));
                break;
            case "draw":
                freePoints.Add(ToCanvas(p));
                if (temp is Polyline pl) pl.Points.Add(p);
                break;
            case "create":
                UpdateTempShape(downScreen, p);
                break;
        }
    }

    private void OnUp(object sender, MouseButtonEventArgs e)
    {
        if (!overlay.IsMouseCaptured) return;
        overlay.ReleaseMouseCapture();
        var p = e.GetPosition(stage);
        var a = ToCanvas(downScreen);
        var b = ToCanvas(p);
        var mode = dragMode;
        dragMode = "";
        if (temp != null)
        {
            overlay.Children.Remove(temp);
            temp = null;
        }
        switch (mode)
        {
            case "move" when (p - downScreen).Length > 2:
                Op("move", Json.O("ids", Json.A(selected), "dx", b.X - a.X, "dy", b.Y - a.Y));
                break;
            case "handle" when (p - downScreen).Length > 2:
                Op(handle == "rotation" ? "rotate" : "resize", Json.O("ids", Json.A(selected), "handle", handle, "x", b.X, "y", b.Y, "dx", b.X - a.X, "dy", b.Y - a.Y));
                break;
            case "marquee":
            {
                var r = new Rect(a, b);
                if (r.Width > 2 || r.Height > 2)
                {
                    selected = Elements.Where(el => r.Contains(BoundsOf(el))).Select(el => el.Str("id")).ToList();
                    RequestRender();
                    BuildStyle();
                }
                DrawSelection();
                break;
            }
            case "draw" when freePoints.Count > 1:
            {
                var x0 = freePoints[0].X;
                var y0 = freePoints[0].Y;
                Op("create", Json.O("type", "freedraw", "x", x0, "y", y0, "points", new JArr(freePoints.Select(fp => (object?)Json.A(fp.X - x0, fp.Y - y0))), "style", currentStyle));
                break;
            }
            case "create" when (p - downScreen).Length > 4:
            {
                var type = tool;
                if (type is "arrow" or "line")
                    Op("create", Json.O("type", type, "x", a.X, "y", a.Y, "points", Json.A(Json.A(0, 0), Json.A(b.X - a.X, b.Y - a.Y)), "style", currentStyle));
                else
                    Op("create", Json.O("type", type, "x", Math.Min(a.X, b.X), "y", Math.Min(a.Y, b.Y), "width", Math.Abs(b.X - a.X), "height", Math.Abs(b.Y - a.Y), "style", currentStyle));
                SetTool("select");
                break;
            }
            default:
                DrawSelection();
                break;
        }
    }

    private void ShowTempRect(Point a, Point b)
    {
        if (temp == null)
        {
            temp = new Rectangle { StrokeThickness = 1, StrokeDashArray = new DoubleCollection { 3, 2 } };
            temp.SetResourceReference(Shape.StrokeProperty, TK.Accent);
            temp.SetResourceReference(Shape.FillProperty, TK.AccentSoft);
            overlay.Children.Add(temp);
        }
        var r = new Rect(a, b);
        Canvas.SetLeft(temp, r.X);
        Canvas.SetTop(temp, r.Y);
        temp.Width = r.Width;
        temp.Height = r.Height;
    }

    private void UpdateTempShape(Point a, Point b)
    {
        if (temp is Line l)
        {
            l.X1 = a.X;
            l.Y1 = a.Y;
            l.X2 = b.X;
            l.Y2 = b.Y;
            return;
        }
        var r = new Rect(a, b);
        if (temp is Polygon pg)
        {
            pg.Points = new PointCollection { new(r.X + r.Width / 2, r.Y), new(r.Right, r.Y + r.Height / 2), new(r.X + r.Width / 2, r.Bottom), new(r.X, r.Y + r.Height / 2) };
            return;
        }
        if (temp == null) return;
        Canvas.SetLeft(temp, r.X);
        Canvas.SetTop(temp, r.Y);
        temp.Width = r.Width;
        temp.Height = r.Height;
    }

    private readonly List<UIElement> selectionMarks = new();

    /// <summary>选中框与把手（拖动时按偏移即时跟手）</summary>
    private void DrawSelection(Vector? offset = null, bool resizing = false)
    {
        foreach (var m in selectionMarks) overlay.Children.Remove(m);
        selectionMarks.Clear();
        if (selected.Count == 0) return;
        Rect? r = null;
        foreach (var el in Elements.Where(x => selected.Contains(x.Str("id"))))
        {
            var b = BoundsOf(el);
            r = r == null ? b : Rect.Union(r.Value, b);
        }
        if (r == null) return;
        var tl = ToScreen(r.Value.TopLeft);
        var br = ToScreen(r.Value.BottomRight);
        if (offset is { } off)
        {
            if (resizing) br += off;
            else
            {
                tl += off;
                br += off;
            }
        }
        var box = new Rectangle { StrokeThickness = 1, IsHitTestVisible = false };
        box.SetResourceReference(Shape.StrokeProperty, TK.Accent);
        Canvas.SetLeft(box, tl.X - 4);
        Canvas.SetTop(box, tl.Y - 4);
        box.Width = Math.Max(1, br.X - tl.X + 8);
        box.Height = Math.Max(1, br.Y - tl.Y + 8);
        overlay.Children.Add(box);
        selectionMarks.Add(box);
        foreach (var hp in new[] { new Point(tl.X - 4, tl.Y - 4), new Point(br.X + 4, tl.Y - 4), new Point(tl.X - 4, br.Y + 4), new Point(br.X + 4, br.Y + 4) })
        {
            var h = new Rectangle { Width = 8, Height = 8, StrokeThickness = 1, IsHitTestVisible = false };
            h.SetResourceReference(Shape.StrokeProperty, TK.Accent);
            h.SetResourceReference(Shape.FillProperty, TK.Bg);
            Canvas.SetLeft(h, hp.X - 4);
            Canvas.SetTop(h, hp.Y - 4);
            overlay.Children.Add(h);
            selectionMarks.Add(h);
        }
    }

    // ================= 键盘 =================

    private void OnKey(object sender, KeyEventArgs e)
    {
        if (Keyboard.FocusedElement is TextBox) return;
        var ctrl = Keyboard.Modifiers.HasFlag(ModifierKeys.Control);
        var shift = Keyboard.Modifiers.HasFlag(ModifierKeys.Shift);
        if (e.Key == Key.Space) { spaceDown = true; overlay.Cursor = Cursors.Hand; e.Handled = true; return; }
        if (e.Key == Key.Escape)
        {
            if (selected.Count > 0) { selected.Clear(); DrawSelection(); RequestRender(); }
            else Close();
            e.Handled = true;
            return;
        }
        if (ctrl && e.Key == Key.Z) { if (shift) Redo(); else Undo(); e.Handled = true; return; }
        if (ctrl && e.Key == Key.Y) { Redo(); e.Handled = true; return; }
        if (ctrl && e.Key == Key.A) { selected = Elements.Select(x => x.Str("id")).ToList(); DrawSelection(); RequestRender(); e.Handled = true; return; }
        if (readOnly) return;
        if (ctrl && e.Key == Key.D && selected.Count > 0) { Op("duplicate", Json.O("ids", Json.A(selected))); e.Handled = true; return; }
        if (ctrl && e.Key == Key.G) { Op(shift ? "ungroup" : "group", Json.O("ids", Json.A(selected))); e.Handled = true; return; }
        if (ctrl && shift && e.Key == Key.OemCloseBrackets) { Op("layer", Json.O("ids", Json.A(selected), "to", "front")); e.Handled = true; return; }
        if (ctrl && shift && e.Key == Key.OemOpenBrackets) { Op("layer", Json.O("ids", Json.A(selected), "to", "back")); e.Handled = true; return; }
        if (e.Key is Key.Delete or Key.Back && selected.Count > 0) { Op("delete", Json.O("ids", Json.A(selected))); selected.Clear(); e.Handled = true; return; }
        if (ctrl || Keyboard.Modifiers.HasFlag(ModifierKeys.Alt)) return;
        var t = e.Key switch { Key.V => "select", Key.H => "hand", Key.R => "rectangle", Key.D => "diamond", Key.O => "ellipse", Key.A => "arrow", Key.L => "line", Key.P => "freedraw", Key.T => "text", Key.I => "image", Key.E => "eraser", _ => null };
        if (t != null)
        {
            SetTool(t);
            e.Handled = true;
        }
    }

    private void OnKeyUp(object sender, KeyEventArgs e)
    {
        if (e.Key != Key.Space) return;
        spaceDown = false;
        SetTool(tool);
    }

    // ================= 文字、图片、橡皮 =================

    private void StartText(string id, Point canvasPt)
    {
        if (readOnly) return;
        var el = id.Length > 0 ? Elements.FirstOrDefault(x => x.Str("id") == id) : null;
        var at = el != null ? ToScreen(BoundsOf(el).TopLeft) : ToScreen(canvasPt);
        var box = new TextBox { Text = el?.Str("text") ?? "", MinWidth = 120, FontSize = Math.Max(10, (el?.Num("fontSize", 20) ?? currentStyle.Num("fontSize", 20)) * zoom), AcceptsReturn = true, BorderThickness = new Thickness(1), Background = Brushes.Transparent };
        box.SetResourceReference(Control.BorderBrushProperty, TK.Accent);
        Canvas.SetLeft(box, at.X);
        Canvas.SetTop(box, at.Y);
        overlay.Children.Add(box);
        box.Focus();
        box.SelectAll();
        var done = false;
        void Finish(bool commit)
        {
            if (done) return;
            done = true;
            overlay.Children.Remove(box);
            if (!commit) return;
            if (el != null && box.Text != el.Str("text")) Op("set_text", Json.O("id", id, "text", box.Text));
            else if (el == null && box.Text.Trim().Length > 0) Op("create", Json.O("type", "text", "x", canvasPt.X, "y", canvasPt.Y, "text", box.Text, "style", currentStyle));
            overlay.Focus();
        }
        box.PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Escape) { e.Handled = true; Finish(false); }
            else if (e.Key == Key.Enter && Keyboard.Modifiers.HasFlag(ModifierKeys.Control)) { e.Handled = true; Finish(true); }
        };
        box.LostKeyboardFocus += (_, _) => Finish(true);
        SetTool("select");
    }

    private async Task InsertImage()
    {
        var f = await AtomViews.PickAndUpload(new BlockContext { Ws = ws, PageId = pageId }, L.T("win.file.images") + "|*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp");
        if (f == null) return;
        var c = ToCanvas(Center());
        Op("create", Json.O("type", "image", "fileId", f.Str("id"), "src", "lemon://file/" + f.Str("id"), "x", c.X - 160, "y", c.Y - 120, "width", 320, "height", 240));
    }

    private readonly HashSet<string> erasing = new();

    private async Task EraseAt(Point c)
    {
        var hit = await Hit(c);
        if (hit.Id.Length == 0 || !erasing.Add(hit.Id)) return;
        Op("delete", Json.O("ids", Json.A(hit.Id)));
    }

    // ================= 核心调用 =================

    private async Task<(string Id, string Handle)> Hit(Point c)
    {
        try
        {
            var r = await Core.Obj("whiteboard.hit", Json.O("data", data, "x", c.X, "y", c.Y, "tolerance", 6 / zoom, "selected", Json.A(selected)));
            return (r.Str("id"), r.Str("handle"));
        }
        catch (CoreError e) when (e.Code == "not_implemented")
        {
            // 核心还不能命中测试：按元素外框找（最上面的优先）
            var hit = Elements.Reverse().FirstOrDefault(x => { var b = BoundsOf(x); b.Inflate(6 / zoom, 6 / zoom); return b.Contains(c); });
            return (hit?.Str("id") ?? "", "");
        }
        catch { return ("", ""); }
    }

    /// <summary>whiteboard.edit（§12.7）：成功后进窗口内撤销栈、重画、排队保存</summary>
    private void Op(string op, JObj args)
    {
        if (readOnly) return;
        Ui.Run(async () =>
        {
            try
            {
                var r = await Core.Obj("whiteboard.edit", Json.O("data", data, "op", op, "args", args));
                if (r.Obj("data") is not { } nd) return;
                undo.Add(data);
                if (undo.Count > 100) undo.RemoveAt(0);
                redo.Clear();
                data = nd;
                if (op == "create" && r.ArrOrEmpty("changed").Strs() is { Count: > 0 } ch) selected = ch;
                if (op == "delete") selected.RemoveAll(id => !Elements.Any(x => x.Str("id") == id));
                erasing.Clear();
                Changed();
            }
            catch (CoreError e) when (e.Code == "not_implemented") { PageEditor.NotifyMissing("whiteboard.edit"); }
            catch (Exception e) { Toast.Error(e); }
        });
    }

    private void Changed()
    {
        dirty = true;
        RequestRender();
        DrawSelection();
        BuildStyle();
        saveTimer?.Cancel();
        saveTimer = DispatcherTimerLite.After(2000, Save);
    }

    private void Undo()
    {
        if (undo.Count == 0) return;
        redo.Add(data);
        data = undo[undo.Count - 1];
        undo.RemoveAt(undo.Count - 1);
        Changed();
    }

    private void Redo()
    {
        if (redo.Count == 0) return;
        undo.Add(data);
        data = redo[redo.Count - 1];
        redo.RemoveAt(redo.Count - 1);
        Changed();
    }

    private void Save()
    {
        saveTimer?.Cancel();
        if (!dirty) return;
        dirty = false;
        node = MathBlockView.Set(node, "data", data);
        try { onSave(node); }
        catch (Exception e) { Log.Error("保存白板出错：" + e); }
    }

    private void OnClosed(object? sender, EventArgs e)
    {
        Save();
        Theme.Changed.Unwatch(this);
        renderCts?.Cancel();
        renderTimer?.Cancel();
        overlay.MouseLeftButtonDown -= OnDown;
        overlay.MouseMove -= OnMove;
        overlay.MouseLeftButtonUp -= OnUp;
        overlay.MouseWheel -= OnWheel;
        overlay.MouseDown -= OnMiddleDown;
        PreviewKeyDown -= OnKey;
        KeyUp -= OnKeyUp;
        scene.Dispose();
        undo.Clear();
        redo.Clear();
        counted.Dispose();
        openWindow = null;
        Owner?.Activate();
    }
}
