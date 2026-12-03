using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 页面编辑器（§11、§14.5）：持有页面的顶层块 JSON、已确认状态（BlockLedger）、撤销栈；
/// 文本块里的打字由原生视图完成，写回块 JSON 后每 150 ms 合并提交（POST /api/pages/{id}/ops，带 base_version / base_seq）；
/// 回车、退格合并、Tab、Markdown 快捷输入、斜杠菜单、提及、格式、转换、粘贴等一切编辑命令都走核心的 edit.apply（纯函数），
/// 界面只负责把结果画出来、进撤销栈、提交、管理焦点与选区。远端改动按块替换（编辑中的块保持光标，输入法组字期间推迟）。
/// 块级的纯列表操作（拖动排序、上移下移、复制块、删除整块）直接在本地改列表，位置由分数索引决定。
/// </summary>
internal sealed class PageEditor : Border, BlockListPanel.ISource, IDisposable
{
    public readonly PageView? Page;
    public readonly string Ws, PageId, SpaceId;
    public readonly List<JObj> Blocks = new();
    private readonly BlockLedger ledger = new();
    private readonly UndoStack undo = new();
    /// <summary>撤销基线：上一步之后各块的状态（按 id）</summary>
    private readonly Dictionary<string, JObj> baseline = new(StringComparer.Ordinal);
    public readonly BlockListPanel Panel = new();
    private readonly ScrollViewer scroll;
    private readonly Canvas overlay = new() { IsHitTestVisible = false };
    private readonly List<IDisposable> subs = new();
    private readonly CountedResource counted = new("page_view");
    private bool editable;
    private bool disposed;
    public readonly object BitmapOwner = new();
    public readonly Observable SaveStateChanged = new();
    public readonly Observable OutlineChanged = new();
    public string SaveState = "saved";
    internal int ToggleLevel;

    // 提交
    private DispatcherTimerLite? commitTimer;
    private bool inflight, pendingAfterFlight;
    private DispatcherTimerLite? retryTimer;

    // 选区
    public TopBlockView? FocusBlock;
    public ILeaf? FocusLeaf;
    private readonly List<string> selectedIds = new();
    private string? pressBlock;
    private bool blockDragging;

    public PageEditor(PageView? page, string ws, string pageId, string spaceId, JArr serverBlocks, bool editable)
    {
        Page = page;
        Ws = ws;
        PageId = pageId;
        SpaceId = spaceId;
        this.editable = editable;
        foreach (var b in serverBlocks.Objs())
        {
            if (b["data"] is not JObj data) continue;
            // 顶层节点 attrs.id 必须与块 id 一致（服务端保证；这里兜底）
            var attrs = data.Obj("attrs") ?? new JObj();
            if (attrs.Str("id").Length == 0) attrs["id"] = b.Str("id");
            data["attrs"] = attrs;
            Blocks.Add(data);
        }
        ledger.Reset(serverBlocks.Objs());
        if (Blocks.Count == 0 && editable) Blocks.Add(NewParagraph());
        foreach (var b in Blocks) baseline[BlockLedger.IdOf(b)] = b.Clone();
        Panel.Focusable = true;
        Panel.FocusVisualStyle = null;
        scroll = new ScrollViewer { Content = Panel, CanContentScroll = true, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false };
        var g = new Grid();
        g.Children.Add(scroll);
        g.Children.Add(overlay);
        Child = g;
        Panel.Reset(this);
        Panel.PreviewMouseLeftButtonDown += OnPanelMouseDown;
        Panel.PreviewMouseMove += OnPanelMouseMove;
        Panel.PreviewMouseLeftButtonUp += OnPanelMouseUp;
        Panel.KeyDown += OnPanelKey;
        Panel.Scrolled += OnScrolled;
        Panel.AllowDrop = true;
        Panel.DragOver += OnDragOver;
        Panel.Drop += OnDrop;
        Panel.DragLeave += (_, _) => HideDropLine();
        var store = Workspaces.Store(ws);
        subs.Add(store.On("blocks", OnRemoteBlocks));
        subs.Add(store.On("presence", OnPresence));
        Settings.Changed.Watch(this, () => { foreach (var v in Panel.Realized.OfType<TopBlockView>()) v.Rebuild(v.Node); Panel.Reset(this); });
        Theme.Changed.Watch(this, () => { foreach (var v in Panel.Realized.OfType<TopBlockView>()) v.Rebuild(v.Node); });
        SetResourceReference(BackgroundProperty, TK.Bg);
    }

    public bool Editable => editable;

    public void SetEditable(bool on)
    {
        if (editable == on) return;
        editable = on;
        foreach (var v in Panel.Realized.OfType<TopBlockView>()) v.SetEditable(on);
    }

    /// <summary>正文字号（小字号 14，§14.3）</summary>
    public double FontSize => (Page?.SmallText == true ? 14 : Theme.ContentSize) * (Settings.ContentFontSize > 0 ? Settings.ContentFontSize / 16.0 : 1);
    public double ContentWidth => Panel.ContentWidth;

    public void SetFullWidth(bool on)
    {
        Panel.FullWidth = on;
        Panel.InvalidateMeasure();
    }

    public static JObj NewParagraph() => Json.O("type", "paragraph", "attrs", Json.O("id", NewId()));

    private const string Enc = "0123456789abcdefghjkmnpqrstvwxyz";
    private static readonly Random Rnd = new();

    /// <summary>与服务端 ULID 同格式的 26 位小写块 id（同网页版 newBlockId）</summary>
    public static string NewId()
    {
        var ts = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
        var c = new char[26];
        for (var i = 9; i >= 0; i--)
        {
            c[i] = Enc[(int)(ts % 32)];
            ts /= 32;
        }
        lock (Rnd) for (var i = 10; i < 26; i++) c[i] = Enc[Rnd.Next(32)];
        return new string(c);
    }

    // ================= ISource（虚拟化列表） =================

    public int Count => Blocks.Count;
    public string IdAt(int index) => BlockLedger.IdOf(Blocks[index]);

    public double Estimate(int index, double width)
    {
        var n = Blocks[index];
        var text = Leaves.ReadableText(n);
        var lines = Math.Max(1, text.Split('\n').Sum(l => Math.Max(1, Math.Ceiling(l.Length * FontSize * 0.6 / Math.Max(200, width)))));
        var lh = FontSize * Theme.BodyLineHeight;
        var extra = n.Str("type") switch
        {
            "heading" => 24,
            "image" => 300,
            "mermaid" or "graphviz" or "chart" or "mindmap" or "whiteboard" => 300,
            "childDatabase" => 320,
            "codeBlock" => 40,
            "callout" => 30,
            "table" => 20 + 10 * n.ArrOrEmpty("content").Count,
            _ => 0,
        };
        return lines * lh + Theme.BlockPadY * 2 + Theme.BlockGap + extra;
    }

    public FrameworkElement Realize(int index) => new TopBlockView(this, Blocks[index], editable) { Selected = selectedIds.Contains(IdAt(index)) };

    public void Release(string id, FrameworkElement view)
    {
        if (view is TopBlockView v)
        {
            if (ReferenceEquals(FocusBlock, v))
            {
                FocusBlock = null;
                FocusLeaf = null;
            }
            v.Dispose();
        }
    }

    private int IndexOf(string id) => Blocks.FindIndex(b => BlockLedger.IdOf(b) == id);
    private TopBlockView? ViewOf(string id) => Panel.ViewOf(id) as TopBlockView;

    /// <summary>确保某个块有视图（不在可见范围时先滚过去）</summary>
    private TopBlockView? EnsureView(string id)
    {
        if (ViewOf(id) is { } v) return v;
        var i = IndexOf(id);
        if (i < 0) return null;
        Panel.ScrollToIndex(i);
        Panel.UpdateLayout();
        return ViewOf(id);
    }

    // ================= 头部 =================

    public void SetHeader(FrameworkElement header) => Panel.Header = header;

    // ================= 打字与提交 =================

    /// <summary>文本视图里打了字（内容已写回 view.Node）：进撤销栈（连续输入合并）、排队提交、细粒度输入告诉核心</summary>
    public void BlockTyped(TopBlockView v, ILeaf leaf)
    {
        var id = v.Id;
        var i = IndexOf(id);
        if (i < 0) return;
        Blocks[i] = v.Node;
        var before = baseline.TryGetValue(id, out var b) ? b : null;
        var after = v.Node.Clone();
        var step = new UndoStep { Kind = "typing", SelAfter = SelJson(v, leaf) };
        step.Changes.Add(new BlockChange { Id = id, Before = before, After = after, IndexBefore = i, IndexAfter = i });
        undo.Push(step, Environment.TickCount);
        baseline[id] = after;
        if (Core.Has("edit.text")) SendFineGrained(v, leaf);
        if (v.Node.Str("type") == "heading" || leaf.NodeType == "heading") Ui.Coalesce(OutlineChanged, OutlineChanged.Notify);
        MarkDirty();
        Page?.OnContentChanged();
    }

    private readonly System.Runtime.CompilerServices.ConditionalWeakTable<ILeaf, string> lastText = new();

    /// <summary>edit.text（§11）：核心能拿到细粒度输入就直接 ApplyText，最能保留意图</summary>
    private void SendFineGrained(TopBlockView v, ILeaf leaf)
    {
        var now = leaf.PlainText;
        var old = lastText.TryGetValue(leaf, out var t) ? t : now;
        lastText.Remove(leaf);
        lastText.Add(leaf, now);
        if (old == now) return;
        var (from, to, text) = TextDiff.Splice(old, now);
        Core.Fire("edit.text", Json.O("ws", Ws, "page", PageId, "block", v.Id, "leaf", v.LeafIndexOf(leaf), "from", from, "to", to, "text", text));
    }

    public void MarkDirty()
    {
        SetSaveState("saving");
        commitTimer?.Cancel();
        commitTimer = DispatcherTimerLite.After(150, () => Ui.Run(Flush));
    }

    private void SetSaveState(string s)
    {
        if (SaveState == s) return;
        SaveState = s;
        SaveStateChanged.Notify();
    }

    public bool Dirty => inflight || commitTimer != null && SaveState == "saving" || ledger.ComputeOps(Blocks).Count > 0;

    /// <summary>立即提交（关闭标签、切换页面、退出前）</summary>
    public async Task Flush()
    {
        commitTimer?.Cancel();
        commitTimer = null;
        if (disposed && !flushingOnDispose) return;
        if (inflight)
        {
            pendingAfterFlight = true;
            return;
        }
        var ops = ledger.ComputeOps(Blocks);
        if (ops.Count == 0)
        {
            SetSaveState("saved");
            return;
        }
        inflight = true;
        try
        {
            var r = await Api.Post(Ws, $"/api/pages/{PageId}/ops", Json.O("ops", BlockLedger.Wire(ops)));
            var merged = ledger.Acknowledge(ops, r.ArrOrEmpty("results"), out var conflict);
            if (conflict) Toast.Info(L.T("page.conflict"));
            foreach (var m in merged) ApplyServerBlock(m);
            SetSaveState("saved");
        }
        catch (CoreError e) when (e.Code is "server_offline" or "network" or "timeout")
        {
            SetSaveState("offline");
            ScheduleRetry(5000);
        }
        catch (Exception e)
        {
            SetSaveState("error");
            if (e is not CoreError { Code: "page_locked" or "forbidden" }) ScheduleRetry(3000);
            Toast.Error(e);
        }
        finally
        {
            inflight = false;
        }
        if (pendingAfterFlight)
        {
            pendingAfterFlight = false;
            await Flush();
        }
    }

    private void ScheduleRetry(int ms)
    {
        retryTimer?.Cancel();
        if (disposed) return;
        retryTimer = DispatcherTimerLite.After(ms, () => Ui.Run(Flush));
    }

    /// <summary>服务器合并后的块（§9.7 的 data）与本地不同：换上，保持光标</summary>
    private void ApplyServerBlock(JObj data)
    {
        var id = BlockLedger.IdOf(data);
        var i = IndexOf(id);
        if (i < 0) return;
        // 提交期间本地又改了：先不动，下一次提交服务器会再合并
        if (ledger.IsDirty(Blocks[i])) return;
        Blocks[i] = data;
        baseline[id] = data.Clone();
        ReplaceView(id, data);
    }

    private void ReplaceView(string id, JObj node)
    {
        var v = ViewOf(id);
        if (v == null) return;
        if (v.LeafViews.Any(l => l.IsComposing))
        {
            // 输入法组字期间推迟替换，组字结束立即应用（§11）
            DispatcherTimerLite.After(120, () => { if (!disposed && IndexOf(id) >= 0) ReplaceView(id, Blocks[IndexOf(id)]); });
            return;
        }
        var focusLeaf = v.LeafViews.FirstOrDefault(l => l.HasFocus);
        var leafIndex = focusLeaf != null ? v.LeafIndexOf(focusLeaf) : -1;
        var sel = focusLeaf?.Selection;
        var text = focusLeaf?.PlainText;
        v.Update(node);
        if (leafIndex >= 0 && !v.LeafViews.Any(l => l.HasFocus) && v.LeafAt(leafIndex) is { } nl && sel is { } s && text != null)
        {
            var nt = nl.PlainText;
            nl.FocusAt(TextDiff.MapOffset(text, nt, s.Head));
        }
    }

    // ================= 远端改动 =================

    private void OnRemoteBlocks(JObj d)
    {
        if (d.Str("page_id", d.Str("pageId")) != PageId) return;
        var structural = false;
        foreach (var op in d.ArrOrEmpty("ops").Objs())
        {
            var id = op.Str("id");
            var i = IndexOf(id);
            if (i >= 0 && ledger.IsDirty(Blocks[i])) continue; // 本地有未提交的改动：保留本地，提交后由服务器合并
            if (op.Str("op") == "del")
            {
                if (i >= 0)
                {
                    Blocks.RemoveAt(i);
                    baseline.Remove(id);
                    structural = true;
                }
                ledger.Known.Remove(id);
                continue;
            }
            if (op["data"] is not JObj data) continue;
            var position = op.Str("position", ledger.Known.TryGetValue(id, out var k) ? k.Position : "");
            ledger.Remember(Json.O("id", id, "position", position, "data", data, "version", op.Num("version", 1), "seq", op.Num("seq")));
            if (i >= 0)
            {
                // 位置变了：挪到新位置
                var target = InsertIndexFor(position, id);
                if (target != i && target != i + 1)
                {
                    Blocks.RemoveAt(i);
                    Blocks.Insert(target > i ? target - 1 : target, data);
                    structural = true;
                }
                else
                {
                    Blocks[i] = data;
                    ReplaceView(id, data);
                }
            }
            else
            {
                Blocks.Insert(InsertIndexFor(position, id), data);
                structural = true;
            }
            baseline[id] = data.Clone();
        }
        if (structural) Panel.Reset(this);
        Ui.Coalesce(OutlineChanged, OutlineChanged.Notify);
        if (d.Obj("sel_fix") is { } fix) ApplySelection(fix);
    }

    private int InsertIndexFor(string position, string id)
    {
        for (var j = 0; j < Blocks.Count; j++)
        {
            var bid = IdAt(j);
            if (bid != id && ledger.Known.TryGetValue(bid, out var k) && string.CompareOrdinal(k.Position, position) > 0) return j;
        }
        return Blocks.Count;
    }

    // ================= 选区 =================

    public JObj SelJson(TopBlockView v, ILeaf? leaf)
    {
        if (leaf == null) return Json.O("kind", "node", "block", v.Id, "leaf", 0);
        var (a, h) = leaf.Selection;
        return Json.O("kind", "text", "block", v.Id, "leaf", v.LeafIndexOf(leaf), "anchor", a, "head", h);
    }

    /// <summary>当前选区（§11 Selection）</summary>
    public JObj? CurrentSel()
    {
        if (selectedIds.Count > 0) return Json.O("kind", "blocks", "ids", Json.A(selectedIds));
        if (FocusBlock != null && FocusLeaf != null) return SelJson(FocusBlock, FocusLeaf);
        return null;
    }

    /// <summary>按 edit.apply 返回的选区放光标或选中块</summary>
    public void ApplySelection(JObj sel)
    {
        switch (sel.Str("kind"))
        {
            case "blocks":
                SelectBlocks(sel.Strs("ids"));
                break;
            case "node":
                SelectBlocks(new List<string> { sel.Str("block") });
                break;
            default:
            {
                ClearBlockSelection();
                var v = EnsureView(sel.Str("block"));
                if (v?.LeafAt(sel.Int("leaf")) is { } leaf)
                {
                    leaf.FocusAt(sel.Int("head"));
                    if (sel.Int("anchor") != sel.Int("head")) leaf.Select(sel.Int("anchor"), sel.Int("head"));
                }
                break;
            }
        }
    }

    public void OnLeafFocused(TopBlockView v, ILeaf leaf)
    {
        if (selectedIds.Count > 0 && !blockDragging) ClearBlockSelection();
        if (!ReferenceEquals(FocusBlock, v)) undo.Seal();
        FocusBlock = v;
        FocusLeaf = leaf;
        if (!lastText.TryGetValue(leaf, out _)) lastText.Add(leaf, leaf.PlainText);
        Page?.OnFocusBlock(v.Id);
    }

    public void OnLeafSelection(TopBlockView v, ILeaf leaf)
    {
        if (!leaf.HasFocus) return;
        FocusBlock = v;
        FocusLeaf = leaf;
        Popups.OnSelectionChanged(this, v, leaf);
        SendPresence();
    }

    public void SelectBlocks(IEnumerable<string> ids)
    {
        foreach (var id in selectedIds) if (ViewOf(id) is { } v) v.Selected = false;
        selectedIds.Clear();
        selectedIds.AddRange(ids.Where(id => IndexOf(id) >= 0));
        foreach (var id in selectedIds) if (ViewOf(id) is { } v) v.Selected = true;
        if (selectedIds.Count > 0)
        {
            Panel.Focus();
            Keyboard.Focus(Panel);
            Popups.CloseAll();
        }
    }

    public void ClearBlockSelection()
    {
        if (selectedIds.Count == 0) return;
        foreach (var id in selectedIds) if (ViewOf(id) is { } v) v.Selected = false;
        selectedIds.Clear();
    }

    public List<string> SelectedIds => selectedIds.ToList();

    // ================= 编辑命令（edit.apply） =================

    /// <summary>对一个块执行编辑命令；leaf 为 null 时用块选择或当前焦点</summary>
    public void Exec(TopBlockView? v, string cmd, JObj args, ILeaf? leaf = null) => Ui.Run(() => ExecAsync(v, cmd, args, leaf));

    public async Task<JObj?> ExecAsync(TopBlockView? v, string cmd, JObj args, ILeaf? leaf = null)
    {
        if (!editable && cmd != "copy") return null;
        List<string> ids;
        JObj sel;
        if (selectedIds.Count > 0 && (v == null || selectedIds.Contains(v.Id)))
        {
            ids = Blocks.Select(BlockLedger.IdOf).Where(selectedIds.Contains).ToList();
            sel = Json.O("kind", "blocks", "ids", Json.A(ids));
        }
        else
        {
            v ??= FocusBlock;
            if (v == null) return null;
            leaf ??= v.LeafViews.FirstOrDefault(l => l.HasFocus) ?? (ReferenceEquals(v, FocusBlock) ? FocusLeaf : null);
            ids = new List<string> { v.Id };
            sel = leaf != null ? SelJson(v, leaf) : Json.O("kind", "node", "block", v.Id, "leaf", 0);
        }
        var first = IndexOf(ids[0]);
        var last = IndexOf(ids[ids.Count - 1]);
        if (first < 0) return null;
        // 提交前把正在输入的内容写回（输入法刚上屏的字也算）
        var req = Json.O("blocks", Json.A(ids.Select(id => Blocks[IndexOf(id)])), "sel", sel, "cmd", cmd, "args", args);
        if (first > 0) req["before"] = Blocks[first - 1];
        if (last >= 0 && last + 1 < Blocks.Count) req["after"] = Blocks[last + 1];
        req["ctx"] = Json.O("ws", Ws, "page", PageId, "space", SpaceId, "lang", L.Lang, "smart_lists", Settings.SmartLists, "auto_pair", Settings.AutoPair);
        JObj r;
        try { r = await Core.Obj("edit.apply", req); }
        catch (CoreError e) when (e.Code == "not_implemented")
        {
            NotifyMissing("edit.apply");
            return null;
        }
        catch (Exception e)
        {
            Toast.Error(e);
            return null;
        }
        if (cmd == "copy") return r;
        ApplyResult(r, first, cmd);
        return r;
    }

    private static readonly HashSet<string> Notified = new();

    public static void NotifyMissing(string method)
    {
        if (Notified.Add(method)) Toast.Info(L.T("win.editor.coreMissing", "method", method));
    }

    /// <summary>
    /// 应用 edit.apply 的结果：结果块里已有 id 的替换、新的插到前一个结果块后面；removed 删除；进撤销栈；排队提交；按 sel 放光标；处理副作用
    /// </summary>
    public void ApplyResult(JObj r, int firstIndex, string cmd)
    {
        var resBlocks = r.ArrOrEmpty("blocks").Objs().ToList();
        var removed = r.Strs("removed");
        if (resBlocks.Count == 0 && removed.Count == 0)
        {
            if (r.Obj("sel") is { } s0) ApplySelection(s0);
            HandleSideEffects(r.ArrOrEmpty("side_effects"));
            return;
        }
        var affected = new HashSet<string>(resBlocks.Select(BlockLedger.IdOf).Concat(removed), StringComparer.Ordinal);
        var beforeIdx = affected.ToDictionary(id => id, IndexOf);
        var structural = removed.Count > 0;
        var insertAt = firstIndex;
        var changed = new List<string>();
        foreach (var rb in resBlocks)
        {
            var id = BlockLedger.IdOf(rb);
            if (id.Length == 0)
            {
                rb["attrs"] = (rb.Obj("attrs") ?? new JObj()).Set("id", NewId());
                id = BlockLedger.IdOf(rb);
            }
            var ei = IndexOf(id);
            if (ei >= 0)
            {
                Blocks[ei] = rb;
                insertAt = ei + 1;
                changed.Add(id);
            }
            else
            {
                Blocks.Insert(Math.Min(insertAt, Blocks.Count), rb);
                insertAt++;
                structural = true;
            }
        }
        foreach (var id in removed)
        {
            var i = IndexOf(id);
            if (i >= 0 && !resBlocks.Any(b => BlockLedger.IdOf(b) == id)) Blocks.RemoveAt(i);
        }
        if (Blocks.Count == 0) Blocks.Add(NewParagraph());
        // 撤销
        var step = new UndoStep { Kind = cmd, SelBefore = CurrentSel(), SelAfter = r.Obj("sel") };
        foreach (var id in affected.Concat(Blocks.Select(BlockLedger.IdOf).Where(x => !baseline.ContainsKey(x))).Distinct())
        {
            var now = IndexOf(id);
            baseline.TryGetValue(id, out var before);
            var after = now >= 0 ? Blocks[now].Clone() : null;
            if (before == null && after == null) continue;
            step.Changes.Add(new BlockChange { Id = id, Before = before, After = after, IndexBefore = beforeIdx.TryGetValue(id, out var bi) ? bi : -1, IndexAfter = now });
            if (after != null) baseline[id] = after;
            else baseline.Remove(id);
        }
        undo.Push(step, Environment.TickCount);
        if (structural) Panel.Reset(this);
        foreach (var id in changed) if (ViewOf(id) is { } v) v.Rebuild(Blocks[IndexOf(id)]);
        Panel.UpdateLayout();
        if (r.Obj("sel") is { } sel) ApplySelection(sel);
        MarkDirty();
        Ui.Coalesce(OutlineChanged, OutlineChanged.Notify);
        HandleSideEffects(r.ArrOrEmpty("side_effects"));
        Page?.OnContentChanged();
    }

    /// <summary>
    /// 副作用（§11）：create_page / create_database（新建后把 id 填进对应块）、open_page、upload（选文件上传后填进块）、comment、add_to_chat
    /// </summary>
    private void HandleSideEffects(JArr effects)
    {
        foreach (var e in effects.Objs())
        {
            var blockId = e.Str("block", e.Str("block_id"));
            switch (e.Str("kind"))
            {
                case "create_page":
                    Ui.Run(async () =>
                    {
                        try
                        {
                            var p = await Workspaces.Store(Ws).CreatePage(SpaceId, PageId, e.Str("title"));
                            SetBlockAttr(blockId, "pageId", p.Id);
                            await Flush();
                            if (e.Bool("open", true)) MainWindow.Instance?.Workbench.OpenPage(Ws, p.Id);
                        }
                        catch (Exception ex) { Toast.Error(ex); }
                    });
                    break;
                case "create_database":
                    Ui.Run(async () =>
                    {
                        try
                        {
                            var r = await Workspaces.Store(Ws).CreateDatabase(SpaceId, PageId, true);
                            SetBlockAttr(blockId, "pageId", r.Obj("page")?.Str("id") ?? "", "viewId", r.ArrOrEmpty("views").Objs().FirstOrDefault()?.Str("id") ?? "");
                        }
                        catch (Exception ex) { Toast.Error(ex); }
                    });
                    break;
                case "open_page":
                    MainWindow.Instance?.Workbench.OpenPage(Ws, e.Str("page_id", e.Str("id")), e.Bool("new_tab"));
                    break;
                case "upload":
                    Ui.Run(async () =>
                    {
                        var f = await AtomViews.PickAndUpload(new BlockContext { Ws = Ws, PageId = PageId }, e.Str("accept") == "image" ? L.T("win.file.images") + "|*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp;*.svg" : "*.*|*.*");
                        if (f != null) SetBlockAttr(blockId, "src", "lemon://file/" + f.Str("id"), "name", f.Str("name"), "alt", f.Str("name"), "size", f.Num("size"), "mime", f.Str("mime"));
                    });
                    break;
                case "comment":
                    Page?.StartComment(e);
                    break;
                case "add_to_chat":
                    MainWindow.Instance?.Agent.AddRef(e.Obj("ref") ?? e);
                    break;
                case "toast":
                    Toast.Info(e.Str("message"));
                    break;
            }
        }
    }

    /// <summary>改块（或块里第一个该类型节点）的属性并提交</summary>
    public void SetBlockAttr(string blockId, params object?[] kv)
    {
        var i = IndexOf(blockId);
        if (i < 0) return;
        var n = Blocks[i].Clone();
        var a = n.Obj("attrs") ?? new JObj();
        for (var k = 0; k + 1 < kv.Length; k += 2) a[(string)kv[k]!] = kv[k + 1];
        n["attrs"] = a;
        if (ViewOf(blockId) is { } v) CommitNode(v, n, "attrs");
        else ReplaceBlock(blockId, n, "attrs");
    }

    /// <summary>原子块、勾选、折叠、代码语言等直接改了块 JSON：换上、进撤销栈、提交</summary>
    public void CommitNode(TopBlockView v, JObj node, string kind)
    {
        ReplaceBlock(v.Id, node, kind);
        if (ViewOf(v.Id) is { } nv) nv.Update(node);
    }

    private void ReplaceBlock(string id, JObj node, string kind)
    {
        var i = IndexOf(id);
        if (i < 0) return;
        var before = baseline.TryGetValue(id, out var b) ? b : null;
        Blocks[i] = node;
        var step = new UndoStep { Kind = kind };
        step.Changes.Add(new BlockChange { Id = id, Before = before, After = node.Clone(), IndexBefore = i, IndexAfter = i });
        undo.Push(step, Environment.TickCount);
        baseline[id] = node.Clone();
        MarkDirty();
        Page?.OnContentChanged();
    }

    // ================= 撤销 =================

    public void Undo() => ApplyUndo(undo.Undo());
    public void Redo() => ApplyUndo(undo.Redo());

    private void ApplyUndo(UndoStep? step)
    {
        if (step == null || !editable) return;
        var before = Blocks.Select(BlockLedger.IdOf).ToList();
        UndoStack.Apply(Blocks, step);
        if (Blocks.Count == 0) Blocks.Add(NewParagraph());
        foreach (var c in step.Changes)
        {
            if (c.After != null) baseline[c.Id] = c.After.Clone();
            else baseline.Remove(c.Id);
        }
        var after = Blocks.Select(BlockLedger.IdOf).ToList();
        if (!before.SequenceEqual(after)) Panel.Reset(this);
        foreach (var c in step.Changes.Where(x => x.After != null)) if (ViewOf(c.Id) is { } v) v.Rebuild(Blocks[IndexOf(c.Id)]);
        Panel.UpdateLayout();
        if (step.SelAfter is { } sel) ApplySelection(sel);
        MarkDirty();
        Ui.Coalesce(OutlineChanged, OutlineChanged.Notify);
    }

    // ================= 块级列表操作（本地） =================

    public void AddBelow(TopBlockView v)
    {
        var i = IndexOf(v.Id);
        if (i < 0) return;
        var p = Json.O("type", "paragraph", "attrs", Json.O("id", NewId()), "content", Json.A(Json.O("type", "text", "text", "/")));
        InsertBlocks(i + 1, new[] { p }, "insert");
        if (EnsureView(BlockLedger.IdOf(p))?.LeafAt(0) is { } leaf)
        {
            leaf.FocusAt(1);
            Popups.OpenSlash(this, ViewOf(BlockLedger.IdOf(p))!, leaf, 0);
        }
    }

    public void InsertBlocks(int index, IEnumerable<JObj> nodes, string kind)
    {
        var before = Blocks.Select(x => x).ToList();
        var list = nodes.ToList();
        Blocks.InsertRange(Math.Max(0, Math.Min(Blocks.Count, index)), list);
        PushListStep(before, kind);
        Panel.Reset(this);
        Panel.UpdateLayout();
        MarkDirty();
    }

    /// <summary>列表结构操作后按前后差异进撤销栈（只比对受影响的块）</summary>
    private void PushListStep(List<JObj> before, string kind)
    {
        var step = UndoStack.Diff(before.Select(b => baseline.TryGetValue(BlockLedger.IdOf(b), out var bl) ? bl : b).ToList(), Blocks, kind);
        step.SelBefore = CurrentSel();
        undo.Push(step, Environment.TickCount);
        foreach (var b in Blocks) if (!baseline.ContainsKey(BlockLedger.IdOf(b)) || step.Changes.Any(c => c.Id == BlockLedger.IdOf(b))) baseline[BlockLedger.IdOf(b)] = b.Clone();
        foreach (var c in step.Changes.Where(c => c.After == null)) baseline.Remove(c.Id);
        Ui.Coalesce(OutlineChanged, OutlineChanged.Notify);
        Page?.OnContentChanged();
    }

    public void DeleteBlocks(IReadOnlyCollection<string> ids)
    {
        if (!editable || ids.Count == 0) return;
        var before = Blocks.ToList();
        var first = ids.Select(IndexOf).Where(i => i >= 0).DefaultIfEmpty(0).Min();
        Blocks.RemoveAll(b => ids.Contains(BlockLedger.IdOf(b)));
        if (Blocks.Count == 0) Blocks.Add(NewParagraph());
        ClearBlockSelection();
        PushListStep(before, "delete");
        Panel.Reset(this);
        Panel.UpdateLayout();
        MarkDirty();
        var focus = Math.Max(0, Math.Min(Blocks.Count - 1, first - 1));
        if (EnsureView(IdAt(focus)) is { } v && v.VisibleLeaves().LastOrDefault() is { } leaf) leaf.FocusAt(leaf.PlainText.Length);
    }

    public void DuplicateBlocks(IReadOnlyCollection<string> ids)
    {
        if (!editable || ids.Count == 0) return;
        var src = Blocks.Where(b => ids.Contains(BlockLedger.IdOf(b))).ToList();
        var last = src.Select(b => IndexOf(BlockLedger.IdOf(b))).Max();
        var copies = src.Select(b => WithNewIds(b.Clone())).ToList();
        InsertBlocks(last + 1, copies, "duplicate");
        SelectBlocks(copies.Select(BlockLedger.IdOf));
    }

    /// <summary>复制出的块（含内部节点）换新 id</summary>
    public static JObj WithNewIds(JObj n)
    {
        if (n.Obj("attrs") is { } a && a.Has("id")) a["id"] = NewId();
        foreach (var c in n.ArrOrEmpty("content").Objs()) WithNewIds(c);
        return n;
    }

    public void MoveBlocks(IReadOnlyCollection<string> ids, int delta)
    {
        if (!editable || ids.Count == 0) return;
        var idx = ids.Select(IndexOf).Where(i => i >= 0).OrderBy(i => i).ToList();
        if (idx.Count == 0) return;
        if (delta < 0 && idx[0] == 0 || delta > 0 && idx[idx.Count - 1] >= Blocks.Count - 1) return;
        var before = Blocks.ToList();
        var moving = idx.Select(i => Blocks[i]).ToList();
        Blocks.RemoveAll(moving.Contains);
        var at = delta < 0 ? idx[0] - 1 : idx[0] + 1;
        Blocks.InsertRange(Math.Max(0, Math.Min(Blocks.Count, at)), moving);
        PushListStep(before, "move");
        Panel.Reset(this);
        MarkDirty();
        if (selectedIds.Count == 0 && FocusLeaf != null && FocusBlock != null)
        {
            var leaf = FocusBlock.LeafIndexOf(FocusLeaf);
            var off = FocusLeaf.Selection.Head;
            var id = FocusBlock.Id;
            Panel.UpdateLayout();
            if (EnsureView(id)?.LeafAt(leaf) is { } l) l.FocusAt(off);
        }
        else
        {
            Panel.UpdateLayout();
            SelectBlocks(moving.Select(BlockLedger.IdOf));
        }
    }

    /// <summary>把块移到 index 之前（拖动排序）</summary>
    public void MoveBlocksTo(IReadOnlyCollection<string> ids, int index)
    {
        var moving = Blocks.Where(b => ids.Contains(BlockLedger.IdOf(b))).ToList();
        if (moving.Count == 0) return;
        var before = Blocks.ToList();
        var anchor = index < Blocks.Count ? Blocks[index] : null;
        Blocks.RemoveAll(moving.Contains);
        var at = anchor != null && Blocks.Contains(anchor) ? Blocks.IndexOf(anchor) : anchor == null ? Blocks.Count : Math.Min(index, Blocks.Count);
        Blocks.InsertRange(at, moving);
        PushListStep(before, "move");
        Panel.Reset(this);
        MarkDirty();
    }

    // ================= 按键 =================

    public void OnLeafKey(TopBlockView v, ILeaf leaf, KeyEventArgs e)
    {
        if (Popups.HandleKey(this, e)) return;
        var key = e.Key == Key.System ? e.SystemKey : e.Key;
        var mods = Keyboard.Modifiers;
        var ctrl = mods.HasFlag(ModifierKeys.Control);
        var shift = mods.HasFlag(ModifierKeys.Shift);
        var alt = mods.HasFlag(ModifierKeys.Alt);
        var (anchor, head) = leaf.Selection;
        var collapsed = anchor == head;
        var len = leaf.PlainText.Length;
        void Do(string cmd, JObj? args = null)
        {
            e.Handled = true;
            Exec(v, cmd, args ?? new JObj(), leaf);
        }
        switch (key)
        {
            case Key.Enter when !ctrl && !alt:
                if (!editable) { e.Handled = true; return; }
                Do(shift ? "soft_break" : "split");
                return;
            case Key.Enter when ctrl:
                Do(leaf.NodeType == "codeBlock" ? "exit_code" : "toggle_check");
                return;
            case Key.Back when collapsed && head == 0 && !ctrl:
                if (editable) Do("backspace");
                return;
            case Key.Delete when collapsed && head == len && !ctrl:
                if (editable) Do("delete");
                return;
            case Key.Tab when Settings.TabIndent && leaf.NodeType != "codeBlock":
                Do(shift ? "outdent" : "indent");
                return;
            case Key.Up when !ctrl && !alt && leaf.CaretOnFirstLine:
                if (shift) { e.Handled = true; SelectBlocks(new[] { v.Id }); return; }
                if (MoveToAdjacentLeaf(v, leaf, -1, leaf.CaretX)) e.Handled = true;
                return;
            case Key.Down when !ctrl && !alt && leaf.CaretOnLastLine:
                if (shift) { e.Handled = true; SelectBlocks(new[] { v.Id }); return; }
                if (MoveToAdjacentLeaf(v, leaf, 1, leaf.CaretX)) e.Handled = true;
                return;
            case Key.Left when !shift && !ctrl && collapsed && head == 0:
                if (MoveToAdjacentLeaf(v, leaf, -1, double.NaN)) e.Handled = true;
                return;
            case Key.Right when !shift && !ctrl && collapsed && head == len:
                if (MoveToAdjacentLeaf(v, leaf, 1, double.NaN)) e.Handled = true;
                return;
            case Key.Up when ctrl && shift:
                e.Handled = true;
                MoveBlocks(new[] { v.Id }, -1);
                return;
            case Key.Down when ctrl && shift:
                e.Handled = true;
                MoveBlocks(new[] { v.Id }, 1);
                return;
            case Key.Escape:
                e.Handled = true;
                SelectBlocks(new[] { v.Id });
                return;
            case Key.A when ctrl && !shift:
                if (anchor == 0 && head == len || Math.Min(anchor, head) == 0 && Math.Max(anchor, head) == len)
                {
                    e.Handled = true;
                    SelectBlocks(Blocks.Select(BlockLedger.IdOf));
                }
                else if (leaf is LeafEditor)
                {
                    e.Handled = true;
                    leaf.Select(0, len);
                }
                return;
            case Key.Z when ctrl && !shift:
                e.Handled = true;
                Undo();
                return;
            case Key.Z when ctrl && shift:
            case Key.Y when ctrl:
                e.Handled = true;
                Redo();
                return;
            case Key.D when ctrl && !shift:
                e.Handled = true;
                DuplicateBlocks(new[] { v.Id });
                return;
            case Key.B when ctrl && !shift: Do("toggle_mark", Json.O("mark", "bold")); return;
            case Key.I when ctrl && !shift: Do("toggle_mark", Json.O("mark", "italic")); return;
            case Key.U when ctrl && !shift: Do("toggle_mark", Json.O("mark", "underline")); return;
            case Key.S when ctrl && shift: Do("toggle_mark", Json.O("mark", "strike")); return;
            case Key.E when ctrl && !shift: Do("toggle_mark", Json.O("mark", "code")); return;
            case Key.E when ctrl && shift: Do("toggle_mark", Json.O("mark", "mathInline")); return;
            case Key.H when ctrl && shift: Do("toggle_mark", Json.O("mark", "highlight", "attrs", Json.O("color", "yellow"))); return;
            case Key.K when ctrl:
                e.Handled = true;
                Popups.ShowLinkEditor(this, v, leaf);
                return;
            case Key.M when ctrl && shift:
                e.Handled = true;
                StartCommentFromSelection(v, leaf);
                return;
            case Key.OemBackslash or Key.Oem5 when ctrl && !shift:
                return;
            case >= Key.D0 and <= Key.D9 when ctrl && alt:
            {
                var t = TurnIntoByDigit(key - Key.D0);
                if (t != null) Do("turn_into", t);
                return;
            }
            case Key.Apps:
            case Key.F10 when shift:
                return;
        }
        // 剩下的 Ctrl 组合不交给 RichTextBox（它会做对齐、字号等我们不要的格式），但复制粘贴剪切、方向键选择照常
        if (ctrl && key is Key.L or Key.R or Key.J or Key.OemOpenBrackets or Key.OemCloseBrackets or Key.D1 or Key.D2 or Key.D5 or Key.OemPlus or Key.OemMinus && !alt)
            e.Handled = true;
    }

    /// <summary>Ctrl+Alt+数字转换为（同 Notion）：0 正文、1–3 标题、4 待办、5 无序、6 有序、7 折叠、8 代码、9 子页面</summary>
    private static JObj? TurnIntoByDigit(int d) => d switch
    {
        0 => Json.O("type", "paragraph"),
        1 or 2 or 3 => Json.O("type", "heading", "attrs", Json.O("level", d)),
        4 => Json.O("type", "taskList"),
        5 => Json.O("type", "bulletList"),
        6 => Json.O("type", "orderedList"),
        7 => Json.O("type", "toggle"),
        8 => Json.O("type", "codeBlock"),
        9 => Json.O("type", "childPage"),
        _ => null,
    };

    /// <summary>光标移到上 / 下一个文本视图（块内的下一个文本块，或相邻块的第一个 / 最后一个），x 为 NaN 时放到开头 / 结尾</summary>
    private bool MoveToAdjacentLeaf(TopBlockView v, ILeaf leaf, int dir, double x)
    {
        var leaves = v.VisibleLeaves();
        var i = leaves.IndexOf(leaf);
        ILeaf? target = null;
        if (i >= 0 && i + dir >= 0 && i + dir < leaves.Count) target = leaves[i + dir];
        else
        {
            var bi = IndexOf(v.Id) + dir;
            while (bi >= 0 && bi < Blocks.Count && target == null)
            {
                var nv = EnsureView(IdAt(bi));
                var nl = nv?.VisibleLeaves();
                if (nl is { Count: > 0 }) target = dir > 0 ? nl[0] : nl[nl.Count - 1];
                else if (nv != null)
                {
                    // 原子块（图片、图……）：选中整块，同 Notion
                    SelectBlocks(new[] { nv.Id });
                    return true;
                }
                bi += dir;
            }
        }
        if (target == null) return false;
        if (double.IsNaN(x)) target.FocusAt(dir > 0 ? 0 : target.PlainText.Length);
        else target.PlaceCaretAtX(x, dir > 0);
        return true;
    }

    public void OnLeafTextInput(TopBlockView v, ILeaf leaf, string text)
    {
        if (!editable || leaf.NodeType == "codeBlock") return;
        var (_, head) = leaf.Selection;
        var plain = leaf.PlainText;
        var before = plain.Substring(0, Math.Min(head, plain.Length));
        switch (text)
        {
            case "/" when before.Length == 1 || before.Length >= 2 && char.IsWhiteSpace(before[before.Length - 2]):
                Popups.OpenSlash(this, v, leaf, head - 1);
                return;
            case "@" when before.Length == 1 || before.Length >= 2 && char.IsWhiteSpace(before[before.Length - 2]):
                Popups.OpenMention(this, v, leaf, head - 1, false);
                return;
            case "[" when before.EndsWith("[[", StringComparison.Ordinal):
                Popups.OpenMention(this, v, leaf, head - 2, true);
                return;
        }
        Popups.OnTextInput(this, v, leaf);
        if (Settings.AutoPair && AutoPair(leaf, text, head)) return;
        if (InputRules.MayTrigger(before, text)) Exec(v, "input_rule", Json.O("text", text), leaf);
    }

    /// <summary>自动配对括号与引号（客户端设置 auto_pair）：在光标后补上配对的右半边</summary>
    private static bool AutoPair(ILeaf leaf, string text, int head)
    {
        var pair = text switch { "(" => ")", "[" => "]", "{" => "}", "\"" => "\"", "`" => "`", "“" => "”", "（" => "）", "【" => "】", "《" => "》", _ => null };
        if (pair == null || leaf is not LeafEditor le) return false;
        var after = le.PlainText.Length > head ? le.PlainText[head] : '\0';
        if (after != '\0' && !char.IsWhiteSpace(after) && !")]}\"'`”）】》".Contains(after)) return false;
        le.CaretPosition.InsertTextInRun(pair);
        le.Select(head, head);
        return true;
    }

    // ================= 块选择下的按键 =================

    private void OnPanelKey(object sender, KeyEventArgs e)
    {
        if (selectedIds.Count == 0) return;
        var key = e.Key == Key.System ? e.SystemKey : e.Key;
        var ctrl = Keyboard.Modifiers.HasFlag(ModifierKeys.Control);
        var shift = Keyboard.Modifiers.HasFlag(ModifierKeys.Shift);
        var alt = Keyboard.Modifiers.HasFlag(ModifierKeys.Alt);
        var ordered = Blocks.Select(BlockLedger.IdOf).Where(selectedIds.Contains).ToList();
        var firstI = IndexOf(ordered[0]);
        var lastI = IndexOf(ordered[ordered.Count - 1]);
        e.Handled = true;
        switch (key)
        {
            case Key.Escape: ClearBlockSelection(); break;
            case Key.Up when ctrl && shift: MoveBlocks(ordered, -1); break;
            case Key.Down when ctrl && shift: MoveBlocks(ordered, 1); break;
            case Key.Up when shift: if (firstI > 0) SelectBlocks(Blocks.Skip(firstI - 1).Take(lastI - firstI + 2).Select(BlockLedger.IdOf)); break;
            case Key.Down when shift: if (lastI < Blocks.Count - 1) SelectBlocks(Blocks.Skip(firstI).Take(lastI - firstI + 2).Select(BlockLedger.IdOf)); break;
            case Key.Up: SelectBlocks(new[] { IdAt(Math.Max(0, firstI - 1)) }); EnsureView(selectedIds[0]); break;
            case Key.Down: SelectBlocks(new[] { IdAt(Math.Min(Blocks.Count - 1, lastI + 1)) }); EnsureView(selectedIds[0]); break;
            case Key.Enter:
                var v = EnsureView(ordered[0]);
                ClearBlockSelection();
                if (v?.VisibleLeaves().FirstOrDefault() is { } leaf) leaf.FocusAt(leaf.PlainText.Length);
                break;
            case Key.Delete:
            case Key.Back: DeleteBlocks(ordered); break;
            case Key.C when ctrl: Ui.Run(() => CopyBlocks(ordered, false)); break;
            case Key.X when ctrl: Ui.Run(() => CopyBlocks(ordered, true)); break;
            case Key.V when ctrl: PasteIntoBlocks(ordered); break;
            case Key.D when ctrl: DuplicateBlocks(ordered); break;
            case Key.A when ctrl: SelectBlocks(Blocks.Select(BlockLedger.IdOf)); break;
            case Key.Z when ctrl && !shift: Undo(); break;
            case Key.Z when ctrl && shift:
            case Key.Y when ctrl: Redo(); break;
            case Key.Tab: Exec(ViewOf(ordered[0]), shift ? "outdent" : "indent", new JObj()); break;
            case >= Key.D0 and <= Key.D9 when ctrl && alt:
                if (TurnIntoByDigit(key - Key.D0) is { } t) Exec(ViewOf(ordered[0]), "turn_into", t);
                break;
            default: e.Handled = false; break;
        }
    }

    // ================= 复制、粘贴 =================

    /// <summary>块选择下复制：Markdown（同时放进纯文本）+ HTML（§14.5）；剪切再删掉</summary>
    public async Task CopyBlocks(List<string> ids, bool cut)
    {
        var blocks = Blocks.Where(b => ids.Contains(BlockLedger.IdOf(b))).ToList();
        string md = "", html = "", text = "";
        try
        {
            var r = await ExecAsync(ViewOf(ids[0]), "copy", Json.O("format", "all"));
            if (r != null)
            {
                md = r.Str("markdown");
                html = r.Str("html");
                text = r.Str("text");
            }
        }
        catch { }
        if (md.Length == 0)
        {
            try { md = (await Core.Obj("md.render", Json.O("blocks", Json.A(blocks)))).Str("markdown"); }
            catch { md = string.Join("\n\n", blocks.Select(Leaves.ReadableText)); }
        }
        if (text.Length == 0) text = md;
        var d = new DataObject();
        d.SetText(md.Length > 0 ? md : text, TextDataFormat.UnicodeText);
        d.SetData("text/markdown", md);
        d.SetData("LemonNote.Blocks", Json.Stringify(Json.A(blocks)));
        if (html.Length > 0) d.SetData(DataFormats.Html, ClipboardHtml.Wrap(html));
        try { Clipboard.SetDataObject(d, true); }
        catch (Exception e) { Log.Error("写剪贴板失败：" + e.Message); }
        if (cut) DeleteBlocks(ids);
    }

    private void PasteIntoBlocks(List<string> ids)
    {
        var v = ViewOf(ids[ids.Count - 1]);
        if (v == null) return;
        var data = Clipboard.GetDataObject();
        if (data != null) Paste(v, null, data);
    }

    /// <summary>
    /// 粘贴（§11）：本应用复制的块原样插入（换新 id）；文件与图片先上传；其余交给 edit.apply paste（纯文本 / 增强 Markdown / HTML 由核心转换）。
    /// 单行纯文本直接在文本视图里插入（与打字相同）。
    /// </summary>
    public void Paste(TopBlockView v, ILeaf? leaf, IDataObject data)
    {
        if (!editable) return;
        if (data.GetDataPresent("LemonNote.Blocks") && data.GetData("LemonNote.Blocks") is string js && Json.TryParse(js, out var parsed) && parsed is JArr arr && arr.Count > 0)
        {
            var nodes = arr.Objs().Select(n => WithNewIds(n.Clone())).ToList();
            var i = IndexOf(v.Id);
            var emptyHere = leaf != null && leaf.PlainText.Length == 0 && v.LeafViews.Count == 1 && v.Node.Str("type") == "paragraph";
            if (emptyHere) Blocks.RemoveAt(i);
            InsertBlocks(emptyHere ? i : i + 1, nodes, "paste");
            return;
        }
        if (data.GetDataPresent(DataFormats.FileDrop) && data.GetData(DataFormats.FileDrop) is string[] files && files.Length > 0)
        {
            Ui.Run(() => PasteFiles(v, leaf, files));
            return;
        }
        if (data.GetDataPresent(DataFormats.Bitmap) && !data.GetDataPresent(DataFormats.UnicodeText))
        {
            Ui.Run(async () =>
            {
                var path = ClipboardImage.SaveTemp(data);
                if (path != null) await PasteFiles(v, leaf, new[] { path }, timestampName: true);
            });
            return;
        }
        var text = data.GetDataPresent(DataFormats.UnicodeText) ? data.GetData(DataFormats.UnicodeText) as string ?? "" : "";
        var html = data.GetDataPresent(DataFormats.Html) ? ClipboardHtml.Fragment(data.GetData(DataFormats.Html) as string ?? "") : "";
        if (leaf != null && html.Length == 0 && !text.Contains('\n') && !InputRules.LooksLikeMarkdown(text) && leaf is LeafEditor le)
        {
            var rs = ((System.Windows.Controls.RichTextBox)le).Selection;
            rs.Text = text;
            le.CaretPosition = rs.End;
            return;
        }
        if (leaf?.NodeType == "codeBlock" && leaf is CodeLeaf)
        {
            return;
        }
        Exec(v, "paste", Json.O("text", text, "html", html), leaf);
    }

    private async Task PasteFiles(TopBlockView v, ILeaf? leaf, string[] paths, bool timestampName = false)
    {
        var list = new JArr();
        foreach (var p in paths)
        {
            if (!System.IO.File.Exists(p)) continue;
            var f = await AtomViews.Upload(Ws, PageId, p);
            if (f == null) continue;
            var mime = f.Str("mime");
            list.Add(Json.O("src", "lemon://file/" + f.Str("id"), "id", f.Str("id"), "name", f.Str("name", IOPath.GetFileName(p)), "size", f.Num("size"), "mime", mime,
                "kind", mime.StartsWith("image/", StringComparison.Ordinal) || FileIcons.For(p) == "image" ? "image" : mime.StartsWith("video/", StringComparison.Ordinal) ? "video" : mime.StartsWith("audio/", StringComparison.Ordinal) ? "audio" : "file"));
        }
        if (list.Count == 0) return;
        var r = await ExecAsync(v, "paste", Json.O("files", list), leaf);
        if (r != null) return;
        // 核心不支持时：在当前块后面插入图片 / 文件块（块 JSON 是固定格式，不涉及编辑语义）
        var nodes = list.Objs().Select(f => f.Str("kind") switch
        {
            "image" => Json.O("type", "image", "attrs", Json.O("id", NewId(), "src", f.Str("src"), "alt", f.Str("name"))),
            "video" or "audio" => Json.O("type", f.Str("kind"), "attrs", Json.O("id", NewId(), "src", f.Str("src"), "title", f.Str("name"))),
            _ => Json.O("type", "fileBlock", "attrs", Json.O("id", NewId(), "src", f.Str("src"), "name", f.Str("name"), "size", f.Num("size"), "mime", f.Str("mime"))),
        }).ToList();
        InsertBlocks(IndexOf(v.Id) + 1, nodes, "paste");
    }

    // ================= 鼠标：跨块选择、点空白处 =================

    private void OnPanelMouseDown(object sender, MouseButtonEventArgs e)
    {
        var v = BlockViewAt(e.OriginalSource as DependencyObject);
        pressBlock = v?.Id;
        blockDragging = false;
        if (v == null && e.GetPosition(Panel).Y > Panel.ContentBottom - Panel.VerticalOffset && editable)
        {
            // 点在最后一块下面：聚焦最后一块；最后一块不是空段落时新建一个
            e.Handled = true;
            var last = Blocks.LastOrDefault();
            if (last != null && last.Str("type") == "paragraph" && Leaves.PlainText(last).Length == 0 && EnsureView(BlockLedger.IdOf(last))?.LeafAt(0) is { } l) l.FocusAt(0);
            else
            {
                var p = NewParagraph();
                InsertBlocks(Blocks.Count, new[] { p }, "insert");
                EnsureView(BlockLedger.IdOf(p))?.LeafAt(0)?.FocusAt(0);
            }
            return;
        }
        if (v == null) ClearBlockSelection();
        else if (selectedIds.Count > 0 && !Keyboard.Modifiers.HasFlag(ModifierKeys.Shift)) ClearBlockSelection();
        if (v != null && Keyboard.Modifiers.HasFlag(ModifierKeys.Shift) && FocusBlock != null && FocusBlock.Id != v.Id)
        {
            e.Handled = true;
            SelectRange(FocusBlock.Id, v.Id);
        }
    }

    private void OnPanelMouseMove(object sender, MouseEventArgs e)
    {
        if (e.LeftButton != MouseButtonState.Pressed || pressBlock == null) return;
        var over = BlockViewAt(Panel.InputHitTest(e.GetPosition(Panel)) as DependencyObject);
        if (over == null || over.Id == pressBlock && !blockDragging) return;
        // 从一个块拖进另一个块：转为块选择（§14.5）
        if (!blockDragging)
        {
            blockDragging = true;
            Keyboard.ClearFocus();
            Panel.CaptureMouse();
        }
        SelectRange(pressBlock, over.Id);
    }

    private void OnPanelMouseUp(object sender, MouseButtonEventArgs e)
    {
        if (blockDragging)
        {
            Panel.ReleaseMouseCapture();
            blockDragging = false;
            Panel.Focus();
        }
        pressBlock = null;
    }

    private void SelectRange(string a, string b)
    {
        var i = IndexOf(a);
        var j = IndexOf(b);
        if (i < 0 || j < 0) return;
        SelectBlocks(Blocks.Skip(Math.Min(i, j)).Take(Math.Abs(j - i) + 1).Select(BlockLedger.IdOf));
    }

    private TopBlockView? BlockViewAt(DependencyObject? d)
    {
        for (; d != null; d = d is Visual or System.Windows.Media.Media3D.Visual3D ? VisualTreeHelper.GetParent(d) : LogicalTreeHelper.GetParent(d))
        {
            if (d is TopBlockView v) return v;
            if (ReferenceEquals(d, Panel)) return null;
        }
        return null;
    }

    // ================= 拖放：块排序、系统文件、页面树的页面 =================

    private readonly Border dropLine = new() { Height = 3, CornerRadius = new CornerRadius(1.5), Visibility = Visibility.Collapsed, IsHitTestVisible = false };
    private List<string>? dragIds;

    public void StartBlockDrag(TopBlockView v)
    {
        dragIds = selectedIds.Contains(v.Id) ? Blocks.Select(BlockLedger.IdOf).Where(selectedIds.Contains).ToList() : new List<string> { v.Id };
        var data = new DataObject();
        data.SetData("LemonNote.BlockDrag", string.Join(",", dragIds));
        data.SetData(AgentRefs.Format, Json.Stringify(Json.O("kind", "selection", "id", dragIds[0], "page_id", PageId, "block_ids", Json.A(dragIds), "text", string.Join("\n", Blocks.Where(b => dragIds.Contains(BlockLedger.IdOf(b))).Select(Leaves.ReadableText)), "title", Page?.Title ?? "")));
        try { DragDrop.DoDragDrop(v, data, DragDropEffects.Move | DragDropEffects.Copy); }
        finally
        {
            dragIds = null;
            HideDropLine();
        }
    }

    private int DropIndex(DragEventArgs e)
    {
        var y = e.GetPosition(Panel).Y + Panel.VerticalOffset;
        var i = Panel.IndexAtY(y);
        if (i < 0) return 0;
        var top = Panel.TopOf(i);
        var h = Panel.TopOf(i + 1) - top;
        return y > top + h / 2 ? i + 1 : i;
    }

    private void OnDragOver(object sender, DragEventArgs e)
    {
        var ours = e.Data.GetDataPresent("LemonNote.BlockDrag");
        var files = e.Data.GetDataPresent(DataFormats.FileDrop);
        var page = e.Data.GetDataPresent(TabDrag.PageFormat);
        if (!editable || !(ours || files || page))
        {
            e.Effects = DragDropEffects.None;
            e.Handled = true;
            return;
        }
        var idx = DropIndex(e);
        ShowDropLine(idx);
        e.Effects = ours ? DragDropEffects.Move : DragDropEffects.Copy;
        e.Handled = true;
    }

    private void OnDrop(object sender, DragEventArgs e)
    {
        HideDropLine();
        if (!editable) return;
        var idx = DropIndex(e);
        e.Handled = true;
        if (e.Data.GetData("LemonNote.BlockDrag") is string s)
        {
            MoveBlocksTo(s.Split(',').ToList(), idx);
            return;
        }
        if (e.Data.GetData(DataFormats.FileDrop) is string[] files)
        {
            var target = Blocks.Count == 0 ? null : EnsureView(IdAt(Math.Max(0, Math.Min(Blocks.Count - 1, idx - 1))));
            if (target != null) Ui.Run(() => PasteFiles(target, null, files));
            return;
        }
        if (e.Data.GetData(TabDrag.PageFormat) is string pageId)
            InsertBlocks(idx, new[] { Json.O("type", "linkToPage", "attrs", Json.O("id", NewId(), "pageId", pageId)) }, "insert");
    }

    private void ShowDropLine(int index)
    {
        if (dropLine.Parent == null)
        {
            dropLine.SetResourceReference(Border.BackgroundProperty, TK.Accent);
            overlay.Children.Add(dropLine);
        }
        var y = (index >= Blocks.Count ? Panel.ContentBottom : Panel.TopOf(index)) - Panel.VerticalOffset - 1;
        Canvas.SetLeft(dropLine, Panel.ContentLeft);
        Canvas.SetTop(dropLine, y);
        dropLine.Width = Panel.ContentWidth;
        dropLine.Visibility = Visibility.Visible;
    }

    private void HideDropLine() => dropLine.Visibility = Visibility.Collapsed;

    // ================= 菜单、链接 =================

    public void ShowBlockMenu(TopBlockView v, FrameworkElement anchor)
    {
        if (!selectedIds.Contains(v.Id)) SelectBlocks(new[] { v.Id });
        Popups.ShowBlockMenu(this, v, anchor);
    }

    public void ShowLeafMenu(TopBlockView v, ILeaf leaf, ContextMenuEventArgs e)
    {
        e.Handled = true;
        Popups.ShowLeafContextMenu(this, v, leaf);
    }

    public void PickCodeLanguage(FrameworkElement anchor, string current, Action<string> picked) => Popups.PickLanguage(anchor, current, picked);

    public void OpenLink(string href, bool newTab)
    {
        if (href.StartsWith("lemon://page/", StringComparison.Ordinal))
        {
            var rest = href.Substring("lemon://page/".Length);
            var hash = rest.IndexOf('#');
            MainWindow.Instance?.Workbench.OpenPage(Ws, hash >= 0 ? rest.Substring(0, hash) : rest, newTab, hash >= 0 ? rest.Substring(hash + 1) : "");
            return;
        }
        if (href.StartsWith("lemon://unresolved/", StringComparison.Ordinal))
        {
            // 未解析链接（§6.3）：点击新建该页面
            var title = Uri.UnescapeDataString(href.Substring("lemon://unresolved/".Length));
            Ui.Run(async () =>
            {
                if (!Dialogs.Confirm(L.T("win.editor.unresolvedTitle"), L.T("win.editor.unresolvedCreate", "title", title), L.T("common.create"))) return;
                var p = await Workspaces.Store(Ws).CreatePage(SpaceId, "", title);
                MainWindow.Instance?.Workbench.OpenPage(Ws, p.Id, newTab);
            });
            return;
        }
        if (href.StartsWith("lemon://file/", StringComparison.Ordinal))
        {
            MainWindow.Instance?.Workbench.OpenFile("file:" + href.Substring("lemon://file/".Length), L.T("editor.file"));
            return;
        }
        if (href.StartsWith("#", StringComparison.Ordinal))
        {
            Page?.RevealBlock(href.Substring(1));
            return;
        }
        Shell.OpenUrl(href);
    }

    public void OnInlineNode(TopBlockView v, JObj node, FrameworkElement anchor)
    {
        var a = node.Obj("attrs") ?? new JObj();
        switch (node.Str("type"))
        {
            case "mention" when a.Str("kind", "page") == "page":
                OpenLink(a.Str("id").StartsWith("lemon://", StringComparison.Ordinal) ? a.Str("id") : "lemon://page/" + a.Str("id"), Keyboard.Modifiers.HasFlag(ModifierKeys.Control));
                break;
            case "mathInline" when editable:
                Popups.EditInlineMath(this, v, node, anchor);
                break;
        }
    }

    // ================= 评论 =================

    public void StartCommentFromSelection(TopBlockView v, ILeaf leaf)
    {
        var (a, h) = leaf.Selection;
        if (a == h) return;
        var text = leaf.PlainText;
        var from = Math.Min(a, h);
        var to = Math.Min(text.Length, Math.Max(a, h));
        Page?.StartComment(Json.O("block", v.Id, "leaf", v.LeafIndexOf(leaf), "from", from, "to", to, "quote", text.Substring(from, to - from)));
    }

    /// <summary>新建的批注线程：给选中文字打上评论标记（经 edit.apply set_mark）</summary>
    public void ApplyComment(JObj draft, string threadId)
    {
        var v = EnsureView(draft.Str("block"));
        if (v?.LeafAt(draft.Int("leaf")) is not { } leaf) return;
        leaf.Select(draft.Int("from"), draft.Int("to"));
        Exec(v, "toggle_mark", Json.O("mark", "comment", "attrs", Json.O("threadId", threadId), "force", true), leaf);
    }

    // ================= 大纲、查找 =================

    /// <summary>标题树（右侧面板大纲、目录块）：(块 id, 级别, 文字)</summary>
    public List<(string Id, int Level, string Text)> Outline()
    {
        var list = new List<(string, int, string)>();
        foreach (var b in Blocks)
        {
            var type = b.Str("type");
            if (type == "heading") list.Add((BlockLedger.IdOf(b), b.Obj("attrs")?.Int("level", 1) ?? 1, Leaves.ReadableText(b)));
            else if (type == "toggle" && b.Obj("attrs")?.Int("level") is > 0 and var lvl) list.Add((BlockLedger.IdOf(b), lvl, Leaves.ReadableText(b).Split('\n')[0]));
        }
        return list;
    }

    public void Reveal(string blockId)
    {
        var i = IndexOf(blockId);
        if (i < 0) return;
        Panel.ScrollToIndex(i);
        Panel.UpdateLayout();
        if (ViewOf(blockId) is { } v)
        {
            // 闪一下
            v.Selected = true;
            Ui.After(900, () => { if (!selectedIds.Contains(blockId)) v.Selected = false; });
        }
    }

    /// <summary>查找：全部文本块里的匹配 (块 id, leaf, 起, 止)</summary>
    public List<(string Block, int Leaf, int From, int To)> FindAll(string q, bool matchCase)
    {
        var list = new List<(string, int, int, int)>();
        if (q.Length == 0) return list;
        var cmp = matchCase ? StringComparison.Ordinal : StringComparison.OrdinalIgnoreCase;
        foreach (var b in Blocks)
        {
            var leaves = Leaves.Enumerate(b);
            for (var li = 0; li < leaves.Count; li++)
            {
                var text = leaves[li].Node.Str("type") == "codeBlock" ? string.Concat(leaves[li].Node.ArrOrEmpty("content").Objs().Select(x => x.Str("text"))) : Leaves.PlainText(leaves[li].Node);
                for (var at = text.IndexOf(q, cmp); at >= 0; at = text.IndexOf(q, at + Math.Max(1, q.Length), cmp)) list.Add((BlockLedger.IdOf(b), li, at, at + q.Length));
            }
        }
        return list;
    }

    public void HighlightMatches(List<(string Block, int Leaf, int From, int To)> matches, int current)
    {
        foreach (var v in Panel.Realized.OfType<TopBlockView>())
            for (var li = 0; li < v.LeafViews.Count; li++)
            {
                var leaf = v.LeafViews[li];
                var idx = v.LeafIndexOf(leaf);
                var mine = matches.Select((m, i) => (m, i)).Where(x => x.m.Block == v.Id && x.m.Leaf == idx).Select(x => (x.m.From, x.m.To, x.i == current)).ToList();
                leaf.Highlight(mine.Count > 0 ? mine : null);
            }
    }

    public void GoToMatch((string Block, int Leaf, int From, int To) m)
    {
        var v = EnsureView(m.Block);
        if (v?.LeafAt(m.Leaf) is { } leaf) leaf.Select(m.From, m.To);
    }

    /// <summary>替换：按 JSON 改文字（只替换落在同一段文字里的匹配，格式保留），改完提交</summary>
    public int Replace(List<(string Block, int Leaf, int From, int To)> matches, string with)
    {
        if (!editable) return 0;
        var n = 0;
        foreach (var g in matches.GroupBy(m => m.Block))
        {
            var i = IndexOf(g.Key);
            if (i < 0) continue;
            var node = Blocks[i].Clone();
            var leaves = Leaves.Enumerate(node);
            foreach (var m in g.OrderByDescending(x => x.Leaf).ThenByDescending(x => x.From))
            {
                if (m.Leaf >= leaves.Count) continue;
                var leaf = leaves[m.Leaf].Node;
                var spans = InlineModel.FromContent(leaf.Arr("content"));
                var pos = 0;
                foreach (var s in spans)
                {
                    if (s.IsText && m.From >= pos && m.To <= pos + s.Text.Length)
                    {
                        s.Text = s.Text.Substring(0, m.From - pos) + with + s.Text.Substring(m.To - pos);
                        n++;
                        break;
                    }
                    pos += s.Length;
                }
                var content = InlineModel.ToContent(spans);
                if (content.Count == 0) leaf.Remove("content");
                else leaf["content"] = content;
            }
            if (ViewOf(g.Key) is { } v) CommitNode(v, node, "replace");
            else ReplaceBlock(g.Key, node, "replace");
        }
        return n;
    }

    // ================= 协作者光标（§9.5） =================

    private readonly Dictionary<string, (JObj State, DateTime At)> peers = new(StringComparer.Ordinal);
    public readonly Observable PeersChanged = new();
    private DateTime lastPresence;

    public IEnumerable<JObj> Peers => peers.Where(p => (DateTime.UtcNow - p.Value.At).TotalSeconds < 30).Select(p => p.Value.State);

    private void OnPresence(JObj d)
    {
        if (d.Str("page") != PageId) return;
        var user = d.Str("user", d.Str("user_id", d.Str("conn")));
        if (user.Length == 0 || user == Workspaces.Store(Ws).UserId) return;
        var state = d.Obj("state") ?? new JObj();
        state["user"] = user;
        if (d.Bool("leave") || state.Count <= 1) peers.Remove(user);
        else peers[user] = (state, DateTime.UtcNow);
        PeersChanged.Notify();
        DrawPeers();
    }

    /// <summary>
    /// 发送自己的光标（限频 300 ms）：anchor / head 是「块 id + 块物化文本里的偏移」，块物化文本按文本块顺序拼接、块之间算 1 个分隔（§14.9）
    /// </summary>
    private void SendPresence()
    {
        if (FocusBlock == null || FocusLeaf == null || (DateTime.UtcNow - lastPresence).TotalMilliseconds < 300) return;
        lastPresence = DateTime.UtcNow;
        var baseOff = LeafBase(FocusBlock.Node, FocusBlock.LeafIndexOf(FocusLeaf));
        var (a, h) = FocusLeaf.Selection;
        var me = Workspaces.Store(Ws).Me;
        Workspaces.Store(Ws).Send("presence", Json.O("page", PageId, "state", Json.O("block", FocusBlock.Id, "anchor", baseOff + a, "head", baseOff + h, "name", me?.Str("display_name") ?? "", "color", me?.Str("color") ?? "")));
    }

    private static int LeafBase(JObj block, int leaf)
    {
        var leaves = Leaves.Enumerate(block);
        var off = 0;
        for (var i = 0; i < leaf && i < leaves.Count; i++) off += Leaves.PlainText(leaves[i].Node).Length + 1;
        return off;
    }

    private (int Leaf, int Offset) FromBlockOffset(JObj block, int off)
    {
        var leaves = Leaves.Enumerate(block);
        for (var i = 0; i < leaves.Count; i++)
        {
            var len = Leaves.PlainText(leaves[i].Node).Length;
            if (off <= len) return (i, off);
            off -= len + 1;
        }
        return (Math.Max(0, leaves.Count - 1), leaves.Count > 0 ? Leaves.PlainText(leaves[leaves.Count - 1].Node).Length : 0);
    }

    private void OnScrolled()
    {
        Ui.Coalesce(peers, DrawPeers, System.Windows.Threading.DispatcherPriority.Render);
        Popups.Reposition();
    }

    private readonly List<UIElement> peerMarks = new();

    public void DrawPeers()
    {
        foreach (var m in peerMarks) overlay.Children.Remove(m);
        peerMarks.Clear();
        foreach (var s in Peers)
        {
            var v = ViewOf(s.Str("block"));
            if (v == null) continue;
            var (li, off) = FromBlockOffset(v.Node, s.Int("head"));
            var leaf = v.LeafAt(li);
            if (leaf == null) continue;
            Rect r;
            Point p;
            try
            {
                r = leaf.RectAt(off);
                p = leaf.View.TranslatePoint(new Point(r.X, r.Y), overlay);
            }
            catch { continue; }
            var color = Colors2.Parse(s.Str("color"), Theme.Accent);
            var caret = new System.Windows.Shapes.Rectangle { Width = 2, Height = Math.Max(14, r.Height), Fill = Theme.BrushOf(color) };
            Canvas.SetLeft(caret, p.X);
            Canvas.SetTop(caret, p.Y);
            var label = new Border { Background = Theme.BrushOf(color), CornerRadius = new CornerRadius(3, 3, 3, 0), Padding = new Thickness(4, 0, 4, 1), Child = new TextBlock { Text = s.Str("name"), FontSize = 11, Foreground = Brushes.White } };
            Canvas.SetLeft(label, p.X);
            Canvas.SetTop(label, p.Y - 16);
            overlay.Children.Add(caret);
            overlay.Children.Add(label);
            peerMarks.Add(caret);
            peerMarks.Add(label);
            // 选区：画淡色底（只画同一个文本块里的）
            var (ali, aoff) = FromBlockOffset(v.Node, s.Int("anchor"));
            if (ali == li && aoff != off)
            {
                try
                {
                    var ra = leaf.RectAt(aoff);
                    var pa = leaf.View.TranslatePoint(new Point(ra.X, ra.Y), overlay);
                    if (Math.Abs(pa.Y - p.Y) < 2)
                    {
                        var sel = new System.Windows.Shapes.Rectangle { Width = Math.Abs(pa.X - p.X), Height = Math.Max(14, r.Height), Fill = Theme.BrushOf(Colors2.WithAlpha(color, 0.22)) };
                        Canvas.SetLeft(sel, Math.Min(pa.X, p.X));
                        Canvas.SetTop(sel, p.Y);
                        overlay.Children.Add(sel);
                        peerMarks.Add(sel);
                    }
                }
                catch { }
            }
        }
    }

    /// <summary>点协作者头像：跳到对方光标</summary>
    public void JumpToPeer(string user)
    {
        if (!peers.TryGetValue(user, out var p)) return;
        Reveal(p.State.Str("block"));
        DrawPeers();
    }

    // ================= 释放 =================

    private bool flushingOnDispose;

    public void Dispose()
    {
        if (disposed) return;
        // 没提交的改动先发出去（不等结果；核心退出前会刷外箱）
        flushingOnDispose = true;
        if (ledger.ComputeOps(Blocks).Count > 0) _ = Flush();
        disposed = true;
        commitTimer?.Cancel();
        retryTimer?.Cancel();
        Popups.CloseAll();
        foreach (var s in subs) s.Dispose();
        subs.Clear();
        Settings.Changed.Unwatch(this);
        Theme.Changed.Unwatch(this);
        Panel.PreviewMouseLeftButtonDown -= OnPanelMouseDown;
        Panel.PreviewMouseMove -= OnPanelMouseMove;
        Panel.PreviewMouseLeftButtonUp -= OnPanelMouseUp;
        Panel.KeyDown -= OnPanelKey;
        Panel.Scrolled -= OnScrolled;
        Panel.ReleaseAll();
        Panel.Header = null;
        ImageLoader.ReleaseOwner(BitmapOwner);
        peers.Clear();
        counted.Dispose();
    }

    public double ScrollOffset
    {
        get => Panel.VerticalOffset;
        set => Panel.SetVerticalOffset(value);
    }
}

/// <summary>
/// Markdown 快捷输入的触发过滤（只决定要不要问核心，规则本身在 editcore）：行首的 #、-、*、+、1.、[]、&gt;、"、```、---、$$ 后接空格，
/// 或者输入了行内标记的收尾符（** __ ~~ ` $ ）]）而前面有对应的开头。
/// </summary>
internal static class InputRules
{
    private static readonly System.Text.RegularExpressions.Regex Line = new(@"^(#{1,3}|[-*+]|\d+[.)]|\[\s?[xX]?\]|>|>>|""|```\w*|---|\$\$)\s?$", System.Text.RegularExpressions.RegexOptions.Compiled);

    public static bool MayTrigger(string before, string typed)
    {
        if (typed == " ") return Line.IsMatch(before.TrimEnd(' ') + " ") || Line.IsMatch(before);
        if (typed is "-" && before == "---") return true;
        if (typed is "`" && before == "```") return true;
        if (typed is "*" or "_" or "~" or "`" or "$" or ")" or "]" or "=")
        {
            var body = before.Length > 0 ? before.Substring(0, before.Length - 1) : "";
            return typed switch
            {
                "*" => body.Contains('*'),
                "_" => body.Contains('_'),
                "~" => body.IndexOf("~", StringComparison.Ordinal) >= 0,
                "`" => body.Contains('`'),
                "$" => body.Contains('$'),
                ")" => body.IndexOf("](", StringComparison.Ordinal) >= 0,
                "]" => body.IndexOf("[", StringComparison.Ordinal) >= 0,
                "=" => body.IndexOf("==", StringComparison.Ordinal) >= 0,
                _ => false,
            };
        }
        return false;
    }

    /// <summary>粘贴的单行文字像不像 Markdown（像就交给核心转换）</summary>
    public static bool LooksLikeMarkdown(string s) =>
        s.StartsWith("#", StringComparison.Ordinal) || s.StartsWith("- ", StringComparison.Ordinal) || s.StartsWith("> ", StringComparison.Ordinal) || s.Contains("**") || s.Contains("](") || s.Contains("[[") || s.Contains("`") || s.Contains("$");
}

/// <summary>剪贴板 HTML（CF_HTML 需要带偏移的头部）</summary>
internal static class ClipboardHtml
{
    public static string Wrap(string fragment)
    {
        const string header = "Version:0.9\r\nStartHTML:{0:D10}\r\nEndHTML:{1:D10}\r\nStartFragment:{2:D10}\r\nEndFragment:{3:D10}\r\n";
        const string pre = "<html><body><!--StartFragment-->";
        const string post = "<!--EndFragment--></body></html>";
        var enc = System.Text.Encoding.UTF8;
        var headLen = string.Format(header, 0, 0, 0, 0).Length;
        var startHtml = headLen;
        var startFrag = startHtml + enc.GetByteCount(pre);
        var endFrag = startFrag + enc.GetByteCount(fragment);
        var endHtml = endFrag + enc.GetByteCount(post);
        return string.Format(header, startHtml, endHtml, startFrag, endFrag) + pre + fragment + post;
    }

    /// <summary>CF_HTML → 片段（StartFragment 与 EndFragment 之间）</summary>
    public static string Fragment(string cf)
    {
        var s = cf.IndexOf("<!--StartFragment-->", StringComparison.OrdinalIgnoreCase);
        var e = cf.IndexOf("<!--EndFragment-->", StringComparison.OrdinalIgnoreCase);
        if (s >= 0 && e > s) return cf.Substring(s + "<!--StartFragment-->".Length, e - s - "<!--StartFragment-->".Length);
        var b = cf.IndexOf("<html", StringComparison.OrdinalIgnoreCase);
        return b >= 0 ? cf.Substring(b) : cf;
    }
}

/// <summary>剪贴板里的截图存成临时 PNG（再走附件上传；文件名按 attachment_name=timestamp 的习惯，§6.5）</summary>
internal static class ClipboardImage
{
    public static string? SaveTemp(IDataObject data)
    {
        try
        {
            if (data.GetData(DataFormats.Bitmap) is not System.Windows.Media.Imaging.BitmapSource bmp) return null;
            var dir = IOPath.Combine(IOPath.GetTempPath(), "LemonNote");
            System.IO.Directory.CreateDirectory(dir);
            var path = IOPath.Combine(dir, "Pasted image " + DateTime.Now.ToString("yyyyMMddHHmmss") + ".png");
            var enc = new System.Windows.Media.Imaging.PngBitmapEncoder();
            enc.Frames.Add(System.Windows.Media.Imaging.BitmapFrame.Create(bmp));
            using (var fs = System.IO.File.Create(path)) enc.Save(fs);
            return path;
        }
        catch (Exception e)
        {
            Log.Error("保存剪贴板图片失败：" + e.Message);
            return null;
        }
    }
}
