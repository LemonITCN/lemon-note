using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 单元格编辑（网页版 CellEditor.vue，放在弹出层里）：文本类直接输入（回车或关闭时保存）、单选 / 多选 / 状态（搜索、勾选、新建选项）、
/// 日期（月历 + 结束日期）、人员、关联（搜索对方数据库的行）、文件（添加本机文件、移除）；复选框点了直接切换；计算属性不能编辑。
/// </summary>
internal static class CellEditor
{
    public static void Edit(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var type = prop.Str("type");
        if (!db.CanEdit || DbKit.ComputedTypes.Contains(type)) return;
        if (type == "checkbox")
        {
            Ui.Run(() => db.SetProp(row, prop.Str("id"), !(row.Obj("props")?[prop.Str("id")] is bool b && b)));
            return;
        }
        switch (type)
        {
            case "select":
            case "status":
            case "multi_select":
                Options(db, row, prop, anchor);
                break;
            case "date":
                Date(db, row, prop, anchor);
                break;
            case "person":
                People(db, row, prop, anchor);
                break;
            case "relation":
                Relation(db, row, prop, anchor);
                break;
            case "files":
                Files(db, row, prop, anchor);
                break;
            default:
                Text(db, row, prop, anchor);
                break;
        }
    }

    private static object? Raw(JObj row, JObj prop) => prop.Str("type") == "title" ? row.Str("title") : row.Obj("props")?[prop.Str("id")];

    private static List<string> Selected(JObj row, JObj prop) => Raw(row, prop) switch
    {
        JArr a => a.Strs(),
        string s when s.Length > 0 => new List<string> { s },
        _ => new List<string>(),
    };

    // ---------- 文本、数字、网址、邮箱、电话 ----------

    private static void Text(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var type = prop.Str("type");
        var initial = Json.AsString(Raw(row, prop));
        var multi = type == "text";
        var field = new Field(initial, type == "title" ? L.T("common.untitled") : "", false, multi) { Width = Math.Max(240, anchor.ActualWidth) };
        if (multi)
        {
            field.Box.MinHeight = 60;
            field.Box.MaxHeight = 240;
        }
        var done = false;
        Popup? pop = null;
        void Commit()
        {
            if (done) return;
            done = true;
            var v = field.Text.Trim();
            if (v == initial.Trim()) return;
            object? val;
            if (type == "number")
            {
                if (v.Length == 0) val = null;
                else if (double.TryParse(v.Replace(",", ""), NumberStyles.Float, CultureInfo.InvariantCulture, out var n) || double.TryParse(v, NumberStyles.Float, CultureInfo.CurrentCulture, out n)) val = n;
                else
                {
                    Toast.Error(L.T("win.db.badNumber"));
                    return;
                }
            }
            else val = v.Length == 0 ? null : v;
            Ui.Run(() => db.SetProp(row, prop.Str("id"), type == "title" ? v : val));
        }
        field.Submitted += () => { Commit(); if (pop != null) pop.IsOpen = false; };
        field.Box.PreviewKeyDown += (_, e) =>
        {
            // 多行文本：Ctrl+回车保存
            if (multi && e.Key == Key.Enter && Keyboard.Modifiers == ModifierKeys.Control)
            {
                e.Handled = true;
                Commit();
                if (pop != null) pop.IsOpen = false;
            }
        };
        pop = DbPopup.Show(anchor, field, 240, PlacementMode.Bottom, Commit);
        DbPopup.FocusFirst(pop, field.Box);
    }

    // ---------- 选项 ----------

    private static void Options(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var pid = prop.Str("id");
        var multi = prop.Str("type") == "multi_select";
        var search = new Field("", L.T("db.searchOrCreate"));
        var list = new StackPanel();
        var chips = new WrapPanel { Margin = new Thickness(0, 0, 0, 6) };
        Popup? pop = null;
        var selected = Selected(row, prop);
        void Render()
        {
            var p = db.Prop(pid) ?? prop;
            chips.Children.Clear();
            foreach (var id in selected)
            {
                var o = p.ArrOrEmpty("options").Objs().FirstOrDefault(x => x.Str("id") == id);
                if (o != null) chips.Children.Add(DbCell.Tag(o.Str("name"), o.Str("color", "gray"), p.Str("type") == "status"));
            }
            chips.Visibility = chips.Children.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
            list.Children.Clear();
            var q = search.Text.Trim();
            var opts = p.ArrOrEmpty("options").Objs().Where(o => q.Length == 0 || o.Str("name").IndexOf(q, StringComparison.CurrentCultureIgnoreCase) >= 0).ToList();
            string? lastGroup = null;
            foreach (var o in opts)
            {
                if (p.Str("type") == "status" && o.Str("group") != lastGroup)
                {
                    lastGroup = o.Str("group");
                    var gh = K.Text(L.T("db." + (lastGroup.Length > 0 ? lastGroup : "todo")), 11.5, TK.Text3, FontWeights.Medium);
                    gh.Margin = new Thickness(8, 6, 0, 2);
                    list.Children.Add(gh);
                }
                var oid = o.Str("id");
                var on = selected.Contains(oid);
                var content = K.Row(6, DbCell.Tag(o.Str("name"), o.Str("color", "gray"), p.Str("type") == "status"), K.Spacer(), on ? K.Icon("check", 14, TK.Accent) : null);
                list.Children.Add(DbPopup.Row(content, () => Pick(oid)));
            }
            if (q.Length > 0 && !p.ArrOrEmpty("options").Objs().Any(o => string.Equals(o.Str("name"), q, StringComparison.CurrentCultureIgnoreCase)))
                list.Children.Add(DbPopup.Row(K.Row(6, K.Icon("plus", 14, TK.Text2), K.Text(L.T("db.createOption", "name", q), 13.5)), () => Ui.Run(() => Create(q))));
            if (list.Children.Count == 0) list.Children.Add(K.Margin(K.Faint(L.T("win.db.noOptions")), 8, 6, 8, 6));
        }
        void Pick(string oid)
        {
            if (multi)
            {
                selected = selected.Contains(oid) ? selected.Where(x => x != oid).ToList() : selected.Concat(new[] { oid }).ToList();
                Ui.Run(() => db.SetProp(row, pid, Json.A(selected)));
                Render();
            }
            else
            {
                var next = selected.FirstOrDefault() == oid ? null : oid;
                Ui.Run(() => db.SetProp(row, pid, next));
                if (pop != null) pop.IsOpen = false;
            }
        }
        async Task Create(string name)
        {
            var next = db.Schema.Clone();
            var p = next.ArrOrEmpty("properties").Objs().FirstOrDefault(x => x.Str("id") == pid);
            if (p == null) return;
            var opts = p.Arr("options") ?? new JArr();
            var o = Json.O("id", DbKit.NewOptionId(), "name", name, "color", DbKit.Colors[opts.Count % DbKit.Colors.Length]);
            if (p.Str("type") == "status") o["group"] = "todo";
            opts.Add(o);
            p["options"] = opts;
            if (!await db.SaveSchema(next)) return;
            search.Text = "";
            Pick(o.Str("id"));
        }
        search.Changed += _ => Render();
        search.Submitted += () =>
        {
            var q = search.Text.Trim();
            if (q.Length == 0) return;
            var p = db.Prop(pid) ?? prop;
            var exact = p.ArrOrEmpty("options").Objs().FirstOrDefault(o => string.Equals(o.Str("name"), q, StringComparison.CurrentCultureIgnoreCase))
                ?? p.ArrOrEmpty("options").Objs().FirstOrDefault(o => o.Str("name").IndexOf(q, StringComparison.CurrentCultureIgnoreCase) >= 0);
            if (exact != null) Pick(exact.Str("id"));
            else Ui.Run(() => Create(q));
        };
        Render();
        var sv = K.Scroll(list);
        sv.MaxHeight = 320;
        pop = DbPopup.Show(anchor, K.Col(6, chips, search, sv), 260);
        DbPopup.FocusFirst(pop, search.Box);
    }

    // ---------- 日期 ----------

    private static void Date(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var pid = prop.Str("id");
        var raw = Raw(row, prop);
        var start = new Field(DbKit.StartDate(raw), "2026-12-03");
        var end = new Field(DbKit.EndDate(raw), "2026-12-31");
        var withEnd = K.Check(L.T("db.endDate"), DbKit.EndDate(raw).Length > 0);
        var picker = new MonthPicker(DbKit.ParseDate(DbKit.StartDate(raw)));
        var pickingEnd = false;
        void SyncEnd() => end.Visibility = withEnd.IsChecked == true ? Visibility.Visible : Visibility.Collapsed;
        SyncEnd();
        withEnd.Checked += (_, _) => { SyncEnd(); pickingEnd = true; };
        withEnd.Unchecked += (_, _) => { SyncEnd(); pickingEnd = false; };
        start.Box.GotKeyboardFocus += (_, _) => { pickingEnd = false; picker.Select(DbKit.ParseDate(start.Text)); };
        end.Box.GotKeyboardFocus += (_, _) => { pickingEnd = true; picker.Select(DbKit.ParseDate(end.Text)); };
        picker.Picked += d =>
        {
            if (pickingEnd && withEnd.IsChecked == true) end.Text = DbKit.Key(d);
            else
            {
                start.Text = DbKit.Key(d);
                if (withEnd.IsChecked == true) pickingEnd = true;
            }
        };
        var initial = Json.Canonical(raw);
        void Save()
        {
            object? v;
            var s = start.Text.Trim();
            var e = end.Text.Trim();
            if (s.Length == 0) v = null;
            else if (DbKit.ParseDate(s) == null && !s.Contains(':')) { Toast.Error(L.T("win.db.badDate")); return; }
            else v = withEnd.IsChecked == true && e.Length > 0 ? Json.O("start", s, "end", e) : Json.O("start", s);
            if (Json.Canonical(v) == initial) return;
            Ui.Run(() => db.SetProp(row, pid, v));
        }
        Popup? pop = null;
        var clear = K.Link(L.T("win.db.clear"), () =>
        {
            start.Text = "";
            end.Text = "";
            if (pop != null) pop.IsOpen = false;
        });
        start.Submitted += () => { if (pop != null) pop.IsOpen = false; };
        end.Submitted += () => { if (pop != null) pop.IsOpen = false; };
        pop = DbPopup.Show(anchor, K.Col(8, start, end, picker, K.Row(8, withEnd, K.Spacer(), clear)), 252, PlacementMode.Bottom, Save);
    }

    // ---------- 人员 ----------

    private static void People(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var pid = prop.Str("id");
        var store = Workspaces.Store(db.Ws);
        var search = new Field("", L.T("common.search"));
        var list = new StackPanel();
        var selected = Selected(row, prop);
        void Render()
        {
            list.Children.Clear();
            var q = search.Text.Trim();
            foreach (var u in store.Users.Where(u => q.Length == 0 || u.Str("display_name").IndexOf(q, StringComparison.CurrentCultureIgnoreCase) >= 0 || u.Str("username").IndexOf(q, StringComparison.OrdinalIgnoreCase) >= 0))
            {
                var uid = u.Str("id");
                var on = selected.Contains(uid);
                var name = u.Str("display_name", u.Str("username"));
                list.Children.Add(DbPopup.Row(K.Row(8, K.Text(name, 13.5), K.Faint("@" + u.Str("username")), K.Spacer(), on ? K.Icon("check", 14, TK.Accent) : null), () =>
                {
                    selected = on ? selected.Where(x => x != uid).ToList() : selected.Concat(new[] { uid }).ToList();
                    Ui.Run(() => db.SetProp(row, pid, Json.A(selected)));
                    Render();
                }));
            }
            if (list.Children.Count == 0) list.Children.Add(K.Margin(K.Faint(L.T("common.none")), 8, 6, 8, 6));
        }
        search.Changed += _ => Render();
        Render();
        Ui.Run(async () =>
        {
            await store.LoadUsers();
            Render();
        });
        var sv = K.Scroll(list);
        sv.MaxHeight = 300;
        var pop = DbPopup.Show(anchor, K.Col(6, search, sv), 260);
        DbPopup.FocusFirst(pop, search.Box);
    }

    // ---------- 关联 ----------

    private static void Relation(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var pid = prop.Str("id");
        var target = prop.Str("database_id");
        var search = new Field("", L.T("win.db.relationSearch"));
        var list = new StackPanel();
        var selected = Selected(row, prop);
        var titles = new Dictionary<string, string>(StringComparer.Ordinal);
        var computed = row.Obj("computed")?.Arr(pid);
        for (var i = 0; i < selected.Count; i++) titles[selected[i]] = computed != null && i < computed.Count ? Json.AsString(computed[i]) : "";
        List<JObj> found = new();
        var qseq = 0;
        System.Windows.Threading.DispatcherTimer? timer = null;
        void Render()
        {
            list.Children.Clear();
            // 已关联的排在前面
            foreach (var id in selected)
            {
                var t = titles.TryGetValue(id, out var tt) && tt.Length > 0 ? tt : L.T("common.untitled");
                var rid = id;
                list.Children.Add(DbPopup.Row(K.Row(8, K.Icon("page", 15, TK.Text2), K.Grow(K.Text(t, 13.5)), K.Icon("check", 14, TK.Accent)), () => Toggle(rid, t)));
            }
            foreach (var r in found.Where(r => !selected.Contains(r.Str("id"))))
            {
                var rid = r.Str("id");
                var t = r.Str("title").Length > 0 ? r.Str("title") : L.T("common.untitled");
                list.Children.Add(DbPopup.Row(K.Row(8, K.Icon("page", 15, TK.Text2), K.Grow(K.Text(t, 13.5))), () => Toggle(rid, t)));
            }
            if (list.Children.Count == 0) list.Children.Add(K.Margin(K.Faint(target.Length == 0 ? L.T("win.db.noRelatedDb") : L.T("common.none")), 8, 6, 8, 6));
        }
        void Toggle(string id, string title)
        {
            titles[id] = title;
            selected = selected.Contains(id) ? selected.Where(x => x != id).ToList() : selected.Concat(new[] { id }).ToList();
            Ui.Run(() => db.SetProp(row, pid, Json.A(selected)));
            Render();
        }
        async Task Search()
        {
            if (target.Length == 0) return;
            var my = ++qseq;
            try
            {
                var r = await Api.Post(db.Ws, $"/api/databases/{target}/query", Json.O("search", search.Text.Trim(), "limit", 30));
                if (my != qseq) return;
                found = r.ArrOrEmpty("rows").Objs().ToList();
                if (r.Arr("groups") is { } gs) found.AddRange(gs.Objs().SelectMany(g => g.ArrOrEmpty("rows").Objs()));
            }
            catch { found = new List<JObj>(); }
            Render();
        }
        search.Changed += _ =>
        {
            timer?.Stop();
            timer = Ui.After(150, () => Ui.Run(Search));
        };
        Render();
        Ui.Run(Search);
        var sv = K.Scroll(list);
        sv.MaxHeight = 320;
        var pop = DbPopup.Show(anchor, K.Col(6, search, sv), 300, PlacementMode.Bottom, () => timer?.Stop());
        DbPopup.FocusFirst(pop, search.Box);
    }

    // ---------- 文件 ----------

    private static void Files(DbState db, JObj row, JObj prop, FrameworkElement anchor)
    {
        var pid = prop.Str("id");
        var list = new StackPanel();
        JArr Current() => (Raw(row, prop) as JArr ?? new JArr()).Objs().Select(o => (object?)o.Clone()).Aggregate(new JArr(), (a, x) => a.Push(x));
        void Render()
        {
            list.Children.Clear();
            var files = Current();
            for (var i = 0; i < files.Count; i++)
            {
                var f = (JObj)files[i]!;
                var idx = i;
                var name = f.Str("name", L.T("editor.file"));
                var open = new Btn { Child = K.Row(6, K.Icon(FileIcons.For(name), 15, TK.Text2), K.Grow(K.Text(name, 13.5))), Padding = new Thickness(6, 3, 6, 3), CornerRadius = new CornerRadius(Theme.RadiusS) };
                open.Click += () =>
                {
                    if (f.Str("file_id").Length > 0) MainWindow.Instance?.Workbench.OpenFile("file:" + f.Str("file_id"), name);
                    else if (f.Str("url").Length > 0) Shell.OpenUrl(f.Str("url"));
                };
                var rm = K.IconButton("close", L.T("common.remove"), () =>
                {
                    var l = Current();
                    l.RemoveAt(idx);
                    Ui.Run(async () =>
                    {
                        await db.SetProp(row, pid, l);
                        Render();
                    });
                }, 12, 22);
                list.Children.Add(K.Row(4, K.Grow(open), rm));
            }
            if (files.Count == 0) list.Children.Add(K.Margin(K.Faint(L.T("common.none")), 6, 4, 6, 4));
        }
        var add = K.Button(L.T("win.db.addFile"), () => Ui.Run(async () =>
        {
            var dlg = new Microsoft.Win32.OpenFileDialog { Multiselect = true, Title = L.T("win.db.addFile") };
            if (dlg.ShowDialog() != true) return;
            var l = Current();
            foreach (var path in dlg.FileNames)
            {
                try
                {
                    var r = await Core.Obj("api.upload", Json.O("ws", db.Ws, "local_path", path, "page_id", row.Str("id"), "name", IOPath.GetFileName(path)));
                    var f = r.Obj("file") ?? r;
                    l.Add(Json.O("file_id", f.Str("id"), "name", f.Str("name", IOPath.GetFileName(path))));
                }
                catch (Exception e) { Toast.Error(e); }
            }
            await db.SetProp(row, pid, l);
            Render();
        }), "plus");
        Render();
        DbPopup.Show(anchor, K.Col(6, list, add), 260);
    }
}

// ============================================================================================
// 属性设置
// ============================================================================================

/// <summary>
/// 属性设置（网页版 PropertyEditor.vue）：名称、类型、选项（颜色、名字、状态分组、删除、新增）、数字格式、公式、关联数据库与双向、
/// 汇总（关联属性、对方属性、计算方式）、编号前缀；保存时整份结构 PUT /api/databases/{id}/schema。
/// </summary>
internal static class PropertyEditor
{
    public static void Show(DbState db, string? propId)
    {
        if (!db.CanEdit) return;
        var cur = propId != null ? db.Prop(propId) : null;
        var draft = cur != null ? cur.Clone() : Json.O("id", DbKit.NewPropId(), "name", "", "type", "text");
        var isNew = cur == null;
        var d = new Dialog(isNew ? L.T("db.newProperty") : L.T("db.editProperty"), 500);
        var name = new Field(draft.Str("name"), L.T("db.property"));
        var detail = new StackPanel();
        var typeHost = new WrapPanel();
        List<JObj> targetProps = new();

        void RenderTypes()
        {
            typeHost.Children.Clear();
            if (draft.Str("type") == "title") return;
            foreach (var ty in DbKit.PropTypes)
            {
                var t = ty;
                var b = new Btn { Child = K.Row(6, K.Icon(DbKit.TypeIcon(ty), 14, TK.Text2), K.Text(DbKit.TypeName(ty), 13)), Padding = new Thickness(8, 4, 10, 4), Margin = new Thickness(0, 0, 4, 4), CornerRadius = new CornerRadius(Theme.RadiusS), BorderThickness = new Thickness(1), BorderKey = TK.Border };
                b.Active = draft.Str("type") == ty;
                b.UpdateLook();
                b.Click += () =>
                {
                    draft["type"] = t;
                    if (t == "rollup") Ui.Run(LoadTargets);
                    RenderTypes();
                    RenderDetail();
                };
                typeHost.Children.Add(b);
            }
        }

        async Task LoadTargets()
        {
            var rel = db.Prop(draft.Str("relation"));
            if (rel == null || rel.Str("database_id").Length == 0)
            {
                targetProps = new List<JObj>();
                RenderDetail();
                return;
            }
            try { targetProps = (await Api.Get(db.Ws, $"/api/databases/{rel.Str("database_id")}")).ObjOrEmpty("schema").ArrOrEmpty("properties").Objs().ToList(); }
            catch { targetProps = new List<JObj>(); }
            RenderDetail();
        }

        void RenderDetail()
        {
            detail.Children.Clear();
            var type = draft.Str("type");
            if (type is "select" or "multi_select" or "status")
            {
                var opts = draft.Arr("options") ?? new JArr();
                draft["options"] = opts;
                var col = new StackPanel();
                foreach (var o in opts.Objs().ToList())
                {
                    var oo = o;
                    var color = K.Combo(DbKit.Colors.Select(c => (c, L.T("colors." + c))), o.Str("color", "gray"), v => { oo["color"] = v; RenderDetail(); }, 90);
                    var swatch = new Border { Width = 14, Height = 14, CornerRadius = new CornerRadius(3), Background = Theme.BrushOf(Theme.NamedColor(o.Str("color", "gray") + "_background") ?? Theme.BgSoft), VerticalAlignment = VerticalAlignment.Center };
                    var nf = new Field(o.Str("name"));
                    nf.Changed += v => oo["name"] = v;
                    ComboBox? grp = null;
                    if (type == "status") grp = K.Combo(new[] { ("todo", L.T("db.todo")), ("doing", L.T("db.doing")), ("done", L.T("db.done")) }, o.Str("group", "todo"), v => oo["group"] = v, 90);
                    var rm = K.IconButton("close", L.T("common.remove"), () =>
                    {
                        opts.Remove(oo);
                        RenderDetail();
                    }, 12, 24);
                    var r = K.Row(6, swatch, color, K.Grow(nf), grp, rm);
                    r.Margin = new Thickness(0, 0, 0, 4);
                    col.Children.Add(r);
                }
                var add = K.ToolButton(L.T("db.addOption"), "plus", () =>
                {
                    var o = Json.O("id", DbKit.NewOptionId(), "name", L.T("db.option") + " " + (opts.Count + 1), "color", DbKit.Colors[opts.Count % DbKit.Colors.Length]);
                    if (type == "status") o["group"] = "todo";
                    opts.Add(o);
                    RenderDetail();
                });
                add.HorizontalAlignment = HorizontalAlignment.Left;
                col.Children.Add(add);
                detail.Children.Add(K.FormRow(L.T("db.options"), col, top: true, labelWidth: 96));
            }
            if (type == "number")
            {
                var fmt = K.Combo(new[] { ("", L.T("db.fmt.number")), ("comma", L.T("db.fmt.comma")), ("percent", L.T("db.fmt.percent")), ("yuan", L.T("db.fmt.yuan")), ("dollar", L.T("db.fmt.dollar")), ("euro", L.T("win.db.fmtEuro")) }, draft.Str("format"), v => draft["format"] = v.Length > 0 ? v : null);
                detail.Children.Add(K.FormRow(L.T("db.numberFormat"), fmt, labelWidth: 96));
            }
            if (type == "formula")
            {
                var ex = new Field(draft.Str("expression"), "prop(\"数量\") * prop(\"单价\")", mono: true, multiline: true);
                ex.Box.MinHeight = 72;
                ex.Changed += v => draft["expression"] = v;
                detail.Children.Add(K.FormRow(L.T("db.types.formula"), ex, L.T("db.formulaTip"), 96, true));
            }
            if (type == "relation")
            {
                var dbs = Workspaces.Store(db.Ws).Pages.Values.Where(p => p.IsDatabase && !p.Trashed).Select(p => (p.Id, p.DisplayTitle)).ToList();
                if (draft.Str("database_id").Length > 0 && dbs.All(x => x.Id != draft.Str("database_id"))) dbs.Insert(0, (draft.Str("database_id"), draft.Str("database_id")));
                var sel = K.Combo(dbs, draft.Str("database_id"), v => draft["database_id"] = v, 220);
                sel.IsEnabled = isNew || draft.Str("related_prop").Length == 0;
                var two = K.Check(L.T("db.twoWay"), draft.Bool("two_way"), v => draft["two_way"] = v);
                two.IsEnabled = isNew;
                detail.Children.Add(K.FormRow(L.T("db.relatedDb"), sel, labelWidth: 96));
                detail.Children.Add(K.FormRow("", K.Row(4, two, K.Info(L.T("db.twoWayTip"))), labelWidth: 96));
            }
            if (type == "rollup")
            {
                var rels = db.Props.Where(p => p.Str("type") == "relation").Select(p => (p.Str("id"), p.Str("name")));
                var relSel = K.Combo(rels, draft.Str("relation"), v =>
                {
                    draft["relation"] = v;
                    Ui.Run(LoadTargets);
                }, 220);
                var tgt = K.Combo(targetProps.Select(p => (p.Str("id"), p.Str("name"))), draft.Str("target"), v => draft["target"] = v, 220);
                var fn = K.Combo(DbKit.RollupFns.Select(f => (f, L.T("db.fn." + f))), draft.Str("function", "show_original"), v => draft["function"] = v, 220);
                detail.Children.Add(K.FormRow(L.T("db.viaRelation"), relSel, labelWidth: 96));
                detail.Children.Add(K.FormRow(L.T("db.targetProp"), tgt, labelWidth: 96));
                detail.Children.Add(K.FormRow(L.T("db.calc"), fn, labelWidth: 96));
            }
            if (type == "unique_id")
            {
                var pf = new Field(draft.Str("prefix"), "TASK");
                pf.Changed += v => draft["prefix"] = v.Trim().Length > 0 ? v.Trim() : null;
                detail.Children.Add(K.FormRow(L.T("db.prefix"), pf, labelWidth: 96));
            }
        }

        async Task Save()
        {
            d.ClearError();
            draft["name"] = name.Text.Trim().Length > 0 ? name.Text.Trim() : L.T("db.property");
            if (draft.Str("type") == "status" && (draft.Arr("options")?.Count ?? 0) == 0)
                draft["options"] = Json.A(
                    Json.O("id", DbKit.NewOptionId(), "name", L.T("db.todo"), "color", "gray", "group", "todo"),
                    Json.O("id", DbKit.NewOptionId(), "name", L.T("db.doing"), "color", "blue", "group", "doing"),
                    Json.O("id", DbKit.NewOptionId(), "name", L.T("db.done"), "color", "green", "group", "done"));
            if (draft.Str("type") == "relation" && draft.Str("database_id").Length == 0)
            {
                d.ShowError(L.T("win.db.pickRelatedDb"));
                return;
            }
            // 换了类型：去掉不再适用的字段（服务端按类型读，多余的字段不影响，但避免把选项带进文本属性）
            if (draft.Str("type") is not ("select" or "multi_select" or "status")) draft.Remove("options");
            var next = db.Schema.Clone();
            var props = next.Arr("properties") ?? new JArr();
            next["properties"] = props;
            var i = props.FindIndex(x => x is JObj o && o.Str("id") == draft.Str("id"));
            if (i >= 0) props[i] = draft;
            else props.Add(draft);
            if (await db.SaveSchema(next)) d.Accept();
        }

        async Task Remove()
        {
            if (!Dialogs.Confirm(L.T("db.deleteProperty"), draft.Str("name"), L.T("common.delete"), true)) return;
            var next = db.Schema.Clone();
            var props = next.ArrOrEmpty("properties");
            props.RemoveAll(x => x is JObj o && o.Str("id") == draft.Str("id"));
            next["properties"] = props;
            if (await db.SaveSchema(next)) d.Accept();
        }

        RenderTypes();
        RenderDetail();
        if (draft.Str("type") == "rollup") Ui.Run(LoadTargets);
        var body = K.Col(10,
            K.FormRow(L.T("common.name"), name, labelWidth: 96),
            draft.Str("type") == "title" ? null : K.FormRow(L.T("db.type"), typeHost, labelWidth: 96, top: true),
            detail);
        d.SetBody(body, scroll: true);
        d.MaxHeight = 720;
        if (!isNew && draft.Str("type") != "title") d.AddButton(L.T("common.delete"), () => Ui.Run(Remove), BtnKind.DangerGhost, "trash");
        d.Footer.Children.Add(K.Spacer());
        d.AddButton(L.T("common.cancel"), d.Cancel);
        d.AddButton(L.T("common.save"), () => Ui.Run(Save), BtnKind.Primary);
        d.Loaded += (_, _) => name.FocusInput();
        d.ShowModal();
    }
}

// ============================================================================================
// 筛选、排序、属性显示
// ============================================================================================

/// <summary>筛选（网页版 FilterEditor.vue）：一组条件，与 / 或；每条：属性、运算、值</summary>
internal static class FilterEditor
{
    public static void Show(DbState db, FrameworkElement anchor)
    {
        var host = new StackPanel();
        void Save(List<JObj> list, string mode)
        {
            object? f = list.Count == 0 ? null : mode == "or" ? Json.O("or", new JArr(list.Cast<object?>())) : Json.O("and", new JArr(list.Cast<object?>()));
            Ui.Run(() => db.UpdateView(Json.O("filter", f)));
        }
        void Render()
        {
            host.Children.Clear();
            var f = db.ViewConfig.Obj("filter");
            var mode = f?.Arr("or") != null ? "or" : "and";
            var conds = (f?.Arr("and") ?? f?.Arr("or") ?? new JArr()).Objs().Select(x => x.Clone()).ToList();
            for (var i = 0; i < conds.Count; i++)
            {
                var idx = i;
                var c = conds[i];
                FrameworkElement lead = i == 0
                    ? K.Width(K.Text(L.T("db.where"), 13, TK.Text2), 64)
                    : i == 1
                        ? K.Width(K.Combo(new[] { ("and", L.T("db.and")), ("or", L.T("db.or")) }, mode, v => { Save(conds, v); Ui.Post(Render); }, 64), 64)
                        : K.Width(K.Text(L.T(mode == "or" ? "db.or" : "db.and"), 13, TK.Text2), 64);
                var prop = db.Prop(c.Str("prop"));
                var propBox = K.Combo(db.Props.Select(p => (p.Str("id"), p.Str("name"))), c.Str("prop"), v =>
                {
                    c["prop"] = v;
                    c["op"] = DbKit.OpsFor(db.Prop(v)?.Str("type") ?? "text")[0];
                    c["value"] = "";
                    Save(conds, mode);
                    Ui.Post(Render);
                }, 120);
                var ops = DbKit.OpsFor(prop?.Str("type") ?? "text");
                var opBox = K.Combo(ops.Select(o => (o, OpName(o))), c.Str("op", ops[0]), v =>
                {
                    c["op"] = v;
                    Save(conds, mode);
                    Ui.Post(Render);
                }, 96);
                FrameworkElement? valueBox = null;
                var op = c.Str("op", ops[0]);
                if (op is not ("is_empty" or "is_not_empty") && prop != null) valueBox = ValueInput(db, prop, c, () => Save(conds, mode));
                var rm = K.IconButton("close", L.T("common.remove"), () =>
                {
                    conds.RemoveAt(idx);
                    Save(conds, mode);
                    Ui.Post(Render);
                }, 12, 24);
                var row = K.Row(6, lead, propBox, opBox, valueBox != null ? K.Grow(valueBox) : K.Spacer(), rm);
                row.Margin = new Thickness(0, 0, 0, 6);
                host.Children.Add(row);
            }
            if (conds.Count == 0) host.Children.Add(K.Margin(K.Faint(L.T("win.db.noFilter")), 4, 2, 4, 8));
            var add = K.ToolButton(L.T("db.addFilter"), "plus", () =>
            {
                var p = db.Props.FirstOrDefault();
                if (p == null) return;
                conds.Add(Json.O("prop", p.Str("id"), "op", DbKit.OpsFor(p.Str("type"))[0], "value", ""));
                Save(conds, mode);
                Ui.Post(Render);
            });
            add.HorizontalAlignment = HorizontalAlignment.Left;
            add.IsEnabled = db.Props.Count > 0;
            host.Children.Add(add);
        }
        Render();
        DbPopup.Show(anchor, host, 520);
    }

    public static string OpName(string op) => op is "=" or "!=" or ">" or "<" or ">=" or "<=" ? op.Replace("!=", "≠").Replace(">=", "≥").Replace("<=", "≤") : L.T("db.ops." + op);

    /// <summary>筛选值输入：选项类用下拉，复选框用是 / 否，人员用用户下拉，其他用文本框（失焦或回车保存）</summary>
    private static FrameworkElement ValueInput(DbState db, JObj prop, JObj c, Action save)
    {
        var type = prop.Str("type");
        if (type is "select" or "status" or "multi_select")
            return K.Combo(prop.ArrOrEmpty("options").Objs().Select(o => (o.Str("id"), o.Str("name"))), c.Str("value"), v => { c["value"] = v; save(); }, 120);
        if (type == "checkbox")
            return K.Combo(new[] { ("true", L.T("common.yes")), ("false", L.T("common.no")) }, c["value"] is bool b ? (b ? "true" : "false") : c.Str("value", "true"), v => { c["value"] = v == "true"; save(); }, 80);
        if (type is "person" or "created_by" or "last_edited_by")
        {
            var users = Workspaces.Store(db.Ws).Users.Select(u => (u.Str("id"), u.Str("display_name", u.Str("username"))));
            return K.Combo(users, c.Str("value"), v => { c["value"] = v; save(); }, 120);
        }
        var f = new Field(c.Str("value"), type is "date" or "created_time" or "last_edited_time" ? "2026-12-03" : "");
        var last = c.Str("value");
        void Commit()
        {
            if (f.Text == last) return;
            last = f.Text;
            c["value"] = type is "number" && double.TryParse(f.Text, NumberStyles.Float, CultureInfo.InvariantCulture, out var n) ? n : f.Text;
            save();
        }
        f.Submitted += Commit;
        f.Box.LostKeyboardFocus += (_, _) => Commit();
        f.MinWidth = 100;
        return f;
    }
}

/// <summary>排序（网页版 SortEditor.vue）：多条排序，属性 + 升 / 降</summary>
internal static class SortEditor
{
    public static void Show(DbState db, FrameworkElement anchor)
    {
        var host = new StackPanel();
        void Save(List<JObj> l) => Ui.Run(() => db.UpdateView(Json.O("sorts", l.Count > 0 ? new JArr(l.Cast<object?>()) : null)));
        void Render()
        {
            host.Children.Clear();
            var sorts = db.ViewConfig.ArrOrEmpty("sorts").Objs().Select(x => x.Clone()).ToList();
            for (var i = 0; i < sorts.Count; i++)
            {
                var idx = i;
                var s = sorts[i];
                var pb = K.Combo(db.Props.Select(p => (p.Str("id"), p.Str("name"))), s.Str("prop"), v => { s["prop"] = v; Save(sorts); }, 160);
                var db2 = K.Combo(new[] { ("asc", L.T("db.asc")), ("desc", L.T("db.desc")) }, s.Str("dir", "asc"), v => { s["dir"] = v; Save(sorts); }, 90);
                var rm = K.IconButton("close", L.T("common.remove"), () =>
                {
                    sorts.RemoveAt(idx);
                    Save(sorts);
                    Ui.Post(Render);
                }, 12, 24);
                var row = K.Row(6, pb, db2, K.Spacer(), rm);
                row.Margin = new Thickness(0, 0, 0, 6);
                host.Children.Add(row);
            }
            if (sorts.Count == 0) host.Children.Add(K.Margin(K.Faint(L.T("win.db.noSort")), 4, 2, 4, 8));
            var add = K.ToolButton(L.T("db.addSort"), "plus", () =>
            {
                var p = db.Props.FirstOrDefault();
                if (p == null) return;
                sorts.Add(Json.O("prop", p.Str("id"), "dir", "asc"));
                Save(sorts);
                Ui.Post(Render);
            });
            add.HorizontalAlignment = HorizontalAlignment.Left;
            host.Children.Add(add);
        }
        Render();
        DbPopup.Show(anchor, host, 320);
    }
}

/// <summary>显示哪些属性（网页版 ViewBar 的属性开关）：标题始终显示；可拖动以外用上下箭头调整顺序</summary>
internal static class VisibleEditor
{
    public static void Show(DbState db, FrameworkElement anchor)
    {
        var host = new StackPanel();
        List<string> Order()
        {
            var all = db.Props.Select(p => p.Str("id")).ToList();
            var vis = db.ViewConfig.Strs("visible");
            return vis.Count == 0 ? all : vis.Where(all.Contains).ToList();
        }
        void Save(List<string> v) => Ui.Run(() => db.UpdateView(Json.O("visible", Json.A(v))));
        void Render()
        {
            host.Children.Clear();
            var vis = Order();
            var all = db.Props;
            // 显示中的按显示顺序在前，隐藏的在后
            var ordered = vis.Select(db.Prop).Where(p => p != null).Cast<JObj>().Concat(all.Where(p => !vis.Contains(p.Str("id")))).ToList();
            foreach (var p in ordered)
            {
                var pid = p.Str("id");
                var on = vis.Contains(pid);
                var isTitle = p.Str("type") == "title";
                var sw = new ToggleSwitch(on || isTitle) { IsEnabled = !isTitle && db.CanEdit };
                sw.Changed += v =>
                {
                    var cur = Order();
                    if (v && !cur.Contains(pid)) cur.Add(pid);
                    if (!v) cur.Remove(pid);
                    Save(cur);
                    Ui.Post(Render);
                };
                var up = K.IconButton("arrow-up", L.T("win.db.moveUp"), () =>
                {
                    var cur = Order();
                    var i = cur.IndexOf(pid);
                    if (i <= 0) return;
                    (cur[i - 1], cur[i]) = (cur[i], cur[i - 1]);
                    Save(cur);
                    Ui.Post(Render);
                }, 12, 22);
                up.Visibility = on && db.CanEdit ? Visibility.Visible : Visibility.Hidden;
                var row = K.Row(8, K.Icon(DbKit.TypeIcon(p.Str("type")), 14, TK.Text3), K.Grow(K.Text(p.Str("name"), 13.5)), up, sw);
                row.Margin = new Thickness(4, 3, 4, 3);
                host.Children.Add(row);
            }
            if (db.CanEdit)
            {
                var add = K.ToolButton(L.T("db.newProperty"), "plus", () => PropertyEditor.Show(db, null));
                add.HorizontalAlignment = HorizontalAlignment.Left;
                host.Children.Add(add);
            }
        }
        Render();
        var sv = K.Scroll(host);
        sv.MaxHeight = 460;
        DbPopup.Show(anchor, sv, 280);
    }
}

// ============================================================================================
// 行页面的属性
// ============================================================================================

/// <summary>
/// 数据库行页面标题下方的属性表（网页版 RowProps.vue）：每个属性一行（图标 + 名称 | 值），点值编辑，计算属性只读；
/// 「添加属性」打开属性设置。先用页面接口带回的属性值显示，再按数据库查询拿到计算值（公式、汇总、关联标题）后刷新。
/// </summary>
internal sealed class RowProperties : Border, IDisposable
{
    private readonly string ws;
    private readonly string rowId;
    private readonly bool canEdit;
    private readonly Action onChanged;
    private readonly DbState? db;
    private readonly StackPanel list = new();
    private readonly CountedResource counted = new("block_view");
    private JObj row;
    private bool disposed;

    public RowProperties(string ws, JObj pageResponse, bool canEdit, Action onChanged)
    {
        this.ws = ws;
        this.canEdit = canEdit;
        this.onChanged = onChanged;
        var page = pageResponse.ObjOrEmpty("page");
        rowId = page.Str("id");
        row = Json.O("id", rowId, "title", page.Str("title"), "props", pageResponse.ObjOrEmpty("props").Clone(),
            "created_at", page.Num("created_at"), "created_by", page.Str("created_by"), "updated_at", page.Num("updated_at"), "updated_by", page.Str("updated_by"));
        Child = list;
        Margin = new Thickness(0, 4, 0, 8);
        var dbId = page.Str("database_id");
        if (dbId.Length == 0) return;
        db = new DbState(ws, dbId) { NoView = true };
        db.Changed.Watch(this, Render);
        db.PropChanged += OnPropChanged;
        db.ResultChanged.Watch(this, () =>
        {
            if (db.FlatRows.FirstOrDefault(r => r.Str("id") == rowId) is { } r) row = r;
            Render();
        });
        Ui.Run(async () =>
        {
            await Workspaces.Store(ws).LoadUsers();
            await db.Load();
        });
    }

    private void Render()
    {
        if (disposed || db == null) return;
        list.Children.Clear();
        foreach (var p in db.Props.Where(p => p.Str("type") != "title"))
        {
            var prop = p;
            var name = new Btn { Child = K.Row(6, K.Icon(DbKit.TypeIcon(p.Str("type")), 15, TK.Text3), K.Text(p.Str("name"), 13.5, TK.Text2)), Width = 168, Height = 32, Padding = new Thickness(6, 0, 6, 0), CornerRadius = new CornerRadius(Theme.RadiusS), VerticalAlignment = VerticalAlignment.Top };
            name.Click += () => { if (canEdit) PropertyEditor.Show(db, prop.Str("id")); };
            var computed = DbKit.ComputedTypes.Contains(p.Str("type"));
            FrameworkElement v = DbKit.HasValue(row, p) || p.Str("type") is "created_time" or "last_edited_time" or "created_by" or "last_edited_by" or "checkbox"
                ? DbCell.Value(db, p, row, true, 14)
                : K.Text(L.T("db.empty"), 14, TK.Text3);
            var cell = new Btn { Child = v, MinHeight = 32, Padding = new Thickness(8, 5, 8, 5), CornerRadius = new CornerRadius(Theme.RadiusS), Cursor = canEdit && !computed ? Cursors.Hand : Cursors.Arrow };
            if (computed || !canEdit) cell.HoverKey = null;
            if (computed) K.Tip(cell, L.T("db.computed"));
            cell.UpdateLook();
            cell.Click += () =>
            {
                if (!canEdit || computed) return;
                CellEditor.Edit(db, row, prop, cell);
            };
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(172) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.Children.Add(name);
            Grid.SetColumn(cell, 1);
            g.Children.Add(cell);
            list.Children.Add(g);
        }
        if (canEdit && db.CanEdit)
        {
            var add = K.ToolButton(L.T("win.db.addProperty"), "plus", () => PropertyEditor.Show(db, null));
            add.HorizontalAlignment = HorizontalAlignment.Left;
            add.Margin = new Thickness(0, 2, 0, 0);
            list.Children.Add(add);
        }
        var sep = K.HLine();
        sep.Margin = new Thickness(0, 10, 0, 0);
        list.Children.Add(sep);
    }

    private void OnPropChanged(JObj r, string pid)
    {
        if (r.Str("id") == rowId && !disposed) onChanged();
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        if (db != null)
        {
            db.Changed.Unwatch(this);
            db.ResultChanged.Unwatch(this);
            db.PropChanged -= OnPropChanged;
            db.Dispose();
        }
        counted.Dispose();
    }
}
