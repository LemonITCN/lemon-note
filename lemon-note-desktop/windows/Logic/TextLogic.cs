namespace LemonNote;

/// <summary>文本差异：远端改动替换文字时映射光标，细粒度输入时算出替换区间（纯逻辑）</summary>
internal static class TextDiff
{
    /// <summary>两段文字的公共前缀、后缀长度（后缀不与前缀重叠）</summary>
    public static (int Prefix, int Suffix) Common(string a, string b)
    {
        var n = Math.Min(a.Length, b.Length);
        var p = 0;
        while (p < n && a[p] == b[p]) p++;
        // 不把代理对拆开
        if (p > 0 && p < a.Length && char.IsLowSurrogate(a[p])) p--;
        var s = 0;
        while (s < n - p && a[a.Length - 1 - s] == b[b.Length - 1 - s]) s++;
        if (s > 0 && a.Length - s < a.Length && char.IsLowSurrogate(a[a.Length - s])) s--;
        return (p, s);
    }

    /// <summary>old → new 的单个替换（from、to 是 old 里的 UTF-16 偏移）</summary>
    public static (int From, int To, string Text) Splice(string oldText, string newText)
    {
        var (p, s) = Common(oldText, newText);
        return (p, oldText.Length - s, newText.Substring(p, newText.Length - s - p));
    }

    /// <summary>old 里的偏移映射到 new 里：在改动区间之前不变，之后平移，落在区间里的放到新文字末尾</summary>
    public static int MapOffset(string oldText, string newText, int offset)
    {
        var (p, s) = Common(oldText, newText);
        if (offset <= p) return Math.Min(offset, newText.Length);
        if (offset >= oldText.Length - s) return Math.Max(0, Math.Min(newText.Length, offset + newText.Length - oldText.Length));
        return newText.Length - s;
    }
}

/// <summary>
/// 虚拟化列表的高度索引（树状数组）：块高度先估算后测量并缓存（§14.5），按滚动位置找第一个可见块、求某块的顶部坐标、总高度。
/// 插入删除时重建（O(n)），更新单个高度与查询 O(log n)。纯逻辑。
/// </summary>
internal sealed class HeightIndex
{
    private double[] h = Array.Empty<double>();
    private double[] tree = new double[1];
    private int n;

    public int Count => n;

    public void Reset(IList<double> heights)
    {
        n = heights.Count;
        h = heights.ToArray();
        tree = new double[n + 1];
        for (var i = 0; i < n; i++)
        {
            var j = i + 1;
            tree[j] += h[i];
            var parent = j + (j & -j);
            if (parent <= n) tree[parent] += tree[j];
        }
    }

    public double this[int i] => h[i];

    public void Set(int i, double value)
    {
        if (i < 0 || i >= n) return;
        var d = value - h[i];
        if (Math.Abs(d) < 0.01) return;
        h[i] = value;
        for (var j = i + 1; j <= n; j += j & -j) tree[j] += d;
    }

    /// <summary>前 i 个块的高度和 = 第 i 个块的顶部</summary>
    public double Top(int i)
    {
        double s = 0;
        for (var j = Math.Min(i, n); j > 0; j -= j & -j) s += tree[j];
        return s;
    }

    public double Total => Top(n);

    /// <summary>包含纵坐标 y 的块下标（y 超出总高度时返回最后一个；空列表返回 -1）</summary>
    public int IndexAt(double y)
    {
        if (n == 0) return -1;
        if (y <= 0) return 0;
        var pos = 0;
        var rem = y;
        var step = 1;
        while (step * 2 <= n) step *= 2;
        for (; step > 0; step >>= 1)
        {
            var next = pos + step;
            if (next <= n && tree[next] <= rem)
            {
                pos = next;
                rem -= tree[next];
            }
        }
        return Math.Min(pos, n - 1);
    }

    public void Insert(int i, double value)
    {
        var list = h.ToList();
        list.Insert(Math.Max(0, Math.Min(list.Count, i)), value);
        Reset(list);
    }

    public void RemoveAt(int i)
    {
        if (i < 0 || i >= n) return;
        var list = h.ToList();
        list.RemoveAt(i);
        Reset(list);
    }
}

/// <summary>
/// ProseMirror 块 JSON 里的文本块（leaf，§11 Selection.leaf）：按文档顺序数出顶层块里所有「内容是行内节点」的节点
/// （paragraph、heading、codeBlock、toggleTitle、表格单元格里的段落、列表项里的段落……），给出路径（content 下标序列）。
/// </summary>
internal static class Leaves
{
    /// <summary>内容是行内节点（或纯文本）的节点类型</summary>
    public static bool IsTextBlock(string type) => type is "paragraph" or "heading" or "codeBlock" or "toggleTitle";

    public static List<(List<int> Path, JObj Node)> Enumerate(JObj block)
    {
        var list = new List<(List<int>, JObj)>();
        void Walk(JObj node, List<int> path)
        {
            if (IsTextBlock(node.Str("type")))
            {
                list.Add((path, node));
                return;
            }
            var content = node.Arr("content");
            if (content == null) return;
            for (var i = 0; i < content.Count; i++)
                if (content[i] is JObj c) Walk(c, new List<int>(path) { i });
        }
        Walk(block, new List<int>());
        return list;
    }

    public static JObj? At(JObj block, IReadOnlyList<int> path)
    {
        JObj? cur = block;
        foreach (var i in path)
        {
            if (cur?.Arr("content") is not { } c || i < 0 || i >= c.Count) return null;
            cur = c[i] as JObj;
        }
        return cur;
    }

    /// <summary>行内内容的纯文字：文字原样，行内节点（mention、mathInline、hardBreak）各占一个码元 U+FFFC（§14.9 约定，与 editcore 一致）</summary>
    public const char ObjectChar = '￼';

    public static string PlainText(JObj leaf)
    {
        var sb = new System.Text.StringBuilder();
        foreach (var x in leaf.ArrOrEmpty("content").Objs())
        {
            if (x.Str("type") == "text") sb.Append(x.Str("text"));
            else sb.Append(ObjectChar);
        }
        return sb.ToString();
    }

    /// <summary>给人看的文字（复制为纯文本、搜索、大纲）：提及用标签，公式用源码，换行为 \n</summary>
    public static string ReadableText(JObj node)
    {
        var sb = new System.Text.StringBuilder();
        void Walk(JObj n)
        {
            switch (n.Str("type"))
            {
                case "text": sb.Append(n.Str("text")); return;
                case "hardBreak": sb.Append('\n'); return;
                case "mention": sb.Append(n.Obj("attrs")?.Str("label") is { Length: > 0 } l ? l : n.Obj("attrs")?.Str("date") ?? ""); return;
                case "mathInline": sb.Append(n.Obj("attrs")?.Str("latex") ?? ""); return;
            }
            foreach (var c in n.ArrOrEmpty("content").Objs()) Walk(c);
            if (IsTextBlock(n.Str("type")) && sb.Length > 0 && sb[sb.Length - 1] != '\n') sb.Append('\n');
        }
        Walk(node);
        return sb.ToString().TrimEnd('\n');
    }
}

/// <summary>行内内容的一段：文字（带格式）或一个行内节点</summary>
internal sealed class InlineSpan
{
    public string Text = "";
    /// <summary>格式（ProseMirror marks 数组，原样保留未知格式）</summary>
    public JArr Marks = new();
    /// <summary>行内节点（mention、mathInline、hardBreak 等）；文字段为 null</summary>
    public JObj? Node;

    public bool IsText => Node == null;
    public int Length => Node == null ? Text.Length : 1;

    public bool HasMark(string type) => Marks.Objs().Any(m => m.Str("type") == type);
    public JObj? Mark(string type) => Marks.Objs().FirstOrDefault(m => m.Str("type") == type);
}

/// <summary>ProseMirror 行内 JSON ↔ 段落列表（原生文本视图读写用；纯逻辑）</summary>
internal static class InlineModel
{
    public static List<InlineSpan> FromContent(JArr? content)
    {
        var list = new List<InlineSpan>();
        if (content == null) return list;
        foreach (var x in content.Objs())
        {
            if (x.Str("type") == "text") list.Add(new InlineSpan { Text = x.Str("text"), Marks = x.Arr("marks") is { } m ? (JArr)Json.Clone(m)! : new JArr() });
            else list.Add(new InlineSpan { Node = x.Clone(), Marks = x.Arr("marks") is { } m2 ? (JArr)Json.Clone(m2)! : new JArr() });
        }
        return list;
    }

    /// <summary>段落 → content 数组：相邻同格式的文字合并，空文字去掉</summary>
    public static JArr ToContent(IEnumerable<InlineSpan> spans)
    {
        var outp = new JArr();
        JObj? last = null;
        foreach (var s in spans)
        {
            if (s.Node != null)
            {
                var n = s.Node.Clone();
                if (s.Marks.Count > 0) n["marks"] = Json.Clone(s.Marks);
                outp.Add(n);
                last = null;
                continue;
            }
            if (s.Text.Length == 0) continue;
            if (last != null && SameMarks(last.Arr("marks"), s.Marks))
            {
                last["text"] = last.Str("text") + s.Text;
                continue;
            }
            last = Json.O("type", "text", "text", s.Text);
            if (s.Marks.Count > 0) last["marks"] = Json.Clone(s.Marks);
            outp.Add(last);
        }
        return outp;
    }

    public static bool SameMarks(JArr? a, JArr? b)
    {
        var x = a ?? new JArr();
        var y = b ?? new JArr();
        if (x.Count != y.Count) return false;
        var sx = x.Objs().Select(Json.Canonical).OrderBy(s => s, StringComparer.Ordinal).ToList();
        var sy = y.Objs().Select(Json.Canonical).OrderBy(s => s, StringComparer.Ordinal).ToList();
        return sx.SequenceEqual(sy);
    }

    public static int Length(IEnumerable<InlineSpan> spans) => spans.Sum(s => s.Length);
}
