using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 工作区操作（§5、§7.8、§8）：打开 / 新建仓库（Obsidian 库引导导入、仓库被占用时提供「接管」）、导入 Obsidian 库成新仓库、添加服务器向导、
/// 托管 / 取消托管、移除、登出。核心方法见 §4.2；还没实现的回 not_implemented 时给出友好提示。
/// </summary>
internal static class WorkspaceActions
{
    private static void NotReady(Exception e)
    {
        if (e is CoreError { Code: "not_implemented" }) Toast.Info(L.T("win.dlg.coreNotReady"));
        else Toast.Error(e);
    }

    public static async Task PickAndOpenVault()
    {
        var p = Pickers.Folder(L.T("win.ws.openVault"));
        if (p != null) await OpenVault(p, create: false);
    }

    public static async Task PickAndCreateVault()
    {
        var parent = Pickers.Folder(L.T("win.ws.newVaultParent"));
        if (parent == null) return;
        var name = Dialogs.Prompt(L.T("win.ws.newVault"), L.T("win.ws.vaultName"), L.IsZh ? "我的笔记" : "My Notes", L.T("common.create"));
        if (name == null) return;
        var path = IOPath.Combine(parent, name);
        try { Directory.CreateDirectory(path); }
        catch (Exception e)
        {
            Toast.Error(e.Message);
            return;
        }
        await OpenVault(path, create: true);
    }

    /// <summary>打开本地仓库：Obsidian 库提示走导入；被别的机器占用时显示占用者并可接管</summary>
    public static async Task OpenVault(string path, bool create, bool takeOver = false)
    {
        try
        {
            var r = await Core.Obj("ws.open_vault", Json.O("path", path, "create", create, "take_over", takeOver));
            await Workspaces.Refresh();
            var id = r.Obj("ws")?.Str("id") ?? r.Str("ws");
            if (id.Length > 0) await Workspaces.Activate(id);
            RememberRecent(path);
        }
        catch (CoreError e) when (e.Code == "obsidian_vault")
        {
            if (Dialogs.Confirm(L.T("win.ws.obsidianTitle"), L.T("win.ws.obsidianMsg"), L.T("win.ws.importObsidian"))) await ImportObsidian(path);
        }
        catch (CoreError e) when (e.Code == "vault_locked")
        {
            var host = e.Extra?.Str("host", e.Extra.Str("hostname")) ?? "";
            if (Dialogs.Confirm(L.T("win.ws.lockedTitle"), L.T("win.ws.lockedMsg", "host", host), L.T("win.ws.takeOver"), true)) await OpenVault(path, create, true);
        }
        catch (Exception e) { NotReady(e); }
    }

    private static void RememberRecent(string path)
    {
        var list = Settings.RecentVaults.Where(x => !string.Equals(x, path, StringComparison.OrdinalIgnoreCase)).Take(9).ToList();
        list.Insert(0, path);
        Ui.Run(() => Settings.SaveQuiet(Json.O("recent_vaults", Json.A(list))));
        Settings.Data["recent_vaults"] = Json.A(list);
        JumpLists.Update();
    }

    /// <summary>双击 .md 文件：所在文件夹里找仓库根（有 .lemon 或 .obsidian 的上级），打开后定位到这个文件；找不到就文件预览</summary>
    public static async Task OpenFileArg(string file)
    {
        var dir = IOPath.GetDirectoryName(file);
        for (var d = dir; d != null; d = IOPath.GetDirectoryName(d))
        {
            if (!Directory.Exists(IOPath.Combine(d, ".lemon"))) continue;
            await OpenVault(d, false);
            return;
        }
        MainWindow.Instance?.Workbench.OpenFile(file, IOPath.GetFileName(file));
    }

    /// <summary>导入 Obsidian 库（§7.8）：选源文件夹（只读不改）→ 新仓库位置（默认源旁边「名字（柠檬笔记）」）→ 后台转换，完成后自动打开</summary>
    public static async Task ImportObsidian() => await ImportObsidian(null);

    public static async Task ImportObsidian(string? source)
    {
        source ??= Pickers.Folder(L.T("win.ws.obsidianSource"));
        if (source == null) return;
        var parent = IOPath.GetDirectoryName(source.TrimEnd('\\', '/')) ?? source;
        var defaultName = IOPath.GetFileName(source.TrimEnd('\\', '/')) + (L.IsZh ? "（柠檬笔记）" : " (Lemon Note)");
        var d = new Dialog(L.T("win.ws.importObsidian"), 520);
        var target = new Field(IOPath.Combine(parent, defaultName));
        d.SetBody(K.Col(10,
            DK.Pair(L.T("win.ws.obsidianSource"), source),
            K.FormRow(L.T("win.ws.newVaultAt"), K.Row(6, K.Grow(target), K.Button(L.T("win.dlg.browse"), () => { if (Pickers.Folder(L.T("win.ws.newVaultParent"), parent, d) is { } p) target.Text = IOPath.Combine(p, defaultName); })), labelWidth: 110),
            DK.Note("info", L.T("win.ws.obsidianReadOnly"), TK.BgSoft)));
        string? path = null;
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("io.start"), () => { path = target.Text.Trim(); d.Accept(); }, BtnKind.Primary);
        if (!d.ShowModal() || string.IsNullOrEmpty(path)) return;
        try
        {
            var r = await Core.Obj("import.obsidian_to_vault", Json.O("source_path", source, "target_path", path));
            Tasks.Watch("", r.Str("task"), "obsidian_to_vault");
            Toast.Info(L.T("io.background"));
        }
        catch (Exception e) { NotReady(e); }
    }

    /// <summary>添加服务器（§8.1）：地址 → 缓存模式（完整副本选文件夹 / 按需缓存设上限）→ 登录 → 完成</summary>
    public static async Task AddServer()
    {
        var d = new Dialog(L.T("win.ws.addServer"), 560);
        var url = new Field("", "https://note.example.com");
        var mode = "ondemand";
        var folder = new Field("", L.T("win.ws.fullFolder"));
        var limit = new Field("2048", "MB");
        var folderRow = K.FormRow(L.T("win.ws.folder"), K.Row(6, K.Grow(folder), K.Button(L.T("win.dlg.browse"), () => { if (Pickers.Folder(L.T("win.ws.folder"), null, d) is { } p) folder.Text = p; })), labelWidth: 110);
        var limitRow = K.FormRow(L.T("win.ws.cacheLimit"), K.Row(6, K.Width(limit, 120), K.Faint("MB"), K.Info(L.T("win.ws.cacheLimitTip"))), labelWidth: 110);
        void Render()
        {
            folderRow.Visibility = mode == "full" ? Visibility.Visible : Visibility.Collapsed;
            limitRow.Visibility = mode == "ondemand" ? Visibility.Visible : Visibility.Collapsed;
        }
        var choices = DK.Choices(new (string, string, string, string?)[]
        {
            ("ondemand", "cloud", L.T("win.ws.modeOndemand"), L.T("win.ws.modeOndemandTip")),
            ("full", "folder", L.T("win.ws.modeFull"), L.T("win.ws.modeFullTip")),
        }, mode, v => { mode = v; Render(); });
        d.SetBody(K.Col(12, K.FormRow(L.T("win.ws.serverUrl"), url, labelWidth: 110), K.Text(L.T("win.ws.cacheMode"), 13, TK.Text2), choices, folderRow, limitRow));
        Render();
        string? wsId = null;
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("common.next"), () => Ui.Run(async () =>
        {
            d.ClearError();
            var u = url.Text.Trim();
            if (u.Length == 0) return;
            if (!u.StartsWith("http", StringComparison.OrdinalIgnoreCase)) u = "https://" + u;
            if (mode == "full" && folder.Text.Trim().Length == 0) { d.ShowError(L.T("win.ws.fullFolder")); return; }
            try
            {
                var args = Json.O("url", u, "cache_mode", mode);
                if (mode == "full") args["folder"] = folder.Text.Trim();
                else if (double.TryParse(limit.Text, out var mb)) args["cache_limit_mb"] = mb;
                var r = await Core.Obj("ws.add_server", args);
                wsId = r.Obj("ws")?.Str("id") ?? r.Str("ws");
                d.Accept();
            }
            catch (Exception e) { d.ShowError(e is CoreError { Code: "not_implemented" } ? L.T("win.dlg.coreNotReady") : Errors.Text(e)); }
        }), BtnKind.Primary);
        d.Loaded += (_, _) => url.FocusInput();
        if (!d.ShowModal() || string.IsNullOrEmpty(wsId)) return;
        await Workspaces.Refresh();
        await Workspaces.Activate(wsId!);
        LoginDialog.Show(wsId!);
    }

    /// <summary>托管到服务器（§8.4）：选服务器工作区与目标（新建共享空间 / 已有空间根 / 某个页面下面）</summary>
    public static async Task Host(string ws)
    {
        var servers = Workspaces.Items.Where(w => w.IsServer).ToList();
        if (servers.Count == 0)
        {
            if (Dialogs.Confirm(L.T("win.ws.host"), L.T("win.ws.hostNeedServer"), L.T("win.ws.addServer"))) await AddServer();
            return;
        }
        var d = new Dialog(L.T("win.ws.host"), 520);
        var server = K.Combo(servers.Select(s => (s.Id, s.DisplayName + " · " + s.Url)), servers[0].Id);
        var target = "new_space";
        var name = new Field(Workspaces.Get(ws)?.DisplayName ?? "");
        var spaceId = new Field("", L.T("win.ws.spaceId"));
        var choices = DK.Choices(new (string, string, string, string?)[]
        {
            ("new_space", "plus", L.T("win.ws.hostNewSpace"), null), ("space", "users", L.T("win.ws.hostSpace"), null), ("page", "page", L.T("win.ws.hostPage"), null),
        }, target, v => target = v);
        d.SetBody(K.Col(12, K.FormRow(L.T("win.ws.server"), server, labelWidth: 100), choices, K.FormRow(L.T("common.name"), name, labelWidth: 100), K.FormRow(L.T("win.ws.spaceOrPage"), spaceId, L.T("win.ws.spaceOrPageTip"), 100), DK.Note("info", L.T("win.ws.hostTip"), TK.BgSoft)));
        var ok = false;
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("win.ws.hostStart"), () => { ok = true; d.Accept(); }, BtnKind.Primary);
        if (!d.ShowModal() || !ok) return;
        try
        {
            var t = Json.O("kind", target, "name", name.Text.Trim());
            if (target == "space") t["space_id"] = spaceId.Text.Trim();
            if (target == "page") t["page_id"] = spaceId.Text.Trim();
            var r = await Core.Obj("ws.host", Json.O("ws", ws, "server_ws", K.ComboValue(server), "target", t));
            Tasks.Watch(ws, r.Str("task"), "host");
        }
        catch (Exception e) { NotReady(e); }
    }

    public static async Task Unhost(string ws)
    {
        if (!Dialogs.Confirm(L.T("win.ws.unhost"), L.T("win.ws.unhostMsg"), L.T("win.ws.unhost"), true)) return;
        try
        {
            await Core.Call("ws.unhost", Json.O("ws", ws));
            await Workspaces.Refresh();
        }
        catch (Exception e) { NotReady(e); }
    }

    /// <summary>移除工作区：本地仓库文件默认不删；云端副本有未上传改动时提示条数（pending_changes）</summary>
    public static async Task Remove(string ws)
    {
        var w = Workspaces.Get(ws);
        if (w == null) return;
        var d = new Dialog(L.T("win.ws.remove"), 460);
        var del = K.Check(L.T("win.ws.deleteFiles"), false);
        d.SetBody(K.Col(10, K.Text(L.T("win.ws.removeMsg", "name", w.DisplayName), 13.5, TK.Text2, wrap: true), w.IsVault ? del : null));
        var ok = false;
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("common.remove"), () => { ok = true; d.Accept(); }, BtnKind.Danger);
        if (!d.ShowModal() || !ok) return;
        var force = false;
        while (true)
        {
            try
            {
                await Core.Call("ws.remove", Json.O("ws", ws, "delete_files", del.IsChecked == true, "force", force));
                Workspaces.ReleaseStore(ws);
                await Workspaces.Refresh();
                return;
            }
            catch (CoreError e) when (e.Code == "pending_changes" && !force)
            {
                if (!Dialogs.Confirm(L.T("win.ws.remove"), L.T("win.ws.pendingMsg", "n", e.Extra?.Int("count") ?? 0), L.T("common.remove"), true)) return;
                force = true;
            }
            catch (Exception e)
            {
                NotReady(e);
                return;
            }
        }
    }

    public static async Task Logout(string ws)
    {
        try
        {
            await Core.Call("server.logout", Json.O("ws", ws));
            await Workspaces.Store(ws).Reload();
        }
        catch (Exception e) { NotReady(e); }
    }
}

/// <summary>
/// 服务器工作区登录（§8.1，照 Lemi 的远程服务器登录）：server.login {ws, username, password, device_name} → {stage}。
/// stage = totp：输入验证器里的验证码或恢复码（server.mfa）；stage = totp_setup：管理员要求两步验证而账号还没绑定，
/// 先 server.totp_setup 取密钥与二维码（核心编好的 qr，原生绘制），输入验证码 server.totp_confirm 后显示恢复码；stage = done 完成。
/// 证书不受信任（tls_untrusted）时显示指纹，用户确认后 server.trust 再重试。
/// </summary>
internal static class LoginDialog
{
    public static void Show(string ws)
    {
        var w = Workspaces.Get(ws);
        var d = new Dialog(L.T("login.title") + (w != null ? " · " + w.DisplayName : ""), 420);
        var user = new Field(w?.Raw.Obj("server")?.Str("username") ?? "", L.T("login.username"));
        var pwd = new PasswordField(L.T("login.password"));
        var code = new Field("", L.T("login.mfaHint"), mono: true);
        var setupBox = new StackPanel { Visibility = Visibility.Collapsed };
        var step = "password";
        Btn? submit = null;
        void Render()
        {
            user.Visibility = step == "password" ? Visibility.Visible : Visibility.Collapsed;
            pwd.Visibility = user.Visibility;
            code.Visibility = step is "totp" or "totp_setup" ? Visibility.Visible : Visibility.Collapsed;
            setupBox.Visibility = step == "totp_setup" ? Visibility.Visible : Visibility.Collapsed;
            d.Heading = step == "password" ? L.T("login.title") : step == "totp_setup" ? L.T("settings.twoFactor") : L.T("login.mfaTitle");
            if (submit?.Child is TextBlock t) t.Text = step == "password" ? L.T("login.submit") : step == "totp_setup" ? L.T("settings.enable") : L.T("login.verify");
        }
        async Task Next(JObj r)
        {
            var stage = r.Str("stage", "done");
            if (stage == "totp" || stage == "mfa")
            {
                step = "totp";
                code.Text = "";
                Render();
                code.FocusInput();
                return;
            }
            if (stage == "totp_setup")
            {
                var setup = await Core.Obj("server.totp_setup", Json.O("ws", ws));
                setupBox.Children.Clear();
                setupBox.Children.Add(K.Text(L.T("settings.scanQr"), 13.5, TK.Text2, wrap: true));
                if (setup.Obj("qr") is { } qr) setupBox.Children.Add(K.Margin(K.Left(new QrView(qr, 180)), 0, 8, 0, 8));
                var secret = setup.Str("secret");
                if (secret.Length > 0) setupBox.Children.Add(SK.Copyable(secret));
                step = "totp_setup";
                code.Text = "";
                code.Placeholder = L.T("settings.enterCode");
                Render();
                code.FocusInput();
                return;
            }
            d.Accept();
            var codes = r.Strs("recovery_codes");
            if (codes.Count > 0) AccountPages.ShowCodes(codes);
            await Workspaces.Store(ws).Reload();
            await Workspaces.Refresh();
        }
        async Task Submit()
        {
            d.ClearError();
            try
            {
                var r = step switch
                {
                    "password" => await Core.Obj("server.login", Json.O("ws", ws, "username", user.Text.Trim(), "password", pwd.Password, "device_name", Environment.MachineName)),
                    "totp_setup" => await Core.Obj("server.totp_confirm", Json.O("ws", ws, "code", code.Text.Trim())),
                    _ => await Core.Obj("server.mfa", Json.O("ws", ws, "code", code.Text.Trim())),
                };
                // 老版本核心以 mfa_required 表示需要两步验证
                if (r.Bool("mfa_required")) r["stage"] = "totp";
                await Next(r);
            }
            catch (CoreError e) when (e.Code == "tls_untrusted")
            {
                var fp = e.Extra?.Str("fingerprint", e.Extra.Str("sha256")) ?? "";
                if (Dialogs.Confirm(L.T("win.auth.tlsTitle"), L.T("win.auth.tlsMsg", "fingerprint", fp), L.T("win.auth.trust"), true))
                {
                    try
                    {
                        await Core.Call("server.trust", Json.O("ws", ws, "url", w?.Url ?? "", "fingerprint", fp));
                        await Submit();
                    }
                    catch (Exception ex) { d.ShowError(ex); }
                }
            }
            catch (CoreError e) when (e.Code == "mfa_required")
            {
                step = "totp";
                Render();
            }
            catch (Exception e) { d.ShowError(e is CoreError { Code: "not_implemented" } ? L.T("win.dlg.coreNotReady") : Errors.Text(e)); }
        }
        pwd.Submitted += () => Ui.Run(Submit);
        code.Submitted += () => Ui.Run(Submit);
        d.SetBody(K.Col(10, user, pwd, setupBox, code));
        d.AddButton(L.T("common.cancel"), d.Cancel);
        submit = d.AddButton(L.T("login.submit"), () => Ui.Run(Submit), BtnKind.Primary);
        Render();
        d.Loaded += (_, _) => user.FocusInput();
        d.ShowModal();
    }
}

/// <summary>同步操作（§8.3）</summary>
internal static class SyncActions
{
    public static async Task SyncNow(string ws)
    {
        try
        {
            await Core.Call("sync.now", Json.O("ws", ws));
            Toast.Info(L.T("win.sync.syncing"));
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public static async Task SetPaused(string ws, bool paused)
    {
        try { await Core.Call(paused ? "sync.pause" : "sync.resume", Json.O("ws", ws)); }
        catch (Exception e) { Toast.Error(e); }
    }
}

/// <summary>服务器拒收的改动（§9.6）：逐条重试 / 另存为本地副本 / 丢弃（二次确认）</summary>
internal static class SyncIssuesDialog
{
    public static void Show(string ws)
    {
        var w = Workspaces.Get(ws);
        var d = new Dialog(L.T("win.sync.issues"), 640, 520, resizable: true);
        var list = new StackPanel();
        async Task Load()
        {
            list.Children.Clear();
            if (w != null && (w.SyncState == "error" || w.State == "error")) list.Children.Add(K.Margin(DK.Note("warning", SyncText.Of(w), TK.DangerSoft, TK.Danger), 0, 0, 0, 8));
            try
            {
                var r = await Core.Obj("sync.issues", Json.O("ws", ws));
                var items = r.ArrOrEmpty("issues").Objs().ToList();
                if (items.Count == 0) list.Children.Add(DK.Empty("check", L.T("win.sync.noIssues")));
                foreach (var it in items)
                {
                    var id = it.Str("id");
                    async Task Resolve(string action)
                    {
                        if (action == "discard_local" && !Dialogs.Confirm(L.T("win.sync.discard"), L.T("win.sync.discardMsg"), L.T("win.sync.discard"), true)) return;
                        try
                        {
                            await Core.Call("sync.resolve", Json.O("ws", ws, "id", id, "action", action));
                            await Load();
                        }
                        catch (Exception e) { d.ShowError(e); }
                    }
                    var row = K.Col(6,
                        K.Row(8, K.Icon("warning", 16, TK.Warning), K.Grow(K.Text(it.Str("title", it.Str("t") + " " + it.Str("row_id")), 14, TK.Text, FontWeights.Medium)), K.Faint(Fmt.Relative(it.Num("at", it.Num("created_at"))), 12)),
                        K.Text(it.Str("message", it.Str("code")), 13, TK.Text2, wrap: true),
                        K.Row(6, K.Button(L.T("common.retry"), () => Ui.Run(() => Resolve("retry")), "refresh"), K.Button(L.T("win.sync.saveCopy"), () => Ui.Run(() => Resolve("save_as_copy")), "duplicate"), K.Spacer(),
                            K.Button(L.T("win.sync.discard"), () => Ui.Run(() => Resolve("discard_local")), "trash", BtnKind.DangerGhost)));
                    list.Children.Add(K.Margin(K.Box(row, TK.BgSoft, 6, TK.Border, new Thickness(12)), 0, 0, 0, 8));
                }
            }
            catch (Exception e) { list.Children.Add(K.Error(e is CoreError { Code: "not_implemented" } ? L.T("win.dlg.coreNotReady") : Errors.Text(e))); }
        }
        d.SetBody(K.Scroll(list));
        d.AddButton(L.T("win.sync.now"), () => Ui.Run(() => SyncActions.SyncNow(ws)), BtnKind.Ghost);
        d.AddButton(L.T("common.close"), d.Cancel, BtnKind.Primary);
        d.Loaded += (_, _) => Ui.Run(Load);
        d.ShowModal();
    }
}

/// <summary>
/// 后台任务（ws.task 事件：导入、托管、迁移，§4.2）：进行中在窗口底部显示进度条（可收起），完成后提示并给报告（页面数、数据库、附件、降级项），
/// 失败显示原因。服务器导入（import 接口任务）没有事件时按 1 秒轮询 GET /api/import/{id}。
/// </summary>
internal static class Tasks
{
    private static readonly Dictionary<string, (string Ws, string Kind, Border View, ProgressBar Bar, TextBlock Text)> Running = new(StringComparer.Ordinal);

    public static void Watch(string ws, string task, string kind)
    {
        if (task.Length == 0 || Running.ContainsKey(task)) return;
        var bar = new ProgressBar { Height = 4, Minimum = 0, Maximum = 1, Width = 260 };
        var text = K.Text(L.T("io.phase.queued"), 12.5, TK.Text2);
        var view = K.Box(K.Col(6, K.Row(8, K.Spin(13), text), bar), TK.Elevated, 8, TK.Border, new Thickness(12, 8, 12, 10));
        view.Margin = new Thickness(0, 6, 0, 0);
        Toast.Host?.Children.Add(view);
        Running[task] = (ws, kind, view, bar, text);
        if (kind == "import" && ws.Length > 0) Ui.Run(() => Poll(ws, task));
    }

    private static async Task Poll(string ws, string task)
    {
        while (Running.ContainsKey(task))
        {
            await Task.Delay(1000);
            try
            {
                var r = await Api.Get(ws, $"/api/import/{task}");
                OnTask(Json.O("ws", ws, "task", task, "kind", "import", "status", r.Str("status"), "progress", r["progress"], "report", r["report"]));
            }
            catch (CoreError e) when (e.Status == 404 || e.Code is "not_found" or "http_404") { return; }
            catch { }
        }
    }

    public static void OnTask(JObj p)
    {
        var id = p.Str("task");
        if (!Running.TryGetValue(id, out var t))
        {
            Watch(p.Str("ws"), id, p.Str("kind"));
            if (!Running.TryGetValue(id, out t)) return;
        }
        var status = p.Str("status");
        var prog = p["progress"];
        double frac = prog switch
        {
            double d => d > 1 ? d / 100 : d,
            JObj o when o.Num("total") > 0 => o.Num("done") / o.Num("total"),
            _ => 0,
        };
        t.Bar.Value = Math.Max(0, Math.Min(1, frac));
        var phase = (prog as JObj)?.Str("phase") ?? status;
        t.Text.Text = (L.Has("io.phase." + phase) ? L.T("io.phase." + phase) : phase) + ((prog as JObj)?.Str("current") is { Length: > 0 } cur ? " · " + cur : "");
        if (status is not ("done" or "failed" or "canceled")) return;
        Toast.Host?.Children.Remove(t.View);
        Running.Remove(id);
        var report = p.Obj("report") ?? new JObj();
        if (status == "done")
        {
            Toast.Success(L.T("io.doneToast"));
            Ui.Run(() => Workspaces.Refresh());
            if (Workspaces.ActiveStore is { } s) Ui.Run(s.Reload);
            ShowReport(report);
        }
        else Toast.Error(L.T("io.failedToast") + (report.Str("error").Length > 0 ? "：" + report.Str("error") : p.Str("error").Length > 0 ? "：" + p.Str("error") : ""));
    }

    private static void ShowReport(JObj report)
    {
        var warnings = report.ArrOrEmpty("warnings").Objs().ToList();
        var d = new Dialog(L.T("io.doneToast"), 560);
        var counts = string.Join(" · ", new[]
        {
            L.T("io.counts.pages", "n", report.Int("pages")), L.T("io.counts.databases", "n", report.Int("databases")), L.T("io.counts.rows", "n", report.Int("rows")), L.T("io.counts.files", "n", report.Int("files")),
        });
        var list = new StackPanel();
        foreach (var w in warnings.Take(200))
        {
            var key = "io.warn." + w.Str("code");
            var msg = L.Has(key) ? L.T(key, "detail", w.Str("detail")) : w.Str("message", w.Str("code"));
            list.Children.Add(K.Margin(K.Col(1, K.Text(msg, 13, TK.Text, wrap: true), w.Str("path").Length > 0 ? K.Faint(w.Str("path"), 12) : null), 0, 4, 0, 4));
        }
        if (report.Int("omitted_warnings") > 0) list.Children.Add(K.Faint(L.T("io.omitted", "n", report.Int("omitted_warnings"))));
        d.SetBody(K.Col(10, K.Text(counts, 14), warnings.Count > 0 ? K.Text(L.T("io.warnings", "n", warnings.Count), 13, TK.Warning) : null, warnings.Count > 0 ? new ScrollViewer { Content = list, MaxHeight = 320, VerticalScrollBarVisibility = ScrollBarVisibility.Auto } : null));
        d.AddButton(L.T("common.ok"), d.Accept, BtnKind.Primary);
        d.ShowModal();
    }
}

/// <summary>附件的外部操作：用默认程序打开（取到本机再交给系统）</summary>
internal static class FileActions
{
    public static async Task OpenExternal(string ws, string fileId, string target)
    {
        try
        {
            var path = File.Exists(target) ? target : await ImageLoader.LocalPath(ws, fileId.Length > 0 ? "file:" + fileId : target);
            if (path == null) return;
            Shell.Open(path);
        }
        catch (Exception e) { Toast.Error(e); }
    }
}

/// <summary>全文搜索（网页版 SearchDialog.vue）：标题本地即时匹配 + /api/search 全文片段；回车打开，Ctrl+回车新标签；#标签 搜标签下的页面</summary>
internal static class SearchDialog
{
    public static void Show(string? query = null)
    {
        var ws = Workspaces.ActiveId;
        var store = Workspaces.ActiveStore;
        if (store == null || !store.LoggedIn) return;
        var f = new FloatingList(L.T("win.search.placeholder"), 680);
        var seq = 0;
        async Task Run()
        {
            var my = ++seq;
            var q = f.Input.Text.Trim();
            var results = new List<(PageMeta Page, string Snippet)>();
            if (q.Length > 0)
            {
                try
                {
                    if (q.StartsWith("#", StringComparison.Ordinal) && q.Length > 1)
                    {
                        var tag = q.Substring(1);
                        var r = tag.Contains("/") ? await Api.Get(ws, "/api/tags/pages", Json.O("tag", tag, "space", store.CurrentSpaceId)) : await Api.Get(ws, $"/api/tags/{Uri.EscapeDataString(tag)}/pages", Json.O("space", store.CurrentSpaceId));
                        results.AddRange(r.ArrOrEmpty("pages").Objs().Select(o => (PageMeta.From(o.Obj("meta") ?? o), o.Str("snippet"))));
                    }
                    else
                    {
                        var r = await Api.Get(ws, "/api/search", Json.O("q", q, "limit", "30"));
                        results.AddRange(r.ArrOrEmpty("results").Objs().Select(o => (PageMeta.From(o.Obj("meta") ?? o.Obj("page") ?? o), o.Str("snippet"))));
                    }
                }
                catch { }
            }
            if (my != seq) return;
            f.Clear();
            var local = q.Length == 0 ? new List<PageMeta>() : store.Pages.Values.Where(p => !p.Trashed && p.Title.IndexOf(q, StringComparison.OrdinalIgnoreCase) >= 0).Take(8).ToList();
            var seen = new HashSet<string>();
            foreach (var p in local.Concat(results.Select(r => r.Page)))
            {
                if (p.Id.Length == 0 || !seen.Add(p.Id)) continue;
                var snippet = results.FirstOrDefault(r => r.Page.Id == p.Id).Snippet ?? "";
                var id = p.Id;
                f.Add(PageIcon.Make(p.Icon, p.Kind, 18), p.DisplayTitle, System.Text.RegularExpressions.Regex.Replace(snippet, "<[^>]+>", ""), null, mods => MainWindow.Instance?.Workbench.OpenPage(ws, id, mods.HasFlag(ModifierKeys.Control)));
            }
            if (q.Length > 0 && seen.Count == 0) f.Header(L.T("win.search.none"));
        }
        f.Input.Changed += _ => Ui.Run(Run);
        if (query != null) f.Input.Text = query;
        Ui.Run(Run);
        f.ShowFloating();
    }
}

/// <summary>书签（§13.4、§15.1 /api/bookmarks 与 /api/bookmark-groups，旧服务器 /api/favorites）：分组改名删除、书签项菜单（打开、移到分组、移除）</summary>
internal static class Bookmarks
{
    public static async Task RenameGroup(WsStore s, JObj group)
    {
        var name = Dialogs.Prompt(L.T("common.rename"), "", group.Str("name"));
        if (name == null) return;
        try
        {
            await Api.Patch(s.Ws, s.BookmarkGroupPath(group.Str("id")), Json.O("name", name));
            await s.LoadSide();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public static async Task DeleteGroup(WsStore s, JObj group)
    {
        if (!Dialogs.Confirm(L.T("common.delete"), L.T("win.bookmark.deleteGroup", "name", group.Str("name")), L.T("common.delete"), true)) return;
        try
        {
            await Api.Delete(s.Ws, s.BookmarkGroupPath(group.Str("id")));
            await s.LoadSide();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public static async Task NewGroup(WsStore s, JObj? moveItem = null)
    {
        var name = Dialogs.Prompt(L.T("win.bookmark.newGroup"), L.T("common.name"), "");
        if (name == null) return;
        try
        {
            var r = await Api.Post(s.Ws, s.BookmarkGroupPath(), Json.O("name", name));
            if (moveItem != null && r.Obj("group")?.Str("id") is { Length: > 0 } gid) await Api.Patch(s.Ws, s.BookmarkPath(moveItem.Str("id")), Json.O("group_id", gid));
            await s.LoadSide();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public static List<MenuSpec?> ItemMenu(WsStore s, JObj item)
    {
        var id = item.Str("id");
        var moves = new List<MenuSpec> { new(L.T("win.bookmark.ungrouped"), () => Ui.Run(() => Move(s, id, ""))) };
        foreach (var g in s.BookmarkGroups)
        {
            var gid = g.Str("id");
            moves.Add(new MenuSpec(g.Str("name"), () => Ui.Run(() => Move(s, id, gid)), Checked: item.Str("group_id") == gid));
        }
        moves.Add(new MenuSpec(L.T("win.bookmark.newGroup"), () => Ui.Run(() => NewGroup(s, item)), "plus"));
        return new List<MenuSpec?>
        {
            new(L.T("common.rename"), () => Ui.Run(async () =>
            {
                var n = Dialogs.Prompt(L.T("common.rename"), "", item.Str("title"));
                if (n == null) return;
                try { await Api.Patch(s.Ws, s.BookmarkPath(id), Json.O("title", n)); await s.LoadSide(); }
                catch (Exception e) { Toast.Error(e); }
            }), "edit"),
            new(L.T("win.bookmark.moveTo"), null, "folder", Sub: moves),
            MenuSpec.Sep,
            new(L.T("win.bookmark.remove"), () => Ui.Run(async () =>
            {
                try { await Api.Delete(s.Ws, s.BookmarkPath(id)); await s.LoadSide(); }
                catch (Exception e) { Toast.Error(e); }
            }), "trash", Danger: true),
        };
    }

    private static async Task Move(WsStore s, string id, string group)
    {
        try
        {
            await Api.Patch(s.Ws, s.BookmarkPath(id), Json.O("group_id", group));
            await s.LoadSide();
        }
        catch (Exception e) { Toast.Error(e); }
    }
}
