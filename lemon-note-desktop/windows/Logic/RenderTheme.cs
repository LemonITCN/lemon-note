namespace LemonNote;

/// <summary>
/// 重内容请求的主题参数与界面侧缓存键（跨端自查：浅色页面里白板按深色画）。
/// 每个 render.* / graph.get 请求都在发出那一刻盖上当前的 theme 与 accent（覆盖参数里可能残留的旧值），
/// 界面侧缓存键由「方法 + 盖章后的参数（规范化 JSON）+ 额外维度（宽度等）」组成，主题或强调色变了键一定不同。
/// </summary>
internal static class RenderTheme
{
    /// <summary>复制参数并写入当前主题与强调色（原参数不改）</summary>
    public static JObj Stamp(JObj args, string theme, string accent)
    {
        var a = args.Clone();
        a["theme"] = theme == "dark" ? "dark" : "light";
        if (accent.Length > 0) a["accent"] = accent;
        else a.Remove("accent");
        return a;
    }

    /// <summary>缓存键：参数必须是盖过章的（含 theme / accent）</summary>
    public static string Key(string method, JObj stampedArgs, string extra = "") => method + "|" + Json.Canonical(stampedArgs) + "|" + extra;
}
