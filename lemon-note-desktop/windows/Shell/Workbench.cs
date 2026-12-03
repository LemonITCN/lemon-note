using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 一个标签的轻量状态（§13.8：不可见的标签只保留这些，视图与页面数据全部释放）。
/// Kind：page（页面或数据库）/ graph（全库图谱）/ file（文件预览：Target 是本机路径或 file:附件 id）/ new（新标签页）。
/// </summary>
internal sealed class TabState
{
    public string Ws = "";
    public string Kind = "new";
    public string Target = "";
    public string Title = "";
    public string Icon = "";
    public bool Pinned;
    public double Scroll;
    public JObj? Sel;
    /// <summary>前进后退（同一个标签里的导航历史，存 kind|target）</summary>
    public readonly List<string> Back = new();
    public readonly List<string> Forward = new();
    /// <summary>打开后要定位的块（链接带 #块 id、大纲点击）</summary>
    public string Anchor = "";

    public JObj ToJson() => Json.O("ws", Ws, "kind", Kind, "target", Target, "title", Title, "icon", Icon, "pinned", Pinned, "scroll", Math.Round(Scroll));

    public static TabState From(JObj o) => new()
    {
        Ws = o.Str("ws"), Kind = o.Str("kind", "new"), Target = o.Str("target"), Title = o.Str("title"), Icon = o.Str("icon"), Pinned = o.Bool("pinned"), Scroll = o.Num("scroll"),
    };

    public string Key => Kind + "|" + Target;
}

/// <summary>标签内容视图（页面、图谱、文件预览、新标签页）</summary>
internal interface ITabView : IDisposable
{
    FrameworkElement Element { get; }
    /// <summary>离开（切到别的标签、关闭）前把滚动位置、选区写回状态</summary>
    void Save(TabState state);
    void FocusContent();
}

internal abstract class PaneNode
{
    public SplitNode? Parent;
}

/// <summary>一组标签（一个分屏格子）</summary>
internal sealed class PaneGroup : PaneNode
{
    public readonly List<TabState> Tabs = new();
    public int ActiveIndex;
    public PaneView? View;
    public TabState? Active => ActiveIndex >= 0 && ActiveIndex < Tabs.Count ? Tabs[ActiveIndex] : null;
}

/// <summary>分屏：横向（左右）或纵向（上下），任意嵌套</summary>
internal sealed class SplitNode : PaneNode
{
    public bool Vertical;
    public readonly List<PaneNode> Children = new();
    public readonly List<double> Ratios = new();
}

/// <summary>
/// 多标签与分屏（§13.8，同 Obsidian）：Ctrl+T 新标签、Ctrl+W 关闭、Ctrl+Shift+T 恢复、中键关闭、拖动排序、固定标签；
/// 标签拖到格子的左 / 右 / 上 / 下边缘或命令「向右分屏」「向下分屏」分屏，任意嵌套；按工作区记住布局（客户端设置 layouts）。
/// 每个格子只有当前标签有真正的视图，切走的标签释放视图（§14.8）。
/// </summary>
internal sealed class Workbench : Border
{
    public PaneNode Root;
    public PaneGroup ActiveGroup;
    private string ws = "";
    private readonly List<TabState> closed = new();
    public readonly Observable ActiveChanged = new();

    public Workbench()
    {
        var g = new PaneGroup();
        Root = g;
        ActiveGroup = g;
        Workspaces.ActiveChanged.Watch(this, OnWorkspaceChanged);
        Loaded += (_, _) => { if (ws.Length == 0) OnWorkspaceChanged(); };
    }

    public string Ws => ws;
    public TabState? ActiveTab => ActiveGroup.Active;

    /// <summary>当前页面视图（右侧面板、命令用）</summary>
    public PageView? ActivePage => ActiveGroup.View?.Current as PageView;

    public IEnumerable<PaneGroup> Groups()
    {
        IEnumerable<PaneGroup> Walk(PaneNode n) => n is PaneGroup g ? new[] { g } : ((SplitNode)n).Children.SelectMany(Walk);
        return Walk(Root);
    }

    // ================= 工作区切换：保存旧布局、恢复新布局 =================

    private void OnWorkspaceChanged()
    {
        var next = Workspaces.ActiveId;
        if (next == ws && Child != null) return;
        if (ws.Length > 0) SaveLayout();
        DisposeAll();
        ws = next;
        RestoreLayout();
        Rebuild();
        ActiveChanged.Notify();
    }

    public void SaveLayout()
    {
        if (ws.Length == 0) return;
        foreach (var g in Groups()) if (g.View?.Current is { } v && g.Active is { } t) v.Save(t);
        JObj Ser(PaneNode n) => n switch
        {
            PaneGroup g => Json.O("tabs", new JArr(g.Tabs.Select(t => (object?)t.ToJson())), "active", g.ActiveIndex, "focus", ReferenceEquals(g, ActiveGroup)),
            SplitNode s => Json.O("split", s.Vertical ? "v" : "h", "children", new JArr(s.Children.Select(c => (object?)Ser(c))), "ratios", Json.A(s.Ratios)),
            _ => new JObj(),
        };
        UiState.SetLayout(ws, Ser(Root));
    }

    private void RestoreLayout()
    {
        PaneGroup? focus = null;
        PaneNode De(JObj o)
        {
            if (o.Str("split").Length > 0)
            {
                var s = new SplitNode { Vertical = o.Str("split") == "v" };
                foreach (var c in o.ArrOrEmpty("children").Objs())
                {
                    var child = De(c);
                    child.Parent = s;
                    s.Children.Add(child);
                }
                var ratios = o.ArrOrEmpty("ratios").Select(x => Json.AsNumber(x, 1)).ToList();
                for (var i = 0; i < s.Children.Count; i++) s.Ratios.Add(i < ratios.Count && ratios[i] > 0 ? ratios[i] : 1);
                if (s.Children.Count == 0) return new PaneGroup();
                if (s.Children.Count == 1)
                {
                    s.Children[0].Parent = null;
                    return s.Children[0];
                }
                return s;
            }
            var g = new PaneGroup();
            foreach (var t in o.ArrOrEmpty("tabs").Objs())
            {
                var ts = TabState.From(t);
                ts.Ws = ws;
                g.Tabs.Add(ts);
            }
            g.ActiveIndex = Math.Max(0, Math.Min(g.Tabs.Count - 1, o.Int("active")));
            if (o.Bool("focus")) focus = g;
            return g;
        }
        var saved = ws.Length > 0 ? UiState.Layout(ws) : null;
        var startup = Settings.StartupOpen;
        Root = saved != null && startup == "last" ? De(saved) : new PaneGroup();
        ActiveGroup = focus ?? Groups().First();
    }

    private void DisposeAll()
    {
        foreach (var g in Groups())
        {
            g.View?.DisposeView();
            g.View = null;
        }
    }

    // ================= 构建界面 =================

    public void Rebuild()
    {
        foreach (var g in Groups()) g.View?.DetachFromParent();
        Child = Build(Root);
        foreach (var g in Groups())
        {
            g.View ??= new PaneView(this, g);
            g.View.Refresh();
        }
        UpdateFocusLook();
    }

    private FrameworkElement Build(PaneNode n)
    {
        if (n is PaneGroup g)
        {
            g.View ??= new PaneView(this, g);
            return g.View;
        }
        var s = (SplitNode)n;
        var grid = new Grid();
        for (var i = 0; i < s.Children.Count; i++)
        {
            var star = new GridLength(s.Ratios.Count > i ? s.Ratios[i] : 1, GridUnitType.Star);
            if (s.Vertical)
            {
                if (i > 0) grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
                grid.RowDefinitions.Add(new RowDefinition { Height = star, MinHeight = 120 });
            }
            else
            {
                if (i > 0) grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                grid.ColumnDefinitions.Add(new ColumnDefinition { Width = star, MinWidth = 240 });
            }
        }
        var cell = 0;
        for (var i = 0; i < s.Children.Count; i++)
        {
            if (i > 0)
            {
                var sp = new GridSplitter { ResizeBehavior = GridResizeBehavior.PreviousAndNext, Background = Brushes.Transparent };
                var line = new Border();
                line.SetResourceReference(Border.BackgroundProperty, TK.Border);
                if (s.Vertical)
                {
                    sp.Height = 5;
                    sp.HorizontalAlignment = HorizontalAlignment.Stretch;
                    Grid.SetRow(sp, cell);
                    line.Height = 1;
                    Grid.SetRow(line, cell);
                }
                else
                {
                    sp.Width = 5;
                    sp.VerticalAlignment = VerticalAlignment.Stretch;
                    Grid.SetColumn(sp, cell);
                    line.Width = 1;
                    Grid.SetColumn(line, cell);
                }
                grid.Children.Add(line);
                var captured = s;
                sp.DragCompleted += (_, _) => SaveRatios(captured, grid);
                grid.Children.Add(sp);
                cell++;
            }
            var child = Build(s.Children[i]);
            Region.Detach(child);
            if (s.Vertical) Grid.SetRow(child, cell);
            else Grid.SetColumn(child, cell);
            grid.Children.Add(child);
            cell++;
        }
        return grid;
    }

    private void SaveRatios(SplitNode s, Grid grid)
    {
        s.Ratios.Clear();
        if (s.Vertical) foreach (var r in grid.RowDefinitions.Where(r => r.Height.IsStar)) s.Ratios.Add(Math.Max(0.05, r.ActualHeight));
        else foreach (var c in grid.ColumnDefinitions.Where(c => c.Width.IsStar)) s.Ratios.Add(Math.Max(0.05, c.ActualWidth));
        SaveLayout();
    }

    public void Focus(PaneGroup g)
    {
        if (ReferenceEquals(ActiveGroup, g)) return;
        ActiveGroup = g;
        UpdateFocusLook();
        ActiveChanged.Notify();
    }

    private void UpdateFocusLook()
    {
        var multi = Groups().Skip(1).Any();
        foreach (var g in Groups()) g.View?.SetFocused(multi && ReferenceEquals(g, ActiveGroup));
    }

    // ================= 打开 =================

    /// <summary>打开页面：当前标签里导航（Ctrl+点击、中键、Ctrl+回车时 newTab）</summary>
    public void OpenPage(string wsId, string pageId, bool newTab = false, string anchor = "")
    {
        if (wsId != ws && wsId.Length > 0)
        {
            Ui.Run(async () =>
            {
                await Workspaces.Activate(wsId);
                Open(new TabState { Ws = wsId, Kind = "page", Target = pageId, Anchor = anchor }, newTab);
            });
            return;
        }
        Open(new TabState { Ws = ws, Kind = "page", Target = pageId, Anchor = anchor }, newTab);
    }

    public void OpenGraph(bool newTab = true) => Open(new TabState { Ws = ws, Kind = "graph", Target = "", Title = L.T("win.graph.title") }, newTab);

    public void OpenFile(string target, string title, bool newTab = true) => Open(new TabState { Ws = ws, Kind = "file", Target = target, Title = title }, newTab);

    public void Open(TabState t, bool newTab, PaneGroup? group = null)
    {
        t.Ws = ws;
        var g = group ?? ActiveGroup;
        // 已经在某个标签里打开着：切过去（同一格子优先）
        var existing = g.Tabs.FindIndex(x => x.Key == t.Key);
        if (existing >= 0 && t.Anchor.Length == 0)
        {
            Activate(g, existing);
            return;
        }
        var cur = g.Active;
        if (!newTab && cur != null && !cur.Pinned)
        {
            g.View?.SaveCurrent();
            cur.Back.Add(cur.Key + "|" + cur.Title);
            cur.Forward.Clear();
            cur.Kind = t.Kind;
            cur.Target = t.Target;
            cur.Title = t.Title;
            cur.Icon = t.Icon;
            cur.Scroll = 0;
            cur.Sel = null;
            cur.Anchor = t.Anchor;
            g.View?.ShowActive(force: true);
        }
        else
        {
            g.View?.SaveCurrent();
            g.Tabs.Insert(Math.Min(g.Tabs.Count, g.ActiveIndex + 1), t);
            g.ActiveIndex = g.Tabs.IndexOf(t);
            g.View?.Refresh();
        }
        Focus(g);
        ActiveChanged.Notify();
        SaveLayout();
    }

    public void NewTab()
    {
        Open(new TabState { Ws = ws, Kind = "new", Title = L.T("win.tab.new") }, true);
    }

    public void Activate(PaneGroup g, int index)
    {
        if (index < 0 || index >= g.Tabs.Count) return;
        if (g.ActiveIndex != index)
        {
            g.View?.SaveCurrent();
            g.ActiveIndex = index;
            g.View?.Refresh();
        }
        Focus(g);
        ActiveChanged.Notify();
        SaveLayout();
    }

    public void Navigate(PaneGroup g, bool back)
    {
        var t = g.Active;
        if (t == null) return;
        var from = back ? t.Back : t.Forward;
        var to = back ? t.Forward : t.Back;
        if (from.Count == 0) return;
        g.View?.SaveCurrent();
        var entry = from[from.Count - 1];
        from.RemoveAt(from.Count - 1);
        to.Add(t.Key + "|" + t.Title);
        var parts = entry.Split(new[] { '|' }, 3);
        t.Kind = parts[0];
        t.Target = parts.Length > 1 ? parts[1] : "";
        t.Title = parts.Length > 2 ? parts[2] : "";
        t.Scroll = 0;
        g.View?.ShowActive(force: true);
        ActiveChanged.Notify();
    }

    public void CloseTab(PaneGroup g, TabState t)
    {
        var i = g.Tabs.IndexOf(t);
        if (i < 0) return;
        if (i == g.ActiveIndex) g.View?.SaveCurrent();
        closed.Add(t);
        if (closed.Count > 30) closed.RemoveAt(0);
        g.Tabs.RemoveAt(i);
        if (g.Tabs.Count == 0 && Groups().Skip(1).Any())
        {
            RemoveGroup(g);
            return;
        }
        if (g.ActiveIndex >= g.Tabs.Count || i < g.ActiveIndex) g.ActiveIndex = Math.Max(0, g.ActiveIndex - 1);
        g.View?.Refresh();
        ActiveChanged.Notify();
        SaveLayout();
    }

    public void CloseActive()
    {
        if (ActiveGroup.Active is { } t) CloseTab(ActiveGroup, t);
    }

    public void ReopenClosed()
    {
        if (closed.Count == 0) return;
        var t = closed[closed.Count - 1];
        closed.RemoveAt(closed.Count - 1);
        if (t.Ws != ws) return;
        ActiveGroup.Tabs.Insert(Math.Min(ActiveGroup.Tabs.Count, ActiveGroup.ActiveIndex + 1), t);
        ActiveGroup.ActiveIndex = ActiveGroup.Tabs.IndexOf(t);
        ActiveGroup.View?.Refresh();
        ActiveChanged.Notify();
        SaveLayout();
    }

    public void TogglePin(PaneGroup g, TabState t)
    {
        t.Pinned = !t.Pinned;
        // 固定的标签排在最前
        g.Tabs.Remove(t);
        var at = t.Pinned ? g.Tabs.Count(x => x.Pinned) : g.Tabs.Count(x => x.Pinned);
        g.Tabs.Insert(at, t);
        g.ActiveIndex = g.Tabs.IndexOf(g.Active ?? t);
        g.View?.Refresh();
        SaveLayout();
    }

    public void CloseOthers(PaneGroup g, TabState keep)
    {
        foreach (var t in g.Tabs.Where(x => x != keep && !x.Pinned).ToList()) closed.Add(t);
        g.Tabs.RemoveAll(x => x != keep && !x.Pinned);
        g.ActiveIndex = g.Tabs.IndexOf(keep);
        g.View?.Refresh();
        SaveLayout();
    }

    // ================= 分屏 =================

    /// <summary>把标签放到某个格子的边缘（edge：left/right/top/bottom）分出新格子；tab 为 null 时复制当前标签</summary>
    public void Split(PaneGroup target, string edge, TabState? tab = null, PaneGroup? from = null)
    {
        var vertical = edge is "top" or "bottom";
        var before = edge is "left" or "top";
        var nt = tab ?? (target.Active is { } a ? new TabState { Ws = ws, Kind = a.Kind, Target = a.Target, Title = a.Title, Icon = a.Icon } : new TabState { Ws = ws, Kind = "new" });
        if (from != null && tab != null)
        {
            from.View?.SaveCurrent();
            from.Tabs.Remove(tab);
            if (from.ActiveIndex >= from.Tabs.Count) from.ActiveIndex = Math.Max(0, from.Tabs.Count - 1);
        }
        var ng = new PaneGroup();
        ng.Tabs.Add(nt);
        var parent = target.Parent;
        if (parent != null && parent.Vertical == vertical)
        {
            var idx = parent.Children.IndexOf(target);
            var r = parent.Ratios[idx] / 2;
            parent.Ratios[idx] = r;
            parent.Children.Insert(before ? idx : idx + 1, ng);
            parent.Ratios.Insert(before ? idx : idx + 1, r);
            ng.Parent = parent;
        }
        else
        {
            var s = new SplitNode { Vertical = vertical, Parent = parent };
            if (parent == null) Root = s;
            else
            {
                var idx = parent.Children.IndexOf(target);
                parent.Children[idx] = s;
            }
            s.Children.Add(before ? ng : target);
            s.Children.Add(before ? target : ng);
            s.Ratios.Add(1);
            s.Ratios.Add(1);
            target.Parent = s;
            ng.Parent = s;
        }
        if (from != null && from.Tabs.Count == 0 && !ReferenceEquals(from, target)) RemoveGroupNode(from);
        ActiveGroup = ng;
        Rebuild();
        ActiveChanged.Notify();
        SaveLayout();
    }

    public void SplitActive(string edge) => Split(ActiveGroup, edge);

    private void RemoveGroup(PaneGroup g)
    {
        RemoveGroupNode(g);
        g.View?.DisposeView();
        g.View = null;
        if (!Groups().Contains(ActiveGroup)) ActiveGroup = Groups().First();
        Rebuild();
        ActiveChanged.Notify();
        SaveLayout();
    }

    private void RemoveGroupNode(PaneGroup g)
    {
        var p = g.Parent;
        if (p == null) return;
        var idx = p.Children.IndexOf(g);
        p.Children.RemoveAt(idx);
        p.Ratios.RemoveAt(idx);
        if (p.Children.Count == 1)
        {
            var only = p.Children[0];
            var gp = p.Parent;
            only.Parent = gp;
            if (gp == null) Root = only;
            else gp.Children[gp.Children.IndexOf(p)] = only;
        }
        g.Parent = null;
    }

    /// <summary>标签拖到另一个格子的标签栏</summary>
    public void MoveTab(PaneGroup from, TabState t, PaneGroup to, int index)
    {
        if (ReferenceEquals(from, to))
        {
            var old = from.Tabs.IndexOf(t);
            if (old < 0) return;
            var active = from.Active;
            from.Tabs.RemoveAt(old);
            from.Tabs.Insert(Math.Max(0, Math.Min(from.Tabs.Count, index > old ? index - 1 : index)), t);
            from.ActiveIndex = from.Tabs.IndexOf(active ?? t);
            from.View?.Refresh();
            SaveLayout();
            return;
        }
        var wasActive = ReferenceEquals(from.Active, t);
        if (wasActive) from.View?.SaveCurrent();
        from.Tabs.Remove(t);
        if (from.ActiveIndex >= from.Tabs.Count) from.ActiveIndex = Math.Max(0, from.Tabs.Count - 1);
        to.Tabs.Insert(Math.Max(0, Math.Min(to.Tabs.Count, index)), t);
        to.ActiveIndex = to.Tabs.IndexOf(t);
        if (from.Tabs.Count == 0 && Groups().Skip(1).Any()) RemoveGroup(from);
        else from.View?.Refresh();
        to.View?.Refresh();
        Focus(to);
        SaveLayout();
    }

    /// <summary>标签标题、图标随页面更新</summary>
    public void UpdateTab(TabState t, string title, string icon)
    {
        if (t.Title == title && t.Icon == icon) return;
        t.Title = title;
        t.Icon = icon;
        foreach (var g in Groups()) if (g.Tabs.Contains(t)) g.View?.RefreshStrip();
        if (t.Kind == "page") JumpLists.NotePage(t.Ws, t.Target, title);
    }
}
