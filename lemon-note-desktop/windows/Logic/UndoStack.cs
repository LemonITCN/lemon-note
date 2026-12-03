namespace LemonNote;

/// <summary>一个块在一步编辑前后的状态（null 表示不存在：新建 / 删除），Index 是它在页面顶层块里的位置</summary>
internal sealed class BlockChange
{
    public string Id = "";
    public JObj? Before;
    public JObj? After;
    public int IndexBefore = -1;
    public int IndexAfter = -1;
}

/// <summary>一步撤销：若干块的前后状态 + 前后选区</summary>
internal sealed class UndoStep
{
    public readonly List<BlockChange> Changes = new();
    public JObj? SelBefore;
    public JObj? SelAfter;
    /// <summary>typing：连续输入（500 ms 内合并）；其他每次一步</summary>
    public string Kind = "";
    public long At;

    public UndoStep Inverse()
    {
        var s = new UndoStep { SelBefore = SelAfter, SelAfter = SelBefore, Kind = Kind, At = At };
        foreach (var c in Changes) s.Changes.Add(new BlockChange { Id = c.Id, Before = c.After, After = c.Before, IndexBefore = c.IndexAfter, IndexAfter = c.IndexBefore });
        return s;
    }
}

/// <summary>
/// 按页面的撤销栈（docs/desktop.md §14.5）：界面持有，记录块级前后状态与选区，连续输入 500 ms 内合并为一步；
/// 撤销的结果同样作为新的编辑经块操作接口提交（CRDT 下撤销不会撤掉别人的字）。纯逻辑，不依赖 WPF。
/// </summary>
internal sealed class UndoStack
{
    private readonly List<UndoStep> undo = new();
    private readonly List<UndoStep> redo = new();
    public int Limit = 200;
    public int MergeMs = 500;

    public bool CanUndo => undo.Count > 0;
    public bool CanRedo => redo.Count > 0;
    public int Count => undo.Count;

    /// <summary>记一步（nowMs 由调用方给，测试用固定时间）</summary>
    public void Push(UndoStep step, long nowMs)
    {
        if (step.Changes.Count == 0) return;
        step.At = nowMs;
        redo.Clear();
        if (step.Kind == "typing" && undo.Count > 0)
        {
            var last = undo[undo.Count - 1];
            if (last.Kind == "typing" && nowMs - last.At <= MergeMs && SameBlocks(last, step))
            {
                // 合并：保留最早的 Before，换成最新的 After
                foreach (var c in step.Changes)
                {
                    var lc = last.Changes.First(x => x.Id == c.Id);
                    lc.After = c.After;
                    lc.IndexAfter = c.IndexAfter;
                }
                last.SelAfter = step.SelAfter;
                last.At = nowMs;
                return;
            }
        }
        undo.Add(step);
        if (undo.Count > Limit) undo.RemoveAt(0);
    }

    private static bool SameBlocks(UndoStep a, UndoStep b) =>
        a.Changes.Count == b.Changes.Count && b.Changes.All(c => a.Changes.Any(x => x.Id == c.Id && x.After != null && c.Before != null));

    /// <summary>取出要撤销的一步（返回的是「要应用的」变化：After 是撤销后的状态）</summary>
    public UndoStep? Undo()
    {
        if (undo.Count == 0) return null;
        var s = undo[undo.Count - 1];
        undo.RemoveAt(undo.Count - 1);
        redo.Add(s);
        return s.Inverse();
    }

    public UndoStep? Redo()
    {
        if (redo.Count == 0) return null;
        var s = redo[redo.Count - 1];
        redo.RemoveAt(redo.Count - 1);
        undo.Add(s);
        return s;
    }

    /// <summary>不再合并下一次输入（光标跳走、失去焦点时）</summary>
    public void Seal()
    {
        if (undo.Count > 0) undo[undo.Count - 1].Kind = "sealed";
    }

    public void Clear()
    {
        undo.Clear();
        redo.Clear();
    }

    /// <summary>
    /// 把一步应用到顶层块列表上（按 id 替换 / 删除，新增的块按 IndexAfter 插入）。返回受影响块的新内容。
    /// 远端在此期间改过的块：按 id 找当前位置，找不到的删除忽略、新增插到 IndexAfter（不超过末尾）。
    /// </summary>
    public static void Apply(List<JObj> blocks, UndoStep step)
    {
        foreach (var c in step.Changes.Where(x => x.After == null))
        {
            var i = blocks.FindIndex(b => BlockLedger.IdOf(b) == c.Id);
            if (i >= 0) blocks.RemoveAt(i);
        }
        foreach (var c in step.Changes.Where(x => x.After != null).OrderBy(x => x.IndexAfter))
        {
            var i = blocks.FindIndex(b => BlockLedger.IdOf(b) == c.Id);
            var node = c.After!.Clone();
            if (i >= 0) blocks[i] = node;
            else blocks.Insert(Math.Max(0, Math.Min(blocks.Count, c.IndexAfter < 0 ? blocks.Count : c.IndexAfter)), node);
        }
    }

    /// <summary>比较两份顶层块列表，得出一步（编辑命令执行前后各取一份）</summary>
    public static UndoStep Diff(IReadOnlyList<JObj> before, IReadOnlyList<JObj> after, string kind = "")
    {
        var step = new UndoStep { Kind = kind };
        var b = new Dictionary<string, (JObj Node, int Index)>(StringComparer.Ordinal);
        for (var i = 0; i < before.Count; i++) b[BlockLedger.IdOf(before[i])] = (before[i], i);
        var a = new Dictionary<string, (JObj Node, int Index)>(StringComparer.Ordinal);
        for (var i = 0; i < after.Count; i++) a[BlockLedger.IdOf(after[i])] = (after[i], i);
        foreach (var kv in b)
        {
            if (!a.TryGetValue(kv.Key, out var na)) step.Changes.Add(new BlockChange { Id = kv.Key, Before = kv.Value.Node.Clone(), IndexBefore = kv.Value.Index });
            else if (Json.Canonical(kv.Value.Node) != Json.Canonical(na.Node) || kv.Value.Index != na.Index && MovedRelative(before, after, kv.Key))
                step.Changes.Add(new BlockChange { Id = kv.Key, Before = kv.Value.Node.Clone(), After = na.Node.Clone(), IndexBefore = kv.Value.Index, IndexAfter = na.Index });
        }
        foreach (var kv in a)
            if (!b.ContainsKey(kv.Key)) step.Changes.Add(new BlockChange { Id = kv.Key, After = kv.Value.Node.Clone(), IndexAfter = kv.Value.Index });
        return step;
    }

    /// <summary>块的前一个邻居变了才算移动（别的块插入删除导致的下标变化不算）</summary>
    private static bool MovedRelative(IReadOnlyList<JObj> before, IReadOnlyList<JObj> after, string id)
    {
        string Prev(IReadOnlyList<JObj> list, Func<string, bool> alive)
        {
            for (var i = 0; i < list.Count; i++)
            {
                if (BlockLedger.IdOf(list[i]) != id) continue;
                for (var j = i - 1; j >= 0; j--)
                {
                    var pid = BlockLedger.IdOf(list[j]);
                    if (alive(pid)) return pid;
                }
                return "";
            }
            return "";
        }
        var inBoth = new HashSet<string>(before.Select(BlockLedger.IdOf).Intersect(after.Select(BlockLedger.IdOf)));
        return Prev(before, inBoth.Contains) != Prev(after, inBoth.Contains);
    }
}
