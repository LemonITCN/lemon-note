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
/// 对话框：独立的模态窗口（属主为主窗口、不进任务栏），自绘标题栏与主题一致；标题、内容区、底部按钮区。
/// 内容在构造时就建好（Root），自测可以不显示窗口直接把 Root 离屏渲染。
/// </summary>
internal class Dialog : Window
{
    public static Window? DefaultOwner;
    /// <summary>自测时为 true：任何对话框都不显示（Confirm 返回 false）</summary>
    public static bool Suppress;

    public readonly Grid Root = new();
    public readonly Border Body = new();
    public readonly Flex Footer = new() { Horizontal = true, Spacing = 8 };
    public readonly TextBlock ErrorText;
    private readonly TextBlock titleText;
    private readonly Border footerHost;

    public Dialog(string title, double width, double? height = null, bool resizable = false)
    {
        Title = title;
        Width = width;
        if (height is { } h) Height = h;
        else SizeToContent = SizeToContent.Height;
        MinWidth = Math.Min(width, 320);
        MinHeight = 140;
        ShowInTaskbar = false;
        ResizeMode = resizable ? ResizeMode.CanResize : ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        UseLayoutRounding = true;
        SetResourceReference(BackgroundProperty, TK.Bg);
        SetResourceReference(ForegroundProperty, TK.Text);
        SetResourceReference(FontFamilyProperty, TK.UiFont);
        FontSize = 12;
        TextOptions.SetTextFormattingMode(this, TextFormattingMode.Display);
        if (DefaultOwner is { IsLoaded: true } o && o != this) Owner = o;
        if (AppIcon.Image is { } icon) Icon = icon;
        WindowChrome.SetWindowChrome(this, new WindowChrome
        {
            CaptionHeight = 38,
            ResizeBorderThickness = resizable ? new Thickness(6) : new Thickness(0),
            GlassFrameThickness = new Thickness(0, 0, 0, 1),
            CornerRadius = new CornerRadius(0),
            UseAeroCaptionButtons = false,
        });

        titleText = K.Text(title, 12.5, TK.Text, FontWeights.SemiBold);
        var close = K.IconButton("close", L.T("common.close"), () => Cancel(), 14, 30);
        var bar = K.Row(8, K.Grow(titleText), close);
        bar.Height = 38;
        bar.Margin = new Thickness(16, 0, 6, 0);

        Body.Padding = new Thickness(18, 4, 18, 16);
        ErrorText = K.Error("");
        ErrorText.Visibility = Visibility.Collapsed;
        // 底部错误与按钮同一行：按钮一般不超过 200 宽，错误文字占其余部分（太窄会挤成很多行）
        ErrorText.MaxWidth = Math.Max(200, width - 200);
        footerHost = K.Box(K.Row(8, K.Grow(ErrorText), Footer), TK.BgAlt, 0, TK.Border, new Thickness(18, 10, 18, 10), new Thickness(0, 1, 0, 0));

        Root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        Root.RowDefinitions.Add(new RowDefinition { Height = height == null ? GridLength.Auto : new GridLength(1, GridUnitType.Star) });
        Root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        Root.Children.Add(bar);
        Grid.SetRow(Body, 1);
        Root.Children.Add(Body);
        Grid.SetRow(footerHost, 2);
        Root.Children.Add(footerHost);
        Root.SetResourceReference(Grid.BackgroundProperty, TK.Bg);
        Root.LayoutTransform = new ScaleTransform(Theme.Zoom, Theme.Zoom);
        Content = new Border { Child = Root, BorderThickness = new Thickness(1), SnapsToDevicePixels = true };
        ((Border)Content).SetResourceReference(Border.BorderBrushProperty, TK.BorderStrong);
        PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Escape && !e.Handled)
            {
                e.Handled = true;
                Cancel();
            }
        };
        SourceInitialized += (_, _) => Theme.ApplyWindowFrame(this);
    }

    public string Heading
    {
        get => titleText.Text;
        set { titleText.Text = value; Title = value; }
    }

    public void SetBody(UIElement content, bool scroll = false)
    {
        Region.Detach(content);
        Body.Child = scroll ? K.Scroll(content) : content;
    }

    public void HideFooter() => footerHost.Visibility = Visibility.Collapsed;

    public Btn AddButton(string text, Action click, BtnKind kind = BtnKind.Secondary, string? icon = null)
    {
        var b = K.Button(text, click, icon, kind);
        Footer.Children.Add(b);
        return b;
    }

    public void ClearError() => ShowError((string?)null);

    public void ShowError(string? message)
    {
        ErrorText.Text = message ?? "";
        ErrorText.Visibility = string.IsNullOrEmpty(message) ? Visibility.Collapsed : Visibility.Visible;
    }

    public void ShowError(Exception e) => ShowError(Errors.Text(e));

    /// <summary>关闭并返回 false（Esc、右上角关闭）</summary>
    public virtual void Cancel()
    {
        if (!CanCancel()) return;
        try { DialogResult = false; }
        catch (InvalidOperationException) { Close(); }
    }

    /// <summary>运行中的操作可以拒绝关闭</summary>
    protected virtual bool CanCancel() => true;

    public void Accept()
    {
        try { DialogResult = true; }
        catch (InvalidOperationException) { Close(); }
    }

    /// <summary>自测：对话框不显示，改交给这里离屏渲染</summary>
    public static Action<Dialog>? Suppressed;

    public bool ShowModal()
    {
        if (Suppress)
        {
            Suppressed?.Invoke(this);
            return false;
        }
        try { return ShowDialog() == true; }
        catch (Exception e)
        {
            Log.Error("对话框出错：" + e);
            return false;
        }
    }
}

/// <summary>应用图标：优先用程序目录里的 Resources\LemonNote.ico，没有时运行时绘制同一个图形</summary>
internal static class AppIcon
{
    private static ImageSource? image;

    public static ImageSource? Image
    {
        get
        {
            if (image != null) return image;
            try
            {
                var ico = IOPath.Combine(AppInfo.BaseDir, "Resources", "LemonNote.ico");
                if (System.IO.File.Exists(ico))
                {
                    image = System.Windows.Media.Imaging.BitmapFrame.Create(new Uri(ico, UriKind.Absolute));
                    return image;
                }
                image = Render(64);
            }
            catch { }
            return image;
        }
    }

    /// <summary>应用图标（墨绿圆角底上一支柠檬黄羽毛）；绘制代码与 Resources\LemonNote.ico 都由 scripts/brand/gen-brand.py 按主图标 scripts/brand/icon.svg 生成</summary>
    public static System.Windows.Media.Imaging.BitmapSource Render(int px)
    {
        var dv = new DrawingVisual();
        using (var dc = dv.RenderOpen())
        {
            var s = px / 64.0;
            dc.PushTransform(new ScaleTransform(s, s));
            // brand:begin（scripts/brand/gen-brand.py 按主图标生成，不要手改）
            dc.DrawRoundedRectangle(new SolidColorBrush(Colors2.Parse("#233024")), null, new Rect(0, 0, 64, 64), 14.38, 14.38);
            dc.DrawGeometry(new SolidColorBrush(Colors2.Parse("#FFE73C")), new Pen(new SolidColorBrush(Colors2.Parse("#FFE73C")), 1.505) { StartLineCap = PenLineCap.Flat, EndLineCap = PenLineCap.Flat, LineJoin = PenLineJoin.Round }, Geometry.Parse("M49.44 16.16 L49.55 17.99 L49.46 20.43 L49.25 22.06 L48.80 24.13 L42.66 23.41 Z"));
            dc.DrawGeometry(new SolidColorBrush(Colors2.Parse("#FFE73C")), new Pen(new SolidColorBrush(Colors2.Parse("#FFE73C")), 1.505) { StartLineCap = PenLineCap.Flat, EndLineCap = PenLineCap.Flat, LineJoin = PenLineJoin.Round }, Geometry.Parse("M47.59 27.66 L46.81 29.33 L45.94 30.89 L44.95 32.42 L44.12 33.54 L34.19 32.47 L39.56 26.73 Z"));
            dc.DrawGeometry(new SolidColorBrush(Colors2.Parse("#5AD94C")), new Pen(new SolidColorBrush(Colors2.Parse("#5AD94C")), 1.505) { StartLineCap = PenLineCap.Flat, EndLineCap = PenLineCap.Flat, LineJoin = PenLineJoin.Round }, Geometry.Parse("M41.11 36.89 L39.02 38.74 L37.37 39.99 L34.68 41.73 L32.74 42.79 L30.22 43.63 L27.80 44.17 L25.25 44.45 L23.00 44.44 L31.07 35.82 Z"));
            dc.DrawGeometry(new SolidColorBrush(Colors2.Parse("#FFE73C")), new Pen(new SolidColorBrush(Colors2.Parse("#FFE73C")), 1.505) { StartLineCap = PenLineCap.Flat, EndLineCap = PenLineCap.Flat, LineJoin = PenLineJoin.Round }, Geometry.Parse("M34.14 17.52 L35.69 16.59 L37.33 15.75 L38.95 15.04 L40.57 14.45 L42.17 13.98 L43.76 13.63 L45.34 13.39 L47.16 13.24 L35.72 25.48 Z"));
            dc.DrawGeometry(new SolidColorBrush(Colors2.Parse("#FFE73C")), new Pen(new SolidColorBrush(Colors2.Parse("#FFE73C")), 1.505) { StartLineCap = PenLineCap.Flat, EndLineCap = PenLineCap.Flat, LineJoin = PenLineJoin.Round }, Geometry.Parse("M20.29 41.99 L20.15 40.65 L20.13 39.16 L20.25 37.61 L20.50 36.02 L20.88 34.40 L21.39 32.76 L22.02 31.12 L22.52 30.04 L23.36 28.42 L24.33 26.84 L25.42 25.31 L26.22 24.32 L28.05 22.36 L29.68 20.86 L30.88 19.86 L32.65 28.77 Z"));
            dc.DrawGeometry(null, new Pen(new SolidColorBrush(Colors2.Parse("#5AD94C")), 3.333) { StartLineCap = PenLineCap.Round, EndLineCap = PenLineCap.Round, LineJoin = PenLineJoin.Miter }, Geometry.Parse("M18.52 46.04 L15.01 48.82"));
            // brand:end
            dc.Pop();
        }
        var bmp = new System.Windows.Media.Imaging.RenderTargetBitmap(px, px, 96, 96, PixelFormats.Pbgra32);
        bmp.Render(dv);
        bmp.Freeze();
        return bmp;
    }

    /// <summary>托盘图标（System.Drawing.Icon）</summary>
    public static System.Drawing.Icon TrayIcon()
    {
        try
        {
            var ico = IOPath.Combine(AppInfo.BaseDir, "Resources", "LemonNote.ico");
            if (System.IO.File.Exists(ico)) return new System.Drawing.Icon(ico, 16, 16);
            var src = Render(32);
            var enc = new System.Windows.Media.Imaging.PngBitmapEncoder();
            enc.Frames.Add(System.Windows.Media.Imaging.BitmapFrame.Create(src));
            using var ms = new System.IO.MemoryStream();
            enc.Save(ms);
            ms.Position = 0;
            using var bmp = new System.Drawing.Bitmap(ms);
            var h = bmp.GetHicon();
            var icon = (System.Drawing.Icon)System.Drawing.Icon.FromHandle(h).Clone();
            DestroyIcon(h);
            return icon;
        }
        catch { return System.Drawing.SystemIcons.Application; }
    }

    [DllImport("user32.dll")]
    private static extern bool DestroyIcon(IntPtr handle);
}

/// <summary>错误文本：核心错误码有对应文案时用文案（errors.&lt;code&gt;），否则用服务端给的说明</summary>
internal static class Errors
{
    public static string Text(Exception e)
    {
        if (e is AggregateException ae && ae.InnerException != null) e = ae.InnerException;
        if (e is CoreError ce)
        {
            var key = "errors." + ce.Code;
            if (!L.IsZh && L.Has(key)) return L.T(key);
            if (!string.IsNullOrEmpty(ce.Message) && ce.Message != ce.Code) return ce.Message;
            return L.Has(key) ? L.T(key) : ce.Code;
        }
        if (e is TimeoutException) return L.T("desktop.error.timeout");
        return e.Message;
    }

    public static string Code(Exception e) => (e as CoreError)?.Code ?? (e.InnerException as CoreError)?.Code ?? "";
}

/// <summary>常用对话框</summary>
internal static class Dialogs
{
    public static bool Confirm(string title, string message, string? ok = null, bool danger = false, string? cancel = null)
    {
        if (Dialog.Suppress) return false;
        var d = new Dialog(title, 440);
        var result = false;
        d.SetBody(K.Text(message, 12.5, TK.Text2, wrap: true));
        d.AddButton(cancel ?? L.T("common.cancel"), d.Cancel);
        d.AddButton(ok ?? L.T("common.ok"), () => { result = true; d.Accept(); }, danger ? BtnKind.Danger : BtnKind.Primary);
        d.ShowModal();
        return result;
    }

    /// <summary>
    /// 危险操作：输入对象名确认（drop / truncate / flush 等，drivers.md §3）。prompt 是输入框上方的提示，
    /// 不给时是「输入表名…」（键、集合、索引、库等用 explorer.actTypeName）
    /// </summary>
    public static bool TypeToConfirm(string title, string message, string name, string ok, string? prompt = null)
    {
        if (Dialog.Suppress) return false;
        var d = new Dialog(title, 460);
        var field = new Field("", name, mono: true);
        var result = false;
        Btn? go = null;
        void Update() { if (go != null) go.IsEnabled = field.Text == name; }
        field.Changed += _ => Update();
        field.Submitted += () => { if (field.Text == name) { result = true; d.Accept(); } };
        d.SetBody(K.Col(10, K.Text(message, 12.5, TK.Text2, wrap: true), K.Text(prompt ?? L.T("win.typeToConfirm", "name", name), 13, TK.Text), field));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        go = d.AddButton(ok, () => { result = true; d.Accept(); }, BtnKind.Danger);
        Update();
        d.Loaded += (_, _) => field.FocusInput();
        d.ShowModal();
        return result;
    }

    public static string? Prompt(string title, string label, string initial = "", string? ok = null, string placeholder = "")
    {
        if (Dialog.Suppress) return null;
        var d = new Dialog(title, 420);
        var field = new Field(initial, placeholder);
        string? result = null;
        void Ok()
        {
            if (field.Text.Trim().Length == 0) return;
            result = field.Text.Trim();
            d.Accept();
        }
        field.Submitted += Ok;
        d.SetBody(K.Col(8, label.Length > 0 ? K.Text(label, 12, TK.Text2) : null, field));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(ok ?? L.T("common.ok"), Ok, BtnKind.Primary);
        d.Loaded += (_, _) => field.FocusInput();
        d.ShowModal();
        return result;
    }

    public static void Error(string title, string message)
    {
        if (Dialog.Suppress) return;
        var d = new Dialog(title, 520);
        var text = K.Selectable(message, 12, TK.Text2, mono: message.Contains('\n'));
        text.MaxHeight = 360;
        d.SetBody(text);
        d.AddButton(L.T("common.copy"), () => Clipboard2.SetText(message));
        d.AddButton(L.T("common.ok"), d.Accept, BtnKind.Primary);
        d.ShowModal();
    }

}

/// <summary>剪贴板（失败时重试几次：别的程序可能正占着剪贴板）</summary>
internal static class Clipboard2
{
    public static bool SetText(string text)
    {
        for (var i = 0; i < 5; i++)
        {
            try
            {
                Clipboard.SetDataObject(new DataObject(DataFormats.UnicodeText, text), true);
                return true;
            }
            catch (COMException) { Thread.Sleep(30); }
            catch (Exception e)
            {
                Log.Error("写剪贴板失败：" + e.Message);
                return false;
            }
        }
        return false;
    }

    public static string? GetText()
    {
        for (var i = 0; i < 5; i++)
        {
            try { return Clipboard.ContainsText() ? Clipboard.GetText() : null; }
            catch (COMException) { Thread.Sleep(30); }
            catch { return null; }
        }
        return null;
    }
}

/// <summary>窗口底部居中的轻提示（§14.6：3 秒消失；错误多留一会儿）</summary>
internal static class Toast
{
    public static Panel? Host;

    public static void Success(string text) => Show(text, "success");
    public static void Info(string text) => Show(text, "info");
    public static void Error(string text) => Show(text, "error");
    public static void Error(Exception e) => Show(Errors.Text(e), "error");

    public static void Show(string text, string kind)
    {
        if (kind == "error") Log.Error("提示：" + text);
        if (Host == null)
        {
            if (kind != "error") Log.Info("提示：" + text);
            return;
        }
        var color = kind switch { "error" => TK.Danger, "success" => TK.Success, _ => TK.Accent };
        var icon = kind switch { "error" => "error", "success" => "success", _ => "info" };
        Border? card = null;
        var close = K.IconButton("close", L.T("common.close"), () => Remove(card!), 12, 22);
        var msg = K.Text(text, 12, TK.Text, wrap: true);
        msg.MaxWidth = 380;
        card = K.Box(K.Row(8, K.Top(K.Margin(K.Icon(icon, 15, color), 0, 1, 0, 0)), K.Grow(msg), K.Top(close)), TK.Elevated, 7, TK.Border, new Thickness(12, 9, 6, 9));
        card.Margin = new Thickness(0, 6, 0, 0);
        card.Effect = new System.Windows.Media.Effects.DropShadowEffect { BlurRadius = 14, ShadowDepth = 3, Direction = 270, Opacity = 0.2, Color = Colors.Black };
        card.HorizontalAlignment = HorizontalAlignment.Center;
        Host.Children.Add(card);
        while (Host.Children.Count > 4) Host.Children.RemoveAt(0);
        Ui.After(kind == "error" ? 6000 : 3000, () => Remove(card));
    }

    private static void Remove(Border card)
    {
        if (Host != null && Host.Children.Contains(card)) Host.Children.Remove(card);
    }
}
