using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 智能体面板（§14.4、网页版 components/agent/AgentPanel.vue）：从最左竖条弹出，挤窄右侧主区。
/// 头部（历史对话、标题、新对话、收起）→ 会话列表或消息列表 → 审批 / 提问卡片 → 计划卡片 → 发送框（引用胶囊、图片、权限模式、上下文环、模型与思考等级、发送 / 停止）。
/// 面板跟着当前工作区换会话状态；换工作区或释放时取消事件流、停定时器（§14.8）。
/// </summary>
internal sealed class AgentPanel : Border
{
    private readonly MainWindow main;
    private AgentStore? store;
    private string ws = "";
    private bool listOpen;
    private bool activated;
    private readonly TextBlock title = K.Text("", 14, TK.Text, FontWeights.SemiBold);
    private readonly Btn listBtn;
    private readonly Border body = new();
    private readonly AgentMessages messages = new();
    private readonly StackPanel interactions = new() { Margin = new Thickness(12, 0, 12, 0) };
    private readonly PlanCard plan = new();
    private readonly AgentSender sender;
    private readonly Grid chat = new();
    private readonly Border notReady = new() { Visibility = Visibility.Collapsed };
    private readonly CountedResource counted = new("page_view");

    public AgentPanel(MainWindow main)
    {
        this.main = main;
        SetResourceReference(BackgroundProperty, TK.Bg);
        listBtn = K.IconButton("menu", L.T("agent.history"), ToggleList, 16, 28);
        var head = K.Row(2, listBtn, K.Grow(K.Margin(title, 6, 0, 0, 0)),
            K.IconButton("plus", L.T("agent.newChat"), () =>
            {
                store?.NewConversation();
                listOpen = false;
                Render();
                sender.FocusInput();
            }, 16, 28),
            K.IconButton("chevrons-left", L.T("common.close") + " (Ctrl+J)", () => main.SetAgentVisible(false), 16, 28));
        head.Height = 40;
        head.Margin = new Thickness(8, 0, 6, 0);
        var headHost = K.Box(head, null, 0, TK.Border, null, new Thickness(0, 0, 0, 1));

        sender = new AgentSender(this);
        messages.Revert = () => Ui.Run(RevertRound);
        chat.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        chat.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        chat.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        chat.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        chat.Children.Add(messages);
        Grid.SetRow(interactions, 1);
        chat.Children.Add(interactions);
        Grid.SetRow(plan, 2);
        chat.Children.Add(plan);
        Grid.SetRow(sender, 3);
        chat.Children.Add(sender);
        plan.Visibility = Visibility.Collapsed;

        var g = new Grid();
        g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        g.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        g.Children.Add(headHost);
        Grid.SetRow(body, 1);
        g.Children.Add(body);
        Child = g;
        body.Child = chat;

        Workspaces.ActiveChanged.Watch(this, () => { if (activated) Attach(); });
        Workspaces.Changed.Watch(this, () => { if (activated && Workspaces.ActiveId != ws) Attach(); });
        AllowDrop = true;
    }

    /// <summary>当前工作区的会话状态（面板没打开过时为 null）</summary>
    public AgentStore? Store => store;

    public bool IsRunning => store?.Running == true;

    /// <summary>面板展开：第一次展开时才连上当前工作区（不打开面板就不发任何请求）</summary>
    public void Activate()
    {
        activated = true;
        if (store == null || ws != Workspaces.ActiveId) Attach();
        sender.FocusInput();
    }

    /// <summary>添加引用（页面树右键「添加到聊天」、编辑器选中文字）；面板没开时先打开</summary>
    public void AddRef(JObj r)
    {
        if (!main.AgentVisible) main.SetAgentVisible(true);
        else if (store == null) Activate();
        store?.AddRef(r);
    }

    private void Attach()
    {
        var next = Workspaces.ActiveId;
        if (store != null && ws == next) return;
        if (store != null)
        {
            store.Changed.Unwatch(this);
            store.Dispose();
            store = null;
        }
        ws = next;
        messages.Reset();
        if (ws.Length == 0 || Workspaces.Get(ws) == null)
        {
            Render();
            return;
        }
        var s = new AgentStore(ws);
        store = s;
        messages.Bind(s);
        s.Changed.Watch(this, Render);
        Render();
        Ui.Run(async () =>
        {
            await s.LoadModels();
            if (!ReferenceEquals(store, s)) return;
            _ = s.LoadList();
            if (s.CurrentId.Length > 0)
            {
                try { await s.Open(s.CurrentId); }
                catch
                {
                    if (ReferenceEquals(store, s)) s.NewConversation();
                }
            }
        });
    }

    private void ToggleList()
    {
        listOpen = !listOpen;
        if (listOpen) Ui.Run(() => store?.LoadList() ?? Task.CompletedTask);
        Render();
    }

    private string lastConv = "";
    private readonly Dictionary<string, FrameworkElement> cards = new(StringComparer.Ordinal);

    private void Render()
    {
        var s = store;
        listBtn.Active = listOpen;
        title.Text = s != null && s.Title.Length > 0 ? s.Title : L.T("agent.newChat");
        if (s == null)
        {
            body.Child = K.Margin(K.Faint(L.T("win.agent.noWorkspace"), 13), 20);
            return;
        }
        if (listOpen)
        {
            body.Child = ConversationList(s);
            return;
        }
        if (!s.Ready)
        {
            var isAdmin = Workspaces.Store(ws).IsAdmin || Workspaces.Get(ws)?.IsVault == true;
            var col = K.Col(12, K.Center(K.Icon("assistant", 28, TK.Text3)),
                K.Text(s.ProviderError.Length > 0 ? s.ProviderError : L.T("agent.noProvider"), 13.5, TK.Text2, wrap: true),
                isAdmin ? K.Center(K.Button(L.T("settings.ai"), () => SettingsWindow.Open("models"))) : null);
            col.Margin = new Thickness(24, 60, 24, 24);
            ((TextBlock)col.Children[1]).TextAlignment = TextAlignment.Center;
            body.Child = col;
            return;
        }
        if (!ReferenceEquals(body.Child, chat))
        {
            Region.Detach(chat);
            body.Child = chat;
        }
        if (lastConv != s.CurrentId)
        {
            lastConv = s.CurrentId;
            messages.Reset();
            cards.Clear();
        }
        messages.Sync();
        // 审批 / 提问卡片按 id 复用，免得流式事件刷新时把正在填的内容冲掉
        var ids = new HashSet<string>(s.Interactions.Select(x => x.Str("id")));
        foreach (var gone in cards.Keys.Where(k => !ids.Contains(k)).ToList()) cards.Remove(gone);
        interactions.Children.Clear();
        foreach (var it in s.Interactions)
        {
            var id = it.Str("id");
            if (!cards.TryGetValue(id, out var card)) cards[id] = card = InteractionCard.Make(s, it);
            Region.Detach(card);
            interactions.Children.Add(card);
        }
        plan.Set(s.Todos);
        sender.Update(s);
    }

    private UIElement ConversationList(AgentStore s)
    {
        var list = new StackPanel { Margin = new Thickness(6, 6, 6, 6) };
        foreach (var c in s.Conversations)
        {
            var id = c.Str("id");
            var t = c.Str("title").Length > 0 ? c.Str("title") : L.T("agent.newChat");
            var actions = K.Row(0,
                K.IconButton("edit", L.T("common.rename"), () => Ui.Run(async () =>
                {
                    var v = Dialogs.Prompt(L.T("common.rename"), "", c.Str("title"));
                    if (v == null) return;
                    try { await s.Rename(id, v); }
                    catch (Exception e) { Toast.Error(e); }
                }), 14, 24),
                K.IconButton("trash", L.T("common.delete"), () => Ui.Run(async () =>
                {
                    if (!Dialogs.Confirm(L.T("common.delete"), t, L.T("common.delete"), true)) return;
                    try { await s.Remove(id); }
                    catch (Exception e) { Toast.Error(e); }
                }), 14, 24));
            actions.Visibility = Visibility.Hidden;
            var live = c.Bool("running") ? K.Dot(Theme.Accent, 7) : null;
            var b = new Btn
            {
                Child = K.Row(8, live, K.Grow(K.Text(t, 13.5, TK.Text)), K.Faint(Fmt.Relative(c.Num("updated_at")), 12), actions),
                Height = 34, Padding = new Thickness(10, 0, 4, 0), CornerRadius = new CornerRadius(Theme.RadiusM), Active = id == s.CurrentId,
            };
            b.MouseEnter += (_, _) => actions.Visibility = Visibility.Visible;
            b.MouseLeave += (_, _) => actions.Visibility = Visibility.Hidden;
            b.Click += () =>
            {
                listOpen = false;
                Ui.Run(async () =>
                {
                    try { await s.Open(id); }
                    catch (Exception e) { Toast.Error(e); }
                });
                Render();
            };
            list.Children.Add(b);
        }
        if (s.Conversations.Count == 0) list.Children.Add(K.Margin(K.Faint(L.T("common.none"), 13), 14));
        return K.Scroll(list);
    }

    private async Task RevertRound()
    {
        if (store == null) return;
        try
        {
            var n = await store.Revert();
            Toast.Success(L.T("agent.reverted", "n", n));
            MainWindow.Instance?.Workbench.ActivePage?.Reload();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    /// <summary>从页面树拖入页面（AgentRefs.Format）或拖入图片文件</summary>
    protected override void OnDragOver(DragEventArgs e)
    {
        base.OnDragOver(e);
        if (store == null) return;
        if (e.Data.GetDataPresent(AgentRefs.Format) || AgentSender.ImageFiles(e.Data).Count > 0)
        {
            e.Effects = DragDropEffects.Copy | DragDropEffects.Link;
            e.Handled = true;
        }
    }

    protected override void OnDrop(DragEventArgs e)
    {
        base.OnDrop(e);
        if (store == null) return;
        if (e.Data.GetData(AgentRefs.Format) is string raw && Json.TryParse(raw, out var v) && v is JObj r)
        {
            e.Handled = true;
            store.AddRef(r);
            return;
        }
        var files = AgentSender.ImageFiles(e.Data);
        if (files.Count > 0)
        {
            e.Handled = true;
            sender.AddImages(files);
        }
    }
}

/// <summary>发送框（同网页版 Sender.vue）：Enter 发送、Shift+Enter 换行、运行中可追加消息；粘贴 / 拖入图片；权限模式；上下文环；模型与思考等级</summary>
internal sealed class AgentSender : Border
{
    private readonly AgentPanel panel;
    private readonly TextBox box;
    private readonly TextBlock placeholder;
    private readonly WrapPanel chips = new() { Margin = new Thickness(0, 0, 0, 4) };
    private readonly Btn modeBtn;
    private readonly TextBlock modeText = K.Text("", 12.5, TK.Text2);
    private readonly Btn modelBtn;
    private readonly TextBlock modelText = K.Text("", 12.5, TK.Text2);
    private readonly ContextRing ring = new();
    private readonly TextBlock ringText = K.Text("", 11.5, TK.Text3);
    private readonly Border ringHost;
    private readonly Btn sendBtn;
    private readonly Btn stopBtn;
    private readonly List<(string Id, string Name)> images = new();
    private bool busy;
    private AgentStore? store;

    public AgentSender(AgentPanel panel)
    {
        this.panel = panel;
        Margin = new Thickness(12, 6, 12, 12);
        Padding = new Thickness(10, 8, 8, 6);
        CornerRadius = new CornerRadius(Theme.RadiusL);
        BorderThickness = new Thickness(1);
        SetResourceReference(BorderBrushProperty, TK.BorderStrong);
        SetResourceReference(BackgroundProperty, TK.Elevated);
        box = new TextBox
        {
            AcceptsReturn = true, TextWrapping = TextWrapping.Wrap, MinHeight = 44, MaxHeight = 220, FontSize = 14, BorderThickness = new Thickness(0),
            Background = Brushes.Transparent, Padding = new Thickness(0), VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
        };
        box.SetResourceReference(TextBox.ForegroundProperty, TK.Text);
        SpellCheck.SetIsEnabled(box, false);
        placeholder = new TextBlock { Text = L.T("agent.placeholder"), FontSize = 14, TextWrapping = TextWrapping.Wrap, IsHitTestVisible = false, Margin = new Thickness(2, 0, 2, 0) };
        placeholder.SetResourceReference(TextBlock.ForegroundProperty, TK.Text3);
        box.TextChanged += (_, _) =>
        {
            placeholder.Visibility = box.Text.Length == 0 ? Visibility.Visible : Visibility.Collapsed;
            UpdateSend();
        };
        box.PreviewKeyDown += OnKey;
        DataObject.AddPastingHandler(box, OnPaste);
        var input = new Grid();
        input.Children.Add(box);
        input.Children.Add(placeholder);

        modeBtn = Pill(K.Row(4, K.Icon("shield", 13, TK.Text2), modeText, K.Icon("chevron-down", 11, TK.Text3)));
        modeBtn.Click += () => K.ShowMenuBelow(modeBtn, ModeMenu());
        modelText.MaxWidth = 150;
        modelBtn = Pill(K.Row(4, modelText, K.Icon("chevron-down", 11, TK.Text3)));
        modelBtn.Click += () => K.ShowMenuBelow(modelBtn, ModelMenu());
        ringHost = new Border { Child = K.Row(3, ring, ringText), Background = Brushes.Transparent, VerticalAlignment = VerticalAlignment.Center, Margin = new Thickness(0, 0, 4, 0) };
        sendBtn = RoundButton("send", L.T("agent.send"), () => Ui.Run(Submit), TK.Accent);
        stopBtn = RoundButton("stop", L.T("agent.stop"), () => Ui.Run(async () =>
        {
            try { if (store != null) await store.Stop(); }
            catch (Exception e) { Toast.Error(e); }
        }), TK.Text);
        var bar = K.Row(4, modeBtn, K.Spacer(), ringHost, modelBtn, sendBtn, stopBtn);
        bar.Margin = new Thickness(0, 6, 0, 0);
        Child = K.Col(0, chips, input, bar);
        chips.Visibility = Visibility.Collapsed;
        stopBtn.Visibility = Visibility.Collapsed;
    }

    private static Btn Pill(UIElement child)
    {
        var b = new Btn { Child = child, Height = 26, Padding = new Thickness(7, 0, 7, 0), CornerRadius = new CornerRadius(13) };
        return b;
    }

    private static Btn RoundButton(string icon, string tip, Action click, string bg)
    {
        var b = new Btn { Width = 28, Height = 28, CornerRadius = new CornerRadius(14), NormalKey = bg, HoverKey = bg, PressedKey = bg, Child = K.Icon(icon, 14), Margin = new Thickness(4, 0, 0, 0) };
        b.SetResourceReference(TextElement2.ForegroundProperty, bg == TK.Accent ? TK.AccentText : TK.Bg);
        b.UpdateLook();
        b.Click += click;
        K.Tip(b, tip);
        return b;
    }

    public void FocusInput() => Ui.Post(() =>
    {
        if (!IsVisible) return;
        box.Focus();
        Keyboard.Focus(box);
    }, System.Windows.Threading.DispatcherPriority.Input);

    /// <summary>按会话状态刷新胶囊、模式、模型、用量、发送 / 停止</summary>
    public void Update(AgentStore s)
    {
        store = s;
        chips.Children.Clear();
        for (var i = 0; i < s.DraftRefs.Count; i++)
        {
            var idx = i;
            chips.Children.Add(RefChip.Make(s.Ws, s.DraftRefs[i], () => s.RemoveRef(idx)));
        }
        for (var i = 0; i < images.Count; i++)
        {
            var idx = i;
            var img = new Image { Width = 40, Height = 40, Stretch = Stretch.UniformToFill };
            ImageLoader.Load(img, s.Ws, "file:" + images[i].Id, 80);
            var x = K.IconButton("close", L.T("common.remove"), () =>
            {
                if (idx < images.Count) images.RemoveAt(idx);
                Update(s);
            }, 10, 16);
            x.HorizontalAlignment = HorizontalAlignment.Right;
            x.VerticalAlignment = VerticalAlignment.Top;
            x.NormalKey = TK.Elevated;
            x.UpdateLook();
            var g = new Grid { Width = 40, Height = 40, Margin = new Thickness(0, 0, 4, 4), ClipToBounds = true };
            g.Children.Add(img);
            g.Children.Add(x);
            K.Tip(g, images[i].Name);
            chips.Children.Add(g);
        }
        chips.Visibility = chips.Children.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        modeText.Text = ModeLabel(s.Settings.Str("mode", "ask_destructive"));
        var m = s.CurrentModel;
        var efforts = Efforts(s);
        modelText.Text = (m?.Str("name") is { Length: > 0 } n ? n : s.Settings.Str("model").Length > 0 ? s.Settings.Str("model") : "…") + (efforts.Count > 0 ? " · " + EffortName(s.Settings.Str("effort", "high")) : "");
        ring.Pct = s.ContextPct;
        ringText.Text = s.ContextPct + "%";
        K.Tip(ringHost, L.T("agent.contextTip", "used", Math.Round(s.Context), "budget", Math.Round(s.Budget)));
        sendBtn.Visibility = s.Running ? Visibility.Collapsed : Visibility.Visible;
        stopBtn.Visibility = s.Running ? Visibility.Visible : Visibility.Collapsed;
        UpdateSend();
    }

    private void UpdateSend()
    {
        sendBtn.IsEnabled = !busy && (box.Text.Trim().Length > 0 || store?.DraftRefs.Count > 0 || images.Count > 0);
    }

    private static string ModeLabel(string mode) => mode switch
    {
        "plan" => L.T("agent.modePlan"),
        "ask_all" => L.T("agent.modeAskAll"),
        "auto" => L.T("agent.modeAuto"),
        _ => L.T("agent.modeAskDestructive"),
    };

    private List<MenuSpec?> ModeMenu()
    {
        var s = store;
        if (s == null) return new List<MenuSpec?>();
        var cur = s.Settings.Str("mode", "ask_destructive");
        MenuSpec Item(string v, string icon) => new(ModeLabel(v), () =>
        {
            s.Settings["mode"] = v;
            Ui.Run(s.SaveSettings);
        }, icon, Checked: cur == v);
        return new List<MenuSpec?> { Item("plan", "eye"), Item("ask_all", "shield"), Item("ask_destructive", "warning"), Item("auto", "sparkle") };
    }

    private static List<string> Efforts(AgentStore s) => (s.CurrentModel?.ArrOrEmpty("efforts").Strs() ?? new List<string>()).Where(e => e != "default").ToList();

    private static string EffortName(string e) => e switch
    {
        "none" => L.T("agent.effortNone"),
        "minimal" => L.T("agent.effortMin"),
        "low" => L.T("agent.effortLow"),
        "medium" => L.T("agent.effortMid"),
        "high" => L.T("agent.effortHigh"),
        "xhigh" => L.T("agent.effortXHigh"),
        "max" => L.T("agent.effortMax"),
        _ => e,
    };

    private List<MenuSpec?> ModelMenu()
    {
        var s = store;
        var items = new List<MenuSpec?>();
        if (s == null) return items;
        var efforts = Efforts(s);
        if (efforts.Count > 0)
        {
            items.Add(MenuSpec.Head(L.T("agent.effort")));
            foreach (var e in efforts)
            {
                var v = e;
                items.Add(new MenuSpec(EffortName(e), () =>
                {
                    s.Settings["effort"] = v;
                    Ui.Run(s.SaveSettings);
                }, Checked: s.Settings.Str("effort", "high") == e));
            }
            items.Add(MenuSpec.Sep);
            items.Add(MenuSpec.Head(L.T("agent.model")));
        }
        var cur = s.Settings.Str("model").Length > 0 ? s.Settings.Str("model") : s.DefaultModel;
        foreach (var m in s.Models)
        {
            var id = m.Str("id");
            items.Add(new MenuSpec(m.Str("name", id), () =>
            {
                s.Settings["model"] = id;
                Ui.Run(s.SaveSettings);
            }, m.Bool("vision") ? "image" : null, Checked: cur == id));
        }
        if (s.Models.Count == 0) items.Add(new MenuSpec(L.T("common.none"), Enabled: false));
        return items;
    }

    private void OnKey(object sender, KeyEventArgs e)
    {
        // 输入法组字中的回车交给输入法（Key 为 ImeProcessed）
        if (e.Key == Key.Enter && (Keyboard.Modifiers & ModifierKeys.Shift) == 0)
        {
            e.Handled = true;
            Ui.Run(Submit);
        }
        else if (e.Key == Key.Escape && store?.Running == true && box.Text.Length == 0)
        {
            e.Handled = true;
            Ui.Run(store.Stop);
        }
    }

    private async Task Submit()
    {
        var s = store;
        if (s == null || busy) return;
        var v = box.Text.Trim();
        if (v.Length == 0 && s.DraftRefs.Count == 0 && images.Count == 0) return;
        busy = true;
        UpdateSend();
        try
        {
            var page = MainWindow.Instance?.Workbench.ActivePage?.PageId ?? "";
            await s.Send(v, page, images.Select(i => i.Id).ToList());
            box.Text = "";
            images.Clear();
            Update(s);
        }
        catch (Exception e) { Toast.Error(e); }
        finally
        {
            busy = false;
            UpdateSend();
        }
    }

    // ================= 图片：粘贴、拖入 =================

    private static readonly string[] ImageExts = { ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp" };

    public static List<string> ImageFiles(IDataObject data)
    {
        if (!data.GetDataPresent(DataFormats.FileDrop) || data.GetData(DataFormats.FileDrop) is not string[] files) return new List<string>();
        return files.Where(f => ImageExts.Contains(IOPath.GetExtension(f).ToLowerInvariant()) && File.Exists(f)).ToList();
    }

    public void AddImages(List<string> paths)
    {
        var s = store;
        if (s == null) return;
        Ui.Run(async () =>
        {
            foreach (var p in paths.Take(Math.Max(0, 4 - images.Count)))
            {
                try { images.Add(await s.UploadImage(p)); }
                catch (Exception e) { Toast.Error(e); }
            }
            Update(s);
        });
    }

    private void OnPaste(object sender, DataObjectPastingEventArgs e)
    {
        var files = ImageFiles(e.DataObject);
        if (files.Count > 0)
        {
            e.CancelCommand();
            AddImages(files);
            return;
        }
        if (!e.DataObject.GetDataPresent(DataFormats.Bitmap) || e.DataObject.GetDataPresent(DataFormats.UnicodeText)) return;
        e.CancelCommand();
        try
        {
            if (e.DataObject.GetData(DataFormats.Bitmap) is not BitmapSource bmp) return;
            // 剪贴板里的截图先存成临时 PNG 再上传
            var dir = IOPath.Combine(IOPath.GetTempPath(), "LemonNote");
            Directory.CreateDirectory(dir);
            var path = IOPath.Combine(dir, "Pasted image " + DateTime.Now.ToString("yyyyMMddHHmmss") + ".png");
            var enc = new PngBitmapEncoder();
            enc.Frames.Add(BitmapFrame.Create(bmp));
            using (var fs = File.Create(path)) enc.Save(fs);
            AddImages(new List<string> { path });
        }
        catch (Exception ex) { Toast.Error(ex.Message); }
    }
}
