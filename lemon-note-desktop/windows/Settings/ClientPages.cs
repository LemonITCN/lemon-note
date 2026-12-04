using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>客户端设置（§14.7，client.json）：外观、编辑器、快捷键、关闭窗口与启动、语言、关于（在线升级、诊断）</summary>
internal static class ClientPages
{
    private static void Save(JObj patch) => Ui.Run(async () =>
    {
        try { await Settings.Set(patch); }
        catch (Exception e) { Toast.Error(e); }
    });

    // ================= 外观 =================

    public static FrameworkElement Appearance(SettingsScope sc)
    {
        var a = Settings.Appearance;
        var theme = new Segmented(new[] { ("system", L.T("settings.themeSystem")), ("light", L.T("settings.themeLight")), ("dark", L.T("settings.themeDark")) }, Settings.ThemeMode);
        theme.Changed += v => AppHost.SetTheme(v);
        var accents = new WrapPanel();
        foreach (var name in Theme.AccentNames)
        {
            var n = name;
            var sw = new Border { Width = 22, Height = 22, CornerRadius = new CornerRadius(11), Background = Theme.BrushOf(Theme.AccentPreview(n)), BorderThickness = new Thickness(Settings.Accent == n ? 3 : 0) };
            sw.SetResourceReference(Border.BorderBrushProperty, TK.Bg);
            var b = new Btn { Width = 32, Height = 32, CornerRadius = new CornerRadius(16), Child = K.Center(sw), NormalKey = Settings.Accent == n ? TK.BorderStrong : null };
            b.UpdateLook();
            K.Tip(b, L.T("win.settings.accent." + n));
            b.Click += () =>
            {
                AppHost.SetAppearance(Json.O("accent", n));
                SettingsWindow.Current?.Reload();
            };
            accents.Children.Add(b);
        }
        var density = new Segmented(new[] { ("compact", L.T("settings.densityCompact")), ("comfortable", L.T("settings.densityDefault")), ("spacious", L.T("settings.densityComfortable")) }, Settings.Density);
        density.Changed += v => AppHost.SetAppearance(Json.O("density", v));
        var font = new Segmented(new[] { ("default", L.T("page.fontDefault")), ("serif", L.T("page.fontSerif")), ("mono", L.T("page.fontMono")) }, Settings.ContentFont);
        font.Changed += v => AppHost.SetAppearance(Json.O("font", v));
        var size = K.Combo(new[] { ("14", "14"), ("15", "15"), ("16", "16 · " + L.T("win.settings.fontSizeDefault")), ("17", "17"), ("18", "18"), ("20", "20") }, Json.FormatNumber(Settings.ContentFontSize), v => AppHost.SetAppearance(Json.O("font_size", double.TryParse(v, out var n) ? n : 16)), 120);
        var zoom = K.Combo(new[] { ("0.8", "80%"), ("0.9", "90%"), ("1", "100%"), ("1.1", "110%"), ("1.25", "125%"), ("1.5", "150%") }, Json.FormatNumber(Settings.Zoom), v => AppHost.SetAppearance(Json.O("zoom", double.TryParse(v, System.Globalization.NumberStyles.Float, System.Globalization.CultureInfo.InvariantCulture, out var n) ? n : 1)), 120);
        var lang = K.Combo(new[] { ("zh-CN", "简体中文"), ("en", "English") }, L.Lang, AppHost.SetLanguage, 140);
        return K.Col(0,
            SK.Section(L.T("settings.theme"), null,
                SK.Row(L.T("settings.theme"), theme),
                SK.Row(L.T("settings.accent"), accents),
                SK.Row(L.T("settings.density"), density, L.T("win.settings.densityTip")),
                SK.Row(L.T("win.settings.reduceMotion"), SK.Switch(a.Bool("reduce_motion"), v => AppHost.SetAppearance(Json.O("reduce_motion", v))), L.T("win.settings.reduceMotionTip")),
                SK.Row(L.T("win.settings.zoom"), zoom, L.T("win.settings.zoomTip"))),
            SK.Section(L.T("settings.font"), null,
                SK.Row(L.T("settings.font"), font),
                SK.Row(L.T("win.settings.fontSize"), size)),
            SK.Section(L.T("settings.language"), null,
                SK.Row(L.T("settings.language"), lang)));
    }

    // ================= 编辑器 =================

    public static FrameworkElement Editor(SettingsScope sc)
    {
        FrameworkElement Toggle(string key, string label, bool def, string? info = null) =>
            SK.Row(L.T(label), SK.Switch(Settings.Editor.Bool(key, def), v => Save(Json.O("editor", Json.O(key, v)))), info != null ? L.T(info) : null);
        var startup = K.Combo(new[] { ("last", L.T("win.settings.startupLast")), ("daily", L.T("win.daily.today")), ("page", L.T("win.settings.startupPage")) }, Settings.StartupOpen, v => Save(Json.O("startup_open", Settings.StartupOpenValue(v))), 180);
        var close = K.Combo(new[] { ("quit", L.T("win.settings.closeQuit")), ("tray", L.T("win.settings.closeTray")) }, Settings.CloseAction, v => Save(Json.O("close_action", v)), 180);
        var page = new Field(Settings.StartupPage.Page, L.T("win.settings.startupPagePh")) { Width = 260 };
        page.Box.LostKeyboardFocus += (_, _) => Save(Json.O("startup_page", page.Text.Trim().Length > 0 ? Workspaces.ActiveId + ":" + page.Text.Trim() : ""));
        return K.Col(0,
            SK.Section(L.T("win.settings.editor"), null,
                Toggle("spellcheck", "win.settings.spellcheck", true, "win.settings.spellcheckTip"),
                Toggle("auto_pair", "win.settings.autoPair", true, "win.settings.autoPairTip"),
                Toggle("smart_lists", "win.settings.smartLists", true, "win.settings.smartListsTip"),
                Toggle("tab_indent", "win.settings.tabIndent", true),
                Toggle("show_block_handles", "win.settings.showHandles", true),
                Toggle("default_full_width", "win.settings.defaultFullWidth", false)),
            SK.Section(L.T("win.settings.window"), null,
                SK.Row(L.T("win.settings.closeAction"), close, L.T("win.settings.closeActionTip")),
                SK.Row(L.T("win.settings.startup"), startup),
                SK.Row(L.T("win.settings.startupPage"), page)));
    }

    // ================= 快捷键（§13.5：命令表、录制、冲突检测、恢复默认） =================

    public static FrameworkElement Shortcuts(SettingsWindow win, SettingsScope sc)
    {
        var search = new Field("", L.T("common.search"));
        var list = new StackPanel();
        void Render()
        {
            list.Children.Clear();
            var bindings = AppCommands.Bindings();
            foreach (var group in AppCommands.All.Where(c => Fuzzy.Score(search.Text, c.Name + " " + c.Id) > 0).GroupBy(c => c.Category))
            {
                list.Children.Add(K.Margin(K.Text(L.Has("win.cmd.cat." + group.Key) ? L.T("win.cmd.cat." + group.Key) : group.Key, 12.5, TK.Text3, FontWeights.Medium), 0, 12, 0, 4));
                foreach (var c in group)
                {
                    var cmd = c;
                    var conflicts = c.Gesture.Length > 0 ? Shortcut.Conflicts(bindings, c.Id, c.Gesture) : new List<string>();
                    var key = K.Badge(c.Gesture.Length > 0 ? c.Gesture : L.T("win.settings.noShortcut"), conflicts.Count > 0 ? TK.Danger : TK.Text2);
                    var edit = K.IconButton("edit", L.T("win.settings.recordShortcut"), () => Record(win, cmd, Render), 14, 26);
                    var reset = Settings.Shortcuts.Has(c.Id) ? K.IconButton("undo", L.T("common.reset"), () =>
                    {
                        var s = Settings.Shortcuts.Clone();
                        s.Remove(cmd.Id);
                        Settings.Data["shortcuts"] = s;
                        Save(Json.O("shortcuts", Json.O(cmd.Id, null)));
                        Render();
                    }, 14, 26) : null;
                    var clear = c.Gesture.Length > 0 ? K.IconButton("close", L.T("win.settings.clearShortcut"), () =>
                    {
                        Save(Json.O("shortcuts", Json.O(cmd.Id, "")));
                        Render();
                    }, 14, 26) : null;
                    var info = K.Col(1, K.Text(c.Name, 14), conflicts.Count > 0 ? K.Text(L.T("win.settings.conflict", "cmd", string.Join("、", conflicts.Select(id => AppCommands.Get(id)?.Name ?? id))), 12, TK.Danger) : null);
                    list.Children.Add(SK.ItemRow(info, key, edit, clear, reset));
                }
            }
        }
        search.Changed += _ => Render();
        Render();
        AppCommands.Changed.Watch(list, Render);
        return K.Col(10, K.Row(8, K.Width(search, 280), K.Spacer(), K.Button(L.T("win.settings.resetAll"), () =>
        {
            if (!Dialogs.Confirm(L.T("win.settings.resetAll"), L.T("win.settings.resetAllMsg"))) return;
            var patch = new JObj();
            foreach (var k in Settings.Shortcuts.Keys) patch[k] = null;
            Settings.Data["shortcuts"] = new JObj();
            Save(Json.O("shortcuts", patch));
            Render();
        })), list);
    }

    private static void Record(SettingsWindow win, AppCommand cmd, Action done)
    {
        var d = new Dialog(L.T("win.settings.recordShortcut"), 420);
        var shown = K.Text(L.T("win.settings.pressKeys"), 18, TK.Text, FontWeights.SemiBold);
        shown.HorizontalAlignment = HorizontalAlignment.Center;
        var warn = K.Text("", 12.5, TK.Danger, wrap: true);
        var gesture = "";
        d.SetBody(K.Col(10, K.Text(cmd.Name, 13.5, TK.Text2), K.Box(shown, TK.BgSoft, 6, TK.Border, new Thickness(16)), warn));
        d.PreviewKeyDown += (_, e) =>
        {
            if (e.Key == Key.Escape) return;
            var g = AppCommands.GestureOf(e);
            if (g.Length == 0) return;
            e.Handled = true;
            gesture = g;
            shown.Text = g;
            var c = Shortcut.Conflicts(AppCommands.Bindings(), cmd.Id, g);
            warn.Text = c.Count > 0 ? L.T("win.settings.conflict", "cmd", string.Join("、", c.Select(id => AppCommands.Get(id)?.Name ?? id))) : "";
        };
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("common.save"), () =>
        {
            if (gesture.Length == 0) return;
            Save(Json.O("shortcuts", Json.O(cmd.Id, gesture)));
            d.Accept();
        }, BtnKind.Primary);
        d.ShowModal();
        done();
    }

    // ================= 关于：版本、在线升级（Lemi §11.4）、诊断 =================

    public static FrameworkElement About(SettingsScope sc)
    {
        var region = new Region(() => BuildAbout());
        Updates.Changed.Watch(region, region.Invalidate);
        sc.OnDispose(() => Updates.Changed.Unwatch(region));
        if (Settings.CheckUpdate) Ui.Run(() => Updates.Check(false));
        var counters = new TextBlock { FontSize = 12.5, TextWrapping = TextWrapping.Wrap };
        counters.SetResourceReference(TextBlock.ForegroundProperty, TK.Text2);
        void Count()
        {
            var snap = ResourceCounter.Snapshot();
            counters.Text = string.Join("   ", snap.Where(kv => kv.Value != 0).Select(kv => (L.Has("win.res." + kv.Key) ? L.T("win.res." + kv.Key) : kv.Key) + " " + (kv.Key == "bitmap_bytes" ? Fmt.Bytes(kv.Value) : kv.Value.ToString())));
        }
        Count();
        sc.Every(2000, Count);
        return K.Col(0,
            region,
            SK.Section(L.T("win.about.diagnostics"), L.T("win.about.diagnosticsTip"),
                counters,
                K.Row(8, K.Button(L.T("win.about.diagnostics"), Diagnostics.Show, "terminal"), K.Button(L.T("win.about.openDataDir"), () => Shell.Open(Core.DataDir), "folder"))));
    }

    private static UIElement BuildAbout()
    {
        var last = Updates.Last;
        var rows = new List<UIElement?>
        {
            SK.Row(L.T("win.about.version"), K.Text(AppInfo.Version, 14)),
            SK.Row(L.T("win.about.coreVersion"), K.Text(Core.Version.Length > 0 ? Core.Version : "-", 14)),
            SK.Row(L.T("win.about.dataDir"), K.Selectable(Core.DataDir, 12.5, TK.Text2, mono: true)),
            SK.Row(L.T("win.settings.checkUpdate"), SK.Switch(Settings.CheckUpdate, v => Save(Json.O("check_update", v))), L.T("win.settings.checkUpdateTip")),
        };
        var actions = new Flex { Horizontal = true, Spacing = 8 };
        actions.Children.Add(K.Button(Updates.Checking ? L.T("win.update.checking") : L.T("win.update.check"), () => Ui.Run(() => Updates.Check(true)), "refresh", enabled: !Updates.Checking));
        if (Updates.CheckError.Length > 0) rows.Add(K.Error(L.T("win.update.checkFailed", "error", Updates.CheckError)));
        if (last != null)
        {
            if (Updates.Newer)
            {
                rows.Add(K.Text(L.T("win.update.available", "version", Updates.Latest) + (last.Num("published_at") > 0 ? " · " + Fmt.Date(last.Num("published_at")) : ""), 14, TK.Accent, FontWeights.SemiBold));
                if (last.Str("notes").Length > 0) rows.Add(K.Box(K.Text(last.Str("notes").Length > 2000 ? last.Str("notes").Substring(0, 2000) + "…" : last.Str("notes"), 13, TK.Text2, wrap: true), TK.BgSoft, 6, null, new Thickness(12)));
                if (last.Str("url").Length > 0) actions.Children.Add(K.Button(L.T("win.update.viewInBrowser"), () => Shell.OpenUrl(last.Str("url")), "external-link"));
                if (!last.Bool("can_install", true)) rows.Add(K.Faint(last.Str("reason")));
                else if (Updates.DownloadedPath.Length > 0) actions.Children.Add(K.Primary(L.T("win.update.installRestart"), () => Ui.Run(Updates.Apply)));
                else if (Updates.Downloading)
                {
                    var pb = new ProgressBar { Width = 200, Maximum = Math.Max(1, Updates.Total), Value = Updates.Done };
                    actions.Children.Add(pb);
                    actions.Children.Add(K.Button(L.T("common.cancel"), Updates.Cancel));
                }
                else actions.Children.Add(K.Primary(L.T("io.download"), () => Ui.Run(Updates.Download)));
                if (Updates.BadSignature) rows.Add(DK.Note("warning", L.T("win.update.badSignature"), TK.DangerSoft, TK.Danger));
                if (Updates.DownloadError.Length > 0) rows.Add(K.Error(Updates.DownloadError));
            }
            else if (last.Num("checked_at") > 0) rows.Add(K.Faint(L.T("win.update.latest") + " · " + Fmt.Relative(last.Num("checked_at"))));
        }
        rows.Add(actions);
        return SK.Section(L.T("win.settings.about"), null, rows.ToArray());
    }
}
