using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Shell;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>最左竖条（52 px，同网页版 Rail）：标志、智能体开关、快速切换、图谱、日记、侧栏开关；底部设置与用户菜单</summary>
internal sealed class Rail : Border
{
    private readonly MainWindow main;
    private readonly Btn agentBtn;
    private readonly Btn sideBtn;
    private readonly Region avatar;

    public Rail(MainWindow main)
    {
        this.main = main;
        SetResourceReference(BackgroundProperty, TK.BgSoft);
        BorderThickness = new Thickness(0, 0, 1, 0);
        SetResourceReference(BorderBrushProperty, TK.Border);
        var logo = new Btn { Width = 34, Height = 34, CornerRadius = new CornerRadius(8), Child = new Image { Source = AppIcon.Image, Width = 22, Height = 22 }, Margin = new Thickness(0, 0, 0, 8) };
        K.Tip(logo, L.IsZh ? "柠檬笔记" : "Lemon Note");
        logo.Click += () => main.Workbench.NewTab();
        agentBtn = new Btn { Width = 34, Height = 34, CornerRadius = new CornerRadius(9), BorderThickness = new Thickness(1), Child = K.Icon("assistant", 20), Margin = new Thickness(0, 0, 0, 6) };
        K.Tip(agentBtn, L.T("nav.assistant") + " (Ctrl+J)");
        agentBtn.Click += main.ToggleAgent;
        sideBtn = K.IconButton("sidebar", L.T("nav.collapse") + " (Ctrl+\\)", main.ToggleSidebar, 18, 34);
        avatar = new Region(BuildAvatar).On(Workspaces.ActiveChanged, Workspaces.Changed);
        var col = new StackPanel { HorizontalAlignment = HorizontalAlignment.Center, Margin = new Thickness(0, 10, 0, 12) };
        foreach (var e in new UIElement[]
        {
            logo, agentBtn,
            K.Margin(K.IconButton("search", L.T("win.cmd.quickSwitch") + " (Ctrl+O)", QuickSwitcher.Show, 18, 34), 0, 0, 0, 6),
            K.Margin(K.IconButton("calendar", L.T("win.daily.today"), () => Ui.Run(() => Daily.OpenToday()), 18, 34), 0, 0, 0, 6),
            K.Margin(K.IconButton("graph", L.T("win.graph.title") + " (Ctrl+G)", () => main.Workbench.OpenGraph(), 18, 34), 0, 0, 0, 6),
            K.Margin(sideBtn, 0, 0, 0, 6),
        }) col.Children.Add(e);
        var bottom = new StackPanel { HorizontalAlignment = HorizontalAlignment.Center, VerticalAlignment = VerticalAlignment.Bottom, Margin = new Thickness(0, 0, 0, 12) };
        bottom.Children.Add(K.Margin(K.IconButton("settings", L.T("nav.settings") + " (Ctrl+,)", () => SettingsWindow.Open(""), 18, 34), 0, 0, 0, 8));
        bottom.Children.Add(avatar);
        var g = new Grid();
        g.Children.Add(col);
        g.Children.Add(bottom);
        Child = g;
        Theme.Changed.Watch(this, UpdateAgentLook);
        UpdateAgentLook();
        Loaded += (_, _) => UpdateAgentLook();
        IsVisibleChanged += (_, _) => UpdateAgentLook();
    }

    public void UpdateAgentLook()
    {
        var on = main.AgentVisible;
        agentBtn.NormalKey = on ? TK.Accent : TK.Bg;
        agentBtn.HoverKey = on ? TK.Accent : TK.Bg;
        agentBtn.BorderKey = on ? TK.Accent : TK.BorderStrong;
        agentBtn.HoverBorderKey = TK.Accent;
        agentBtn.SetResourceReference(TextElement2.ForegroundProperty, on ? TK.AccentText : TK.Text2);
        agentBtn.UpdateLook();
        sideBtn.Active = main.SidebarVisible;
    }

    private UIElement BuildAvatar()
    {
        var store = Workspaces.ActiveStore;
        var me = store?.Me;
        var name = me?.Str("display_name") ?? Environment.UserName;
        var circle = new Border { Width = 28, Height = 28, CornerRadius = new CornerRadius(14), Child = K.Center(K.Text(name.Length > 0 ? name.Substring(0, 1).ToUpperInvariant() : "?", 13, TK.Accent, FontWeights.SemiBold)) };
        circle.SetResourceReference(Border.BackgroundProperty, TK.AccentSoft);
        var b = new Btn { Child = circle, CornerRadius = new CornerRadius(14), Padding = new Thickness(0) };
        K.Tip(b, name);
        b.Click += () => K.ShowMenuBelow(b, new MenuSpec?[]
        {
            MenuSpec.Head(name),
            new(L.T("settings.account"), () => SettingsWindow.Open("account"), "user"),
            new(L.T("settings.appearance"), () => SettingsWindow.Open("appearance"), "palette"),
            Workspaces.Active?.IsServer == true && store?.LoggedIn == true ? MenuSpec.Sep : null,
            Workspaces.Active?.IsServer == true && store?.LoggedIn == true ? new(L.T("win.auth.logout"), () => Ui.Run(() => WorkspaceActions.Logout(Workspaces.ActiveId)), "logout") : null,
        });
        return b;
    }
}

/// <summary>
/// 页面图标（同网页版 lib/pageIcon.ts）：空 → 默认（页面 / 数据库）；icon:名字[/颜色] 或 lucide:名字 → 核心图标；file:附件 → 图片；其余是字符（含表情）。
/// </summary>
internal static class PageIcon
{
    public static FrameworkElement Make(string? icon, string kind, double size)
    {
        var s = icon ?? "";
        if (s.Length == 0) return K.Icon(kind == "database" ? "database" : "page", size, TK.Text2);
        if (s.StartsWith("icon:", StringComparison.Ordinal) || s.StartsWith("lucide:", StringComparison.Ordinal))
        {
            var body = s.Substring(s.IndexOf(':') + 1);
            var parts = body.Split('/');
            var iv = K.Icon(parts[0], size, TK.Text2);
            if (parts.Length > 1 && Theme.NamedColor(parts[1]) is { } c) iv.Foreground = Theme.BrushOf(c);
            return iv;
        }
        if (s.StartsWith("file:", StringComparison.Ordinal) || s.StartsWith("http", StringComparison.Ordinal))
        {
            var img = new Image { Width = size, Height = size, Stretch = Stretch.UniformToFill };
            ImageLoader.Load(img, Workspaces.ActiveId, s, (int)Math.Ceiling(size * 2));
            return new Border { Width = size, Height = size, CornerRadius = new CornerRadius(3), ClipToBounds = true, Child = img };
        }
        var t = new TextBlock { Text = s, FontSize = size * 0.86, VerticalAlignment = VerticalAlignment.Center, HorizontalAlignment = HorizontalAlignment.Center, TextAlignment = TextAlignment.Center };
        t.SetResourceReference(TextBlock.FontFamilyProperty, TK.UiFont);
        TextOptions.SetTextRenderingMode(t, TextRenderingMode.Grayscale);
        return new Border { Width = size, Height = size, Child = t };
    }
}

/// <summary>文件类型图标（按扩展名，核心图标集里的 file-* 没有时用通用图标）</summary>
internal static class FileIcons
{
    public static string For(string name)
    {
        var ext = IOPath.GetExtension(name ?? "").ToLowerInvariant().TrimStart('.');
        var specific = "file-" + ext;
        if (ext.Length > 0 && IconSet.Has(specific)) return specific;
        return ext switch
        {
            "png" or "jpg" or "jpeg" or "gif" or "webp" or "bmp" or "svg" or "ico" or "tif" or "tiff" or "heic" => "image",
            "mp4" or "mov" or "mkv" or "avi" or "webm" or "wmv" => "video",
            "mp3" or "wav" or "flac" or "m4a" or "aac" or "ogg" or "wma" => "audio",
            "zip" or "rar" or "7z" or "tar" or "gz" or "tgz" or "bz2" or "xz" => "archive",
            "md" or "markdown" => "markdown",
            "txt" or "log" or "csv" or "json" or "xml" or "yaml" or "yml" or "toml" or "ini" => "page",
            "js" or "ts" or "go" or "py" or "cs" or "java" or "c" or "cpp" or "h" or "rs" or "swift" or "kt" or "sh" or "sql" or "html" or "css" => "code",
            _ => "paperclip",
        };
    }
}

/// <summary>
/// 图片按显示尺寸解码（§14.8：不解码原图到内存）：本机路径直接读，file:附件 id 先 api.download 取到本机再读；DecodePixelWidth 限制解码尺寸。
/// 位图缓存 LRU 总量 ≤ 64 MB，按「来源 + 解码宽度」缓存；页面关闭时调用 ReleaseOwner 立即释放该页面用的位图。
/// </summary>
internal static class ImageLoader
{
    private sealed class Entry
    {
        public string Key = "";
        public BitmapSource Bitmap = null!;
        public long Bytes;
        public readonly HashSet<object> Owners = new();
    }

    private static readonly LinkedList<Entry> Lru = new();
    private static readonly Dictionary<string, LinkedListNode<Entry>> Map = new(StringComparer.Ordinal);
    private static long total;
    public const long Limit = 64L * 1024 * 1024;

    public static long TotalBytes => total;
    public static int Count => Map.Count;

    /// <summary>不属于某个页面的小图（页面图标、头像）：只按 LRU 淘汰。不能拿控件本身当所有者，否则缓存会拖住整棵视图树。</summary>
    public static readonly object Shared = new();

    /// <summary>src：本机路径、file:附件 id、lemon://file/附件 id、http(s) 地址（只用于用户点开的外部图片，不自动联网下载）</summary>
    public static void Load(Image target, string ws, string src, int decodeWidth, object? owner = null)
    {
        var weak = new WeakReference<Image>(target);
        Ui.Run(async () =>
        {
            var bmp = await Get(ws, src, decodeWidth, owner ?? Shared);
            if (bmp != null && weak.TryGetTarget(out var img)) img.Source = bmp;
        });
    }

    public static async Task<BitmapSource?> Get(string ws, string src, int decodeWidth, object owner)
    {
        decodeWidth = Math.Max(16, Math.Min(4096, decodeWidth));
        var key = src + "@" + decodeWidth;
        if (Map.TryGetValue(key, out var node))
        {
            Lru.Remove(node);
            Lru.AddFirst(node);
            node.Value.Owners.Add(owner);
            return node.Value.Bitmap;
        }
        string? path = null;
        try { path = await LocalPath(ws, src); }
        catch (Exception e) { Log.Info("取图片失败：" + e.Message); }
        if (path == null || !System.IO.File.Exists(path)) return null;
        BitmapSource? bmp = null;
        await Task.Run(() =>
        {
            try
            {
                var bi = new BitmapImage();
                bi.BeginInit();
                bi.CacheOption = BitmapCacheOption.OnLoad;
                bi.CreateOptions = BitmapCreateOptions.IgnoreColorProfile;
                bi.UriSource = new Uri(path);
                bi.DecodePixelWidth = decodeWidth;
                bi.EndInit();
                bi.Freeze();
                bmp = bi;
            }
            catch (Exception e) { Log.Info("解码图片失败：" + e.Message); }
        });
        if (bmp == null) return null;
        var bytes = (long)bmp.PixelWidth * bmp.PixelHeight * 4;
        var entry = new Entry { Key = key, Bitmap = bmp, Bytes = bytes };
        entry.Owners.Add(owner);
        Map[key] = Lru.AddFirst(entry);
        total += bytes;
        ResourceCounter.Add("bitmap");
        ResourceCounter.Add("bitmap_bytes", bytes);
        Trim();
        return bmp;
    }

    private static readonly Dictionary<string, string> Downloaded = new(StringComparer.Ordinal);

    /// <summary>附件取到本机的路径（副本里已有就直接给，§4.2 api.download）</summary>
    public static async Task<string?> LocalPath(string ws, string src)
    {
        if (src.StartsWith("lemon://file/", StringComparison.Ordinal)) src = "file:" + src.Substring("lemon://file/".Length);
        if (src.StartsWith("/api/files/", StringComparison.Ordinal)) src = "file:" + src.Substring("/api/files/".Length);
        if (src.StartsWith("file:", StringComparison.Ordinal))
        {
            var id = src.Substring(5);
            var cacheKey = ws + "/" + id;
            if (Downloaded.TryGetValue(cacheKey, out var p) && System.IO.File.Exists(p)) return p;
            var r = await Core.Obj("api.download", Json.O("ws", ws, "file_id", id));
            p = r.Str("path");
            if (p.Length > 0) Downloaded[cacheKey] = p;
            return p.Length > 0 ? p : null;
        }
        if (src.StartsWith("http", StringComparison.OrdinalIgnoreCase)) return null;
        return src;
    }

    private static void Trim()
    {
        while (total > Limit && Lru.Last is { } last)
        {
            Lru.RemoveLast();
            Map.Remove(last.Value.Key);
            Drop(last.Value);
        }
    }

    private static void Drop(Entry e)
    {
        total -= e.Bytes;
        ResourceCounter.Remove("bitmap");
        ResourceCounter.Remove("bitmap_bytes", e.Bytes);
    }

    /// <summary>页面关闭：释放只被它用的位图（§14.8 离开页面立即释放该页面的位图）</summary>
    public static void ReleaseOwner(object owner)
    {
        foreach (var n in Map.Values.ToList())
        {
            if (!n.Value.Owners.Remove(owner) || n.Value.Owners.Count > 0) continue;
            Lru.Remove(n);
            Map.Remove(n.Value.Key);
            Drop(n.Value);
        }
    }
}
