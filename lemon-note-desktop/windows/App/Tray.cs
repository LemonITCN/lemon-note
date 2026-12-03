using System.Diagnostics;
using System.Text;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Shell;
using WinForms = System.Windows.Forms;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 系统托盘（§14.6，照 Lemi）：关闭窗口行为为「最小化到托盘」时常驻；菜单：显示主窗口、今天的日记、快速切换、各工作区的同步状态、退出。
/// </summary>
internal sealed class TrayIcon : IDisposable
{
    private readonly WinForms.NotifyIcon icon;
    private readonly WinForms.ContextMenuStrip menu;
    private bool balloonShown;

    public TrayIcon()
    {
        icon = new WinForms.NotifyIcon { Text = "Lemon Note", Icon = AppIcon.TrayIcon(), Visible = false };
        icon.MouseClick += OnClick;
        menu = new WinForms.ContextMenuStrip();
        menu.Opening += OnOpening;
        icon.ContextMenuStrip = menu;
    }

    private void OnClick(object? sender, WinForms.MouseEventArgs e)
    {
        if (e.Button == WinForms.MouseButtons.Left) Ui.Post(() => MainWindow.Instance?.ShowFromTray());
    }

    private void OnOpening(object? sender, System.ComponentModel.CancelEventArgs e) => Build(menu);

    private static void Build(WinForms.ContextMenuStrip m)
    {
        m.Items.Clear();
        m.Items.Add(L.T("win.tray.show"), null, (_, _) => Ui.Post(() => MainWindow.Instance?.ShowFromTray()));
        m.Items.Add(L.T("win.daily.today"), null, (_, _) => Ui.Post(() =>
        {
            MainWindow.Instance?.ShowFromTray();
            Ui.Run(() => Daily.OpenToday());
        }));
        m.Items.Add(L.T("win.cmd.quickSwitch"), null, (_, _) => Ui.Post(() =>
        {
            MainWindow.Instance?.ShowFromTray();
            QuickSwitcher.Show();
        }));
        var synced = Workspaces.Items.Where(w => w.IsServer || w.Hosted).ToList();
        if (synced.Count > 0)
        {
            m.Items.Add(new WinForms.ToolStripSeparator());
            foreach (var w in synced)
                m.Items.Add(new WinForms.ToolStripMenuItem(w.DisplayName + " · " + SyncText.Of(w)) { Enabled = false });
        }
        m.Items.Add(new WinForms.ToolStripSeparator());
        m.Items.Add(L.T("win.tray.quit"), null, (_, _) => Ui.Post(AppHost.QuitNow));
    }

    /// <summary>提示文字带待上传数；关闭行为是托盘时常驻</summary>
    public void Update()
    {
        var pending = Workspaces.TotalPending;
        var t = "Lemon Note" + (pending > 0 ? " · " + L.T("win.sync.pending", "n", pending) : "");
        icon.Text = t.Length > 63 ? t.Substring(0, 63) : t;
        if (Settings.CloseAction == "tray") icon.Visible = true;
    }

    public void Show(bool fromClose)
    {
        icon.Visible = true;
        if (fromClose && !balloonShown)
        {
            balloonShown = true;
            try { icon.ShowBalloonTip(4000, "Lemon Note", L.T("win.tray.minimized"), WinForms.ToolTipIcon.Info); }
            catch { }
        }
    }

    public void Dispose()
    {
        icon.MouseClick -= OnClick;
        menu.Opening -= OnOpening;
        icon.Visible = false;
        icon.Dispose();
        menu.Dispose();
    }
}

/// <summary>同步状态的文字（侧栏状态点悬停、托盘、设置页共用，§8.3）</summary>
internal static class SyncText
{
    public static string Of(Workspace w)
    {
        if (w.State == "error") return L.T("win.sync.error") + (w.Error.Length > 0 ? "：" + w.Error : "");
        // 服务器连接状态优先（§4.2 server.state：connected / connecting / offline / auth_required）
        if (w.IsServer)
            switch (w.ServerState)
            {
                case "auth_required": return L.T("desktop.server.auth_required");
                case "connecting": return L.T("win.sync.connecting");
                case "offline": return w.Pending > 0 ? L.T("win.sync.offlinePending", "n", w.Pending) : L.T("win.sync.offline");
            }
        return w.SyncState switch
        {
            "syncing" => L.T("win.sync.syncing"),
            "offline" => w.Pending > 0 ? L.T("win.sync.offlinePending", "n", w.Pending) : L.T("win.sync.offline"),
            "error" => L.T("win.sync.error") + (w.Sync.Str("error").Length > 0 ? "：" + w.Sync.Str("error") : ""),
            _ => w.Pending > 0 ? L.T("win.sync.pending", "n", w.Pending) : L.T("win.sync.synced"),
        };
    }
}

/// <summary>
/// 任务栏跳转列表（§14.4 客户端专属：最近仓库与页面）：系统的 JumpList，点了以参数启动本程序（单实例转给已运行的实例）。
/// </summary>
internal static class JumpLists
{
    private static readonly List<(string Ws, string Page, string Title)> RecentPages = new();

    public static void NotePage(string ws, string page, string title)
    {
        RecentPages.RemoveAll(x => x.Ws == ws && x.Page == page);
        RecentPages.Insert(0, (ws, page, title));
        if (RecentPages.Count > 8) RecentPages.RemoveAt(RecentPages.Count - 1);
        Ui.Coalesce(RecentPages, Update, System.Windows.Threading.DispatcherPriority.ApplicationIdle);
    }

    public static void Update()
    {
        try
        {
            var exe = Process.GetCurrentProcess().MainModule?.FileName ?? IOPath.Combine(AppInfo.BaseDir, "LemonNote.exe");
            var jl = new JumpList { ShowRecentCategory = false, ShowFrequentCategory = false };
            var vaultCat = L.T("win.jump.vaults");
            foreach (var w in Workspaces.Items.Where(x => x.IsVault && x.Path.Length > 0).Take(6))
                jl.JumpItems.Add(new JumpTask { Title = w.DisplayName, Description = w.Path, ApplicationPath = exe, Arguments = "--open-vault \"" + w.Path + "\"", CustomCategory = vaultCat, IconResourcePath = exe });
            var pageCat = L.T("win.jump.pages");
            foreach (var (ws, page, title) in RecentPages)
                jl.JumpItems.Add(new JumpTask { Title = title.Length > 0 ? title : L.T("common.untitled"), ApplicationPath = exe, Arguments = $"--open-page {ws} {page}", CustomCategory = pageCat, IconResourcePath = exe });
            jl.JumpItems.Add(new JumpTask { Title = L.T("win.daily.today"), ApplicationPath = exe, Arguments = "--daily", IconResourcePath = exe });
            JumpList.SetJumpList(Application.Current, jl);
            jl.Apply();
        }
        catch (Exception e) { Log.Info("更新跳转列表失败：" + e.Message); }
    }
}

/// <summary>诊断（设置 → 关于 → 诊断）：资源计数（§14.8）、核心日志（core.logs follow）、界面日志、核心标准错误输出</summary>
internal static class Diagnostics
{
    public static void Show()
    {
        var d = new Dialog(L.T("win.about.diagnostics"), 900, 640, resizable: true);
        var text = new TextBox
        {
            IsReadOnly = true, AcceptsReturn = true, TextWrapping = TextWrapping.NoWrap, VerticalContentAlignment = VerticalAlignment.Top,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, FontSize = 12, Padding = new Thickness(8),
        };
        text.SetResourceReference(TextBox.FontFamilyProperty, TK.MonoFont);
        var counters = new TextBlock { FontSize = 12.5, TextWrapping = TextWrapping.Wrap };
        counters.SetResourceReference(TextBlock.FontFamilyProperty, TK.MonoFont);
        counters.SetResourceReference(TextBlock.ForegroundProperty, TK.Text);
        void RefreshCounters()
        {
            var snap = ResourceCounter.Snapshot();
            var proc = Process.GetCurrentProcess();
            proc.Refresh();
            var sb = new StringBuilder();
            foreach (var kv in snap)
            {
                var label = L.Has("win.res." + kv.Key) ? L.T("win.res." + kv.Key) : kv.Key;
                sb.Append(label).Append(' ').Append(kv.Key == "bitmap_bytes" ? Fmt.Bytes(kv.Value) : kv.Value.ToString()).Append("    ");
            }
            sb.AppendLine();
            sb.Append(L.T("win.res.memory")).Append(' ').Append(Fmt.Bytes(proc.PrivateMemorySize64)).Append("    GC ").Append(Fmt.Bytes(GC.GetTotalMemory(false)));
            if (ResourceCounter.Underflows > 0) sb.Append("    ").Append(L.T("win.res.underflow", "n", ResourceCounter.Underflows));
            counters.Text = sb.ToString();
        }
        RefreshCounters();
        var trace = K.Check(L.T("win.res.trace"), ResourceCounter.Trace, v => ResourceCounter.Trace = v);
        var gc = K.Button(L.T("win.res.collect"), () =>
        {
            GC.Collect();
            GC.WaitForPendingFinalizers();
            GC.Collect();
            RefreshCounters();
        });
        var timer = Ui.Every(1000, RefreshCounters);
        var top = K.Box(K.Col(8, K.Row(10, K.Semi(L.T("win.res.title")), K.Spacer(), trace, gc), counters), TK.BgSoft, 6, TK.Border, new Thickness(12, 10, 12, 10));
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.Children.Add(top);
        text.Margin = new Thickness(0, 10, 0, 0);
        Grid.SetRow(text, 1);
        g.Children.Add(text);
        var sb2 = new StringBuilder();
        void Line(JObj l) => sb2.Append(Fmt.Time(l.Num("at"))).Append(' ').Append(l.Str("level").ToUpperInvariant().PadRight(5)).Append(' ').AppendLine(l.Str("text"));
        IDisposable? sub = null;
        d.SetBody(g);
        d.AddButton(L.T("win.about.openDataDir"), () => Shell.Open(Core.DataDir), BtnKind.Ghost);
        d.AddButton(L.T("win.about.copyLogs"), () => Clipboard2.SetText(counters.Text + "\n\n" + text.Text));
        d.AddButton(L.T("common.close"), d.Cancel, BtnKind.Primary);
        d.Loaded += (_, _) => Ui.Run(async () =>
        {
            sb2.AppendLine("# Lemon Note " + AppInfo.Version + " · core " + Core.Version + " · " + AppInfo.OsVersion);
            sb2.AppendLine("# " + L.T("win.about.dataDir") + "：" + Core.DataDir);
            if (Core.NotImplemented.Count > 0) sb2.AppendLine("# not_implemented: " + string.Join(", ", Core.NotImplemented));
            if (L.Missing.Count > 0) sb2.AppendLine("# missing strings: " + string.Join(", ", L.Missing.Take(80)));
            if (IconSet.Missing.Count > 0) sb2.AppendLine("# missing icons: " + string.Join(", ", IconSet.Missing.Take(80)));
            sb2.AppendLine();
            try
            {
                var r = await Core.Obj("core.logs", Json.O("tail", 500, "follow", true));
                foreach (var l in r.ArrOrEmpty("lines").Objs()) Line(l);
            }
            catch (Exception e) { sb2.AppendLine(Errors.Text(e)); }
            sb2.AppendLine();
            sb2.AppendLine("# ui-windows.log");
            sb2.AppendLine(Log.RecentText());
            if (Core.ProcessOutput.Length > 0)
            {
                sb2.AppendLine();
                sb2.AppendLine("# stderr");
                sb2.AppendLine(Core.ProcessOutput);
            }
            text.Text = sb2.ToString();
            text.ScrollToEnd();
            sub = Core.On("core.log", l =>
            {
                Line(l);
                text.Text = sb2.ToString();
                text.ScrollToEnd();
            });
        });
        d.Closed += (_, _) =>
        {
            timer.Stop();
            sub?.Dispose();
            Core.Fire("core.logs", Json.O("tail", 0, "follow", false));
        };
        d.ShowModal();
    }
}

/// <summary>系统外壳：用默认程序打开、在资源管理器中显示</summary>
internal static class Shell
{
    public static void Open(string pathOrUrl)
    {
        if (string.IsNullOrEmpty(pathOrUrl)) return;
        try { Process.Start(new ProcessStartInfo(pathOrUrl) { UseShellExecute = true }); }
        catch (Exception e) { Toast.Error(e.Message); }
    }

    /// <summary>只打开 http(s) / mailto 这类外部链接（§1 唯一例外：用户主动点外部链接）</summary>
    public static void OpenUrl(string url)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var u) || u.Scheme is not ("http" or "https" or "mailto")) return;
        Open(u.AbsoluteUri);
    }

    public static void Reveal(string path)
    {
        try { Process.Start(new ProcessStartInfo("explorer.exe", "/select,\"" + path + "\"") { UseShellExecute = false }); }
        catch (Exception e) { Toast.Error(e.Message); }
    }
}

/// <summary>格式化：字节、时间、相对时间（与网页版 lib/time.ts 一致）</summary>
internal static class Fmt
{
    public static string Bytes(double n)
    {
        string[] u = { "B", "KB", "MB", "GB", "TB" };
        var i = 0;
        while (Math.Abs(n) >= 1024 && i < u.Length - 1)
        {
            n /= 1024;
            i++;
        }
        return (i == 0 ? n.ToString("0") : n.ToString(n < 10 ? "0.0" : "0")) + " " + u[i];
    }

    public static DateTime Local(double ms) => DateTimeOffset.FromUnixTimeMilliseconds((long)ms).LocalDateTime;

    public static string Time(double ms) => ms <= 0 ? "" : Local(ms).ToString("yyyy-MM-dd HH:mm:ss");

    public static string Date(double ms, bool withTime = false) => ms <= 0 ? "" : Local(ms).ToString(withTime ? "yyyy-MM-dd HH:mm" : "yyyy-MM-dd");

    public static string Relative(double ms)
    {
        if (ms <= 0) return "";
        var zh = L.IsZh;
        var d = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds() - ms;
        var m = Math.Floor(d / 60000);
        if (m < 1) return zh ? "刚刚" : "just now";
        if (m < 60) return zh ? $"{m} 分钟前" : $"{m}m ago";
        var h = Math.Floor(m / 60);
        if (h < 24) return zh ? $"{h} 小时前" : $"{h}h ago";
        var days = Math.Floor(h / 24);
        if (days < 7) return zh ? $"{days} 天前" : $"{days}d ago";
        return Date(ms);
    }
}
