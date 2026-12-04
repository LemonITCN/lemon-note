using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 源码类重内容块（公式、Mermaid、Graphviz、图表）的公共做法：上面预览（Scene，宽度放不下等比缩小），点「编辑源码」在下面出源码框，
/// 改动去抖 400 ms 重新渲染预览，Ctrl+回车或「完成」交回节点 JSON；渲染出错按行号显示并把光标放到出错行。
/// 渲染请求可取消，块释放时取消进行中的请求、释放 Scene（§14.8）。
/// </summary>
internal abstract class SourceBlockView : VisualBlockBase
{
    protected readonly SceneView Preview = new() { FitWidth = true };
    private readonly Border previewHost = new();
    private SourceBox? source;
    private readonly Debouncer debounce = new(400);
    private CancellationTokenSource? cts;
    private readonly TextBlock error = K.Error("");
    private string lastKey = "";

    protected SourceBlockView(JObj node, BlockContext ctx, string icon, string label) : base(node, ctx, icon, label)
    {
        Preview.Ws = ctx.Ws;
        Preview.HorizontalAlignment = HorizontalAlignment.Center;
        Preview.ActInvoked += OnAct;
        previewHost.Padding = new Thickness(12);
        previewHost.MinHeight = 48;
        previewHost.Child = Preview;
        previewHost.MouseLeftButtonDown += (_, e) =>
        {
            if (e.ClickCount == 2 && Editable) OpenSource();
        };
        error.Visibility = Visibility.Collapsed;
        error.Margin = new Thickness(12, 0, 12, 8);
        Body.Child = K.Col(0, previewHost, error);
        RebuildActions();
        Ui.Run(() => RenderNow(SourceOf(node)));
    }

    /// <summary>节点里的源码（latex / code / chart JSON）</summary>
    protected abstract string SourceOf(JObj node);
    /// <summary>源码写回节点</summary>
    protected abstract JObj WithSource(JObj node, string source);
    protected abstract string Method { get; }
    protected abstract JObj Args(string source);
    protected virtual void OnAct(JObj act) { }

    protected override void RebuildActions()
    {
        Actions.Children.Clear();
        if (Editable) Actions.Children.Add(ToolButton(source == null ? "edit" : "check", source == null ? L.T("editor.editSource") : L.T("common.done"), () => { if (source == null) OpenSource(); else CloseSource(true); }));
        Actions.Children.Add(K.IconButton("copy", L.T("common.copy"), () => { Clipboard2.SetText(source?.Text ?? SourceOf(Node)); Toast.Success(L.T("common.copied")); }, 14, 24));
        if (Preview.Scene != null) Actions.Children.Add(K.IconButton("download", L.T("win.visual.savePng"), SavePng, 14, 24));
    }

    private void SavePng()
    {
        if (Preview.Scene is not { } s) return;
        var dlg = new Microsoft.Win32.SaveFileDialog { Filter = "PNG|*.png", FileName = Label.Text + ".png" };
        if (dlg.ShowDialog(MainWindow.Instance) != true) return;
        try { SceneView.SavePng(s, dlg.FileName); }
        catch (Exception e) { Toast.Error(e); }
    }

    private void OpenSource()
    {
        if (source != null) return;
        source = new SourceBox(SourceOf(Node)) { Margin = new Thickness(12, 0, 12, 12) };
        source.SetResourceReference(Control.BackgroundProperty, TK.CodeBg);
        source.BorderThickness = new Thickness(0);
        source.TextChanged += OnSourceChanged;
        source.Submit += () => CloseSource(true);
        source.Cancel += () => CloseSource(false);
        source.LostKeyboardFocus += OnSourceLostFocus;
        ((Flex)Body.Child).Children.Add(source);
        RebuildActions();
        source.Focus();
        Keyboard.Focus(source);
    }

    private void OnSourceLostFocus(object sender, KeyboardFocusChangedEventArgs e)
    {
        // 焦点去了浮层（例如右键菜单）不算离开
        if (source == null || e.NewFocus is DependencyObject d && IsAncestorOf(d)) return;
        Commit();
    }

    private void OnSourceChanged(object sender, TextChangedEventArgs e)
    {
        var text = source?.Text ?? "";
        debounce.Run(() => Ui.Run(() => RenderNow(text)));
    }

    private void Commit()
    {
        if (source == null) return;
        var text = source.Text;
        if (text != SourceOf(Node)) Ctx.Commit(Node = WithSource(Node, text));
    }

    private void CloseSource(bool commit)
    {
        if (source == null) return;
        if (commit) Commit();
        source.TextChanged -= OnSourceChanged;
        source.LostKeyboardFocus -= OnSourceLostFocus;
        ((Flex)Body.Child).Children.Remove(source);
        source = null;
        RebuildActions();
        if (!commit) Ui.Run(() => RenderNow(SourceOf(Node)));
    }

    protected async Task RenderNow(string src)
    {
        if (Disposed) return;
        var args = Render.Stamp(Args(src));
        var key = RenderTheme.Key(Method, args, Ctx.Width.ToString(System.Globalization.CultureInfo.InvariantCulture));
        if (key == lastKey && Preview.Scene != null) return;
        lastKey = key;
        cts?.Cancel();
        var my = cts = new CancellationTokenSource();
        if (src.Trim().Length == 0)
        {
            Preview.Scene = null;
            error.Visibility = Visibility.Collapsed;
            previewHost.Child = Empty(EmptyText, Editable ? OpenSource : null);
            return;
        }
        RenderResult r;
        try { r = await Render.Call(Method, args, my.Token); }
        catch (OperationCanceledException) { return; }
        if (Disposed || my.IsCancellationRequested) return;
        if (r.Unavailable)
        {
            Preview.Scene = null;
            previewHost.Child = Placeholder(src, L.T("win.visual.unavailable"), false);
            return;
        }
        if (r.Error.Length > 0)
        {
            error.Text = L.T("editor.renderError") + (r.ErrorLine > 0 ? L.T("win.visual.atLine", "line", r.ErrorLine) : "") + "：" + r.Error;
            error.Visibility = Visibility.Visible;
            if (r.ErrorLine > 0) source?.GoToLine(r.ErrorLine);
            if (Preview.Scene == null) previewHost.Child = Placeholder(src, error.Text, true);
            return;
        }
        error.Visibility = Visibility.Collapsed;
        previewHost.Child = Preview;
        Preview.Scene = r.Scene;
        RebuildActions();
    }

    protected virtual string EmptyText => L.T("win.visual.empty");

    public override void Update(JObj node)
    {
        Node = node;
        if (source != null && source.IsKeyboardFocusWithin) return;
        if (source != null) source.Text = SourceOf(node);
        Ui.Run(() => RenderNow(SourceOf(node)));
    }

    protected override void OnTheme()
    {
        lastKey = "";
        Ui.Run(() => RenderNow(source?.Text ?? SourceOf(Node)));
    }

    protected override void OnDispose()
    {
        cts?.Cancel();
        debounce.Dispose();
        Preview.ActInvoked -= OnAct;
        if (source != null)
        {
            source.TextChanged -= OnSourceChanged;
            source.LostKeyboardFocus -= OnSourceLostFocus;
        }
        Preview.Dispose();
    }
}

/// <summary>公式块（render.math display=true，§12.5）</summary>
internal sealed class MathBlockView : SourceBlockView
{
    public MathBlockView(JObj node, BlockContext ctx) : base(node, ctx, "math", L.T("editor.math")) { }
    protected override string SourceOf(JObj node) => node.Obj("attrs")?.Str("latex") ?? "";
    protected override JObj WithSource(JObj node, string s) => Set(node, "latex", s);
    protected override string Method => "render.math";
    protected override JObj Args(string s) => Json.O("latex", s, "display", true, "size", 20, "color", Colors2Hex(Theme.Text), "theme", Theme.ThemeName);
    protected override string EmptyText => L.T("win.visual.emptyMath");

    internal static JObj Set(JObj node, string key, object? value)
    {
        var n = node.Clone();
        var a = n.Obj("attrs") ?? new JObj();
        a[key] = value;
        n["attrs"] = a;
        return n;
    }

    internal static string Colors2Hex(Color c) => $"#{c.R:x2}{c.G:x2}{c.B:x2}";
}

/// <summary>Mermaid / Graphviz 块（render.mermaid / render.graphviz，Graphviz 可选布局引擎）</summary>
internal sealed class DiagramBlockView : SourceBlockView
{
    // 基类构造里就会第一次渲染，那时子类字段还没赋值：类型一律按节点本身判断（原来用构造参数存的字段，首次渲染时为 false，Mermaid 被当成 Graphviz 去渲染）
    private bool mermaid => Node.Str("type") != "graphviz";

    public DiagramBlockView(JObj node, BlockContext ctx, bool mermaid) : base(node, ctx, mermaid ? "flowchart" : "graph", L.T(mermaid ? "editor.mermaid" : "editor.graphviz"))
    {
        RebuildActions();
    }

    protected override string SourceOf(JObj node) => node.Obj("attrs")?.Str("code") ?? "";
    protected override JObj WithSource(JObj node, string s) => MathBlockView.Set(node, "code", s);
    protected override string Method => mermaid ? "render.mermaid" : "render.graphviz";

    protected override JObj Args(string s) => mermaid
        ? Json.O("code", s, "theme", Theme.ThemeName, "width", Ctx.Width - 24, "state", state)
        : Json.O("code", s, "engine", Attrs.Str("engine", "dot"), "theme", Theme.ThemeName, "state", state);

    private JArr? stateArr;
    private JArr state => stateArr ??= new JArr();

    /// <summary>可点的动作（折叠节点、图例开关）：原样带回下一次渲染请求的 state（同 Lemi §8.4）</summary>
    protected override void OnAct(JObj act)
    {
        state.Add(act);
        Ui.Run(() => RenderNow(SourceOf(Node)));
    }

    protected override void RebuildActions()
    {
        base.RebuildActions();
        if (!mermaid && Editable)
        {
            Btn? eng = null;
            eng = ToolButton("graph", Attrs.Str("engine", "dot"), () => K.ShowMenuBelow(eng!, new[] { "dot", "neato", "circo", "twopi", "fdp" }.Select(e => (MenuSpec?)new MenuSpec(e, () =>
            {
                Ctx.Commit(Node = MathBlockView.Set(Node, "engine", e));
                Ui.Run(() => RenderNow(SourceOf(Node)));
                RebuildActions();
            }, Checked: Attrs.Str("engine", "dot") == e))));
            Actions.Children.Insert(0, eng);
        }
    }
}

/// <summary>图表块（render.chart，data 为 spec §8.4 的结构；数据源是数据库时核心先经引擎取数，所以带 ws）</summary>
internal sealed class ChartBlockView : SourceBlockView
{
    public ChartBlockView(JObj node, BlockContext ctx) : base(node, ctx, "chart", L.T("editor.chart")) { }

    protected override string SourceOf(JObj node)
    {
        var d = node.Obj("attrs")?["data"];
        return d switch
        {
            null => "",
            string s => s,
            _ => Json.Pretty(d),
        };
    }

    protected override JObj WithSource(JObj node, string s)
    {
        object? data = s;
        if (Json.TryParse(s, out var parsed) && parsed is JObj) data = parsed;
        return MathBlockView.Set(node, "data", data);
    }

    protected override string Method => "render.chart";

    protected override JObj Args(string s)
    {
        object? data = Json.TryParse(s, out var parsed) ? parsed : s;
        return Json.O("data", data, "ws", Ctx.Ws, "theme", Theme.ThemeName, "width", Math.Max(320, Ctx.Width - 24), "height", 320, "state", state);
    }

    private readonly JArr state = new();

    protected override void OnAct(JObj act)
    {
        state.Add(act);
        Ui.Run(() => RenderNow(SourceOf(Node)));
    }

    protected override string EmptyText => L.T("win.visual.emptyChart");
}

/// <summary>
/// 行内公式（render.math display=false）：放进 InlineUIContainer。结果按「latex + 字号 + 颜色 + 主题」缓存（LRU 200 条），
/// 核心不可用或出错时显示原文（出错红色）。
/// </summary>
internal static class InlineMath
{
    private static readonly LinkedList<(string Key, JObj Scene)> Cache = new();
    private const int Limit = 200;

    public static FrameworkElement Create(string latex, double fontSize, Brush color)
    {
        var c = color is SolidColorBrush sb ? sb.Color : Theme.Text;
        var hex = MathBlockView.Colors2Hex(c);
        var mathArgs = Render.Stamp(Json.O("latex", latex, "display", false, "size", fontSize, "color", hex));
        var key = RenderTheme.Key("render.math", mathArgs);
        var view = new SceneView { Interactive = false, VerticalAlignment = VerticalAlignment.Center };
        var host = new Border { Child = view, Padding = new Thickness(1, 0, 1, 0) };
        var hit = Cache.FirstOrDefault(x => x.Key == key);
        if (hit.Scene != null)
        {
            view.Scene = hit.Scene;
            return host;
        }
        var fallback = K.Text(latex, fontSize * 0.95, TK.Text2, mono: true);
        host.Child = fallback;
        var weak = new WeakReference<Border>(host);
        Ui.Run(async () =>
        {
            var r = await Render.Call("render.math", mathArgs);
            if (!weak.TryGetTarget(out var h)) return;
            if (r.Scene != null)
            {
                Cache.AddFirst((key, r.Scene));
                while (Cache.Count > Limit) Cache.RemoveLast();
                view.Scene = r.Scene;
                h.Child = view;
            }
            else if (r.Error.Length > 0)
            {
                fallback.SetResourceReference(TextBlock.ForegroundProperty, TK.Danger);
                K.Tip(fallback, r.Error);
            }
        });
        // 视图离开可视树时释放 Scene（§14.8）
        host.Unloaded += (_, _) => view.Dispose();
        return host;
    }
}
