using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shapes;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 一个顶层块的视图：左侧 48 px 放拖动把手与「+」（悬停才显示，§14.3：把手 18×24 在块左侧 −24 处），右侧按节点类型递归渲染。
/// 文本块（段落、标题、列表项、表格单元格、折叠标题、标注框里的段落）各是一个原生文本视图；原子块交给 IAtomBlockView。
/// 文本视图里打字时把新内容写回 Node（按 leaf 的路径），交给编辑器提交。
/// </summary>
internal sealed class TopBlockView : Grid, ILeafHost, IDisposable
{
    private readonly PageEditor ed;
    public JObj Node;
    public string Id => BlockLedger.IdOf(Node);
    public readonly List<ILeaf> LeafViews = new();
    private readonly List<IAtomBlockView> atoms = new();
    private readonly List<IDisposable> extras = new();
    private readonly Border content = new();
    private readonly Border selectionOverlay = new() { IsHitTestVisible = false, Visibility = Visibility.Collapsed, CornerRadius = new CornerRadius(4) };
    private readonly Flex handle;
    private readonly CountedResource counted = new("block_view");
    private bool editable;
    private bool disposed;

    public TopBlockView(PageEditor ed, JObj node, bool editable)
    {
        this.ed = ed;
        Node = node;
        this.editable = editable;
        ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(BlockListPanel.Gutter) });
        ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        Background = Brushes.Transparent;
        var plus = K.IconButton("plus", L.T("win.editor.addBelow"), () => ed.AddBelow(this), 15, 22, fg: TK.Text3);
        var grip = new Btn { Width = Theme.HandleWidth, Height = Theme.HandleHeight, CornerRadius = new CornerRadius(4), Child = K.Icon("grip", 14, TK.Text3), Cursor = Cursors.Hand };
        K.Tip(grip, L.T("win.editor.handleTip"));
        grip.PreviewMouseLeftButtonDown += (_, e) => { gripPress = e.GetPosition(this); gripDown = true; };
        grip.PreviewMouseMove += OnGripMove;
        grip.Click += () => ed.ShowBlockMenu(this, grip);
        handle = K.Row(0, plus, grip);
        handle.HorizontalAlignment = HorizontalAlignment.Right;
        handle.VerticalAlignment = VerticalAlignment.Top;
        handle.Margin = new Thickness(0, 2, 2, 0);
        handle.Visibility = Visibility.Hidden;
        Children.Add(handle);
        Grid.SetColumn(content, 1);
        Children.Add(content);
        selectionOverlay.SetResourceReference(Border.BackgroundProperty, TK.Selection);
        Grid.SetColumn(selectionOverlay, 1);
        Children.Add(selectionOverlay);
        Build();
    }

    private Point gripPress;
    private bool gripDown;

    private void OnGripMove(object sender, MouseEventArgs e)
    {
        if (!gripDown || e.LeftButton != MouseButtonState.Pressed || !editable) return;
        var p = e.GetPosition(this);
        if (Math.Abs(p.Y - gripPress.Y) < 4 && Math.Abs(p.X - gripPress.X) < 4) return;
        gripDown = false;
        ed.StartBlockDrag(this);
    }

    protected override void OnMouseEnter(MouseEventArgs e)
    {
        base.OnMouseEnter(e);
        if (editable && Settings.ShowHandles) handle.Visibility = Visibility.Visible;
    }

    protected override void OnMouseLeave(MouseEventArgs e)
    {
        base.OnMouseLeave(e);
        handle.Visibility = Visibility.Hidden;
    }

    public bool Selected
    {
        set => selectionOverlay.Visibility = value ? Visibility.Visible : Visibility.Collapsed;
    }

    public void SetEditable(bool on)
    {
        editable = on;
        foreach (var l in LeafViews) l.SetEditable(on);
        foreach (var a in atoms) a.SetEditable(on);
    }

    // ================= 构建 =================

    private void Build()
    {
        ReleaseChildren();
        content.Child = Render(Node, new List<int>(), 0, null);
        foreach (var l in LeafViews) l.SetEditable(editable);
    }

    /// <summary>整块重建（结构变了）；选区由编辑器在重建后恢复</summary>
    public void Rebuild(JObj node)
    {
        Node = node;
        Build();
    }

    /// <summary>
    /// 换新内容：结构（除去文字的部分）没变时只换各文本视图里的文字并保持光标；否则整块重建
    /// </summary>
    public void Update(JObj node)
    {
        if (StructureKey(node) == StructureKey(Node) && LeafViews.Count == Leaves.Enumerate(node).Count && atoms.Count == 0)
        {
            Node = node;
            foreach (var l in LeafViews)
                if (Leaves.At(node, l.Path) is { } leaf && Json.Canonical(leaf.Arr("content")) != Json.Canonical(l.ReadContent())) l.SetContent(leaf, true);
            return;
        }
        if (atoms.Count == 1 && LeafViews.Count == 0 && node.Str("type") == Node.Str("type") && content.Child == atoms[0].Element)
        {
            Node = node;
            atoms[0].Update(node);
            return;
        }
        Rebuild(node);
    }

    /// <summary>去掉文本内容后的结构签名</summary>
    private static string StructureKey(JObj node)
    {
        var c = node.Clone();
        void Strip(JObj n)
        {
            if (Leaves.IsTextBlock(n.Str("type")))
            {
                n.Remove("content");
                return;
            }
            foreach (var ch in n.ArrOrEmpty("content").Objs()) Strip(ch);
        }
        Strip(c);
        return Json.Canonical(c);
    }

    private void ReleaseChildren()
    {
        foreach (var l in LeafViews)
        {
            if (l is LeafEditor le) le.Release();
            else if (l is CodeLeaf cl) cl.Release();
        }
        LeafViews.Clear();
        foreach (var a in atoms)
        {
            try { a.Dispose(); }
            catch (Exception e) { Log.Error("释放块视图出错：" + e.Message); }
        }
        atoms.Clear();
        foreach (var x in extras) x.Dispose();
        extras.Clear();
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        ReleaseChildren();
        content.Child = null;
        counted.Dispose();
    }

    private LeafStyle StyleFor(JObj node, int depth, string? container)
    {
        var type = node.Str("type");
        var a = node.Obj("attrs") ?? new JObj();
        var size = ed.FontSize;
        var s = new LeafStyle { Size = size, LineHeight = Theme.BodyLineHeight };
        if (type == "heading" || container == "toggleHeading")
        {
            var level = type == "heading" ? a.Int("level", 1) : ed.ToggleLevel;
            s.Size = level switch { 1 => Theme.H1, 2 => Theme.H2, _ => Theme.H3 } * (size / 16.0);
            s.Weight = Theme.HeadingWeight;
            s.LineHeight = Theme.HeadingLineHeight;
            s.Placeholder = L.T(level switch { 1 => "editor.h1", 2 => "editor.h2", _ => "editor.h3" });
        }
        else if (container == null && depth == 0) s.Placeholder = L.T("page.placeholder");
        else if (container == "list") s.Placeholder = L.T("win.editor.listPlaceholder");
        else if (container == "toggle") s.Placeholder = L.T("editor.toggle");
        if (a.Str("textAlign") is "center") s.Align = TextAlignment.Center;
        else if (a.Str("textAlign") is "right") s.Align = TextAlignment.Right;
        var color = a.Str("color");
        if (color.Length > 0 && !color.EndsWith("_background", StringComparison.Ordinal)) s.Color = Theme.NamedColor(color);
        return s;
    }

    /// <summary>按节点类型渲染（递归）；path 是从顶层块到这个节点的 content 下标</summary>
    private FrameworkElement Render(JObj node, List<int> path, int depth, string? container)
    {
        var type = node.Str("type");
        var a = node.Obj("attrs") ?? new JObj();
        FrameworkElement el;
        switch (type)
        {
            case "paragraph":
            case "heading":
                el = Leaf(node, path, StyleFor(node, depth, container));
                if (type == "heading" && path.Count == 0) el.Margin = new Thickness(0, a.Int("level", 1) switch { 1 => 28, 2 => 18, _ => 10 } - Theme.BlockPadY, 0, 2);
                break;
            case "codeBlock":
                el = CodeBlock(node, path);
                break;
            case "bulletList":
            case "orderedList":
            case "taskList":
                el = ListBlock(node, path, depth);
                break;
            case "blockquote":
            {
                var col = RenderChildren(node, path, depth + 1, null);
                var b = new Border { BorderThickness = new Thickness(3, 0, 0, 0), Padding = new Thickness(14, 0, 0, 0), Child = col };
                b.SetResourceReference(Border.BorderBrushProperty, TK.Text);
                el = b;
                break;
            }
            case "callout":
                el = Callout(node, path, depth);
                break;
            case "toggle":
                el = Toggle(node, path, depth);
                break;
            case "table":
                el = Table(node, path, depth);
                break;
            case "columns":
                el = Columns(node, path, depth);
                break;
            case "syncedBlock" when a.Str("sourceId").Length == 0:
            {
                var col = RenderChildren(node, path, depth + 1, null);
                var b = new Border { BorderThickness = new Thickness(2), CornerRadius = new CornerRadius(4), Padding = new Thickness(6), Child = col };
                b.SetResourceReference(Border.BorderBrushProperty, TK.Warning);
                el = b;
                break;
            }
            case "toggleTitle":
                el = Leaf(node, path, StyleFor(node, depth, ed.ToggleLevel > 0 ? "toggleHeading" : "toggle"));
                break;
            default:
                el = Atom(node, path);
                break;
        }
        // 块颜色：背景色名（*_background）铺在整块下面
        var color = a.Str("color");
        if (color.EndsWith("_background", StringComparison.Ordinal) && Theme.NamedColor(color) is { } bg && type != "callout")
            el = new Border { Background = Theme.BrushOf(bg), CornerRadius = new CornerRadius(3), Padding = new Thickness(4, 2, 4, 2), Child = el };
        if (path.Count == 0) el.Margin = new Thickness(el.Margin.Left, el.Margin.Top + Theme.BlockPadY, el.Margin.Right, el.Margin.Bottom + Theme.BlockPadY + Theme.BlockGap);
        return el;
    }

    private FrameworkElement RenderChildren(JObj node, List<int> path, int depth, string? container)
    {
        var col = new StackPanel();
        var content = node.ArrOrEmpty("content");
        for (var i = 0; i < content.Count; i++)
        {
            if (content[i] is not JObj c) continue;
            var child = Render(c, new List<int>(path) { i }, depth, container);
            if (!Leaves.IsTextBlock(c.Str("type"))) child.Margin = new Thickness(0, 2, 0, 2);
            col.Children.Add(child);
        }
        return col;
    }

    private FrameworkElement Leaf(JObj node, List<int> path, LeafStyle style)
    {
        var leaf = new LeafEditor(this, node, path, style);
        LeafViews.Add(leaf);
        return leaf.View;
    }

    // ---------- 代码块 ----------

    private FrameworkElement CodeBlock(JObj node, List<int> path)
    {
        var lang = node.Obj("attrs")?.Str("language") ?? "";
        var leaf = new CodeLeaf(this, node, path, lang.Length > 0 ? lang : "plaintext");
        LeafViews.Add(leaf);
        var langBtn = K.ToolButton(lang.Length > 0 ? lang : L.T("editor.language"), null, () => { });
        langBtn.Click += () => ed.PickCodeLanguage(langBtn, lang, l =>
        {
            var n = Node.Clone();
            if (Leaves.At(n, path) is { } target)
            {
                var at = target.Obj("attrs") ?? new JObj();
                at["language"] = l;
                target["attrs"] = at;
                ed.CommitNode(this, n, "attrs");
            }
        });
        langBtn.Visibility = editable ? Visibility.Visible : Visibility.Collapsed;
        var copy = K.IconButton("copy", L.T("common.copy"), () =>
        {
            Clipboard2.SetText(leaf.PlainText);
            Toast.Success(L.T("common.copied"));
        }, 14, 24);
        var top = K.Row(4, langBtn, K.Spacer(), copy);
        top.Opacity = 0.85;
        var col = K.Col(4, top, leaf.View);
        var box = new Border { Padding = new Thickness(16, 8, 16, 16), CornerRadius = new CornerRadius(Theme.RadiusS), Child = col };
        box.SetResourceReference(Border.BackgroundProperty, TK.CodeBg);
        return box;
    }

    // ---------- 列表 ----------

    private FrameworkElement ListBlock(JObj node, List<int> path, int depth)
    {
        var type = node.Str("type");
        var start = node.Obj("attrs")?.Int("start", 1) ?? 1;
        var col = new StackPanel();
        var items = node.ArrOrEmpty("content");
        var n = 0;
        for (var i = 0; i < items.Count; i++)
        {
            if (items[i] is not JObj item) continue;
            var ip = new List<int>(path) { i };
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(26) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            var lineH = ed.FontSize * Theme.BodyLineHeight;
            FrameworkElement marker;
            var checkedItem = type == "taskList" && item.Obj("attrs")?.Bool("checked") == true;
            if (type == "taskList")
            {
                var cb = new CheckBox { IsChecked = checkedItem, IsEnabled = editable, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(2, (lineH - 16) / 2, 0, 0) };
                var capturedPath = ip;
                cb.Click += (_, _) =>
                {
                    var nn = Node.Clone();
                    if (Leaves.At(nn, capturedPath) is { } it)
                    {
                        var at = it.Obj("attrs") ?? new JObj();
                        at["checked"] = cb.IsChecked == true;
                        it["attrs"] = at;
                        ed.CommitNode(this, nn, "attrs");
                    }
                };
                marker = cb;
            }
            else if (type == "orderedList")
            {
                var t = K.Text(OrderedLabel(start + n, depth) + ".", ed.FontSize, TK.Text);
                t.VerticalAlignment = VerticalAlignment.Top;
                t.HorizontalAlignment = HorizontalAlignment.Right;
                t.Margin = new Thickness(0, (lineH - ed.FontSize * 1.33) / 2, 6, 0);
                marker = t;
            }
            else
            {
                var d = ed.FontSize * 0.34;
                Shape dot = (depth % 3) switch
                {
                    1 => new Ellipse { Width = d, Height = d, StrokeThickness = 1.2 },
                    2 => new Rectangle { Width = d, Height = d },
                    _ => new Ellipse { Width = d, Height = d },
                };
                if (depth % 3 == 1) dot.SetResourceReference(Shape.StrokeProperty, TK.Text);
                else dot.SetResourceReference(Shape.FillProperty, TK.Text);
                dot.VerticalAlignment = VerticalAlignment.Top;
                dot.HorizontalAlignment = HorizontalAlignment.Center;
                dot.Margin = new Thickness(0, (lineH - d) / 2, 0, 0);
                marker = dot;
            }
            g.Children.Add(marker);
            var body = new StackPanel();
            var kids = item.ArrOrEmpty("content");
            for (var k = 0; k < kids.Count; k++)
            {
                if (kids[k] is not JObj c) continue;
                var cp = new List<int>(ip) { k };
                FrameworkElement child;
                if (Leaves.IsTextBlock(c.Str("type")))
                {
                    var st = StyleFor(c, depth + 1, "list");
                    if (checkedItem)
                    {
                        st.Strike = true;
                        st.Muted = true;
                    }
                    child = Leaf(c, cp, st);
                }
                else child = Render(c, cp, depth + 1, "list");
                body.Children.Add(child);
            }
            Grid.SetColumn(body, 1);
            g.Children.Add(body);
            g.Margin = new Thickness(0, 1, 0, 1);
            col.Children.Add(g);
            n++;
        }
        return col;
    }

    private static string OrderedLabel(int n, int depth)
    {
        switch (depth % 3)
        {
            case 1:
            {
                var s = "";
                for (var x = n; x > 0; x = (x - 1) / 26) s = (char)('a' + (x - 1) % 26) + s;
                return s;
            }
            case 2: return Roman(n);
            default: return n.ToString();
        }
    }

    private static string Roman(int n)
    {
        var vals = new[] { (1000, "m"), (900, "cm"), (500, "d"), (400, "cd"), (100, "c"), (90, "xc"), (50, "l"), (40, "xl"), (10, "x"), (9, "ix"), (5, "v"), (4, "iv"), (1, "i") };
        var sb = new System.Text.StringBuilder();
        foreach (var (v, s) in vals) while (n >= v) { sb.Append(s); n -= v; }
        return sb.ToString();
    }

    // ---------- 标注框、折叠块 ----------

    private FrameworkElement Callout(JObj node, List<int> path, int depth)
    {
        var a = node.Obj("attrs") ?? new JObj();
        var icon = a.Str("icon", "lightbulb");
        var iconHost = new Btn { Width = 26, Height = 26, CornerRadius = new CornerRadius(4), Child = PageIcon.Make(icon.Contains(":") || icon.Length <= 2 ? icon : "icon:" + icon, "page", 20), VerticalAlignment = VerticalAlignment.Top };
        iconHost.Click += () =>
        {
            if (!editable) return;
            IconPicker.Show(iconHost, ed.Ws, picked =>
            {
                var nn = Node.Clone();
                if (Leaves.At(nn, path) is { } t)
                {
                    var at = t.Obj("attrs") ?? new JObj();
                    at["icon"] = picked;
                    t["attrs"] = at;
                    ed.CommitNode(this, nn, "attrs");
                }
            });
        };
        var body = RenderChildren(node, path, depth + 1, null);
        var row = new Grid();
        row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        row.Children.Add(iconHost);
        body.Margin = new Thickness(10, 0, 0, 0);
        Grid.SetColumn(body, 1);
        row.Children.Add(body);
        var color = a.Str("color");
        var bg = Theme.NamedColor(color.Length == 0 ? "gray_background" : color.EndsWith("_background", StringComparison.Ordinal) ? color : color + "_background");
        var box = new Border { Padding = new Thickness(16, 14, 16, 14), CornerRadius = new CornerRadius(Theme.RadiusS), Child = row, Background = bg is { } c ? Theme.BrushOf(c) : null };
        return box;
    }

    private FrameworkElement Toggle(JObj node, List<int> path, int depth)
    {
        var a = node.Obj("attrs") ?? new JObj();
        var open = a.Bool("open");
        var level = a.Int("level");
        var content = node.ArrOrEmpty("content");
        var title = content.Objs().FirstOrDefault(c => c.Str("type") == "toggleTitle");
        var bodyNode = content.Objs().FirstOrDefault(c => c.Str("type") == "toggleBody");
        var tri = new Btn { Width = 24, Height = 24, CornerRadius = new CornerRadius(4), Child = K.Icon(open ? "chevron-down" : "chevron-right", 16, TK.Text2), VerticalAlignment = VerticalAlignment.Top };
        tri.Click += () =>
        {
            var nn = Node.Clone();
            if (Leaves.At(nn, path) is { } t)
            {
                var at = t.Obj("attrs") ?? new JObj();
                at["open"] = !open;
                t["attrs"] = at;
                // 展开 / 收起也是块内容（同网页版存在 attrs.open），只读时只改本地显示
                if (editable) ed.CommitNode(this, nn, "attrs");
                else Rebuild(nn);
            }
        };
        ed.ToggleLevel = level;
        var titleEl = title != null ? Render(title, new List<int>(path) { content.IndexOf(title) }, depth, null) : K.Faint("");
        ed.ToggleLevel = 0;
        var head = new Grid();
        head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(26) });
        head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        if (level > 0) tri.Margin = new Thickness(0, level switch { 1 => 8, 2 => 5, _ => 2 }, 0, 0);
        head.Children.Add(tri);
        Grid.SetColumn(titleEl, 1);
        head.Children.Add(titleEl);
        var col = new StackPanel();
        col.Children.Add(head);
        if (open && bodyNode != null)
        {
            var body = RenderChildren(bodyNode, new List<int>(path) { content.IndexOf(bodyNode) }, depth + 1, null);
            body.Margin = new Thickness(26, 0, 0, 0);
            if (bodyNode.ArrOrEmpty("content").Count == 0)
            {
                var empty = K.Text(L.T("win.editor.emptyToggle"), ed.FontSize * 0.9, TK.Text3);
                empty.Margin = new Thickness(26, 2, 0, 2);
                col.Children.Add(empty);
            }
            else col.Children.Add(body);
        }
        return col;
    }

    // ---------- 表格、分栏 ----------

    private FrameworkElement Table(JObj node, List<int> path, int depth)
    {
        var g = new Grid { HorizontalAlignment = HorizontalAlignment.Left };
        var rows = node.ArrOrEmpty("content");
        var cols = rows.Objs().Select(r => r.ArrOrEmpty("content").Objs().Sum(c => Math.Max(1, c.Obj("attrs")?.Int("colspan", 1) ?? 1))).DefaultIfEmpty(1).Max();
        var firstRow = rows.Objs().FirstOrDefault();
        for (var c = 0; c < cols; c++)
        {
            var w = 0.0;
            var cell = firstRow?.ArrOrEmpty("content").Objs().ElementAtOrDefault(c);
            if (cell?.Obj("attrs")?.Arr("colwidth") is { Count: > 0 } cw) w = Json.AsNumber(cw[0]);
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = w > 0 ? new GridLength(w) : new GridLength(1, GridUnitType.Star), MinWidth = 60 });
        }
        for (var r = 0; r < rows.Count; r++)
        {
            if (rows[r] is not JObj row) continue;
            g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            var cells = row.ArrOrEmpty("content");
            var colIndex = 0;
            for (var c = 0; c < cells.Count; c++)
            {
                if (cells[c] is not JObj cell) continue;
                var cp = new List<int>(path) { r, c };
                var header = cell.Str("type") == "tableHeader";
                var body = new StackPanel();
                var paras = cell.ArrOrEmpty("content");
                for (var k = 0; k < paras.Count; k++)
                {
                    if (paras[k] is not JObj p) continue;
                    var pp = new List<int>(cp) { k };
                    if (Leaves.IsTextBlock(p.Str("type")))
                    {
                        var st = StyleFor(p, depth + 1, "cell");
                        st.Size = ed.FontSize * 0.9;
                        if (header) st.Weight = FontWeights.SemiBold;
                        body.Children.Add(Leaf(p, pp, st));
                    }
                    else body.Children.Add(Render(p, pp, depth + 1, "cell"));
                }
                var b = new Border { Child = body, Padding = new Thickness(8, 4, 8, 4), BorderThickness = new Thickness(c == 0 ? 1 : 0, r == 0 ? 1 : 0, 1, 1), MinHeight = 32 };
                b.SetResourceReference(Border.BorderBrushProperty, TK.BorderStrong);
                if (header) b.SetResourceReference(Border.BackgroundProperty, TK.BgSoft);
                var span = Math.Max(1, cell.Obj("attrs")?.Int("colspan", 1) ?? 1);
                Grid.SetRow(b, r);
                Grid.SetColumn(b, Math.Min(cols - 1, colIndex));
                Grid.SetColumnSpan(b, Math.Min(span, cols - colIndex));
                Grid.SetRowSpan(b, Math.Max(1, cell.Obj("attrs")?.Int("rowspan", 1) ?? 1));
                g.Children.Add(b);
                colIndex += span;
            }
        }
        var tools = editable ? K.Row(4,
            K.ToolButton(L.T("win.table.addRow"), "plus", () => ed.Exec(this, "table_add_row", new JObj())),
            K.ToolButton(L.T("win.table.addCol"), "plus", () => ed.Exec(this, "table_add_column", new JObj()))) : null;
        if (tools != null) tools.Opacity = 0.75;
        var sv = new ScrollViewer { Content = g, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        return K.Col(4, sv, tools);
    }

    private FrameworkElement Columns(JObj node, List<int> path, int depth)
    {
        var g = new Grid();
        var cols = node.ArrOrEmpty("content");
        for (var i = 0; i < cols.Count; i++)
        {
            if (cols[i] is not JObj col) continue;
            var w = col.Obj("attrs")?.Num("width") ?? 0;
            if (i > 0) g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(24) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(w > 0 ? w : 1, GridUnitType.Star) });
            var body = RenderChildren(col, new List<int>(path) { i }, depth + 1, null);
            Grid.SetColumn(body, g.ColumnDefinitions.Count - 1);
            g.Children.Add(body);
        }
        return g;
    }

    // ---------- 原子块 ----------

    private FrameworkElement Atom(JObj node, List<int> path)
    {
        var ctx = new BlockContext
        {
            Ws = ed.Ws, PageId = ed.PageId, SpaceId = ed.SpaceId, Editable = editable, Width = ed.ContentWidth, Page = ed.Page, BitmapOwner = ed.BitmapOwner,
            Commit = n =>
            {
                var nn = Node.Clone();
                if (path.Count == 0) nn = n;
                else
                {
                    var parent = Leaves.At(nn, path.Take(path.Count - 1).ToList());
                    if (parent?.Arr("content") is { } arr && path[path.Count - 1] < arr.Count) arr[path[path.Count - 1]] = n;
                }
                ed.CommitNode(this, nn, "atom");
            },
        };
        IAtomBlockView? v = null;
        try { v = VisualBlocks.Create(node.Str("type"), node, ctx) ?? AtomViews.Create(node.Str("type"), node, ctx); }
        catch (Exception e) { Log.Error("创建块视图出错：" + e); }
        if (v == null) return K.Faint("[" + node.Str("type") + "]");
        atoms.Add(v);
        return v.Element;
    }

    // ================= ILeafHost：交给编辑器 =================

    /// <summary>文本视图里的内容写回 Node</summary>
    public void LeafChanged(ILeaf leaf)
    {
        if (disposed) return;
        var target = Leaves.At(Node, leaf.Path);
        if (target == null) return;
        var c = leaf.ReadContent();
        if (c.Count == 0) target.Remove("content");
        else target["content"] = c;
        ed.BlockTyped(this, leaf);
    }

    /// <summary>
    /// 执行编辑命令前：把文本视图里的实际内容同步进 Node（内容与 Node 已一致时什么也不做）。
    /// 输入法 / 注入的 Unicode 输入经 TSF 组字送进来时，TextChanged 发生在组字期间被跳过，写回要等投递的回调；
    /// 这时紧接着的空格（快捷输入触发）或回车会拿旧的 Node 去问核心，结果把刚打的字覆盖掉。
    /// </summary>
    public void SyncLeaf(ILeaf leaf)
    {
        if (disposed || leaf is LeafEditor { IsComposing: true }) return;
        var target = Leaves.At(Node, leaf.Path);
        if (target == null) return;
        var c = leaf.ReadContent();
        var now = c.Count == 0 ? "[]" : Json.Canonical(c);
        var old = target["content"] is JArr oc && oc.Count > 0 ? Json.Canonical(oc) : "[]";
        if (now != old) LeafChanged(leaf);
    }

    public void LeafKey(ILeaf leaf, KeyEventArgs e) => ed.OnLeafKey(this, leaf, e);
    public void LeafTextInput(ILeaf leaf, string text) => ed.OnLeafTextInput(this, leaf, text);
    public bool LeafBeforeInput(ILeaf leaf, string text) => ed.BeforeInput(this, leaf, text);
    public void LeafPaste(ILeaf leaf, IDataObject data) => ed.Paste(this, leaf, data);
    public void LeafFocused(ILeaf leaf) => ed.OnLeafFocused(this, leaf);
    public void LeafSelectionChanged(ILeaf leaf) => ed.OnLeafSelection(this, leaf);
    public void LeafContextMenu(ILeaf leaf, ContextMenuEventArgs e) => ed.ShowLeafMenu(this, leaf, e);
    public void LinkClicked(JObj mark, bool newTab) => ed.OpenLink(mark.Obj("attrs")?.Str("href") ?? "", newTab);
    public void InlineNodeClicked(JObj node, FrameworkElement anchor) => ed.OnInlineNode(this, node, anchor);

    public int LeafIndexOf(ILeaf leaf)
    {
        var all = Leaves.Enumerate(Node);
        return all.FindIndex(x => x.Path.SequenceEqual(leaf.Path));
    }

    public ILeaf? LeafAt(int index)
    {
        var all = Leaves.Enumerate(Node);
        if (index < 0 || index >= all.Count) return null;
        var p = all[index].Path;
        return LeafViews.FirstOrDefault(l => l.Path.SequenceEqual(p));
    }

    /// <summary>按显示顺序（从上到下）排的文本视图（折叠收起的不在里面）</summary>
    public List<ILeaf> VisibleLeaves()
    {
        var all = Leaves.Enumerate(Node);
        return LeafViews.OrderBy(l => all.FindIndex(x => x.Path.SequenceEqual(l.Path))).ToList();
    }
}
