using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Media;

namespace LemonNote;

/// <summary>
/// 虚拟化的纵向块列表（§14.5）：只为可见区域（上下各多一屏）创建块视图，滚出去的释放；块高度先估算、测量后按块 id 缓存。
/// 页面头部（封面、图标、标题、属性）作为列表最上面的一项一起滚动；列表下方留出一段空白（点击在末尾加段落）。
/// 实现 IScrollInfo，放在 CanContentScroll=true 的 ScrollViewer 里；文本视图里移动光标时 BringIntoView 经 MakeVisible 滚到可见。
/// 某个块测量后高度变了而它在视口上方时，按第一个可见块锚定滚动位置，避免内容跳动。
/// </summary>
internal sealed class BlockListPanel : Panel, IScrollInfo
{
    public interface ISource
    {
        int Count { get; }
        string IdAt(int index);
        double Estimate(int index, double width);
        FrameworkElement Realize(int index);
        void Release(string id, FrameworkElement view);
    }

    private ISource? source;
    private readonly HeightIndex heights = new();
    private readonly Dictionary<string, double> measured = new(StringComparer.Ordinal);
    private readonly Dictionary<string, FrameworkElement> realized = new(StringComparer.Ordinal);
    private FrameworkElement? header;
    private double headerH;
    private double offset;
    private Size viewport;
    private double lastWidth;
    /// <summary>内容的左边与宽度（居中 708 或全宽，§14.3）</summary>
    public double ContentLeft, ContentWidth = Theme.ContentWidth;
    /// <summary>块左侧给拖动把手留的位置</summary>
    public const double Gutter = 48;
    public double BottomSpace = 200;
    public bool FullWidth;

    public BlockListPanel()
    {
        ClipToBounds = true;
        Background = Brushes.Transparent;
    }

    public FrameworkElement? Header
    {
        get => header;
        set
        {
            if (header != null) InternalChildren.Remove(header);
            header = value;
            if (header != null) InternalChildren.Insert(0, header);
            InvalidateMeasure();
        }
    }

    public IEnumerable<FrameworkElement> Realized => realized.Values;
    public FrameworkElement? ViewOf(string id) => realized.TryGetValue(id, out var v) ? v : null;

    /// <summary>块列表结构变了（载入、增删、移动）：重建高度索引，已测过的块用缓存高度</summary>
    public void Reset(ISource src)
    {
        source = src;
        var list = new List<double>(src.Count);
        var alive = new HashSet<string>(StringComparer.Ordinal);
        for (var i = 0; i < src.Count; i++)
        {
            var id = src.IdAt(i);
            alive.Add(id);
            list.Add(measured.TryGetValue(id, out var h) ? h : src.Estimate(i, ContentWidth));
        }
        heights.Reset(list);
        foreach (var id in realized.Keys.Where(k => !alive.Contains(k)).ToList()) DropView(id);
        foreach (var id in measured.Keys.Where(k => !alive.Contains(k)).ToList()) measured.Remove(id);
        InvalidateMeasure();
    }

    /// <summary>某个块的内容整个换了（视图重建）：释放旧视图，下一次测量重新创建</summary>
    public void Invalidate(string id)
    {
        if (realized.ContainsKey(id)) DropView(id);
        InvalidateMeasure();
    }

    public void ReleaseAll()
    {
        foreach (var id in realized.Keys.ToList()) DropView(id);
        measured.Clear();
    }

    private void DropView(string id)
    {
        if (!realized.TryGetValue(id, out var v)) return;
        realized.Remove(id);
        InternalChildren.Remove(v);
        source?.Release(id, v);
    }

    public double TopOf(int index) => headerH + heights.Top(index);
    public int IndexAtY(double y) => heights.IndexAt(y - headerH);
    public double HeaderHeight => headerH;
    public double ContentBottom => headerH + heights.Total;

    // ================= 布局 =================

    protected override Size MeasureOverride(Size available)
    {
        var w = double.IsInfinity(available.Width) ? 900 : available.Width;
        var h = double.IsInfinity(available.Height) ? 800 : available.Height;
        if (Math.Abs(w - lastWidth) > 0.5)
        {
            // 宽度变了：缓存的高度作废（换行变了），按新宽度重新估算
            lastWidth = w;
            ContentWidth = FullWidth ? Math.Max(320, w - Theme.FullWidthPadding * 2) : Math.Min(Theme.ContentWidth, Math.Max(320, w - 2 * 56));
            ContentLeft = Math.Max(0, (w - ContentWidth) / 2);
            measured.Clear();
            if (source != null) Reset(source);
        }
        viewport = new Size(w, h);
        if (header != null)
        {
            header.Measure(new Size(w, double.PositiveInfinity));
            headerH = header.DesiredSize.Height;
        }
        if (source == null || source.Count == 0)
        {
            UpdateScroll();
            return new Size(w, h);
        }
        var overscan = h;
        var from = Math.Max(0, IndexAtY(offset - overscan));
        var to = Math.Max(from, IndexAtY(offset + h + overscan));
        var keep = new HashSet<string>(StringComparer.Ordinal);
        // 锚点：视口里第一个块的屏幕位置在测量前后保持不变
        var anchorIndex = IndexAtY(offset);
        var anchorScreen = TopOf(Math.Max(0, anchorIndex)) - offset;
        for (var i = from; i <= to && i < source.Count; i++)
        {
            var id = source.IdAt(i);
            keep.Add(id);
            if (!realized.TryGetValue(id, out var v))
            {
                v = source.Realize(i);
                realized[id] = v;
                InternalChildren.Add(v);
            }
            v.Measure(new Size(ContentWidth + Gutter, double.PositiveInfinity));
            var dh = v.DesiredSize.Height;
            measured[id] = dh;
            heights.Set(i, dh);
            // 测量后可能比估计高，范围要延长到真正盖住视口下方一屏
            if (i == to && TopOf(i) + dh < offset + h + overscan && to < source.Count - 1) to++;
        }
        foreach (var id in realized.Keys.Where(k => !keep.Contains(k)).ToList()) DropView(id);
        if (anchorIndex >= 0 && anchorIndex < source.Count && offset > headerH && !anchorLocked)
        {
            var now = TopOf(anchorIndex) - offset;
            if (Math.Abs(now - anchorScreen) > 0.5) offset = Math.Max(0, offset + now - anchorScreen);
        }
        UpdateScroll();
        return new Size(w, h);
    }

    /// <summary>MakeVisible / 显式滚动后的一次测量不做锚定</summary>
    private bool anchorLocked;

    protected override Size ArrangeOverride(Size final)
    {
        header?.Arrange(new Rect(0, -offset, final.Width, headerH));
        if (source != null)
            for (var i = 0; i < source.Count; i++)
            {
                if (!realized.TryGetValue(source.IdAt(i), out var v)) continue;
                v.Arrange(new Rect(ContentLeft - Gutter, TopOf(i) - offset, ContentWidth + Gutter, v.DesiredSize.Height));
            }
        anchorLocked = false;
        return final;
    }

    // ================= IScrollInfo =================

    public bool CanVerticallyScroll { get; set; } = true;
    public bool CanHorizontallyScroll { get; set; }
    public double ExtentWidth => viewport.Width;
    public double ExtentHeight => headerH + heights.Total + BottomSpace;
    public double ViewportWidth => viewport.Width;
    public double ViewportHeight => viewport.Height;
    public double HorizontalOffset => 0;
    public double VerticalOffset => offset;
    public ScrollViewer? ScrollOwner { get; set; }

    private void UpdateScroll()
    {
        var max = Math.Max(0, ExtentHeight - viewport.Height);
        if (offset > max) offset = max;
        ScrollOwner?.InvalidateScrollInfo();
    }

    public void SetVerticalOffset(double value)
    {
        var max = Math.Max(0, ExtentHeight - viewport.Height);
        value = Math.Max(0, Math.Min(max, value));
        if (Math.Abs(value - offset) < 0.1) return;
        offset = value;
        anchorLocked = true;
        InvalidateMeasure();
        ScrollOwner?.InvalidateScrollInfo();
        Scrolled?.Invoke();
    }

    public event Action? Scrolled;

    public void SetHorizontalOffset(double value) { }
    private static double Step => (SystemParameters.WheelScrollLines > 0 ? SystemParameters.WheelScrollLines : 3) * 16.0;
    public void LineUp() => SetVerticalOffset(offset - 16);
    public void LineDown() => SetVerticalOffset(offset + 16);
    public void LineLeft() { }
    public void LineRight() { }
    public void PageUp() => SetVerticalOffset(offset - viewport.Height * 0.9);
    public void PageDown() => SetVerticalOffset(offset + viewport.Height * 0.9);
    public void PageLeft() { }
    public void PageRight() { }
    public void MouseWheelUp() => SetVerticalOffset(offset - Step);
    public void MouseWheelDown() => SetVerticalOffset(offset + Step);
    public void MouseWheelLeft() { }
    public void MouseWheelRight() { }

    public Rect MakeVisible(Visual visual, Rect rectangle)
    {
        if (rectangle.IsEmpty || visual == null || !IsAncestorOf(visual)) return rectangle;
        Rect r;
        try { r = visual.TransformToAncestor(this).TransformBounds(rectangle); }
        catch { return rectangle; }
        var margin = 24;
        if (r.Top < margin) SetVerticalOffset(offset + r.Top - margin);
        else if (r.Bottom > viewport.Height - margin) SetVerticalOffset(offset + Math.Min(r.Top - margin, r.Bottom - viewport.Height + margin));
        return r;
    }

    /// <summary>滚到某个块（放在视口上方三分之一处）</summary>
    public void ScrollToIndex(int index, double within = 0)
    {
        SetVerticalOffset(TopOf(index) + within - viewport.Height / 3);
    }
}
