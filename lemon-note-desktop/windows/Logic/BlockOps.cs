namespace LemonNote;

/// <summary>服务器已确认的块状态（同网页版 blockSync 的 Known，另加 §9.7 的 seq）</summary>
internal sealed class KnownBlock
{
    public long Version;
    public long Seq;
    public string Position = "";
    public string Json = "";
    /// <summary>上次确认的块内容（put 时作为合并基准 base_data 带上，§9.7：没有基准时后台刚合并进来的别人的字会被当成删掉）</summary>
    public JObj? Data;
}

/// <summary>
/// 页面正文与服务器之间的块级差异（docs/desktop.md §11、网页版 components/editor/blockSync.ts 的 computeOps）：
/// 按块 id 与上次确认的状态比对，得出 put（新增或内容 / 位置变了）与 del；保持相对顺序不变的已有块沿用原位置（最长递增子序列），
/// 其余块在相邻的保留块之间生成新的分数索引。纯逻辑，不依赖 WPF（单元测试直接用）。
/// </summary>
internal sealed class BlockLedger
{
    public readonly Dictionary<string, KnownBlock> Known = new(StringComparer.Ordinal);

    public void Reset(IEnumerable<JObj> serverBlocks)
    {
        Known.Clear();
        foreach (var b in serverBlocks) Remember(b);
    }

    /// <summary>记下服务器给的块（GET /api/pages/{id} 的 blocks 项：{id, type, position, data, version, seq}）</summary>
    public void Remember(JObj b)
    {
        var id = b.Str("id");
        if (id.Length == 0) return;
        Known[id] = new KnownBlock
        {
            Version = b.Long("version"),
            Seq = b.Long("seq"),
            Position = b.Str("position"),
            Json = Json.Canonical(b["data"]),
            Data = (b["data"] as JObj)?.Clone(),
        };
    }

    /// <summary>块的 id（顶层节点 attrs.id）</summary>
    public static string IdOf(JObj node) => node.Obj("attrs")?.Str("id") ?? "";

    /// <summary>这个块在本地有没有改过（与已确认内容不同，或者是本地新建还没提交的）</summary>
    public bool IsDirty(JObj node)
    {
        var id = IdOf(node);
        if (!Known.TryGetValue(id, out var k)) return true;
        return k.Json != Json.Canonical(node);
    }

    public bool IsKnown(string id) => Known.ContainsKey(id);

    /// <summary>计算块操作。nodes 是当前页面的全部顶层节点（按显示顺序）。</summary>
    public List<JObj> ComputeOps(IReadOnlyList<JObj> nodes)
    {
        var ops = new List<JObj>();
        var seen = new HashSet<string>(StringComparer.Ordinal);
        var idxs = new List<int>();
        var poss = new List<string>();
        for (var i = 0; i < nodes.Count; i++)
        {
            var id = IdOf(nodes[i]);
            if (Known.TryGetValue(id, out var k) && !seen.Contains(id))
            {
                idxs.Add(i);
                poss.Add(k.Position);
            }
            seen.Add(id);
        }
        var keep = new HashSet<int>(FracIdx.Lis(poss).Select(x => idxs[x]));
        seen.Clear();
        string? prev = null;
        var positions = new string[nodes.Count];
        for (var i = 0; i < nodes.Count; i++)
        {
            var id = IdOf(nodes[i]);
            string pos;
            if (keep.Contains(i) && !seen.Contains(id)) pos = Known[id].Position;
            else
            {
                string? next = null;
                for (var j = i + 1; j < nodes.Count; j++)
                    if (keep.Contains(j))
                    {
                        next = Known[IdOf(nodes[j])].Position;
                        break;
                    }
                try { pos = FracIdx.Between(prev, next); }
                catch { pos = FracIdx.Between(prev, null); }
            }
            positions[i] = pos;
            prev = pos;
            seen.Add(id);
        }
        var present = new HashSet<string>(StringComparer.Ordinal);
        for (var i = 0; i < nodes.Count; i++)
        {
            var n = nodes[i];
            var id = IdOf(n);
            if (id.Length == 0 || !present.Add(id)) continue;
            var cj = Json.Canonical(n);
            Known.TryGetValue(id, out var k);
            if (k != null && k.Json == cj && k.Position == positions[i]) continue;
            var op = Json.O("op", "put", "id", id, "type", n.Str("type"), "data", n.Clone(), "position", positions[i], "base_version", k?.Version ?? 0);
            if (k != null && k.Seq > 0) op["base_seq"] = k.Seq;
            if (k?.Data != null) op["base_data"] = k.Data;
            op["$json"] = cj;
            ops.Add(op);
        }
        foreach (var kv in Known)
            if (!present.Contains(kv.Key))
            {
                var op = Json.O("op", "del", "id", kv.Key, "base_version", kv.Value.Version);
                if (kv.Value.Seq > 0) op["base_seq"] = kv.Value.Seq;
                ops.Add(op);
            }
        return ops;
    }

    /// <summary>把要提交的操作去掉本地用的字段</summary>
    public static JArr Wire(List<JObj> ops)
    {
        var a = new JArr();
        foreach (var o in ops)
        {
            var c = new JObj();
            foreach (var kv in o) if (!kv.Key.StartsWith("$", StringComparison.Ordinal)) c[kv.Key] = kv.Value;
            a.Add(c);
        }
        return a;
    }

    /// <summary>
    /// 服务器回执（{results: [{id, version, seq?, data?, conflict?, deleted?}]}）：更新已确认状态。
    /// 返回服务器合并过的块（§9.7：带 data 且与提交的内容不同），界面用它更新视图（保持光标）。
    /// </summary>
    public List<JObj> Acknowledge(List<JObj> ops, JArr results, out bool conflict)
    {
        conflict = false;
        var merged = new List<JObj>();
        foreach (var r in results.Objs())
        {
            var id = r.Str("id");
            var op = ops.FirstOrDefault(o => o.Str("id") == id);
            if (op == null) continue;
            if (r.Bool("conflict")) conflict = true;
            if (op.Str("op") == "del" || r.Bool("deleted"))
            {
                Known.Remove(id);
                continue;
            }
            var json = op.Str("$json");
            var confirmed = op["data"] as JObj;
            if (r["data"] is JObj data)
            {
                var dj = Json.Canonical(data);
                confirmed = data;
                if (dj != json)
                {
                    json = dj;
                    merged.Add(data);
                }
            }
            Known[id] = new KnownBlock { Version = r.Long("version"), Seq = r.Long("seq", Known.TryGetValue(id, out var old) ? old.Seq : 0), Position = op.Str("position"), Json = json, Data = confirmed?.Clone() };
        }
        return merged;
    }
}
