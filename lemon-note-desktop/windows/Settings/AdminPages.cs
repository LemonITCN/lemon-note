using System.Windows;
using System.Windows.Controls;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>系统管理（服务器管理员，与网页版设置中心逐项一致）：用户、系统设置、审计、运行状态</summary>
internal static class AdminPages
{
    private static FrameworkElement Async(Func<Task<FrameworkElement>> build)
    {
        var host = new Border { Child = K.Spin(18) };
        Ui.Run(async () =>
        {
            try { host.Child = await build(); }
            catch (Exception e) { host.Child = K.Error(Errors.Text(e)); }
        });
        return host;
    }

    // ================= 用户（AdminUsers.vue） =================

    public static FrameworkElement Users(string ws, SettingsScope sc)
    {
        var host = new Border();
        async Task Load()
        {
            var r = await Api.Get(ws, "/api/admin/users");
            var col = new StackPanel();
            foreach (var u in r.ArrOrEmpty("users").Objs())
            {
                var id = u.Str("id");
                var name = u.Str("display_name", u.Str("username"));
                var admin = u.Str("role") == "admin";
                var disabled = u.Str("status") == "disabled";
                Btn? more = null;
                more = K.IconButton("more", L.T("common.more"), () => K.ShowMenuBelow(more!, new MenuSpec?[]
                {
                    new(admin ? L.T("settings.makeMember") : L.T("settings.makeAdmin"), () => Patch(id, Json.O("role", admin ? "member" : "admin")), "shield"),
                    new(disabled ? L.T("settings.enableUser") : L.T("settings.disableUser"), () => Patch(id, Json.O("status", disabled ? "active" : "disabled")), disabled ? "check" : "close", Danger: !disabled),
                    new(L.T("settings.resetPassword"), () =>
                    {
                        var pw = SK.PromptPassword(L.T("settings.resetPassword"), L.T("settings.newPassword"));
                        if (pw != null) Ui.Run(async () => { try { await Api.Post(ws, $"/api/admin/users/{id}/password", Json.O("password", pw)); Toast.Success(L.T("common.saved")); } catch (Exception e) { Toast.Error(e); } });
                    }, "key"),
                    new(L.T("settings.reset2fa"), () => Ui.Run(async () =>
                    {
                        if (!Dialogs.Confirm(L.T("settings.reset2fa"), name, L.T("common.reset"), true)) return;
                        try { await Api.Post(ws, $"/api/admin/users/{id}/reset-2fa"); Toast.Success(L.T("common.done")); }
                        catch (Exception e) { Toast.Error(e); }
                    }), "shield", Enabled: u.Bool("totp_enabled")),
                }), 15, 28);
                col.Children.Add(SK.ItemRow(K.Row(10, DK.Avatar(name, 28), K.Col(1, K.Row(6, K.Text(name, 14), admin ? SK.Tag(L.T("roles.admin")) : null, disabled ? SK.Tag(L.T("common.disabled"), TK.Danger) : null),
                    K.Faint("@" + u.Str("username") + (u.Num("last_login_at") > 0 ? " · " + Fmt.Relative(u.Num("last_login_at")) : ""), 12))), more));
            }
            host.Child = col;
        }
        void Patch(string id, JObj body) => Ui.Run(async () =>
        {
            try { await Api.Patch(ws, $"/api/admin/users/{id}", body); await Load(); }
            catch (Exception e) { Toast.Error(e); }
        });
        Ui.Run(async () => { try { await Load(); } catch (Exception e) { host.Child = K.Error(Errors.Text(e)); } });
        var add = K.Button(L.T("settings.newUser"), () =>
        {
            var d = new Dialog(L.T("settings.newUser"), 440);
            var user = new Field("", L.T("setup.username"));
            var display = new Field("", L.T("setup.displayName"));
            var pw = new PasswordField(L.T("setup.password"));
            var isAdmin = K.Check(L.T("settings.makeAdmin"), false);
            d.SetBody(K.Col(10, user, display, pw, isAdmin));
            d.AddButton(L.T("common.cancel"), d.Cancel);
            d.AddButton(L.T("common.create"), () => Ui.Run(async () =>
            {
                try
                {
                    await Api.Post(ws, "/api/admin/users", Json.O("username", user.Text.Trim(), "display_name", display.Text.Trim(), "password", pw.Password, "role", isAdmin.IsChecked == true ? "admin" : "member"));
                    d.Accept();
                    await Load();
                }
                catch (Exception e) { d.ShowError(e); }
            }), BtnKind.Primary);
            d.ShowModal();
        }, "plus");
        return SK.Section(L.T("settings.users"), L.T("settings.usersTip"), K.Left(add), host);
    }

    // ================= 系统设置（AdminSystem.vue） =================

    public static FrameworkElement System(string ws, SettingsScope sc) => Async(async () =>
    {
        var s = await Api.Get(ws, "/api/admin/settings");
        var data = s.Obj("settings") ?? s;
        void Save() => Ui.Run(async () =>
        {
            try { await Api.Put(ws, "/api/admin/settings", data); Toast.Success(L.T("common.saved")); }
            catch (Exception e) { Toast.Error(e); }
        });
        FrameworkElement Sw(string key, string label, string? tip) => SK.Row(L.T(label), SK.Switch(data.Bool(key), v => { data[key] = v; Save(); }), tip != null ? L.T(tip) : null);
        FrameworkElement Num(string key, string label, double def) => SK.Row(L.T(label), SK.Number(data.Num(key, def), v => { data[key] = v; Save(); }, 0, 100000));
        var search = data.ObjOrEmpty("web_search");
        var provider = K.Combo(new[] { ("", L.T("common.none")), ("searxng", "SearXNG"), ("tavily", "Tavily"), ("bocha", L.T("settings.bocha")) }, search.Str("provider"), v => { search["provider"] = v; data["web_search"] = search; Save(); }, 160);
        return K.Col(0,
            SK.Section(L.T("settings.security"), null,
                Sw("allow_registration", "settings.allowRegistration", "settings.allowRegistrationTip"),
                Sw("require_mfa", "settings.requireMfa", "settings.requireMfaTip"),
                Sw("public_sharing", "settings.publicSharing", "settings.publicSharingTip"),
                Num("session_idle_days", "settings.sessionIdle", 30),
                Num("session_max_days", "settings.sessionMax", 90)),
            SK.Section(L.T("settings.system"), null,
                Num("max_upload_mb", "settings.maxUpload", 100),
                Num("trash_retain_days", "settings.trashRetain", 30),
                Num("history_retain_days", "settings.historyRetain", 90)),
            SK.Section(L.T("settings.webSearch"), L.T("settings.webSearchTip"),
                SK.Row(L.T("settings.searchProvider"), provider),
                SK.Row("URL / Key", SK.Text(search.Str("endpoint", search.Str("api_key")), v => { search[search.Str("provider") == "searxng" ? "endpoint" : "api_key"] = v; data["web_search"] = search; Save(); }, "", 260))));
    });

    // ================= 审计（AdminAudit.vue） =================

    public static FrameworkElement Audit(string ws, SettingsScope sc) => Async(async () =>
    {
        var r = await Api.Get(ws, "/api/admin/audit", Json.O("limit", "300"));
        var store = Workspaces.Store(ws);
        var col = new StackPanel();
        foreach (var a in r.ArrOrEmpty("items").Concat(r.ArrOrEmpty("logs")).OfType<JObj>())
        {
            var act = a.Str("action");
            col.Children.Add(SK.ItemRow(K.Col(1, K.Text(L.Has("audit." + act) ? L.T("audit." + act) : act, 13.5),
                K.Faint(Fmt.Date(a.Num("created_at", a.Num("at")), true) + " · " + store.UserName(a.Str("actor_id", a.Str("user_id"))) + (a.Str("ip").Length > 0 ? " · " + a.Str("ip") : "") + (a.Str("target").Length > 0 ? " · " + a.Str("target") : ""), 12))));
        }
        if (col.Children.Count == 0) col.Children.Add(K.Faint(L.T("common.none")));
        return col;
    });

    // ================= 运行状态（AdminStatus.vue） =================

    public static FrameworkElement Status(string ws, SettingsScope sc)
    {
        var host = new Border();
        async Task Load()
        {
            var s = await Api.Get(ws, "/api/admin/status");
            FrameworkElement R(string label, string value) => SK.Row(L.T(label), K.Text(value, 13.5));
            host.Child = K.Col(0,
                R("settings.version", s.Str("version")),
                R("settings.uptime", TimeSpan.FromSeconds(s.Num("uptime_sec", s.Num("uptime") / 1000)).ToString(@"d\.hh\:mm")),
                R("settings.memory", Fmt.Bytes(s.Num("memory", s.Num("mem_bytes")))),
                R("settings.connections", s.Int("connections").ToString()),
                R("settings.platform", s.Str("platform", s.Str("os"))),
                R("settings.storage", s.Str("engine") + " · " + s.Str("data_dir")),
                R("settings.cacheDir", s.Str("cache_dir")),
                R("settings.lastSnapshot", s.Num("last_snapshot_at") > 0 ? Fmt.Date(s.Num("last_snapshot_at"), true) : "-"),
                R("settings.journal", s.Int("journal_segments").ToString()),
                K.Left(K.Button(L.T("settings.snapshotNow"), () => Ui.Run(async () =>
                {
                    try { await Api.Post(ws, "/api/admin/snapshot"); Toast.Success(L.T("common.done")); await Load(); }
                    catch (Exception e) { Toast.Error(e); }
                }))));
        }
        Ui.Run(async () => { try { await Load(); } catch (Exception e) { host.Child = K.Error(Errors.Text(e)); } });
        return SK.Section(L.T("settings.status"), null, host);
    }
}

/// <summary>
/// 备份（网页版 BackupSection.vue 与 backup/*）：目标列表（启用停用、立即备份、测试、编辑、删除）、目标编辑器（七种存储、全量 / 增量镜像、计划、保留、分卷、加密）、
/// 最近运行（详情、取消）、备份列表（读取口令、校验、恢复到新目录）、百度网盘授权。
/// </summary>
internal static class BackupPages
{
    private static readonly string[] KindOrder = { "local", "s3", "cos", "oss", "webdav", "sftp", "baidu" };

    private static readonly Dictionary<string, (string Key, string Type, bool Optional)[]> Kinds = new()
    {
        ["local"] = new[] { ("path", "text", false) },
        ["s3"] = new[] { ("endpoint", "text", false), ("region", "text", true), ("bucket", "text", false), ("prefix", "text", true), ("access_key", "text", false), ("secret_key", "password", false), ("use_ssl", "switch", false), ("path_style", "switch", false) },
        ["cos"] = new[] { ("region", "text", false), ("bucket", "text", false), ("prefix", "text", true), ("secret_id", "text", false), ("secret_key", "password", false) },
        ["oss"] = new[] { ("region", "text", false), ("bucket", "text", false), ("prefix", "text", true), ("access_key_id", "text", false), ("access_key_secret", "password", false), ("endpoint", "text", true), ("internal", "switch", false) },
        ["webdav"] = new[] { ("url", "text", false), ("username", "text", false), ("password", "password", false), ("prefix", "text", true) },
        ["sftp"] = new[] { ("host", "text", false), ("port", "number", false), ("username", "text", false), ("password", "password", true), ("private_key", "textarea", true), ("passphrase", "password", true), ("path", "text", true), ("host_key_sha256", "text", true) },
        ["baidu"] = new[] { ("app_key", "text", false), ("secret_key", "password", false), ("app_name", "text", false), ("prefix", "text", true) },
    };

    public static FrameworkElement Build(string ws, SettingsScope sc)
    {
        var targets = new StackPanel();
        var runs = new StackPanel();
        async Task Load()
        {
            targets.Children.Clear();
            runs.Children.Clear();
            var t = await Api.Get(ws, "/api/admin/backup/targets");
            foreach (var x in t.ArrOrEmpty("targets").Objs()) targets.Children.Add(K.Margin(TargetCard(ws, x, () => Ui.Run(Load)), 0, 0, 0, 8));
            if (targets.Children.Count == 0) targets.Children.Add(K.Faint(L.T("backup.noTargets")));
            var r = await Api.Get(ws, "/api/admin/backup/runs", Json.O("limit", "20"));
            foreach (var run in r.ArrOrEmpty("runs").Objs())
            {
                var id = run.Str("id");
                var st = run.Str("status");
                runs.Children.Add(SK.ItemRow(K.Col(1, K.Row(6, K.Text(L.Has("backup.runKinds." + run.Str("kind")) ? L.T("backup.runKinds." + run.Str("kind")) : run.Str("kind"), 13.5), SK.Tag(L.Has("backup.status." + st) ? L.T("backup.status." + st) : st, st == "failed" ? TK.Danger : st == "success" ? TK.Success : TK.Text2)),
                    K.Faint(Fmt.Date(run.Num("started_at"), true) + " · " + run.Str("target_name") + (run.Num("bytes") > 0 ? " · " + Fmt.Bytes(run.Num("bytes")) : ""), 12)),
                    K.Button(L.T("common.open"), () => RunDetail(ws, id)),
                    st == "running" ? K.Button(L.T("backup.cancelRun"), () => Ui.Run(async () => { try { await Api.Post(ws, $"/api/admin/backup/runs/{id}/cancel"); await Load(); } catch (Exception e) { Toast.Error(e); } })) : null));
            }
        }
        Ui.Run(async () => { try { await Load(); } catch (Exception e) { targets.Children.Add(K.Error(Errors.Text(e))); } });
        sc.Every(5000, () => Ui.Run(async () => { try { await Load(); } catch { } }));
        return K.Col(0,
            SK.Section(L.T("backup.targets"), L.T("backup.targetsTip"), targets, K.Left(K.Button(L.T("backup.newTarget"), () => Editor(ws, null, () => Ui.Run(Load)), "plus"))),
            SK.Section(L.T("backup.recentRuns"), null, runs));
    }

    private static FrameworkElement TargetCard(string ws, JObj x, Action reload)
    {
        var id = x.Str("id");
        var enabled = x.Bool("enabled");
        Btn? more = null;
        more = K.IconButton("more", L.T("common.more"), () => K.ShowMenuBelow(more!, new MenuSpec?[]
        {
            new(L.T("common.edit"), () => Editor(ws, x, reload), "edit"),
            new(L.T("backup.test"), () => Ui.Run(async () => { try { await Api.Post(ws, $"/api/admin/backup/targets/{id}/test"); Toast.Success(L.T("backup.testOk")); } catch (Exception e) { Toast.Error(e); } }), "check"),
            new(L.T("backup.backups"), () => BackupList(ws, x), "archive"),
            x.Str("kind") == "baidu" ? new(L.T("backup.baiduAuth"), () => BaiduAuth(ws, id), "key") : null,
            new(enabled ? L.T("backup.disable") : L.T("backup.enable"), () => Ui.Run(async () => { try { await Api.Put(ws, $"/api/admin/backup/targets/{id}", Json.O("enabled", !enabled)); reload(); } catch (Exception e) { Toast.Error(e); } })),
            MenuSpec.Sep,
            new(L.T("backup.deleteTarget"), () => Ui.Run(async () =>
            {
                if (!Dialogs.Confirm(L.T("backup.deleteTarget"), L.T("backup.deleteTargetMsg", "name", x.Str("name")), L.T("common.delete"), true)) return;
                try { await Api.Delete(ws, $"/api/admin/backup/targets/{id}"); reload(); }
                catch (Exception e) { Toast.Error(e); }
            }), "trash", Danger: true),
        }), 15, 28);
        var sch = x.ObjOrEmpty("schedule");
        var schText = sch.Str("kind") switch
        {
            "hourly" => L.T("backup.schHourly", "n", sch.Int("every_hours", 6)),
            "daily" => L.T("backup.schDaily", "at", sch.Str("at")),
            "weekly" => L.T("backup.schWeekly", "days", string.Join("", sch.ArrOrEmpty("weekdays").Select(d => L.T("backup.wd." + Json.AsString(d)))), "at", sch.Str("at")),
            _ => L.T("backup.sch.manual"),
        };
        return SK.Card(SK.ItemRow(K.Col(2,
            K.Row(6, K.Text(x.Str("name"), 14.5, TK.Text, FontWeights.SemiBold), SK.Tag(L.T("backup.kinds." + x.Str("kind"))), SK.Tag(x.Str("mode") == "mirror" ? L.T("backup.modeMirror") : L.T("backup.modeFull")), x.ObjOrEmpty("encryption").Bool("enabled") ? SK.Tag(L.T("backup.encrypted")) : null, !enabled ? SK.Tag(L.T("backup.disabled"), TK.Text3) : null),
            K.Faint(schText + (x.Num("next_at") > 0 ? " · " + L.T("backup.next", "at", Fmt.Date(x.Num("next_at"), true)) : ""), 12)),
            K.Button(L.T("backup.runNow"), () => Ui.Run(async () => { try { await Api.Post(ws, $"/api/admin/backup/targets/{id}/run"); Toast.Info(L.T("backup.status.running")); reload(); } catch (Exception e) { Toast.Error(e); } }), "play"), more), !enabled);
    }

    private static void Editor(string ws, JObj? x, Action saved)
    {
        var d = new Dialog(x == null ? L.T("backup.newTarget") : L.T("backup.editTarget"), 620, 680, resizable: true);
        var kind = x?.Str("kind") ?? "local";
        var config = x?.ObjOrEmpty("config").Clone() ?? new JObj();
        var name = new Field(x?.Str("name") ?? "", L.T("backup.namePh"));
        var mode = new Segmented(new[] { ("full", L.T("backup.modeFull")), ("mirror", L.T("backup.modeMirror")) }, x?.Str("mode") ?? "full");
        var sch = x?.ObjOrEmpty("schedule").Clone() ?? Json.O("kind", "daily", "at", "03:00", "every_hours", 6, "weekdays", Json.A(0));
        var ret = x?.ObjOrEmpty("retention").Clone() ?? Json.O("kind", "last", "keep_last", 7, "daily", 7, "weekly", 4, "monthly", 6, "volume_mb", 1024);
        var encOn = K.Check(L.T("backup.encrypt"), x?.ObjOrEmpty("encryption").Bool("enabled") ?? false);
        var encPw = new PasswordField(x?.ObjOrEmpty("encryption").Bool("has_password") == true ? L.T("backup.passwordKeep") : L.T("backup.passwordPh"));
        var fields = new StackPanel();
        void RenderFields()
        {
            fields.Children.Clear();
            foreach (var (key, type, optional) in Kinds[kind])
            {
                var label = L.Has("backup.f." + key) ? L.T("backup.f." + key) : key;
                var tip = L.Has("backup.tip." + key) ? L.T("backup.tip." + key) : null;
                UIElement control;
                switch (type)
                {
                    case "switch":
                        control = K.Left(K.Check("", config.Bool(key, key == "use_ssl"), v => config[key] = v));
                        break;
                    case "password":
                    {
                        var p = new PasswordField(config.Str(key) == "********" ? L.T("settings.keySet") : "");
                        p.Box.PasswordChanged += (_, _) => config[key] = p.Password.Length > 0 ? p.Password : "********";
                        control = p;
                        break;
                    }
                    case "textarea":
                    {
                        var t = SK.Area(config.Str(key), 4);
                        t.TextChanged += (_, _) => config[key] = t.Text;
                        control = t;
                        break;
                    }
                    case "number":
                    {
                        var f = new Field(Json.FormatNumber(config.Num(key, 22)));
                        f.Changed += v => config[key] = double.TryParse(v, out var n) ? n : 0;
                        control = f;
                        break;
                    }
                    default:
                    {
                        var f = new Field(config.Str(key));
                        f.Changed += v => config[key] = v;
                        control = f;
                        break;
                    }
                }
                fields.Children.Add(K.Margin(SK.Field(label, control, tip, optional), 0, 0, 0, 8));
            }
        }
        var kindBox = K.Combo(KindOrder.Select(k => (k, L.T("backup.kinds." + k))), kind, v =>
        {
            kind = v;
            config = new JObj();
            RenderFields();
        }, 200);
        kindBox.IsEnabled = x == null;
        RenderFields();
        var schKind = K.Combo(new[] { "manual", "hourly", "daily", "weekly" }.Select(k => (k, L.T("backup.sch." + k))), sch.Str("kind", "daily"), v => sch["kind"] = v, 160);
        var at = new Field(sch.Str("at", "03:00")) { Width = 90 };
        at.Changed += v => sch["at"] = v;
        var hours = new Field(Json.FormatNumber(sch.Num("every_hours", 6))) { Width = 70 };
        hours.Changed += v => sch["every_hours"] = double.TryParse(v, out var n) ? n : 6;
        var days = new WrapPanel();
        foreach (var dd in new[] { 1, 2, 3, 4, 5, 6, 0 })
        {
            var day = dd;
            days.Children.Add(K.Check(L.T("backup.wd." + day), sch.ArrOrEmpty("weekdays").Select(v => (int)Json.AsNumber(v)).Contains(day), v =>
            {
                var set = new HashSet<int>(sch.ArrOrEmpty("weekdays").Select(w => (int)Json.AsNumber(w)));
                if (v) set.Add(day);
                else set.Remove(day);
                sch["weekdays"] = Json.A(set.OrderBy(i => i));
            }));
        }
        Field N(string key, double def)
        {
            var f = new Field(Json.FormatNumber(ret.Num(key, def))) { Width = 80 };
            f.Changed += v => ret[key] = double.TryParse(v, out var n) ? n : def;
            return f;
        }
        var retKind = new Segmented(new[] { ("last", L.T("backup.keepLast")), ("tiered", L.T("backup.tiered")) }, ret.Str("kind", "last"));
        retKind.Changed += v => ret["kind"] = v;
        var test = new Border();
        d.SetBody(K.Col(10,
            SK.Field(L.T("common.name"), name),
            SK.Field(L.T("backup.kind"), kindBox),
            fields,
            SK.Field(L.T("backup.mode"), K.Left(mode), L.T("backup.modeTip")),
            SK.Field(L.T("backup.schedule"), K.Row(8, schKind, K.Text(L.T("backup.at"), 13, TK.Text2), at, K.Text(L.T("backup.everyHours"), 13, TK.Text2), hours)),
            days,
            SK.Field(L.T("backup.retention"), K.Col(6, K.Left(retKind), K.Row(8, K.Text(L.T("backup.keepCount"), 13, TK.Text2), N("keep_last", 7), K.Text(L.T("backup.daily"), 13, TK.Text2), N("daily", 7), K.Text(L.T("backup.weekly"), 13, TK.Text2), N("weekly", 4), K.Text(L.T("backup.monthly"), 13, TK.Text2), N("monthly", 6)))),
            SK.Field(L.T("backup.volume"), K.Left(N("volume_mb", 1024)), L.T("backup.volumeTip")),
            K.Row(6, encOn, K.Info(L.T("backup.encryptTip"))), encPw,
            test), scroll: true);
        JObj Body()
        {
            var b = Json.O("name", name.Text.Trim(), "kind", kind, "config", config, "mode", mode.Value, "schedule", sch, "retention", ret, "enabled", x?.Bool("enabled") ?? true,
                "encryption", Json.O("enabled", encOn.IsChecked == true));
            if (encPw.Password.Length > 0) b.ObjOrEmpty("encryption")["password"] = encPw.Password;
            return b;
        }
        d.AddButton(L.T("backup.test"), () => Ui.Run(async () =>
        {
            d.ClearError();
            try
            {
                var r = await Api.Post(ws, "/api/admin/backup/test", Json.O("id", x?.Str("id") ?? "", "kind", kind, "config", config));
                test.Child = r.Str("host_key").Length > 0
                    ? K.Row(8, K.Text(L.T("backup.hostKey") + r.Str("host_key"), 12.5, TK.Text2), K.Button(L.T("backup.trust"), () => { config["host_key_sha256"] = r.Str("host_key"); RenderFields(); }))
                    : (UIElement)K.Text(L.T("backup.testOk"), 13, TK.Success);
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Ghost);
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("common.save"), () => Ui.Run(async () =>
        {
            d.ClearError();
            if (encOn.IsChecked == true && encPw.Password.Length > 0 && encPw.Password.Length < 8) { d.ShowError(L.T("backup.passwordShort")); return; }
            try
            {
                if (x == null) await Api.Post(ws, "/api/admin/backup/targets", Body());
                else await Api.Put(ws, $"/api/admin/backup/targets/{x.Str("id")}", Body());
                d.Accept();
                saved();
            }
            catch (Exception e) { d.ShowError(e); }
        }), BtnKind.Primary);
        d.ShowModal();
    }

    private static void RunDetail(string ws, string id)
    {
        var d = new Dialog(L.T("backup.recentRuns"), 600, 520, resizable: true);
        var body = new Border { Child = K.Spin() };
        d.SetBody(K.Scroll(body));
        d.AddButton(L.T("common.close"), d.Cancel, BtnKind.Primary);
        d.Loaded += (_, _) => Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Get(ws, $"/api/admin/backup/runs/{id}");
                var run = r.Obj("run") ?? r;
                body.Child = K.Col(6,
                    DK.Pair(L.T("backup.status." + run.Str("status")), run.Str("message", run.Str("error"))),
                    DK.Pair(L.T("backup.files"), run.Int("files").ToString()),
                    DK.Pair(L.T("settings.storage"), Fmt.Bytes(run.Num("bytes"))),
                    DK.Pair(L.T("common.unknown"), Fmt.Date(run.Num("started_at"), true) + " → " + Fmt.Date(run.Num("finished_at"), true)),
                    K.Selectable(string.Join("\n", run.ArrOrEmpty("log").Strs().Concat(run.ArrOrEmpty("warnings").Objs().Select(w => w.Str("message")))), 12, TK.Text2, mono: true));
            }
            catch (Exception e) { body.Child = K.Error(Errors.Text(e)); }
        });
        d.ShowModal();
    }

    private static void BackupList(string ws, JObj target)
    {
        var id = target.Str("id");
        var d = new Dialog(L.T("backup.backupsOf", "name", target.Str("name")), 680, 560, resizable: true);
        var list = new StackPanel();
        var pw = new PasswordField(L.T("backup.password"));
        async Task Load()
        {
            list.Children.Clear();
            try
            {
                var r = pw.Password.Length > 0 ? await Api.Post(ws, $"/api/admin/backup/targets/{id}/backups", Json.O("password", pw.Password)) : await Api.Get(ws, $"/api/admin/backup/targets/{id}/backups");
                var items = r.ArrOrEmpty("backups").Objs().ToList();
                if (items.Count == 0) list.Children.Add(K.Faint(L.T("backup.noBackups")));
                foreach (var b in items)
                {
                    var bname = b.Str("name");
                    list.Children.Add(SK.ItemRow(K.Col(1, K.Text(bname, 13.5), K.Faint(Fmt.Date(b.Num("created_at", b.Num("time")), true) + " · " + Fmt.Bytes(b.Num("size")) + (b.Int("volumes") > 1 ? " · " + L.T("backup.volumes", "n", b.Int("volumes")) : ""), 12)),
                        K.Button(L.T("backup.verify"), () => Ui.Run(async () =>
                        {
                            try { await Api.Post(ws, $"/api/admin/backup/targets/{id}/verify", Json.O("backup", bname, "password", pw.Password)); Toast.Info(L.T("backup.status.running")); }
                            catch (Exception e) { d.ShowError(e); }
                        })),
                        K.Button(L.T("backup.restore"), () =>
                        {
                            var to = Dialogs.Prompt(L.T("backup.restoreTitle", "name", bname), L.T("backup.restoreTo"), "", L.T("backup.startRestore"), L.T("backup.restoreToPh"));
                            if (to == null) return;
                            Ui.Run(async () =>
                            {
                                try { await Api.Post(ws, $"/api/admin/backup/targets/{id}/restore", Json.O("backup", bname, "to", to, "password", pw.Password)); Toast.Info(L.T("backup.status.running")); }
                                catch (Exception e) { d.ShowError(e); }
                            });
                        })));
                }
            }
            catch (Exception e) { list.Children.Add(K.Error(Errors.Text(e))); }
        }
        pw.Submitted += () => Ui.Run(Load);
        d.SetBody(K.Col(10, target.ObjOrEmpty("encryption").Bool("enabled") ? K.Row(8, K.Grow(pw), K.Button(L.T("backup.unlockList"), () => Ui.Run(Load))) : null, K.Faint(L.T("backup.restoreTip"), 12.5, true), K.Scroll(list)));
        d.AddButton(L.T("common.close"), d.Cancel, BtnKind.Primary);
        d.Loaded += (_, _) => Ui.Run(Load);
        d.ShowModal();
    }

    /// <summary>百度网盘设备码授权（网页版 BaiduAuth.vue）</summary>
    private static void BaiduAuth(string ws, string id)
    {
        var d = new Dialog(L.T("backup.baiduAuth"), 460);
        var body = new Border { Child = K.Spin() };
        d.SetBody(body);
        System.Windows.Threading.DispatcherTimer? timer = null;
        d.AddButton(L.T("common.close"), d.Cancel, BtnKind.Primary);
        d.Loaded += (_, _) => Ui.Run(async () =>
        {
            try
            {
                var r = await Api.Post(ws, $"/api/admin/backup/targets/{id}/baidu/device");
                var qrImg = await SK.QrOf(r.Str("qrcode_url", r.Str("verification_url")));
                body.Child = K.Col(10, K.Text(L.T("backup.baiduTip"), 13, TK.Text2, wrap: true), qrImg != null ? SK.Qr(qrImg, 180) : null,
                    K.Text(r.Str("user_code"), 22, TK.Text, FontWeights.SemiBold), SK.Copyable(r.Str("verification_url")), K.Faint(L.T("backup.baiduWaiting")));
                timer = Ui.Every(Math.Max(3, r.Int("interval", 5)) * 1000, () => Ui.Run(async () =>
                {
                    try
                    {
                        var p = await Api.Post(ws, $"/api/admin/backup/targets/{id}/baidu/poll");
                        if (!p.Bool("authorized") && p.Str("status") != "ok") return;
                        timer?.Stop();
                        Toast.Success(L.T("backup.baiduOk"));
                        d.Accept();
                    }
                    catch { }
                }));
            }
            catch (Exception e) { body.Child = K.Error(Errors.Text(e)); }
        });
        d.Closed += (_, _) => timer?.Stop();
        d.ShowModal();
    }
}
