using System.Windows;
using System.Windows.Controls;
using System.Windows.Documents;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>文本块的外观（段落、标题、列表项、表格单元格、折叠标题……）</summary>
internal sealed class LeafStyle
{
    public double Size = 16;
    public FontWeight Weight = FontWeights.Normal;
    public double LineHeight = 1.5;
    public bool Mono;
    public string Placeholder = "";
    public TextAlignment Align = TextAlignment.Left;
    public Color? Color;
    public bool Strike;
    public bool Muted;
}

/// <summary>文本块编辑视图的宿主（顶层块视图实现）：把输入、按键、粘贴交给编辑器</summary>
internal interface ILeafHost
{
    void LeafChanged(ILeaf leaf);
    void LeafKey(ILeaf leaf, KeyEventArgs e);
    void LeafTextInput(ILeaf leaf, string text);
    bool LeafBeforeInput(ILeaf leaf, string text);
    void LeafPaste(ILeaf leaf, IDataObject data);
    void LeafFocused(ILeaf leaf);
    void LeafSelectionChanged(ILeaf leaf);
    void LeafContextMenu(ILeaf leaf, ContextMenuEventArgs e);
    void LinkClicked(JObj mark, bool newTab);
    void InlineNodeClicked(JObj node, FrameworkElement anchor);
}

/// <summary>一个文本块的原生编辑视图（RichTextBox 或代码块的 AvalonEdit）。偏移一律是 UTF-16，行内节点各占 1（§14.9）。</summary>
internal interface ILeaf
{
    FrameworkElement View { get; }
    /// <summary>在顶层块里的路径（content 下标）</summary>
    List<int> Path { get; set; }
    string NodeType { get; }
    /// <summary>当前行内内容（ProseMirror content 数组）</summary>
    JArr ReadContent();
    void SetContent(JObj leafNode, bool keepCaret);
    string PlainText { get; }
    (int Anchor, int Head) Selection { get; }
    void Select(int anchor, int head);
    void FocusAt(int offset);
    bool IsComposing { get; }
    bool HasFocus { get; }
    bool CaretOnFirstLine { get; }
    bool CaretOnLastLine { get; }
    double CaretX { get; }
    void PlaceCaretAtX(double x, bool firstLine);
    /// <summary>某个偏移处光标的矩形（相对视图）：协作者光标、弹出菜单定位</summary>
    Rect RectAt(int offset);
    void SetEditable(bool editable);
    void ApplyStyle(LeafStyle style);
    /// <summary>查找高亮：区间列表（null 清除）</summary>
    void Highlight(List<(int From, int To, bool Current)>? ranges);
}

/// <summary>
/// 文本块编辑视图（§14.5）：RichTextBox 派生，一个段落。行内格式按 marks 显示（加粗、斜体、下划线、删除线、行内代码、链接、文字色、高亮、上下标、评论），
/// 提及、行内公式用 InlineUIContainer，硬换行用 LineBreak。系统自带的格式快捷键、撤销、拖放文本都关掉（由编辑器统一处理），
/// 输入法、拼写检查、系统菜单照常。每个 Run 的 Tag 存它的 marks，读回时据此还原（Tag 丢了按显示格式推断）。
/// </summary>
internal sealed class LeafEditor : RichTextBox, ILeaf
{
    private readonly ILeafHost host;
    private readonly Paragraph para = new();
    private readonly CountedResource counted = new("text_view");
    private LeafStyle style = new();
    private bool suppress;
    private bool composing;
    public List<int> Path { get; set; }
    public string NodeType { get; }
    private readonly TextBlock placeholder;
    public readonly Grid Host = new();

    public FrameworkElement View => Host;

    public LeafEditor(ILeafHost host, JObj leaf, List<int> path, LeafStyle style)
    {
        LiveObjects.Track(this, "live.leaf_editor");
        this.host = host;
        Path = path;
        NodeType = leaf.Str("type");
        // 撤销由页面编辑器管（RichTextBox 自己的 Ctrl+Z 已在下面屏蔽），但不能关掉文本框的撤销：
        // WPF 的 TSF 文本存储靠撤销单元收尾输入法组字，关掉后经输入法送进来的字（中文模式下打的英文字母等）会被丢掉
        IsUndoEnabled = true;
        UndoLimit = 8;
        AcceptsTab = false;
        AcceptsReturn = true;
        AllowDrop = false;
        BorderThickness = new Thickness(0);
        Background = Brushes.Transparent;
        Padding = new Thickness(0);
        Margin = new Thickness(0);
        FocusVisualStyle = null;
        IsDocumentEnabled = true;
        VerticalScrollBarVisibility = ScrollBarVisibility.Disabled;
        HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled;
        SetResourceReference(ForegroundProperty, TK.Text);
        SetResourceReference(CaretBrushProperty, TK.Text);
        SetResourceReference(SelectionBrushProperty, TK.Accent);
        SelectionOpacity = 0.28;
        SpellCheck.IsEnabled = Settings.SpellCheck;
        Language = System.Windows.Markup.XmlLanguage.GetLanguage(L.IsZh ? "zh-CN" : "en-US");
        Document = new FlowDocument(para) { PagePadding = new Thickness(0) };
        Template = BareTemplate();
        placeholder = new TextBlock { IsHitTestVisible = false, Visibility = Visibility.Collapsed, TextTrimming = TextTrimming.CharacterEllipsis };
        placeholder.SetResourceReference(TextBlock.ForegroundProperty, TK.Text3);
        Host.Children.Add(this);
        Host.Children.Add(placeholder);
        ApplyStyle(style);
        SetContent(leaf, false);
        TextChanged += OnTextChanged;
        // TextEditor 的类处理器会把 TextInput 标成已处理，这里要连已处理的一起收
        AddHandler(TextInputEvent, new TextCompositionEventHandler(OnTextInputDone), true);
        SelectionChanged += OnSelectionChanged;
        GotKeyboardFocus += OnGotFocus;
        LostKeyboardFocus += OnLostFocus;
        DataObject.AddPastingHandler(this, OnPasting);
        DataObject.AddCopyingHandler(this, OnCopying);
        TextCompositionManager.AddPreviewTextInputStartHandler(this, OnCompositionStart);
        TextCompositionManager.AddPreviewTextInputUpdateHandler(this, OnCompositionUpdate);
        // 系统富文本快捷键（Ctrl+B / E / L / R / J / ] / [ …）一律不让 RichTextBox 自己处理
        foreach (var cmd in new ICommand[]
        {
            EditingCommands.ToggleBold, EditingCommands.ToggleItalic, EditingCommands.ToggleUnderline, EditingCommands.AlignCenter, EditingCommands.AlignLeft,
            EditingCommands.AlignRight, EditingCommands.AlignJustify, EditingCommands.IncreaseFontSize, EditingCommands.DecreaseFontSize,
            EditingCommands.ToggleBullets, EditingCommands.ToggleNumbering, EditingCommands.IncreaseIndentation, EditingCommands.DecreaseIndentation,
            EditingCommands.ToggleSubscript, EditingCommands.ToggleSuperscript, ApplicationCommands.Undo, ApplicationCommands.Redo,
        }) CommandBindings.Add(new CommandBinding(cmd, (_, e) => e.Handled = true, (_, e) => { e.CanExecute = true; e.Handled = true; }));
    }

    private static ControlTemplate? bare;

    /// <summary>没有边框、没有滚动条的模板（只留内容宿主）</summary>
    private static ControlTemplate BareTemplate()
    {
        if (bare != null) return bare;
        var t = new ControlTemplate(typeof(RichTextBox));
        var sv = new FrameworkElementFactory(typeof(ScrollViewer), "PART_ContentHost");
        sv.SetValue(ScrollViewer.FocusableProperty, false);
        sv.SetValue(ScrollViewer.HorizontalScrollBarVisibilityProperty, ScrollBarVisibility.Disabled);
        sv.SetValue(ScrollViewer.VerticalScrollBarVisibilityProperty, ScrollBarVisibility.Disabled);
        sv.SetValue(ScrollViewer.PaddingProperty, new Thickness(0));
        t.VisualTree = sv;
        t.Seal();
        bare = t;
        return t;
    }

    public void ApplyStyle(LeafStyle s)
    {
        style = s;
        FontSize = s.Size;
        FontWeight = s.Weight;
        if (s.Mono) SetResourceReference(FontFamilyProperty, TK.MonoFont);
        else SetResourceReference(FontFamilyProperty, TK.ContentFont);
        para.LineHeight = Math.Round(s.Size * s.LineHeight, 1);
        para.LineStackingStrategy = LineStackingStrategy.BlockLineHeight;
        para.TextAlignment = s.Align;
        para.Margin = new Thickness(0);
        if (s.Color is { } c) Foreground = Theme.BrushOf(c);
        else SetResourceReference(ForegroundProperty, s.Muted ? TK.Text2 : TK.Text);
        para.TextDecorations = s.Strike ? TextDecorations.Strikethrough : null;
        placeholder.FontSize = s.Size;
        placeholder.FontWeight = s.Weight;
        placeholder.Text = s.Placeholder;
        placeholder.SetResourceReference(TextBlock.FontFamilyProperty, s.Mono ? TK.MonoFont : TK.ContentFont);
        placeholder.Margin = new Thickness(2, Math.Max(0, (para.LineHeight - s.Size * 1.33) / 2), 0, 0);
        UpdatePlaceholder();
    }

    public void SetEditable(bool editable)
    {
        IsReadOnly = !editable;
        IsReadOnlyCaretVisible = false;
    }

    // ================= 内容 =================

    public void SetContent(JObj leafNode, bool keepCaret)
    {
        var oldText = PlainText;
        var sel = keepCaret && HasFocus ? Selection : (-1, -1);
        suppress = true;
        try
        {
            para.Inlines.Clear();
            foreach (var span in InlineModel.FromContent(leafNode.Arr("content"))) para.Inlines.Add(InlineOf(span));
        }
        finally { suppress = false; }
        UpdatePlaceholder();
        if (sel.Item1 >= 0)
        {
            var newText = PlainText;
            Select(TextDiff.MapOffset(oldText, newText, sel.Item1), TextDiff.MapOffset(oldText, newText, sel.Item2));
        }
    }

    private Inline InlineOf(InlineSpan s)
    {
        if (s.Node is { } node)
        {
            switch (node.Str("type"))
            {
                case "hardBreak": return new LineBreak { Tag = node };
                case "mathInline":
                {
                    var v = InlineMath.Create(node.Obj("attrs")?.Str("latex") ?? "", style.Size, Foreground);
                    return Container(v, node);
                }
                case "mention": return Container(MentionChip(node), node);
                default: return Container(K.Text("[" + node.Str("type") + "]", style.Size, TK.Text3), node);
            }
        }
        var run = new Run(s.Text) { Tag = s.Marks };
        Format(run, s.Marks);
        return run;
    }

    private InlineUIContainer Container(FrameworkElement child, JObj node)
    {
        child.Cursor = Cursors.Hand;
        child.MouseLeftButtonUp += (_, e) =>
        {
            e.Handled = true;
            host.InlineNodeClicked(node, child);
        };
        return new InlineUIContainer(child) { Tag = node, BaselineAlignment = BaselineAlignment.TextBottom };
    }

    /// <summary>提及胶囊：页面（图标 + 标题，未解析链接淡色虚线）、用户（@名字）、日期</summary>
    private FrameworkElement MentionChip(JObj node)
    {
        var a = node.Obj("attrs") ?? new JObj();
        var kind = a.Str("kind", "page");
        FrameworkElement content;
        switch (kind)
        {
            case "user":
                content = K.Text("@" + (a.Str("label") is { Length: > 0 } l ? l : Workspaces.ActiveStore?.UserName(a.Str("id")) ?? a.Str("id")), style.Size * 0.95, TK.Text2);
                break;
            case "date":
                content = K.Text("@" + a.Str("date") + (a.Str("endDate").Length > 0 ? " → " + a.Str("endDate") : ""), style.Size * 0.95, TK.Text2);
                break;
            default:
                var p = Workspaces.ActiveStore?.Page(a.Str("id"));
                var unresolved = a.Str("id").StartsWith("unresolved", StringComparison.Ordinal) || a.Str("href").StartsWith("lemon://unresolved/", StringComparison.Ordinal);
                var title = p?.DisplayTitle ?? (a.Str("label").Length > 0 ? a.Str("label") : L.T("common.untitled"));
                var t = K.Text(title, style.Size * 0.95, unresolved ? TK.Text3 : TK.Text);
                t.TextDecorations = TextDecorations.Underline;
                content = K.Row(3, PageIcon.Make(p?.Icon ?? "", p?.Kind ?? "page", style.Size * 0.9), t);
                break;
        }
        var b = new Border { Child = content, Padding = new Thickness(2, 0, 3, 0), CornerRadius = new CornerRadius(3), Background = Brushes.Transparent };
        b.MouseEnter += (_, _) => b.SetResourceReference(Border.BackgroundProperty, TK.Hover);
        b.MouseLeave += (_, _) => b.Background = Brushes.Transparent;
        return b;
    }

    /// <summary>marks → Run 的显示格式</summary>
    private void Format(Run r, JArr marks)
    {
        foreach (var m in marks.Objs())
        {
            var a = m.Obj("attrs") ?? new JObj();
            switch (m.Str("type"))
            {
                case "bold": r.FontWeight = FontWeights.SemiBold; break;
                case "italic": r.FontStyle = FontStyles.Italic; break;
                case "underline": r.TextDecorations = Add(r.TextDecorations, TextDecorations.Underline); break;
                case "strike": r.TextDecorations = Add(r.TextDecorations, TextDecorations.Strikethrough); break;
                case "code":
                    r.SetResourceReference(TextElement.FontFamilyProperty, TK.MonoFont);
                    r.FontSize = style.Size * 0.85;
                    r.SetResourceReference(TextElement.BackgroundProperty, TK.CodeBg);
                    r.SetResourceReference(TextElement.ForegroundProperty, TK.CodeText);
                    break;
                case "link":
                    r.SetResourceReference(TextElement.ForegroundProperty, TK.Text2);
                    r.TextDecorations = Add(r.TextDecorations, TextDecorations.Underline);
                    r.Cursor = Cursors.Hand;
                    r.ToolTip = a.Str("href");
                    break;
                case "textColor":
                    if (Theme.NamedColor(a.Str("color")) is { } tc) r.Foreground = Theme.BrushOf(tc);
                    break;
                case "highlight":
                    r.Background = Theme.BrushOf(Theme.HighlightColor(a.Str("color")));
                    break;
                case "subscript": r.BaselineAlignment = BaselineAlignment.Subscript; r.FontSize = style.Size * 0.8; break;
                case "superscript": r.BaselineAlignment = BaselineAlignment.Superscript; r.FontSize = style.Size * 0.8; break;
                case "comment":
                    r.Background = Theme.BrushOf(Colors2.WithAlpha(Theme.Warning, Theme.Dark ? 0.3 : 0.22));
                    r.TextDecorations = Add(r.TextDecorations, new TextDecorationCollection { new TextDecoration(TextDecorationLocation.Underline, Theme.PenOf(Theme.Warning, 1.5), 1, TextDecorationUnit.Pixel, TextDecorationUnit.FontRecommended) });
                    break;
            }
        }
        // 正文里的 #标签（§13.2）：作为普通文字存储，显示成淡色胶囊
        if (marks.Count == 0 && r.Text.StartsWith("#", StringComparison.Ordinal) && Tags.IsTag(r.Text)) r.SetResourceReference(TextElement.ForegroundProperty, TK.Accent);
    }

    private static TextDecorationCollection Add(TextDecorationCollection? a, TextDecorationCollection b)
    {
        var c = new TextDecorationCollection();
        if (a != null) foreach (var d in a) c.Add(d);
        foreach (var d in b) c.Add(d);
        return c;
    }

    /// <summary>当前内容 → ProseMirror content</summary>
    public JArr ReadContent()
    {
        var spans = new List<InlineSpan>();
        foreach (var inline in para.Inlines) Collect(inline, spans, null);
        return InlineModel.ToContent(spans);
    }

    private void Collect(Inline inline, List<InlineSpan> spans, JArr? parentMarks)
    {
        switch (inline)
        {
            case Run r:
                spans.Add(new InlineSpan { Text = r.Text, Marks = r.Tag as JArr ?? parentMarks ?? InferMarks(r) });
                break;
            case LineBreak lb:
                spans.Add(new InlineSpan { Node = lb.Tag as JObj ?? Json.O("type", "hardBreak") });
                break;
            case InlineUIContainer c when c.Tag is JObj node:
                spans.Add(new InlineSpan { Node = node });
                break;
            case Span sp:
                foreach (var child in sp.Inlines) Collect(child, spans, sp.Tag as JArr ?? parentMarks);
                break;
        }
    }

    /// <summary>Tag 丢了（系统拆分了 Run）时按显示格式推断 marks</summary>
    private JArr InferMarks(Run r)
    {
        var a = new JArr();
        if (r.FontWeight.ToOpenTypeWeight() >= 600 && style.Weight.ToOpenTypeWeight() < 600) a.Add(Json.O("type", "bold"));
        if (r.FontStyle == FontStyles.Italic) a.Add(Json.O("type", "italic"));
        if (r.TextDecorations != null)
            foreach (var d in r.TextDecorations)
            {
                if (d.Location == TextDecorationLocation.Strikethrough && !a.Objs().Any(x => x.Str("type") == "strike")) a.Add(Json.O("type", "strike"));
                if (d.Location == TextDecorationLocation.Underline && !a.Objs().Any(x => x.Str("type") == "underline")) a.Add(Json.O("type", "underline"));
            }
        return a;
    }

    public string PlainText
    {
        get
        {
            var sb = new System.Text.StringBuilder();
            foreach (var inline in para.Inlines) Plain(inline, sb);
            return sb.ToString();
        }
    }

    private static void Plain(Inline i, System.Text.StringBuilder sb)
    {
        switch (i)
        {
            case Run r: sb.Append(r.Text); break;
            case LineBreak or InlineUIContainer: sb.Append(Leaves.ObjectChar); break;
            case Span s: foreach (var c in s.Inlines) Plain(c, sb); break;
        }
    }

    // ================= 偏移 ↔ TextPointer =================

    private IEnumerable<Inline> Flat(InlineCollection col)
    {
        foreach (var i in col)
        {
            if (i is Span s && i is not Hyperlink) { foreach (var c in Flat(s.Inlines)) yield return c; }
            else yield return i;
        }
    }

    public TextPointer PointerAt(int offset)
    {
        foreach (var i in Flat(para.Inlines))
        {
            var len = i is Run r ? r.Text.Length : 1;
            if (offset <= len)
            {
                if (i is Run run) return run.ContentStart.GetPositionAtOffset(offset, LogicalDirection.Forward) ?? run.ContentEnd;
                return offset == 0 ? i.ElementStart : i.ElementEnd;
            }
            offset -= len;
        }
        return para.ContentEnd;
    }

    public int OffsetOf(TextPointer p)
    {
        var off = 0;
        foreach (var i in Flat(para.Inlines))
        {
            if (p.CompareTo(i.ElementStart) <= 0) return off;
            if (i is Run r)
            {
                if (p.CompareTo(r.ContentEnd) <= 0) return off + Math.Max(0, r.ContentStart.GetOffsetToPosition(p));
                off += r.Text.Length;
            }
            else
            {
                if (p.CompareTo(i.ElementEnd) < 0) return off;
                off += 1;
            }
        }
        return off;
    }

    public new (int Anchor, int Head) Selection
    {
        get
        {
            var s = OffsetOf(base.Selection.Start);
            var e = OffsetOf(base.Selection.End);
            var caret = OffsetOf(CaretPosition);
            return caret == s && s != e ? (e, s) : (s, e);
        }
    }

    public void Select(int anchor, int head)
    {
        var len = InlineModel.Length(InlineModel.FromContent(ReadContent()));
        anchor = Math.Max(0, Math.Min(len, anchor));
        head = Math.Max(0, Math.Min(len, head));
        base.Selection.Select(PointerAt(anchor), PointerAt(head));
    }

    public void FocusAt(int offset)
    {
        Focus();
        Keyboard.Focus(this);
        Select(offset, offset);
    }

    public bool IsComposing => composing;
    public bool HasFocus => IsKeyboardFocusWithin;

    public bool CaretOnFirstLine
    {
        get
        {
            CaretPosition.GetLineStartPosition(-1, out var moved);
            return moved == 0;
        }
    }

    public bool CaretOnLastLine
    {
        get
        {
            CaretPosition.GetLineStartPosition(1, out var moved);
            return moved == 0;
        }
    }

    public double CaretX => CaretPosition.GetCharacterRect(LogicalDirection.Forward).X;

    public void PlaceCaretAtX(double x, bool firstLine)
    {
        Focus();
        Keyboard.Focus(this);
        UpdateLayout();
        var y = firstLine ? Math.Min(ActualHeight - 1, para.LineHeight / 2) : Math.Max(1, ActualHeight - para.LineHeight / 2);
        var p = GetPositionFromPoint(new Point(Math.Max(0, x), y), true) ?? (firstLine ? para.ContentStart : para.ContentEnd);
        base.Selection.Select(p, p);
    }

    public Rect RectAt(int offset)
    {
        try { return PointerAt(offset).GetCharacterRect(LogicalDirection.Forward); }
        catch { return new Rect(0, 0, 1, FontSize); }
    }

    // ================= 事件 =================

    private void OnTextChanged(object sender, TextChangedEventArgs e)
    {
        UpdatePlaceholder();
        Log.Input($"文本变化 suppress={suppress} composing={composing} [{PlainText}]");
        if (suppress || composing) return;
        host.LeafChanged(this);
    }

    private void OnSelectionChanged(object sender, RoutedEventArgs e)
    {
        if (!suppress) host.LeafSelectionChanged(this);
    }

    private void OnGotFocus(object sender, KeyboardFocusChangedEventArgs e)
    {
        UpdatePlaceholder();
        host.LeafFocused(this);
    }

    private void OnLostFocus(object sender, KeyboardFocusChangedEventArgs e)
    {
        composing = false;
        UpdatePlaceholder();
    }

    /// <summary>这次组字期间出现过组字文字（真正的输入法拼写过程）；只有开始、没有文字的是「直通」输入（输入法英文模式、注入的 Unicode）</summary>
    private bool compositionHadText;

    private void OnCompositionStart(object sender, TextCompositionEventArgs e)
    {
        composing = true;
        compositionHadText = !string.IsNullOrEmpty(e.TextComposition?.CompositionText);
        Log.Input("组字开始 [" + e.TextComposition?.CompositionText + "]");
    }

    private void OnCompositionUpdate(object sender, TextCompositionEventArgs e)
    {
        composing = true;
        if (!string.IsNullOrEmpty(e.TextComposition?.CompositionText)) compositionHadText = true;
        Log.Input("组字更新 [" + e.TextComposition?.CompositionText + "]");
    }

    protected override void OnPreviewTextInput(TextCompositionEventArgs e)
    {
        // 输入法提交（或普通输入）：组字结束
        var wasComposing = composing;
        composing = false;
        Log.Input($"提交输入 [{e.Text}] wasComposing={wasComposing} 当前 [{PlainText}]");
        if (!IsReadOnly && e.Text.Length > 0 && host.LeafBeforeInput(this, e.Text))
        {
            // 编辑器接管了这次输入（快捷输入触发字符、命令在路上时暂存）：冒泡阶段不再做输入后处理
            takenOver = e.TextComposition;
            e.Handled = true;
            if (wasComposing) host.LeafChanged(this);
            return;
        }
        if (wasComposing && !compositionHadText && !IsReadOnly && e.Text.Length > 0 && e.Text[0] >= ' ')
        {
            // 「直通」组字（只有开始、没有组字文字，最后直接给结果）：TextEditor 认为文字已由 TSF 放进文档而不再插入，
            // 但 TSF 并没有放——刚由程序设置过内容或光标的文本框里尤其如此，打的字整段丢失（Windows 11 微软拼音英文模式、注入输入实测）。
            // 这里自己按选区插入，并照常走写回与输入后处理
            e.Handled = true;
            var sel = base.Selection;
            sel.Text = e.Text;
            CaretPosition = sel.End;
            // 写回由 TextChanged 完成（此时已不在组字状态）；预览阶段处理掉后不会再有冒泡的 TextInput，输入后处理（斜杠菜单、配对括号）就在这里做，
            // 光标正好在这个字后面。记下这次组字，万一仍有冒泡事件也不重复处理
            takenOver = e.TextComposition;
            host.LeafTextInput(this, e.Text);
            return;
        }
        base.OnPreviewTextInput(e);
        if (e.Handled) return;
        // 组字期间的 TextChanged 被跳过了，结果落定后补一次写回
        if (wasComposing && !IsReadOnly) Ui.Post(() => host.LeafChanged(this), System.Windows.Threading.DispatcherPriority.Input);
    }

    /// <summary>
    /// 文字已插入文档（TextInput 冒泡到这里时 TextEditor 已处理完）：立刻做输入后处理。
    /// 原来投递到调度队列再做，连续快速输入时「/」之后的字已经进来了，按光标前的文字判断就认不出斜杠触发。
    /// </summary>
    private TextComposition? takenOver;

    private void OnTextInputDone(object sender, TextCompositionEventArgs e)
    {
        if (ReferenceEquals(e.TextComposition, takenOver))
        {
            takenOver = null;
            return;
        }
        if (!IsReadOnly && !composing && e.Text.Length > 0) host.LeafTextInput(this, e.Text);
    }

    protected override void OnPreviewKeyDown(KeyEventArgs e)
    {
        if (e.Key == Key.ImeProcessed || composing)
        {
            base.OnPreviewKeyDown(e);
            return;
        }
        host.LeafKey(this, e);
        if (!e.Handled) base.OnPreviewKeyDown(e);
    }

    protected override void OnPreviewMouseLeftButtonUp(MouseButtonEventArgs e)
    {
        base.OnPreviewMouseLeftButtonUp(e);
        // 链接：Ctrl+点击打开（只读时单击即开）
        if ((Keyboard.Modifiers.HasFlag(ModifierKeys.Control) || IsReadOnly) && GetPositionFromPoint(e.GetPosition(this), false) is { } p && p.Parent is Run r && r.Tag is JArr marks
            && marks.Objs().FirstOrDefault(m => m.Str("type") == "link") is { } link)
        {
            e.Handled = true;
            host.LinkClicked(link, Keyboard.Modifiers.HasFlag(ModifierKeys.Shift));
        }
    }

    protected override void OnContextMenuOpening(ContextMenuEventArgs e)
    {
        host.LeafContextMenu(this, e);
        if (!e.Handled) base.OnContextMenuOpening(e);
    }

    private void OnPasting(object sender, DataObjectPastingEventArgs e)
    {
        e.CancelCommand();
        if (!IsReadOnly) host.LeafPaste(this, e.DataObject);
    }

    private void OnCopying(object sender, DataObjectCopyingEventArgs e)
    {
        // 复制时只放纯文本与 Unicode 文本（不带 RichTextBox 自己的 XAML / RTF 格式，粘到别处干净）
        try
        {
            var text = base.Selection.Text.Replace(Leaves.ObjectChar.ToString(), "");
            e.CancelCommand();
            Clipboard2.SetText(text);
        }
        catch { }
    }

    private void UpdatePlaceholder()
    {
        var empty = para.Inlines.Count == 0 || para.Inlines.Count == 1 && para.Inlines.FirstInline is Run r && r.Text.Length == 0;
        placeholder.Visibility = empty && style.Placeholder.Length > 0 && (IsKeyboardFocusWithin || style.Placeholder != L.T("page.placeholder")) && !IsReadOnly ? Visibility.Visible : Visibility.Collapsed;
    }

    // ================= 查找高亮 =================

    private readonly List<TextRange> highlights = new();

    public void Highlight(List<(int From, int To, bool Current)>? ranges)
    {
        suppress = true;
        try
        {
            foreach (var h in highlights) h.ApplyPropertyValue(TextElement.BackgroundProperty, null);
            highlights.Clear();
            // 清掉高亮会丢掉 highlight 标记的底色：重新按 marks 套一次
            if (ranges == null || ranges.Count == 0)
            {
                foreach (var r in Flat(para.Inlines).OfType<Run>()) if (r.Tag is JArr m) { r.Background = null; Format(r, m); }
                return;
            }
            foreach (var (from, to, current) in ranges)
            {
                var tr = new TextRange(PointerAt(from), PointerAt(to));
                tr.ApplyPropertyValue(TextElement.BackgroundProperty, Theme.BrushOf(Colors2.WithAlpha(current ? Theme.Warning : Theme.Accent, current ? 0.55 : 0.25)));
                highlights.Add(tr);
            }
        }
        finally { suppress = false; }
    }

    /// <summary>释放：解除事件（视图被回收时由块视图调用）</summary>
    public void Release()
    {
        TextChanged -= OnTextChanged;
        RemoveHandler(TextInputEvent, new TextCompositionEventHandler(OnTextInputDone));
        SelectionChanged -= OnSelectionChanged;
        GotKeyboardFocus -= OnGotFocus;
        LostKeyboardFocus -= OnLostFocus;
        DataObject.RemovePastingHandler(this, OnPasting);
        DataObject.RemoveCopyingHandler(this, OnCopying);
        TextCompositionManager.RemovePreviewTextInputStartHandler(this, OnCompositionStart);
        TextCompositionManager.RemovePreviewTextInputUpdateHandler(this, OnCompositionUpdate);
        CommandBindings.Clear();
        // 关掉拼写检查：WPF 的 Speller 在调度队列里排着空闲时的检查任务（ApplicationIdle），任务抓着 TextEditor → 本文本框 → 整个页面编辑器；
        // 不关的话这些视图要等队列空闲才放，期间页面编辑器、块视图全部无法回收，系统拼写检查器的 COM 对象也一直占着
        SpellCheck.IsEnabled = false;
        para.Inlines.Clear();
        counted.Dispose();
    }
}

/// <summary>#标签识别（§13.2，同 Obsidian：# 后接非空白、非标点开头，可含 / - _ 与中日韩文字，纯数字不算）</summary>
internal static class Tags
{
    private static readonly System.Text.RegularExpressions.Regex Re = new(@"(?<![\w#])#([\p{L}\p{N}_][\p{L}\p{N}_/\-]*)", System.Text.RegularExpressions.RegexOptions.Compiled);

    public static bool IsTag(string s) => Re.IsMatch(s) && !s.Substring(1).All(char.IsDigit);

    public static IEnumerable<(int Index, int Length, string Tag)> Find(string text)
    {
        foreach (System.Text.RegularExpressions.Match m in Re.Matches(text))
        {
            var tag = m.Groups[1].Value;
            if (tag.All(char.IsDigit)) continue;
            yield return (m.Index, m.Length, tag);
        }
    }
}
