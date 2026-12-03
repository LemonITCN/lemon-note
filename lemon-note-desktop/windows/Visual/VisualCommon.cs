using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 重内容块的工厂（§12.3、§14.4「重内容」）：公式、Mermaid、Graphviz、图表、思维导图、白板。
/// 其他块类型返回 null（由编辑器自己处理）。
/// </summary>
internal static class VisualBlocks
{
    public static IAtomBlockView? Create(string type, JObj node, BlockContext ctx) => type switch
    {
        "mathBlock" => new MathBlockView(node, ctx),
        "mermaid" => new DiagramBlockView(node, ctx, mermaid: true),
        "graphviz" => new DiagramBlockView(node, ctx, mermaid: false),
        "chart" => new ChartBlockView(node, ctx),
        "mindmap" => new MindmapBlockView(node, ctx),
        "whiteboard" => new WhiteboardBlockView(node, ctx),
        _ => null,
    };
}

/// <summary>渲染请求的结果：Scene、错误（{line, message}）或渲染引擎不可用（核心还没实现该方法）</summary>
internal sealed class RenderResult
{
    public JObj? Scene;
    public JObj Raw = new();
    public string Error = "";
    public int ErrorLine;
    public bool Unavailable;
}

internal static class Render
{
    /// <summary>
    /// 调 render.*：返回结果统一成 RenderResult。核心返回 {error:{line,message}} 表示源码有误；
    /// 回 not_implemented 时标记不可用（界面显示源码与「渲染引擎不可用」，不报错）。
    /// 结果本身就是 Scene（有 w/h/items），或者包在 scene 字段里（思维导图）。
    /// </summary>
    public static async Task<RenderResult> Call(string method, JObj args, CancellationToken ct = default)
    {
        var r = new RenderResult();
        try
        {
            // 发出那一刻盖上当前主题与强调色（不信任调用方参数里的 theme）
            var o = await Core.Obj(method, Stamp(args), ct);
            r.Raw = o;
            if (o.Obj("error") is { } err)
            {
                r.Error = err.Str("message", L.T("editor.renderError"));
                r.ErrorLine = err.Int("line");
                return r;
            }
            r.Scene = o.Obj("scene") ?? (o.Has("items") || o.Has("w") ? o : null);
        }
        catch (CoreError e) when (e.Code is "not_implemented" or "core_not_ready" || e.Code == "bad_request" && e.Message.Contains("unknown method"))
        {
            r.Unavailable = true;
        }
        catch (CoreError e) when (e.IsCanceled) { throw new OperationCanceledException(); }
        catch (Exception e)
        {
            r.Error = Errors.Text(e);
        }
        return r;
    }

    public static string ThemeName => Theme.ThemeName;

    /// <summary>当前主题与强调色盖章（RenderTheme.Stamp）</summary>
    public static JObj Stamp(JObj args) => RenderTheme.Stamp(args, Theme.ThemeName, Theme.AccentName);
}

/// <summary>
/// 重内容块的公共外壳：标题条（图标 + 名称 + 右侧操作按钮）+ 内容区，圆角浅底；计一个 block_view（§14.8）。
/// 子类实现 Update / SetEditable / OnDispose。
/// </summary>
internal abstract class VisualBlockBase : Border, IAtomBlockView
{
    protected JObj Node;
    protected readonly BlockContext Ctx;
    protected readonly Flex Actions = new() { Horizontal = true, Spacing = 2 };
    protected readonly Border Body = new();
    protected readonly TextBlock Label;
    private readonly CountedResource counted = new("block_view");
    protected bool Disposed;
    protected bool Editable;

    protected VisualBlockBase(JObj node, BlockContext ctx, string icon, string label)
    {
        Node = node;
        Ctx = ctx;
        Editable = ctx.Editable;
        CornerRadius = new CornerRadius(Theme.RadiusM);
        BorderThickness = new Thickness(1);
        SetResourceReference(BorderBrushProperty, TK.Border);
        SetResourceReference(BackgroundProperty, TK.Bg);
        Margin = new Thickness(0, Theme.BlockPadY, 0, Theme.BlockPadY);
        Label = K.Text(label, 12.5, TK.Text2);
        var bar = K.Row(6, K.Icon(icon, 14, TK.Text3), K.Grow(Label), Actions);
        bar.Height = 32;
        bar.Margin = new Thickness(10, 0, 6, 0);
        var head = new Border { Child = bar, BorderThickness = new Thickness(0, 0, 0, 1) };
        head.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        head.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
        head.CornerRadius = new CornerRadius(Theme.RadiusM, Theme.RadiusM, 0, 0);
        var col = new DockPanel { LastChildFill = true };
        DockPanel.SetDock(head, Dock.Top);
        col.Children.Add(head);
        col.Children.Add(Body);
        Child = col;
        Theme.Changed.Watch(this, () => { if (!Disposed) OnTheme(); });
    }

    public FrameworkElement Element => this;

    public abstract void Update(JObj node);

    public virtual void SetEditable(bool editable)
    {
        Editable = editable;
        RebuildActions();
    }

    protected virtual void RebuildActions() { }

    protected virtual void OnTheme() { }

    protected abstract void OnDispose();

    public void Dispose()
    {
        if (Disposed) return;
        Disposed = true;
        Theme.Changed.Unwatch(this);
        try { OnDispose(); }
        catch (Exception e) { Log.Error("释放重内容块出错：" + e.Message); }
        counted.Dispose();
    }

    protected JObj Attrs => Node.ObjOrEmpty("attrs");

    /// <summary>改几个属性后交回整个节点（attrs.id 不变）</summary>
    protected void CommitAttrs(params object?[] kv)
    {
        var n = Node.Clone();
        var a = n.Obj("attrs") ?? new JObj();
        for (var i = 0; i + 1 < kv.Length; i += 2) a[(string)kv[i]!] = kv[i + 1];
        n["attrs"] = a;
        Node = n;
        Ctx.Commit(n);
    }

    protected static Btn ToolButton(string icon, string text, Action click)
    {
        var b = K.ToolButton(text, icon, click);
        b.Height = 24;
        return b;
    }

    /// <summary>渲染引擎不可用 / 出错时的占位：源码 + 说明</summary>
    protected static FrameworkElement Placeholder(string source, string message, bool error)
    {
        var col = K.Col(6,
            K.Row(6, K.Icon(error ? "warning" : "info", 14, error ? TK.Danger : TK.Text3), K.Text(message, 13, error ? TK.Danger : TK.Text3, wrap: true)),
            source.Trim().Length > 0 ? K.Box(K.Text(source.Length > 2000 ? source.Substring(0, 2000) + "…" : source, 12.5, TK.Text2, wrap: true, mono: true), TK.CodeBg, Theme.RadiusS, null, new Thickness(10, 8, 10, 8)) : null);
        col.Margin = new Thickness(12, 10, 12, 12);
        return col;
    }

    protected static FrameworkElement Empty(string text, Action? click)
    {
        var t = K.Text(text, 13.5, TK.Text3);
        var b = new Border { Child = t, Padding = new Thickness(14, 18, 14, 18), Background = Brushes.Transparent, Cursor = click != null ? Cursors.Hand : null };
        if (click != null) b.MouseLeftButtonUp += (_, _) => click();
        return b;
    }
}

/// <summary>多行源码输入框（等宽，Tab 插两个空格，Ctrl+回车提交，Esc 取消）</summary>
internal sealed class SourceBox : TextBox
{
    public event Action? Submit;
    public event Action? Cancel;

    public SourceBox(string text)
    {
        Text = text;
        AcceptsReturn = true;
        AcceptsTab = false;
        TextWrapping = TextWrapping.NoWrap;
        HorizontalScrollBarVisibility = ScrollBarVisibility.Auto;
        VerticalScrollBarVisibility = ScrollBarVisibility.Auto;
        MinHeight = 72;
        MaxHeight = 360;
        FontSize = 13;
        Padding = new Thickness(8, 6, 8, 6);
        VerticalContentAlignment = VerticalAlignment.Top;
        SpellCheck.SetIsEnabled(this, false);
        SetResourceReference(FontFamilyProperty, TK.MonoFont);
        PreviewKeyDown += OnKey;
    }

    private void OnKey(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Tab && Keyboard.Modifiers == ModifierKeys.None)
        {
            var at = SelectionStart;
            SelectedText = "  ";
            SelectionLength = 0;
            CaretIndex = at + 2;
            e.Handled = true;
        }
        else if (e.Key == Key.Enter && (Keyboard.Modifiers & ModifierKeys.Control) != 0)
        {
            e.Handled = true;
            Submit?.Invoke();
        }
        else if (e.Key == Key.Escape)
        {
            e.Handled = true;
            Cancel?.Invoke();
        }
    }

    /// <summary>把光标放到第 line 行（从 1 数；渲染错误定位）</summary>
    public void GoToLine(int line)
    {
        if (line <= 0) return;
        try
        {
            var idx = GetCharacterIndexFromLineIndex(Math.Min(LineCount - 1, line - 1));
            if (idx >= 0) CaretIndex = idx;
        }
        catch { }
    }
}

/// <summary>按顺序只保留最后一次请求的去抖渲染器：输入时 delay 毫秒后渲染，旧的请求结果作废（取消）</summary>
internal sealed class Debouncer : IDisposable
{
    private System.Windows.Threading.DispatcherTimer? timer;
    private readonly int delay;
    private CountedResource? counted;

    public Debouncer(int delay) => this.delay = delay;

    public void Run(Action a)
    {
        timer?.Stop();
        if (counted == null) counted = new CountedResource("timer");
        timer = Ui.After(delay, () =>
        {
            counted?.Dispose();
            counted = null;
            a();
        });
    }

    public void Dispose()
    {
        timer?.Stop();
        timer = null;
        counted?.Dispose();
        counted = null;
    }
}
