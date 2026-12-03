using System.Windows;
using System.Windows.Controls;
using System.Windows.Documents;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 智能体回复的 Markdown 原生渲染（只读、可选中复制）：核心 md.parse 把增强 Markdown 转成块 JSON（spec §5.2 节点），这里排成 FlowDocument。
/// 段落、标题、列表（含任务）、引用、标注框、折叠块、代码块（code.tokens 着色）、表格、分隔线、公式；行内粗体、斜体、下划线、删除线、代码、链接、
/// 文字颜色、高亮、提及、行内公式。流式输出时按 120 ms 节流重排。链接：lemon://page/&lt;id&gt; 与页面提及在当前标签打开页面（Ctrl 点击新标签），外链用浏览器打开。
/// </summary>
internal sealed class AgentMarkdown : Border
{
    private readonly RichTextBox box;
    private string pending = "";
    private string? rendered;
    private bool busy;
    private JArr? blocks;
    public double BaseSize = 14;
    public string Ws = "";
    private static readonly Dictionary<string, JArr> TokenCache = new(StringComparer.Ordinal);

    public AgentMarkdown(string ws)
    {
        Ws = ws;
        box = new RichTextBox
        {
            IsReadOnly = true, IsDocumentEnabled = true, BorderThickness = new Thickness(0), Background = Brushes.Transparent, Padding = new Thickness(0),
            IsReadOnlyCaretVisible = false, FocusVisualStyle = null, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, MinHeight = 0, IsUndoEnabled = false,
        };
        box.Template = PlainTemplate();
        box.SetResourceReference(RichTextBox.ForegroundProperty, TK.Text);
        box.SetResourceReference(RichTextBox.SelectionBrushProperty, TK.Accent);
        Child = box;
        Theme.Changed.Watch(this, () => { if (blocks != null) Build(blocks); });
        // 只读文档会吃掉滚轮：交给外层消息列表
        box.PreviewMouseWheel += (_, e) =>
        {
            if (e.Handled) return;
            e.Handled = true;
            RaiseEvent(new MouseWheelEventArgs(e.MouseDevice, e.Timestamp, e.Delta) { RoutedEvent = MouseWheelEvent, Source = this });
        };
    }

    private static ControlTemplate? plainTemplate;

    private static ControlTemplate PlainTemplate()
    {
        if (plainTemplate != null) return plainTemplate;
        var t = new ControlTemplate(typeof(RichTextBox));
        var sv = new FrameworkElementFactory(typeof(ScrollViewer), "PART_ContentHost");
        sv.SetValue(ScrollViewer.FocusableProperty, false);
        sv.SetValue(ScrollViewer.HorizontalScrollBarVisibilityProperty, ScrollBarVisibility.Disabled);
        sv.SetValue(ScrollViewer.VerticalScrollBarVisibilityProperty, ScrollBarVisibility.Disabled);
        t.VisualTree = sv;
        t.Seal();
        plainTemplate = t;
        return t;
    }

    /// <summary>设置正文（节流：上一次解析还没回来时只记下最新文本）</summary>
    public void SetMarkdown(string text)
    {
        pending = text ?? "";
        if (busy || pending == rendered) return;
        Ui.Run(Pump);
    }

    private async Task Pump()
    {
        busy = true;
        try
        {
            while (pending != rendered)
            {
                var text = pending;
                try
                {
                    var r = await Core.Obj("md.parse", Json.O("text", text));
                    rendered = text;
                    blocks = r.Arr("blocks") ?? r.Obj("doc")?.Arr("content") ?? r.Arr("content") ?? r["$value"] as JArr ?? new JArr();
                    Build(blocks);
                }
                catch (Exception e)
                {
                    rendered = text;
                    blocks = null;
                    Log.Info("md.parse 失败，按纯文本显示：" + e.Message);
                    ShowPlain(text);
                }
                await Task.Delay(120);
            }
        }
        finally { busy = false; }
    }

    private void ShowPlain(string text)
    {
        var doc = NewDoc();
        foreach (var para in text.Replace("\r\n", "\n").Split(new[] { "\n\n" }, StringSplitOptions.None))
        {
            var p = new Paragraph { Margin = new Thickness(0, 0, 0, 6) };
            var lines = para.Split('\n');
            for (var i = 0; i < lines.Length; i++)
            {
                if (i > 0) p.Inlines.Add(new LineBreak());
                p.Inlines.Add(new Run(lines[i]));
            }
            doc.Blocks.Add(p);
        }
        box.Document = doc;
    }

    private FlowDocument NewDoc()
    {
        var doc = new FlowDocument { PagePadding = new Thickness(0), FontSize = BaseSize, TextAlignment = TextAlignment.Left, LineHeight = BaseSize * Theme.BodyLineHeight };
        doc.SetResourceReference(FlowDocument.FontFamilyProperty, TK.UiFont);
        doc.SetResourceReference(FlowDocument.ForegroundProperty, TK.Text);
        return doc;
    }

    private void Build(JArr list)
    {
        var doc = NewDoc();
        foreach (var n in list.Objs()) AddBlock(doc.Blocks, n, 0);
        // 最后一块不要下边距
        if (doc.Blocks.LastBlock is { } last) last.Margin = new Thickness(last.Margin.Left, last.Margin.Top, last.Margin.Right, 0);
        box.Document = doc;
    }

    // ================= 块 =================

    private void AddBlock(BlockCollection target, JObj n, int depth)
    {
        var a = n.ObjOrEmpty("attrs");
        switch (n.Str("type"))
        {
            case "paragraph":
            {
                var p = new Paragraph { Margin = new Thickness(0, 0, 0, 6) };
                AddInlines(p.Inlines, n.ArrOrEmpty("content"));
                ApplyBlockColor(p, a);
                target.Add(p);
                break;
            }
            case "heading":
            {
                var level = Math.Max(1, Math.Min(3, a.Int("level", 1)));
                var p = new Paragraph
                {
                    FontSize = level switch { 1 => BaseSize * 1.45, 2 => BaseSize * 1.25, _ => BaseSize * 1.1 },
                    FontWeight = Theme.HeadingWeight, Margin = new Thickness(0, 8, 0, 4), LineHeight = double.NaN,
                };
                AddInlines(p.Inlines, n.ArrOrEmpty("content"));
                target.Add(p);
                break;
            }
            case "bulletList":
            case "orderedList":
            case "taskList":
            {
                var task = n.Str("type") == "taskList";
                var ordered = n.Str("type") == "orderedList";
                var list = new List
                {
                    MarkerStyle = task ? TextMarkerStyle.None : ordered ? TextMarkerStyle.Decimal : depth % 2 == 0 ? TextMarkerStyle.Disc : TextMarkerStyle.Circle,
                    Margin = new Thickness(0, 0, 0, 6), Padding = new Thickness(task ? 4 : 20, 0, 0, 0),
                };
                if (ordered && a.Int("start", 1) > 1) list.StartIndex = a.Int("start", 1);
                foreach (var item in n.ArrOrEmpty("content").Objs())
                {
                    var li = new ListItem();
                    var kids = item.ArrOrEmpty("content").Objs().ToList();
                    for (var i = 0; i < kids.Count; i++)
                    {
                        if (i == 0 && task && kids[i].Str("type") == "paragraph")
                        {
                            var checkedOn = item.ObjOrEmpty("attrs").Bool("checked");
                            var p = new Paragraph { Margin = new Thickness(0, 0, 0, 2) };
                            var mark = new IconView("checkbox", BaseSize) { Margin = new Thickness(0, 0, 6, -2) };
                            mark.SetResourceReference(IconView.ForegroundProperty, checkedOn ? TK.Accent : TK.Text3);
                            p.Inlines.Add(new InlineUIContainer(checkedOn ? CheckGlyph() : (UIElement)mark) { BaselineAlignment = BaselineAlignment.Center });
                            var span = new Span();
                            AddInlines(span.Inlines, kids[i].ArrOrEmpty("content"));
                            if (checkedOn)
                            {
                                span.TextDecorations = TextDecorations.Strikethrough;
                                span.SetResourceReference(TextElement.ForegroundProperty, TK.Text3);
                            }
                            p.Inlines.Add(span);
                            li.Blocks.Add(p);
                            continue;
                        }
                        AddBlock(li.Blocks, kids[i], depth + 1);
                        if (li.Blocks.LastBlock is Paragraph lp) lp.Margin = new Thickness(0, 0, 0, 2);
                    }
                    list.ListItems.Add(li);
                }
                target.Add(list);
                break;
            }
            case "blockquote":
            {
                var sec = new Section { Margin = new Thickness(0, 0, 0, 6), Padding = new Thickness(12, 2, 0, 2), BorderThickness = new Thickness(3, 0, 0, 0) };
                sec.SetResourceReference(Block.BorderBrushProperty, TK.Text);
                foreach (var c in n.ArrOrEmpty("content").Objs()) AddBlock(sec.Blocks, c, depth);
                target.Add(sec);
                break;
            }
            case "callout":
            {
                var sec = new Section { Margin = new Thickness(0, 2, 0, 8), Padding = new Thickness(12, 8, 12, 8) };
                var bg = Theme.NamedColor(a.Str("color", "gray_background").EndsWith("_background", StringComparison.Ordinal) ? a.Str("color", "gray_background") : a.Str("color", "gray") + "_background");
                sec.Background = Theme.BrushOf(bg ?? Theme.BgSoft);
                foreach (var c in n.ArrOrEmpty("content").Objs()) AddBlock(sec.Blocks, c, depth);
                target.Add(sec);
                break;
            }
            case "toggle":
            {
                foreach (var c in n.ArrOrEmpty("content").Objs())
                {
                    if (c.Str("type") == "toggleTitle")
                    {
                        var p = new Paragraph { Margin = new Thickness(0, 0, 0, 4), FontWeight = FontWeights.SemiBold };
                        AddInlines(p.Inlines, c.ArrOrEmpty("content"));
                        target.Add(p);
                    }
                    else
                    {
                        var sec = new Section { Padding = new Thickness(18, 0, 0, 0) };
                        foreach (var k in c.ArrOrEmpty("content").Objs()) AddBlock(sec.Blocks, k, depth);
                        target.Add(sec);
                    }
                }
                break;
            }
            case "codeBlock":
                target.Add(CodeBlock(Leaves.PlainText(n), a.Str("language")));
                break;
            case "mermaid":
            case "graphviz":
                target.Add(CodeBlock(a.Str("code"), n.Str("type") == "mermaid" ? "mermaid" : "dot"));
                break;
            case "chart":
                target.Add(CodeBlock(a["data"] is JObj d ? Json.Pretty(d) : a.Str("data"), "json"));
                break;
            case "mathBlock":
            {
                var latex = a.Str("latex");
                FrameworkElement el;
                try { el = InlineMath.Create(latex, BaseSize * 1.15, Theme.BrushOf(Theme.Text)); }
                catch { el = K.Text(latex, BaseSize, TK.Text, mono: true); }
                el.HorizontalAlignment = HorizontalAlignment.Center;
                target.Add(new BlockUIContainer(el) { Margin = new Thickness(0, 4, 0, 8) });
                break;
            }
            case "horizontalRule":
            {
                var line = K.HLine(TK.Border);
                line.Margin = new Thickness(0, 6, 0, 6);
                target.Add(new BlockUIContainer(line) { Margin = new Thickness(0, 2, 0, 6) });
                break;
            }
            case "table":
                target.Add(Table(n));
                break;
            case "image":
            {
                var p = new Paragraph { Margin = new Thickness(0, 0, 0, 6) };
                var src = a.Str("src");
                var text = a.Str("alt").Length > 0 ? a.Str("alt") : a.Str("title").Length > 0 ? a.Str("title") : L.T("editor.image");
                var link = new Hyperlink(new Run("[" + text + "]"));
                link.Click += (_, _) => OpenHref(src);
                StyleLink(link);
                p.Inlines.Add(link);
                target.Add(p);
                break;
            }
            case "columns":
            case "column":
            case "syncedBlock":
            case "toggleBody":
                foreach (var c in n.ArrOrEmpty("content").Objs()) AddBlock(target, c, depth);
                break;
            case "childPage":
            case "linkToPage":
            case "childDatabase":
            {
                var p = new Paragraph { Margin = new Thickness(0, 0, 0, 6) };
                var id = a.Str("pageId");
                var title = Workspaces.Store(Ws).Page(id)?.DisplayTitle ?? L.T("common.untitled");
                var link = new Hyperlink(new Run(title));
                link.Click += (_, _) => OpenPage(id);
                StyleLink(link);
                p.Inlines.Add(link);
                target.Add(p);
                break;
            }
            default:
            {
                // 不认识的块：有子块就展开，有文字就显示文字
                if (n.Arr("content") is { Count: > 0 } c0 && c0.Objs().Any(x => x.Str("type") is not ("text" or "mention" or "mathInline" or "hardBreak")))
                    foreach (var c in c0.Objs()) AddBlock(target, c, depth);
                else
                {
                    var text = Leaves.ReadableText(n);
                    if (text.Length > 0) target.Add(new Paragraph(new Run(text)) { Margin = new Thickness(0, 0, 0, 6) });
                }
                break;
            }
        }
    }

    private UIElement CheckGlyph()
    {
        var b = new Border { Width = BaseSize, Height = BaseSize, CornerRadius = new CornerRadius(3), Margin = new Thickness(0, 0, 6, -2), Child = K.Icon("check", BaseSize - 4) };
        b.SetResourceReference(Border.BackgroundProperty, TK.Accent);
        b.SetResourceReference(TextElement.ForegroundProperty, TK.AccentText);
        return b;
    }

    private static void ApplyBlockColor(Paragraph p, JObj attrs)
    {
        var c = attrs.Str("color");
        if (c.Length == 0 || Theme.NamedColor(c) is not { } col) return;
        if (c.EndsWith("_background", StringComparison.Ordinal)) p.Background = Theme.BrushOf(col);
        else p.Foreground = Theme.BrushOf(col);
    }

    private Block CodeBlock(string code, string lang)
    {
        var p = new Paragraph
        {
            Margin = new Thickness(0, 2, 0, 8), Padding = new Thickness(12, 9, 12, 9), FontSize = BaseSize * 0.9, LineHeight = BaseSize * 0.9 * 1.45,
        };
        p.SetResourceReference(TextElement.FontFamilyProperty, TK.MonoFont);
        p.SetResourceReference(Block.BackgroundProperty, TK.CodeBg);
        var text = code.TrimEnd('\n');
        var key = lang + "\u0001" + text;
        if (lang.Length > 0 && TokenCache.TryGetValue(key, out var cached)) Colorize(p, text, cached);
        else
        {
            AddPlainLines(p.Inlines, text);
            if (lang.Length > 0 && text.Length > 0 && text.Length < 200_000)
                Ui.Run(async () =>
                {
                    try
                    {
                        var r = await Core.Obj("code.tokens", Json.O("lang", lang, "text", text));
                        var tokens = r.ArrOrEmpty("tokens");
                        if (TokenCache.Count > 200) TokenCache.Clear();
                        TokenCache[key] = tokens;
                        Colorize(p, text, tokens);
                    }
                    catch (Exception e) { Log.Info("代码着色失败：" + e.Message); }
                });
        }
        return p;
    }

    private static void AddPlainLines(InlineCollection target, string text)
    {
        var lines = text.Split('\n');
        for (var i = 0; i < lines.Length; i++)
        {
            if (i > 0) target.Add(new LineBreak());
            if (lines[i].Length > 0) target.Add(new Run(lines[i]));
        }
    }

    /// <summary>按 code.tokens 的 [开始, 长度, 类别]（UTF-16 偏移，§12.6）上色</summary>
    private static void Colorize(Paragraph p, string text, JArr tokens)
    {
        p.Inlines.Clear();
        var pos = 0;
        void Plain(int end, Brush? brush)
        {
            if (end <= pos) return;
            var seg = text.Substring(pos, end - pos);
            var lines = seg.Split('\n');
            for (var i = 0; i < lines.Length; i++)
            {
                if (i > 0) p.Inlines.Add(new LineBreak());
                if (lines[i].Length == 0) continue;
                var r = new Run(lines[i]);
                if (brush != null) r.Foreground = brush;
                p.Inlines.Add(r);
            }
            pos = end;
        }
        foreach (var t in tokens.OfType<JArr>())
        {
            if (t.Count < 3) continue;
            var start = (int)Json.AsNumber(t[0]);
            var len = (int)Json.AsNumber(t[1]);
            if (start < pos || start + len > text.Length || len <= 0) continue;
            Plain(start, null);
            Plain(start + len, Theme.BrushOf(Theme.Syntax(Json.AsString(t[2]))));
        }
        Plain(text.Length, null);
    }

    private Block Table(JObj n)
    {
        var t = new Table { CellSpacing = 0, Margin = new Thickness(0, 2, 0, 8), BorderThickness = new Thickness(1, 1, 0, 0) };
        t.SetResourceReference(Block.BorderBrushProperty, TK.Border);
        var rows = n.ArrOrEmpty("content").Objs().ToList();
        var cols = rows.Count == 0 ? 0 : rows.Max(r => r.ArrOrEmpty("content").Count);
        for (var i = 0; i < cols; i++) t.Columns.Add(new TableColumn());
        var group = new TableRowGroup();
        foreach (var r in rows)
        {
            var tr = new TableRow();
            foreach (var c in r.ArrOrEmpty("content").Objs())
            {
                var cell = new TableCell { Padding = new Thickness(8, 4, 8, 4), BorderThickness = new Thickness(0, 0, 1, 1) };
                cell.SetResourceReference(TableCell.BorderBrushProperty, TK.Border);
                if (c.Str("type") == "tableHeader")
                {
                    cell.FontWeight = FontWeights.SemiBold;
                    cell.SetResourceReference(TableCell.BackgroundProperty, TK.BgSoft);
                }
                var span = c.ObjOrEmpty("attrs").Int("colspan", 1);
                if (span > 1) cell.ColumnSpan = span;
                foreach (var k in c.ArrOrEmpty("content").Objs()) AddBlock(cell.Blocks, k, 0);
                if (cell.Blocks.LastBlock is { } lb) lb.Margin = new Thickness(0);
                if (cell.Blocks.Count == 0) cell.Blocks.Add(new Paragraph());
                tr.Cells.Add(cell);
            }
            group.Rows.Add(tr);
        }
        t.RowGroups.Add(group);
        return t;
    }

    // ================= 行内 =================

    private void AddInlines(InlineCollection target, JArr content)
    {
        foreach (var x in content.Objs())
        {
            switch (x.Str("type"))
            {
                case "text":
                    target.Add(TextInline(x.Str("text"), x.ArrOrEmpty("marks")));
                    break;
                case "hardBreak":
                    target.Add(new LineBreak());
                    break;
                case "mention":
                    target.Add(Mention(x.ObjOrEmpty("attrs")));
                    break;
                case "mathInline":
                {
                    var latex = x.ObjOrEmpty("attrs").Str("latex");
                    FrameworkElement el;
                    try { el = InlineMath.Create(latex, BaseSize, Theme.BrushOf(Theme.Text)); }
                    catch { el = K.Text(latex, BaseSize, TK.Text, mono: true); }
                    target.Add(new InlineUIContainer(el) { BaselineAlignment = BaselineAlignment.Center });
                    break;
                }
                default:
                    var t = Leaves.ReadableText(x);
                    if (t.Length > 0) target.Add(new Run(t));
                    break;
            }
        }
    }

    private Inline TextInline(string text, JArr marks)
    {
        Inline inner = new Run(text);
        string? href = null;
        foreach (var m in marks.Objs())
        {
            var ma = m.ObjOrEmpty("attrs");
            switch (m.Str("type"))
            {
                case "bold": inner.FontWeight = FontWeights.SemiBold; break;
                case "italic": inner.FontStyle = FontStyles.Italic; break;
                case "underline": inner.TextDecorations = MergeDecorations(inner.TextDecorations, TextDecorations.Underline); break;
                case "strike": inner.TextDecorations = MergeDecorations(inner.TextDecorations, TextDecorations.Strikethrough); break;
                case "code":
                    inner.SetResourceReference(TextElement.FontFamilyProperty, TK.MonoFont);
                    inner.FontSize = BaseSize * 0.88;
                    inner.SetResourceReference(TextElement.BackgroundProperty, TK.CodeBg);
                    inner.SetResourceReference(TextElement.ForegroundProperty, TK.CodeText);
                    break;
                case "textColor":
                    if (Theme.NamedColor(ma.Str("color")) is { } fc) inner.Foreground = Theme.BrushOf(fc);
                    break;
                case "highlight":
                    inner.Background = Theme.BrushOf(Theme.HighlightColor(ma.Str("color")));
                    break;
                case "subscript": inner.BaselineAlignment = BaselineAlignment.Subscript; inner.FontSize = BaseSize * 0.8; break;
                case "superscript": inner.BaselineAlignment = BaselineAlignment.Superscript; inner.FontSize = BaseSize * 0.8; break;
                case "link": href = ma.Str("href"); break;
            }
        }
        if (href == null) return inner;
        var link = new Hyperlink(inner);
        var h = href;
        link.Click += (_, _) => OpenHref(h);
        StyleLink(link);
        link.ToolTip = h;
        return link;
    }

    private static TextDecorationCollection MergeDecorations(TextDecorationCollection? a, TextDecorationCollection b)
    {
        if (a == null || a.Count == 0) return b;
        var c = new TextDecorationCollection(a);
        foreach (var d in b) c.Add(d);
        c.Freeze();
        return c;
    }

    private Inline Mention(JObj a)
    {
        var kind = a.Str("kind", "page");
        if (kind == "page")
        {
            var id = a.Str("id");
            var title = Workspaces.Store(Ws).Page(id)?.DisplayTitle ?? (a.Str("label").Length > 0 ? a.Str("label") : L.T("common.untitled"));
            var link = new Hyperlink(new Run(title));
            link.Click += (_, _) => OpenPage(id);
            StyleLink(link);
            return link;
        }
        if (kind == "user")
        {
            var name = a.Str("label").Length > 0 ? a.Str("label") : Workspaces.Store(Ws).UserName(a.Str("id"));
            var r = new Run("@" + name);
            r.SetResourceReference(TextElement.ForegroundProperty, TK.Text2);
            return r;
        }
        var d = a.Str("date") + (a.Str("endDate").Length > 0 ? " → " + a.Str("endDate") : "");
        var dr = new Run("@" + d);
        dr.SetResourceReference(TextElement.ForegroundProperty, TK.Text2);
        return dr;
    }

    private static void StyleLink(Hyperlink link)
    {
        link.SetResourceReference(TextElement.ForegroundProperty, TK.Accent);
        link.TextDecorations = null;
        link.Cursor = Cursors.Hand;
        link.MouseEnter += (_, _) => link.TextDecorations = TextDecorations.Underline;
        link.MouseLeave += (_, _) => link.TextDecorations = null;
    }

    private void OpenHref(string href)
    {
        if (href.StartsWith("lemon://page/", StringComparison.Ordinal))
        {
            var rest = href.Substring("lemon://page/".Length);
            var hash = rest.IndexOf('#');
            OpenPage(hash >= 0 ? rest.Substring(0, hash) : rest, hash >= 0 ? rest.Substring(hash + 1) : "");
            return;
        }
        if (href.StartsWith("lemon://file/", StringComparison.Ordinal) || href.StartsWith("file:", StringComparison.Ordinal))
        {
            var id = href.StartsWith("file:", StringComparison.Ordinal) ? href.Substring(5) : href.Substring("lemon://file/".Length);
            MainWindow.Instance?.Workbench.OpenFile("file:" + id, id);
            return;
        }
        Shell.OpenUrl(href);
    }

    private void OpenPage(string id, string anchor = "")
    {
        if (id.Length == 0) return;
        MainWindow.Instance?.Workbench.OpenPage(Ws, id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control), anchor);
    }
}
