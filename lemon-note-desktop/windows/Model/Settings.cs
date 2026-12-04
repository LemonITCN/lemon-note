namespace LemonNote;

/// <summary>
/// 客户端设置（docs/desktop.md §14.7，client.json，经 core.settings.get / set 读写）：外观、编辑器、快捷键、语言、关闭窗口行为、
/// 启动时打开、本机 MCP 端口、在线升级通道、布局、最近仓库。
/// </summary>
internal static class Settings
{
    public static JObj Data = new();
    public static readonly Observable Changed = new();

    public static void Load(JObj? s)
    {
        Data = s ?? new JObj();
        Changed.Notify();
    }

    private static JObj Sec(string k) => Data.ObjOrEmpty(k);

    public static string Lang => Data.Str("lang");
    public static JObj Appearance => Sec("appearance");
    /// <summary>主题：client.json 顶层 theme（system | light | dark，§14.7 / 核心 clientcfg）；旧版本写在 appearance.theme 里的也认</summary>
    public static string ThemeMode => Data.Str("theme", "system") is var t && t != "system" ? t : Appearance.Str("theme", "system");
    public static string Accent => Appearance.Str("accent", "blue");
    public static string Density => Appearance.Str("density", "comfortable");
    public static string ContentFont => Appearance.Str("font", "default");
    public static double ContentFontSize => Appearance.Num("font_size", 16);
    public static bool ReduceMotion => Appearance.Bool("reduce_motion") || Theme.SystemReduceMotion();
    public static double Zoom => Math.Max(0.67, Math.Min(2, Appearance.Num("zoom", 1) <= 0 ? 1 : Appearance.Num("zoom", 1)));

    public static JObj Editor => Sec("editor");
    public static bool SpellCheck => Editor.Bool("spellcheck", true);
    public static bool AutoPair => Editor.Bool("auto_pair", true);
    public static bool SmartLists => Editor.Bool("smart_lists", true);
    public static bool TabIndent => Editor.Bool("tab_indent", true);
    public static bool ShowHandles => Editor.Bool("show_block_handles", true);
    public static bool DefaultFullWidth => Editor.Bool("default_full_width");

    /// <summary>用户改过的快捷键：{命令 id: "Ctrl+Shift+P"}（空串表示取消该快捷键）</summary>
    public static JObj Shortcuts => Sec("shortcuts");

    /// <summary>关闭窗口：quit（默认，§14.6）/ tray</summary>
    public static string CloseAction => Data.Str("close_action", "quit");
    /// <summary>启动时打开（client.json 的 startup_open：last_tabs | daily | page）；界面内部用 last / daily / page</summary>
    public static string StartupOpen => Data.Str("startup_open", "last_tabs") switch { "daily" => "daily", "page" => "page", _ => "last" };
    public static string StartupOpenValue(string ui) => ui == "last" ? "last_tabs" : ui;
    /// <summary>startup_open = page 时打开的页面：client.json 的 startup_page「工作区:页面 id」</summary>
    public static (string Ws, string Page) StartupPage
    {
        get
        {
            var s = Data.Str("startup_page");
            var i = s.IndexOf(':');
            return i > 0 ? (s.Substring(0, i), s.Substring(i + 1)) : ("", s);
        }
    }
    public static string UpdateChannel => Data.Str("update_channel", "stable");
    public static bool CheckUpdate => Data.Bool("check_update", true);
    public static int McpPort => Data.Int("mcp_port", 47310);
    public static List<string> RecentVaults => Data.Strs("recent_vaults");

    /// <summary>改部分字段（嵌套对象按键合并），核心保存并返回完整设置</summary>
    public static async Task Set(JObj patch)
    {
        Merge(Data, patch);
        Changed.Notify();
        try
        {
            var r = await Core.Obj("core.settings.set", patch);
            if (r.Count > 0) Data = r.Obj("settings") ?? r;
            Changed.Notify();
        }
        catch (Exception e)
        {
            Log.Error("保存客户端设置失败：" + e.Message);
            throw;
        }
    }

    /// <summary>保存界面状态一类的字段：不触发 Changed（不需要重画界面）</summary>
    public static async Task SaveQuiet(JObj patch)
    {
        try { await Core.Obj("core.settings.set", patch); }
        catch (Exception e) { Log.Error("保存界面状态失败：" + e.Message); }
    }

    public static void Merge(JObj target, JObj patch)
    {
        foreach (var kv in patch)
        {
            if (kv.Value is JObj child && target.Obj(kv.Key) is { } existing) Merge(existing, child);
            else target[kv.Key] = Json.Clone(kv.Value);
        }
    }
}

/// <summary>
/// 只与 Windows 界面有关的状态（窗口位置、面板宽度、树的展开、当前空间）与各工作区的标签分屏布局（§13.8 layouts）：
/// 存在客户端设置的 ui / layouts 字段里，合并后约 1 秒写一次。
/// </summary>
internal static class UiState
{
    private static bool pending;
    private static readonly HashSet<string> DirtyTop = new();

    private static JObj Top(string key)
    {
        if (Settings.Data.Obj(key) is { } o) return o;
        var n = new JObj();
        Settings.Data[key] = n;
        return n;
    }

    /// <summary>ui 下的一节（window、layout、expanded、space、agent …）</summary>
    public static JObj Section(string name)
    {
        var ui = Top("ui");
        if (ui.Obj(name) is { } o) return o;
        var n = new JObj();
        ui[name] = n;
        return n;
    }

    /// <summary>某个工作区的标签与分屏布局（§13.8）</summary>
    public static JObj? Layout(string ws) => Top("layouts").Obj(ws);

    public static void SetLayout(string ws, JObj? value)
    {
        Top("layouts")[ws] = value;
        DirtyTop.Add("layouts");
        Changed();
    }

    public static void Changed()
    {
        DirtyTop.Add("ui");
        if (pending) return;
        pending = true;
        Ui.After(1000, Flush);
    }

    public static void Flush()
    {
        pending = false;
        if (DirtyTop.Count == 0 || Core.State != Core.Phase.Ready) return;
        var patch = new JObj();
        foreach (var k in DirtyTop) patch[k] = Json.Clone(Top(k));
        DirtyTop.Clear();
        var t = Top("layouts");
        foreach (var key in t.Keys.Where(x => t[x] == null).ToList()) t.Remove(key);
        Ui.Run(() => Settings.SaveQuiet(patch));
    }
}
