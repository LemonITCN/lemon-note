namespace LemonNote;

/// <summary>
/// 快捷键文字（cmd.list 的默认快捷键与用户设置，§13.5、§14.6）：统一成 Windows 写法「Ctrl+Shift+P」。
/// 核心给的可能是 Mod / Cmd / Meta / Ctrl / Alt / Option / Shift 加键名，Mod 在 Windows 上就是 Ctrl。纯逻辑。
/// </summary>
internal static class Shortcut
{
    private static readonly string[] Order = { "Ctrl", "Alt", "Shift", "Win" };

    public static string Normalize(string? s)
    {
        if (string.IsNullOrWhiteSpace(s)) return "";
        var parts = s!.Replace(" ", "").Split(new[] { '+' }, StringSplitOptions.None).ToList();
        // 「Ctrl++」这样的加号键
        if (s.EndsWith("++", StringComparison.Ordinal)) { parts.RemoveAll(p => p.Length == 0); parts.Add("Plus"); }
        var mods = new HashSet<string>(StringComparer.Ordinal);
        var key = "";
        foreach (var raw in parts)
        {
            if (raw.Length == 0) continue;
            var p = raw.ToLowerInvariant();
            switch (p)
            {
                case "mod": case "cmd": case "command": case "ctrl": case "control": mods.Add("Ctrl"); break;
                case "alt": case "option": case "opt": mods.Add("Alt"); break;
                case "shift": mods.Add("Shift"); break;
                case "win": case "super": case "meta": mods.Add("Win"); break;
                default: key = KeyName(raw); break;
            }
        }
        if (key.Length == 0) return "";
        return string.Join("+", Order.Where(mods.Contains).Concat(new[] { key }));
    }

    private static string KeyName(string k)
    {
        var l = k.ToLowerInvariant();
        return l switch
        {
            "enter" or "return" => "Enter",
            "esc" or "escape" => "Esc",
            "backspace" => "Backspace",
            "delete" or "del" => "Delete",
            "tab" => "Tab",
            "space" => "Space",
            "up" or "arrowup" => "Up",
            "down" or "arrowdown" => "Down",
            "left" or "arrowleft" => "Left",
            "right" or "arrowright" => "Right",
            "pageup" => "PageUp",
            "pagedown" => "PageDown",
            "home" => "Home",
            "end" => "End",
            "plus" => "Plus",
            "=" => "=",
            "\\" or "backslash" => "\\",
            "/" or "slash" => "/",
            "," or "comma" => ",",
            "." or "period" => ".",
            "[" => "[",
            "]" => "]",
            ";" => ";",
            "'" => "'",
            "`" => "`",
            "-" or "minus" => "-",
            _ when l.Length > 1 && l[0] == 'f' && int.TryParse(l.Substring(1), out var fn) && fn is >= 1 and <= 24 => "F" + fn,
            _ when l.Length == 1 => l.ToUpperInvariant(),
            _ => char.ToUpperInvariant(k[0]) + k.Substring(1),
        };
    }

    /// <summary>冲突检测：返回与 gesture 相同的其他命令 id</summary>
    public static List<string> Conflicts(IDictionary<string, string> bindings, string commandId, string gesture)
    {
        var g = Normalize(gesture);
        if (g.Length == 0) return new List<string>();
        return bindings.Where(kv => kv.Key != commandId && Normalize(kv.Value) == g).Select(kv => kv.Key).ToList();
    }
}

/// <summary>模糊匹配（命令面板本地过滤用；快速切换走核心的 search mode=titles，支持拼音首字母）</summary>
internal static class Fuzzy
{
    /// <summary>得分：0 表示不匹配；连续命中、词首命中、靠前命中得分高。大小写不敏感，查询里的空格分成多个词都要命中。</summary>
    public static double Score(string query, string text)
    {
        if (string.IsNullOrEmpty(query)) return 1;
        if (string.IsNullOrEmpty(text)) return 0;
        double total = 0;
        foreach (var word in query.Split(new[] { ' ' }, StringSplitOptions.RemoveEmptyEntries))
        {
            var s = ScoreWord(word.ToLowerInvariant(), text.ToLowerInvariant(), text);
            if (s <= 0) return 0;
            total += s;
        }
        return total;
    }

    private static double ScoreWord(string q, string lower, string original)
    {
        var idx = lower.IndexOf(q, StringComparison.Ordinal);
        if (idx >= 0) return 100 + (idx == 0 ? 50 : IsWordStart(original, idx) ? 25 : 0) - idx * 0.5 + q.Length * 2;
        double score = 0;
        var ti = 0;
        var run = 0;
        foreach (var c in q)
        {
            var found = lower.IndexOf(c, ti);
            if (found < 0) return 0;
            run = found == ti ? run + 1 : 0;
            score += 1 + run * 2 + (IsWordStart(original, found) ? 3 : 0);
            ti = found + 1;
        }
        return score;
    }

    private static bool IsWordStart(string s, int i) => i == 0 || !char.IsLetterOrDigit(s[i - 1]) || char.IsUpper(s[i]) && char.IsLower(s[i - 1]);
}
