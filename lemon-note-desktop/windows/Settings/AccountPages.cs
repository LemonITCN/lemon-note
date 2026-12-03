using System.Text.RegularExpressions;
using System.Windows;
using System.Windows.Controls;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>我的账号、安全（口令、两步验证、恢复码、登录设备）、访问令牌（含 OAuth 已授权应用）——同网页版 AccountSection / SecuritySection / TokensSection</summary>
internal static class AccountPages
{
    // ================= 我的账号 =================

    public static FrameworkElement Account(string ws, SettingsScope sc)
    {
        var store = Workspaces.Store(ws);
        var me = store.Me;
        var isServer = Workspaces.Get(ws)?.IsServer == true;
        if (me == null)
        {
            return SK.Section(L.T("settings.profile"), null,
                K.Muted(isServer ? L.T("win.auth.needLogin") : L.T("win.settings.loading"), 14, true),
                isServer ? K.Left(K.Primary(L.T("login.submit"), () => LoginDialog.Show(ws))) : null);
        }
        var name = new Field(me.Str("display_name"));
        var email = new Field(me.Str("email"));
        var lang = new Segmented(new[] { ("zh-CN", "中文"), ("en", "English") }, me.Str("locale", "zh-CN"));
        var save = K.Primary(L.T("common.save"), () => Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Patch(ws, "/api/me", Json.O("display_name", name.Text.Trim(), "email", email.Text.Trim(), "locale", lang.Value));
                if (r.Obj("user") is { } u)
                {
                    store.Me = u;
                    store.SessionChanged.Notify();
                }
                Toast.Success(L.T("common.saved"));
                // 本地仓库只有一个「我」：显示名同时作为界面语言以外的个人资料；界面语言是客户端设置（外观与工作区页）
            }
            catch (Exception e) { Toast.Error(e); }
        }));
        var profile = SK.Section(L.T("settings.profile"), Workspaces.Get(ws)?.IsVault == true ? L.T("win.settings.localOwnerTip") : null,
            SK.Field(L.T("setup.username"), K.Text(me.Str("username"), 14, TK.Text2)),
            SK.Field(L.T("setup.displayName"), name),
            isServer ? SK.Field("Email", email) : null,
            isServer ? SK.Row(L.T("settings.language"), lang) : null,
            K.Left(save));
        if (!isServer) return profile;

        var oldPw = new PasswordField();
        var newPw = new PasswordField();
        var newPw2 = new PasswordField();
        var change = K.Button(L.T("settings.changePassword"), () => Ui.Run(async () =>
        {
            if (oldPw.Password.Length == 0 || newPw.Password.Length == 0) return;
            if (newPw.Password != newPw2.Password)
            {
                Toast.Error(L.T("setup.mismatch"));
                return;
            }
            try
            {
                await Api.Post(ws, "/api/me/password", Json.O("old_password", oldPw.Password, "new_password", newPw.Password));
                oldPw.Password = newPw.Password = newPw2.Password = "";
                Toast.Success(L.T("common.saved"));
            }
            catch (Exception e) { Toast.Error(e); }
        }));
        var pw = SK.Section(L.T("settings.changePassword"), null,
            SK.Field(L.T("settings.oldPassword"), oldPw),
            SK.Field(L.T("settings.newPassword"), newPw),
            SK.Field(L.T("setup.password2"), newPw2),
            K.Left(change));
        return K.Col(0, profile, pw);
    }

    // ================= 安全 =================

    public static FrameworkElement Security(string ws, SettingsScope sc)
    {
        var store = Workspaces.Store(ws);
        var tfa = new Region(() =>
        {
            var on = store.Me?.Bool("totp_enabled") == true;
            var acts = on
                ? K.Row(8, K.Button(L.T("settings.recoveryCodes"), () => RegenCodes(ws)), K.Button(L.T("settings.disable"), () => DisableTotp(ws, store), kind: BtnKind.Ghost))
                : K.Row(8, K.Primary(L.T("settings.enable"), () => EnableTotp(ws, store)));
            return SK.Row(on ? L.T("settings.twoFactorOn") : L.T("settings.twoFactorOff"), acts);
        }).On(store.SessionChanged);
        sc.OnDispose(() => store.SessionChanged.Unwatch(tfa));

        var sessions = new StackPanel();
        var devices = new StackPanel();
        async Task LoadSessions()
        {
            try
            {
                var r = await Api.Get(ws, "/api/me/sessions");
                if (sc.Disposed) return;
                sessions.Children.Clear();
                foreach (var x in r.ArrOrEmpty("sessions").Objs())
                {
                    var id = x.Str("id");
                    var label = K.Row(8, K.Text(UaLabel(x.Str("ua")), 14, TK.Text), x.Bool("current") ? SK.Tag(L.T("settings.current"), TK.Accent) : null);
                    var info = K.Col(2, label, K.Text(x.Str("ip") + " · " + Fmt.Relative(x.Num("last_seen_at")), 12.5, TK.Text3));
                    sessions.Children.Add(SK.ItemRow(info, x.Bool("current") ? null : K.Button(L.T("settings.revoke"), () => Ui.Run(async () =>
                    {
                        try
                        {
                            await Api.Delete(ws, "/api/me/sessions/" + id);
                            await LoadSessions();
                        }
                        catch (Exception e) { Toast.Error(e); }
                    }), kind: BtnKind.Ghost)));
                }
                // 客户端的设备令牌（§8.1：名称「<主机名> 上的 Lemon Note」，60 天未用过期）也在这里列出、可撤销
                devices.Children.Clear();
                try
                {
                    var t = await Api.Get(ws, "/api/me/tokens");
                    foreach (var d in t.ArrOrEmpty("tokens").Objs().Where(x => x.Str("kind") == "device"))
                    {
                        var id = d.Str("id");
                        var info = K.Col(2, K.Text(d.Str("name"), 14, TK.Text), K.Text(d.Num("last_used_at") > 0 ? Fmt.Relative(d.Num("last_used_at")) : L.T("settings.neverUsed"), 12.5, TK.Text3));
                        devices.Children.Add(SK.ItemRow(info, K.Button(L.T("settings.revoke"), () => Ui.Run(async () =>
                        {
                            if (!Dialogs.Confirm(L.T("settings.revoke"), d.Str("name"), L.T("settings.revoke"), true)) return;
                            try
                            {
                                await Api.Delete(ws, "/api/me/tokens/" + id);
                                await LoadSessions();
                            }
                            catch (Exception e) { Toast.Error(e); }
                        }), kind: BtnKind.Ghost)));
                    }
                }
                catch { }
            }
            catch (Exception e) { sessions.Children.Add(K.Error(Errors.Text(e))); }
        }
        Ui.Run(LoadSessions);
        var revokeOthers = K.Button(L.T("settings.revokeOthers"), () => Ui.Run(async () =>
        {
            try
            {
                await Api.Post(ws, "/api/me/sessions/revoke-others");
                await LoadSessions();
            }
            catch (Exception e) { Toast.Error(e); }
        }));
        return K.Col(0,
            SK.Section(L.T("settings.twoFactor"), L.T("settings.twoFactorTip"), tfa),
            SK.Section(L.T("settings.sessions"), null, sessions, K.Left(revokeOthers)),
            SK.Section(L.T("win.settings.devices"), L.T("win.settings.devicesTip"), devices));
    }

    /// <summary>浏览器标识 → 「Chrome · Windows」（同网页版 uaLabel；客户端的设备直接显示名称里带的主机名）</summary>
    private static string UaLabel(string ua)
    {
        if (ua.IndexOf("Lemon Note", StringComparison.OrdinalIgnoreCase) >= 0 || ua.StartsWith("lemon-note", StringComparison.OrdinalIgnoreCase)) return ua;
        var b = Regex.IsMatch(ua, "Edg/") ? "Edge" : Regex.IsMatch(ua, "Chrome/") ? "Chrome" : Regex.IsMatch(ua, "Firefox/") ? "Firefox" : Regex.IsMatch(ua, "Safari/") ? "Safari" : "Browser";
        var o = ua.Contains("Windows") ? "Windows" : ua.Contains("Mac OS X") ? (Regex.IsMatch(ua, "iPhone|iPad") ? "iOS" : "macOS") : ua.Contains("Android") ? "Android" : ua.Contains("Linux") ? "Linux" : "";
        return o.Length > 0 ? b + " · " + o : b;
    }

    /// <summary>开启两步验证：口令 → 扫码（qr.encode 原生绘制）+ 输入 6 位码 → 显示恢复码</summary>
    private static void EnableTotp(string ws, WsStore store)
    {
        var pw = SK.PromptPassword(L.T("settings.twoFactor"), L.T("settings.oldPassword"));
        if (pw == null) return;
        Ui.Run(async () =>
        {
            JObj setup;
            try { setup = await Api.Post(ws, "/api/me/totp/setup", Json.O("password", pw)); }
            catch (Exception e)
            {
                Toast.Error(e);
                return;
            }
            var qr = await SK.QrOf(setup.Str("url"));
            var d = new Dialog(L.T("settings.twoFactor"), 420);
            var code = new Field("", L.T("settings.enterCode"), mono: true);
            async Task Submit()
            {
                d.ClearError();
                try
                {
                    var r = await Api.Post(ws, "/api/me/totp/enable", Json.O("code", code.Text.Trim()));
                    if (store.Me != null) store.Me["totp_enabled"] = true;
                    store.SessionChanged.Notify();
                    d.Accept();
                    ShowCodes(r.Strs("recovery_codes"));
                }
                catch (Exception e) { d.ShowError(e); }
            }
            code.Submitted += () => Ui.Run(Submit);
            d.SetBody(K.Col(10, K.Text(L.T("settings.scanQr"), 13.5, TK.Text2, wrap: true), qr != null ? (UIElement)SK.Qr(qr, 200)! : null,
                SK.Copyable(setup.Str("secret")), SK.Field(L.T("settings.enterCode"), code)));
            d.AddButton(L.T("common.cancel"), d.Cancel);
            d.AddButton(L.T("settings.enable"), () => Ui.Run(Submit), BtnKind.Primary);
            d.Loaded += (_, _) => code.FocusInput();
            d.ShowModal();
        });
    }

    private static void DisableTotp(string ws, WsStore store)
    {
        var d = new Dialog(L.T("settings.twoFactor"), 400);
        var pw = new PasswordField(L.T("settings.oldPassword"));
        var code = new Field("", L.T("settings.enterCode"), mono: true);
        d.SetBody(K.Col(10, SK.Field(L.T("settings.oldPassword"), pw), SK.Field(L.T("settings.enterCode"), code)));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("settings.disable"), () => Ui.Run(async () =>
        {
            d.ClearError();
            try
            {
                await Api.Post(ws, "/api/me/totp/disable", Json.O("password", pw.Password, "code", code.Text.Trim()));
                if (store.Me != null) store.Me["totp_enabled"] = false;
                store.SessionChanged.Notify();
                d.Accept();
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Danger);
        d.Loaded += (_, _) => pw.FocusInput();
        d.ShowModal();
    }

    private static void RegenCodes(string ws)
    {
        var pw = SK.PromptPassword(L.T("settings.recoveryCodes"), L.T("settings.oldPassword"));
        if (pw == null) return;
        Ui.Run(async () =>
        {
            try { ShowCodes((await Api.Post(ws, "/api/me/recovery-codes", Json.O("password", pw))).Strs("recovery_codes")); }
            catch (Exception e) { Toast.Error(e); }
        });
    }

    internal static void ShowCodes(List<string> codes)
    {
        var d = new Dialog(L.T("settings.recoveryCodes"), 440);
        var grid = new UniformGridPanel(2);
        foreach (var c in codes) grid.Children.Add(K.Margin(K.Text(c, 14, TK.Text, mono: true), 4, 3, 4, 3));
        var text = string.Join("\n", codes);
        d.SetBody(K.Col(10, K.Text(L.T("settings.recoveryTip"), 13.5, TK.Text2, wrap: true), K.Box(grid, TK.CodeBg, 6, null, new Thickness(12, 8, 12, 8))));
        d.AddButton(L.T("common.copy"), () => { if (Clipboard2.SetText(text)) Toast.Success(L.T("common.copied")); }, icon: "copy");
        d.AddButton(L.T("common.done"), d.Accept, BtnKind.Primary);
        d.ShowModal();
    }

    // ================= 访问令牌 =================

    public static FrameworkElement Tokens(string ws, SettingsScope sc)
    {
        var w = Workspaces.Get(ws);
        var mcpUrl = (w?.Url ?? "").TrimEnd('/') + "/mcp";
        var oauthCmd = "claude mcp add --transport http lemon-note " + mcpUrl;
        var list = new StackPanel();
        var grants = new StackPanel();
        var store = Workspaces.Store(ws);
        string SpaceName(string id) => store.Spaces.FirstOrDefault(s => s.Space.Str("id") == id).Space?.Str("name") ?? id;

        async Task Load()
        {
            try
            {
                var r = await Api.Get(ws, "/api/me/tokens");
                if (sc.Disposed) return;
                list.Children.Clear();
                foreach (var x in r.ArrOrEmpty("tokens").Objs().Where(x => x.Str("kind") != "device"))
                {
                    var id = x.Str("id");
                    var nm = x.Str("name");
                    var spaces = x.Strs("spaces");
                    var meta = x.Str("prefix") + "… · " + (spaces.Count > 0 ? string.Join("、", spaces.Select(SpaceName)) : L.T("settings.allSpaces")) + " · " +
                               (x.Num("last_used_at") > 0 ? Fmt.Relative(x.Num("last_used_at")) : L.T("settings.neverUsed"));
                    var info = K.Col(2, K.Row(8, K.Text(nm, 14, TK.Text, FontWeights.Medium), SK.Tag(x.Bool("write") ? L.T("settings.readWrite") : L.T("settings.readOnly"))), K.Text(meta, 12.5, TK.Text3));
                    var g = new Grid();
                    g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                    g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                    g.Children.Add(info);
                    var rv = K.Button(L.T("settings.revoke"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.Confirm(L.T("settings.revoke"), nm, L.T("settings.revoke"), true)) return;
                        try
                        {
                            await Api.Delete(ws, "/api/me/tokens/" + id);
                            await Load();
                        }
                        catch (Exception e) { Toast.Error(e); }
                    }), kind: BtnKind.Ghost);
                    Grid.SetColumn(rv, 1);
                    g.Children.Add(rv);
                    list.Children.Add(K.Margin(SK.Card(g), 0, 0, 0, 6));
                }
            }
            catch (Exception e) { list.Children.Add(K.Error(Errors.Text(e))); }
        }

        async Task LoadGrants()
        {
            try
            {
                var r = await Api.Get(ws, "/api/me/oauth-grants");
                if (sc.Disposed) return;
                grants.Children.Clear();
                var items = r.ArrOrEmpty("grants").Objs().ToList();
                if (items.Count == 0) grants.Children.Add(K.Text(L.T("oauth.noGrants"), 13, TK.Text3));
                foreach (var gr in items)
                {
                    var cid = gr.Str("client_id");
                    var meta = (gr.Num("spaces") > 0 ? L.T("oauth.someSpaces", "n", gr.Num("spaces")) : L.T("settings.allSpaces")) + " · " + Fmt.Relative(gr.Num("last_used"));
                    var info = K.Col(2, K.Row(8, K.Text(gr.Str("name"), 14, TK.Text, FontWeights.Medium), SK.Tag(gr.Bool("write") ? L.T("settings.readWrite") : L.T("settings.readOnly"))), K.Text(meta, 12.5, TK.Text3));
                    var g = new Grid();
                    g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                    g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                    g.Children.Add(info);
                    var rv = K.Button(L.T("oauth.revoke"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.Confirm(L.T("oauth.revoke"), gr.Str("name"), L.T("oauth.revoke"), true)) return;
                        try
                        {
                            await Api.Delete(ws, "/api/me/oauth-grants/" + Uri.EscapeDataString(cid));
                            await LoadGrants();
                        }
                        catch (Exception e) { Toast.Error(e); }
                    }), kind: BtnKind.Ghost);
                    Grid.SetColumn(rv, 1);
                    g.Children.Add(rv);
                    grants.Children.Add(K.Margin(SK.Card(g), 0, 0, 0, 6));
                }
            }
            catch { }
        }

        Ui.Run(Load);
        Ui.Run(LoadGrants);
        var create = K.Primary(L.T("settings.newToken"), () => NewToken(ws, mcpUrl, () => Ui.Run(Load)), "plus");
        return K.Col(0,
            SK.Section(L.T("settings.tokens"), L.T("settings.mcpTip"),
                SK.Copyable(mcpUrl, "MCP"), SK.Copyable(oauthCmd, "Claude Code"), list, K.Left(create)),
            SK.Section(L.T("oauth.grants"), L.T("oauth.grantsTip"), grants));
    }

    private static void NewToken(string ws, string mcpUrl, Action reload)
    {
        var d = new Dialog(L.T("settings.newToken"), 520);
        var name = new Field("", "Claude Code");
        var write = new ToggleSwitch(false);
        var store = Workspaces.Store(ws);
        var checks = store.Spaces.Select(s => (Id: s.Space.Str("id"), Box: K.Check(s.Space.Str("name"), false))).ToList();
        var form = K.Col(12, SK.Field(L.T("settings.tokenName"), name), SK.Row(L.T("settings.tokenWrite"), write),
            SK.Field(L.T("settings.tokenSpaces"), K.Col(4, checks.Select(c => (UIElement?)c.Box))));
        d.SetBody(form);
        Btn? createBtn = null;
        d.AddButton(L.T("common.cancel"), d.Cancel);
        createBtn = d.AddButton(L.T("common.create"), () => Ui.Run(async () =>
        {
            if (name.Text.Trim().Length == 0) return;
            d.ClearError();
            try
            {
                var r = await Api.Post(ws, "/api/me/tokens", Json.O("name", name.Text.Trim(), "write", write.IsOn,
                    "spaces", Json.A(checks.Where(c => c.Box.IsChecked == true).Select(c => c.Id))));
                var token = r.Str("token");
                var cmd = $"claude mcp add --transport http lemon-note {mcpUrl} --header \"Authorization: Bearer {token}\"";
                d.SetBody(K.Col(10, K.Text(L.T("settings.tokenCreated"), 13.5, TK.Warning, wrap: true), SK.Copyable(token), SK.Copyable(cmd, "Claude Code")));
                d.Footer.Children.Clear();
                d.AddButton(L.T("common.done"), d.Accept, BtnKind.Primary);
                reload();
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Primary);
        d.Loaded += (_, _) => name.FocusInput();
        d.ShowModal();
    }
}

/// <summary>等宽格子（恢复码两列排）</summary>
internal sealed class UniformGridPanel : Panel
{
    private readonly int columns;

    public UniformGridPanel(int columns) { this.columns = Math.Max(1, columns); }

    protected override Size MeasureOverride(Size available)
    {
        double w = 0, h = 0;
        foreach (UIElement c in InternalChildren)
        {
            c.Measure(new Size(double.PositiveInfinity, double.PositiveInfinity));
            w = Math.Max(w, c.DesiredSize.Width);
            h = Math.Max(h, c.DesiredSize.Height);
        }
        var rows = (InternalChildren.Count + columns - 1) / columns;
        return new Size(w * columns, h * rows);
    }

    protected override Size ArrangeOverride(Size final)
    {
        if (InternalChildren.Count == 0) return final;
        var cw = final.Width / columns;
        var h = InternalChildren.Cast<UIElement>().Max(c => c.DesiredSize.Height);
        for (var i = 0; i < InternalChildren.Count; i++) InternalChildren[i].Arrange(new Rect(i % columns * cw, i / columns * h, cw, h));
        return final;
    }
}
