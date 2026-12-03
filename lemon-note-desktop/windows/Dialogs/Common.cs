using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Interop;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 弹出层（§14.3：bg-elev、阴影 shadow-pop、圆角 6）：挂在某个元素旁边，点外面自动关闭。
/// 关闭时调用 onClosed（订阅在这里解除），返回的 Popup 可以手动 IsOpen = false。
/// </summary>
internal static class Pop
{
    public static Popup Show(FrameworkElement anchor, UIElement content, PlacementMode placement = PlacementMode.Bottom, double width = 0, Action? onClosed = null, double offsetX = 0, double offsetY = 4)
    {
        var card = new Border
        {
            Child = content, CornerRadius = new CornerRadius(Theme.RadiusM), BorderThickness = new Thickness(1), Margin = new Thickness(0, 0, 14, 14),
            Effect = new System.Windows.Media.Effects.DropShadowEffect { BlurRadius = 18, ShadowDepth = 4, Direction = 270, Opacity = Theme.Dark ? 0.45 : 0.16, Color = Colors.Black },
            SnapsToDevicePixels = true,
        };
        card.SetResourceReference(Border.BackgroundProperty, TK.Elevated);
        card.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        card.SetResourceReference(TextElement2.ForegroundProperty, TK.Text);
        card.SetResourceReference(Control.FontFamilyProperty, TK.UiFont);
        TextOptions.SetTextFormattingMode(card, TextFormattingMode.Ideal);
        if (width > 0) card.Width = width;
        var p = new Popup
        {
            Child = card, PlacementTarget = anchor, Placement = placement, StaysOpen = false, AllowsTransparency = true,
            HorizontalOffset = offsetX, VerticalOffset = offsetY, PopupAnimation = Theme.ReduceMotion ? PopupAnimation.None : PopupAnimation.Fade, Focusable = true,
        };
        card.LayoutTransform = new ScaleTransform(Theme.Zoom, Theme.Zoom);
        p.PreviewKeyDown += (_, e) =>
        {
            if (e.Key != Key.Escape) return;
            e.Handled = true;
            p.IsOpen = false;
        };
        p.Closed += (_, _) =>
        {
            onClosed?.Invoke();
            p.Child = null;
        };
        p.IsOpen = true;
        return p;
    }
}

/// <summary>文件 / 文件夹选择（系统对话框）</summary>
internal static class Pickers
{
    public static string? OpenFile(string title, string filter = "", Window? owner = null)
    {
        var d = new Microsoft.Win32.OpenFileDialog { Title = title, CheckFileExists = true, Multiselect = false };
        if (filter.Length > 0) d.Filter = filter;
        return d.ShowDialog(owner ?? Dialog.DefaultOwner) == true ? d.FileName : null;
    }

    public static string? SaveFile(string title, string fileName, string filter = "", Window? owner = null)
    {
        var d = new Microsoft.Win32.SaveFileDialog { Title = title, FileName = fileName, OverwritePrompt = true };
        if (filter.Length > 0) d.Filter = filter;
        return d.ShowDialog(owner ?? Dialog.DefaultOwner) == true ? d.FileName : null;
    }

    /// <summary>
    /// 选文件夹：Vista 风格的 IFileOpenDialog（FOS_PICKFOLDERS），与资源管理器同一个界面；
    /// COM 不可用（极少见）时退回 WinForms 的 FolderBrowserDialog。
    /// </summary>
    public static string? Folder(string title, string? initial = null, Window? owner = null)
    {
        var hwnd = IntPtr.Zero;
        try
        {
            var w = owner ?? Dialog.DefaultOwner;
            if (w != null) hwnd = new WindowInteropHelper(w).Handle;
        }
        catch { }
        try
        {
            var dlg = (IFileOpenDialog)new FileOpenDialogCom();
            try
            {
                dlg.GetOptions(out var opts);
                dlg.SetOptions(opts | 0x20 /* FOS_PICKFOLDERS */ | 0x40 /* FOS_FORCEFILESYSTEM */ | 0x800 /* FOS_PATHMUSTEXIST */);
                dlg.SetTitle(title);
                if (!string.IsNullOrEmpty(initial) && System.IO.Directory.Exists(initial))
                {
                    var iid = typeof(IShellItem).GUID;
                    if (SHCreateItemFromParsingName(initial!, IntPtr.Zero, ref iid, out var item) == 0 && item != null)
                    {
                        dlg.SetFolder(item);
                        Marshal.ReleaseComObject(item);
                    }
                }
                var hr = dlg.Show(hwnd);
                if (hr != 0) return null;
                dlg.GetResult(out var result);
                try
                {
                    result.GetDisplayName(0x80058000 /* SIGDN_FILESYSPATH */, out var p);
                    var path = Marshal.PtrToStringUni(p);
                    Marshal.FreeCoTaskMem(p);
                    return path;
                }
                finally { Marshal.ReleaseComObject(result); }
            }
            finally { Marshal.ReleaseComObject(dlg); }
        }
        catch (Exception e)
        {
            Log.Info("系统选文件夹对话框不可用，改用旧式对话框：" + e.Message);
            using var fb = new System.Windows.Forms.FolderBrowserDialog { Description = title, ShowNewFolderButton = true };
            if (!string.IsNullOrEmpty(initial)) fb.SelectedPath = initial;
            return fb.ShowDialog() == System.Windows.Forms.DialogResult.OK ? fb.SelectedPath : null;
        }
    }

    [ComImport, Guid("DC1C5A9C-E88A-4dde-A5A1-60F82A20AEF7")]
    private class FileOpenDialogCom { }

    [ComImport, Guid("42f85136-db7e-439c-85f1-e4075d135fc8"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    private interface IFileOpenDialog
    {
        [PreserveSig] int Show(IntPtr parent);
        void SetFileTypes(uint cFileTypes, IntPtr rgFilterSpec);
        void SetFileTypeIndex(uint iFileType);
        void GetFileTypeIndex(out uint piFileType);
        void Advise(IntPtr pfde, out uint pdwCookie);
        void Unadvise(uint dwCookie);
        void SetOptions(uint fos);
        void GetOptions(out uint pfos);
        void SetDefaultFolder(IShellItem psi);
        void SetFolder(IShellItem psi);
        void GetFolder(out IShellItem ppsi);
        void GetCurrentSelection(out IShellItem ppsi);
        void SetFileName([MarshalAs(UnmanagedType.LPWStr)] string pszName);
        void GetFileName([MarshalAs(UnmanagedType.LPWStr)] out string pszName);
        void SetTitle([MarshalAs(UnmanagedType.LPWStr)] string pszTitle);
        void SetOkButtonLabel([MarshalAs(UnmanagedType.LPWStr)] string pszText);
        void SetFileNameLabel([MarshalAs(UnmanagedType.LPWStr)] string pszLabel);
        void GetResult(out IShellItem ppsi);
        void AddPlace(IShellItem psi, int fdap);
        void SetDefaultExtension([MarshalAs(UnmanagedType.LPWStr)] string pszDefaultExtension);
        void Close(int hr);
        void SetClientGuid(ref Guid guid);
        void ClearClientData();
        void SetFilter(IntPtr pFilter);
        void GetResults(out IntPtr ppenum);
        void GetSelectedItems(out IntPtr ppsai);
    }

    [ComImport, Guid("43826D1E-E718-42EE-BC55-A1E261C37BFE"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    private interface IShellItem
    {
        void BindToHandler(IntPtr pbc, ref Guid bhid, ref Guid riid, out IntPtr ppv);
        void GetParent(out IShellItem ppsi);
        void GetDisplayName(uint sigdnName, out IntPtr ppszName);
        void GetAttributes(uint sfgaoMask, out uint psfgaoAttribs);
        void Compare(IShellItem psi, uint hint, out int piOrder);
    }

    [DllImport("shell32.dll", CharSet = CharSet.Unicode, PreserveSig = true)]
    private static extern int SHCreateItemFromParsingName([MarshalAs(UnmanagedType.LPWStr)] string pszPath, IntPtr pbc, ref Guid riid, [MarshalAs(UnmanagedType.Interface)] out IShellItem ppv);
}

/// <summary>二维码（核心 qr.encode / server.totp_setup 给的 {size, bits}，同 Lemi §4.4 的 QR 格式）：四周 4 格白边，按位图画</summary>
internal sealed class QrView : FrameworkElement
{
    private readonly int size;
    private readonly byte[] bits;

    public QrView(JObj qr, double px = 180)
    {
        size = qr.Int("size");
        try { bits = Convert.FromBase64String(qr.Str("bits")); }
        catch { bits = Array.Empty<byte>(); }
        Width = px;
        Height = px;
        SnapsToDevicePixels = true;
        RenderOptions.SetEdgeMode(this, EdgeMode.Aliased);
    }

    protected override void OnRender(DrawingContext dc)
    {
        dc.DrawRectangle(Brushes.White, null, new Rect(0, 0, ActualWidth, ActualHeight));
        if (size <= 0) return;
        var cell = ActualWidth / (size + 8);
        var g = new StreamGeometry();
        using (var ctx = g.Open())
        {
            for (var y = 0; y < size; y++)
                for (var x = 0; x < size; x++)
                {
                    var i = y * size + x;
                    if (i / 8 >= bits.Length || (bits[i / 8] >> (7 - i % 8) & 1) == 0) continue;
                    var r = new Rect((x + 4) * cell, (y + 4) * cell, cell + 0.02, cell + 0.02);
                    ctx.BeginFigure(r.TopLeft, true, true);
                    ctx.LineTo(r.TopRight, false, false);
                    ctx.LineTo(r.BottomRight, false, false);
                    ctx.LineTo(r.BottomLeft, false, false);
                }
        }
        g.Freeze();
        dc.DrawGeometry(Brushes.Black, null, g);
    }
}

/// <summary>对话框里常用的小部件</summary>
internal static class DK
{
    /// <summary>圆形头像（名字首字母）</summary>
    public static Border Avatar(string name, double size = 26, bool accent = false)
    {
        var t = K.Text(name.Length > 0 ? name.Substring(0, 1).ToUpperInvariant() : "?", size * 0.46, accent ? TK.Accent : TK.Text2, FontWeights.SemiBold);
        t.HorizontalAlignment = HorizontalAlignment.Center;
        var b = new Border { Width = size, Height = size, CornerRadius = new CornerRadius(size / 2), Child = t };
        b.SetResourceReference(Border.BackgroundProperty, accent ? TK.AccentSoft : TK.Hover);
        return b;
    }

    /// <summary>空状态：图标 + 一行说明</summary>
    public static FrameworkElement Empty(string icon, string text)
    {
        var c = K.Col(8, K.Center(K.Icon(icon, 26, TK.Text3)), K.Center(K.Text(text, 13.5, TK.Text3)));
        c.Margin = new Thickness(0, 32, 0, 32);
        c.HorizontalAlignment = HorizontalAlignment.Center;
        return c;
    }

    /// <summary>列表里可点的一行（悬停底色）</summary>
    public static Btn Row(UIElement content, Action? click = null, double padY = 6)
    {
        var b = new Btn { Child = content, Padding = new Thickness(10, padY, 10, padY), CornerRadius = new CornerRadius(Theme.RadiusM), HorizontalAlignment = HorizontalAlignment.Stretch };
        if (click != null) b.Click += click;
        return b;
    }

    /// <summary>选中态的一行（键盘上下移动）</summary>
    public static void Mark(Btn b, bool on)
    {
        b.NormalKey = on ? TK.Hover : null;
        b.UpdateLook();
    }

    /// <summary>警告条（黄色底）</summary>
    public static Border Note(string icon, string text, string bg = TK.WarningSoft, string fg = TK.Text2) =>
        K.Box(K.Row(8, K.Top(K.Icon(icon, 15, TK.Text2)), K.Grow(K.Text(text, 13, fg, wrap: true))), bg, Theme.RadiusM, null, new Thickness(10, 8, 10, 8));

    /// <summary>键值（报告、详情）</summary>
    public static FrameworkElement Pair(string k, string v) => K.Row(10, K.Width(K.Text(k, 13, TK.Text2), 120), K.Grow(K.Text(v, 13, TK.Text, wrap: true)));

    /// <summary>错误文字：核心错误码 + 服务器原话</summary>
    public static string Err(Exception e) => Errors.Text(e);

    /// <summary>一组带标签的单选块（导入来源、缓存模式这类大选项）</summary>
    public static Flex Choices(IEnumerable<(string Value, string Icon, string Label, string? Tip)> items, string selected, Action<string> changed)
    {
        var row = new Flex { Horizontal = true, Spacing = 8 };
        var buttons = new List<(string, Btn)>();
        void Render(string v)
        {
            foreach (var (val, b) in buttons)
            {
                var on = val == v;
                b.BorderKey = on ? TK.Accent : TK.BorderStrong;
                b.NormalKey = on ? TK.AccentSoft : null;
                b.UpdateLook();
            }
        }
        foreach (var (value, icon, label, tip) in items)
        {
            var b = new Btn
            {
                Child = K.Col(6, K.Center(K.Icon(icon, 20, TK.Text2)), K.Center(K.Text(label, 12.5, TK.Text))), Padding = new Thickness(10, 10, 10, 8),
                CornerRadius = new CornerRadius(Theme.RadiusM), BorderThickness = new Thickness(1), MinWidth = 92,
            };
            K.Tip(b, tip);
            var v = value;
            b.Click += () => { Render(v); changed(v); };
            buttons.Add((value, b));
            row.Children.Add(b);
        }
        Render(selected);
        return row;
    }
}
