using System.Diagnostics;
using System.IO;
using System.Windows;
using System.Windows.Controls;
using Microsoft.Win32;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 程序生命周期（做法同 Lemi）：单实例 → 启动核心（隐藏窗口、握手；失败时启动页显示原因与「重新启动」）→ 主窗口 → 事件接线 →
/// 跟随系统深浅色 → 关闭窗口按设置退出或最小化到托盘（§14.6）→ 退出前提示未上传的改动 → core.shutdown。
/// </summary>
internal static class AppHost
{
    public static Application App = null!;
    private static TrayIcon? tray;
    private static SingleInstance? single;
    /// <summary>界面运行期间一直持有：卸载程序据此提示先退出（installer/LemonNote.iss）</summary>
    private static Mutex? runningMutex;
    private static readonly List<string> PendingArgs = new();
    private static BootWindow? boot;
    private static readonly List<IDisposable> subs = new();

    public static int Run(string[] args)
    {
        single = SingleInstance.Acquire(args);
        if (single == null) return 0;
        runningMutex = new Mutex(false, "LemonNoteDesktopApp");
        Ui.Init();
        App = new Application { ShutdownMode = ShutdownMode.OnExplicitShutdown };
        App.DispatcherUnhandledException += (_, e) =>
        {
            Log.Error("界面线程未处理的异常：" + e.Exception);
            Toast.Error(e.Exception.Message);
            e.Handled = true;
        };
        AppDomain.CurrentDomain.UnhandledException += (_, e) => Log.Error("未处理的异常：" + e.ExceptionObject);
        Core.DataOverride = Arg(args, "--data");
        Log.TraceInput = args.Contains("--trace-input");
        try
        {
            var logDir = IOPath.Combine(Core.DataOverride ?? AppInfo.DefaultDataDir, "logs");
            Directory.CreateDirectory(logDir);
            Log.FilePath = IOPath.Combine(logDir, "ui-windows.log");
        }
        catch { }
        Log.Info($"Lemon Note {AppInfo.Version} 启动（{AppInfo.OsVersion}）");
        Theme.Mode = "system";
        Theme.ReduceMotion = Theme.SystemReduceMotion();
        Theme.Apply(null, Theme.SystemIsDark());
        Styles.Install(App);
        WireEvents();
        // 路径参数统一由 AddLaunchArgs 认（会跳过 --data 等选项的值）
        AddLaunchArgs(args);
        single.Received += a => Ui.Post(() => OnSecondInstance(a));
        boot = new BootWindow();
        boot.Show();
        Ui.Run(Start);
        App.Run();
        foreach (var s in subs) s.Dispose();
        subs.Clear();
        tray?.Dispose();
        single.Dispose();
        runningMutex.Dispose();
        return 0;
    }

    private static string? Arg(string[] args, string name)
    {
        var i = Array.IndexOf(args, name);
        return i >= 0 && i + 1 < args.Length ? args[i + 1] : null;
    }

    /// <summary>跳转列表与资源管理器传来的参数：--open-vault 路径、--open-page 工作区 页面、--daily</summary>
    private static void AddLaunchArgs(string[] args)
    {
        for (var i = 0; i < args.Length; i++)
        {
            switch (args[i])
            {
                case "--open-vault" when i + 1 < args.Length: PendingArgs.Add(args[++i]); break;
                case "--open-page" when i + 2 < args.Length: PendingArgs.Add("page:" + args[i + 1] + ":" + args[i + 2]); i += 2; break;
                case "--daily": PendingArgs.Add("daily:"); break;
                // 带值的选项：跳过它的值（原来 --data 的目录会被当成「打开文件夹为仓库」，在数据目录里建了 .lemon）
                case "--data" or "--after" or "--selftest-ui" or "--vault" or "--rounds" or "--switches" or "--lang" or "--hold": i++; break;
                // 资源管理器「打开方式」直接传来的 .md 文件或文件夹路径
                case var p when !p.StartsWith("--", StringComparison.Ordinal) && (File.Exists(p) || Directory.Exists(p)): PendingArgs.Add(p); break;
            }
        }
    }

    /// <summary>核心事件 → 全局状态（先接线再启动：事件可能早于 core.hello 的响应到达）</summary>
    internal static void WireEvents()
    {
        subs.Add(Core.On("ws.state", Workspaces.OnState));
        subs.Add(Core.On("ws.event", Workspaces.OnEvent));
        subs.Add(Core.On("ws.external_change", Workspaces.OnExternalChange));
        subs.Add(Core.On("sync.state", p =>
        {
            Workspaces.OnSync(p);
            tray?.Update();
        }));
        subs.Add(Core.On("ws.task", Tasks.OnTask));
        subs.Add(Core.On("server.state", Workspaces.OnServerState));
        subs.Add(Core.On("core.fatal", p =>
        {
            var msg = p.Str("code") == "locked" ? L.T("win.boot.locked") : p.Str("message");
            Log.Error("核心无法继续运行：" + p.Str("code") + " " + p.Str("message"));
            Core.Problem = msg;
            if (MainWindow.Instance == null) boot?.ShowError(msg);
            else Toast.Error(msg);
        }));
    }

    /// <summary>启动页上的「重新启动」</summary>
    public static void Retry() => Ui.Run(Start);

    private static async Task Start()
    {
        boot?.ShowStarting();
        var dark = Theme.SystemIsDark();
        var ok = await Core.RestartAsync(L.DefaultLang(), dark);
        if (!ok)
        {
            boot?.ShowError(Core.Problem ?? "");
            return;
        }
        await AfterHello();
        if (MainWindow.Instance == null)
        {
            var w = new MainWindow();
            App.MainWindow = w;
            w.Show();
            boot?.Close();
            boot = null;
            foreach (var a in PendingArgs) HandleArg(a);
            PendingArgs.Clear();
            Updates.AfterStart();
            JumpLists.Update();
            SystemEvents.UserPreferenceChanged += OnUserPreferenceChanged;
        }
        tray ??= new TrayIcon();
        tray.Update();
    }

    private static void OnUserPreferenceChanged(object? sender, UserPreferenceChangedEventArgs e)
    {
        if (e.Category is UserPreferenceCategory.General or UserPreferenceCategory.Color or UserPreferenceCategory.VisualStyle)
            Ui.Post(() => Ui.Run(ApplyTheme));
    }

    /// <summary>握手之后：设置、语言、主题、工作区清单</summary>
    internal static async Task AfterHello()
    {
        var hello = Core.Hello;
        Settings.Load(hello.Obj("settings"));
        ApplyAppearanceFields();
        var lang = hello.Str("lang", L.Lang);
        if (lang != L.Lang) await Core.LoadResources(lang, Theme.Dark);
        Workspaces.Load(hello.ArrOrEmpty("workspaces"), hello.Str("active_ws"));
        await ApplyTheme(force: true);
    }

    private static void ApplyAppearanceFields()
    {
        Theme.Mode = Settings.ThemeMode;
        Theme.AccentName = Settings.Accent;
        Theme.Density = Settings.Density;
        Theme.ContentFontName = Settings.ContentFont;
        Theme.ReduceMotion = Settings.ReduceMotion;
        Theme.Zoom = Settings.Zoom;
    }

    public static async Task ApplyTheme() => await ApplyTheme(false);

    public static async Task ApplyTheme(bool force)
    {
        var accentBefore = Theme.AccentName;
        ApplyAppearanceFields();
        var dark = Theme.EffectiveDark(Theme.Mode);
        if (force || dark != Theme.Dark || accentBefore != Theme.AccentName || IconSet.Count == 0) await Core.ReloadPalette(dark);
        else
        {
            Theme.UpdateResources();
            Theme.Changed.Notify();
        }
    }

    /// <summary>主题（client.json 顶层 theme）</summary>
    public static void SetTheme(string mode) => Ui.Run(async () =>
    {
        await Settings.Set(Json.O("theme", mode));
        await ApplyTheme(true);
    });

    /// <summary>外观设置改了（设置窗口调用）</summary>
    public static void SetAppearance(JObj patch) => Ui.Run(async () =>
    {
        await Settings.Set(Json.O("appearance", patch));
        await ApplyTheme(true);
    });

    /// <summary>切换语言：保存设置、重新取文案；已经建好的界面要重启后才全部换过来</summary>
    public static void SetLanguage(string lang) => Ui.Run(async () =>
    {
        if (lang == L.Lang) return;
        await Settings.Set(Json.O("lang", lang));
        await Core.LoadResources(lang, Theme.Dark);
        if (Dialogs.Confirm(L.T("settings.language"), L.T("win.settings.langRestart"), L.T("win.restartNow"))) Restart();
    });

    public static async Task RestartCore()
    {
        var ok = await Core.RestartAsync(L.Lang, Theme.Dark);
        if (!ok)
        {
            Toast.Error(Core.Problem ?? L.T("desktop.core.exited"));
            return;
        }
        await AfterHello();
        foreach (var w in Workspaces.Items) Workspaces.ReleaseStore(w.Id);
        Workspaces.ActiveChanged.Notify();
        Toast.Success(L.T("win.boot.restarted"));
    }

    /// <summary>重新启动整个程序（新进程等本进程退出后再拿单实例锁）</summary>
    public static void Restart()
    {
        try
        {
            var exe = Process.GetCurrentProcess().MainModule!.FileName!;
            var args = "--after " + Process.GetCurrentProcess().Id + (Core.DataOverride != null ? " --data \"" + Core.DataOverride + "\"" : "");
            Process.Start(new ProcessStartInfo(exe, args) { UseShellExecute = false });
        }
        catch (Exception e)
        {
            Toast.Error(e.Message);
            return;
        }
        QuitNow();
    }

    // ================= 第二个实例、打开参数 =================

    private static void OnSecondInstance(string[] args)
    {
        var w = MainWindow.Instance;
        var list = args.Where(a => !a.StartsWith("--", StringComparison.Ordinal)).ToList();
        PendingArgs.Clear();
        AddLaunchArgs(args);
        list.AddRange(PendingArgs);
        PendingArgs.Clear();
        if (w == null)
        {
            PendingArgs.AddRange(list);
            return;
        }
        w.ShowFromTray();
        foreach (var a in list) HandleArg(a);
    }

    /// <summary>参数：文件夹 → 打开为仓库；page:工作区:页面 → 打开页面；daily: → 今天的日记</summary>
    private static void HandleArg(string a)
    {
        if (a.StartsWith("page:", StringComparison.Ordinal))
        {
            var parts = a.Split(new[] { ':' }, 3);
            if (parts.Length == 3) Ui.Run(async () =>
            {
                if (Workspaces.ActiveId != parts[1]) await Workspaces.Activate(parts[1]);
                MainWindow.Instance?.Workbench.OpenPage(parts[1], parts[2]);
            });
            return;
        }
        if (a == "daily:")
        {
            Ui.Run(() => Daily.OpenToday());
            return;
        }
        if (Directory.Exists(a)) Ui.Run(() => WorkspaceActions.OpenVault(a, create: false));
        else if (File.Exists(a)) Ui.Run(() => WorkspaceActions.OpenFileArg(a));
    }

    // ================= 关闭窗口（§14.6） =================

    public static bool ShouldMinimizeToTray() => Settings.CloseAction == "tray";

    /// <summary>退出前：云端工作区还有没上传的改动时提示一下（不阻止退出，下次联网自动上传）</summary>
    public static bool ConfirmQuit()
    {
        var pending = Workspaces.TotalPending;
        if (pending <= 0 || Dialog.Suppress || SkipQuitConfirm) return true;
        var d = new Dialog(L.T("win.quit.title"), 440);
        d.SetBody(K.Text(L.T("win.quit.pending", "n", pending), 13.5, TK.Text2, wrap: true));
        d.AddButton(L.T("win.quit.quit"), d.Accept, BtnKind.Primary);
        d.ShowModal();
        return true;
    }

    public static void ShowTray(bool fromClose) => tray?.Show(fromClose);

    /// <summary>在线升级的「安装并重启」已经确认过：直接退出</summary>
    public static bool SkipQuitConfirm;

    public static void QuitNow()
    {
        SkipQuitConfirm = true;
        if (MainWindow.Instance is { } w) w.Quit();
        else Shutdown();
    }

    /// <summary>真正退出：保存布局、关核心（核心先刷外箱与投影，§5.2）、结束消息循环</summary>
    /// <summary>--selftest-ui 里：关主窗口不退出程序、不停核心（自测自己收尾）</summary>
    public static bool InSelfTest;

    public static void Shutdown()
    {
        try { UiState.Flush(); }
        catch { }
        if (InSelfTest) return;
        try { SystemEvents.UserPreferenceChanged -= OnUserPreferenceChanged; }
        catch { }
        tray?.Dispose();
        tray = null;
        Core.ShutdownBlocking();
        (App ?? Application.Current)?.Shutdown();
    }
}

/// <summary>启动页：核心启动中显示「正在启动…」；失败时显示原因、详细信息、重新启动与退出</summary>
internal sealed class BootWindow : Window
{
    private readonly Border body = new();

    public BootWindow()
    {
        Width = 460;
        SizeToContent = SizeToContent.Height;
        WindowStyle = WindowStyle.None;
        ResizeMode = ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterScreen;
        Title = "Lemon Note";
        if (AppIcon.Image is { } icon) Icon = icon;
        SetResourceReference(BackgroundProperty, TK.Bg);
        SetResourceReference(FontFamilyProperty, TK.UiFont);
        BorderThickness = new Thickness(1);
        SetResourceReference(BorderBrushProperty, TK.BorderStrong);
        body.Padding = new Thickness(24);
        Content = body;
        ShowStarting();
        MouseLeftButtonDown += (_, _) => { try { DragMove(); } catch { } };
        SourceInitialized += (_, _) => Theme.ApplyWindowFrame(this);
    }

    public void ShowError(string reason)
    {
        var details = reason + (Core.ProcessOutput.Length > 0 ? "\n\n" + Core.ProcessOutput : "");
        var text = K.Selectable(details, 12, TK.Text2, mono: true);
        var box = K.Box(K.Scroll(text), TK.CodeBg, 6, null, new Thickness(10));
        box.MaxHeight = 240;
        body.Child = K.Col(14,
            K.Row(10, K.Icon("error", 20, TK.Danger), K.Title(L.T("win.core.startFailed"), 16)),
            box,
            K.Row(8, K.Button(L.T("win.boot.copy"), () => Clipboard2.SetText(details)), K.Spacer(),
                K.Button(L.T("win.boot.quit"), () => AppHost.App.Shutdown()),
                K.Primary(L.T("desktop.core.restart"), AppHost.Retry)));
        Activate();
    }

    public void ShowStarting()
    {
        body.Child = K.Col(14, K.Row(12, new Image { Source = AppIcon.Image, Width = 40, Height = 40 },
            K.Col(2, K.Title(L.IsZh ? "柠檬笔记" : "Lemon Note", 18), K.Muted(L.T("win.core.starting")))));
    }
}
