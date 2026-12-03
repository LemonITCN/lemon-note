using System.Globalization;
using System.Windows.Threading;

namespace LemonNote;

/// <summary>
/// 一个数据库实例的状态与操作（照搬网页版 components/database/useDatabase.ts）：结构、视图、当前视图、查询结果；
/// 新建行、改属性值、移动行、改结构、改视图、增删视图；实时消息 page（行变了）→ 重新查询，db（结构变了）→ 重新载入。
/// 视图释放时 Dispose：解除实时订阅、停延时查询的定时器。
/// </summary>
internal sealed class DbState : IDisposable
{
    public readonly string Ws;
    public readonly string DbId;
    public JObj? Page;
    public JObj Schema = Json.O("properties", new JArr());
    public List<JObj> Views = new();
    public string Role = "";
    public string ViewId;
    public JObj Result = Json.O("rows", new JArr(), "total", 0);
    public bool Loading = true;
    public string Error = "";
    public string Search = "";
    /// <summary>临时筛选（行页面查自己那一行时用）</summary>
    public JObj? TempFilter;
    /// <summary>不按视图查（行属性面板：视图的筛选可能把这一行筛掉）</summary>
    public bool NoView;

    /// <summary>结构、视图列表、当前视图变了（视图栏、列头重建）</summary>
    public readonly Observable Changed = new();
    /// <summary>查询结果变了（行区域重建）</summary>
    public readonly Observable ResultChanged = new();

    private readonly List<IDisposable> subs = new();
    private DispatcherTimer? timer;
    private int qseq;
    private bool disposed;

    public DbState(string ws, string dbId, string initialView = "")
    {
        Ws = ws;
        DbId = dbId;
        ViewId = initialView;
        var store = Workspaces.Store(ws);
        subs.Add(store.On("page", d =>
        {
            var meta = d.Obj("meta");
            if (meta == null) return;
            if (meta.Str("database_id") == DbId || meta.Str("id") == DbId) Requery(600);
        }));
        subs.Add(store.On("db", d =>
        {
            if (d.Str("id") == DbId) Ui.Run(Load);
        }));
        subs.Add(store.On("open", _ => Requery(300)));
    }

    // ================= 派生 =================

    public JObj? View => Views.FirstOrDefault(v => v.Str("id") == ViewId) ?? Views.FirstOrDefault();
    public JObj ViewConfig => View?.ObjOrEmpty("config") ?? new JObj();
    public string ViewType => View?.Str("type", "table") ?? "table";
    public List<JObj> Props => Schema.ArrOrEmpty("properties").Objs().ToList();
    public JObj? Prop(string id) => Props.FirstOrDefault(p => p.Str("id") == id);
    public bool CanEdit => Role is "editor" or "admin" or "owner";
    public string Title => Page?.Str("title") ?? "";

    public List<JObj> VisibleProps
    {
        get
        {
            var all = Props;
            var vis = ViewConfig.Strs("visible");
            if (vis.Count == 0) return all;
            var title = all.FirstOrDefault(p => p.Str("type") == "title");
            var list = vis.Select(Prop).Where(p => p != null).Cast<JObj>().ToList();
            if (title != null && !list.Contains(title)) list.Insert(0, title);
            return list;
        }
    }

    public List<JObj> Rows => Result.ArrOrEmpty("rows").Objs().ToList();
    public List<JObj>? Groups => Result.Arr("groups")?.Objs().ToList();
    public List<JObj> FlatRows => Groups is { } g ? g.SelectMany(x => x.ArrOrEmpty("rows").Objs()).ToList() : Rows;

    // ================= 载入与查询 =================

    public async Task Load()
    {
        if (disposed) return;
        try
        {
            var r = await Api.Get(Ws, $"/api/databases/{DbId}");
            if (disposed) return;
            Page = r.Obj("page");
            Schema = r.Obj("schema") ?? Json.O("properties", new JArr());
            Views = r.ArrOrEmpty("views").Objs().ToList();
            Role = r.Str("role");
            if (Views.All(v => v.Str("id") != ViewId)) ViewId = Views.FirstOrDefault()?.Str("id") ?? "";
            Error = "";
            Changed.Notify();
            await Query();
        }
        catch (Exception e)
        {
            Error = Errors.Text(e);
            Changed.Notify();
        }
        finally
        {
            Loading = false;
            Changed.Notify();
        }
    }

    public async Task Query()
    {
        if (disposed) return;
        var my = ++qseq;
        try
        {
            var body = Json.O("view_id", NoView ? "" : ViewId, "search", Search);
            if (TempFilter != null) body["filter"] = TempFilter;
            var r = await Api.Post(Ws, $"/api/databases/{DbId}/query", body);
            if (my != qseq || disposed) return;
            Result = r;
            ResultChanged.Notify();
        }
        catch (Exception e)
        {
            if (my != qseq || disposed) return;
            Error = Errors.Text(e);
            Changed.Notify();
        }
    }

    /// <summary>合并一段时间内的多次改动再查（打字、实时消息）</summary>
    public void Requery(int delay = 250)
    {
        if (disposed) return;
        timer?.Stop();
        timer = Ui.After(Math.Max(1, delay), () =>
        {
            timer = null;
            Ui.Run(Query);
        });
    }

    // ================= 行 =================

    public async Task<JObj?> AddRow(JObj? props = null, string title = "", string afterId = "", bool first = false)
    {
        try
        {
            var body = Json.O("title", title, "props", props ?? new JObj());
            if (afterId.Length > 0) body["after_id"] = afterId;
            if (first) body["first"] = true;
            var r = await Api.Post(Ws, $"/api/databases/{DbId}/rows", body);
            await Query();
            return r.Obj("row");
        }
        catch (Exception e)
        {
            Toast.Error(e);
            return null;
        }
    }

    /// <summary>改一个属性值（title 属性改行标题）；成功后用服务器回来的行替换本地那一行</summary>
    public async Task SetProp(JObj row, string pid, object? value)
    {
        var p = Prop(pid);
        try
        {
            if (p?.Str("type") == "title")
            {
                // 标题属性按它的属性 id 写（服务端按 id 或名称找属性）
                await Api.Patch(Ws, $"/api/rows/{row.Str("id")}", Json.O("props", Json.O(pid, value)));
                row["title"] = value;
            }
            else
            {
                var r = await Api.Patch(Ws, $"/api/rows/{row.Str("id")}", Json.O("props", Json.O(pid, value)));
                if (r.Obj("row") is { } nr)
                    foreach (var kv in nr) row[kv.Key] = kv.Value;
            }
            ResultChanged.Notify();
            PropChanged?.Invoke(row, pid);
            Requery(400);
        }
        catch (Exception e)
        {
            Toast.Error(e);
            Requery(0);
        }
    }

    /// <summary>某一行的属性值改成功了（行页面的属性表据此通知页面刷新标题等）</summary>
    public event Action<JObj, string>? PropChanged;

    public async Task MoveRow(JObj row, string? afterId, JObj? extraProps = null)
    {
        try
        {
            var body = Json.O("after_id", afterId ?? "", "first", afterId == null);
            if (extraProps != null && extraProps.Count > 0) body["props"] = extraProps;
            await Api.Patch(Ws, $"/api/rows/{row.Str("id")}", body);
            await Query();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public async Task DeleteRow(JObj row)
    {
        try
        {
            await Api.Delete(Ws, $"/api/pages/{row.Str("id")}");
            await Query();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    // ================= 结构与视图 =================

    public async Task<bool> SaveSchema(JObj next)
    {
        try
        {
            var r = await Api.Put(Ws, $"/api/databases/{DbId}/schema", next);
            Schema = r.Obj("schema") ?? next;
            Changed.Notify();
            await Query();
            return true;
        }
        catch (Exception e)
        {
            Toast.Error(e);
            return false;
        }
    }

    /// <summary>改当前视图的配置（patch 的键合并进 config，值为 null 表示去掉）；name / type 一起改</summary>
    public async Task UpdateView(JObj patch, string? name = null, string? type = null)
    {
        var v = View;
        if (v == null) return;
        var config = v.ObjOrEmpty("config").Clone();
        foreach (var kv in patch)
        {
            if (kv.Value == null) config.Remove(kv.Key);
            else config[kv.Key] = Json.Clone(kv.Value);
        }
        v["config"] = config;
        if (name != null) v["name"] = name;
        if (type != null) v["type"] = type;
        Changed.Notify();
        Requery(0);
        if (!CanEdit) return;
        try
        {
            var body = Json.O("config", config);
            if (name != null) body["name"] = name;
            if (type != null) body["type"] = type;
            await Api.Patch(Ws, $"/api/views/{v.Str("id")}", body);
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public void SelectView(string id)
    {
        if (ViewId == id) return;
        ViewId = id;
        Changed.Notify();
        Ui.Run(Query);
    }

    public async Task AddView(string type, string name)
    {
        try
        {
            var cfg = new JObj();
            if (type == "board")
            {
                var g = Props.FirstOrDefault(p => p.Str("type") == "status") ?? Props.FirstOrDefault(p => p.Str("type") == "select");
                if (g != null) cfg["group_by"] = Json.O("prop", g.Str("id"));
            }
            if (type is "calendar" or "timeline")
            {
                var d = Props.FirstOrDefault(p => p.Str("type") == "date");
                if (d != null) cfg["date_prop"] = d.Str("id");
            }
            var r = await Api.Post(Ws, $"/api/databases/{DbId}/views", Json.O("name", name, "type", type, "config", cfg));
            if (r.Obj("view") is { } v)
            {
                Views.Add(v);
                ViewId = v.Str("id");
            }
            Changed.Notify();
            await Query();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public async Task DeleteView(string id)
    {
        try
        {
            await Api.Delete(Ws, $"/api/views/{id}");
            Views.RemoveAll(v => v.Str("id") == id);
            if (ViewId == id) ViewId = Views.FirstOrDefault()?.Str("id") ?? "";
            Changed.Notify();
            await Query();
        }
        catch (Exception e) { Toast.Error(e); }
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        timer?.Stop();
        timer = null;
        PropChanged = null;
        foreach (var s in subs) s.Dispose();
        subs.Clear();
    }
}

/// <summary>数据库的常量与格式化（照搬网页版 lib/db.ts）</summary>
internal static class DbKit
{
    public static readonly string[] PropTypes = { "text", "number", "select", "multi_select", "status", "date", "person", "files", "checkbox", "url", "email", "phone", "formula", "relation", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id" };
    public static readonly string[] ViewTypes = { "table", "board", "list", "gallery", "calendar", "timeline", "chart" };
    public static readonly HashSet<string> ComputedTypes = new() { "formula", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id" };
    public static readonly string[] Colors = { "gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red" };
    public static readonly string[] RollupFns = { "show_original", "count", "count_values", "unique", "empty", "not_empty", "percent_empty", "sum", "average", "median", "min", "max", "range", "earliest", "latest", "checked" };
    /// <summary>表格底部统计可选的计算（服务端 Table.Calc 支持的）</summary>
    public static readonly string[] CalcFns = { "count", "count_values", "unique", "empty", "not_empty", "percent_empty", "sum", "average", "median", "min", "max", "range", "checked" };

    public static string TypeIcon(string type) => type switch
    {
        "title" or "text" => "text",
        "number" => "number",
        "select" => "select",
        "multi_select" => "tags",
        "status" => "status",
        "date" => "calendar",
        "person" or "created_by" or "last_edited_by" => "person",
        "files" => "paperclip",
        "checkbox" => "checkbox",
        "url" => "link",
        "email" => "mail",
        "phone" => "phone",
        "formula" => "formula",
        "relation" => "relation",
        "rollup" => "rollup",
        "created_time" or "last_edited_time" => "clock",
        "unique_id" => "id",
        _ => "text",
    };

    public static string ViewIcon(string type) => type switch
    {
        "board" => "board",
        "list" => "list",
        "gallery" => "gallery",
        "calendar" => "calendar",
        "timeline" => "timeline",
        "chart" => "chart",
        _ => "table",
    };

    private static readonly Random Rnd = new();
    private const string Alpha = "abcdefghijklmnopqrstuvwxyz0123456789";

    private static string RandomId(string prefix)
    {
        var c = new char[6];
        lock (Rnd)
            for (var i = 0; i < c.Length; i++) c[i] = Alpha[Rnd.Next(Alpha.Length)];
        return prefix + new string(c);
    }

    public static string NewPropId() => RandomId("p");
    public static string NewOptionId() => RandomId("o");

    /// <summary>行里某个属性的值：计算属性取 computed，其余取 props（同网页版 hasValue）</summary>
    public static object? ValueOf(JObj row, JObj prop)
    {
        var id = prop.Str("id");
        var computed = row.Obj("computed");
        if (computed != null && computed.Has(id)) return computed[id];
        if (prop.Str("type") == "title") return row.Str("title");
        return row.Obj("props")?[id];
    }

    public static bool HasValue(JObj row, JObj prop)
    {
        var v = ValueOf(row, prop);
        return v switch
        {
            null => false,
            string s => s.Length > 0,
            bool b => b,
            JArr a => a.Count > 0,
            _ => true,
        };
    }

    public static string FormatNumber(object? v, string fmt)
    {
        if (v == null || v is string s0 && s0.Length == 0) return "";
        double n;
        if (v is double d) n = d;
        else if (v is string s && double.TryParse(s, NumberStyles.Float, CultureInfo.InvariantCulture, out var d2)) n = d2;
        else return Json.AsString(v);
        if (double.IsNaN(n)) return Json.AsString(v);
        var cur = CultureInfo.CurrentCulture;
        switch (fmt)
        {
            case "comma": return n.ToString("#,##0.######", cur);
            case "percent": return (n * 100).ToString("0.#", cur) + "%";
            case "yuan": return "¥" + n.ToString("#,##0.00", cur);
            case "dollar": return "$" + n.ToString("#,##0.00", cur);
            case "euro": return "€" + n.ToString("#,##0.00", cur);
        }
        return Math.Floor(n) == n && Math.Abs(n) < 1e15 ? ((long)n).ToString(CultureInfo.InvariantCulture) : (Math.Round(n * 1e6) / 1e6).ToString(CultureInfo.InvariantCulture);
    }

    public static string DateText(object? v)
    {
        if (v == null) return "";
        if (v is string s) return s;
        if (v is JObj o)
        {
            var st = o.Str("start");
            return o.Str("end").Length > 0 ? st + " → " + o.Str("end") : st;
        }
        return Json.AsString(v);
    }

    /// <summary>日期属性值的开始日期（yyyy-MM-dd），没有为空</summary>
    public static string StartDate(object? v)
    {
        var s = v switch { JObj o => o.Str("start"), string str => str, _ => "" };
        return s.Length >= 10 ? s.Substring(0, 10) : s;
    }

    public static string EndDate(object? v)
    {
        var s = v is JObj o ? o.Str("end") : "";
        return s.Length >= 10 ? s.Substring(0, 10) : s;
    }

    public static string Key(DateTime d) => d.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);

    public static DateTime? ParseDate(string s)
    {
        if (s.Length >= 10 && DateTime.TryParseExact(s.Substring(0, 10), "yyyy-MM-dd", CultureInfo.InvariantCulture, DateTimeStyles.None, out var d)) return d;
        return null;
    }

    public static string TypeName(string type) => L.T("db.types." + type);
    public static string ViewName(string type) => L.T("db.views." + type);

    /// <summary>深拷贝结构（属性编辑器、新建选项用）</summary>
    public static JObj CloneSchema(DbState db) => db.Schema.Clone();

    /// <summary>可以作为分组依据的属性（同网页版 ViewBar.groupable）</summary>
    public static bool Groupable(string type) => type is "select" or "status" or "multi_select" or "person" or "checkbox" or "date" or "text" or "relation";

    /// <summary>筛选可用的运算（同网页版 FilterEditor.opsFor）</summary>
    public static string[] OpsFor(string type) => type switch
    {
        "number" or "formula" or "rollup" => new[] { "=", "!=", ">", "<", ">=", "<=", "is_empty", "is_not_empty" },
        "date" or "created_time" or "last_edited_time" => new[] { "is", "before", "after", "on_or_before", "on_or_after", "is_empty", "is_not_empty" },
        "select" or "status" => new[] { "is", "is_not", "is_empty", "is_not_empty" },
        "multi_select" or "person" or "relation" or "files" => new[] { "contains", "not_contains", "is_empty", "is_not_empty" },
        "checkbox" => new[] { "is" },
        _ => new[] { "contains", "not_contains", "is", "is_not", "starts_with", "ends_with", "is_empty", "is_not_empty" },
    };

    public static void OpenRow(string ws, string rowId)
    {
        var ctrl = System.Windows.Input.Keyboard.Modifiers.HasFlag(System.Windows.Input.ModifierKeys.Control);
        MainWindow.Instance?.Workbench.OpenPage(ws, rowId, ctrl);
    }
}
