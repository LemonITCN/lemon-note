using System.Globalization;
using System.IO;
using System.Runtime.CompilerServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 绘制指令渲染（Scene，格式同 Lemi §8.4，扩展见 docs/desktop.md §12.4）：图表、Mermaid、Graphviz、公式、思维导图、白板由核心排好版，
/// 这里用 DrawingContext 照着画。条目类型键 t（Lemi 写法）与 k（§12.4 写法）都认：
/// rect / line / path（d 为 Lemi 命令数组或 SVG 路径字符串）/ circle / text / group / image（file:附件 id 或 data: 内联，按显示尺寸解码）/
/// glyph（公式字形：Windows 自带的 Cambria Math 画码点）；线性渐变填充；坐标是逻辑像素，高分屏自动清晰。
/// 悬停显示 tips，点击执行 acts，有 camera 的 3D 图拖动时以不超过 30 次/秒的频率请求新视角。
/// 持有 Scene 时计一个 scene（§14.8）；不用时必须 Dispose（释放 Scene 与图片）。
/// </summary>
internal sealed class SceneView : FrameworkElement, IDisposable
{
    private JObj? scene;
    private readonly List<(Rect Box, Geometry? Shape, int Tip, int Act, string Id)> hits = new();
    private readonly Popup tipPopup = new() { AllowsTransparency = true, Placement = PlacementMode.Relative, IsHitTestVisible = false };
    private int hoverTip = -1;
    private CountedResource? counted;
    /// <summary>按坐标轴提示（axis_tips）里鼠标所在的分段；-1 为不在任何分段</summary>
    private int axisSeg = -1;

    /// <summary>宽度放不下时整体等比缩小（Mermaid 返回自然大小）；不放大</summary>
    public bool FitWidth;
    /// <summary>固定缩放（思维导图、缩略图用；与 FitWidth 叠加时取较小者）</summary>
    public double Zoom = 1;
    /// <summary>图片所在的工作区（file:附件 id 取图用）</summary>
    public string Ws = "";
    /// <summary>按 id 平移的条目（拖动中预览）</summary>
    public readonly Dictionary<string, Vector> Offsets = new();
    public JObj? EdgesOverride;
    public string? HighlightId;

    public event Action<JObj>? ActInvoked;
    public event Action<JObj>? CameraChanged;
    /// <summary>在有 id 的条目上按下鼠标；返回 true 表示已处理</summary>
    public Func<string, Point, bool>? IdPressed;
    /// <summary>为 false 时不处理鼠标（白板、思维导图自己做命中）</summary>
    public bool Interactive = true;

    // 图片：本视图解码过的（file:、data:），Scene 换掉或 Dispose 时释放
    private readonly Dictionary<string, ImageSource?> images = new(StringComparer.Ordinal);
    private readonly object imageOwner = new();
    private long dataBytes;
    private long dataCount;

    public SceneView()
    {
        SnapsToDevicePixels = false;
        UseLayoutRounding = false;
        TextOptions.SetTextFormattingMode(this, TextFormattingMode.Ideal);
        Theme.Changed.Watch(this, InvalidateVisual);
        MouseLeave += (_, _) =>
        {
            HideTip();
            if (axisSeg >= 0)
            {
                axisSeg = -1;
                InvalidateVisual();
            }
        };
    }

    public JObj? Scene
    {
        get => scene;
        set
        {
            if (ReferenceEquals(value, scene)) return;
            scene = value;
            if (value != null && counted == null) counted = new CountedResource("scene");
            if (value == null)
            {
                counted?.Dispose();
                counted = null;
            }
            ReleaseImages();
            BuildHits();
            InvalidateMeasure();
            InvalidateVisual();
        }
    }

    public double SceneWidth => scene?.Num("w") ?? 0;
    public double SceneHeight => scene?.Num("h") ?? 0;
    public JObj? Camera => scene?.Obj("camera");

    protected override Size MeasureOverride(Size available)
    {
        if (scene == null) return new Size(0, 0);
        var s = ScaleFor(available.Width);
        return new Size(SceneWidth * s, SceneHeight * s);
    }

    private double ScaleFor(double width)
    {
        var s = Zoom > 0 ? Zoom : 1;
        if (FitWidth && !double.IsInfinity(width) && SceneWidth * s > width && SceneWidth > 0) s = width / SceneWidth;
        return s;
    }

    /// <summary>当前缩放（命中测试与外部换算用）</summary>
    public double Scale
    {
        get
        {
            var s = Zoom > 0 ? Zoom : 1;
            if (FitWidth && SceneWidth > 0 && ActualWidth > 0 && ActualWidth < SceneWidth * s) s = ActualWidth / SceneWidth;
            return s;
        }
    }

    protected override void OnRender(DrawingContext dc)
    {
        if (scene == null) return;
        var s = Scale;
        if (Math.Abs(s - 1) > 0.0001) dc.PushTransform(new ScaleTransform(s, s));
        Paint(dc, scene, Offsets, EdgesOverride, HighlightId, VisualTreeHelper.GetDpi(this).PixelsPerDip, ResolveImage);
        DrawAxisPointer(dc);
        if (Math.Abs(s - 1) > 0.0001) dc.Pop();
    }

    // ================= 图片 =================

    private ImageSource? ResolveImage(JObj o)
    {
        var src = o.Str("src");
        if (src.Length == 0) return null;
        if (images.TryGetValue(src, out var img)) return img;
        images[src] = null;
        var decodeW = (int)Math.Ceiling(Math.Max(16, o.Num("w") * Math.Max(1, Scale) * PixelsPerDip()));
        if (src.StartsWith("data:", StringComparison.Ordinal))
        {
            var bmp = DecodeData(src, decodeW);
            images[src] = bmp;
            if (bmp != null)
            {
                var bytes = (long)bmp.PixelWidth * bmp.PixelHeight * 4;
                dataBytes += bytes;
                dataCount++;
                ResourceCounter.Add("bitmap");
                ResourceCounter.Add("bitmap_bytes", bytes);
            }
            return bmp;
        }
        var ws = Ws.Length > 0 ? Ws : Workspaces.ActiveId;
        var weak = new WeakReference<SceneView>(this);
        var forScene = scene;
        Ui.Run(async () =>
        {
            var b = await ImageLoader.Get(ws, src, decodeW, imageOwner);
            if (!weak.TryGetTarget(out var me) || !ReferenceEquals(me.scene, forScene)) return;
            me.images[src] = b;
            me.InvalidateVisual();
        });
        return null;
    }

    private double PixelsPerDip()
    {
        try { return VisualTreeHelper.GetDpi(this).PixelsPerDip; }
        catch { return 1; }
    }

    private static BitmapSource? DecodeData(string uri, int decodeWidth)
    {
        try
        {
            var comma = uri.IndexOf(',');
            if (comma < 0 || uri.IndexOf(";base64", 0, comma, StringComparison.Ordinal) < 0) return null;
            var bytes = Convert.FromBase64String(uri.Substring(comma + 1));
            var bi = new BitmapImage();
            bi.BeginInit();
            bi.CacheOption = BitmapCacheOption.OnLoad;
            bi.StreamSource = new MemoryStream(bytes);
            bi.DecodePixelWidth = Math.Max(16, Math.Min(4096, decodeWidth));
            bi.EndInit();
            bi.Freeze();
            return bi;
        }
        catch { return null; }
    }

    private void ReleaseImages()
    {
        images.Clear();
        ImageLoader.ReleaseOwner(imageOwner);
        if (dataBytes > 0)
        {
            ResourceCounter.Remove("bitmap_bytes", dataBytes);
            dataBytes = 0;
        }
        // data: 图每张计过一个 bitmap
        if (dataCount > 0)
        {
            ResourceCounter.Remove("bitmap", dataCount);
            dataCount = 0;
        }
    }


    public void Dispose()
    {
        HideTip();
        Scene = null;
        Theme.Changed.Unwatch(this);
        ActInvoked = null;
        CameraChanged = null;
        IdPressed = null;
    }

    // ================= 绘制 =================

    /// <summary>条目类型：t（Lemi）或 k（§12.4）</summary>
    public static string KindOf(JObj o) => o.Str("t", o.Str("k"));

    /// <summary>把整个场景画到 DrawingContext（导出 PNG 也用它）</summary>
    public static void Paint(DrawingContext dc, JObj scene, Dictionary<string, Vector>? offsets = null, JObj? edges = null, string? highlight = null, double ppd = 1, Func<JObj, ImageSource?>? image = null)
    {
        var w = scene.Num("w");
        var h = scene.Num("h");
        var bg = scene.Str("bg");
        if (bg.Length > 0) dc.DrawRectangle(Theme.BrushOf(Colors2.Parse(bg)), null, new Rect(0, 0, w, h));
        var ctx = new PaintCtx { Ppd = ppd, Image = image, Glyphs = scene.Obj("glyphs") };
        foreach (var it in scene.ArrOrEmpty("items"))
        {
            if (it is not JObj o) continue;
            var id = o.Str("id");
            if (edges != null && id == "__edges")
            {
                foreach (var e in edges.ArrOrEmpty("items"))
                    if (e is JObj eo) DrawItem(dc, eo, ctx, 0);
                continue;
            }
            Vector off = default;
            var moved = id.Length > 0 && offsets != null && offsets.TryGetValue(id, out off);
            if (moved) dc.PushTransform(new TranslateTransform(off.X, off.Y));
            DrawItem(dc, o, ctx, 0);
            if (highlight != null && id == highlight && Bounds(o) is { } hb)
                dc.DrawRoundedRectangle(null, new Pen(Theme.BrushOf(Theme.Accent), 2), Rect.Inflate(hb, 2, 2), 4, 4);
            if (moved) dc.Pop();
        }
    }

    private sealed class PaintCtx
    {
        public double Ppd = 1;
        public Func<JObj, ImageSource?>? Image;
        /// <summary>场景级字形表（§12.4 glyphs：名字 → 路径命令，千分之一 em，原点在基线左端）</summary>
        public JObj? Glyphs;
    }

    private static void DrawItem(DrawingContext dc, JObj o, PaintCtx ctx, int depth)
    {
        if (depth > 64) return;
        switch (KindOf(o))
        {
            case "rect":
            {
                var r = new Rect(o.Num("x"), o.Num("y"), Math.Max(0, o.Num("w")), Math.Max(0, o.Num("h")));
                var rad = o.Num("r");
                dc.DrawRoundedRectangle(FillOf(o), PenOf(o), r, rad, rad);
                break;
            }
            case "line":
            {
                var pen = PenOf(o) ?? new Pen(Theme.BrushOf(Theme.Text), 1);
                dc.DrawLine(pen, new Point(o.Num("x1"), o.Num("y1")), new Point(o.Num("x2"), o.Num("y2")));
                break;
            }
            case "path":
                dc.DrawGeometry(FillOf(o), PenOf(o), PathOf(o));
                break;
            case "circle":
                dc.DrawEllipse(FillOf(o), PenOf(o), new Point(o.Num("cx"), o.Num("cy")), o.Num("r"), o.Num("r"));
                break;
            case "ellipse":
                dc.DrawEllipse(FillOf(o), PenOf(o), new Point(o.Num("cx"), o.Num("cy")), o.Num("rx", o.Num("r")), o.Num("ry", o.Num("r")));
                break;
            case "text":
                DrawText(dc, o, ctx.Ppd);
                break;
            case "glyph":
                DrawGlyph(dc, o, ctx);
                break;
            case "image":
            {
                var r = new Rect(o.Num("x"), o.Num("y"), Math.Max(0, o.Num("w")), Math.Max(0, o.Num("h")));
                var img = ctx.Image?.Invoke(o);
                var pushed = 0;
                if (o.Arr("clip") is { Count: >= 4 } c)
                {
                    dc.PushClip(new RectangleGeometry(new Rect(Json.AsNumber(c[0]), Json.AsNumber(c[1]), Math.Max(0, Json.AsNumber(c[2])), Math.Max(0, Json.AsNumber(c[3])))));
                    pushed++;
                }
                // §12.4：rot 绕图片中心顺时针旋转（度），flip_x / flip_y 绕中心翻转，opacity 透明度，r 圆角
                var center = new Point(r.X + r.Width / 2, r.Y + r.Height / 2);
                if (Math.Abs(o.Num("rot")) > 0.01) { dc.PushTransform(new RotateTransform(o.Num("rot"), center.X, center.Y)); pushed++; }
                if (o.Bool("flip_x") || o.Bool("flip_y")) { dc.PushTransform(new ScaleTransform(o.Bool("flip_x") ? -1 : 1, o.Bool("flip_y") ? -1 : 1, center.X, center.Y)); pushed++; }
                var op = o.Num("opacity", 1);
                if (op > 0 && op < 1) { dc.PushOpacity(op); pushed++; }
                if (o.Num("r") > 0) { dc.PushClip(new RectangleGeometry(r, o.Num("r"), o.Num("r"))); pushed++; }
                if (img != null)
                {
                    // crop：原图像素上的取景框，按比例只画这一块
                    if (o.Arr("crop") is { Count: >= 4 } cp && img is BitmapSource bs && bs.PixelWidth > 0 && bs.PixelHeight > 0)
                    {
                        var cx = Json.AsNumber(cp[0]); var cy = Json.AsNumber(cp[1]); var cw = Math.Max(1, Json.AsNumber(cp[2])); var ch = Math.Max(1, Json.AsNumber(cp[3]));
                        var sx = r.Width / cw; var sy = r.Height / ch;
                        dc.PushClip(new RectangleGeometry(r));
                        dc.DrawImage(img, new Rect(r.X - cx * sx, r.Y - cy * sy, bs.PixelWidth * sx, bs.PixelHeight * sy));
                        dc.Pop();
                    }
                    else dc.DrawImage(img, r);
                }
                else dc.DrawRectangle(Theme.BrushOf(Theme.BgHover), null, r);
                for (var i = 0; i < pushed; i++) dc.Pop();
                break;
            }
            case "group":
            {
                var pushed = 0;
                if (o.Arr("clip") is { Count: >= 4 } c)
                {
                    // clip_r：裁剪矩形的圆角（§12.4，白板框架）
                    var cr = Math.Max(0, o.Num("clip_r"));
                    dc.PushClip(new RectangleGeometry(new Rect(Json.AsNumber(c[0]), Json.AsNumber(c[1]), Math.Max(0, Json.AsNumber(c[2])), Math.Max(0, Json.AsNumber(c[3]))), cr, cr));
                    pushed++;
                }
                var opacity = o.Num("opacity", 1);
                if (opacity > 0 && opacity < 1)
                {
                    dc.PushOpacity(opacity);
                    pushed++;
                }
                if (o.Has("tx") || o.Has("ty"))
                {
                    dc.PushTransform(new TranslateTransform(o.Num("tx"), o.Num("ty")));
                    pushed++;
                }
                if (o.Has("rot") && Math.Abs(o.Num("rot")) > 0.01)
                {
                    dc.PushTransform(new RotateTransform(o.Num("rot"), o.Num("cx"), o.Num("cy")));
                    pushed++;
                }
                if (o.Has("scale") && Math.Abs(o.Num("scale", 1) - 1) > 0.0001)
                {
                    dc.PushTransform(new ScaleTransform(o.Num("scale", 1), o.Num("scale", 1)));
                    pushed++;
                }
                foreach (var child in o.ArrOrEmpty("items"))
                    if (child is JObj co) DrawItem(dc, co, ctx, depth + 1);
                for (var i = 0; i < pushed; i++) dc.Pop();
                break;
            }
        }
    }

    private static readonly ConditionalWeakTable<JObj, Geometry> PathCache = new();

    /// <summary>路径：d 为 Lemi 命令数组（[["M",x,y],…]）或 SVG 路径字符串（§12.4），解析失败画空</summary>
    private static Geometry PathOf(JObj o)
    {
        if (PathCache.TryGetValue(o, out var g)) return g;
        if (o["d"] is string s)
        {
            try
            {
                g = Geometry.Parse(s);
                if (g.CanFreeze) g.Freeze();
            }
            catch { g = Geometry.Empty; }
        }
        else
        {
            // §12.4 rule: evenodd（缺省非零环绕）
            g = IconSet.PathCommands(o.ArrOrEmpty("d"), true, o.Str("rule") == "evenodd");
        }
        PathCache.Add(o, g);
        return g;
    }

    private static Brush? FillOf(JObj o)
    {
        switch (o["fill"])
        {
            case string s when s.Length > 0 && s != "none" && s != "transparent": return Theme.BrushOf(Colors2.Parse(s));
            case JObj g when g.Arr("lin") is { Count: >= 4 } lin:
            {
                var stops = new GradientStopCollection();
                foreach (var st in g.ArrOrEmpty("stops"))
                    if (st is JArr sa && sa.Count >= 2) stops.Add(new GradientStop(Colors2.Parse(Json.AsString(sa[1])), Json.AsNumber(sa[0])));
                var b = new LinearGradientBrush(stops, new Point(Json.AsNumber(lin[0]), Json.AsNumber(lin[1])), new Point(Json.AsNumber(lin[2]), Json.AsNumber(lin[3]))) { MappingMode = BrushMappingMode.Absolute };
                b.Freeze();
                return b;
            }
        }
        return null;
    }

    private static Pen? PenOf(JObj o)
    {
        var s = o.Str("stroke");
        if (s.Length == 0 || s == "none" || s == "transparent") return null;
        var w = o.Has("sw") ? o.Num("sw") : 1;
        if (w <= 0) return null;
        var pen = new Pen(Theme.BrushOf(Colors2.Parse(s)), w);
        if (o.Arr("dash") is { Count: > 0 } dash)
            pen.DashStyle = new DashStyle(dash.Select(x => Math.Max(0.01, Json.AsNumber(x) / w)), 0);
        pen.StartLineCap = pen.EndLineCap = pen.DashCap = o.Str("cap") switch { "round" => PenLineCap.Round, "square" => PenLineCap.Square, _ => PenLineCap.Flat };
        pen.LineJoin = o.Str("join") switch { "round" => PenLineJoin.Round, "bevel" => PenLineJoin.Bevel, _ => PenLineJoin.Miter };
        pen.Freeze();
        return pen;
    }

    private static readonly FontFamily MathFont = new("Cambria Math, Segoe UI Symbol, Segoe UI");
    /// <summary>白板手写体（§12.4 font: hand）：系统没有 Excalifont / Virgil 时用 Segoe Print，再退回界面字体</summary>
    private static readonly FontFamily HandFont = new("Excalifont, Virgil, Segoe Print, Segoe UI, Microsoft YaHei UI");

    private static FontFamily FamilyOf(string font) => font switch
    {
        "mono" => Theme.MonoFont,
        "serif" => Theme.SerifFont,
        "math" => MathFont,
        "hand" => HandFont,
        _ => Theme.UiFont,
    };

    /// <summary>
    /// 文字排版：多行按 \n 分行，行高 = 字体行距 × 字号；base 对整块生效（alphabetic 为第一行基线），每行字身在行高里居中；
    /// anchor 逐行对齐；max_w 按行截断并加「…」。
    /// </summary>
    private static List<(FormattedText Ft, Point Origin)> LayoutText(JObj o, double ppd)
    {
        var result = new List<(FormattedText, Point)>();
        var text = o.Str("s", o.Str("text"));
        if (text.Length == 0) return result;
        var size = Math.Max(1, o.Num("size", 12));
        var family = FamilyOf(o.Str("font"));
        var weight = FontWeight.FromOpenTypeWeight((int)Math.Max(1, Math.Min(999, o.Num("weight", 400))));
        var italic = o.Str("style") == "italic" ? FontStyles.Italic : FontStyles.Normal;
        var color = o.Str("color", o.Str("fill"));
        var brush = Theme.BrushOf(color.Length > 0 && color != "none" ? Colors2.Parse(color) : Theme.Text);
        var typeface = new Typeface(family, italic, weight, FontStretches.Normal);
        var maxW = o.Num("max_w");
        var lines = text.Replace("\r\n", "\n").Split('\n');
        var fts = new List<FormattedText>(lines.Length);
        foreach (var line in lines)
        {
            var ft = new FormattedText(line, CultureInfo.CurrentUICulture, FlowDirection.LeftToRight, typeface, size, brush, ppd);
            if (maxW > 0)
            {
                ft.MaxTextWidth = maxW;
                ft.MaxLineCount = 1;
                ft.Trimming = TextTrimming.CharacterEllipsis;
            }
            fts.Add(ft);
        }
        var lineH = o.Has("lh") ? o.Num("lh") : family.LineSpacing * size;
        var blockH = lineH * lines.Length;
        var x = o.Num("x");
        var y = o.Num("y");
        var top = o.Str("base", "alphabetic") switch
        {
            "top" => y,
            "middle" => y - blockH / 2,
            "bottom" => y - blockH,
            _ => y - ((lineH - fts[0].Height) / 2 + fts[0].Baseline),
        };
        var anchor = o.Str("anchor");
        for (var i = 0; i < fts.Count; i++)
        {
            var ft = fts[i];
            var w = maxW > 0 ? Math.Min(ft.WidthIncludingTrailingWhitespace, maxW) : ft.WidthIncludingTrailingWhitespace;
            var lx = x - anchor switch { "middle" => w / 2, "end" => w, _ => 0 };
            result.Add((ft, new Point(lx, top + i * lineH + (lineH - ft.Height) / 2)));
        }
        return result;
    }

    private static void DrawText(DrawingContext dc, JObj o, double ppd)
    {
        var lines = LayoutText(o, ppd);
        if (lines.Count == 0) return;
        var rot = o.Num("rot");
        if (Math.Abs(rot) > 0.01) dc.PushTransform(new RotateTransform(rot, o.Num("x"), o.Num("y")));
        foreach (var (ft, origin) in lines) dc.DrawText(ft, origin);
        if (Math.Abs(rot) > 0.01) dc.Pop();
    }

    /// <summary>公式字形（§12.4 glyph）：码点 cp 在 (x, y) 的基线上，字号 size；核心一般直接给路径，给字形时用系统数学字体画</summary>
    /// <summary>字形轮廓按字形表里的命令数组缓存（同一场景同一字形多次出现只建一次几何）</summary>
    private static readonly ConditionalWeakTable<JArr, Geometry> GlyphCache = new();

    /// <summary>
    /// 公式字形（§12.4）：{t:"glyph", g, x, y, size, fill}，画场景字形表里的 g，先缩放 size/1000 再平移到 (x, y)，非零环绕填充。
    /// 旧格式（cp 码位 + 字体）退回用系统数学字体画字符。
    /// </summary>
    private static void DrawGlyph(DrawingContext dc, JObj o, PaintCtx ctx)
    {
        var size = Math.Max(0.1, o.Num("size", 16));
        var color = o.Str("fill", o.Str("color"));
        var brush = Theme.BrushOf(color.Length > 0 ? Colors2.Parse(color) : Theme.Text);
        var name = o.Str("g");
        if (name.Length > 0)
        {
            if (ctx.Glyphs?[name] is not JArr cmds) return;
            if (!GlyphCache.TryGetValue(cmds, out var geo))
            {
                geo = IconSet.PathCommands(cmds, true);
                if (geo.CanFreeze) geo.Freeze();
                GlyphCache.Add(cmds, geo);
            }
            var k = size / 1000.0;
            dc.PushTransform(new MatrixTransform(k, 0, 0, k, o.Num("x"), o.Num("y")));
            dc.DrawGeometry(brush, null, geo);
            dc.Pop();
            return;
        }
        var cp = (int)o.Num("cp");
        if (cp <= 0) return;
        string s;
        try { s = char.ConvertFromUtf32(cp); }
        catch { return; }
        var tf = new Typeface(FamilyOf(o.Str("font", "math")), FontStyles.Normal, FontWeights.Normal, FontStretches.Normal);
        var ft = new FormattedText(s, CultureInfo.InvariantCulture, FlowDirection.LeftToRight, tf, size, brush, ctx.Ppd);
        dc.DrawText(ft, new Point(o.Num("x"), o.Num("y") - ft.Baseline));
    }

    /// <summary>条目的包围框（命中测试、高亮）</summary>
    public static Rect? Bounds(JObj o)
    {
        switch (KindOf(o))
        {
            case "rect":
            case "image":
                return new Rect(o.Num("x"), o.Num("y"), Math.Max(0, o.Num("w")), Math.Max(0, o.Num("h")));
            case "circle": return new Rect(o.Num("cx") - o.Num("r"), o.Num("cy") - o.Num("r"), o.Num("r") * 2, o.Num("r") * 2);
            case "ellipse": return new Rect(o.Num("cx") - o.Num("rx"), o.Num("cy") - o.Num("ry"), o.Num("rx") * 2, o.Num("ry") * 2);
            case "line":
            {
                var r = new Rect(new Point(o.Num("x1"), o.Num("y1")), new Point(o.Num("x2"), o.Num("y2")));
                r.Inflate(o.Num("sw", 1) + 3, o.Num("sw", 1) + 3);
                return r;
            }
            case "path":
            {
                var b = PathOf(o).Bounds;
                if (b.IsEmpty) return null;
                b.Inflate(2, 2);
                return b;
            }
            case "glyph":
            {
                var size = o.Num("size", 16);
                return new Rect(o.Num("x"), o.Num("y") - size, size * 0.7, size * 1.2);
            }
            case "text":
            {
                Rect? acc = null;
                foreach (var (ft, origin) in LayoutText(o, 1))
                {
                    var r = new Rect(origin.X, origin.Y, Math.Max(4, ft.Width), Math.Max(4, ft.Height));
                    acc = acc == null ? r : Rect.Union(acc.Value, r);
                }
                return acc;
            }
            case "group":
            {
                Rect? acc = null;
                foreach (var c in o.ArrOrEmpty("items"))
                {
                    if (c is not JObj co || Bounds(co) is not { } cb) continue;
                    cb.Offset(o.Num("tx"), o.Num("ty"));
                    acc = acc == null ? cb : Rect.Union(acc.Value, cb);
                }
                return acc;
            }
        }
        return null;
    }

    // ---------- 命中测试、提示、点击 ----------

    private void BuildHits()
    {
        hits.Clear();
        if (scene == null) return;
        void Walk(JArr items, Vector off, int depth)
        {
            if (depth > 64) return;
            foreach (var it in items)
            {
                if (it is not JObj o) continue;
                var tip = o.Has("tip") ? o.Int("tip", -1) : -1;
                var act = o.Has("act") ? o.Int("act", -1) : -1;
                var id = o.Str("id");
                if ((tip >= 0 || act >= 0 || id.Length > 0) && Bounds(o) is { } b)
                {
                    b.Offset(off);
                    Geometry? shape = null;
                    if (KindOf(o) == "path" && o.Str("fill").Length > 0)
                    {
                        shape = PathOf(o).Clone();
                        shape.Transform = new TranslateTransform(off.X, off.Y);
                        shape.Freeze();
                    }
                    hits.Add((b, shape, tip, act, id));
                }
                if (KindOf(o) == "group") Walk(o.ArrOrEmpty("items"), off + new Vector(o.Num("tx"), o.Num("ty")), depth + 1);
            }
        }
        Walk(scene.ArrOrEmpty("items"), default, 0);
    }

    private (int Tip, int Act, string Id)? HitAt(Point p, bool needTipOrAct)
    {
        for (var i = hits.Count - 1; i >= 0; i--)
        {
            var h = hits[i];
            if (needTipOrAct && h.Tip < 0 && h.Act < 0) continue;
            var box = h.Box;
            if (h.Id.Length > 0 && Offsets.TryGetValue(h.Id, out var off)) box.Offset(off);
            if (!box.Contains(p)) continue;
            if (h.Shape != null && !h.Shape.FillContains(p) && !Offsets.ContainsKey(h.Id)) continue;
            return (h.Tip, h.Act, h.Id);
        }
        return null;
    }

    /// <summary>控件坐标 → 场景坐标</summary>
    public Point ToScene(Point p)
    {
        var s = Scale;
        return Math.Abs(s - 1) > 0.0001 ? new Point(p.X / s, p.Y / s) : p;
    }

    private Point ScenePoint(MouseEventArgs e) => ToScene(e.GetPosition(this));

    private Point? dragStart;
    private JObj? dragCamera;
    private DateTime lastCameraSent;

    protected override void OnMouseMove(MouseEventArgs e)
    {
        base.OnMouseMove(e);
        if (!Interactive) return;
        var p = ScenePoint(e);
        if (dragStart is { } ds && e.LeftButton == MouseButtonState.Pressed && dragCamera != null)
        {
            var cam = dragCamera.Clone();
            cam["alpha"] = Math.Max(-90, Math.Min(90, dragCamera.Num("alpha") + (p.Y - ds.Y) * 0.4));
            cam["beta"] = dragCamera.Num("beta") + (p.X - ds.X) * 0.4;
            if ((DateTime.UtcNow - lastCameraSent).TotalMilliseconds >= 33)
            {
                lastCameraSent = DateTime.UtcNow;
                CameraChanged?.Invoke(cam);
            }
            HideTip();
            return;
        }
        var hit = HitAt(p, true);
        Cursor = hit is { Act: >= 0 } ? Cursors.Hand : Camera != null ? Cursors.SizeAll : IdPressed != null && HitAt(p, false) is { Id.Length: > 0 } ? Cursors.SizeAll : null;
        // 按坐标轴的提示先查 axis_tips：落在某段里就画指示器并显示该段的 tip；不在任何分段时照旧按 items 命中
        var seg = AxisSegmentAt(p);
        if (seg != axisSeg)
        {
            axisSeg = seg;
            InvalidateVisual();
        }
        if (seg >= 0 && scene!.ArrOrEmpty("axis_tips")[seg] is JObj at && at.Int("tip", -1) >= 0) ShowTip(at.Int("tip"), e.GetPosition(this));
        else if (hit is { Tip: >= 0 } h) ShowTip(h.Tip, e.GetPosition(this));
        else HideTip();
    }

    protected override void OnMouseLeftButtonDown(MouseButtonEventArgs e)
    {
        base.OnMouseLeftButtonDown(e);
        if (!Interactive) return;
        var p = ScenePoint(e);
        if (IdPressed != null && HitAt(p, false) is { Id.Length: > 0 } idHit && IdPressed(idHit.Id, p))
        {
            e.Handled = true;
            return;
        }
        if (HitAt(p, true) is { Act: >= 0 } h && scene?.ArrOrEmpty("acts") is { } acts && h.Act < acts.Count && acts[h.Act] is JObj act)
        {
            ActInvoked?.Invoke(act);
            e.Handled = true;
            return;
        }
        if (Camera is { } cam)
        {
            dragStart = p;
            dragCamera = cam.Clone();
            CaptureMouse();
            e.Handled = true;
        }
    }

    protected override void OnMouseLeftButtonUp(MouseButtonEventArgs e)
    {
        base.OnMouseLeftButtonUp(e);
        if (dragStart == null) return;
        var p = ScenePoint(e);
        if (dragCamera != null && dragStart is { } ds)
        {
            var cam = dragCamera.Clone();
            cam["alpha"] = Math.Max(-90, Math.Min(90, dragCamera.Num("alpha") + (p.Y - ds.Y) * 0.4));
            cam["beta"] = dragCamera.Num("beta") + (p.X - ds.X) * 0.4;
            CameraChanged?.Invoke(cam);
        }
        dragStart = null;
        dragCamera = null;
        ReleaseMouseCapture();
    }

    private void ShowTip(int index, Point at)
    {
        if (scene?.ArrOrEmpty("tips") is not { } tips || index >= tips.Count || tips[index] is not JObj tip) return;
        if (hoverTip != index)
        {
            hoverTip = index;
            var rows = new List<UIElement?> { tip.Str("title").Length > 0 ? K.Semi(tip.Str("title"), 13) : null };
            foreach (var r in tip.ArrOrEmpty("rows").Objs())
            {
                var color = r.Str("color");
                rows.Add(K.Row(6, color.Length > 0 ? K.Dot(Colors2.Parse(color), 8) : null, K.Text(r.Str("label"), 13, TK.Text2), K.Spacer(),
                    K.Margin(K.Text(r.Str("value"), 13, TK.Text, FontWeights.SemiBold), 14, 0, 0, 0)));
            }
            var card = K.Box(K.Col(4, rows), TK.Elevated, 6, TK.Border, new Thickness(10, 7, 10, 8));
            card.MinWidth = 120;
            card.Effect = new System.Windows.Media.Effects.DropShadowEffect { BlurRadius = 12, ShadowDepth = 2, Direction = 270, Opacity = 0.18, Color = Colors.Black };
            card.Margin = new Thickness(0, 0, 10, 10);
            tipPopup.Child = card;
        }
        tipPopup.PlacementTarget = this;
        tipPopup.HorizontalOffset = at.X + 14;
        tipPopup.VerticalOffset = at.Y + 14;
        tipPopup.IsOpen = true;
    }

    /// <summary>鼠标所在的 axis_tips 分段（分段按坐标排好、首尾相接，只覆盖绘图区）</summary>
    private int AxisSegmentAt(Point p)
    {
        if (scene?.Arr("axis_tips") is not { Count: > 0 } segs) return -1;
        for (var i = 0; i < segs.Count; i++)
        {
            if (segs[i] is not JObj g) continue;
            if (p.X >= g.Num("x0") && p.X <= g.Num("x1") && p.Y >= g.Num("y0") && p.Y <= g.Num("y1")) return i;
        }
        return -1;
    }

    /// <summary>指示器：line 按 color / sw / dash 画竖线（line_x）或横线（line_y）；shadow 填满该分段；none 不画</summary>
    private void DrawAxisPointer(DrawingContext dc)
    {
        if (axisSeg < 0 || scene?.Arr("axis_tips") is not { } segs || axisSeg >= segs.Count || segs[axisSeg] is not JObj g) return;
        var ap = scene.ObjOrEmpty("axis_pointer");
        var type = ap.Str("type", "line");
        if (type == "none") return;
        if (type == "shadow")
        {
            var fill = ap.Str("color").Length > 0 ? Colors2.Parse(ap.Str("color")) : Theme.Named("chart.pointer_shadow", Colors2.WithAlpha(Theme.Text, 0.08));
            dc.DrawRectangle(Theme.BrushOf(fill), null, new Rect(new Point(g.Num("x0"), g.Num("y0")), new Point(g.Num("x1"), g.Num("y1"))));
            return;
        }
        var color = ap.Str("color").Length > 0 ? Colors2.Parse(ap.Str("color")) : Theme.Named("chart.pointer", Theme.Text3);
        var pen = new Pen(Theme.BrushOf(color), ap.Has("sw") ? Math.Max(0.5, ap.Num("sw")) : 1);
        if (ap.Arr("dash") is { Count: > 0 } dash) pen.DashStyle = new DashStyle(dash.Select(x => Math.Max(0.01, Json.AsNumber(x) / pen.Thickness)), 0);
        pen.Freeze();
        if (g.Has("line_y")) dc.DrawLine(pen, new Point(g.Num("x0"), g.Num("line_y")), new Point(g.Num("x1"), g.Num("line_y")));
        else dc.DrawLine(pen, new Point(g.Num("line_x"), g.Num("y0")), new Point(g.Num("line_x"), g.Num("y1")));
    }

    private void HideTip()
    {
        hoverTip = -1;
        tipPopup.IsOpen = false;
        tipPopup.Child = null;
    }

    // ---------- 导出 ----------

    /// <summary>把场景画到位图（导出 PNG：核心不做栅格化）</summary>
    public static BitmapSource RenderBitmap(JObj scene, double scale = 2, Dictionary<string, Vector>? offsets = null)
    {
        var w = Math.Max(1, scene.Num("w"));
        var h = Math.Max(1, scene.Num("h"));
        var dv = new DrawingVisual();
        TextOptions.SetTextFormattingMode(dv, TextFormattingMode.Ideal);
        using (var dc = dv.RenderOpen())
        {
            if (scene.Str("bg").Length == 0) dc.DrawRectangle(Theme.BrushOf(Theme.Bg), null, new Rect(0, 0, w, h));
            Paint(dc, scene, offsets, null, null, scale);
        }
        var bmp = new RenderTargetBitmap((int)Math.Ceiling(w * scale), (int)Math.Ceiling(h * scale), 96 * scale, 96 * scale, PixelFormats.Pbgra32);
        bmp.Render(dv);
        bmp.Freeze();
        return bmp;
    }

    public static void SavePng(JObj scene, string path, double scale = 2, Dictionary<string, Vector>? offsets = null)
    {
        var enc = new PngBitmapEncoder();
        enc.Frames.Add(BitmapFrame.Create(RenderBitmap(scene, scale, offsets)));
        var tmp = path + ".tmp";
        using (var fs = File.Create(tmp)) enc.Save(fs);
        if (File.Exists(path)) File.Delete(path);
        File.Move(tmp, path);
    }
}
