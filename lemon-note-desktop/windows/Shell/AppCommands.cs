using System.Windows.Input;

namespace LemonNote;

/// <summary>一条命令（命令面板、快捷键、菜单共用）</summary>
internal sealed class AppCommand
{
    public string Id = "";
    /// <summary>文案键（核心 cmd.list 给了名字时用核心的）</summary>
    public string NameKey = "";
    public string CoreName = "";
    public string Category = "";
    public string DefaultGesture = "";
    public bool NeedsPage;
    public Action Run = () => { };
    public Func<bool>? Enabled;

    public string Name => CoreName.Length > 0 ? CoreName : L.T(NameKey);
    public string Gesture => Settings.Shortcuts.Has(Id) ? Shortcut.Normalize(Settings.Shortcuts.Str(Id)) : Shortcut.Normalize(DefaultGesture);
}

/// <summary>
/// 命令表（§13.5、§14.6）：界面能执行的命令都登记在这里，默认快捷键与 Notion / Obsidian 一致（Windows 用 Ctrl）。
/// 核心的 cmd.list 给出名字、分类与默认快捷键时以核心为准（id 对得上的覆盖），用户在「设置 → 快捷键」里改的存在客户端设置 shortcuts。
/// 命令 id 清单写在 docs/desktop.md §14.9，供核心 cmd.list 对齐。
/// </summary>
internal static class AppCommands
{
    public static readonly List<AppCommand> All = new();
    private static readonly Dictionary<string, AppCommand> ById = new(StringComparer.Ordinal);
    public static readonly Observable Changed = new();
    /// <summary>最近用过的命令（命令面板排前）</summary>
    private static readonly List<string> Recent = new();

    public static void Add(string id, string nameKey, string category, string gesture, Action run, bool needsPage = false, Func<bool>? enabled = null)
    {
        var c = new AppCommand { Id = id, NameKey = nameKey, Category = category, DefaultGesture = gesture, Run = run, NeedsPage = needsPage, Enabled = enabled };
        All.Add(c);
        ById[id] = c;
    }

    public static AppCommand? Get(string id) => ById.TryGetValue(id, out var c) ? c : null;

    /// <summary>用核心 cmd.list 的名字与默认快捷键覆盖（id 对得上的）</summary>
    public static async Task LoadFromCore()
    {
        try
        {
            var r = await Core.Obj("cmd.list", new JObj());
            foreach (var c in r.ArrOrEmpty("commands").Objs())
            {
                if (!ById.TryGetValue(c.Str("id"), out var cmd)) continue;
                var name = c.Obj("name") is { } n ? n.Str(L.Lang, n.Str("zh-CN")) : c.Str(L.IsZh ? "name_zh" : "name_en", c.Str("name"));
                if (name.Length > 0) cmd.CoreName = name;
                var shortcut = c.Str("shortcut", c.Str("default_shortcut", c.Str("key")));
                if (shortcut.Length > 0) cmd.DefaultGesture = shortcut;
                if (c.Str("category").Length > 0) cmd.Category = c.Str("category");
            }
            Changed.Notify();
        }
        catch (Exception e) { Log.Info("取命令表失败（用界面自带的默认值）：" + e.Message); }
    }

    public static void Execute(string id)
    {
        if (!ById.TryGetValue(id, out var c)) return;
        if (c.Enabled != null && !c.Enabled()) return;
        Recent.Remove(id);
        Recent.Insert(0, id);
        if (Recent.Count > 20) Recent.RemoveAt(Recent.Count - 1);
        try { c.Run(); }
        catch (Exception e)
        {
            Log.Error($"命令 {id} 出错：{e}");
            Toast.Error(e.Message);
        }
    }

    public static int RecentRank(string id)
    {
        var i = Recent.IndexOf(id);
        return i < 0 ? int.MaxValue : i;
    }

    /// <summary>按键事件 → 快捷键文字（Ctrl+Shift+P）</summary>
    public static string GestureOf(KeyEventArgs e)
    {
        var key = e.Key == Key.System ? e.SystemKey : e.Key == Key.ImeProcessed ? e.ImeProcessedKey : e.Key;
        if (key is Key.LeftCtrl or Key.RightCtrl or Key.LeftShift or Key.RightShift or Key.LeftAlt or Key.RightAlt or Key.LWin or Key.RWin or Key.None) return "";
        var mods = Keyboard.Modifiers;
        var parts = new List<string>();
        if ((mods & ModifierKeys.Control) != 0) parts.Add("Ctrl");
        if ((mods & ModifierKeys.Alt) != 0) parts.Add("Alt");
        if ((mods & ModifierKeys.Shift) != 0) parts.Add("Shift");
        if ((mods & ModifierKeys.Windows) != 0) parts.Add("Win");
        parts.Add(KeyText(key));
        return Shortcut.Normalize(string.Join("+", parts));
    }

    public static string KeyText(Key k) => k switch
    {
        >= Key.D0 and <= Key.D9 => ((int)(k - Key.D0)).ToString(),
        >= Key.NumPad0 and <= Key.NumPad9 => ((int)(k - Key.NumPad0)).ToString(),
        >= Key.A and <= Key.Z => k.ToString(),
        >= Key.F1 and <= Key.F24 => k.ToString(),
        Key.Return => "Enter",
        Key.Escape => "Esc",
        Key.Back => "Backspace",
        Key.Delete => "Delete",
        Key.Tab => "Tab",
        Key.Space => "Space",
        Key.Up => "Up",
        Key.Down => "Down",
        Key.Left => "Left",
        Key.Right => "Right",
        Key.PageUp => "PageUp",
        Key.PageDown => "PageDown",
        Key.Home => "Home",
        Key.End => "End",
        Key.OemPipe or Key.Oem5 => "\\",
        Key.OemQuestion => "/",
        Key.OemComma => ",",
        Key.OemPeriod => ".",
        Key.OemOpenBrackets => "[",
        Key.OemCloseBrackets => "]",
        Key.OemSemicolon => ";",
        Key.OemQuotes => "'",
        Key.OemTilde => "`",
        Key.OemMinus or Key.Subtract => "-",
        Key.OemPlus => "=",
        Key.Add => "Plus",
        _ => k.ToString(),
    };

    /// <summary>主窗口按键：找到快捷键对应的命令就执行（文本框里只认带 Ctrl / Alt 的组合，免得吃掉正常输入）</summary>
    public static bool TryHandle(KeyEventArgs e, bool inTextInput)
    {
        var g = GestureOf(e);
        if (g.Length == 0) return false;
        if (inTextInput && !g.StartsWith("Ctrl+", StringComparison.Ordinal) && !g.StartsWith("Alt+", StringComparison.Ordinal) && !(g.Length >= 2 && g[0] == 'F' && char.IsDigit(g[1]))) return false;
        foreach (var c in All)
        {
            if (c.Gesture != g) continue;
            if (c.Enabled != null && !c.Enabled()) continue;
            Execute(c.Id);
            return true;
        }
        return false;
    }

    /// <summary>当前生效的全部快捷键（冲突检测用）</summary>
    public static Dictionary<string, string> Bindings() => All.Where(c => c.Gesture.Length > 0).ToDictionary(c => c.Id, c => c.Gesture);
}
