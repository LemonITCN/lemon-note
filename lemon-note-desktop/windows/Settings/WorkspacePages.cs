using System.Windows;
using System.Windows.Controls;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 工作区相关设置：文件与链接（§6.7 仓库设置，Obsidian 对应项）、日记与模板（§13.6）、智能体指令、模型（本地仓库的本机所有者即管理员，§7.6）、
/// 工作区列表、同步（§8.3）、本机 MCP（§7.7）、空间与成员。
/// </summary>
internal static class WorkspacePages
{
    private static FrameworkElement Loading(Func<Task<FrameworkElement>> build)
    {
        var host = new Border { Child = K.Spin(18) };
        Ui.Run(async () =>
        {
            try { host.Child = await build(); }
            catch (CoreError e) when (e.Code == "not_implemented") { host.Child = K.Faint(L.T("win.dlg.coreNotReady"), 13.5, true); }
            catch (Exception e) { host.Child = K.Error(Errors.Text(e)); }
        });
        return host;
    }

    // ================= 文件与链接（vault.settings.get / set） =================

    public static FrameworkElement Files(string ws, SettingsScope sc) => Loading(async () =>
    {
        var r = await Core.Obj("vault.settings.get", Json.O("ws", ws));
        var s = r.Obj("settings") ?? r;
        void Set(string key, object? value) => Ui.Run(async () =>
        {
            try { await Core.Call("vault.settings.set", Json.O("ws", ws, key, value)); }
            catch (Exception e) { Toast.Error(e); }
        });
        ComboBox C(string key, string def, params (string, string)[] opts) => K.Combo(opts.Select(o => (o.Item1, L.T(o.Item2))), s.Str(key, def), v => Set(key, v), 200);
        var excluded = SK.Area(string.Join("\n", s.Strs("excluded")), 4);
        excluded.LostKeyboardFocus += (_, _) => Set("excluded", Json.A(excluded.Text.Split('\n').Select(x => x.Trim()).Where(x => x.Length > 0)));
        var conflicts = Loading(async () => await Conflicts(ws));
        return K.Col(0,
            SK.Section(L.T("win.vault.links"), null,
                SK.Row(L.T("win.vault.linkStyle"), C("link_style", "wikilink", ("wikilink", "win.vault.wikilink"), ("markdown", "win.vault.mdlink")), L.T("win.vault.linkStyleTip")),
                SK.Row(L.T("win.vault.linkPath"), C("link_path", "shortest", ("shortest", "win.vault.shortest"), ("relative", "win.vault.relative"), ("absolute", "win.vault.absolute")), L.T("win.vault.linkPathTip")),
                SK.Row(L.T("win.vault.updateLinks"), SK.Switch(s.Bool("update_links_on_rename", true), v => Set("update_links_on_rename", v)), L.T("win.vault.updateLinksTip"))),
            SK.Section(L.T("win.vault.files"), null,
                SK.Row(L.T("win.vault.folderNote"), C("folder_note", "sibling", ("sibling", "win.vault.sibling"), ("inside", "win.vault.inside")), L.T("win.vault.folderNoteTip")),
                SK.Row(L.T("win.vault.newNote"), C("new_note_location", "current", ("current", "win.vault.newCurrent"), ("root", "win.vault.newRoot"), ("folder", "win.vault.newFolder"))),
                SK.Row(L.T("win.vault.newNoteFolder"), SK.Text(s.Str("new_note_folder"), v => Set("new_note_folder", v), "", 200)),
                SK.Row(L.T("win.vault.deleteTo"), C("delete_to", "system_trash", ("system_trash", "win.vault.systemTrash"), ("vault_trash", "win.vault.vaultTrash"), ("permanent", "win.vault.permanent")), L.T("win.vault.deleteToTip")),
                SK.Row(L.T("win.vault.showAll"), SK.Switch(s.Bool("show_all_files", true), v => Set("show_all_files", v)), L.T("win.vault.showAllTip")),
                SK.Row(L.T("win.vault.lineEnding"), C("line_ending", "lf", ("lf", "win.vault.lf"), ("crlf", "win.vault.crlf"))),
                SK.Row(L.T("win.vault.autoId"), SK.Switch(s.Bool("auto_write_id", true), v => Set("auto_write_id", v)), L.T("win.vault.autoIdTip")),
                SK.Field(L.T("win.vault.excluded"), excluded, L.T("win.vault.excludedTip"))),
            SK.Section(L.T("win.vault.attachments"), null,
                SK.Row(L.T("win.vault.attachLocation"), C("attachment_location", "subfolder", ("root", "win.vault.attRoot"), ("folder", "win.vault.attFolder"), ("same", "win.vault.attSame"), ("subfolder", "win.vault.attSub")), L.T("win.vault.attachLocationTip")),
                SK.Row(L.T("win.vault.attachFolder"), SK.Text(s.Str("attachment_folder", "attachments"), v => Set("attachment_folder", v), "", 200)),
                SK.Row(L.T("win.vault.attachSub"), SK.Text(s.Str("attachment_subfolder", "_attachments"), v => Set("attachment_subfolder", v), "", 200)),
                SK.Row(L.T("win.vault.attachName"), C("attachment_name", "original", ("original", "win.vault.nameOriginal"), ("timestamp", "win.vault.nameTimestamp")))),
            SK.Section(L.T("win.vault.recovery"), L.T("win.vault.recoveryTip"),
                SK.Row(L.T("win.vault.recoveryMinutes"), SK.Number(s.Num("file_recovery_minutes", 5), v => Set("file_recovery_minutes", v), 1, 120)),
                SK.Row(L.T("win.vault.recoveryDays"), SK.Number(s.Num("file_recovery_keep_days", 7), v => Set("file_recovery_keep_days", v), 1, 365)),
                Loading(async () => await Recovery(ws))),
            SK.Section(L.T("win.vault.conflicts"), L.T("win.vault.conflictsTip"), conflicts));
    });

    /// <summary>同步盘冲突副本（§7.3 vault.conflicts / vault.resolve_conflict）</summary>
    private static async Task<FrameworkElement> Conflicts(string ws)
    {
        var r = await Core.Obj("vault.conflicts", Json.O("ws", ws));
        var col = new StackPanel();
        var items = r.ArrOrEmpty("conflicts").Objs().ToList();
        if (items.Count == 0) return K.Faint(L.T("win.vault.noConflicts"));
        foreach (var c in items)
        {
            var path = c.Str("path");
            async Task Resolve(string action)
            {
                try
                {
                    await Core.Call("vault.resolve_conflict", Json.O("ws", ws, "path", path, "action", action));
                    col.Children.Clear();
                    col.Children.Add(await Conflicts(ws));
                }
                catch (Exception e) { Toast.Error(e); }
            }
            col.Children.Add(SK.ItemRow(K.Col(1, K.Text(path, 13.5), K.Faint(c.Str("page_title", c.Str("original")), 12)),
                K.Button(L.T("common.open"), () => Shell.Open(IOPath.Combine(LemonNote.Workspaces.Get(ws)?.Path ?? "", path))),
                K.Button(L.T("win.vault.merge"), () => Ui.Run(() => Resolve("merge"))),
                K.Button(L.T("win.vault.discard"), () => Ui.Run(() => Resolve("discard")), null, BtnKind.DangerGhost)));
        }
        return col;
    }

    /// <summary>文件恢复（§7.4 vault.recovery：最近被删除或覆盖的文件快照）</summary>
    private static async Task<FrameworkElement> Recovery(string ws)
    {
        var r = await Core.Obj("vault.recovery", Json.O("ws", ws));
        var col = new StackPanel();
        foreach (var it in r.ArrOrEmpty("items").Objs().Take(50))
        {
            var pageId = it.Str("page_id");
            col.Children.Add(SK.ItemRow(K.Col(1, K.Text(it.Str("path", it.Str("title")), 13.5), K.Faint(Fmt.Date(it.Num("at", it.Num("created_at")), true) + " · " + it.Str("reason"), 12)),
                pageId.Length > 0 ? K.Button(L.T("page.history"), () => HistoryDialog.Show(ws, pageId, () => { })) : null));
        }
        if (col.Children.Count == 0) col.Children.Add(K.Faint(L.T("common.none")));
        return col;
    }

    // ================= 日记与模板（§13.6） =================

    /// <summary>
    /// 日记与模板设置（§15.1 最终口径，本地仓库与服务器同一套接口）：GET|PUT /api/daily/settings?space= {parent_id, format, template_id, open_on_start}、
    /// GET|PUT /api/templates/settings?space= {parent_id, date_format, time_format}；响应包在 settings 里。上级页面与模板用页面选择器选，空表示空间根 / 不用模板。
    /// </summary>
    public static FrameworkElement Daily(string ws, SettingsScope sc) => Loading(async () =>
    {
        var store = LemonNote.Workspaces.Store(ws);
        var space = store.CurrentSpaceId;
        var q = Json.O("space", space);
        var dr = await Api.Get(ws, "/api/daily/settings", q);
        var tr = await Api.Get(ws, "/api/templates/settings", q);
        var daily = dr.Obj("settings") ?? dr;
        var templates = tr.Obj("settings") ?? tr;
        void SaveDaily() => Ui.Run(async () =>
        {
            try { await Api.Put(ws, "/api/daily/settings?space=" + Uri.EscapeDataString(space), daily); }
            catch (Exception e) { Toast.Error(e); }
        });
        void SaveTemplates() => Ui.Run(async () =>
        {
            try { await Api.Put(ws, "/api/templates/settings?space=" + Uri.EscapeDataString(space), templates); }
            catch (Exception e) { Toast.Error(e); }
        });
        FrameworkElement PageChoice(JObj o, string key, string emptyText, Action save)
        {
            var label = K.Text("", 13.5);
            void Show()
            {
                var id = o.Str(key);
                label.Text = id.Length == 0 ? emptyText : store.Page(id)?.DisplayTitle ?? id;
            }
            Show();
            return K.Row(8, label, K.Link(L.T("win.dlg.change"), () =>
            {
                if (PagePicker.Pick(ws, L.T("win.dlg.change"), true) is not { } id) return;
                o[key] = id;
                Show();
                save();
            }));
        }
        FrameworkElement Text(JObj o, string key, string def, Action save) => SK.Text(o.Str(key, def), v => { o[key] = v; save(); }, def, 240);
        return K.Col(0,
            SK.Section(L.T("win.daily.title"), L.T("win.daily.tip"),
                SK.Row(L.T("win.daily.folder"), PageChoice(daily, "parent_id", L.T("io.spaceRoot"), SaveDaily), L.T("win.daily.folderTip")),
                SK.Row(L.T("win.daily.format"), Text(daily, "format", "YYYY-MM-DD", SaveDaily), L.T("win.daily.formatTip")),
                SK.Row(L.T("win.daily.template"), PageChoice(daily, "template_id", L.T("common.none"), SaveDaily)),
                SK.Row(L.T("win.daily.openOnStart"), SK.Switch(daily.Bool("open_on_start"), v => { daily["open_on_start"] = v; SaveDaily(); }))),
            SK.Section(L.T("win.template.title"), L.T("win.template.tip"),
                SK.Row(L.T("win.template.folder"), PageChoice(templates, "parent_id", L.T("common.none"), SaveTemplates)),
                SK.Row(L.T("win.template.dateFormat"), Text(templates, "date_format", "YYYY-MM-DD", SaveTemplates)),
                SK.Row(L.T("win.template.timeFormat"), Text(templates, "time_format", "HH:mm", SaveTemplates))));
    });

    // ================= 智能体指令 =================

    public static FrameworkElement Agent(string ws, SettingsScope sc) => Loading(async () =>
    {
        var r = await Api.Get(ws, "/api/agent/instructions");
        var area = SK.Area(r.Str("instructions"), 8, L.T("settings.agentInstructionsPh"));
        return SK.Section(L.T("settings.agentInstructions"), L.T("settings.agentInstructionsTip"), area, K.Left(K.Primary(L.T("common.save"), () => Ui.Run(async () =>
        {
            try
            {
                await Api.Put(ws, "/api/agent/instructions", Json.O("instructions", area.Text));
                Toast.Success(L.T("common.saved"));
            }
            catch (Exception e) { Toast.Error(e); }
        }))));
    });

    // ================= 模型（§7.6：本机所有者就是管理员；密钥默认只存本机） =================

    public static FrameworkElement Models(string ws, SettingsScope sc) => Loading(async () =>
    {
        var r = await Api.Get(ws, "/api/admin/ai");
        var isVault = LemonNote.Workspaces.Get(ws)?.IsVault == true;
        var key = new PasswordField(r.Bool("key_set") || r.Bool("has_key") ? L.T("settings.keySet") : "API Key");
        var enabled = SK.Switch(r.Bool("enabled", true), _ => { });
        var models = r.ArrOrEmpty("models").Objs().Select(m => (m.Str("id"), m.Str("name", m.Str("id")))).ToList();
        models.Insert(0, ("", L.T("settings.autoPick")));
        var def = K.Combo(models, r.Str("default_model"), null, 260);
        var localOnly = true;
        if (isVault)
        {
            try { localOnly = (await Core.Obj("vault.secret.get", Json.O("ws", ws, "key", "opencode"))).Bool("local_only", true); }
            catch { }
        }
        var local = SK.Switch(localOnly, v => localOnly = v);
        return K.Col(0,
            SK.Section(L.T("settings.ai"), L.T("settings.opencodeTip"),
                SK.Row(L.T("common.enabled"), enabled),
                SK.Field("API Key", key),
                isVault ? SK.Row(L.T("win.models.localOnly"), local, L.T("win.models.localOnlyTip")) : null,
                isVault ? DK.Note("warning", L.T("win.models.syncWarning")) : null,
                SK.Row(L.T("settings.defaultModel"), def),
                K.Faint(L.T("settings.modelsAvailable", "n", models.Count - 1)),
                K.Left(K.Primary(L.T("common.save"), () => Ui.Run(async () =>
                {
                    try
                    {
                        if (isVault && key.Password.Length > 0 && localOnly)
                        {
                            // 密钥只存本机（客户端 secrets/，不进仓库）
                            await Core.Call("vault.secret.set", Json.O("ws", ws, "key", "opencode", "value", key.Password, "local_only", true));
                            await Api.Put(ws, "/api/admin/ai", Json.O("enabled", enabled.IsOn, "default_model", K.ComboValue(def)));
                        }
                        else await Api.Put(ws, "/api/admin/ai", Json.O("api_key", key.Password, "enabled", enabled.IsOn, "default_model", K.ComboValue(def)));
                        Toast.Success(L.T("common.saved"));
                    }
                    catch (Exception e) { Toast.Error(e); }
                })))));
    });

    // ================= 工作区列表（ws.update：改名、换图标、缓存模式与上限） =================

    public static FrameworkElement Workspaces(SettingsWindow win, SettingsScope sc)
    {
        var col = new StackPanel();
        foreach (var w in LemonNote.Workspaces.Items)
        {
            var id = w.Id;
            var name = SK.Text(w.Name, v => Update(id, Json.O("name", v)), w.DisplayName, 200);
            Btn? icon = null;
            icon = new Btn { Width = 30, Height = 30, CornerRadius = new CornerRadius(5), Child = w.Icon.Length > 0 ? PageIcon.Make(w.Icon, "page", 18) : K.Icon(w.IsServer ? "cloud" : "folder", 18, TK.Text2) };
            icon.Click += () => IconPicker.Show(icon!, id, v => Update(id, Json.O("icon", v)));
            var details = K.Col(4,
                K.Row(8, icon, name, K.Faint(w.IsVault ? w.Path : w.Url, 12)),
                w.IsServer ? K.Row(8, K.Text(L.T("win.ws.cacheMode"), 13, TK.Text2), K.Combo(new[] { ("ondemand", L.T("win.ws.modeOndemand")), ("full", L.T("win.ws.modeFull")) }, w.CacheMode, v =>
                {
                    var patch = Json.O("cache_mode", v);
                    if (v == "full")
                    {
                        var folder = Pickers.Folder(L.T("win.ws.folder"));
                        if (folder == null) { win.Reload(); return; }
                        patch["folder"] = folder;
                    }
                    Update(id, patch);
                }, 160), K.Info(L.T("win.ws.modeChangeTip"))) : null,
                w.IsServer && w.CacheMode == "ondemand" ? K.Row(8, K.Text(L.T("win.ws.cacheLimit"), 13, TK.Text2), SK.Number(w.Raw.Num("cache_limit_mb", 2048), v => Update(id, Json.O("cache_limit_mb", v)), 0, 1_000_000), K.Faint("MB · " + L.T("win.ws.unlimitedTip"))) : null);
            col.Children.Add(K.Margin(SK.Card(SK.ItemRow(details,
                w.IsVault ? K.IconButton("folder", L.T("win.ws.reveal"), () => Core.Fire("ws.reveal", Json.O("ws", id)), 15, 28) : null,
                w.IsVault && !w.Hosted ? K.Button(L.T("win.ws.host"), () => Ui.Run(() => WorkspaceActions.Host(id))) : null,
                w.Hosted ? K.Button(L.T("win.ws.unhost"), () => Ui.Run(() => WorkspaceActions.Unhost(id))) : null,
                K.IconButton("trash", L.T("win.ws.remove"), () => Ui.Run(async () => { await WorkspaceActions.Remove(id); win.Reload(); }), 15, 28, fg: TK.Danger))), 0, 0, 0, 8));
        }
        return K.Col(10, col, K.Row(8,
            K.Button(L.T("win.ws.openVault"), () => Ui.Run(WorkspaceActions.PickAndOpenVault), "folder"),
            K.Button(L.T("win.ws.newVault"), () => Ui.Run(WorkspaceActions.PickAndCreateVault), "plus"),
            K.Button(L.T("win.ws.importObsidian"), () => Ui.Run(WorkspaceActions.ImportObsidian), "download"),
            K.Button(L.T("win.ws.addServer"), () => Ui.Run(WorkspaceActions.AddServer), "server")));
    }

    private static void Update(string ws, JObj patch) => Ui.Run(async () =>
    {
        try
        {
            patch["ws"] = ws;
            await Core.Call("ws.update", patch);
            await LemonNote.Workspaces.Refresh();
        }
        catch (Exception e) { Toast.Error(e); }
    });

    // ================= 同步（§8.3） =================

    public static FrameworkElement Sync(SettingsScope sc)
    {
        var region = new Region(() =>
        {
            var col = new StackPanel();
            foreach (var w in LemonNote.Workspaces.Items.Where(x => x.IsServer || x.Hosted))
            {
                var id = w.Id;
                var paused = w.Sync.Bool("paused");
                col.Children.Add(K.Margin(SK.Card(K.Col(8,
                    K.Row(8, K.Icon("cloud", 16, TK.Text2), K.Text(w.DisplayName, 14.5, TK.Text, FontWeights.SemiBold), K.Spacer(), Sidebar.SyncDot(w)),
                    SK.Row(L.T("win.sync.state"), K.Text(SyncText.Of(w), 13.5)),
                    SK.Row(L.T("win.sync.lastSync"), K.Text(w.Sync.Num("last_sync_at") > 0 ? Fmt.Date(w.Sync.Num("last_sync_at"), true) : "-", 13.5)),
                    SK.Row(L.T("win.sync.pendingCount"), K.Text(w.Pending.ToString(), 13.5)),
                    SK.Row(L.T("win.sync.rejected"), K.Row(8, K.Text(w.Sync.Int("conflicts").ToString(), 13.5), K.Link(L.T("win.sync.issues"), () => SyncIssuesDialog.Show(id)))),
                    K.Row(8, K.Button(L.T("win.sync.now"), () => Ui.Run(() => SyncActions.SyncNow(id)), "refresh"),
                        K.Button(paused ? L.T("win.sync.resume") : L.T("win.sync.pause"), () => Ui.Run(() => SyncActions.SetPaused(id, !paused)))))), 0, 0, 0, 10));
            }
            if (col.Children.Count == 0) col.Children.Add(K.Faint(L.T("win.sync.noRemote")));
            return col;
        }).On(LemonNote.Workspaces.Changed);
        foreach (var w in LemonNote.Workspaces.Items.Where(x => x.IsServer || x.Hosted))
        {
            var id = w.Id;
            Ui.Run(async () =>
            {
                try
                {
                    LemonNote.Workspaces.OnSync((await Core.Obj("sync.status", Json.O("ws", id))).Set("ws", id));
                }
                catch { }
            });
        }
        sc.OnDispose(() => LemonNote.Workspaces.Changed.Unwatch(region));
        return region;
    }

    // ================= 本机 MCP（§7.7） =================

    public static FrameworkElement Mcp(SettingsScope sc)
    {
        var col = new StackPanel();
        foreach (var w in LemonNote.Workspaces.Items.Where(x => x.IsVault))
        {
            var id = w.Id;
            var card = new Border();
            async Task Load(string? freshToken = null)
            {
                try
                {
                    var r = await Core.Obj("mcp.status", Json.O("ws", id));
                    var on = r.Bool("enabled");
                    var url = r.Str("url");
                    var token = freshToken ?? r.Str("token");
                    var rows = new List<UIElement?>
                    {
                        K.Row(8, K.Icon("plug", 16, TK.Text2), K.Text(w.DisplayName, 14.5, TK.Text, FontWeights.SemiBold), K.Spacer(), SK.Switch(on, v => Ui.Run(async () =>
                        {
                            try
                            {
                                var s = await Core.Obj("mcp.set", Json.O("ws", id, "enabled", v));
                                await Load(s.Str("token").Length > 0 ? s.Str("token") : null);
                            }
                            catch (Exception e) { Toast.Error(e); }
                        }))),
                    };
                    if (on)
                    {
                        rows.Add(SK.Copyable(url, L.T("win.mcp.url")));
                        if (token.Length > 0)
                        {
                            rows.Add(DK.Note("key", L.T("settings.tokenCreated")));
                            rows.Add(SK.Copyable(token, L.T("win.mcp.token")));
                            var auth = "Bearer " + token;
                            rows.Add(SK.Copyable($"claude mcp add --transport http lemon-note {url} --header \"Authorization: {auth}\"", "Claude Code"));
                            rows.Add(SK.Copyable(Json.Pretty(Json.O("mcpServers", Json.O("lemon-note", Json.O("url", url, "headers", Json.O("Authorization", auth))))), "Cursor"));
                            rows.Add(SK.Copyable($"[mcp_servers.lemon-note]\nurl = \"{url}\"\nhttp_headers = {{ Authorization = \"{auth}\" }}", "Codex"));
                        }
                        rows.Add(K.Row(8, K.Button(L.T("win.mcp.resetToken"), () => Ui.Run(async () =>
                        {
                            if (!Dialogs.Confirm(L.T("win.mcp.resetToken"), L.T("win.mcp.resetTokenMsg"), L.T("common.reset"), true)) return;
                            try { await Load((await Core.Obj("mcp.reset_token", Json.O("ws", id))).Str("token")); }
                            catch (Exception e) { Toast.Error(e); }
                        })), K.Info(L.T("win.mcp.tip"))));
                    }
                    card.Child = SK.Card(K.Col(10, rows.ToArray()));
                }
                catch (Exception e) { card.Child = SK.Card(K.Col(6, K.Text(w.DisplayName, 14.5), K.Faint(e is CoreError { Code: "not_implemented" } ? L.T("win.dlg.coreNotReady") : Errors.Text(e), 12.5, true))); }
            }
            Ui.Run(() => Load());
            col.Children.Add(K.Margin(card, 0, 0, 0, 10));
        }
        var port = SK.Number(Settings.McpPort, v => Ui.Run(() => Settings.Set(Json.O("mcp_port", v))), 1024, 65535);
        return K.Col(0, SK.Section(L.T("win.settings.mcp"), L.T("win.mcp.sectionTip"), SK.Row(L.T("win.mcp.port"), port, L.T("win.mcp.portTip")), col));
    }

    // ================= 空间与成员（网页版 SpacesSection.vue） =================

    public static FrameworkElement Spaces(string ws, SettingsScope sc)
    {
        var store = LemonNote.Workspaces.Store(ws);
        var col = new StackPanel();
        foreach (var (space, role) in store.Spaces)
        {
            var id = space.Str("id");
            var admin = WsStore.RoleAtLeast(role, "admin");
            var members = new StackPanel();
            var instructions = SK.Area(space.ObjOrEmpty("settings").Str("instructions"), 3, L.T("settings.spaceInstructionsPh"));
            async Task LoadMembers()
            {
                members.Children.Clear();
                try
                {
                    var r = await Api.Get(ws, $"/api/spaces/{id}/members");
                    foreach (var m in r.ArrOrEmpty("members").Objs())
                    {
                        var uid = m.Str("user_id", m.Obj("user")?.Str("id") ?? "");
                        var name = m.Obj("user")?.Str("display_name") ?? m.Str("display_name", store.UserName(uid));
                        var roleBox = K.Combo(new[] { "owner", "admin", "editor", "commenter", "viewer" }.Select(x => (x, SK.RoleText(x))), m.Str("role"), v => Ui.Run(async () =>
                        {
                            try { await Api.Put(ws, $"/api/spaces/{id}/members/{uid}", Json.O("role", v)); }
                            catch (Exception e) { Toast.Error(e); }
                        }), 120);
                        roleBox.IsEnabled = admin && uid != store.UserId;
                        members.Children.Add(SK.ItemRow(K.Row(8, DK.Avatar(name, 24), K.Text(name, 13.5)), roleBox,
                            admin && uid != store.UserId ? K.IconButton("close", L.T("common.remove"), () => Ui.Run(async () =>
                            {
                                try { await Api.Delete(ws, $"/api/spaces/{id}/members/{uid}"); await LoadMembers(); }
                                catch (Exception e) { Toast.Error(e); }
                            }), 14, 26) : null));
                    }
                }
                catch (Exception e) { members.Children.Add(K.Error(Errors.Text(e))); }
            }
            Ui.Run(LoadMembers);
            var add = admin && space.Str("kind") != "personal" ? K.Button(L.T("settings.pickUser"), () => Ui.Run(async () =>
            {
                var users = await store.LoadUsers();
                var pick = PickerDialog.Show(L.T("settings.pickUser"), users.Select(u => (u, u.Str("display_name") + " @" + u.Str("username"), "")).ToList());
                if (pick == null) return;
                try { await Api.Put(ws, $"/api/spaces/{id}/members/{pick.Str("id")}", Json.O("role", "editor")); await LoadMembers(); }
                catch (Exception e) { Toast.Error(e); }
            }), "plus") : null;
            var name2 = SK.Text(space.Str("name"), v => Ui.Run(async () =>
            {
                try { await Api.Patch(ws, $"/api/spaces/{id}", Json.O("name", v)); await store.LoadSpaces(); }
                catch (Exception e) { Toast.Error(e); }
            }), "", 240);
            name2.IsEnabled = admin;
            col.Children.Add(SK.Section(space.Str("name"), null,
                SK.Row(L.T("common.name"), name2),
                SK.Field(L.T("settings.spaceInstructions"), instructions),
                admin ? K.Left(K.Button(L.T("common.save"), () => Ui.Run(async () =>
                {
                    try { await Api.Patch(ws, $"/api/spaces/{id}", Json.O("settings", Json.O("instructions", instructions.Text))); Toast.Success(L.T("common.saved")); }
                    catch (Exception e) { Toast.Error(e); }
                }))) : null,
                space.Str("kind") != "personal" ? K.Text(L.T("settings.members"), 13, TK.Text2) : null,
                space.Str("kind") != "personal" ? members : null,
                add,
                K.Row(8,
                    space.Str("kind") != "personal" && role != "owner" ? K.Button(L.T("settings.leave"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.Confirm(L.T("settings.leave"), space.Str("name"), L.T("settings.leave"), true)) return;
                        try { await Api.Delete(ws, $"/api/spaces/{id}/members/{store.UserId}"); await store.LoadSpaces(); }
                        catch (Exception e) { Toast.Error(e); }
                    })) : null,
                    role == "owner" && space.Str("kind") != "personal" ? K.Button(L.T("settings.deleteSpace"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.TypeToConfirm(L.T("settings.deleteSpace"), L.T("win.settings.deleteSpaceMsg"), space.Str("name"), L.T("common.delete"))) return;
                        try { await Api.Delete(ws, $"/api/spaces/{id}"); await store.LoadSpaces(); }
                        catch (Exception e) { Toast.Error(e); }
                    }), null, BtnKind.DangerGhost) : null)));
        }
        return K.Col(0, col, K.Left(K.Button(L.T("nav.newSpace"), () => NewSpaceDialog.Show(ws), "plus")));
    }
}
