using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shapes;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 思维导图块（§12.8）：布局与渲染在核心（render.mindmap 返回 Scene + 节点框），界面负责命中、原生文本框改字、键盘操作
/// （Tab 子节点、回车同级、Delete 删除、方向键移动选中、空格 / F2 编辑、拖动改父节点），每个改动经 mindmap.edit 得到新数据后交回节点 JSON。
/// 四种布局：逻辑结构图、思维导图（左右分布）、组织结构图、目录树。
/// </summary>
internal sealed class MindmapBlockView : VisualBlockBase
{
    private readonly SceneView view = new() { Interactive = false };
    private readonly Canvas canvas = new() { Background = Brushes.Transparent, Focusable = true, FocusVisualStyle = null };
    private readonly Rectangle selBox = new() { StrokeThickness = 2, RadiusX = 5, RadiusY = 5, Visibility = Visibility.Collapsed, IsHitTestVisible = false };
    private readonly Rectangle dropBox = new() { StrokeThickness = 2, RadiusX = 5, RadiusY = 5, Visibility = Visibility.Collapsed, IsHitTestVisible = false, StrokeDashArray = new DoubleCollection { 3, 2 } };
    private List<(string Id, Rect Box, Rect Text)> nodes = new();
    private string selected = "";
    private TextBox? editor;
    private string editingId = "";
    private CancellationTokenSource? cts;
    private Point press;
    private string pressId = "";
    private bool dragging;

    public MindmapBlockView(JObj node, BlockContext ctx) : base(node, ctx, "mindmap", L.T("editor.mindmap"))
    {
        selBox.SetResourceReference(Shape.StrokeProperty, TK.Accent);
        dropBox.SetResourceReference(Shape.StrokeProperty, TK.Accent);
        canvas.Children.Add(view);
        canvas.Children.Add(selBox);
        canvas.Children.Add(dropBox);
        var sv = new ScrollViewer { Content = canvas, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, MaxHeight = 560, Padding = new Thickness(8), Focusable = false };
        Body.Child = sv;
        canvas.MouseLeftButtonDown += OnDown;
        canvas.MouseMove += OnMove;
        canvas.MouseLeftButtonUp += OnUp;
        canvas.KeyDown += OnKey;
        RebuildActions();
        Ui.Run(Render);
    }

    private JObj Data
    {
        get
        {
            var d = Attrs.Obj("data");
            if (d != null && d.Obj("root") != null) return d;
            return Json.O("root", Json.O("id", PageEditor.NewId(), "text", L.T("win.visual.centralTopic"), "children", new JArr()), "layout", "logical", "theme", "default");
        }
    }

    private string Layout => Data.Str("layout", "logical") switch { "mindMap" or "mind" => "mind", "organizationStructure" or "org" => "org", "catalogOrganization" or "tree" => "tree", _ => "logical" };

    protected override void RebuildActions()
    {
        Actions.Children.Clear();
        Btn? lay = null;
        lay = ToolButton("mindmap", L.T("win.visual.layout." + Layout), () => K.ShowMenuBelow(lay!, new[] { "logical", "mind", "org", "tree" }.Select(l => (MenuSpec?)new MenuSpec(L.T("win.visual.layout." + l), () =>
        {
            if (!Editable) return;
            var d = Data.Clone();
            d["layout"] = l;
            Commit(d);
        }, Checked: Layout == l))));
        lay.IsEnabled = Editable;
        Actions.Children.Add(lay);
        if (Editable) Actions.Children.Add(K.IconButton("info", L.T("win.visual.mindmapKeys"), () => { }, 14, 24));
    }

    private void Commit(JObj data)
    {
        Node = MathBlockView.Set(Node, "data", data);
        Ctx.Commit(Node);
        Ui.Run(Render);
    }

    private async Task Render()
    {
        if (Disposed) return;
        cts?.Cancel();
        var my = cts = new CancellationTokenSource();
        var collapsed = new JArr();
        RenderResult r;
        try { r = await LemonNote.Render.Call("render.mindmap", Json.O("data", Data, "layout", Layout, "theme", Theme.ThemeName, "selected", selected, "collapsed", collapsed), my.Token); }
        catch (OperationCanceledException) { return; }
        if (Disposed || my.IsCancellationRequested) return;
        if (r.Unavailable || r.Scene == null)
        {
            Body.Child = Placeholder(Outline(Data.ObjOrEmpty("root"), 0), r.Unavailable ? L.T("win.visual.unavailable") : r.Error, !r.Unavailable);
            return;
        }
        view.Scene = r.Scene;
        canvas.Width = r.Scene.Num("w");
        canvas.Height = r.Scene.Num("h");
        nodes = r.Raw.ArrOrEmpty("nodes").Objs().Select(n =>
        {
            var box = new Rect(n.Num("x"), n.Num("y"), n.Num("w"), n.Num("h"));
            var tr = n.Arr("editable_text_rect") is { Count: >= 4 } t ? new Rect(Json.AsNumber(t[0]), Json.AsNumber(t[1]), Json.AsNumber(t[2]), Json.AsNumber(t[3])) : box;
            return (n.Str("id"), box, tr);
        }).ToList();
        ShowSelection();
    }

    /// <summary>核心不可用时用缩进列表显示内容（同增强 Markdown 的写法）</summary>
    private static string Outline(JObj n, int depth)
    {
        var s = new string(' ', depth * 2) + "- " + n.Str("text") + "\n";
        foreach (var c in n.ArrOrEmpty("children").Objs()) s += Outline(c, depth + 1);
        return s;
    }

    private void ShowSelection()
    {
        var hit = nodes.FirstOrDefault(n => n.Id == selected);
        if (hit.Id == null)
        {
            selBox.Visibility = Visibility.Collapsed;
            return;
        }
        Canvas.SetLeft(selBox, hit.Box.X - 3);
        Canvas.SetTop(selBox, hit.Box.Y - 3);
        selBox.Width = hit.Box.Width + 6;
        selBox.Height = hit.Box.Height + 6;
        selBox.Visibility = Visibility.Visible;
    }

    private string NodeAt(Point p) => nodes.LastOrDefault(n => n.Box.Contains(p)).Id ?? "";

    private void OnDown(object sender, MouseButtonEventArgs e)
    {
        canvas.Focus();
        Keyboard.Focus(canvas);
        var p = e.GetPosition(canvas);
        var id = NodeAt(p);
        if (e.ClickCount == 2 && id.Length > 0 && Editable)
        {
            StartEdit(id);
            e.Handled = true;
            return;
        }
        selected = id;
        ShowSelection();
        press = p;
        pressId = id;
        dragging = false;
        if (id.Length > 0) canvas.CaptureMouse();
        e.Handled = true;
    }

    private void OnMove(object sender, MouseEventArgs e)
    {
        if (pressId.Length == 0 || e.LeftButton != MouseButtonState.Pressed || !Editable) return;
        var p = e.GetPosition(canvas);
        if (!dragging && (p - press).Length < 6) return;
        dragging = true;
        var target = NodeAt(p);
        if (target.Length > 0 && target != pressId)
        {
            var b = nodes.First(n => n.Id == target).Box;
            Canvas.SetLeft(dropBox, b.X - 4);
            Canvas.SetTop(dropBox, b.Y - 4);
            dropBox.Width = b.Width + 8;
            dropBox.Height = b.Height + 8;
            dropBox.Visibility = Visibility.Visible;
        }
        else dropBox.Visibility = Visibility.Collapsed;
    }

    private void OnUp(object sender, MouseButtonEventArgs e)
    {
        canvas.ReleaseMouseCapture();
        dropBox.Visibility = Visibility.Collapsed;
        if (dragging)
        {
            var target = NodeAt(e.GetPosition(canvas));
            if (target.Length > 0 && target != pressId) Edit("move", Json.O("id", pressId, "parent", target));
        }
        dragging = false;
        pressId = "";
    }

    private void OnKey(object sender, KeyEventArgs e)
    {
        if (editor != null || selected.Length == 0) return;
        var handled = true;
        switch (e.Key)
        {
            case Key.Tab when Editable: Edit("add_child", Json.O("id", selected, "text", L.T("win.visual.subTopic")), select: "new"); break;
            case Key.Enter when Editable: Edit("add_sibling", Json.O("id", selected, "text", L.T("win.visual.subTopic")), select: "new"); break;
            case Key.Delete or Key.Back when Editable: Edit("delete", Json.O("id", selected)); break;
            case Key.Space or Key.F2 when Editable: StartEdit(selected); break;
            case Key.Left: MoveSel(-1, 0); break;
            case Key.Right: MoveSel(1, 0); break;
            case Key.Up: MoveSel(0, -1); break;
            case Key.Down: MoveSel(0, 1); break;
            case Key.Escape:
                selected = "";
                ShowSelection();
                break;
            default: handled = false; break;
        }
        e.Handled = handled;
    }

    /// <summary>方向键：按几何位置找该方向上最近的节点</summary>
    private void MoveSel(int dx, int dy)
    {
        var cur = nodes.FirstOrDefault(n => n.Id == selected);
        if (cur.Id == null) return;
        var c = new Point(cur.Box.X + cur.Box.Width / 2, cur.Box.Y + cur.Box.Height / 2);
        var best = nodes.Where(n => n.Id != selected).Select(n =>
        {
            var p = new Point(n.Box.X + n.Box.Width / 2, n.Box.Y + n.Box.Height / 2);
            var v = p - c;
            var along = v.X * dx + v.Y * dy;
            var across = Math.Abs(v.X * dy) + Math.Abs(v.Y * dx);
            return (n.Id, along, score: along + across * 2);
        }).Where(x => x.along > 1).OrderBy(x => x.score).FirstOrDefault();
        if (best.Id == null) return;
        selected = best.Id;
        ShowSelection();
        canvas.BringIntoView(nodes.First(n => n.Id == selected).Box);
    }

    private void StartEdit(string id)
    {
        var n = nodes.FirstOrDefault(x => x.Id == id);
        if (n.Id == null) return;
        selected = id;
        editingId = id;
        var text = FindNode(Data.ObjOrEmpty("root"), id)?.Str("text") ?? "";
        editor = new TextBox { Text = text, MinWidth = Math.Max(60, n.Text.Width), FontSize = 14, Padding = new Thickness(2), AcceptsReturn = false };
        Canvas.SetLeft(editor, n.Text.X);
        Canvas.SetTop(editor, n.Text.Y - 2);
        canvas.Children.Add(editor);
        editor.SelectAll();
        editor.Focus();
        editor.PreviewKeyDown += OnEditorKey;
        editor.LostKeyboardFocus += OnEditorLost;
    }

    private void OnEditorKey(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter) { e.Handled = true; FinishEdit(true); }
        else if (e.Key == Key.Escape) { e.Handled = true; FinishEdit(false); }
    }

    private void OnEditorLost(object sender, KeyboardFocusChangedEventArgs e) => FinishEdit(true);

    private void FinishEdit(bool commit)
    {
        if (editor == null) return;
        var ed = editor;
        editor = null;
        ed.PreviewKeyDown -= OnEditorKey;
        ed.LostKeyboardFocus -= OnEditorLost;
        canvas.Children.Remove(ed);
        if (commit && ed.Text != (FindNode(Data.ObjOrEmpty("root"), editingId)?.Str("text") ?? "")) Edit("set_text", Json.O("id", editingId, "text", ed.Text));
        canvas.Focus();
    }

    private static JObj? FindNode(JObj n, string id)
    {
        if (n.Str("id") == id) return n;
        foreach (var c in n.ArrOrEmpty("children").Objs()) if (FindNode(c, id) is { } f) return f;
        return null;
    }

    private void Edit(string op, JObj args, string select = "")
    {
        Ui.Run(async () =>
        {
            try
            {
                var before = AllIds(Data.ObjOrEmpty("root"));
                var r = await Core.Obj("mindmap.edit", Json.O("data", Data, "op", op, "args", args));
                if (r.Obj("data") is not { } d) return;
                if (select == "new") selected = AllIds(d.ObjOrEmpty("root")).Except(before).FirstOrDefault() ?? selected;
                Commit(d);
                if (select == "new" && selected.Length > 0) Ui.After(120, () => StartEdit(selected));
            }
            catch (CoreError e) when (e.Code == "not_implemented") { PageEditor.NotifyMissing("mindmap.edit"); }
            catch (Exception e) { Toast.Error(e); }
        });
    }

    private static HashSet<string> AllIds(JObj n)
    {
        var s = new HashSet<string> { n.Str("id") };
        foreach (var c in n.ArrOrEmpty("children").Objs()) s.UnionWith(AllIds(c));
        return s;
    }

    public override void Update(JObj node)
    {
        Node = node;
        if (editor == null) Ui.Run(Render);
    }

    public override void SetEditable(bool editable)
    {
        base.SetEditable(editable);
        if (!editable) FinishEdit(false);
    }

    protected override void OnTheme() => Ui.Run(Render);

    protected override void OnDispose()
    {
        cts?.Cancel();
        FinishEdit(false);
        canvas.MouseLeftButtonDown -= OnDown;
        canvas.MouseMove -= OnMove;
        canvas.MouseLeftButtonUp -= OnUp;
        canvas.KeyDown -= OnKey;
        view.Dispose();
    }
}
