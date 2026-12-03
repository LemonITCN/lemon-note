using System.Windows;
using System.Windows.Controls;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 分享（网页版 components/page/ShareDialog.vue，接口 /api/pages/{id}/sharing*）：
/// 「邀请」按页面授予本系统用户角色（子页面继承），「发布到网页」管理匿名只读的公开链接（口令、有效期、含子页面、搜索引擎收录、重置、取消发布）。
/// 公开链接地址 = 服务器地址 + 接口给的 path；本地仓库没有服务器，只显示路径（托管后才有意义）。
/// </summary>
internal static class ShareDialog
{
    private static readonly string[] Roles = { "admin", "editor", "commenter", "viewer" };

    public static void Show(string ws, string pageId)
    {
        var store = Workspaces.Store(ws);
        var title = store.Page(pageId)?.DisplayTitle ?? L.T("common.untitled");
        var d = new Dialog(L.T("share.title"), 560);
        JObj? data = null;
        var tab = "invite";
        var busy = false;
        var body = new Border { MinHeight = 240 };
        var me = store.UserId;
        var seg = new Segmented(new[] { ("invite", L.T("share.invite")), ("publish", L.T("share.publish")) }, tab);
        seg.Changed += v => { tab = v; Render(); };
        d.SetBody(K.Col(14, K.Left(seg), body));
        d.HideFooter();
        string Base() => $"/api/pages/{pageId}/sharing";

        async Task Run(Func<Task<JObj>> fn)
        {
            if (busy) return;
            busy = true;
            try
            {
                var r = await fn();
                if (r.Has("users") || r.Has("public") || r.Has("space")) data = r;
                else data = await Api.Get(ws, Base());
            }
            catch (Exception e) { Toast.Error(e); }
            finally
            {
                busy = false;
                Render();
            }
        }

        void Render()
        {
            if (data == null)
            {
                body.Child = K.Center(K.Spin(18));
                return;
            }
            body.Child = tab == "invite" ? InviteTab() : PublishTab();
        }

        UIElement InviteTab()
        {
            var manage = data!.Bool("can_manage");
            var col = new StackPanel();
            var users = data.ArrOrEmpty("users").Objs().ToList();
            var direct = users.Where(u => !u.Bool("inherited")).ToList();
            var inherited = users.Where(u => u.Bool("inherited")).ToList();
            if (manage)
            {
                JObj? picked = null;
                var role = "editor";
                var query = new Field("", L.T("share.invitePh"));
                var pickedHost = new Border();
                var sugg = new StackPanel();
                var roleCombo = K.Combo(Roles.Select(r => (r, L.T("share.roles." + r))), role, v => role = v, 110);
                var inviteBtn = K.Primary(L.T("share.inviteBtn"), () =>
                {
                    if (picked == null) return;
                    var uid = picked.Str("id");
                    Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/users/{uid}", Json.O("role", role))));
                }, enabled: false);
                void ShowPick()
                {
                    if (picked == null)
                    {
                        pickedHost.Child = query;
                        inviteBtn.IsEnabled = false;
                        return;
                    }
                    var name = picked.Str("display_name");
                    var chip = K.Box(K.Row(6, DK.Avatar(name, 20), K.Text(name, 13.5), K.IconButton("close", L.T("common.remove"), () => { picked = null; ShowPick(); }, 12, 20)),
                        TK.Hover, 14, null, new Thickness(4, 2, 4, 2));
                    chip.HorizontalAlignment = HorizontalAlignment.Left;
                    pickedHost.Child = chip;
                    inviteBtn.IsEnabled = true;
                }
                query.Changed += q =>
                {
                    sugg.Children.Clear();
                    var s = q.Trim().ToLowerInvariant();
                    if (s.Length == 0) return;
                    var taken = new HashSet<string>(direct.Select(u => u.ObjOrEmpty("user").Str("id")));
                    foreach (var u in store.Users.Where(u => u.Str("id") != me && !taken.Contains(u.Str("id")) &&
                        (u.Str("display_name").ToLowerInvariant().Contains(s) || u.Str("username").ToLowerInvariant().Contains(s))).Take(8))
                    {
                        var uu = u;
                        sugg.Children.Add(DK.Row(K.Row(8, DK.Avatar(u.Str("display_name"), 22), K.Text(u.Str("display_name"), 13.5), K.Faint("@" + u.Str("username"))), () =>
                        {
                            picked = uu;
                            query.Text = "";
                            sugg.Children.Clear();
                            ShowPick();
                        }, 4));
                    }
                };
                ShowPick();
                Ui.Run(async () => await store.LoadUsers());
                col.Children.Add(K.Row(8, K.Grow(pickedHost), roleCombo, inviteBtn));
                col.Children.Add(sugg);
            }
            var list = new StackPanel { Margin = new Thickness(0, 10, 0, 0) };
            var space = data.ObjOrEmpty("space");
            var personal = space.Str("kind") == "personal";
            list.Children.Add(PersonRow(K.Height(K.Width(K.Box(K.Center(K.Icon("users", 15, TK.Text2)), TK.Hover, 13, null, null), 26), 26),
                personal ? L.T("share.personalSpace") : space.Str("name"),
                personal ? L.T("share.onlyYou") : L.T("share.spaceMembers", "n", space.Int("members")),
                K.Faint(L.T("share.spaceAccess"), 13)));
            foreach (var u in direct)
            {
                var user = u.ObjOrEmpty("user");
                var uid = user.Str("id");
                var isMe = uid == me;
                FrameworkElement right;
                if (manage)
                {
                    var c = K.Combo(Roles.Select(r => (r, L.T("share.roles." + r))), u.Str("role"), v => Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/users/{uid}", Json.O("role", v)))), 100);
                    right = c;
                }
                else right = K.Faint(L.T("share.roles." + u.Str("role")), 13);
                var remove = manage || isMe ? K.IconButton("close", isMe ? L.T("share.leave") : L.T("share.removeAccess"), () => Ui.Run(async () =>
                {
                    if (!isMe)
                    {
                        await Run(() => Api.Delete(ws, $"{Base()}/users/{uid}"));
                        return;
                    }
                    if (!Dialogs.Confirm(L.T("share.leave"), title, L.T("share.leave"), true)) return;
                    try
                    {
                        var r = await Api.Delete(ws, $"{Base()}/users/{uid}");
                        if (r.Bool("left"))
                        {
                            d.Accept();
                            await store.LoadSide();
                        }
                        else
                        {
                            data = r;
                            Render();
                        }
                    }
                    catch (Exception e) { Toast.Error(e); }
                }), 15, 26) : null;
                list.Children.Add(PersonRow(DK.Avatar(user.Str("display_name"), 26),
                    user.Str("display_name") + (isMe ? L.T("share.you") : ""), "@" + user.Str("username"), K.Row(4, right, remove)));
            }
            foreach (var u in inherited)
            {
                var user = u.ObjOrEmpty("user");
                var row = PersonRow(DK.Avatar(user.Str("display_name"), 26), user.Str("display_name"),
                    L.T("share.inheritedFrom", "page", u.Str("page_title").Length > 0 ? u.Str("page_title") : L.T("common.untitled")), K.Faint(L.T("share.roles." + u.Str("role")), 13));
                row.Opacity = 0.8;
                list.Children.Add(row);
            }
            col.Children.Add(list);
            if (!manage) col.Children.Add(K.Margin(DK.Note("lock", L.T("share.noManage"), TK.Hover), 0, 10, 0, 0));
            return col;
        }

        UIElement PublishTab()
        {
            var manage = data!.Bool("can_manage");
            var col = new StackPanel();
            var pub = data.Obj("public");
            if (!data.Bool("public_enabled", true))
            {
                col.Children.Add(DK.Note("lock", L.T("share.disabledByAdmin"), TK.Hover));
                return col;
            }
            if (pub == null)
            {
                col.Children.Add(K.Col(10,
                    K.Row(8, K.Icon("globe", 22, TK.Text2), K.Text(L.T("share.publishTitle"), 14.5, TK.Text, FontWeights.Medium), K.Info(L.T("share.publishTip"))),
                    manage ? K.Left(K.Primary(L.T("share.publishBtn"), () => Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/public", new JObj()))))) : null));
            }
            else
            {
                var link = PublicUrl(ws, pub.Str("path"));
                var expired = pub.Bool("expired");
                var live = K.Row(6, K.Dot(expired ? Theme.Text3 : Theme.Success, 8), K.Text(expired ? L.T("share.expired") : L.T("share.live"), 13, expired ? TK.Text3 : TK.Success));
                var linkBox = new TextBox { Text = link, IsReadOnly = true, FontSize = 13, VerticalContentAlignment = VerticalAlignment.Center, Height = 30 };
                linkBox.GotKeyboardFocus += (_, _) => linkBox.SelectAll();
                col.Children.Add(K.Row(8, live, manage ? K.Grow(linkBox) : K.Spacer(),
                    manage ? K.Button(L.T("share.copyLink"), () => { if (Clipboard2.SetText(link)) Toast.Success(L.T("common.copied")); }, "copy") : null,
                    manage && link.StartsWith("http", StringComparison.Ordinal) ? K.IconButton("external-link", L.T("common.open"), () => Shell.OpenUrl(link), 15, 28) : null));
                var opts = new StackPanel { Margin = new Thickness(0, 14, 0, 0) };
                ToggleSwitch Sw(bool on, Action<bool> set)
                {
                    var t = new ToggleSwitch(on) { IsEnabled = manage && !busy };
                    t.Changed += set;
                    return t;
                }
                opts.Children.Add(OptRow(L.T("share.includeChildren"), L.T("share.includeChildrenTip"),
                    Sw(pub.Bool("include_children"), v => Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/public", Json.O("include_children", v)))))));
                // 访问口令
                var pwHost = new Border();
                void PwView()
                {
                    var has = pub.Bool("has_password");
                    pwHost.Child = K.Row(8, K.Text(has ? L.T("share.passwordSet") : L.T("share.passwordNone"), 13, TK.Text2),
                        manage ? K.Button(has ? L.T("share.changePassword") : L.T("share.setPassword"), PwEdit, kind: BtnKind.Ghost) : null,
                        manage && has ? K.Button(L.T("common.remove"), () => Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/public", Json.O("password", "")))), kind: BtnKind.Ghost) : null);
                }
                void PwEdit()
                {
                    var pw = new PasswordField(L.T("share.passwordPh")) { Width = 170 };
                    void Save()
                    {
                        if (pw.Password.Length < 4)
                        {
                            Toast.Error(L.T("share.passwordShort"));
                            return;
                        }
                        var v = pw.Password;
                        Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/public", Json.O("password", v))));
                    }
                    pw.Submitted += Save;
                    pwHost.Child = K.Row(6, pw, K.Primary(L.T("common.save"), Save), K.Button(L.T("common.cancel"), PwView, kind: BtnKind.Ghost));
                    pw.FocusInput();
                }
                PwView();
                opts.Children.Add(OptRow(L.T("share.password"), L.T("share.passwordTip"), pwHost));
                // 有效期
                var exp = pub.Num("expires_at");
                var expItems = new List<(string, string)> { ("never", L.T("share.never")) };
                if (exp > 0) expItems.Add(("custom", Fmt.Date(exp, true)));
                expItems.AddRange(new[] { ("1", L.T("share.days", "n", 1)), ("7", L.T("share.days", "n", 7)), ("30", L.T("share.days", "n", 30)) });
                var expCombo = K.Combo(expItems, exp > 0 ? "custom" : "never", v =>
                {
                    if (v == "custom") return;
                    object? at = v == "never" ? null : (double)(DateTimeOffset.UtcNow.ToUnixTimeMilliseconds() + long.Parse(v) * 86400000L);
                    Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/public", Json.O("set_expiry", true, "expires_at", at))));
                }, 140);
                expCombo.IsEnabled = manage && !busy;
                opts.Children.Add(OptRow(L.T("share.expiry"), null, expCombo));
                opts.Children.Add(OptRow(L.T("share.allowIndex"), L.T("share.allowIndexTip"),
                    Sw(pub.Bool("allow_index"), v => Ui.Run(() => Run(() => Api.Put(ws, $"{Base()}/public", Json.O("allow_index", v)))))));
                col.Children.Add(opts);
                if (manage)
                    col.Children.Add(K.Margin(K.Row(8,
                        K.Button(L.T("share.rotate"), () =>
                        {
                            if (Dialogs.Confirm(L.T("share.rotate"), L.T("share.rotateTip"), L.T("share.rotate"), true))
                                Ui.Run(() => Run(() => Api.Post(ws, $"{Base()}/public/rotate")));
                        }, "refresh", BtnKind.Ghost),
                        K.Spacer(),
                        K.Button(L.T("share.unpublish"), () =>
                        {
                            if (Dialogs.Confirm(L.T("share.unpublish"), L.T("share.unpublishMsg"), L.T("share.unpublish"), true))
                                Ui.Run(() => Run(() => Api.Delete(ws, $"{Base()}/public")));
                        }, kind: BtnKind.Danger)), 0, 14, 0, 0));
            }
            foreach (var p in data.ArrOrEmpty("inherited_public").Objs())
                col.Children.Add(K.Margin(DK.Note("globe", L.T("share.inheritedPublic", "page", p.Str("page_title").Length > 0 ? p.Str("page_title") : L.T("common.untitled")), TK.Hover), 0, 10, 0, 0));
            return col;
        }

        Render();
        d.Loaded += (_, _) => Ui.Run(async () =>
        {
            try { data = await Api.Get(ws, Base()); }
            catch (Exception e)
            {
                d.ShowError(e);
                data = Json.O("users", new JArr(), "space", new JObj());
            }
            Render();
        });
        d.ShowModal();
    }

    private static FrameworkElement PersonRow(FrameworkElement avatar, string name, string sub, FrameworkElement right)
    {
        var r = K.Row(10, avatar, K.Grow(K.Col(1, K.Text(name, 13.5, TK.Text, FontWeights.Medium), K.Faint(sub, 12))), right);
        r.Margin = new Thickness(0, 5, 0, 5);
        return r;
    }

    private static FrameworkElement OptRow(string label, string? info, UIElement control)
    {
        var r = K.Row(8, K.Text(label, 13.5, TK.Text), info != null ? K.Info(info) : null, K.Spacer(), control);
        r.Margin = new Thickness(0, 6, 0, 6);
        r.MinHeight = 30;
        return r;
    }

    /// <summary>公开链接的完整地址：服务器工作区 = 服务器地址 + path；本地仓库托管后用托管服务器的地址；否则只给 path</summary>
    public static string PublicUrl(string ws, string path)
    {
        var w = Workspaces.Get(ws);
        var url = w?.IsServer == true ? w.Url : w?.Raw.Obj("remote")?.Str("url") ?? "";
        return url.Length > 0 ? url.TrimEnd('/') + path : path;
    }
}
