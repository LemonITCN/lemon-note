using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shell;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>拖动中的标签（拖放只在本进程内，数据格式里放个标记，真正的对象在这里）</summary>
internal static class TabDrag
{
    public const string Format = "LemonNote.Tab";
    public const string PageFormat = "LemonNote.Page";
    public static PaneGroup? From;
    public static TabState? Tab;
}

/// <summary>一个分屏格子：标签栏 + 当前标签的内容 + 拖放分屏的提示层</summary>
internal sealed class PaneView : Grid
{
    private readonly Workbench wb;
    private readonly PaneGroup group;
    private readonly StackPanel strip = new() { Orientation = Orientation.Horizontal };
    private readonly Border stripHost = new();
    private readonly Border content = new();
    private readonly Border dropHint = new() { Visibility = Visibility.Collapsed, IsHitTestVisible = false };
    private readonly Border focusLine = new() { Height = 2, VerticalAlignment = VerticalAlignment.Top, Visibility = Visibility.Collapsed, IsHitTestVisible = false };
    private ITabView? current;
    private TabState? currentState;
    private Point dragStart;
    private TabState? pressTab;

    public ITabView? Current => current;

    public PaneView(Workbench wb, PaneGroup group)
    {
        LiveObjects.Track(this, "live.pane_view");
        this.wb = wb;
        this.group = group;
        RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        SetResourceReference(BackgroundProperty, TK.Bg);

        var back = K.IconButton("chevron-left", L.T("win.nav.back"), () => wb.Navigate(group, true), 16, 28);
        var fwd = K.IconButton("chevron-right", L.T("win.nav.forward"), () => wb.Navigate(group, false), 16, 28);
        var add = K.IconButton("plus", L.T("win.tab.new") + " (Ctrl+T)", () => { wb.Focus(group); wb.NewTab(); }, 15, 28);
        var sv = new ScrollViewer { Content = strip, HorizontalScrollBarVisibility = ScrollBarVisibility.Hidden, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        sv.PreviewMouseWheel += (_, e) =>
        {
            sv.ScrollToHorizontalOffset(sv.HorizontalOffset - e.Delta / 2.0);
            e.Handled = true;
        };
        var bar = new Grid { Height = 40 };
        bar.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        bar.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        var nav = K.Row(0, K.Gap(6), back, fwd, K.Gap(4));
        bar.Children.Add(nav);
        var tabsRow = K.Row(2, K.Grow(sv, 0), add);
        tabsRow.Margin = new Thickness(0, 6, 0, 0);
        tabsRow.VerticalAlignment = VerticalAlignment.Bottom;
        Grid.SetColumn(tabsRow, 1);
        bar.Children.Add(tabsRow);
        stripHost.Child = bar;
        stripHost.BorderThickness = new Thickness(0, 0, 0, 1);
        stripHost.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        stripHost.SetResourceReference(Border.BackgroundProperty, TK.Bg);
        stripHost.AllowDrop = true;
        stripHost.DragOver += OnStripDragOver;
        stripHost.Drop += OnStripDrop;
        stripHost.MouseLeftButtonDown += (_, e) =>
        {
            if (e.ClickCount == 2 && e.OriginalSource == bar) MainWindow.Instance?.ToggleMaximize();
        };
        Children.Add(stripHost);
        Grid.SetRow(content, 1);
        Children.Add(content);
        Grid.SetRow(dropHint, 1);
        dropHint.SetResourceReference(Border.BackgroundProperty, TK.AccentSoft);
        dropHint.SetResourceReference(Border.BorderBrushProperty, TK.Accent);
        dropHint.BorderThickness = new Thickness(2);
        Children.Add(dropHint);
        focusLine.SetResourceReference(Border.BackgroundProperty, TK.Accent);
        Grid.SetRow(focusLine, 1);
        Children.Add(focusLine);
        content.AllowDrop = true;
        content.PreviewDragOver += OnContentDragOver;
        content.PreviewDragLeave += (_, _) => dropHint.Visibility = Visibility.Collapsed;
        content.PreviewDrop += OnContentDrop;
        PreviewMouseDown += (_, _) => wb.Focus(group);
        // 右上角的窗口按钮压在最右上那个格子的标签栏上：给它留出位置
        LayoutUpdated += (_, _) => UpdateCaptionInset();
    }

    private bool inset;

    private void UpdateCaptionInset()
    {
        var w = Window.GetWindow(this);
        if (w == null || !IsVisible) return;
        bool want;
        try
        {
            var p = TranslatePoint(new Point(ActualWidth, 0), w);
            want = p.Y < 4 && Math.Abs(p.X - ((MainWindow?)w)?.MainAreaRight ?? 0) < 4;
        }
        catch { return; }
        if (want == inset) return;
        inset = want;
        stripHost.Padding = new Thickness(0, 0, want ? MainWindow.CaptionButtonsWidth : 0, 0);
    }

    public void SetFocused(bool on) => focusLine.Visibility = on ? Visibility.Visible : Visibility.Collapsed;

    public void DetachFromParent() => Region.Detach(this);

    // ================= 标签栏 =================

    public void Refresh()
    {
        RefreshStrip();
        ShowActive(force: false);
    }

    public void RefreshStrip()
    {
        strip.Children.Clear();
        for (var i = 0; i < group.Tabs.Count; i++) strip.Children.Add(TabItem(group.Tabs[i], i == group.ActiveIndex));
    }

    private FrameworkElement TabItem(TabState t, bool active)
    {
        var title = t.Title.Length > 0 ? t.Title : t.Kind == "new" ? L.T("win.tab.new") : L.T("common.untitled");
        var icon = t.Kind switch
        {
            "graph" => (FrameworkElement)K.Icon("graph", 15, TK.Text2),
            "file" => K.Icon(FileIcons.For(t.Title), 15, TK.Text2),
            "new" => K.Icon("page-empty", 15, TK.Text3),
            _ => PageIcon.Make(t.Icon, "page", 15),
        };
        var text = K.Text(title, 13, active ? TK.Text : TK.Text2, active ? FontWeights.Medium : FontWeights.Normal);
        text.MaxWidth = 180;
        var close = K.IconButton(t.Pinned ? "pin" : "close", t.Pinned ? L.T("win.tab.unpin") : L.T("common.close") + " (Ctrl+W)", () =>
        {
            if (t.Pinned) wb.TogglePin(group, t);
            else wb.CloseTab(group, t);
        }, 12, 20);
        close.Visibility = active || t.Pinned ? Visibility.Visible : Visibility.Hidden;
        var b = new Btn
        {
            Child = K.Row(6, icon, text, close), Padding = new Thickness(10, 0, 4, 0), Height = 33, CornerRadius = new CornerRadius(6, 6, 0, 0),
            NormalKey = active ? TK.Bg : null, HoverKey = active ? TK.Bg : TK.Hover, PressedKey = active ? TK.Bg : TK.Pressed, Margin = new Thickness(0, 0, 1, -1),
            BorderThickness = active ? new Thickness(1, 1, 1, 0) : new Thickness(0), MinWidth = 90,
        };
        if (active) b.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        b.UpdateLook();
        WindowChrome.SetIsHitTestVisibleInChrome(b, true);
        b.MouseEnter += (_, _) => close.Visibility = Visibility.Visible;
        b.MouseLeave += (_, _) => { if (!active && !t.Pinned) close.Visibility = Visibility.Hidden; };
        b.PreviewMouseLeftButtonDown += (_, e) =>
        {
            dragStart = e.GetPosition(this);
            pressTab = t;
        };
        b.PreviewMouseMove += (_, e) =>
        {
            if (e.LeftButton != MouseButtonState.Pressed || pressTab != t) return;
            var p = e.GetPosition(this);
            if (Math.Abs(p.X - dragStart.X) < SystemParameters.MinimumHorizontalDragDistance && Math.Abs(p.Y - dragStart.Y) < SystemParameters.MinimumVerticalDragDistance) return;
            pressTab = null;
            TabDrag.From = group;
            TabDrag.Tab = t;
            try { DragDrop.DoDragDrop(b, new DataObject(TabDrag.Format, t.Key), DragDropEffects.Move); }
            finally
            {
                TabDrag.From = null;
                TabDrag.Tab = null;
                foreach (var g in wb.Groups()) g.View?.HideHint();
            }
        };
        b.Click += () => wb.Activate(group, group.Tabs.IndexOf(t));
        b.MouseDown += (_, e) =>
        {
            if (e.ChangedButton == MouseButton.Middle)
            {
                e.Handled = true;
                wb.CloseTab(group, t);
            }
        };
        b.ContextMenu = K.Menu(new MenuSpec?[]
        {
            new(L.T("common.close"), () => wb.CloseTab(group, t), "close", "Ctrl+W"),
            new(L.T("win.tab.closeOthers"), () => wb.CloseOthers(group, t)),
            new(t.Pinned ? L.T("win.tab.unpin") : L.T("win.tab.pin"), () => wb.TogglePin(group, t), "pin"),
            MenuSpec.Sep,
            new(L.T("win.pane.splitRight"), () => { wb.Activate(group, group.Tabs.IndexOf(t)); wb.Split(group, "right"); }, "columns"),
            new(L.T("win.pane.splitDown"), () => { wb.Activate(group, group.Tabs.IndexOf(t)); wb.Split(group, "bottom"); }, "columns"),
        });
        K.Tip(b, title);
        return b;
    }

    // ================= 内容 =================

    public void SaveCurrent()
    {
        if (current != null && currentState != null) current.Save(currentState);
    }

    public void ShowActive(bool force)
    {
        var t = group.Active;
        if (!force && t != null && ReferenceEquals(t, currentState) && current != null) return;
        SaveCurrent();
        DisposeView();
        currentState = t;
        if (t == null)
        {
            // 空分组的新标签页也要记在 current 上，切换工作区 / 关闭时才会被释放（原来直接塞进内容区，每次切换漏一个）
            var blank = new NewTabView(wb, group, null);
            current = blank;
            content.Child = blank;
            return;
        }
        try
        {
            current = TabViews.Create(wb, group, t);
            content.Child = current.Element;
        }
        catch (Exception e)
        {
            Log.Error("打开标签出错：" + e);
            content.Child = K.Margin(K.Error(Errors.Text(e)), 40);
        }
        RefreshStrip();
    }

    public void DisposeView()
    {
        if (current == null) return;
        var c = current;
        current = null;
        content.Child = null;
        try { c.Dispose(); }
        catch (Exception e) { Log.Error("释放标签视图出错：" + e); }
    }

    public void HideHint() => dropHint.Visibility = Visibility.Collapsed;

    // ================= 拖放：标签栏里排序 / 拖进来；内容区边缘分屏 =================

    private int StripIndexAt(DragEventArgs e)
    {
        for (var i = 0; i < strip.Children.Count; i++)
        {
            var c = (FrameworkElement)strip.Children[i];
            var p = e.GetPosition(c);
            if (p.X < c.ActualWidth / 2) return i;
        }
        return strip.Children.Count;
    }

    private static bool IsOurDrag(DragEventArgs e) => e.Data.GetDataPresent(TabDrag.Format) || e.Data.GetDataPresent(TabDrag.PageFormat);

    private void OnStripDragOver(object sender, DragEventArgs e)
    {
        if (!IsOurDrag(e)) return;
        e.Effects = DragDropEffects.Move;
        e.Handled = true;
    }

    private void OnStripDrop(object sender, DragEventArgs e)
    {
        if (e.Data.GetDataPresent(TabDrag.Format) && TabDrag.From != null && TabDrag.Tab != null)
        {
            wb.MoveTab(TabDrag.From, TabDrag.Tab, group, StripIndexAt(e));
            e.Handled = true;
        }
        else if (e.Data.GetData(TabDrag.PageFormat) is string pageId)
        {
            wb.Focus(group);
            wb.Open(new TabState { Ws = wb.Ws, Kind = "page", Target = pageId }, true, group);
            e.Handled = true;
        }
    }

    private string EdgeAt(DragEventArgs e)
    {
        var p = e.GetPosition(content);
        var w = Math.Max(1, content.ActualWidth);
        var h = Math.Max(1, content.ActualHeight);
        var dx = p.X / w;
        var dy = p.Y / h;
        var m = Math.Min(Math.Min(dx, 1 - dx), Math.Min(dy, 1 - dy));
        if (m > 0.22) return "center";
        if (m == dx) return "left";
        if (m == 1 - dx) return "right";
        if (m == dy) return "top";
        return "bottom";
    }

    private void OnContentDragOver(object sender, DragEventArgs e)
    {
        if (!IsOurDrag(e)) return;
        var edge = EdgeAt(e);
        var w = content.ActualWidth;
        var h = content.ActualHeight;
        dropHint.Margin = edge switch
        {
            "left" => new Thickness(0, 0, w / 2, 0),
            "right" => new Thickness(w / 2, 0, 0, 0),
            "top" => new Thickness(0, 0, 0, h / 2),
            "bottom" => new Thickness(0, h / 2, 0, 0),
            _ => new Thickness(0),
        };
        dropHint.Visibility = Visibility.Visible;
        e.Effects = DragDropEffects.Move;
        e.Handled = true;
    }

    private void OnContentDrop(object sender, DragEventArgs e)
    {
        dropHint.Visibility = Visibility.Collapsed;
        if (!IsOurDrag(e)) return;
        var edge = EdgeAt(e);
        e.Handled = true;
        if (e.Data.GetDataPresent(TabDrag.Format) && TabDrag.From != null && TabDrag.Tab != null)
        {
            if (edge == "center") wb.MoveTab(TabDrag.From, TabDrag.Tab, group, group.Tabs.Count);
            else if (!(ReferenceEquals(TabDrag.From, group) && group.Tabs.Count == 1)) wb.Split(group, edge, TabDrag.Tab, TabDrag.From);
            return;
        }
        if (e.Data.GetData(TabDrag.PageFormat) is string pageId)
        {
            var t = new TabState { Ws = wb.Ws, Kind = "page", Target = pageId };
            if (edge == "center") wb.Open(t, true, group);
            else wb.Split(group, edge, t);
        }
    }
}

/// <summary>标签内容的工厂</summary>
internal static class TabViews
{
    public static ITabView Create(Workbench wb, PaneGroup g, TabState t) => t.Kind switch
    {
        "page" => new PageView(wb, t),
        "graph" => new GraphTab(wb, t),
        "file" => new FilePreviewTab(wb, t),
        _ => new NewTabView(wb, g, t),
    };
}

/// <summary>新标签页：最近访问的页面与几个常用入口</summary>
internal sealed class NewTabView : Border, ITabView
{
    private readonly CountedResource counted = new("tab");

    public NewTabView(Workbench wb, PaneGroup g, TabState? t)
    {
        SetResourceReference(BackgroundProperty, TK.Bg);
        var list = new StackPanel();
        var col = K.Col(6,
            K.Title(L.T("win.tab.new"), 22),
            K.Gap(8),
            K.Row(8,
                K.Button(L.T("win.cmd.quickSwitch"), QuickSwitcher.Show, "search"),
                K.Button(L.T("nav.newPage"), () => Ui.Run(() => PageActions.NewPage()), "new-page"),
                K.Button(L.T("win.daily.today"), () => Ui.Run(() => Daily.OpenToday()), "calendar"),
                K.Button(L.T("win.graph.title"), () => wb.OpenGraph(false), "graph")),
            K.Gap(16),
            K.Text(L.T("nav.recent"), 13, TK.Text3, FontWeights.Medium),
            list);
        col.MaxWidth = 640;
        col.Margin = new Thickness(48, 64, 48, 48);
        col.HorizontalAlignment = HorizontalAlignment.Center;
        if (Workspaces.Items.Count == 0)
        {
            // 第一次启动、还没有任何工作区：新标签页换成上手入口（原来照样显示「新建页面」「今天的日记」，点了没有反应）
            col.Children.Clear();
            col.Children.Add(K.Title(L.T("desktop.app_name"), 22));
            col.Children.Add(K.Gap(6));
            col.Children.Add(K.Text(L.T("win.welcome.tip"), 14, TK.Text2, wrap: true));
            col.Children.Add(K.Gap(16));
            col.Children.Add(K.Row(8,
                K.Primary(L.T("win.ws.newVault"), () => Ui.Run(WorkspaceActions.PickAndCreateVault)),
                K.Button(L.T("win.ws.openVault"), () => Ui.Run(WorkspaceActions.PickAndOpenVault), "folder")));
            col.Children.Add(K.Gap(8));
            col.Children.Add(K.Row(8,
                K.Button(L.T("win.ws.importObsidian"), () => Ui.Run(WorkspaceActions.ImportObsidian), "download"),
                K.Button(L.T("win.ws.addServer"), () => Ui.Run(WorkspaceActions.AddServer), "server")));
        }
        Child = K.Scroll(col);
        if (Workspaces.ActiveId.Length > 0 && Workspaces.Items.Count > 0)
            Ui.Run(async () =>
            {
                try
                {
                    var r = await Api.Get(Workspaces.ActiveId, "/api/recent");
                    foreach (var p in r.ArrOrEmpty("pages").Objs().Take(12).Select(PageMeta.From))
                    {
                        var b = new Btn { Child = K.Row(8, PageIcon.Make(p.Icon, p.Kind, 16), K.Text(p.DisplayTitle, 14), K.Spacer(), K.Faint(Fmt.Relative(p.UpdatedAt))), Padding = new Thickness(8, 6, 8, 6), CornerRadius = new CornerRadius(5) };
                        var id = p.Id;
                        b.Click += () => wb.OpenPage(Workspaces.ActiveId, id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
                        list.Children.Add(b);
                    }
                }
                catch (Exception e) { list.Children.Add(K.Faint(Errors.Text(e))); }
            });
    }

    public FrameworkElement Element => this;
    public void Save(TabState state) { }
    public void FocusContent() => Focus();
    public void Dispose() => counted.Dispose();
}
