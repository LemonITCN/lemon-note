namespace LemonNote;

/// <summary>
/// 资源计数（docs/desktop.md §14.8）：统计存活的页面视图、块视图、文本编辑视图、Scene、位图、事件订阅、定时器、窗口数量。
/// 每个视图在创建时 Add、释放时 Remove（成对写在构造与 Dispose 里），「关于 → 诊断」与 --selftest-ui 读这里判断有没有泄漏。
/// 纯逻辑，不依赖 WPF（单元测试直接用）。
/// </summary>
internal static class ResourceCounter
{
    /// <summary>计数的类别（固定几种，诊断页按这个顺序显示）</summary>
    public static readonly string[] Kinds = { "page_view", "block_view", "text_view", "scene", "bitmap", "bitmap_bytes", "event", "timer", "window", "tab" };

    private static readonly Dictionary<string, long> Counts = new(StringComparer.Ordinal);
    private static readonly Dictionary<string, long> Peaks = new(StringComparer.Ordinal);
    private static readonly object Lock = new();

    /// <summary>调试开关：打开后每次增减都记日志（设置 → 关于 → 诊断 → 资源计数）</summary>
    public static bool Trace;

    public static void Add(string kind, long n = 1)
    {
        long v;
        lock (Lock)
        {
            Counts.TryGetValue(kind, out v);
            v += n;
            Counts[kind] = v;
            if (!Peaks.TryGetValue(kind, out var p) || v > p) Peaks[kind] = v;
        }
        if (Trace) Log.Info($"资源 +{n} {kind} = {v}");
    }

    public static void Remove(string kind, long n = 1)
    {
        long v;
        lock (Lock)
        {
            Counts.TryGetValue(kind, out v);
            v -= n;
            if (v < 0)
            {
                // 计数变负说明有地方释放了两次或漏了 Add：记下来，自测会报告
                Underflows++;
                v = 0;
            }
            Counts[kind] = v;
        }
        if (Trace) Log.Info($"资源 -{n} {kind} = {v}");
    }

    /// <summary>计数变负的次数（释放两次）</summary>
    public static int Underflows { get; private set; }

    public static long Get(string kind)
    {
        lock (Lock) return Counts.TryGetValue(kind, out var v) ? v : 0;
    }

    public static Dictionary<string, long> Snapshot()
    {
        lock (Lock)
        {
            var d = new Dictionary<string, long>(StringComparer.Ordinal);
            foreach (var k in Kinds) d[k] = Counts.TryGetValue(k, out var v) ? v : 0;
            foreach (var kv in Counts) if (!d.ContainsKey(kv.Key)) d[kv.Key] = kv.Value;
            return d;
        }
    }

    public static long Peak(string kind)
    {
        lock (Lock) return Peaks.TryGetValue(kind, out var v) ? v : 0;
    }

    /// <summary>两次快照之差（自测：打开关闭 50 次前后应当一致）</summary>
    public static Dictionary<string, long> Diff(Dictionary<string, long> before, Dictionary<string, long> after)
    {
        var d = new Dictionary<string, long>(StringComparer.Ordinal);
        foreach (var k in before.Keys.Union(after.Keys))
        {
            before.TryGetValue(k, out var a);
            after.TryGetValue(k, out var b);
            if (a != b) d[k] = b - a;
        }
        return d;
    }

    public static void ResetForTests()
    {
        lock (Lock)
        {
            Counts.Clear();
            Peaks.Clear();
            Underflows = 0;
        }
    }
}

/// <summary>在构造时计数、Dispose 时扣减的小工具（视图持有一个，释放时 Dispose）</summary>
internal sealed class CountedResource : IDisposable
{
    private string? kind;
    private readonly long n;

    public CountedResource(string kind, long n = 1)
    {
        this.kind = kind;
        this.n = n;
        ResourceCounter.Add(kind, n);
        LiveObjects.Track(this, kind);
    }

    public void Dispose()
    {
        if (kind == null) return;
        ResourceCounter.Remove(kind, n);
        kind = null;
    }
}

/// <summary>
/// 自测用的存活对象统计（--selftest-ui 打开）：登记对象的弱引用，完整 GC 之后数还活着的。
/// 计数（ResourceCounter）只说明 Dispose 有没有成对调用；这里说明释放后对象有没有真的被回收（被静态事件、缓存、闭包抓住的会留下来）。
/// CountedResource 登记自己（只有拥有它的视图引用它，存活即视图存活）；其他关键对象（分屏、文本框）直接登记。
/// </summary>
internal static class LiveObjects
{
    public static bool Enabled;
    private static readonly Dictionary<string, List<WeakReference>> Refs = new(StringComparer.Ordinal);
    private static readonly object Lock = new();

    public static void Track(object o, string kind)
    {
        if (!Enabled) return;
        lock (Lock)
        {
            if (!Refs.TryGetValue(kind, out var list)) Refs[kind] = list = new List<WeakReference>();
            if (list.Count > 4096) list.RemoveAll(w => !w.IsAlive);
            list.Add(new WeakReference(o));
        }
    }

    /// <summary>各类还活着的对象数（调用前先做完整 GC）</summary>
    public static Dictionary<string, long> Alive()
    {
        var d = new Dictionary<string, long>(StringComparer.Ordinal);
        lock (Lock)
            foreach (var kv in Refs)
            {
                kv.Value.RemoveAll(w => !w.IsAlive);
                d[kv.Key] = kv.Value.Count;
            }
        return d;
    }
}
