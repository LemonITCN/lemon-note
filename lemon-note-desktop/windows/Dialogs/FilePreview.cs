using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using ICSharpCode.AvalonEdit;
using ICSharpCode.AvalonEdit.Document;
using ICSharpCode.AvalonEdit.Rendering;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 文件预览标签（§6.6、§13.7）：图片（按显示尺寸解码，可缩放）、PDF（系统自带的 Windows.Data.Pdf 按页渲染，只保留可见页附近的位图）、
/// 纯文本与代码（只读 AvalonEdit + code.tokens 着色）、音视频（MediaElement 带播放控制）；其他类型给「用默认程序打开」「在资源管理器中显示」。
/// Target 是本机路径或 file:附件 id（先 api.download 取到本机）。
/// </summary>
internal sealed class FilePreviewTab : Border, ITabView
{
    private readonly TabState tab;
    private readonly CountedResource counted = new("tab");
    private readonly Border body = new();
    private string path = "";
    private IDisposable? content;
    private readonly CancellationTokenSource cts = new();

    private static readonly HashSet<string> ImageExt = new(StringComparer.OrdinalIgnoreCase) { ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".tif", ".tiff", ".ico", ".heic" };
    private static readonly HashSet<string> MediaExt = new(StringComparer.OrdinalIgnoreCase) { ".mp4", ".mov", ".wmv", ".avi", ".webm", ".mkv", ".mp3", ".wav", ".m4a", ".aac", ".wma", ".flac", ".ogg" };
    private static readonly HashSet<string> TextExt = new(StringComparer.OrdinalIgnoreCase)
    {
        ".txt", ".md", ".markdown", ".log", ".csv", ".tsv", ".json", ".xml", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".sql", ".js", ".ts", ".jsx", ".tsx", ".go", ".py", ".rb", ".rs",
        ".java", ".kt", ".swift", ".c", ".h", ".cpp", ".hpp", ".cs", ".css", ".scss", ".html", ".htm", ".vue", ".sh", ".bat", ".ps1", ".lua", ".php", ".r", ".tex", ".dot", ".mmd", ".base", ".canvas",
    };

    public FilePreviewTab(Workbench wb, TabState t)
    {
        tab = t;
        SetResourceReference(BackgroundProperty, TK.Bg);
        var open = K.ToolButton(L.T("win.file.openDefault"), "external-link", () => { if (path.Length > 0) Shell.Open(path); });
        var reveal = K.ToolButton(L.T("win.ws.revealFile"), "folder", () => { if (path.Length > 0) Shell.Reveal(path); });
        var save = K.ToolButton(L.T("win.file.saveAs"), "download", SaveAs);
        var bar = K.Row(8, K.Icon(FileIcons.For(t.Title), 16, TK.Text2), K.Semi(t.Title), K.Spacer(), open, reveal, save);
        bar.Height = 44;
        bar.Margin = new Thickness(14, 0, 10, 0);
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.Children.Add(K.Box(bar, null, 0, TK.Border, null, new Thickness(0, 0, 0, 1)));
        Grid.SetRow(body, 1);
        g.Children.Add(body);
        Child = g;
        body.Child = K.Center(K.Spin(20));
        Ui.Run(Load);
    }

    private void SaveAs()
    {
        if (path.Length == 0) return;
        var to = Pickers.SaveFile(L.T("win.file.saveAs"), tab.Title, "*.*|*.*", Window.GetWindow(this));
        if (to == null) return;
        try
        {
            File.Copy(path, to, true);
            Toast.Success(L.T("common.saved"));
        }
        catch (Exception e) { Toast.Error(e.Message); }
    }

    private async Task Load()
    {
        try { path = await ImageLoader.LocalPath(tab.Ws, tab.Target) ?? ""; }
        catch (Exception e)
        {
            body.Child = K.Center(K.Error(Errors.Text(e)));
            return;
        }
        if (cts.IsCancellationRequested) return;
        if (path.Length == 0 || !File.Exists(path))
        {
            body.Child = K.Center(K.Muted(L.T("win.file.missing")));
            return;
        }
        var ext = IOPath.GetExtension(path);
        try
        {
            if (ImageExt.Contains(ext)) ShowImage();
            else if (ext.Equals(".pdf", StringComparison.OrdinalIgnoreCase)) await ShowPdf();
            else if (MediaExt.Contains(ext)) ShowMedia();
            else if (TextExt.Contains(ext) || new FileInfo(path).Length < 512 * 1024 && LooksText()) await ShowText();
            else Fallback();
        }
        catch (Exception e)
        {
            Log.Error("预览失败：" + e);
            Fallback(Errors.Text(e));
        }
    }

    private bool LooksText()
    {
        try
        {
            var buf = new byte[4096];
            using var fs = File.OpenRead(path);
            var n = fs.Read(buf, 0, buf.Length);
            for (var i = 0; i < n; i++) if (buf[i] == 0) return false;
            return true;
        }
        catch { return false; }
    }

    private void Fallback(string? why = null)
    {
        body.Child = K.Center(K.Col(12, K.Icon(FileIcons.For(path), 40, TK.Text3), K.Muted(why ?? L.T("win.file.noPreview"), 14, true),
            K.Row(8, K.Primary(L.T("win.file.openDefault"), () => Shell.Open(path)), K.Button(L.T("win.ws.revealFile"), () => Shell.Reveal(path)))));
    }

    // ---------- 图片 ----------

    private void ShowImage()
    {
        var img = new Image { Stretch = Stretch.Uniform, StretchDirection = StretchDirection.DownOnly };
        var scale = new ScaleTransform(1, 1);
        img.LayoutTransform = scale;
        var sv = new ScrollViewer { Content = img, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Padding = new Thickness(16) };
        sv.PreviewMouseWheel += (_, e) =>
        {
            if (!Keyboard.Modifiers.HasFlag(ModifierKeys.Control)) return;
            var f = e.Delta > 0 ? 1.15 : 1 / 1.15;
            scale.ScaleX = scale.ScaleY = Math.Max(0.1, Math.Min(8, scale.ScaleX * f));
            img.StretchDirection = StretchDirection.Both;
            e.Handled = true;
        };
        body.Child = sv;
        var dpi = 1.0;
        try { dpi = VisualTreeHelper.GetDpi(this).PixelsPerDip; }
        catch { }
        var w = (int)Math.Ceiling(Math.Max(800, SystemParameters.PrimaryScreenWidth) * dpi);
        ImageLoader.Load(img, tab.Ws, path, w, this);
    }

    // ---------- PDF（Windows.Data.Pdf） ----------

    private async Task ShowPdf()
    {
        var pdf = new PdfPreview(path);
        content = pdf;
        body.Child = pdf;
        await pdf.Open();
    }

    // ---------- 音视频 ----------

    private void ShowMedia()
    {
        var m = new MediaElement { LoadedBehavior = MediaState.Manual, UnloadedBehavior = MediaState.Close, Source = new Uri(path), Stretch = Stretch.Uniform };
        var pos = new Slider { Minimum = 0, Maximum = 1, Width = 360, VerticalAlignment = VerticalAlignment.Center };
        var time = K.Faint("0:00");
        var playing = false;
        Btn? play = null;
        play = K.IconButton("chevron-right", L.T("win.media.play"), () =>
        {
            if (playing) m.Pause();
            else m.Play();
            playing = !playing;
            if (play!.Child is IconView iv) iv.IconName = playing ? "stop" : "chevron-right";
        }, 18, 32);
        var timer = Ui.Every(500, () =>
        {
            if (!m.NaturalDuration.HasTimeSpan) return;
            var total = m.NaturalDuration.TimeSpan.TotalSeconds;
            pos.Maximum = Math.Max(1, total);
            pos.Value = m.Position.TotalSeconds;
            time.Text = m.Position.ToString(@"m\:ss") + " / " + m.NaturalDuration.TimeSpan.ToString(@"m\:ss");
        });
        pos.PreviewMouseLeftButtonUp += (_, _) => m.Position = TimeSpan.FromSeconds(pos.Value);
        var vol = new Slider { Minimum = 0, Maximum = 1, Value = 0.8, Width = 90, VerticalAlignment = VerticalAlignment.Center };
        vol.ValueChanged += (_, _) => m.Volume = vol.Value;
        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.Children.Add(m);
        var controls = K.Row(10, play, pos, time, K.Spacer(), K.Icon("audio", 15, TK.Text3), vol);
        controls.Margin = new Thickness(16, 8, 16, 12);
        Grid.SetRow(controls, 1);
        g.Children.Add(controls);
        body.Child = g;
        content = new Disposer(() =>
        {
            timer.Stop();
            try
            {
                m.Stop();
                m.Close();
                m.Source = null;
            }
            catch { }
        });
    }

    // ---------- 文本与代码 ----------

    private async Task ShowText()
    {
        var text = await Task.Run(() =>
        {
            using var fs = File.OpenRead(path);
            using var r = new StreamReader(fs, true);
            var buf = new char[2 * 1024 * 1024];
            var n = r.ReadBlock(buf, 0, buf.Length);
            return new string(buf, 0, n);
        });
        var ed = new TextEditor { IsReadOnly = true, ShowLineNumbers = true, WordWrap = false, FontSize = 13.5, Padding = new Thickness(8), Document = new TextDocument(text) };
        ed.SetResourceReference(Control.FontFamilyProperty, TK.MonoFont);
        ed.SetResourceReference(Control.ForegroundProperty, TK.Text);
        ed.SetResourceReference(Control.BackgroundProperty, TK.Bg);
        body.Child = ed;
        var lang = IOPath.GetExtension(path).TrimStart('.').ToLowerInvariant() switch { "md" => "markdown", "yml" => "yaml", "ps1" => "powershell", "h" or "hpp" => "cpp", "cs" => "csharp", "mmd" => "mermaid", "base" => "yaml", "canvas" => "json", var x => x };
        if (text.Length > 300_000) return;
        try
        {
            var r = await Core.Obj("code.tokens", Json.O("lang", lang, "text", text), cts.Token);
            var tokens = r.ArrOrEmpty("tokens").OfType<JArr>().Select(t => ((int)Json.AsNumber(t.Count > 0 ? t[0] : 0), (int)Json.AsNumber(t.Count > 1 ? t[1] : 0), Json.AsString(t.Count > 2 ? t[2] : ""))).ToList();
            ed.TextArea.TextView.LineTransformers.Add(new Tokens(tokens));
        }
        catch { }
    }

    private sealed class Tokens : DocumentColorizingTransformer
    {
        private readonly List<(int Start, int Length, string Kind)> list;

        public Tokens(List<(int, int, string)> list) => this.list = list;

        protected override void ColorizeLine(DocumentLine line)
        {
            foreach (var (start, length, kind) in list)
            {
                var s = Math.Max(line.Offset, start);
                var e = Math.Min(line.EndOffset, start + length);
                if (e <= s) continue;
                var brush = Theme.BrushOf(Theme.Syntax(kind));
                ChangeLinePart(s, e, el => el.TextRunProperties.SetForegroundBrush(brush));
            }
        }
    }

    public FrameworkElement Element => this;
    public void Save(TabState state) { }
    public void FocusContent() => body.Focus();

    public void Dispose()
    {
        cts.Cancel();
        content?.Dispose();
        content = null;
        body.Child = null;
        ImageLoader.ReleaseOwner(this);
        counted.Dispose();
    }
}

internal sealed class Disposer : IDisposable
{
    private Action? a;
    public Disposer(Action a) => this.a = a;
    public void Dispose()
    {
        a?.Invoke();
        a = null;
    }
}

/// <summary>
/// PDF 预览：系统自带的 Windows.Data.Pdf（Windows 10 起都有，界面编译期只引用元数据，不带额外 DLL）。
/// 页按显示宽度渲染成位图，只保留可见页上下各一页的位图，滚走的释放（§14.8）。
/// </summary>
internal sealed class PdfPreview : Border, IDisposable
{
    private readonly string path;
    private Windows.Data.Pdf.PdfDocument? doc;
    private readonly StackPanel pages = new() { HorizontalAlignment = HorizontalAlignment.Center };
    private readonly ScrollViewer sv;
    private readonly Dictionary<int, (Image Img, long Bytes)> rendered = new();
    private readonly List<Border> slots = new();
    private double zoom = 1;
    private bool disposed;

    public PdfPreview(string path)
    {
        this.path = path;
        sv = new ScrollViewer { Content = pages, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Padding = new Thickness(16) };
        sv.SetResourceReference(BackgroundProperty, TK.BgSunken);
        sv.ScrollChanged += (_, _) => Ui.Coalesce(this, () => Ui.Run(RenderVisible));
        sv.PreviewMouseWheel += (_, e) =>
        {
            if (!Keyboard.Modifiers.HasFlag(ModifierKeys.Control)) return;
            zoom = Math.Max(0.4, Math.Min(4, zoom * (e.Delta > 0 ? 1.15 : 1 / 1.15)));
            Relayout();
            e.Handled = true;
        };
        Child = sv;
    }

    public async Task Open()
    {
        var file = await Windows.Storage.StorageFile.GetFileFromPathAsync(path);
        doc = await Windows.Data.Pdf.PdfDocument.LoadFromFileAsync(file);
        if (disposed) return;
        for (var i = 0; i < doc.PageCount; i++)
        {
            using var p = doc.GetPage((uint)i);
            var slot = new Border { Width = p.Size.Width, Height = p.Size.Height, Margin = new Thickness(0, 0, 0, 12), Background = Brushes.White };
            slot.Tag = new Size(p.Size.Width, p.Size.Height);
            slots.Add(slot);
            pages.Children.Add(slot);
        }
        Relayout();
    }

    private void Relayout()
    {
        var w = Math.Max(300, (sv.ActualWidth > 0 ? sv.ActualWidth - 48 : 800) * zoom);
        foreach (var s in slots)
        {
            var size = (Size)s.Tag;
            s.Width = Math.Min(w, size.Width * 2 * zoom);
            s.Height = s.Width * size.Height / Math.Max(1, size.Width);
        }
        foreach (var i in rendered.Keys.ToList()) DropPage(i);
        Ui.Run(RenderVisible);
    }

    private async Task RenderVisible()
    {
        if (doc == null || disposed) return;
        var top = sv.VerticalOffset;
        var bottom = top + sv.ViewportHeight;
        double y = 0;
        var want = new HashSet<int>();
        for (var i = 0; i < slots.Count; i++)
        {
            var h = slots[i].Height + 12;
            if (y + h >= top - sv.ViewportHeight && y <= bottom + sv.ViewportHeight) want.Add(i);
            y += h;
        }
        foreach (var i in rendered.Keys.Where(k => !want.Contains(k)).ToList()) DropPage(i);
        var ppd = 1.0;
        try { ppd = VisualTreeHelper.GetDpi(this).PixelsPerDip; }
        catch { }
        foreach (var i in want.OrderBy(i => i))
        {
            if (rendered.ContainsKey(i) || disposed) continue;
            var slot = slots[i];
            using var page = doc.GetPage((uint)i);
            using var stream = new Windows.Storage.Streams.InMemoryRandomAccessStream();
            await page.RenderToStreamAsync(stream, new Windows.Data.Pdf.PdfPageRenderOptions { DestinationWidth = (uint)Math.Max(100, slot.Width * ppd) });
            if (disposed) return;
            var bmp = new BitmapImage();
            using (var net = stream.AsStreamForRead())
            {
                bmp.BeginInit();
                bmp.CacheOption = BitmapCacheOption.OnLoad;
                bmp.StreamSource = net;
                bmp.EndInit();
            }
            bmp.Freeze();
            var img = new Image { Source = bmp, Stretch = Stretch.Uniform };
            slot.Child = img;
            var bytes = (long)bmp.PixelWidth * bmp.PixelHeight * 4;
            rendered[i] = (img, bytes);
            ResourceCounter.Add("bitmap");
            ResourceCounter.Add("bitmap_bytes", bytes);
        }
    }

    private void DropPage(int i)
    {
        if (!rendered.TryGetValue(i, out var r)) return;
        rendered.Remove(i);
        r.Img.Source = null;
        slots[i].Child = null;
        ResourceCounter.Remove("bitmap");
        ResourceCounter.Remove("bitmap_bytes", r.Bytes);
    }

    public void Dispose()
    {
        disposed = true;
        foreach (var i in rendered.Keys.ToList()) DropPage(i);
        doc = null;
    }
}
