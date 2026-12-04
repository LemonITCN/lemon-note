using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Interop;
using System.Windows.Media;
using Microsoft.Win32;

namespace LemonNote;

/// <summary>
/// 设计令牌（docs/desktop.md §14.3）：颜色一律取核心 core.palette（与网页版 tokens.css 同一套，浅 / 深两套 × 7 种强调色），
/// 核心没给的键用同一份 tokens.css 的值兜底，界面在核心起不来时也能正常显示启动页。
/// 普通控件用 SetResourceReference 绑定资源键（换主题时只换资源里的画刷，界面不重建）；自绘控件读这里的颜色并订阅 Changed。
/// </summary>
internal static class Theme
{
    /// <summary>资源键（控件模板与代码共用）。前半段沿用 Lemi 的命名（从 Lemi 复制来的控件直接可用），后半段是 Lemon Note 的令牌。</summary>
    public static class K
    {
        public const string Bg = "lm.bg", BgAlt = "lm.bgAlt", Chrome = "lm.chrome", Elevated = "lm.elevated", Input = "lm.input",
            Text = "lm.text", Text2 = "lm.text2", Text3 = "lm.text3", Border = "lm.border", BorderStrong = "lm.borderStrong",
            Hover = "lm.hover", Pressed = "lm.pressed", Selection = "lm.selection", SelectionText = "lm.selectionText",
            Accent = "lm.accent", AccentText = "lm.accentText", AccentSoft = "lm.accentSoft", Focus = "lm.focus",
            Danger = "lm.danger", DangerSoft = "lm.dangerSoft", Warning = "lm.warning", WarningSoft = "lm.warningSoft", Success = "lm.success", Info = "lm.info",
            CodeBg = "lm.codeBg", CodeText = "lm.codeText", Scrim = "lm.scrim", ScrollThumb = "lm.scrollThumb", ScrollThumbHover = "lm.scrollThumbHover",
            BgSoft = "lm.bgSoft", BgSunken = "lm.bgSunken", BgActive = "lm.bgActive", AccentHover = "lm.accentHover",
            UiFont = "lm.uiFont", MonoFont = "lm.monoFont", ContentFont = "lm.contentFont", ZoomTransform = "lm.zoom";
    }

    public static readonly Observable Changed = new();
    public static bool Dark;
    /// <summary>主题设置：system / light / dark</summary>
    public static string Mode = "system";
    /// <summary>强调色：blue / green / purple / orange / pink / lemon / graphite（同网页版）</summary>
    public static string AccentName = "blue";
    /// <summary>界面密度：compact / default / comfortable（§14.3 侧栏行高 26 / 28 / 30）</summary>
    /// <summary>界面密度，取值同核心 client.json（compact | comfortable | spacious，缺省 comfortable = 标准）</summary>
    public static string Density = "comfortable";
    /// <summary>正文字体：default / serif / mono</summary>
    public static string ContentFontName = "default";
    /// <summary>系统「减少动态效果」或设置里关掉动画</summary>
    public static bool ReduceMotion;

    public static Color Bg, BgElev, BgSoft, BgSunken, BgHover, BgActive, Text, Text2, Text3, TextInverse, Border, BorderStrong, Overlay,
        Danger, DangerBg, Success, Warning, CodeBg, CodeText, Accent, AccentHover, AccentSoft, AccentText, Info;

    public static Color[] ChartSeries = Array.Empty<Color>();
    private static readonly Dictionary<string, Color> Raw = new(StringComparer.Ordinal);

    public static readonly FontFamily UiFont = new("Segoe UI, Microsoft YaHei UI, Microsoft YaHei, SimSun");
    public static readonly FontFamily SerifFont = new("Georgia, SimSun, Songti SC, serif");
    public static readonly FontFamily MonoFont = new("Cascadia Mono, Consolas, Microsoft YaHei UI, Microsoft YaHei, SimSun");
    public static FontFamily ContentFont => ContentFontName switch { "serif" => SerifFont, "mono" => MonoFont, _ => UiFont };

    /// <summary>界面字号（§14.3：界面 14，紧凑 13，宽松 14.5）</summary>
    public static double UiSize => Density switch { "compact" => 13, "spacious" => 14.5, _ => 14 };
    /// <summary>正文字号（§14.3：16，小号 14；密度跟网页版一致）</summary>
    public static double ContentSize => Density switch { "compact" => 15, "spacious" => 17, _ => 16 };
    /// <summary>侧栏行高</summary>
    public static double RowHeight => Density switch { "compact" => 26, "spacious" => 30, _ => 28 };
    public static double Zoom = 1;

    // ---------- 间距、圆角表（§14.3，三端同一份） ----------
    public const double RailWidth = 52, SidebarWidth = 240, SidebarMin = 200, SidebarMax = 480, RightPanelWidth = 320;
    public const double ContentWidth = 708, FullWidthPadding = 96, TitleSize = 40, TitleTop = 80, TitleTopWithCover = 30, PageIconSize = 78;
    public const double H1 = 30, H2 = 24, H3 = 20, BodyLineHeight = 1.5, HeadingLineHeight = 1.3;
    public const double BlockPadY = 3, BlockGap = 2, HandleWidth = 18, HandleHeight = 24, HandleOffset = -24;
    public const double RadiusXs = 3, RadiusS = 4, RadiusM = 6, RadiusL = 10, MenuItemHeight = 28, TreeIndent = 12, TreeRowPad = 8, TreeRowRadius = 5;
    /// <summary>650 字重：Segoe UI 有 Semibold（600），没有 650，按 §14.3 用 600</summary>
    public static readonly FontWeight HeadingWeight = FontWeights.SemiBold;

    public static bool SystemIsDark()
    {
        try
        {
            using var k = Registry.CurrentUser.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize");
            if (k?.GetValue("AppsUseLightTheme") is int v) return v == 0;
        }
        catch { }
        return false;
    }

    /// <summary>系统「显示动画」关闭时（设置 → 辅助功能 → 视觉效果 → 动画效果）</summary>
    public static bool SystemReduceMotion()
    {
        try { return !SystemParameters.ClientAreaAnimation; }
        catch { return false; }
    }

    public static bool EffectiveDark(string mode) => mode switch { "dark" => true, "light" => false, _ => SystemIsDark() };

    public static string ThemeName => Dark ? "dark" : "light";

    /// <summary>动画时长（减少动态效果时为 0）</summary>
    public static Duration Anim(int ms) => ReduceMotion ? new Duration(TimeSpan.Zero) : new Duration(TimeSpan.FromMilliseconds(ms));

    // ---------- tokens.css 兜底值（核心颜色表缺键时） ----------

    private static readonly Dictionary<string, (string Light, string Dark)> Fallback = new(StringComparer.Ordinal)
    {
        ["bg"] = ("#ffffff", "#191919"), ["bg-elev"] = ("#ffffff", "#252525"), ["bg-soft"] = ("#f8f8f7", "#202020"), ["bg-sunken"] = ("#f2f1ee", "#161616"),
        ["bg-hover"] = ("#37352f0f", "#ffffff0e"), ["bg-active"] = ("#37352f1a", "#ffffff17"),
        ["text"] = ("#2b2b2a", "#e6e6e3"), ["text-2"] = ("#64635f", "#a3a29e"), ["text-3"] = ("#9a9994", "#73726e"), ["text-inverse"] = ("#ffffff", "#191919"),
        ["border"] = ("#37352f1a", "#ffffff17"), ["border-strong"] = ("#37352f2e", "#ffffff29"), ["overlay"] = ("#0f0f0f61", "#0000008c"),
        ["danger"] = ("#d44c47", "#e66a64"), ["danger-bg"] = ("#d44c471a", "#e66a6424"), ["success"] = ("#2f8a5b", "#4fb37f"), ["warning"] = ("#c27c0e", "#e0a53a"),
        ["code-bg"] = ("#87837824", "#87837833"), ["code-text"] = ("#c4554d", "#e8837b"),
        ["c-gray"] = ("#787774", "#9b9b9b"), ["c-brown"] = ("#9f6b53", "#ba856f"), ["c-orange"] = ("#d9730d", "#c77d48"), ["c-yellow"] = ("#cb912f", "#ca9849"),
        ["c-green"] = ("#448361", "#529e72"), ["c-blue"] = ("#337ea9", "#5e87c9"), ["c-purple"] = ("#9065b0", "#9d68d3"), ["c-pink"] = ("#c14c8a", "#d15796"), ["c-red"] = ("#d44c47", "#df5452"),
        ["cb-gray"] = ("#f1f1ef", "#2f2f2f"), ["cb-brown"] = ("#f4eeee", "#4a3229"), ["cb-orange"] = ("#fbecdd", "#5c3b23"), ["cb-yellow"] = ("#fbf3db", "#56452f"),
        ["cb-green"] = ("#edf3ec", "#243d30"), ["cb-blue"] = ("#e7f3f8", "#143a4e"), ["cb-purple"] = ("#f4f0f7", "#3c2d49"), ["cb-pink"] = ("#f9eef3", "#4e2c3c"), ["cb-red"] = ("#fdebec", "#522e2a"),
    };

    private static readonly Dictionary<string, (string Accent, string Hover)> Accents = new(StringComparer.Ordinal)
    {
        ["blue"] = ("#2f6fde", "#2a62c4"), ["green"] = ("#2f8a5b", "#287a50"), ["purple"] = ("#7b5bd6", "#6c4ec4"), ["orange"] = ("#d9730d", "#c2660b"),
        ["pink"] = ("#c94f8b", "#b4457c"), ["lemon"] = ("#b59a12", "#9f870f"), ["graphite"] = ("#4a4a48", "#3a3a38"),
    };

    public static IReadOnlyList<string> AccentNames => Accents.Keys.ToList();
    public static Color AccentPreview(string name) => Colors2.Parse(Accents.TryGetValue(name, out var a) ? a.Accent : "#2f6fde");

    /// <summary>9 种文字色 / 背景色名（与网页版 COLORS 一致）</summary>
    public static readonly string[] ColorNames = { "gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red" };

    /// <summary>核心颜色表 → 界面颜色。palette 的键允许是 bg-soft / bg_soft / bgSoft，也允许按 light/dark、accents 嵌套。</summary>
    public static void Apply(JObj? palette, bool dark)
    {
        Dark = dark;
        Raw.Clear();
        if (palette != null) Flatten(palette, "");
        Color P(string key)
        {
            if (Lookup(key) is { } c) return c;
            var f = Fallback.TryGetValue(key, out var v) ? (dark ? v.Dark : v.Light) : "#ff00ff";
            return Colors2.Parse(f);
        }
        Bg = P("bg");
        BgElev = P("bg-elev");
        BgSoft = P("bg-soft");
        BgSunken = P("bg-sunken");
        BgHover = P("bg-hover");
        BgActive = P("bg-active");
        Text = P("text");
        Text2 = P("text-2");
        Text3 = P("text-3");
        TextInverse = P("text-inverse");
        Border = P("border");
        BorderStrong = P("border-strong");
        Overlay = P("overlay");
        Danger = P("danger");
        DangerBg = P("danger-bg");
        Success = P("success");
        Warning = P("warning");
        CodeBg = P("code-bg");
        CodeText = P("code-text");
        var acc = Accents.TryGetValue(AccentName, out var a) ? a : Accents["blue"];
        if (AccentName == "graphite" && dark) acc = ("#c9c9c5", "#e0e0dc");
        Accent = Lookup("accent") ?? Colors2.Parse(acc.Accent);
        AccentHover = Lookup("accent-hover") ?? Colors2.Parse(acc.Hover);
        AccentSoft = Lookup("accent-soft") ?? Colors2.WithAlpha(Accent, AccentName == "lemon" ? 0.15 : 0.12);
        AccentText = Colors2.Luma(Accent) > 0.62 ? Color.FromRgb(0x19, 0x19, 0x19) : Colors.White;
        Info = Accent;

        var series = new List<Color>();
        if (palette?["chart.series"] is JArr arr) series.AddRange(arr.Select(x => Colors2.Parse(Json.AsString(x))));
        else if (palette?.Obj("chart")?.Arr("series") is { } arr2) series.AddRange(arr2.Select(x => Colors2.Parse(Json.AsString(x))));
        if (series.Count == 0) series.AddRange(new[] { "#5470c6", "#91cc75", "#fac858", "#ee6666", "#73c0de", "#3ba272", "#fc8452", "#9a60b4", "#ea7ccc" }.Select(x => Colors2.Parse(x)));
        ChartSeries = series.ToArray();
        PenCache.Clear();
        UpdateResources();
        Changed.Notify();
    }

    private static Color? Lookup(string key)
    {
        if (Raw.TryGetValue(key, out var c)) return c;
        var under = key.Replace('-', '_');
        if (Raw.TryGetValue(under, out c)) return c;
        var camel = string.Concat(key.Split('-').Select((s, i) => i == 0 || s.Length == 0 ? s : char.ToUpperInvariant(s[0]) + s.Substring(1)));
        if (Raw.TryGetValue(camel, out c)) return c;
        return null;
    }

    private static void Flatten(JObj o, string prefix)
    {
        foreach (var kv in o)
        {
            var k = prefix + kv.Key;
            switch (kv.Value)
            {
                case string s when s.Length > 0 && (s[0] == '#' || s.StartsWith("rgb", StringComparison.OrdinalIgnoreCase)):
                    Raw[k] = Colors2.Parse(s);
                    // 嵌套的 tokens / colors 一层直接用叶子键（{"tokens": {"bg": …}}）
                    if (prefix.Length > 0 && !Raw.ContainsKey(kv.Key)) Raw[kv.Key] = Raw[k];
                    break;
                case JObj child: Flatten(child, k + "."); break;
            }
        }
    }

    /// <summary>文字色名（gray、red…）→ 颜色；背景色名（gray_background）→ 背景色</summary>
    public static Color? NamedColor(string? name)
    {
        if (string.IsNullOrEmpty(name) || name == "default") return null;
        var n = name!;
        if (n.StartsWith("#", StringComparison.Ordinal)) return Colors2.Parse(n);
        var bg = n.EndsWith("_background", StringComparison.Ordinal);
        if (bg) n = n.Substring(0, n.Length - "_background".Length);
        var key = (bg ? "cb-" : "c-") + n;
        if (Lookup(key) is { } c) return c;
        return Fallback.TryGetValue(key, out var v) ? Colors2.Parse(Dark ? v.Dark : v.Light) : null;
    }

    /// <summary>行内高亮色（mark color=yellow）用背景色</summary>
    public static Color HighlightColor(string? name) => NamedColor(string.IsNullOrEmpty(name) ? "yellow_background" : name!.EndsWith("_background", StringComparison.Ordinal) ? name : name + "_background") ?? Colors2.Parse(Dark ? "#56452f" : "#fbf3db");

    /// <summary>代码着色（code.tokens 的 8 类，§12.6；颜色在调色板 syntax.* 里，没有时用网页版 hljs 配色）</summary>
    public static Color Syntax(string type)
    {
        if (Raw.TryGetValue("syntax." + type, out var c)) return c;
        return type switch
        {
            "keyword" => Dark ? Colors2.Parse("#c678dd") : Colors2.Parse("#a626a4"),
            "function" => Dark ? Colors2.Parse("#61afef") : Colors2.Parse("#4078f2"),
            "type" => Dark ? Colors2.Parse("#e5c07b") : Colors2.Parse("#c18401"),
            "string" => Dark ? Colors2.Parse("#98c379") : Colors2.Parse("#50a14f"),
            "number" => Dark ? Colors2.Parse("#d19a66") : Colors2.Parse("#986801"),
            "comment" => Dark ? Colors2.Parse("#7f848e") : Colors2.Parse("#a0a1a7"),
            "operator" => Dark ? Colors2.Parse("#56b6c2") : Colors2.Parse("#0184bc"),
            "punct" => Text2,
            _ => Text,
        };
    }

    public static Color Named(string key, Color def) => Lookup(key) ?? def;

    // ---------- 画刷缓存 ----------

    private static readonly Dictionary<Color, SolidColorBrush> BrushCache = new();
    private static readonly Dictionary<(Brush, double), Pen> PenCache = new();

    public static SolidColorBrush BrushOf(Color c)
    {
        if (BrushCache.TryGetValue(c, out var b)) return b;
        b = new SolidColorBrush(c);
        b.Freeze();
        if (BrushCache.Count > 4000) BrushCache.Clear();
        BrushCache[c] = b;
        return b;
    }

    public static Pen PenOf(Color c, double w)
    {
        var p = new Pen(BrushOf(c), w);
        p.Freeze();
        return p;
    }

    /// <summary>图标描边（圆头圆角）</summary>
    public static Pen IconPen(Brush b, double w)
    {
        if (PenCache.TryGetValue((b, w), out var p)) return p;
        p = new Pen(b, w) { StartLineCap = PenLineCap.Round, EndLineCap = PenLineCap.Round, LineJoin = PenLineJoin.Round };
        p.Freeze();
        if (PenCache.Count > 2000) PenCache.Clear();
        PenCache[(b, w)] = p;
        return p;
    }

    /// <summary>把颜色写进应用资源（DynamicResource / SetResourceReference 自动更新）</summary>
    public static void UpdateResources()
    {
        var app = Application.Current;
        if (app == null) return;
        var r = app.Resources;
        void S(string k, Color c) => r[k] = BrushOf(c);
        S(K.Bg, Bg);
        S(K.BgAlt, BgSoft);
        S(K.BgSoft, BgSoft);
        S(K.BgSunken, BgSunken);
        S(K.Chrome, BgSoft);
        S(K.Elevated, BgElev);
        S(K.Input, Dark ? BgElev : Bg);
        S(K.Text, Text);
        S(K.Text2, Text2);
        S(K.Text3, Text3);
        S(K.Border, Border);
        S(K.BorderStrong, BorderStrong);
        S(K.Hover, BgHover);
        S(K.Pressed, BgActive);
        S(K.BgActive, BgActive);
        S(K.Selection, Colors2.WithAlpha(Accent, Dark ? 0.32 : 0.22));
        S(K.SelectionText, Text);
        S(K.Accent, Accent);
        S(K.AccentHover, AccentHover);
        S(K.AccentText, AccentText);
        S(K.AccentSoft, AccentSoft);
        S(K.Focus, Colors2.WithAlpha(Accent, 0.6));
        S(K.Danger, Danger);
        S(K.DangerSoft, DangerBg);
        S(K.Warning, Warning);
        S(K.WarningSoft, Colors2.WithAlpha(Warning, Dark ? 0.16 : 0.12));
        S(K.Success, Success);
        S(K.Info, Info);
        S(K.CodeBg, CodeBg);
        S(K.CodeText, CodeText);
        S(K.Scrim, Overlay);
        S(K.ScrollThumb, Colors2.WithAlpha(Text, Dark ? 0.2 : 0.18));
        S(K.ScrollThumbHover, Colors2.WithAlpha(Text, Dark ? 0.34 : 0.32));
        r[K.UiFont] = UiFont;
        r[K.MonoFont] = MonoFont;
        r[K.ContentFont] = ContentFont;
        var z = new ScaleTransform(Zoom, Zoom);
        z.Freeze();
        r[K.ZoomTransform] = z;
    }

    // ---------- 窗口外框：深色标题栏、Windows 11 圆角 ----------

    public static void ApplyWindowFrame(Window w)
    {
        try
        {
            var hwnd = new WindowInteropHelper(w).Handle;
            if (hwnd == IntPtr.Zero) return;
            var dark = Dark ? 1 : 0;
            // DWMWA_USE_IMMERSIVE_DARK_MODE：Windows 10 20H1 起是 20，更早的 1809/1903 是 19
            if (DwmSetWindowAttribute(hwnd, 20, ref dark, sizeof(int)) != 0) DwmSetWindowAttribute(hwnd, 19, ref dark, sizeof(int));
            var round = 2; // DWMWA_WINDOW_CORNER_PREFERENCE = DWMWCP_ROUND（Windows 11）
            DwmSetWindowAttribute(hwnd, 33, ref round, sizeof(int));
            var b = Colors2.Over(Border, Bg);
            var colorRef = b.R | (b.G << 8) | (b.B << 16);
            DwmSetWindowAttribute(hwnd, 34, ref colorRef, sizeof(int));
        }
        catch { }
    }

    [DllImport("dwmapi.dll", PreserveSig = true)]
    private static extern int DwmSetWindowAttribute(IntPtr hwnd, int attr, ref int value, int size);
}
