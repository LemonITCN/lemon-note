using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 消息列表（同网页版 MessageList）：用户气泡（引用、文字、图片）、助手消息（思考过程折叠、正文 Markdown、工具调用卡片、出错提示）、
/// 流式中的这一步、提示与错误、尾部（欢迎语、撤销本轮修改）。
/// 长对话只给视口上下各一屏内的消息建原生视图，其余换成同高度的占位（§14.8）；贴底时新内容自动滚到底。
/// </summary>
internal sealed class AgentMessages : Grid, IDisposable
{
    private sealed class Item
    {
        public string Id = "";
        public string Sig = "";
        public JObj Msg = new();
        public readonly Border Host = new();
        public bool Realized;
        public double Height = 60;
    }

    private readonly ScrollViewer sv;
    private readonly StackPanel list = new();
    private readonly StackPanel live = new();
    private readonly StackPanel tail = new();
    private readonly List<Item> items = new();
    private readonly Dictionary<string, Item> byId = new(StringComparer.Ordinal);
    private readonly HashSet<string> openReasoning = new(StringComparer.Ordinal);
    private AgentMarkdown? liveMd;
    private AgentStore? store;
    private bool stick = true;
    private bool disposed;
    /// <summary>位图缓存的所有者（换会话、释放时一起释放消息里的图片）</summary>
    private object bitmapOwner = new();
    private readonly CountedResource counted = new("block_view");
    public Action? Revert;

    public AgentMessages()
    {
        var col = new StackPanel { Margin = new Thickness(14, 10, 14, 14) };
        col.Children.Add(list);
        col.Children.Add(live);
        col.Children.Add(tail);
        sv = new ScrollViewer { Content = col, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        sv.ScrollChanged += OnScroll;
        Children.Add(sv);
    }

    private void OnScroll(object sender, ScrollChangedEventArgs e)
    {
        if (e.ExtentHeightChange == 0) stick = sv.ScrollableHeight - sv.VerticalOffset < 80;
        if (e.VerticalChange != 0 || e.ViewportHeightChange != 0) Ui.Coalesce(this, UpdateRealized, System.Windows.Threading.DispatcherPriority.Background);
    }

    /// <summary>换会话：全部视图释放重建</summary>
    public void Reset()
    {
        foreach (var it in items) Release(it);
        items.Clear();
        byId.Clear();
        list.Children.Clear();
        openReasoning.Clear();
        ImageLoader.ReleaseOwner(bitmapOwner);
        bitmapOwner = new object();
        stick = true;
    }

    public void Bind(AgentStore s)
    {
        store = s;
        Reset();
    }

    // ================= 同步消息 =================

    public void Sync()
    {
        if (disposed || store == null) return;
        var s = store;
        var results = new Dictionary<string, JObj>(StringComparer.Ordinal);
        foreach (var m in s.Messages.Where(m => m.Str("role") == "tool"))
            foreach (var p in m.ArrOrEmpty("parts").Objs())
                if (p.Str("call_id").Length > 0) results[p.Str("call_id")] = p;
        var shown = s.Messages.Where(m => m.Str("role") != "tool").ToList();
        var keep = new HashSet<string>(shown.Select(m => m.Str("id")));
        foreach (var gone in items.Where(i => !keep.Contains(i.Id)).ToList())
        {
            Release(gone);
            items.Remove(gone);
            byId.Remove(gone.Id);
            list.Children.Remove(gone.Host);
        }
        for (var i = 0; i < shown.Count; i++)
        {
            var m = shown[i];
            var id = m.Str("id");
            var sig = Signature(m, results, s);
            if (!byId.TryGetValue(id, out var it))
            {
                it = new Item { Id = id };
                it.Host.Height = it.Height;
                byId[id] = it;
                items.Insert(Math.Min(i, items.Count), it);
                list.Children.Insert(Math.Min(i, list.Children.Count), it.Host);
            }
            it.Msg = m;
            if (it.Sig != sig)
            {
                it.Sig = sig;
                if (it.Realized) Build(it, results);
            }
        }
        BuildLive();
        BuildTail();
        Ui.Post(() =>
        {
            UpdateRealized();
            if (stick) sv.ScrollToEnd();
        }, System.Windows.Threading.DispatcherPriority.Loaded);
    }

    /// <summary>消息的指纹：内容或它的工具结果变了才重建视图</summary>
    private static string Signature(JObj m, Dictionary<string, JObj> results, AgentStore s)
    {
        var sb = new System.Text.StringBuilder();
        foreach (var p in m.ArrOrEmpty("parts").Objs())
        {
            sb.Append(p.Str("type")).Append(':').Append(p.Str("text").Length).Append(',');
            var cid = p.Str("call_id");
            if (cid.Length > 0)
            {
                if (results.TryGetValue(cid, out var r)) sb.Append(r.Str("status")).Append(r.Bool("is_error"));
                else if (s.ToolStatus.TryGetValue(cid, out var lt)) sb.Append(lt.Status);
                else sb.Append(s.Running ? "running" : "interrupted");
            }
        }
        return sb.ToString();
    }

    private void UpdateRealized()
    {
        if (disposed || store == null) return;
        var top = sv.VerticalOffset - sv.ViewportHeight;
        var bottom = sv.VerticalOffset + sv.ViewportHeight * 2;
        double y = 0;
        var results = new Dictionary<string, JObj>(StringComparer.Ordinal);
        var needResults = true;
        foreach (var it in items)
        {
            var h = it.Realized ? Math.Max(1, it.Host.ActualHeight) : it.Height;
            var visible = y + h >= top && y <= bottom || sv.ViewportHeight <= 0;
            if (visible && !it.Realized)
            {
                if (needResults)
                {
                    foreach (var m in store.Messages.Where(m => m.Str("role") == "tool"))
                        foreach (var p in m.ArrOrEmpty("parts").Objs())
                            if (p.Str("call_id").Length > 0) results[p.Str("call_id")] = p;
                    needResults = false;
                }
                it.Realized = true;
                it.Host.Height = double.NaN;
                Build(it, results);
            }
            else if (!visible && it.Realized && it.Host.ActualHeight > 0)
            {
                it.Height = it.Host.ActualHeight;
                Release(it);
            }
            y += h;
        }
    }

    private void Release(Item it)
    {
        if (!it.Realized) return;
        it.Realized = false;
        it.Host.Child = null;
        it.Host.Height = it.Height;
    }

    // ================= 单条消息 =================

    private void Build(Item it, Dictionary<string, JObj> results)
    {
        var m = it.Msg;
        try { it.Host.Child = m.Str("role") == "user" ? UserBubble(m) : AssistantMessage(m, results); }
        catch (Exception e)
        {
            Log.Error("智能体消息显示出错：" + e);
            it.Host.Child = K.Error(e.Message);
        }
    }

    private FrameworkElement UserBubble(JObj m)
    {
        var parts = m.ArrOrEmpty("parts").Objs().ToList();
        var first = parts.FirstOrDefault() ?? new JObj();
        var col = new StackPanel();
        var refs = first.ArrOrEmpty("refs").Objs().ToList();
        if (refs.Count > 0)
        {
            var wrap = new WrapPanel();
            foreach (var r in refs) wrap.Children.Add(RefChip.Make(store!.Ws, AgentStore.NormalizeRef(r), null));
            col.Children.Add(wrap);
        }
        if (first.Str("text").Length > 0) col.Children.Add(K.Selectable(first.Str("text"), 14, TK.Text));
        foreach (var p in parts.Where(x => x.Str("type") == "image"))
        {
            var fid = p.ObjOrEmpty("data").Str("file_id", p.Str("file_id"));
            if (fid.Length == 0) continue;
            var img = new Image { MaxWidth = 220, MaxHeight = 160, Stretch = Stretch.Uniform, HorizontalAlignment = HorizontalAlignment.Left, Margin = new Thickness(0, 6, 0, 0) };
            ImageLoader.Load(img, store!.Ws, "file:" + fid, 440, bitmapOwner);
            col.Children.Add(img);
        }
        var bubble = K.Box(col, TK.BgSoft, Theme.RadiusL, TK.Border, new Thickness(12, 8, 12, 8));
        bubble.HorizontalAlignment = HorizontalAlignment.Right;
        bubble.MaxWidth = 520;
        bubble.Margin = new Thickness(36, 6, 0, 8);
        return bubble;
    }

    private FrameworkElement AssistantMessage(JObj m, Dictionary<string, JObj> results)
    {
        var s = store!;
        var col = new StackPanel { Margin = new Thickness(0, 2, 0, 8) };
        var parts = m.ArrOrEmpty("parts").Objs().ToList();
        for (var i = 0; i < parts.Count; i++)
        {
            var p = parts[i];
            switch (p.Str("type"))
            {
                case "reasoning" when p.Str("text").Length > 0:
                    col.Children.Add(Reasoning(m.Str("id") + ":" + i, p.Str("text")));
                    break;
                case "text" when p.Str("text").Length > 0:
                {
                    var md = new AgentMarkdown(s.Ws) { Margin = new Thickness(0, 2, 0, 4) };
                    md.SetMarkdown(p.Str("text"));
                    col.Children.Add(md);
                    break;
                }
                case "tool_call":
                {
                    var cid = p.Str("call_id");
                    string status, text = "";
                    double dur = 0;
                    if (results.TryGetValue(cid, out var r))
                    {
                        status = r.Str("status").Length > 0 ? r.Str("status") : r.Bool("is_error") ? "error" : "done";
                        text = r.Str("text");
                        dur = r.Num("duration");
                    }
                    else if (s.ToolStatus.TryGetValue(cid, out var lt))
                    {
                        status = lt.Status;
                        text = lt.Text;
                        dur = lt.Duration;
                    }
                    else status = s.Running ? "running" : "interrupted";
                    col.Children.Add(new ToolRow(s.Ws, p.Str("name"), p.Str("title", p.Str("name")), p["args"], status, text, dur));
                    break;
                }
            }
        }
        var err = parts.FirstOrDefault(x => x.Str("status") == "error" && x.ObjOrEmpty("data").Str("error").Length > 0);
        if (err != null) col.Children.Add(ErrorLine(err.ObjOrEmpty("data").Str("error")));
        return col;
    }

    private FrameworkElement Reasoning(string key, string text)
    {
        var open = openReasoning.Contains(key);
        var head = new Btn
        {
            Child = K.Row(5, K.Icon("sparkle", 13, TK.Text3), K.Text(L.T("agent.thinking"), 12.5, TK.Text3), K.Icon(open ? "chevron-up" : "chevron-down", 12, TK.Text3)),
            Padding = new Thickness(4, 2, 6, 2), CornerRadius = new CornerRadius(Theme.RadiusS), HorizontalAlignment = HorizontalAlignment.Left,
        };
        var body = new Border { Visibility = open ? Visibility.Visible : Visibility.Collapsed, BorderThickness = new Thickness(2, 0, 0, 0), Padding = new Thickness(10, 2, 0, 2), Margin = new Thickness(6, 2, 0, 4) };
        body.SetResourceReference(Border.BorderBrushProperty, TK.Border);
        if (open) body.Child = K.Selectable(text, 12.5, TK.Text3);
        head.Click += () =>
        {
            if (!openReasoning.Remove(key)) openReasoning.Add(key);
            var on = openReasoning.Contains(key);
            body.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
            if (on && body.Child == null) body.Child = K.Selectable(text, 12.5, TK.Text3);
        };
        return K.Col(0, head, body);
    }

    private static FrameworkElement ErrorLine(string text) =>
        K.Margin(K.Row(6, K.Top(K.Margin(K.Icon("warning", 14, TK.Danger), 0, 2, 0, 0)), K.Grow(K.Text(text, 13, TK.Danger, wrap: true))), 0, 4, 0, 4);

    private static FrameworkElement Hint(string text, bool spin, bool warn = false) =>
        K.Margin(K.Row(6, spin ? K.Spin(12) : null, K.Grow(K.Text(text, 12.5, warn ? TK.Warning : TK.Text3, wrap: true))), 0, 4, 0, 4);

    // ================= 流式中的这一步 =================

    private void BuildLive()
    {
        var s = store!;
        var show = s.LiveActive || s.Compacting || s.Sub.Length > 0 || s.Running && !s.LiveActive;
        if (!show)
        {
            live.Children.Clear();
            liveMd = null;
            return;
        }
        // 正文的 Markdown 视图保留（流式时只更新文字，内部按 120 ms 节流重排）
        live.Children.Clear();
        if (s.LiveReasoning.Length > 0 && s.LiveText.Length == 0) live.Children.Add(Hint(L.T("agent.thinking"), true));
        if (s.LiveText.Length > 0)
        {
            liveMd ??= new AgentMarkdown(s.Ws) { Margin = new Thickness(0, 2, 0, 4) };
            Region.Detach(liveMd);
            liveMd.SetMarkdown(s.LiveText);
            live.Children.Add(liveMd);
        }
        else liveMd = null;
        foreach (var t in s.LiveTools)
        {
            var st = s.ToolStatus.TryGetValue(t.CallId, out var x) ? x : t;
            live.Children.Add(new ToolRow(s.Ws, t.Name, t.Title, t.Args ?? st.Args, st.Status, st.Text, st.Duration));
        }
        if (s.Compacting) live.Children.Add(Hint(L.T("agent.compacting"), true));
        if (s.Sub.Length > 0) live.Children.Add(Hint(s.Sub, true));
        if (s.Retry.Length > 0) live.Children.Add(Hint(s.Retry, false, true));
        if (s.Running && s.LiveText.Length == 0 && s.LiveReasoning.Length == 0 && s.LiveTools.Count == 0 && s.Interactions.Count == 0)
            live.Children.Add(Hint(L.T("agent.working"), true));
    }

    private void BuildTail()
    {
        var s = store!;
        tail.Children.Clear();
        if (s.Notice.Length > 0) tail.Children.Add(K.Margin(K.Box(K.Text(s.Notice, 12.5, TK.Text2, wrap: true), TK.BgSoft, Theme.RadiusM, null, new Thickness(10, 6, 10, 6)), 0, 4, 0, 4));
        if (s.Error.Length > 0) tail.Children.Add(ErrorLine(s.Error));
        if (s.Messages.Count == 0 && !s.Running)
        {
            var welcome = K.Col(10, K.Center(K.Icon("assistant", 26, TK.Text3)), K.Text(L.T("agent.welcome"), 13.5, TK.Text3, wrap: true));
            welcome.Margin = new Thickness(12, 40, 12, 12);
            ((TextBlock)welcome.Children[1]).TextAlignment = TextAlignment.Center;
            tail.Children.Add(welcome);
        }
        if (s.LastCheckpoint is { } ck && !s.Running)
        {
            var btn = K.Button(L.T("agent.revert"), () => Revert?.Invoke(), "undo", BtnKind.Ghost);
            var row = K.Box(K.Row(8, K.Grow(K.Text(L.T("agent.changedPages", "n", ck.Pages), 13, TK.Text2)), btn), TK.BgSoft, Theme.RadiusM, TK.Border, new Thickness(10, 4, 4, 4));
            row.Margin = new Thickness(0, 6, 0, 6);
            tail.Children.Add(row);
        }
    }

    public void ScrollToEnd()
    {
        stick = true;
        sv.ScrollToEnd();
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        sv.ScrollChanged -= OnScroll;
        Reset();
        live.Children.Clear();
        tail.Children.Clear();
        liveMd = null;
        counted.Dispose();
    }
}
