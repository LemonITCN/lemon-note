using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Effects;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>单元格的只读显示（照搬网页版 CellValue.vue）：选项标签、状态点、数字格式、日期、链接、人员、文件、关联、计算值</summary>
internal static class DbCell
{
    /// <summary>选项标签（背景色 = 颜色名的背景色，文字 = 正文色，同网页版 .tag.cb-*）</summary>
    public static Border Tag(string text, string color, bool statusDot = false, double size = 12.5)
    {
        var c = string.IsNullOrEmpty(color) ? "gray" : color;
        var bg = Theme.NamedColor(c + "_background") ?? Theme.BgActive;
        var parts = new List<UIElement?>();
        if (statusDot) parts.Add(new System.Windows.Shapes.Ellipse { Width = 7, Height = 7, Fill = Theme.BrushOf(Theme.NamedColor(c) ?? Theme.Text3), VerticalAlignment = VerticalAlignment.Center });
        parts.Add(K.Text(text, size, TK.Text));
        return new Border
        {
            Background = Theme.BrushOf(bg), CornerRadius = new CornerRadius(Theme.RadiusXs), Padding = new Thickness(6, 0, 6, 1), Margin = new Thickness(0, 1, 4, 1),
            Child = K.Row(5, parts), VerticalAlignment = VerticalAlignment.Center, MaxWidth = 260,
        };
    }

    private static JObj? Option(JObj prop, string id) => prop.ArrOrEmpty("options").Objs().FirstOrDefault(o => o.Str("id") == id || o.Str("name") == id);

    /// <summary>复选框外观（勾选 = 强调色底白勾）</summary>
    public static FrameworkElement CheckBoxLook(bool on)
    {
        var b = new Border { Width = 16, Height = 16, CornerRadius = new CornerRadius(3), BorderThickness = new Thickness(on ? 0 : 1.5), VerticalAlignment = VerticalAlignment.Center };
        if (on)
        {
            b.SetResourceReference(Border.BackgroundProperty, TK.Accent);
            var ic = K.Icon("check", 12, TK.AccentText);
            ic.Stroke = 2.6;
            b.Child = K.Center(ic);
        }
        else b.SetResourceReference(Border.BorderBrushProperty, TK.Text3);
        return b;
    }

    /// <summary>显示一个单元格的值；wrap 为 false 时一行显示（表格），true 时可换行（卡片、属性面板）</summary>
    public static FrameworkElement Value(DbState db, JObj prop, JObj row, bool wrap = false, double size = 14)
    {
        var type = prop.Str("type");
        var id = prop.Str("id");
        var raw = row.Obj("props")?[id];
        var computed = row.Obj("computed")?[id];
        FrameworkElement Txt(string s, string fg = TK.Text) => K.Text(s, size, fg, wrap: wrap);
        Panel Chips()
        {
            if (wrap) return new WrapPanel { VerticalAlignment = VerticalAlignment.Center };
            return new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center, ClipToBounds = true };
        }
        switch (type)
        {
            case "title":
                return Txt(row.Str("title").Length > 0 ? row.Str("title") : L.T("common.untitled"));
            case "select":
            case "status":
            {
                var o = raw is string s ? Option(prop, s) : null;
                return o == null ? new Border() : Tag(o.Str("name"), o.Str("color", "gray"), type == "status");
            }
            case "multi_select":
            {
                var p = Chips();
                foreach (var v in (raw as JArr ?? new JArr()).Strs())
                    if (Option(prop, v) is { } o) p.Children.Add(Tag(o.Str("name"), o.Str("color", "gray")));
                return p;
            }
            case "number":
                return Txt(DbKit.FormatNumber(raw, prop.Str("format")));
            case "checkbox":
                return CheckBoxLook(raw is bool b && b);
            case "date":
                return Txt(DbKit.DateText(raw));
            case "url":
            case "email":
            case "phone":
            {
                var s = Json.AsString(raw);
                if (s.Length == 0) return new Border();
                if (type == "phone") return Txt(s);
                var t = K.Text(s, size, TK.Text, wrap: wrap);
                t.TextDecorations = TextDecorations.Underline;
                t.Cursor = Cursors.Hand;
                t.MouseLeftButtonDown += (_, e) =>
                {
                    e.Handled = true;
                    Shell.OpenUrl(type == "email" ? "mailto:" + s : s.Contains("://") ? s : "https://" + s);
                };
                return t;
            }
            case "person":
            {
                var p = Chips();
                var store = Workspaces.Store(db.Ws);
                foreach (var uid in (raw as JArr ?? new JArr()).Strs()) p.Children.Add(Person(store.UserName(uid), size));
                return p;
            }
            case "files":
            {
                var p = Chips();
                foreach (var f in (raw as JArr ?? new JArr()).Objs())
                {
                    var chip = Tag(f.Str("name", L.T("editor.file")), "gray");
                    if (chip.Child is Flex fx) fx.Children.Insert(0, K.Icon("paperclip", 11, TK.Text2));
                    p.Children.Add(chip);
                }
                return p;
            }
            case "relation":
            {
                var p = Chips();
                var ids = (raw as JArr ?? new JArr()).Strs();
                var titles = computed as JArr;
                var store = Workspaces.Store(db.Ws);
                for (var i = 0; i < ids.Count; i++)
                {
                    var rid = ids[i];
                    var title = titles != null && i < titles.Count ? Json.AsString(titles[i]) : store.Page(rid)?.Title ?? "…";
                    var t = K.Text(title.Length > 0 ? title : L.T("common.untitled"), size, TK.Text);
                    t.TextDecorations = TextDecorations.Underline;
                    var link = new Border { Child = K.Row(3, K.Icon("arrow-up-right", 12, TK.Text3), t), Margin = new Thickness(0, 0, 8, 0), Cursor = Cursors.Hand, Background = Brushes.Transparent };
                    link.MouseLeftButtonDown += (_, e) =>
                    {
                        e.Handled = true;
                        DbKit.OpenRow(db.Ws, rid);
                    };
                    p.Children.Add(link);
                }
                return p;
            }
            case "created_time":
                return Txt(Fmt.Date(row.Num("created_at"), true));
            case "last_edited_time":
                return Txt(Fmt.Date(row.Num("updated_at"), true));
            case "created_by":
                return Person(Workspaces.Store(db.Ws).UserName(row.Str("created_by")), size);
            case "last_edited_by":
                return Person(Workspaces.Store(db.Ws).UserName(row.Str("updated_by")), size);
            case "formula":
            case "rollup":
            case "unique_id":
                return computed switch
                {
                    bool cb => CheckBoxLook(cb),
                    JArr a => Txt(string.Join(", ", a.Select(x => x is double dn ? DbKit.FormatNumber(dn, prop.Str("format")) : Json.AsString(x)))),
                    double n => Txt(DbKit.FormatNumber(n, prop.Str("format"))),
                    null => Txt(""),
                    _ => Txt(Json.AsString(computed)),
                };
            default:
                return Txt(Json.AsString(raw));
        }
    }

    private static FrameworkElement Person(string name, double size)
    {
        var dot = new Border { Width = 18, Height = 18, CornerRadius = new CornerRadius(9), Child = K.Center(K.Text(name.Length > 0 ? name.Substring(0, 1).ToUpperInvariant() : "?", 10.5, TK.Accent, FontWeights.SemiBold)) };
        dot.SetResourceReference(Border.BackgroundProperty, TK.AccentSoft);
        var r = K.Row(5, dot, K.Text(name, size, TK.Text));
        r.Margin = new Thickness(0, 0, 8, 0);
        return r;
    }

    /// <summary>
    /// 给横向滚动的容器转发竖向滚轮：ScrollViewer 即使不能竖向滚也会吃掉滚轮，表格在页面里时整页就滚不动了。
    /// 按住 Shift 横向滚动，否则交给外层。
    /// </summary>
    public static void ForwardVerticalWheel(ScrollViewer sv)
    {
        sv.PreviewMouseWheel += (_, e) =>
        {
            if (e.Handled) return;
            if (Keyboard.Modifiers.HasFlag(ModifierKeys.Shift))
            {
                sv.ScrollToHorizontalOffset(sv.HorizontalOffset - e.Delta);
                e.Handled = true;
                return;
            }
            e.Handled = true;
            if (VisualTreeHelper.GetParent(sv) is UIElement parent)
                parent.RaiseEvent(new MouseWheelEventArgs(e.MouseDevice, e.Timestamp, e.Delta) { RoutedEvent = UIElement.MouseWheelEvent, Source = sv });
        };
    }
}

/// <summary>数据库里的弹出层（单元格编辑、筛选、排序、属性显示）：点外面关闭，Esc 关闭</summary>
internal static class DbPopup
{
    public static Popup Show(FrameworkElement anchor, UIElement content, double minWidth = 240, PlacementMode placement = PlacementMode.Bottom, Action? closed = null)
    {
        var card = new Border
        {
            Child = content, CornerRadius = new CornerRadius(Theme.RadiusM), BorderThickness = new Thickness(1), Padding = new Thickness(8), MinWidth = minWidth,
            Margin = new Thickness(0, 0, 14, 14),
            Effect = new DropShadowEffect { BlurRadius = 18, ShadowDepth = 4, Direction = 270, Opacity = 0.22, Color = Colors.Black },
        };
        card.SetResourceReference(Border.BackgroundProperty, TK.Elevated);
        card.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        card.SetResourceReference(TextElement2.ForegroundProperty, TK.Text);
        card.SetResourceReference(Control.FontFamilyProperty, TK.UiFont);
        var popup = new Popup
        {
            Child = card, PlacementTarget = anchor, Placement = placement, StaysOpen = false, AllowsTransparency = true, VerticalOffset = 2,
            PopupAnimation = PopupAnimation.None,
        };
        card.PreviewKeyDown += (_, e) =>
        {
            if (e.Key != Key.Escape) return;
            e.Handled = true;
            popup.IsOpen = false;
        };
        popup.Closed += (_, _) =>
        {
            closed?.Invoke();
            popup.Child = null;
        };
        popup.IsOpen = true;
        return popup;
    }

    /// <summary>弹出层里第一个输入框获得焦点（弹出后才能设焦点）</summary>
    public static void FocusFirst(Popup p, UIElement? target)
    {
        if (target == null) return;
        p.Opened += (_, _) => Ui.Post(() =>
        {
            target.Focus();
            Keyboard.Focus(target);
        }, System.Windows.Threading.DispatcherPriority.Input);
        if (p.IsOpen) Ui.Post(() => { target.Focus(); Keyboard.Focus(target); }, System.Windows.Threading.DispatcherPriority.Input);
    }

    /// <summary>弹出层里的一行可点项（选项列表）</summary>
    public static Btn Row(UIElement content, Action click, bool active = false)
    {
        var b = new Btn { Child = content, Padding = new Thickness(8, 4, 8, 4), MinHeight = Theme.MenuItemHeight, CornerRadius = new CornerRadius(Theme.RadiusS) };
        b.Active = active;
        b.Click += click;
        return b;
    }
}

/// <summary>月历选日期（日期单元格、筛选值用；系统 DatePicker 的老样式与主题不搭）</summary>
internal sealed class MonthPicker : Border
{
    private DateTime cursor;
    private DateTime? selected;
    private readonly UniformGrid grid = new() { Columns = 7 };
    private readonly TextBlock title;
    public event Action<DateTime>? Picked;

    public MonthPicker(DateTime? value)
    {
        selected = value;
        cursor = new DateTime((value ?? DateTime.Today).Year, (value ?? DateTime.Today).Month, 1);
        title = K.Text("", 13, TK.Text, FontWeights.SemiBold);
        var head = K.Row(2, K.Grow(title),
            K.IconButton("chevron-left", L.T("db.prev"), () => Shift(-1), 14, 24),
            K.IconButton("chevron-right", L.T("db.next"), () => Shift(1), 14, 24));
        head.Margin = new Thickness(4, 0, 0, 4);
        Child = K.Col(2, head, grid);
        Width = 236;
        Render();
    }

    public void Select(DateTime? d)
    {
        selected = d;
        if (d is { } v) cursor = new DateTime(v.Year, v.Month, 1);
        Render();
    }

    private void Shift(int n)
    {
        cursor = cursor.AddMonths(n);
        Render();
    }

    private void Render()
    {
        title.Text = L.IsZh ? cursor.ToString("yyyy 年 M 月", CultureInfo.InvariantCulture) : cursor.ToString("MMMM yyyy", CultureInfo.GetCultureInfo("en-US"));
        grid.Children.Clear();
        foreach (var w in WeekNames()) grid.Children.Add(K.Center(K.Text(w, 11.5, TK.Text3)));
        var start = cursor.AddDays(-(((int)cursor.DayOfWeek + 6) % 7));
        for (var i = 0; i < 42; i++)
        {
            var d = start.AddDays(i);
            var isSel = selected is { } s && s.Date == d.Date;
            var t = K.Text(d.Day.ToString(), 12.5, d.Month == cursor.Month ? TK.Text : TK.Text3);
            if (isSel) t.SetResourceReference(TextBlock.ForegroundProperty, TK.AccentText);
            var b = new Btn { Child = K.Center(t), Height = 28, CornerRadius = new CornerRadius(Theme.RadiusS) };
            if (isSel) { b.NormalKey = TK.Accent; b.HoverKey = TK.Accent; b.UpdateLook(); }
            else if (d.Date == DateTime.Today) { b.BorderThickness = new Thickness(1); b.SetResourceReference(Border.BorderBrushProperty, TK.Accent); }
            var day = d;
            b.Click += () =>
            {
                selected = day;
                Render();
                Picked?.Invoke(day);
            };
            grid.Children.Add(b);
        }
    }

    public static string[] WeekNames() => L.IsZh ? new[] { "一", "二", "三", "四", "五", "六", "日" } : new[] { "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun" };
}
