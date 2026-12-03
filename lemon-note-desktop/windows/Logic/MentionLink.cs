namespace LemonNote;

/// <summary>
/// 未链接的提及一键链接（§15.1：客户端自己做）：在块内容里找第一处标题或别名（不在代码、链接里，也不在代码块里），
/// 把这段文字换成页面提及 {type: "mention", attrs: {kind: "page", id, label}}，前后文字保留原有标记。找不到返回 null。
/// </summary>
internal static class MentionLink
{
    public static JObj? Apply(JObj block, string pageId, string label, IEnumerable<string> texts)
    {
        var copy = block.Clone();
        foreach (var t in texts.Where(x => x.Trim().Length > 0).Distinct())
            if (Walk(copy, pageId, label, t.Trim())) return copy;
        return null;
    }

    private static bool Walk(JObj node, string pageId, string label, string text)
    {
        if (node.Str("type") is "codeBlock" or "code" or "mathBlock" or "mermaid" or "graphviz") return false;
        if (node["content"] is not JArr content) return false;
        for (var i = 0; i < content.Count; i++)
        {
            if (content[i] is not JObj child) continue;
            if (child.Str("type") == "text")
            {
                if (Skipped(child)) continue;
                var s = child.Str("text");
                var at = s.IndexOf(text, StringComparison.OrdinalIgnoreCase);
                if (at < 0) continue;
                var parts = new List<object?>();
                if (at > 0) parts.Add(Piece(child, s.Substring(0, at)));
                parts.Add(Json.O("type", "mention", "attrs", Json.O("kind", "page", "id", pageId, "label", label)));
                if (at + text.Length < s.Length) parts.Add(Piece(child, s.Substring(at + text.Length)));
                content.RemoveAt(i);
                for (var k = 0; k < parts.Count; k++) content.Insert(i + k, parts[k]);
                return true;
            }
            if (Walk(child, pageId, label, text)) return true;
        }
        return false;
    }

    private static bool Skipped(JObj textNode) => textNode["marks"] is JArr marks && marks.Objs().Any(m => m.Str("type") is "code" or "link");

    private static JObj Piece(JObj original, string text)
    {
        var n = original.Clone();
        n["text"] = text;
        return n;
    }
}
