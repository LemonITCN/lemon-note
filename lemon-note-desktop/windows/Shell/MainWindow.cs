using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Shell;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 主窗口（docs/desktop.md §14.2，参考 Notion Windows 版）：自绘标题栏——侧栏延伸到顶部，右上角三个窗口按钮（WindowChrome，
/// 最大化按钮按 HTMAXBUTTON 报告，Windows 11 悬停弹出贴靠布局）；最左竖条 52 → 智能体面板（展开时挤窄右侧）→ 侧栏 240（可拖宽 200–480、可折叠）→
/// 主区（多标签与分屏）→ 右侧面板 320（大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息，可拖宽）。
/// </summary>
internal sealed class MainWindow : Window
{
    public static MainWindow? Instance;
    public const double CaptionButtonsWidth = 138;

    public readonly Workbench Workbench = new();
    public readonly Sidebar Sidebar;
    public readonly AgentPanel Agent;
    public readonly RightPanel Right;
    private readonly Grid root = new();
    private readonly Grid body = new();
    private readonly ColumnDefinition agentCol, sideCol, rightCol;
    private readonly GridSplitter agentSplit, sideSplit, rightSplit;
    private readonly Border sideHost = new(), agentHost = new(), rightHost = new();
    private readonly Border banner = new() { Visibility = Visibility.Collapsed };
    private readonly Border maxButton;
    private readonly CaptionGlyph maxGlyph;
    private bool maxHover, maxPressed;
    private bool sideVisible = true, agentVisible, rightVisible;
    private readonly List<IDisposable> subs = new();
    private readonly Rail? rail;
    /// <summary>真正退出（托盘「退出」、命令「退出」）；否则关窗按设置可能只是隐藏到托盘</summary>
    public bool Quitting;

    public MainWindow()
    {
        Instance = this;
        Dialog.DefaultOwner = this;
        Title = L.IsZh ? "柠檬笔记" : "Lemon Note";
        UseLayoutRounding = true;
        SnapsToDevicePixels = true;
        // 高分屏用理想字形排版（Display 模式在 150% 以上会发虚）；小字号在 100% 缩放时用 Display 更清晰
        TextOptions.SetTextFormattingMode(this, TextFormattingMode.Ideal);
        TextOptions.SetTextRenderingMode(this, TextRenderingMode.ClearType);
        SetResourceReference(BackgroundProperty, TK.Bg);
        SetResourceReference(ForegroundProperty, TK.Text);
        SetResourceReference(FontFamilyProperty, TK.UiFont);
        FontSize = Theme.UiSize;
        if (AppIcon.Image is { } icon) Icon = icon;
        MinWidth = 760;
        MinHeight = 480;
        RestorePlacement();
        WindowChrome.SetWindowChrome(this, new WindowChrome
        {
            CaptionHeight = 40,
            ResizeBorderThickness = new Thickness(6),
            GlassFrameThickness = new Thickness(0, 0, 0, 1),
            CornerRadius = new CornerRadius(0),
            UseAeroCaptionButtons = false,
        });

        Sidebar = new Sidebar(this);
        Agent = new AgentPanel(this);
        Right = new RightPanel(this);
        var ui = UiState.Section("layout");

        // ---------- 列 ----------
        body.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(Theme.RailWidth) });
        agentCol = new ColumnDefinition { Width = new GridLength(0) };
        body.ColumnDefinitions.Add(agentCol);
        sideCol = new ColumnDefinition { Width = new GridLength(Clamp(ui.Num("side", Theme.SidebarWidth), Theme.SidebarMin, Theme.SidebarMax)), MinWidth = Theme.SidebarMin, MaxWidth = Theme.SidebarMax };
        body.ColumnDefinitions.Add(sideCol);
        body.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star), MinWidth = 320 });
        rightCol = new ColumnDefinition { Width = new GridLength(0) };
        body.ColumnDefinitions.Add(rightCol);

        rail = new Rail(this);
        body.Children.Add(rail);

        agentHost.Child = Agent;
        agentHost.BorderThickness = new Thickness(0, 0, 1, 0);
        agentHost.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        Grid.SetColumn(agentHost, 1);
        body.Children.Add(agentHost);
        agentSplit = Splitter(1, HorizontalAlignment.Right, () => { ui["agent"] = agentCol.ActualWidth; UiState.Changed(); });

        sideHost.Child = Sidebar;
        sideHost.BorderThickness = new Thickness(0, 0, 1, 0);
        sideHost.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        sideHost.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
        Grid.SetColumn(sideHost, 2);
        body.Children.Add(sideHost);
        sideSplit = Splitter(2, HorizontalAlignment.Right, () => { ui["side"] = sideCol.ActualWidth; UiState.Changed(); });

        var mainGrid = new Grid();
        mainGrid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        mainGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        mainGrid.Children.Add(banner);
        Grid.SetRow(Workbench, 1);
        mainGrid.Children.Add(Workbench);
        Grid.SetColumn(mainGrid, 3);
        body.Children.Add(mainGrid);

        rightHost.Child = Right;
        rightHost.BorderThickness = new Thickness(1, 0, 0, 0);
        rightHost.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        Grid.SetColumn(rightHost, 4);
        body.Children.Add(rightHost);
        rightSplit = Splitter(4, HorizontalAlignment.Left, () => { ui["right"] = rightCol.ActualWidth; UiState.Changed(); });

        // ---------- 右上角窗口按钮 ----------
        var min = CaptionButton(CaptionKind.Minimize, () => WindowState = WindowState.Minimized);
        maxGlyph = new CaptionGlyph(CaptionKind.Maximize);
        maxButton = new Border { Width = 46, Height = 40, Child = maxGlyph, Background = Brushes.Transparent };
        maxButton.SetResourceReference(TextElement2.ForegroundProperty, TK.Text);
        WindowChrome.SetIsHitTestVisibleInChrome(maxButton, true);
        maxButton.MouseLeftButtonUp += (_, _) => ToggleMaximize();
        var close = CaptionButton(CaptionKind.Close, Close, danger: true);
        var caption = K.Row(0, min, maxButton, close);
        caption.HorizontalAlignment = HorizontalAlignment.Right;
        caption.VerticalAlignment = VerticalAlignment.Top;
        Panel.SetZIndex(caption, 20);

        root.Children.Add(body);
        root.Children.Add(caption);
        var toasts = new StackPanel { VerticalAlignment = VerticalAlignment.Bottom, HorizontalAlignment = HorizontalAlignment.Center, Margin = new Thickness(0, 0, 0, 28), MaxWidth = 520 };
        Panel.SetZIndex(toasts, 30);
        root.Children.Add(toasts);
        Toast.Host = toasts;
        Ui.ErrorSink = e => Toast.Error(e);
        Content = root;

        SetSidebarVisible(ui.Bool("sideOpen", true));
        SetAgentVisible(ui.Bool("agentOpen"));
        SetRightVisible(ui.Bool("rightOpen"));

        RegisterCommands();
        Ui.Run(AppCommands.LoadFromCore);

        Core.StateChanged.Watch(this, UpdateBanner);
        Workspaces.Changed.Watch(this, UpdateTitle);
        Workbench.ActiveChanged.Watch(this, UpdateTitle);
        Settings.Changed.Watch(this, () => FontSize = Theme.UiSize);
        Theme.Changed.Watch(this, () => Theme.ApplyWindowFrame(this));
        subs.Add(Core.On("ws.task", _ => { }));

        StateChanged += (_, _) =>
        {
            FixMaximizedMargin();
            maxGlyph.Kind = WindowState == WindowState.Maximized ? CaptionKind.Restore : CaptionKind.Maximize;
        };
        PreviewKeyDown += OnKey;
        PreviewMouseDown += OnMouseButtons;
        AllowDrop = true;
        Closing += OnClosing;
        Closed += (_, _) =>
        {
            foreach (var s in subs) s.Dispose();
            subs.Clear();
            AppHost.Shutdown();
        };
        SourceInitialized += (_, _) =>
        {
            FixMaximizedMargin();
            Theme.ApplyWindowFrame(this);
            if (PresentationSource.FromVisual(this) is HwndSource src) src.AddHook(WndProc);
        };
        Loaded += (_, _) =>
        {
            if (Settings.StartupOpen == "daily") Ui.Run(() => Daily.OpenToday());
            else if (Settings.StartupOpen == "page" && Settings.StartupPage.Page.Length > 0 && Workspaces.ActiveId.Length > 0)
                Workbench.OpenPage(Settings.StartupPage.Ws.Length > 0 ? Settings.StartupPage.Ws : Workspaces.ActiveId, Settings.StartupPage.Page);
            Ui.Run(Daily.OpenOnStartIfConfigured);
        };
    }

    /// <summary>主区右边缘（窗口坐标）：贴着它的标签栏要给右上角的窗口按钮让位</summary>
    public double MainAreaRight => root.ActualWidth;

    /// <summary>自测用：窗口的全部内容</summary>
    public FrameworkElement RootElement => root;

    private static double Clamp(double v, double lo, double hi) => Math.Max(lo, Math.Min(hi, v));

    private GridSplitter Splitter(int column, HorizontalAlignment align, Action done)
    {
        var s = new GridSplitter
        {
            Width = 5, HorizontalAlignment = align, VerticalAlignment = VerticalAlignment.Stretch, ResizeBehavior = GridResizeBehavior.CurrentAndNext,
            Margin = align == HorizontalAlignment.Right ? new Thickness(0, 0, -3, 0) : new Thickness(-3, 0, 0, 0), ResizeDirection = GridResizeDirection.Columns,
        };
        if (align == HorizontalAlignment.Left) s.ResizeBehavior = GridResizeBehavior.PreviousAndCurrent;
        Grid.SetColumn(s, column);
        Panel.SetZIndex(s, 5);
        s.DragCompleted += (_, _) => done();
        body.Children.Add(s);
        return s;
    }

    // ================= 面板开关 =================

    public bool SidebarVisible => sideVisible;

    public void ToggleSidebar() => SetSidebarVisible(!sideVisible);

    public void SetSidebarVisible(bool on)
    {
        sideVisible = on;
        var ui = UiState.Section("layout");
        sideHost.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
        sideSplit.Visibility = sideHost.Visibility;
        sideCol.MinWidth = on ? Theme.SidebarMin : 0;
        sideCol.Width = on ? new GridLength(Clamp(ui.Num("side", Theme.SidebarWidth), Theme.SidebarMin, Theme.SidebarMax)) : new GridLength(0);
        ui["sideOpen"] = on;
        UiState.Changed();
    }

    public bool AgentVisible => agentVisible;

    public void ToggleAgent() => SetAgentVisible(!agentVisible);

    public void SetAgentVisible(bool on)
    {
        agentVisible = on;
        var ui = UiState.Section("layout");
        agentHost.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
        agentSplit.Visibility = agentHost.Visibility;
        agentCol.MinWidth = on ? 300 : 0;
        agentCol.Width = on ? new GridLength(Clamp(ui.Num("agent", 400), 300, 900)) : new GridLength(0);
        ui["agentOpen"] = on;
        UiState.Changed();
        if (on) Agent.Activate();
        rail?.UpdateAgentLook();
    }

    public bool RightVisible => rightVisible;

    public void ToggleRight(string? tab = null)
    {
        if (tab != null && rightVisible && Right.CurrentTab != tab)
        {
            Right.Show(tab);
            return;
        }
        SetRightVisible(!rightVisible, tab);
    }

    public void SetRightVisible(bool on, string? tab = null)
    {
        rightVisible = on;
        var ui = UiState.Section("layout");
        rightHost.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
        rightSplit.Visibility = rightHost.Visibility;
        rightCol.MinWidth = on ? 260 : 0;
        rightCol.Width = on ? new GridLength(Clamp(ui.Num("right", Theme.RightPanelWidth), 260, 640)) : new GridLength(0);
        ui["rightOpen"] = on;
        UiState.Changed();
        Right.SetVisible(on);
        if (on && tab != null) Right.Show(tab);
    }

    // ================= 命令（§13.5，id 清单见 §14.9） =================

    private void RegisterCommands()
    {
        if (AppCommands.All.Count > 0) return;
        var wb = Workbench;
        bool HasPage() => wb.ActivePage != null;
        AppCommands.Add("app.quick_switch", "win.cmd.quickSwitch", "nav", "Ctrl+O", QuickSwitcher.Show);
        AppCommands.Add("app.command_palette", "win.cmd.palette", "nav", "Ctrl+P", CommandPalette.Show);
        AppCommands.Add("app.search", "nav.search", "nav", "Ctrl+Shift+F", () => SearchDialog.Show());
        AppCommands.Add("page.new", "nav.newPage", "page", "Ctrl+N", () => Ui.Run(() => PageActions.NewPage()));
        AppCommands.Add("page.new_in_tab", "win.cmd.newPageTab", "page", "Ctrl+Shift+N", () => Ui.Run(() => PageActions.NewPage(newTab: true)));
        AppCommands.Add("tab.new", "win.tab.new", "tab", "Ctrl+T", wb.NewTab);
        AppCommands.Add("tab.close", "win.tab.close", "tab", "Ctrl+W", wb.CloseActive);
        AppCommands.Add("tab.reopen", "win.tab.reopen", "tab", "Ctrl+Shift+T", wb.ReopenClosed);
        AppCommands.Add("tab.next", "win.tab.next", "tab", "Ctrl+Tab", () => CycleTab(1));
        AppCommands.Add("tab.prev", "win.tab.prev", "tab", "Ctrl+Shift+Tab", () => CycleTab(-1));
        AppCommands.Add("tab.pin", "win.tab.pin", "tab", "", () => { if (wb.ActiveTab is { } t) wb.TogglePin(wb.ActiveGroup, t); });
        AppCommands.Add("nav.back", "win.nav.back", "nav", "Alt+Left", () => wb.Navigate(wb.ActiveGroup, true));
        AppCommands.Add("nav.forward", "win.nav.forward", "nav", "Alt+Right", () => wb.Navigate(wb.ActiveGroup, false));
        AppCommands.Add("pane.split_right", "win.pane.splitRight", "tab", "", () => wb.SplitActive("right"));
        AppCommands.Add("pane.split_down", "win.pane.splitDown", "tab", "", () => wb.SplitActive("bottom"));
        AppCommands.Add("sidebar.toggle", "win.cmd.toggleSidebar", "view", "Ctrl+\\", ToggleSidebar);
        AppCommands.Add("agent.toggle", "win.cmd.toggleAgent", "view", "Ctrl+J", ToggleAgent);
        AppCommands.Add("right.toggle", "win.cmd.toggleRight", "view", "Ctrl+Shift+\\", () => ToggleRight());
        AppCommands.Add("right.outline", "win.right.outline", "view", "", () => SetRightVisible(true, "outline"));
        AppCommands.Add("right.backlinks", "win.right.backlinks", "view", "", () => SetRightVisible(true, "backlinks"));
        AppCommands.Add("right.outgoing", "win.right.outgoing", "view", "", () => SetRightVisible(true, "outgoing"));
        AppCommands.Add("right.tags", "win.right.tags", "view", "", () => SetRightVisible(true, "tags"));
        AppCommands.Add("right.local_graph", "win.right.localGraph", "view", "", () => SetRightVisible(true, "graph"));
        AppCommands.Add("right.comments", "comments.title", "view", "Ctrl+Alt+M", () => SetRightVisible(true, "comments"));
        AppCommands.Add("right.info", "win.right.info", "view", "", () => SetRightVisible(true, "info"));
        AppCommands.Add("graph.open", "win.graph.title", "view", "Ctrl+G", () => wb.OpenGraph());
        AppCommands.Add("daily.today", "win.daily.today", "daily", "Ctrl+Alt+D", () => Ui.Run(() => Daily.OpenToday()));
        AppCommands.Add("daily.prev", "win.daily.prev", "daily", "", () => Ui.Run(() => Daily.OpenAdjacent(-1)), true);
        AppCommands.Add("daily.next", "win.daily.next", "daily", "", () => Ui.Run(() => Daily.OpenAdjacent(1)), true);
        AppCommands.Add("template.insert", "win.template.insert", "page", "Ctrl+Alt+T", () => Ui.Run(Templates.InsertIntoActive), true, HasPage);
        AppCommands.Add("template.new_page", "win.template.newPage", "page", "", () => Ui.Run(Templates.NewPageFromTemplate));
        AppCommands.Add("editor.find", "win.find.title", "editor", "Ctrl+F", () => wb.ActivePage?.ShowFind(false), true, HasPage);
        AppCommands.Add("editor.replace", "win.find.replace", "editor", "Ctrl+H", () => wb.ActivePage?.ShowFind(true), true, HasPage);
        AppCommands.Add("page.history", "page.history", "page", "", () => wb.ActivePage?.ShowHistory(), true, HasPage);
        AppCommands.Add("page.share", "page.share", "page", "", () => wb.ActivePage?.ShowShare(), true, HasPage);
        AppCommands.Add("page.export", "io.export", "page", "", () => wb.ActivePage?.ShowExport(), true, HasPage);
        AppCommands.Add("page.copy_link", "page.copyLink", "page", "Ctrl+Alt+L", () => wb.ActivePage?.CopyLink(), true, HasPage);
        AppCommands.Add("page.full_width", "page.fullWidth", "page", "", () => wb.ActivePage?.ToggleFlag("full_width"), true, HasPage);
        AppCommands.Add("page.small_text", "page.smallText", "page", "", () => wb.ActivePage?.ToggleFlag("small_text"), true, HasPage);
        AppCommands.Add("page.lock", "page.lock", "page", "", () => wb.ActivePage?.ToggleFlag("locked"), true, HasPage);
        AppCommands.Add("page.bookmark", "win.bookmark.toggle", "page", "Ctrl+Shift+B", () => wb.ActivePage?.ToggleFavorite(), true, HasPage);
        AppCommands.Add("page.duplicate", "page.duplicate", "page", "", () => wb.ActivePage?.Duplicate(), true, HasPage);
        AppCommands.Add("page.move", "page.moveTo", "page", "", () => wb.ActivePage?.MoveTo(), true, HasPage);
        AppCommands.Add("page.trash", "page.moveToTrash", "page", "", () => wb.ActivePage?.Trash(), true, HasPage);
        AppCommands.Add("page.reveal", "win.page.reveal", "page", "", () => wb.ActivePage?.RevealInExplorer(), true, () => HasPage() && Workspaces.Active?.IsVault == true);
        AppCommands.Add("page.add_to_chat", "editor.addToChat", "page", "", () => wb.ActivePage?.AddToChat(), true, HasPage);
        AppCommands.Add("io.import", "io.import", "file", "", () => ImportDialog.Show(Workspaces.ActiveId, null));
        AppCommands.Add("ws.open_vault", "win.ws.openVault", "file", "", () => Ui.Run(WorkspaceActions.PickAndOpenVault));
        AppCommands.Add("ws.new_vault", "win.ws.newVault", "file", "", () => Ui.Run(WorkspaceActions.PickAndCreateVault));
        AppCommands.Add("ws.import_obsidian", "win.ws.importObsidian", "file", "", () => Ui.Run(WorkspaceActions.ImportObsidian));
        AppCommands.Add("ws.add_server", "win.ws.addServer", "file", "", () => Ui.Run(WorkspaceActions.AddServer));
        AppCommands.Add("sync.now", "win.sync.now", "sync", "", () => Ui.Run(() => SyncActions.SyncNow(Workspaces.ActiveId)), false, () => Workspaces.Active is { } w && (w.IsServer || w.Hosted));
        AppCommands.Add("sync.issues", "win.sync.issues", "sync", "", () => SyncIssuesDialog.Show(Workspaces.ActiveId), false, () => Workspaces.Active is { } w && (w.IsServer || w.Hosted));
        AppCommands.Add("settings.open", "nav.settings", "app", "Ctrl+,", () => SettingsWindow.Open(""));
        AppCommands.Add("settings.shortcuts", "win.settings.shortcuts", "app", "", () => SettingsWindow.Open("shortcuts"));
        AppCommands.Add("view.zoom_in", "win.cmd.zoomIn", "view", "Ctrl+=", () => Zoom(0.1));
        AppCommands.Add("view.zoom_out", "win.cmd.zoomOut", "view", "Ctrl+-", () => Zoom(-0.1));
        AppCommands.Add("view.zoom_reset", "win.cmd.zoomReset", "view", "Ctrl+0", () => Zoom(0));
        AppCommands.Add("app.diagnostics", "win.about.diagnostics", "app", "", Diagnostics.Show);
        AppCommands.Add("app.quit", "win.tray.quit", "app", "Ctrl+Q", Quit);
    }

    private void CycleTab(int d)
    {
        var g = Workbench.ActiveGroup;
        if (g.Tabs.Count < 2) return;
        Workbench.Activate(g, (g.ActiveIndex + d + g.Tabs.Count) % g.Tabs.Count);
    }

    private void Zoom(double delta)
    {
        var z = delta == 0 ? 1 : Math.Round(Clamp(Settings.Zoom + delta, 0.67, 2), 2);
        AppHost.SetAppearance(Json.O("zoom", z));
    }

    private void OnKey(object sender, KeyEventArgs e)
    {
        if (e.Handled) return;
        var focused = Keyboard.FocusedElement as DependencyObject;
        var inText = focused is System.Windows.Controls.Primitives.TextBoxBase or PasswordBox or ICSharpCode.AvalonEdit.Editing.TextArea;
        if (AppCommands.TryHandle(e, inText)) e.Handled = true;
    }

    /// <summary>鼠标侧键：后退 / 前进</summary>
    private void OnMouseButtons(object sender, MouseButtonEventArgs e)
    {
        if (e.ChangedButton == MouseButton.XButton1) { Workbench.Navigate(Workbench.ActiveGroup, true); e.Handled = true; }
        else if (e.ChangedButton == MouseButton.XButton2) { Workbench.Navigate(Workbench.ActiveGroup, false); e.Handled = true; }
    }

    // ================= 标题、横条 =================

    private void UpdateTitle()
    {
        var w = Workspaces.Active;
        var t = Workbench.ActiveTab;
        var app = L.IsZh ? "柠檬笔记" : "Lemon Note";
        Title = (t != null && t.Title.Length > 0 ? t.Title + " - " : "") + (w != null ? w.DisplayName + " - " : "") + app;
    }

    private void UpdateBanner()
    {
        if (Core.State is Core.Phase.Exited or Core.Phase.Failed)
        {
            banner.Child = K.Box(K.Row(10, K.Icon("warning", 16, TK.Danger), K.Grow(K.Text(L.T("win.core.exitedBanner"), 13.5, TK.Text, wrap: true)),
                K.Button(L.T("desktop.core.restart"), () => Ui.Run(AppHost.RestartCore), "refresh")), TK.DangerSoft, 0, null, new Thickness(16, 8, 16, 8));
            banner.Visibility = Visibility.Visible;
        }
        else banner.Visibility = Visibility.Collapsed;
    }

    // ================= 关闭、托盘 =================

    private void OnClosing(object? sender, System.ComponentModel.CancelEventArgs e)
    {
        SavePlacement();
        Workbench.SaveLayout();
        if (!Quitting && AppHost.ShouldMinimizeToTray())
        {
            e.Cancel = true;
            Hide();
            AppHost.ShowTray(true);
            return;
        }
        if (!AppHost.ConfirmQuit())
        {
            e.Cancel = true;
            Quitting = false;
            return;
        }
        // 关闭前提交各页面还没提交的改动（核心退出前会刷外箱，§5.2）
        foreach (var g in Workbench.Groups()) g.View?.SaveCurrent();
        PageView.FlushAll();
    }

    public void Quit()
    {
        Quitting = true;
        Close();
    }

    public void ShowFromTray()
    {
        Show();
        if (WindowState == WindowState.Minimized) WindowState = WindowState.Normal;
        Activate();
        Topmost = true;
        Topmost = false;
        Focus();
    }

    // ================= 窗口位置 =================

    private void RestorePlacement()
    {
        var w = UiState.Section("window");
        Width = Math.Max(MinWidth, w.Num("w", 1280));
        Height = Math.Max(MinHeight, w.Num("h", 820));
        if (w.Has("x") && OnScreen(w.Num("x"), w.Num("y"), Width))
        {
            WindowStartupLocation = WindowStartupLocation.Manual;
            Left = w.Num("x");
            Top = w.Num("y");
        }
        else WindowStartupLocation = WindowStartupLocation.CenterScreen;
        if (w.Bool("max")) WindowState = WindowState.Maximized;
    }

    private void SavePlacement()
    {
        var w = UiState.Section("window");
        w["max"] = WindowState == WindowState.Maximized;
        var rb = RestoreBounds;
        if (!rb.IsEmpty)
        {
            w["x"] = rb.Left;
            w["y"] = rb.Top;
            w["w"] = rb.Width;
            w["h"] = rb.Height;
        }
        UiState.Changed();
    }

    private static bool OnScreen(double left, double top, double width)
    {
        var vl = SystemParameters.VirtualScreenLeft;
        var vt = SystemParameters.VirtualScreenTop;
        return left + width - 80 > vl && left + 80 < vl + SystemParameters.VirtualScreenWidth && top >= vt - 8 && top + 40 < vt + SystemParameters.VirtualScreenHeight;
    }

    private void FixMaximizedMargin()
    {
        if (WindowState != WindowState.Maximized)
        {
            root.Margin = new Thickness(0);
            return;
        }
        double px = 8;
        try { px = GetSystemMetrics(32) + GetSystemMetrics(92); }
        catch { }
        var scale = 1.0;
        try { scale = VisualTreeHelper.GetDpi(this).DpiScaleX; }
        catch { }
        root.Margin = new Thickness(px / scale);
    }

    [DllImport("user32.dll")]
    private static extern int GetSystemMetrics(int index);

    // ================= 窗口按钮与 Windows 11 贴靠布局 =================

    public void ToggleMaximize() => WindowState = WindowState == WindowState.Maximized ? WindowState.Normal : WindowState.Maximized;

    private static Btn CaptionButton(CaptionKind kind, Action click, bool danger = false)
    {
        var b = new Btn { Width = 46, Height = 40, CornerRadius = new CornerRadius(0), Child = new CaptionGlyph(kind), HoverKey = danger ? null : TK.Hover, PressedKey = danger ? null : TK.Pressed, Focusable = false };
        if (danger)
        {
            b.MouseEnter += (_, _) => { b.Background = Theme.BrushOf(Colors2.Parse("#c42b1c")); b.SetValue(TextElement2.ForegroundProperty, Brushes.White); };
            b.MouseLeave += (_, _) => { b.Background = Brushes.Transparent; b.SetResourceReference(TextElement2.ForegroundProperty, TK.Text); };
        }
        b.SetResourceReference(TextElement2.ForegroundProperty, TK.Text);
        b.Click += click;
        b.Cursor = Cursors.Arrow;
        AutomationProperties2.SetName(b, kind.ToString());
        return b;
    }

    private IntPtr WndProc(IntPtr hwnd, int msg, IntPtr wParam, IntPtr lParam, ref bool handled)
    {
        const int WM_NCHITTEST = 0x0084, WM_NCLBUTTONDOWN = 0x00A1, WM_NCLBUTTONUP = 0x00A2, WM_NCMOUSELEAVE = 0x02A2, WM_NCMOUSEMOVE = 0x00A0, HTMAXBUTTON = 9;
        switch (msg)
        {
            case WM_NCHITTEST:
            {
                var lp = lParam.ToInt64();
                var pt = new Point((short)(lp & 0xFFFF), (short)((lp >> 16) & 0xFFFF));
                try
                {
                    if (!maxButton.IsVisible) break;
                    var local = maxButton.PointFromScreen(pt);
                    if (local.X >= 0 && local.Y >= 0 && local.X < maxButton.ActualWidth && local.Y < maxButton.ActualHeight)
                    {
                        SetMaxHover(true);
                        handled = true;
                        return new IntPtr(HTMAXBUTTON);
                    }
                }
                catch { }
                SetMaxHover(false);
                break;
            }
            case WM_NCLBUTTONDOWN when wParam.ToInt32() == HTMAXBUTTON:
                maxPressed = true;
                SetMaxHover(true);
                handled = true;
                return IntPtr.Zero;
            case WM_NCLBUTTONUP when wParam.ToInt32() == HTMAXBUTTON:
                if (maxPressed) ToggleMaximize();
                maxPressed = false;
                handled = true;
                return IntPtr.Zero;
            case WM_NCMOUSEMOVE when wParam.ToInt32() != HTMAXBUTTON:
            case WM_NCMOUSELEAVE:
                maxPressed = false;
                SetMaxHover(false);
                break;
        }
        return IntPtr.Zero;
    }

    private void SetMaxHover(bool hover)
    {
        if (maxHover == hover && !maxPressed) return;
        maxHover = hover;
        if (hover) maxButton.SetResourceReference(Border.BackgroundProperty, maxPressed ? TK.Pressed : TK.Hover);
        else maxButton.Background = Brushes.Transparent;
    }
}

/// <summary>TextElement.ForegroundProperty 的简写（标题栏按钮用）</summary>
internal static class TextElement2
{
    public static readonly DependencyProperty ForegroundProperty = System.Windows.Documents.TextElement.ForegroundProperty;
}

internal enum CaptionKind { Minimize, Maximize, Restore, Close }

/// <summary>标题栏按钮的线条图标（最小化、最大化、还原、关闭），按设备像素对齐</summary>
internal sealed class CaptionGlyph : FrameworkElement
{
    private CaptionKind kind;

    public static readonly DependencyProperty ForegroundProperty = System.Windows.Documents.TextElement.ForegroundProperty.AddOwner(typeof(CaptionGlyph),
        new FrameworkPropertyMetadata(Brushes.Black, FrameworkPropertyMetadataOptions.Inherits | FrameworkPropertyMetadataOptions.AffectsRender));

    public CaptionGlyph(CaptionKind kind)
    {
        this.kind = kind;
        Width = 10;
        Height = 10;
        IsHitTestVisible = false;
        HorizontalAlignment = HorizontalAlignment.Center;
        VerticalAlignment = VerticalAlignment.Center;
    }

    public CaptionKind Kind
    {
        get => kind;
        set { kind = value; InvalidateVisual(); }
    }

    protected override void OnRender(DrawingContext dc)
    {
        var ppd = VisualTreeHelper.GetDpi(this).PixelsPerDip;
        var t = 1 / ppd;
        var pen = new Pen((Brush)GetValue(ForegroundProperty), t);
        double S(double v) => Math.Round(v * ppd) / ppd + t / 2;
        switch (kind)
        {
            case CaptionKind.Minimize:
                dc.DrawLine(pen, new Point(0, S(5)), new Point(10, S(5)));
                break;
            case CaptionKind.Maximize:
                dc.DrawRectangle(null, pen, new Rect(S(0), S(0), 9, 9));
                break;
            case CaptionKind.Restore:
                dc.DrawRectangle(null, pen, new Rect(S(0), S(2), 7, 7));
                dc.DrawLine(pen, new Point(S(2), S(2)), new Point(S(2), S(0)));
                dc.DrawLine(pen, new Point(S(2), S(0)), new Point(S(9), S(0)));
                dc.DrawLine(pen, new Point(S(9), S(0)), new Point(S(9), S(7)));
                dc.DrawLine(pen, new Point(S(9), S(7)), new Point(S(7), S(7)));
                break;
            case CaptionKind.Close:
                var p2 = new Pen(pen.Brush, t * 1.1) { StartLineCap = PenLineCap.Square, EndLineCap = PenLineCap.Square };
                dc.DrawLine(p2, new Point(0, 0), new Point(10, 10));
                dc.DrawLine(p2, new Point(10, 0), new Point(0, 10));
                break;
        }
    }
}
