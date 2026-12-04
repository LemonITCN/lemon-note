using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using ICSharpCode.AvalonEdit;
using ICSharpCode.AvalonEdit.Document;
using ICSharpCode.AvalonEdit.Rendering;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 代码块的编辑视图（AvalonEdit，§14.1 唯一允许的第三方库）：着色来自核心 code.tokens（§12.6，UTF-16 偏移、8 类），
/// 改动后去抖 250 ms 重新取；回车是换行，Tab 缩进，Esc / Ctrl+回车 跳出代码块交给编辑器。
/// </summary>
internal sealed class CodeLeaf : ILeaf
{
    private readonly ILeafHost host;
    private readonly TextEditor editor;
    private readonly TokenColorizer colorizer = new();
    private readonly CountedResource counted = new("text_view");
    private string language;
    private bool suppress;
    private DispatcherTimerLite? tokenTimer;
    private CancellationTokenSource? tokenCts;
    public List<int> Path { get; set; }
    public string NodeType => "codeBlock";
    public FrameworkElement View => editor;

    public CodeLeaf(ILeafHost host, JObj node, List<int> path, string language)
    {
        this.host = host;
        Path = path;
        this.language = language;
        editor = new TextEditor
        {
            ShowLineNumbers = false, WordWrap = true, HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, VerticalScrollBarVisibility = ScrollBarVisibility.Disabled,
            FontSize = 14, Padding = new Thickness(0), Background = Brushes.Transparent, BorderThickness = new Thickness(0),
        };
        editor.SetResourceReference(Control.FontFamilyProperty, TK.MonoFont);
        editor.SetResourceReference(Control.ForegroundProperty, TK.Text);
        editor.Options.EnableHyperlinks = false;
        editor.Options.EnableEmailHyperlinks = false;
        editor.Options.ConvertTabsToSpaces = true;
        editor.Options.IndentationSize = 2;
        editor.TextArea.TextView.LineTransformers.Add(colorizer);
        editor.TextArea.SelectionBrush = Theme.BrushOf(Colors2.WithAlpha(Theme.Accent, 0.28));
        editor.TextArea.SelectionBorder = null;
        editor.TextArea.SelectionForeground = null;
        editor.Text = Text(node);
        editor.TextChanged += OnChanged;
        editor.TextArea.Caret.PositionChanged += OnCaret;
        editor.TextArea.GotKeyboardFocus += OnFocus;
        editor.PreviewKeyDown += OnKey;
        DataObject.AddPastingHandler(editor.TextArea, OnPaste);
        Theme.Changed.Watch(editor, () => { editor.TextArea.SelectionBrush = Theme.BrushOf(Colors2.WithAlpha(Theme.Accent, 0.28)); editor.TextArea.TextView.Redraw(); });
        ScheduleTokens(0);
    }

    private static string Text(JObj node) => string.Concat(node.ArrOrEmpty("content").Objs().Select(x => x.Str("text")));

    public void SetLanguage(string lang)
    {
        language = lang;
        ScheduleTokens(0);
    }

    public JArr ReadContent() => editor.Text.Length == 0 ? new JArr() : Json.A(Json.O("type", "text", "text", editor.Text));

    public void SetContent(JObj leafNode, bool keepCaret)
    {
        var text = Text(leafNode);
        if (text == editor.Text) return;
        var old = editor.Text;
        var caret = editor.CaretOffset;
        suppress = true;
        try
        {
            // 只替换变了的那一段，保持撤销与光标
            var (from, to, ins) = TextDiff.Splice(old, text);
            editor.Document.Replace(from, to - from, ins);
        }
        finally { suppress = false; }
        if (keepCaret) editor.CaretOffset = Math.Min(editor.Text.Length, TextDiff.MapOffset(old, text, caret));
        ScheduleTokens(150);
    }

    public string PlainText => editor.Text;

    public (int Anchor, int Head) Selection
    {
        get
        {
            var sel = editor.TextArea.Selection;
            if (sel.IsEmpty) return (editor.CaretOffset, editor.CaretOffset);
            var s = editor.SelectionStart;
            var e = s + editor.SelectionLength;
            return editor.CaretOffset == s ? (e, s) : (s, e);
        }
    }

    public void Select(int anchor, int head)
    {
        var len = editor.Text.Length;
        anchor = Math.Max(0, Math.Min(len, anchor));
        head = Math.Max(0, Math.Min(len, head));
        editor.Select(Math.Min(anchor, head), Math.Abs(head - anchor));
        editor.CaretOffset = head;
    }

    public void FocusAt(int offset)
    {
        editor.Focus();
        Keyboard.Focus(editor.TextArea);
        Select(offset, offset);
    }

    public bool IsComposing => false;
    public bool HasFocus => editor.IsKeyboardFocusWithin;
    public bool CaretOnFirstLine => editor.TextArea.Caret.Line == 1;
    public bool CaretOnLastLine => editor.TextArea.Caret.Line == editor.Document.LineCount;
    public double CaretX => editor.TextArea.Caret.CalculateCaretRectangle().X;

    public void PlaceCaretAtX(double x, bool firstLine)
    {
        editor.Focus();
        var line = firstLine ? 1 : editor.Document.LineCount;
        var pos = editor.TextArea.TextView.GetPosition(new Point(x, editor.TextArea.TextView.GetVisualTopByDocumentLine(line) + 2));
        editor.TextArea.Caret.Position = pos ?? new TextViewPosition(line, 1);
    }

    public Rect RectAt(int offset)
    {
        var loc = editor.Document.GetLocation(Math.Max(0, Math.Min(editor.Text.Length, offset)));
        var r = editor.TextArea.TextView.GetVisualPosition(new TextViewPosition(loc), VisualYPosition.LineTop);
        return new Rect(r.X, r.Y, 1, editor.FontSize * 1.3);
    }

    public void SetEditable(bool editable) => editor.IsReadOnly = !editable;

    public void ApplyStyle(LeafStyle style) { }

    public void Highlight(List<(int From, int To, bool Current)>? ranges)
    {
        colorizer.Marks = ranges;
        editor.TextArea.TextView.Redraw();
    }

    private void OnChanged(object? sender, EventArgs e)
    {
        if (suppress) return;
        host.LeafChanged(this);
        ScheduleTokens(250);
    }

    private void OnCaret(object? sender, EventArgs e)
    {
        host.LeafSelectionChanged(this);
        // AvalonEdit 只在自己的视图里滚到光标；代码块不自己滚动，要让外层页面滚到光标处（在页面底部继续写代码时光标不跑出可见区）
        if (editor.TextArea.IsKeyboardFocusWithin)
        {
            try
            {
                var r = editor.TextArea.Caret.CalculateCaretRectangle();
                var p = editor.TextArea.TextView.TranslatePoint(new System.Windows.Point(r.X, r.Y - editor.TextArea.TextView.VerticalOffset), editor);
                editor.BringIntoView(new System.Windows.Rect(p.X, p.Y, Math.Max(1, r.Width), r.Height + 8));
            }
            catch { }
        }
    }

    private void OnFocus(object sender, KeyboardFocusChangedEventArgs e) => host.LeafFocused(this);

    private void OnKey(object sender, KeyEventArgs e)
    {
        // 代码块里回车是换行（AvalonEdit 自己处理）；Ctrl+回车、Esc、上下方向键到头、Ctrl 组合交给编辑器
        if (e.Key == Key.Enter && Keyboard.Modifiers == ModifierKeys.None) return;
        if (e.Key == Key.Tab) return;
        host.LeafKey(this, e);
    }

    private void OnPaste(object sender, DataObjectPastingEventArgs e)
    {
        // 代码块里粘贴就是纯文本（不经过 edit.apply 的富文本粘贴）
        if (e.DataObject.GetDataPresent(DataFormats.UnicodeText)) return;
        e.CancelCommand();
    }

    // ================= 着色 =================

    private void ScheduleTokens(int ms)
    {
        tokenTimer?.Cancel();
        tokenTimer = DispatcherTimerLite.After(ms, () => Ui.Run(LoadTokens));
    }

    private async Task LoadTokens()
    {
        tokenCts?.Cancel();
        var cts = tokenCts = new CancellationTokenSource();
        var text = editor.Text;
        if (text.Length == 0 || text.Length > 200_000)
        {
            colorizer.Tokens = null;
            editor.TextArea.TextView.Redraw();
            return;
        }
        try
        {
            var r = await Core.Obj("code.tokens", Json.O("lang", language, "text", text), cts.Token);
            if (cts.IsCancellationRequested || text != editor.Text) return;
            colorizer.Tokens = r.ArrOrEmpty("tokens").OfType<JArr>().Select(t => (Json.AsNumber(t.Count > 0 ? t[0] : 0), Json.AsNumber(t.Count > 1 ? t[1] : 0), Json.AsString(t.Count > 2 ? t[2] : ""))).Select(t => ((int)t.Item1, (int)t.Item2, t.Item3)).ToList();
            editor.TextArea.TextView.Redraw();
        }
        catch (OperationCanceledException) { }
        catch (CoreError e) when (e.Code is "not_implemented" or "canceled") { }
        catch (Exception e) { Log.Info("代码着色失败：" + e.Message); }
    }

    public void Release()
    {
        tokenTimer?.Cancel();
        tokenCts?.Cancel();
        editor.TextChanged -= OnChanged;
        editor.TextArea.Caret.PositionChanged -= OnCaret;
        editor.TextArea.GotKeyboardFocus -= OnFocus;
        editor.PreviewKeyDown -= OnKey;
        DataObject.RemovePastingHandler(editor.TextArea, OnPaste);
        Theme.Changed.Unwatch(editor);
        editor.TextArea.TextView.LineTransformers.Remove(colorizer);
        counted.Dispose();
    }

    private sealed class TokenColorizer : DocumentColorizingTransformer
    {
        public List<(int Start, int Length, string Kind)>? Tokens;
        public List<(int From, int To, bool Current)>? Marks;

        protected override void ColorizeLine(DocumentLine line)
        {
            var ls = line.Offset;
            var le = line.EndOffset;
            if (Tokens != null)
                foreach (var (start, length, kind) in Tokens)
                {
                    var s = Math.Max(ls, start);
                    var e = Math.Min(le, start + length);
                    if (e <= s) continue;
                    var brush = Theme.BrushOf(Theme.Syntax(kind));
                    ChangeLinePart(s, e, el => el.TextRunProperties.SetForegroundBrush(brush));
                }
            if (Marks != null)
                foreach (var (from, to, current) in Marks)
                {
                    var s = Math.Max(ls, from);
                    var e = Math.Min(le, to);
                    if (e <= s) continue;
                    var bg = Theme.BrushOf(Colors2.WithAlpha(current ? Theme.Warning : Theme.Accent, current ? 0.55 : 0.25));
                    ChangeLinePart(s, e, el => el.BackgroundBrush = bg);
                }
        }
    }
}

/// <summary>可取消的一次性延时（DispatcherTimer 的薄包装，取消时停掉，§14.8 定时器必须能停）</summary>
internal sealed class DispatcherTimerLite
{
    private System.Windows.Threading.DispatcherTimer? timer;

    public static DispatcherTimerLite After(int ms, Action a)
    {
        var t = new DispatcherTimerLite();
        if (ms <= 0)
        {
            Ui.Post(() => { if (t.timer == null && !t.canceled) a(); });
            return t;
        }
        t.timer = Ui.After(ms, () =>
        {
            t.timer = null;
            if (!t.canceled) a();
        });
        return t;
    }

    private bool canceled;

    public void Cancel()
    {
        canceled = true;
        timer?.Stop();
        timer = null;
    }
}
