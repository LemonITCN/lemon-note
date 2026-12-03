using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using Microsoft.Win32;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 编辑器自己的原子块：分隔线、图片、文件、音视频、网页书签、嵌入网页（不嵌 WebView，显示卡片 + 在浏览器中打开）、
/// 子页面、页面链接、内嵌数据库、目录、面包屑、同步块引用。公式与各种图在 Visual 模块（VisualBlocks）。
/// </summary>
internal static class AtomViews
{
    public static IAtomBlockView? Create(string type, JObj node, BlockContext ctx) => type switch
    {
        "horizontalRule" => new SimpleAtom(ctx, node, (_, _) =>
        {
            var line = new Border { Height = 1, Margin = new Thickness(0, 8, 0, 8) };
            line.SetResourceReference(Border.BackgroundProperty, TK.BorderStrong);
            return line;
        }),
        "image" => new ImageAtom(ctx, node),
        "fileBlock" => new FileAtom(ctx, node),
        "video" or "audio" => new MediaAtom(ctx, node),
        "bookmark" or "embed" => new LinkCardAtom(ctx, node),
        "childPage" or "linkToPage" => new PageRefAtom(ctx, node),
        "childDatabase" => new DatabaseAtom(ctx, node),
        "tableOfContents" => new TocAtom(ctx, node),
        "breadcrumb" => new SimpleAtom(ctx, node, (c, _) => Breadcrumb(c)),
        "syncedBlock" => new SimpleAtom(ctx, node, (c, n) => K.Box(K.Row(8, K.Icon("refresh", 15, TK.Warning), K.Muted(L.T("win.editor.syncedRef"), 13.5)), null, 4, TK.Warning, new Thickness(10, 8, 10, 8))),
        _ => null,
    };

    private static FrameworkElement Breadcrumb(BlockContext c)
    {
        var store = Workspaces.Store(c.Ws);
        var row = new WrapPanel();
        var path = store.PathTo(c.PageId);
        for (var i = 0; i < path.Count; i++)
        {
            var p = path[i];
            var b = new Btn { Child = K.Row(4, PageIcon.Make(p.Icon, p.Kind, 15), K.Text(p.DisplayTitle, 13.5, TK.Text2)), Padding = new Thickness(4, 2, 4, 2), CornerRadius = new CornerRadius(4) };
            var id = p.Id;
            b.Click += () => MainWindow.Instance?.Workbench.OpenPage(c.Ws, id);
            row.Children.Add(b);
            if (i < path.Count - 1) row.Children.Add(K.Margin(K.Text("/", 13.5, TK.Text3), 2, 2, 2, 0));
        }
        return row;
    }

    /// <summary>选本机文件并上传为附件（§4.2 api.upload），返回 {id, name, size, mime}</summary>
    public static async Task<JObj?> PickAndUpload(BlockContext ctx, string filter)
    {
        var dlg = new OpenFileDialog { Filter = filter, CheckFileExists = true };
        if (dlg.ShowDialog(Window.GetWindow(MainWindow.Instance)) != true) return null;
        return await Upload(ctx.Ws, ctx.PageId, dlg.FileName);
    }

    public static async Task<JObj?> Upload(string ws, string pageId, string path)
    {
        try
        {
            var r = await Core.Obj("api.upload", Json.O("ws", ws, "local_path", path, "page_id", pageId, "name", IOPath.GetFileName(path)));
            return r.Obj("file") ?? r;
        }
        catch (Exception e)
        {
            Toast.Error(L.T("editor.uploadFailed") + "：" + Errors.Text(e));
            return null;
        }
    }

    public static string FileId(string src) =>
        src.StartsWith("lemon://file/", StringComparison.Ordinal) ? src.Substring("lemon://file/".Length) :
        src.StartsWith("file:", StringComparison.Ordinal) ? src.Substring(5) : "";
}

/// <summary>原子块视图的公共部分：计数、上下文、按节点重建</summary>
internal abstract class AtomBase : Border, IAtomBlockView
{
    protected readonly BlockContext Ctx;
    protected JObj Node;
    private readonly CountedResource counted = new("block_view");

    protected AtomBase(BlockContext ctx, JObj node)
    {
        Ctx = ctx;
        Node = node;
    }

    public FrameworkElement Element => this;
    protected JObj Attrs => Node.Obj("attrs") ?? new JObj();

    public virtual void Update(JObj node)
    {
        Node = node;
        Build();
    }

    public virtual void SetEditable(bool editable)
    {
        Ctx.Editable = editable;
        Build();
    }

    protected abstract void Build();

    protected void SetAttrs(params object?[] kv)
    {
        var n = Node.Clone();
        var a = n.Obj("attrs") ?? new JObj();
        for (var i = 0; i + 1 < kv.Length; i += 2) a[(string)kv[i]!] = kv[i + 1];
        n["attrs"] = a;
        Node = n;
        Ctx.Commit(n);
    }

    public virtual void Dispose() => counted.Dispose();
}

internal sealed class SimpleAtom : AtomBase
{
    private readonly Func<BlockContext, JObj, FrameworkElement> make;

    public SimpleAtom(BlockContext ctx, JObj node, Func<BlockContext, JObj, FrameworkElement> make) : base(ctx, node)
    {
        this.make = make;
        Build();
    }

    protected override void Build() => Child = make(Ctx, Node);
}

/// <summary>图片：按显示宽度解码（§14.8），拖右下角改宽度，对齐，替换 / 上传，双击打开预览</summary>
internal sealed class ImageAtom : AtomBase
{
    private Image? img;

    public ImageAtom(BlockContext ctx, JObj node) : base(ctx, node) => Build();

    protected override void Build()
    {
        var src = Attrs.Str("src");
        if (src.Length == 0)
        {
            Child = Placeholder("image", L.T("win.editor.addImage"), () => Ui.Run(async () =>
            {
                var f = await AtomViews.PickAndUpload(Ctx, L.T("win.file.images") + "|*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp;*.svg|*.*|*.*");
                if (f != null) SetAttrs("src", "lemon://file/" + f.Str("id"), "alt", f.Str("name"));
            }));
            return;
        }
        var width = Attrs.Num("width");
        var shown = width > 0 ? Math.Min(width, Ctx.Width) : Ctx.Width;
        img = new Image { Stretch = Stretch.Uniform, StretchDirection = StretchDirection.DownOnly, MaxWidth = shown, HorizontalAlignment = HorizontalAlignment.Left };
        var dpi = 2.0;
        try { dpi = Math.Max(1, VisualTreeHelper.GetDpi(MainWindow.Instance!).PixelsPerDip); }
        catch { }
        ImageLoader.Load(img, Ctx.Ws, src, (int)Math.Ceiling(shown * dpi), Ctx.BitmapOwner);
        var grip = new Border { Width = 10, Height = 36, CornerRadius = new CornerRadius(4), Cursor = Cursors.SizeWE, HorizontalAlignment = HorizontalAlignment.Right, VerticalAlignment = VerticalAlignment.Center, Margin = new Thickness(0, 0, -5, 0), Visibility = Visibility.Hidden, BorderThickness = new Thickness(1) };
        grip.SetResourceReference(Border.BackgroundProperty, TK.Elevated);
        grip.SetResourceReference(Border.BorderBrushProperty, TK.BorderStrong);
        var holder = new Grid { HorizontalAlignment = Attrs.Str("align") switch { "center" => HorizontalAlignment.Center, "right" => HorizontalAlignment.Right, _ => HorizontalAlignment.Left } };
        holder.Children.Add(img);
        if (Ctx.Editable) holder.Children.Add(grip);
        holder.MouseEnter += (_, _) => grip.Visibility = Visibility.Visible;
        holder.MouseLeave += (_, _) => grip.Visibility = Visibility.Hidden;
        double startX = 0, startW = 0;
        grip.MouseLeftButtonDown += (_, e) =>
        {
            startX = e.GetPosition(this).X;
            startW = img.ActualWidth;
            grip.CaptureMouse();
            e.Handled = true;
        };
        grip.MouseMove += (_, e) =>
        {
            if (!grip.IsMouseCaptured) return;
            img.MaxWidth = Math.Max(80, Math.Min(Ctx.Width, startW + (e.GetPosition(this).X - startX) * (holder.HorizontalAlignment == HorizontalAlignment.Center ? 2 : 1)));
        };
        grip.MouseLeftButtonUp += (_, e) =>
        {
            if (!grip.IsMouseCaptured) return;
            grip.ReleaseMouseCapture();
            SetAttrs("width", Math.Round(img.MaxWidth));
        };
        holder.MouseLeftButtonDown += (_, e) =>
        {
            if (e.ClickCount == 2) MainWindow.Instance?.Workbench.OpenFile(src.StartsWith("lemon://file/", StringComparison.Ordinal) ? "file:" + AtomViews.FileId(src) : src, Attrs.Str("alt", L.T("editor.image")));
        };
        holder.ContextMenu = K.Menu(new MenuSpec?[]
        {
            new(L.T("common.open"), () => MainWindow.Instance?.Workbench.OpenFile("file:" + AtomViews.FileId(src), Attrs.Str("alt", L.T("editor.image"))), "eye"),
            Ctx.Editable ? new(L.T("editor.alignLeft"), () => SetAttrs("align", "left"), "align-left") : null,
            Ctx.Editable ? new(L.T("editor.alignCenter"), () => SetAttrs("align", "center"), "align-center") : null,
            Ctx.Editable ? new(L.T("editor.alignRight"), () => SetAttrs("align", "right"), "align-right") : null,
            Ctx.Editable ? new(L.T("win.editor.replaceImage"), () => Ui.Run(async () =>
            {
                var f = await AtomViews.PickAndUpload(Ctx, L.T("win.file.images") + "|*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp;*.svg|*.*|*.*");
                if (f != null) SetAttrs("src", "lemon://file/" + f.Str("id"), "alt", f.Str("name"));
            }), "upload") : null,
            new(L.T("win.file.saveAs"), () => Ui.Run(() => FileSave.SaveAs(Ctx.Ws, AtomViews.FileId(src), Attrs.Str("alt", "image"))), "download"),
        });
        var caption = Attrs.Str("title");
        Child = K.Col(4, holder, caption.Length > 0 ? K.Text(caption, 13, TK.Text2, wrap: true) : null);
    }

    public static Border Placeholder(string icon, string text, Action click)
    {
        var b = new Btn { Child = K.Row(10, K.Icon(icon, 18, TK.Text3), K.Text(text, 14, TK.Text2)), Padding = new Thickness(14, 12, 14, 12), CornerRadius = new CornerRadius(4), NormalKey = TK.BgSoft };
        b.UpdateLook();
        b.Click += click;
        return b;
    }

    public override void Dispose()
    {
        if (img != null) img.Source = null;
        base.Dispose();
    }
}

/// <summary>附件：图标、名字、大小；点击预览，右键用默认程序打开 / 另存为</summary>
internal sealed class FileAtom : AtomBase
{
    public FileAtom(BlockContext ctx, JObj node) : base(ctx, node) => Build();

    protected override void Build()
    {
        var src = Attrs.Str("src");
        if (src.Length == 0)
        {
            Child = ImageAtom.Placeholder("paperclip", L.T("win.editor.addFile"), () => Ui.Run(async () =>
            {
                var f = await AtomViews.PickAndUpload(Ctx, "*.*|*.*");
                if (f != null) SetAttrs("src", "lemon://file/" + f.Str("id"), "name", f.Str("name"), "size", f.Num("size"), "mime", f.Str("mime"));
            }));
            return;
        }
        var name = Attrs.Str("name", L.T("editor.file"));
        var id = AtomViews.FileId(src);
        var b = new Btn { Child = K.Row(8, K.Icon(FileIcons.For(name), 18, TK.Text2), K.Text(name, 14.5, TK.Text), K.Faint(Attrs.Num("size") > 0 ? Fmt.Bytes(Attrs.Num("size")) : "")), Padding = new Thickness(8, 6, 8, 6), CornerRadius = new CornerRadius(4), HorizontalAlignment = HorizontalAlignment.Left };
        b.Click += () => MainWindow.Instance?.Workbench.OpenFile("file:" + id, name);
        b.ContextMenu = K.Menu(new MenuSpec?[]
        {
            new(L.T("common.open"), () => MainWindow.Instance?.Workbench.OpenFile("file:" + id, name), "eye"),
            new(L.T("win.file.openDefault"), () => Ui.Run(() => FileActions.OpenExternal(Ctx.Ws, id, "file:" + id)), "external-link"),
            new(L.T("win.file.saveAs"), () => Ui.Run(() => FileSave.SaveAs(Ctx.Ws, id, name)), "download"),
        });
        // 从页面拖附件出去 = 导出文件（§14.6）
        b.MouseMove += (_, e) =>
        {
            if (e.LeftButton != MouseButtonState.Pressed) return;
            Ui.Run(async () =>
            {
                var p = await ImageLoader.LocalPath(Ctx.Ws, "file:" + id);
                if (p == null) return;
                DragDrop.DoDragDrop(b, new DataObject(DataFormats.FileDrop, new[] { p }), DragDropEffects.Copy);
            });
        };
        Child = b;
    }
}

/// <summary>音视频：系统 MediaElement，按需加载，释放时关闭（§14.8）</summary>
internal sealed class MediaAtom : AtomBase
{
    private MediaElement? media;

    public MediaAtom(BlockContext ctx, JObj node) : base(ctx, node) => Build();

    protected override void Build()
    {
        Close();
        var src = Attrs.Str("src");
        var video = Node.Str("type") == "video";
        if (src.Length == 0)
        {
            Child = ImageAtom.Placeholder(video ? "video" : "audio", L.T(video ? "editor.video" : "editor.audio"), () => Ui.Run(async () =>
            {
                var f = await AtomViews.PickAndUpload(Ctx, video ? "*.mp4;*.mov;*.wmv;*.avi;*.webm|*.mp4;*.mov;*.wmv;*.avi;*.webm" : "*.mp3;*.wav;*.m4a;*.aac;*.wma;*.flac|*.mp3;*.wav;*.m4a;*.aac;*.wma;*.flac");
                if (f != null) SetAttrs("src", "lemon://file/" + f.Str("id"), "title", f.Str("name"));
            }));
            return;
        }
        var play = K.Button(L.T("win.media.play"), () => { }, "video");
        var host = new Border { MinHeight = video ? 240 : 0 };
        host.SetResourceReference(Border.BackgroundProperty, video ? TK.BgSunken : TK.BgSoft);
        play.Click += () => Ui.Run(async () =>
        {
            var path = await ImageLoader.LocalPath(Ctx.Ws, src);
            if (path == null) return;
            Close();
            media = new MediaElement { LoadedBehavior = MediaState.Manual, UnloadedBehavior = MediaState.Close, Source = new Uri(path), MaxHeight = 480 };
            var pause = K.IconButton("stop", L.T("win.media.pause"), () => media?.Pause(), 15, 26);
            var resume = K.IconButton("chevron-right", L.T("win.media.play"), () => media?.Play(), 15, 26);
            host.Child = K.Col(6, video ? media : null, K.Row(6, resume, pause, K.Faint(Attrs.Str("title"))));
            if (!video) host.Child = K.Col(6, media, K.Row(6, resume, pause, K.Faint(Attrs.Str("title"))));
            media.Play();
        });
        host.Child = K.Row(10, play, K.Faint(Attrs.Str("title")));
        host.Padding = new Thickness(10);
        host.CornerRadius = new CornerRadius(4);
        Child = host;
    }

    private void Close()
    {
        if (media == null) return;
        try
        {
            media.Stop();
            media.Close();
            media.Source = null;
        }
        catch { }
        media = null;
    }

    public override void Dispose()
    {
        Close();
        base.Dispose();
    }
}

/// <summary>网页书签与嵌入：卡片（标题、描述、地址），点击在浏览器中打开（§1 唯一例外）；没有标题时调 /api/unfurl 补全</summary>
internal sealed class LinkCardAtom : AtomBase
{
    private bool unfurling;

    public LinkCardAtom(BlockContext ctx, JObj node) : base(ctx, node) => Build();

    protected override void Build()
    {
        var url = Attrs.Str("url");
        var embed = Node.Str("type") == "embed";
        if (url.Length == 0)
        {
            var field = new Field("", "https://");
            field.Submitted += () =>
            {
                var u = field.Text.Trim();
                if (!u.StartsWith("http", StringComparison.OrdinalIgnoreCase)) u = "https://" + u;
                SetAttrs("url", u);
            };
            Child = Ctx.Editable ? K.Box(K.Row(8, K.Icon(embed ? "globe" : "bookmark", 16, TK.Text3), K.Grow(field)), TK.BgSoft, 4, null, new Thickness(10, 8, 10, 8)) : K.Faint(L.T(embed ? "editor.embed" : "editor.bookmark"));
            return;
        }
        var title = Attrs.Str("title");
        if (title.Length == 0 && !embed && Ctx.Editable && !unfurling)
        {
            unfurling = true;
            Ui.Run(async () =>
            {
                try
                {
                    var r = await Api.Post(Ctx.Ws, "/api/unfurl", Json.O("url", url));
                    if (r.Str("title").Length > 0) SetAttrs("title", r.Str("title"), "description", r.Str("description"), "image", r.Str("image"));
                }
                catch { }
            });
        }
        var col = K.Col(4,
            K.Text(title.Length > 0 ? title : url, 14, TK.Text, FontWeights.Medium),
            Attrs.Str("description").Length > 0 ? K.Text(Attrs.Str("description"), 12.5, TK.Text2, wrap: true) : null,
            K.Row(6, K.Icon(embed ? "globe" : "link", 13, TK.Text3), K.Text(url, 12.5, TK.Text3)),
            embed ? K.Link(L.T("win.editor.openInBrowser"), () => Shell.OpenUrl(url)) : null);
        var b = new Btn { Child = col, Padding = new Thickness(14, 10, 14, 10), CornerRadius = new CornerRadius(4), BorderThickness = new Thickness(1), BorderKey = TK.Border };
        b.UpdateLook();
        b.Click += () => Shell.OpenUrl(url);
        Child = b;
    }
}

/// <summary>子页面与页面链接：图标 + 标题（标题随页面树更新），点击打开（Ctrl 新标签）</summary>
internal sealed class PageRefAtom : AtomBase
{
    private readonly WsStore store;

    public PageRefAtom(BlockContext ctx, JObj node) : base(ctx, node)
    {
        store = Workspaces.Store(ctx.Ws);
        store.TreeChanged.Watch(this, Build);
        Build();
    }

    protected override void Build()
    {
        var id = Attrs.Str("pageId");
        var p = store.Page(id);
        var link = Node.Str("type") == "linkToPage";
        var title = K.Text(p?.DisplayTitle ?? (id.Length == 0 ? L.T("common.untitled") : L.T("share.noAccessOrDeleted")), 15, TK.Text, FontWeights.Medium);
        title.TextDecorations = TextDecorations.Underline;
        var row = K.Row(6, PageIcon.Make(p?.Icon ?? "", p?.Kind ?? "page", 18), link ? K.Icon("arrow-up-right", 13, TK.Text3) : null, title);
        var b = new Btn { Child = row, Padding = new Thickness(2, 3, 6, 3), CornerRadius = new CornerRadius(4), HorizontalAlignment = HorizontalAlignment.Left };
        b.Click += () => MainWindow.Instance?.Workbench.OpenPage(Ctx.Ws, id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
        b.MouseDown += (_, e) =>
        {
            if (e.ChangedButton != MouseButton.Middle) return;
            e.Handled = true;
            MainWindow.Instance?.Workbench.OpenPage(Ctx.Ws, id, true);
        };
        // 按住 Ctrl 悬停：页面预览浮窗（§14.6）
        b.MouseEnter += (_, _) => { if (Keyboard.Modifiers.HasFlag(ModifierKeys.Control)) PagePreview.Show(b, Ctx.Ws, id); };
        Child = b;
    }

    public override void Dispose()
    {
        store.TreeChanged.Unwatch(this);
        base.Dispose();
    }
}

/// <summary>内嵌数据库块：数据库模块的 DatabaseView（inline）</summary>
internal sealed class DatabaseAtom : AtomBase
{
    private DatabaseView? view;
    private string key = "";

    public DatabaseAtom(BlockContext ctx, JObj node) : base(ctx, node) => Build();

    protected override void Build()
    {
        var k = Attrs.Str("pageId") + "/" + Attrs.Str("viewId");
        if (k == key && view != null) return;
        key = k;
        view?.Dispose();
        view = Attrs.Str("pageId").Length > 0 ? new DatabaseView(Ctx.Ws, Attrs.Str("pageId"), Attrs.Str("viewId"), true, Ctx.Page) : null;
        Child = view != null ? view : K.Faint(L.T("editor.database"));
    }

    public override void SetEditable(bool editable) => Ctx.Editable = editable;

    public override void Dispose()
    {
        view?.Dispose();
        view = null;
        base.Dispose();
    }
}

/// <summary>目录：当前页面的标题树，点击滚到对应标题；标题变化时跟着更新</summary>
internal sealed class TocAtom : AtomBase
{
    public TocAtom(BlockContext ctx, JObj node) : base(ctx, node)
    {
        if (ctx.Page?.Editor is { } ed) ed.OutlineChanged.Watch(this, Build);
        Build();
    }

    protected override void Build()
    {
        var col = new StackPanel();
        var items = Ctx.Page?.Editor?.Outline() ?? new List<(string Id, int Level, string Text)>();
        foreach (var (id, level, text) in items)
        {
            var b = new Btn { Child = K.Text(text.Length > 0 ? text : L.T("common.untitled"), 14, TK.Text2), Padding = new Thickness(6 + (level - 1) * 16, 2, 6, 2), CornerRadius = new CornerRadius(4), HorizontalAlignment = HorizontalAlignment.Left };
            var bid = id;
            b.Click += () => Ctx.Page?.RevealBlock(bid);
            col.Children.Add(b);
        }
        if (items.Count == 0) col.Children.Add(K.Faint(L.T("editor.toc")));
        Child = col;
    }

    public override void Dispose()
    {
        Ctx.Page?.Editor?.OutlineChanged.Unwatch(this);
        base.Dispose();
    }
}

/// <summary>附件另存为（§14.4 导出、右键菜单）：api.download 取到本机后复制到用户选的位置</summary>
internal static class FileSave
{
    public static async Task SaveAs(string ws, string fileId, string name)
    {
        if (fileId.Length == 0) return;
        var dlg = new SaveFileDialog { FileName = name, OverwritePrompt = true };
        if (dlg.ShowDialog(MainWindow.Instance) != true) return;
        try
        {
            var r = await Core.Obj("api.download", Json.O("ws", ws, "file_id", fileId, "to", dlg.FileName));
            var p = r.Str("path");
            if (p.Length > 0 && !string.Equals(System.IO.Path.GetFullPath(p), System.IO.Path.GetFullPath(dlg.FileName), StringComparison.OrdinalIgnoreCase))
                await Task.Run(() => System.IO.File.Copy(p, dlg.FileName, true));
            Toast.Success(L.T("common.saved"));
        }
        catch (Exception e) { Toast.Error(e); }
    }
}
