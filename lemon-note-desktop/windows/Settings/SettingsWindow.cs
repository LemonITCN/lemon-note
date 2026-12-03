using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 一页设置在显示期间持有的资源（订阅、定时器、子窗口回调）：切到别的页或关窗时全部释放（§14.8）。
/// </summary>
internal sealed class SettingsScope : IDisposable
{
    private readonly List<IDisposable> items = new();
    private readonly List<DispatcherTimer> timers = new();
    private readonly List<Action> onDispose = new();
    public bool Disposed { get; private set; }

    public T Track<T>(T d) where T : IDisposable
    {
        if (Disposed) d.Dispose();
        else items.Add(d);
        return d;
    }

    /// <summary>延时一次（页面释放时自动停）</summary>
    public DispatcherTimer After(int ms, Action a)
    {
        var t = Ui.After(ms, () => { if (!Disposed) a(); });
        timers.Add(t);
        ResourceCounter.Add("timer");
        return t;
    }

    public DispatcherTimer Every(int ms, Action a)
    {
        var t = Ui.Every(ms, () => { if (!Disposed) a(); });
        timers.Add(t);
        ResourceCounter.Add("timer");
        return t;
    }

    public void OnDispose(Action a) => onDispose.Add(a);

    public void Dispose()
    {
        if (Disposed) return;
        Disposed = true;
        foreach (var t in timers)
        {
            t.Stop();
            ResourceCounter.Remove("timer");
        }
        timers.Clear();
        foreach (var d in items)
        {
            try { d.Dispose(); }
            catch (Exception e) { Log.Error("释放设置页资源出错：" + e.Message); }
        }
        items.Clear();
        foreach (var a in onDispose)
        {
            try { a(); }
            catch (Exception e) { Log.Error("释放设置页资源出错：" + e.Message); }
        }
        onDispose.Clear();
    }
}

/// <summary>
/// 设置窗口（docs/desktop.md §14.2 最后一段）：独立原生窗口，左侧分类列表 + 右侧内容（Notion 设置弹窗的样式），单实例；
/// 再次 Open 切到对应分类并激活。分类按当前工作区决定：本地仓库免登录（没有安全、访问令牌、空间），有文件与链接、本机 MCP、模型；
/// 服务器工作区有账号安全、访问令牌、空间、同步；连服务器且是管理员时另有系统管理一组（与网页版设置中心逐项一致）。
/// </summary>
internal sealed class SettingsWindow : Dialog
{
    private static SettingsWindow? open;
    private string page;
    private readonly Region nav;
    private readonly Border body = new();
    private SettingsScope? scope;
    /// <summary>快捷键页正在录制的命令（窗口按键交给它）</summary>
    internal Action<KeyEventArgs>? KeyCapture;

    private sealed record Entry(string Id, string Label, string Icon, string Group);

    public static void Open(string section)
    {
        if (open != null)
        {
            open.Go(section);
            if (open.WindowState == WindowState.Minimized) open.WindowState = WindowState.Normal;
            open.Activate();
            return;
        }
        var w = new SettingsWindow(section);
        open = w;
        w.Show();
        w.Activate();
    }

    /// <summary>当前打开的设置窗口（外观改了时刷新等）</summary>
    public static SettingsWindow? Current => open;

    private SettingsWindow(string section) : base(L.T("settings.title"), 1000, 700, resizable: true)
    {
        page = section;
        MinWidth = 760;
        MinHeight = 480;
        ShowInTaskbar = true;
        HideFooter();
        Body.Padding = new Thickness(0);
        nav = new Region(BuildNav);
        nav.Width = 232;
        nav.BorderThickness = new Thickness(0, 0, 1, 0);
        nav.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        nav.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
        var g = new Grid();
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        g.Children.Add(nav);
        Grid.SetColumn(body, 1);
        g.Children.Add(body);
        SetBody(K.Box(g, null, 0, TK.Border, null, new Thickness(0, 1, 0, 0)));
        Workspaces.Changed.Watch(this, () => nav.Invalidate());
        Workspaces.ActiveChanged.Watch(this, () => Go(page));
        L.Changed.Watch(this, () => Go(page));
        PreviewKeyDown += OnPreviewKey;
        Closed += OnClosedCleanup;
        Go(section);
    }

    private void OnPreviewKey(object sender, KeyEventArgs e)
    {
        if (KeyCapture == null) return;
        e.Handled = true;
        KeyCapture(e);
    }

    private void OnClosedCleanup(object? sender, EventArgs e)
    {
        scope?.Dispose();
        scope = null;
        KeyCapture = null;
        Workspaces.Changed.Unwatch(this);
        Workspaces.ActiveChanged.Unwatch(this);
        L.Changed.Unwatch(this);
        PreviewKeyDown -= OnPreviewKey;
        Closed -= OnClosedCleanup;
        if (ReferenceEquals(open, this)) open = null;
    }

    // ================= 分类 =================

    private static WsStore? Store => Workspaces.ActiveStore;
    private static Workspace? Ws => Workspaces.Active;
    private static bool IsServer => Ws?.IsServer == true;
    private static bool LoggedIn => Store?.LoggedIn == true;
    /// <summary>有本机文件投影（§6.7：本地仓库与云端工作区的完整副本都有仓库设置）</summary>
    private static bool HasVaultSettings => Ws != null && (Ws.IsVault || Ws.CacheMode == "full" || Ws.Hosted);

    private List<Entry> Entries()
    {
        var list = new List<Entry>();
        var me = Store?.Me?.Str("display_name") is { Length: > 0 } n ? n : L.T("settings.account");
        list.Add(new("account", "settings.account", "user", me));
        if (IsServer && LoggedIn)
        {
            list.Add(new("security", "settings.security", "shield", me));
            list.Add(new("tokens", "settings.tokens", "key", me));
        }
        list.Add(new("appearance", "settings.appearance", "palette", me));
        list.Add(new("editor", "win.settings.editor", "edit", me));
        list.Add(new("shortcuts", "win.settings.shortcuts", "terminal", me));
        var wsTitle = Ws?.DisplayName ?? L.T("win.settings.workspace");
        if (Ws != null)
        {
            if (HasVaultSettings) list.Add(new("files", "win.settings.files", "folder", wsTitle));
            if (LoggedIn) list.Add(new("daily", "win.settings.daily", "calendar", wsTitle));
            if (LoggedIn) list.Add(new("agent", "settings.agentInstructions", "assistant", wsTitle));
            if (Ws.IsVault && LoggedIn) list.Add(new("models", "win.settings.models", "sparkle", wsTitle));
            if (IsServer && LoggedIn) list.Add(new("spaces", "settings.spaces", "users", wsTitle));
        }
        list.Add(new("workspace", "win.settings.workspaces", "server", L.T("win.settings.group.app")));
        if (Workspaces.Items.Any(w => w.IsServer || w.Hosted)) list.Add(new("sync", "win.settings.sync", "cloud", L.T("win.settings.group.app")));
        if (Workspaces.Items.Any(w => w.IsVault)) list.Add(new("mcp", "win.settings.mcp", "plug", L.T("win.settings.group.app")));
        if (IsServer && LoggedIn && Store?.IsAdmin == true)
        {
            var adm = L.T("settings.admin");
            list.Add(new("users", "settings.users", "users", adm));
            list.Add(new("system", "settings.system", "settings", adm));
            list.Add(new("models", "settings.ai", "sparkle", adm));
            list.Add(new("backup", "settings.backup", "cloud-up", adm));
            list.Add(new("audit", "settings.audit", "history", adm));
            list.Add(new("status", "settings.status", "server", adm));
        }
        list.Add(new("about", "win.settings.about", "info", L.T("win.settings.group.app")));
        return list;
    }

    private UIElement BuildNav()
    {
        var col = new StackPanel { Margin = new Thickness(0, 8, 0, 12) };
        col.Children.Add(K.Margin(K.Text(L.T("settings.title"), 15, TK.Text, FontWeights.SemiBold), 16, 6, 12, 6));
        string? group = null;
        foreach (var e in Entries())
        {
            if (e.Group != group)
            {
                group = e.Group;
                var gt = K.Text(group, 12, TK.Text3, FontWeights.Medium);
                gt.Margin = new Thickness(16, 12, 12, 4);
                col.Children.Add(gt);
            }
            var on = e.Id == page;
            var b = new Btn
            {
                Height = 30, Padding = new Thickness(10, 0, 10, 0), Margin = new Thickness(8, 0, 8, 1), CornerRadius = new CornerRadius(Theme.TreeRowRadius),
                Child = K.Row(9, K.Icon(e.Icon, 16, on ? TK.Text : TK.Text2), K.Text(L.T(e.Label), 14, on ? TK.Text : TK.Text2, on ? FontWeights.Medium : FontWeights.Normal)),
                NormalKey = on ? TK.BgActive : null,
            };
            b.UpdateLook();
            var id = e.Id;
            b.Click += () => Go(id);
            col.Children.Add(b);
        }
        return K.Scroll(col);
    }

    public void Go(string section)
    {
        var entries = Entries();
        page = entries.Any(e => e.Id == section) ? section : entries[0].Id;
        KeyCapture = null;
        scope?.Dispose();
        scope = new SettingsScope();
        nav.Refresh();
        FrameworkElement content;
        try { content = BuildPage(page, scope); }
        catch (Exception e)
        {
            Log.Error("设置页构建出错：" + e);
            content = K.Error(Errors.Text(e));
        }
        var title = entries.FirstOrDefault(x => x.Id == page) is { } en ? L.T(en.Label) : "";
        var col = K.Col(0, K.Margin(K.Text(title, 20, TK.Text, FontWeights.SemiBold), 0, 0, 0, 18), content);
        col.Margin = new Thickness(40, 28, 40, 40);
        col.MaxWidth = 760;
        col.HorizontalAlignment = HorizontalAlignment.Left;
        body.Child = K.Scroll(col);
    }

    private FrameworkElement BuildPage(string id, SettingsScope sc)
    {
        var ws = Workspaces.ActiveId;
        return id switch
        {
            "account" => AccountPages.Account(ws, sc),
            "security" => AccountPages.Security(ws, sc),
            "tokens" => AccountPages.Tokens(ws, sc),
            "appearance" => ClientPages.Appearance(sc),
            "editor" => ClientPages.Editor(sc),
            "shortcuts" => ClientPages.Shortcuts(this, sc),
            "about" => ClientPages.About(sc),
            "files" => WorkspacePages.Files(ws, sc),
            "daily" => WorkspacePages.Daily(ws, sc),
            "agent" => WorkspacePages.Agent(ws, sc),
            "models" => WorkspacePages.Models(ws, sc),
            "workspace" => WorkspacePages.Workspaces(this, sc),
            "sync" => WorkspacePages.Sync(sc),
            "mcp" => WorkspacePages.Mcp(sc),
            "spaces" => WorkspacePages.Spaces(ws, sc),
            "users" => AdminPages.Users(ws, sc),
            "system" => AdminPages.System(ws, sc),
            "backup" => BackupPages.Build(ws, sc),
            "audit" => AdminPages.Audit(ws, sc),
            "status" => AdminPages.Status(ws, sc),
            _ => K.Faint(id),
        };
    }

    /// <summary>重建当前页（保存后刷新列表等）</summary>
    public void Reload() => Go(page);
}

/// <summary>设置页共用的小部件（Notion 设置样式：一节一个标题，行左边说明、右边控件）</summary>
internal static class SK
{
    /// <summary>一节：标题（可带 i 说明）+ 内容</summary>
    public static FrameworkElement Section(string title, string? info, params UIElement?[] content)
    {
        var head = K.Row(6, K.Text(title, 15, TK.Text, FontWeights.SemiBold), info != null ? K.Info(info) : null);
        var line = K.HLine();
        line.Margin = new Thickness(0, 8, 0, 12);
        var col = K.Col(10, new UIElement?[] { K.Col(0, head, line) }.Concat(content).ToArray());
        col.Margin = new Thickness(0, 0, 0, 30);
        return col;
    }

    /// <summary>一行设置：左边名称（与可选的 i 说明、次要说明），右边控件</summary>
    public static FrameworkElement Row(string label, UIElement? control, string? info = null, string? sub = null)
    {
        var g = new Grid { MinHeight = 34 };
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        var left = K.Col(2, K.Row(4, K.Text(label, 14, TK.Text), info != null ? K.Info(info) : null), sub != null ? K.Text(sub, 12.5, TK.Text3, wrap: true) : null);
        left.VerticalAlignment = VerticalAlignment.Center;
        left.Margin = new Thickness(0, 0, 16, 0);
        g.Children.Add(left);
        if (control != null)
        {
            Region.Detach(control);
            if (control is FrameworkElement fe) fe.VerticalAlignment = VerticalAlignment.Center;
            Grid.SetColumn(control, 1);
            g.Children.Add(control);
        }
        return g;
    }

    /// <summary>列表里的一行：左边信息（可多行），右边操作</summary>
    public static Grid ItemRow(UIElement info, params UIElement?[] actions)
    {
        var g = new Grid { MinHeight = 36, Margin = new Thickness(0, 2, 0, 2) };
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        Region.Detach(info);
        if (info is FrameworkElement fi) fi.VerticalAlignment = VerticalAlignment.Center;
        g.Children.Add(info);
        var row = K.Row(6, actions);
        row.VerticalAlignment = VerticalAlignment.Center;
        Grid.SetColumn(row, 1);
        g.Children.Add(row);
        return g;
    }

    /// <summary>上下排的表单项（标题在上，控件在下，占满宽度）</summary>
    public static FrameworkElement Field(string label, UIElement control, string? info = null, bool optional = false)
    {
        var head = K.Row(4, K.Text(label, 13, TK.Text2), optional ? K.Text(L.T("common.optional"), 12, TK.Text3) : null, info != null ? K.Info(info) : null);
        Region.Detach(control);
        return K.Col(5, head, control);
    }

    public static ToggleSwitch Switch(bool value, Action<bool> changed)
    {
        var s = new ToggleSwitch(value);
        s.Changed += changed;
        return s;
    }

    /// <summary>数字输入框（失焦或回车时提交；非数字恢复原值）</summary>
    public static Field Number(double value, Action<double> changed, double min = double.MinValue, double max = double.MaxValue, double width = 96)
    {
        var f = new Field(Json.FormatNumber(value)) { Width = width };
        var last = value;
        void Commit()
        {
            if (double.TryParse(f.Text.Trim(), System.Globalization.NumberStyles.Float, System.Globalization.CultureInfo.InvariantCulture, out var v))
            {
                v = Math.Max(min, Math.Min(max, v));
                f.Text = Json.FormatNumber(v);
                if (v != last)
                {
                    last = v;
                    changed(v);
                }
            }
            else f.Text = Json.FormatNumber(last);
        }
        f.Submitted += Commit;
        f.Box.LostKeyboardFocus += (_, _) => Commit();
        f.Box.PreviewTextInput += (_, e) => e.Handled = !e.Text.All(c => char.IsDigit(c) || c is '.' or '-');
        return f;
    }

    /// <summary>失焦或回车时提交的文本框</summary>
    public static Field Text(string value, Action<string> changed, string placeholder = "", double width = 260, bool mono = false)
    {
        var f = new Field(value, placeholder, mono) { Width = width };
        var last = value;
        void Commit()
        {
            if (f.Text == last) return;
            last = f.Text;
            changed(f.Text);
        }
        f.Submitted += Commit;
        f.Box.LostKeyboardFocus += (_, _) => Commit();
        return f;
    }

    public static TextBox Area(string value, int rows = 6, string placeholder = "")
    {
        var t = new TextBox
        {
            Text = value, AcceptsReturn = true, TextWrapping = TextWrapping.Wrap, MinHeight = rows * 20 + 12, FontSize = 14,
            VerticalContentAlignment = VerticalAlignment.Top, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Padding = new Thickness(6, 5, 6, 5),
        };
        if (placeholder.Length > 0) t.ToolTip = placeholder;
        return t;
    }

    /// <summary>卡片（列表里的一项）</summary>
    public static Border Card(UIElement child, bool dim = false)
    {
        var b = K.Box(child, null, Theme.RadiusM, TK.Border, new Thickness(14, 10, 12, 10));
        if (dim) b.Opacity = 0.6;
        return b;
    }

    public static Border Tag(string text, string fg = TK.Text2) => K.Badge(text, fg, TK.Hover, 11.5);

    /// <summary>二维码（核心 qr.encode 给 {size, bits}：按行从左到右、从上到下每格一位，1 为黑），四周留 4 格空白，最近邻放大</summary>
    public static Image? Qr(JObj qr, double px)
    {
        var n = qr.Int("size");
        var b64 = qr.Str("bits");
        if (n <= 0 || b64.Length == 0) return null;
        byte[] bits;
        try { bits = Convert.FromBase64String(b64); }
        catch { return null; }
        const int quiet = 4;
        var dim = n + quiet * 2;
        var stride = (dim + 7) / 8;
        var pixels = new byte[stride * dim];
        for (var i = 0; i < pixels.Length; i++) pixels[i] = 0xFF;
        for (var y = 0; y < n; y++)
            for (var x = 0; x < n; x++)
            {
                var bit = y * n + x;
                if (bit >> 3 >= bits.Length) continue;
                var black = (bits[bit >> 3] >> (7 - (bit & 7)) & 1) == 1;
                if (!black) continue;
                var px2 = x + quiet;
                var py = y + quiet;
                pixels[py * stride + (px2 >> 3)] &= (byte)~(0x80 >> (px2 & 7));
            }
        var palette = new BitmapPalette(new List<Color> { Colors.Black, Colors.White });
        var bmp = BitmapSource.Create(dim, dim, 96, 96, PixelFormats.Indexed1, palette, pixels, stride);
        bmp.Freeze();
        var img = new Image { Source = bmp, Width = px, Height = px, Stretch = Stretch.Fill, HorizontalAlignment = HorizontalAlignment.Left };
        RenderOptions.SetBitmapScalingMode(img, BitmapScalingMode.NearestNeighbor);
        return img;
    }

    public static async Task<JObj?> QrOf(string text)
    {
        if (text.Length == 0) return null;
        try
        {
            var q = await Core.Obj("qr.encode", Json.O("text", text));
            return q.Int("size") > 0 && q.Str("bits").Length > 0 ? q : null;
        }
        catch (Exception e)
        {
            Log.Error("编码二维码失败：" + e.Message);
            return null;
        }
    }

    /// <summary>可复制的一段代码（命令、令牌、地址）</summary>
    public static FrameworkElement Copyable(string text, string? label = null)
    {
        var box = K.Box(K.Row(6, K.Grow(K.Selectable(text, 12.5, TK.Text, mono: true)),
            K.IconButton("copy", L.T("common.copy"), () => { if (Clipboard2.SetText(text)) Toast.Success(L.T("common.copied")); }, 14, 24)), TK.CodeBg, Theme.RadiusS, null, new Thickness(10, 6, 6, 6));
        return label == null ? box : K.Col(4, K.Text(label, 12.5, TK.Text2), box);
    }

    /// <summary>口令输入对话框（返回 null 表示取消）</summary>
    public static string? PromptPassword(string title, string label)
    {
        if (Dialog.Suppress) return null;
        var d = new Dialog(title, 400);
        var pw = new PasswordField(label);
        string? result = null;
        void Ok()
        {
            if (pw.Password.Length == 0) return;
            result = pw.Password;
            d.Accept();
        }
        pw.Submitted += Ok;
        d.SetBody(K.Col(8, K.Text(label, 13, TK.Text2), pw));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("common.ok"), Ok, BtnKind.Primary);
        d.Loaded += (_, _) => pw.FocusInput();
        d.ShowModal();
        return result;
    }

    public static string RoleText(string role) => L.Has("roles." + role) ? L.T("roles." + role) : role;
}
