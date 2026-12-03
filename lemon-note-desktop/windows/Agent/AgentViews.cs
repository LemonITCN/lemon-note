using System.Windows;
using System.Windows.Controls;
using System.Windows.Documents;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>工具调用的一句话描述（同网页版 components/agent/toolLabel.ts：「读取 读书笔记」）</summary>
internal static class ToolLabel
{
    public static string Of(string ws, string name, object? args, string title)
    {
        var a = args as JObj ?? new JObj();
        var zh = L.IsZh;
        string Q(string s) => zh ? "「" + s + "」" : "\"" + s + "\"";
        string Page(string id)
        {
            if (id.Length == 0) return "";
            var p = Workspaces.Store(ws).Page(id);
            return p != null ? p.DisplayTitle : id.Length > 6 ? id.Substring(id.Length - 6) : id;
        }
        string Host(string u)
        {
            try { return new Uri(u).Host; }
            catch { return u; }
        }
        switch (name)
        {
            case "search": return title + " " + Q(a.Str("query"));
            case "read_page":
            case "write_page":
            case "update_page":
            case "duplicate_page":
            case "page_history":
            case "restore_page_version":
                return title + " " + Q(Page(a.Str("page_id")));
            case "edit_page":
                var n = a.ArrOrEmpty("edits").Count;
                return title + " " + Q(Page(a.Str("page_id"))) + (n > 1 ? " · " + n : "");
            case "create_pages": return title + " " + string.Join(" ", a.ArrOrEmpty("pages").Objs().Select(p => Q(p.Str("title"))));
            case "grep_pages": return title + " " + Q(a.Str("pattern"));
            case "list_pages": return a.Str("parent_id").Length > 0 ? title + " " + Q(Page(a.Str("parent_id"))) : title;
            case "move_pages":
            case "delete_pages":
            case "restore_pages":
                return title + " " + string.Join(" ", a.ArrOrEmpty("page_ids").Strs().Select(id => Q(Page(id))));
            case "web_fetch": return title + " " + Host(a.Str("url"));
            case "web_search": return title + " " + Q(a.Str("query"));
            case "task": return title + " · " + a.Str("description");
            case "render_check": return title + " · " + a.Str("kind");
            default: return title.Length > 0 ? title : name;
        }
    }
}

/// <summary>一次工具调用的折叠卡片：状态图标、描述、耗时；展开看参数（edit_page 显示前后对比）与结果</summary>
internal sealed class ToolRow : Border
{
    private readonly Border body = new() { Visibility = Visibility.Collapsed };
    private readonly IconView chev;
    private readonly string ws, name;
    private readonly object? args;
    private string text, status;
    private bool open;

    public ToolRow(string ws, string name, string title, object? args, string status, string text, double duration)
    {
        this.ws = ws;
        this.name = name;
        this.args = args;
        this.status = status;
        this.text = text;
        Margin = new Thickness(0, 2, 0, 2);
        CornerRadius = new CornerRadius(Theme.RadiusM);
        BorderThickness = new Thickness(1);
        SetResourceReference(BorderBrushProperty, TK.Border);
        FrameworkElement st = status is "running" or "preparing"
            ? K.Spin(12)
            : K.Icon(status switch { "done" => "success", "error" => "warning", "denied" or "interrupted" => "error", _ => "dot" }, 14,
                status switch { "done" => TK.Success, "error" => TK.Warning, "denied" or "interrupted" => TK.Danger, _ => TK.Text3 });
        var label = K.Text(ToolLabel.Of(ws, name, args, title.Length > 0 ? title : name), 13, TK.Text2);
        chev = K.Icon("chevron-down", 13, TK.Text3);
        var head = new Btn
        {
            Child = K.Row(8, st, K.Grow(label), duration > 1500 ? K.Faint((duration / 1000).ToString("0.0") + "s", 12) : null, chev),
            Padding = new Thickness(8, 5, 8, 5), CornerRadius = new CornerRadius(Theme.RadiusM),
        };
        head.Click += Toggle;
        Child = K.Col(0, head, body);
    }

    private void Toggle()
    {
        open = !open;
        chev.IconName = open ? "chevron-up" : "chevron-down";
        body.Visibility = open ? Visibility.Visible : Visibility.Collapsed;
        if (open && body.Child == null) body.Child = BuildBody();
    }

    private UIElement BuildBody()
    {
        var col = new StackPanel { Margin = new Thickness(8, 0, 8, 8) };
        var a = args as JObj;
        if (name == "edit_page" && a?.Arr("edits") is { Count: > 0 } edits)
        {
            foreach (var e in edits.Objs())
            {
                col.Children.Add(Pre(e.Str("old_string"), TK.DangerSoft, TK.Text2, true));
                col.Children.Add(Pre(e.Str("new_string"), TK.AccentSoft, TK.Text, false));
            }
        }
        else if (args != null)
        {
            string argText;
            if (name is "write_page" or "create_pages" && a != null)
                argText = a.Str("content").Length > 0 ? a.Str("content") : string.Join("\n\n", a.ArrOrEmpty("pages").Objs().Select(p => "# " + p.Str("title") + "\n" + p.Str("content")));
            else argText = Json.Pretty(args);
            if (argText.Length > 0) col.Children.Add(Pre(argText, TK.CodeBg, TK.Text2, false));
        }
        if (text.Length > 0) col.Children.Add(Pre(text, status is "error" or "denied" ? TK.DangerSoft : TK.BgSoft, status is "error" or "denied" ? TK.Danger : TK.Text2, false));
        return col;
    }

    private static UIElement Pre(string s, string bg, string fg, bool strike)
    {
        if (s.Length > 20000) s = s.Substring(0, 20000) + "\n…";
        var t = K.Selectable(s, 12, fg, mono: true);
        if (strike) t.TextDecorations = TextDecorations.Strikethrough;
        var box = K.Box(t, bg, Theme.RadiusS, null, new Thickness(8, 6, 8, 6));
        box.Margin = new Thickness(0, 4, 0, 0);
        box.MaxHeight = 260;
        return box;
    }
}

/// <summary>引用胶囊（同网页版 RefChip）：类型标签 + 图标 + 标题；点击打开页面；可删除</summary>
internal static class RefChip
{
    public static FrameworkElement Make(string ws, JObj r, Action? remove)
    {
        var kind = r.Str("kind", "page");
        var tag = L.T("win.agent.ref." + kind);
        string label;
        if (kind == "selection")
        {
            var t = System.Text.RegularExpressions.Regex.Replace(r.Str("text"), @"\s+", " ");
            label = t.Length > 24 ? t.Substring(0, 24) + "…" : t;
        }
        else label = r.Str("title").Length > 0 ? r.Str("title") : L.T("common.untitled");
        var parts = new List<UIElement?> { K.Text(tag, 11, TK.Text3) };
        if (kind is "page" or "database" or "row") parts.Add(PageIcon.Make(r.Str("icon"), kind == "database" ? "database" : "page", 13));
        var lbl = K.Text(label, 12.5, TK.Text);
        lbl.MaxWidth = 180;
        parts.Add(lbl);
        if (remove != null) parts.Add(K.IconButton("close", L.T("common.remove"), remove, 10, 16));
        var b = new Btn { Child = K.Row(5, parts), Padding = new Thickness(7, 2, remove != null ? 2 : 7, 2), CornerRadius = new CornerRadius(Theme.RadiusM), NormalKey = TK.BgSoft, BorderKey = TK.Border, BorderThickness = new Thickness(1), Margin = new Thickness(0, 0, 4, 4) };
        b.UpdateLook();
        K.Tip(b, kind == "selection" ? r.Str("text") : r.Str("title"));
        b.Click += () =>
        {
            var id = kind == "selection" ? r.Str("page_id") : r.Str("id");
            if (id.Length > 0 && kind != "file") MainWindow.Instance?.Workbench.OpenPage(ws, id, Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
        };
        return b;
    }
}

/// <summary>上下文用量环（同网页版 ContextRing）：超过 80% 变警告色</summary>
internal sealed class ContextRing : FrameworkElement
{
    private double pct;

    public ContextRing()
    {
        Width = 18;
        Height = 18;
        VerticalAlignment = VerticalAlignment.Center;
        Theme.Changed.Watch(this, InvalidateVisual);
    }

    public double Pct
    {
        get => pct;
        set
        {
            if (Math.Abs(pct - value) < 0.5) return;
            pct = value;
            InvalidateVisual();
        }
    }

    protected override void OnRender(DrawingContext dc)
    {
        const double r = 7;
        var c = new Point(9, 9);
        dc.DrawEllipse(null, Theme.PenOf(Theme.Border, 2), c, r, r);
        var p = Math.Max(0, Math.Min(100, pct)) / 100;
        if (p <= 0) return;
        var pen = new Pen(Theme.BrushOf(pct > 80 ? Theme.Warning : Theme.Accent), 2) { StartLineCap = PenLineCap.Round, EndLineCap = PenLineCap.Round };
        if (p >= 0.999)
        {
            dc.DrawEllipse(null, pen, c, r, r);
            return;
        }
        var a = p * 2 * Math.PI;
        var end = new Point(c.X + r * Math.Sin(a), c.Y - r * Math.Cos(a));
        var g = new StreamGeometry();
        using (var ctx = g.Open())
        {
            ctx.BeginFigure(new Point(c.X, c.Y - r), false, false);
            ctx.ArcTo(end, new Size(r, r), 0, p > 0.5, SweepDirection.Clockwise, true, false);
        }
        g.Freeze();
        dc.DrawGeometry(null, pen, g);
    }
}

/// <summary>审批卡片与提问卡片（同网页版 InteractionCard）</summary>
internal static class InteractionCard
{
    public static FrameworkElement Make(AgentStore store, JObj it)
    {
        var id = it.Str("id");
        var busy = false;
        Border card = new() { CornerRadius = new CornerRadius(Theme.RadiusL), BorderThickness = new Thickness(1), Padding = new Thickness(12, 10, 12, 10), Margin = new Thickness(0, 0, 0, 8) };
        card.SetResourceReference(Border.BackgroundProperty, TK.Elevated);
        card.SetResourceReference(Border.BorderBrushProperty, it.Bool("destructive") ? TK.Danger : TK.BorderStrong);
        async Task Respond(JObj body)
        {
            if (busy) return;
            busy = true;
            card.IsEnabled = false;
            try { await store.Respond(id, body); }
            catch (Exception e) { Toast.Error(e); }
            finally
            {
                busy = false;
                card.IsEnabled = true;
            }
        }
        if (it.Str("kind") == "approval")
        {
            var reason = new Field("", L.T("agent.denyReason"), fontSize: 13);
            var destructive = it.Bool("destructive");
            card.Child = K.Col(8,
                K.Row(6, K.Icon(destructive ? "warning" : "shield", 15, destructive ? TK.Danger : TK.Accent), K.Semi(L.T("agent.approveTitle"), 13.5)),
                K.Text(ToolLabel.Of(store.Ws, it.Str("name"), it["args"], it.Str("title", it.Str("name"))), 13, TK.Text2, wrap: true),
                reason,
                K.Row(6,
                    K.Button(L.T("agent.deny"), () => Ui.Run(() => Respond(Json.O("approve", false, "answer", reason.Text)))),
                    K.Spacer(),
                    K.Button(L.T("agent.alwaysAllow"), () => Ui.Run(() => Respond(Json.O("approve", true, "always", true, "answer", reason.Text))), kind: BtnKind.Ghost),
                    K.Button(L.T("agent.allow"), () => Ui.Run(() => Respond(Json.O("approve", true, "answer", reason.Text))), kind: destructive ? BtnKind.Danger : BtnKind.Primary)));
            return card;
        }
        // 提问：每个问题单选 / 多选 + 「其他回答」
        var qs = it.ArrOrEmpty("questions").Objs().ToList();
        var picks = qs.Select(_ => new List<string>()).ToList();
        var others = qs.Select(_ => new Field("", L.T("agent.otherAnswer"), fontSize: 13)).ToList();
        var col = new StackPanel();
        Btn? submit = null;
        void Update()
        {
            if (submit != null) submit.IsEnabled = qs.Select((_, i) => picks[i].Count > 0 || others[i].Text.Trim().Length > 0).All(x => x);
        }
        for (var qi = 0; qi < qs.Count; qi++)
        {
            var q = qs[qi];
            var i = qi;
            var multi = q.Bool("multi") || q.Bool("multiSelect");
            var opts = new WrapPanel { Margin = new Thickness(0, 6, 0, 6) };
            var buttons = new List<(string Label, Btn B)>();
            void Render()
            {
                foreach (var (l, b) in buttons)
                {
                    var on = picks[i].Contains(l);
                    b.Active = on;
                    b.BorderKey = on ? TK.Accent : TK.Border;
                    b.UpdateLook();
                }
                Update();
            }
            foreach (var o in q.ArrOrEmpty("options").Objs())
            {
                var label = o.Str("label");
                var desc = o.Str("description");
                var b = new Btn
                {
                    Child = K.Col(1, K.Text(label, 13, TK.Text, FontWeights.Medium), desc.Length > 0 ? K.Text(desc, 12, TK.Text3, wrap: true) : null),
                    Padding = new Thickness(9, 5, 9, 5), Margin = new Thickness(0, 0, 6, 6), CornerRadius = new CornerRadius(Theme.RadiusM),
                    BorderThickness = new Thickness(1), BorderKey = TK.Border, MaxWidth = 280,
                };
                b.Click += () =>
                {
                    if (multi)
                    {
                        if (!picks[i].Remove(label)) picks[i].Add(label);
                    }
                    else if (picks[i].Count == 1 && picks[i][0] == label) picks[i].Clear();
                    else
                    {
                        picks[i].Clear();
                        picks[i].Add(label);
                    }
                    Render();
                };
                buttons.Add((label, b));
                opts.Children.Add(b);
            }
            others[i].Changed += _ => Update();
            col.Children.Add(K.Margin(K.Col(0, K.Text(q.Str("question"), 13.5, TK.Text, FontWeights.Medium, wrap: true), opts, others[i]), 0, 0, 0, 10));
            Render();
        }
        submit = K.Primary(L.T("agent.submit"), () =>
        {
            var lines = qs.Select((q, i) =>
            {
                var a = new List<string>(picks[i]);
                if (others[i].Text.Trim().Length > 0) a.Add(others[i].Text.Trim());
                return (q.Str("header").Length > 0 ? q.Str("header") : q.Str("question")) + "：" + string.Join("、", a);
            });
            Ui.Run(() => Respond(Json.O("answer", string.Join("\n", lines))));
        });
        col.Children.Add(K.Row(0, K.Spacer(), submit));
        Update();
        card.Child = col;
        return card;
    }
}

/// <summary>计划卡片（todo_write）：完成数 / 总数，可折叠</summary>
internal sealed class PlanCard : Border
{
    private bool open = true;
    private List<JObj> todos = new();

    public PlanCard()
    {
        BorderThickness = new Thickness(0, 1, 0, 0);
        SetResourceReference(BorderBrushProperty, TK.Border);
        Padding = new Thickness(12, 6, 12, 6);
    }

    public void Set(List<JObj> list)
    {
        todos = list;
        Visibility = list.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        Render();
    }

    private void Render()
    {
        if (todos.Count == 0)
        {
            Child = null;
            return;
        }
        var done = todos.Count(t => t.Str("status") == "completed");
        var head = new Btn
        {
            Child = K.Row(6, K.Icon("list-check", 14, TK.Text2), K.Text(L.T("agent.plan") + " " + done + "/" + todos.Count, 13, TK.Text2, FontWeights.Medium), K.Spacer(), K.Icon(open ? "chevron-down" : "chevron-up", 12, TK.Text3)),
            Padding = new Thickness(4, 3, 4, 3), CornerRadius = new CornerRadius(Theme.RadiusS),
        };
        head.Click += () =>
        {
            open = !open;
            Render();
        };
        var col = new StackPanel();
        col.Children.Add(head);
        if (open)
        {
            var list = new StackPanel { Margin = new Thickness(4, 2, 4, 2) };
            foreach (var t in todos)
            {
                var st = t.Str("status");
                var box = new Border { Width = 14, Height = 14, CornerRadius = new CornerRadius(3), BorderThickness = new Thickness(1.2), Margin = new Thickness(0, 2, 0, 0), VerticalAlignment = VerticalAlignment.Top };
                box.SetResourceReference(Border.BorderBrushProperty, st == "pending" ? TK.Text3 : TK.Accent);
                if (st == "completed")
                {
                    box.SetResourceReference(Border.BackgroundProperty, TK.Accent);
                    box.Child = K.Icon("check", 10, TK.AccentText);
                }
                else if (st == "in_progress") box.Child = new Border { Width = 6, Height = 6, CornerRadius = new CornerRadius(3), Background = Theme.BrushOf(Theme.Accent) };
                var text = K.Text(t.Str("content"), 13, st == "completed" ? TK.Text3 : TK.Text, st == "in_progress" ? FontWeights.Medium : FontWeights.Normal, wrap: true);
                if (st == "completed") text.TextDecorations = TextDecorations.Strikethrough;
                list.Children.Add(K.Margin(K.Row(8, box, K.Grow(text)), 0, 2, 0, 2));
            }
            var sv = new ScrollViewer { Content = list, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, MaxHeight = 180 };
            col.Children.Add(sv);
        }
        Child = col;
    }
}
