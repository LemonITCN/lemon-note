using System.Text;
using LemonNote;
using Xunit;

namespace LemonNote.Tests;

public class FracIdxTests
{
    // 与服务端 internal/fracidx、网页版 lib/fracidx.test.ts 同一组测试向量
    [Theory]
    [InlineData(null, null, "a0")]
    [InlineData(null, "a0", "Zz")]
    [InlineData(null, "Zz", "Zy")]
    [InlineData("a0", null, "a1")]
    [InlineData("a1", null, "a2")]
    [InlineData("a0", "a1", "a0V")]
    [InlineData("a1", "a2", "a1V")]
    [InlineData("a0V", "a1", "a0l")]
    [InlineData("Zz", "a0", "ZzV")]
    [InlineData("Zz", "a1", "a0")]
    [InlineData(null, "Y00", "Xzzz")]
    [InlineData("bzz", null, "c000")]
    [InlineData("a0", "a0V", "a0G")]
    [InlineData("a0", "a0G", "a08")]
    [InlineData("b125", "b129", "b127")]
    [InlineData("a0", "a1V", "a1")]
    [InlineData("Zz", "a01", "a0")]
    [InlineData(null, "a0V", "a0")]
    [InlineData(null, "b999", "b99")]
    public void BetweenMatchesServer(string? a, string? b, string want) => Assert.Equal(want, FracIdx.Between(a, b));

    [Fact]
    public void Lis() => Assert.Equal(new[] { 0, 2, 3 }, FracIdx.Lis(new[] { "a", "c", "b", "d" }));

    [Fact]
    public void BetweenIsStrictlyOrderedOverManyInsertions()
    {
        var keys = new List<string> { FracIdx.Between(null, null) };
        var rnd = new Random(7);
        for (var i = 0; i < 2000; i++)
        {
            var at = rnd.Next(keys.Count + 1);
            var a = at > 0 ? keys[at - 1] : null;
            var b = at < keys.Count ? keys[at] : null;
            var k = FracIdx.Between(a, b);
            if (a != null) Assert.True(string.CompareOrdinal(a, k) < 0);
            if (b != null) Assert.True(string.CompareOrdinal(k, b) < 0);
            Assert.True(FracIdx.Validate(k));
            keys.Insert(at, k);
        }
    }

    [Fact]
    public void RejectsWrongOrder() => Assert.Throws<ArgumentException>(() => FracIdx.Between("a1", "a0"));
}

public class JsonTests
{
    [Fact]
    public void RoundTripAndCanonical()
    {
        var o = Json.Parse("{\"b\":1,\"a\":[true,null,\"x\\n\"],\"c\":{\"z\":2,\"y\":1.5}}") as JObj;
        Assert.NotNull(o);
        Assert.Equal("{\"b\":1,\"a\":[true,null,\"x\\n\"],\"c\":{\"z\":2,\"y\":1.5}}", Json.Stringify(o));
        Assert.Equal("{\"a\":[true,null,\"x\\n\"],\"b\":1,\"c\":{\"y\":1.5,\"z\":2}}", Json.Canonical(o));
    }

    [Fact]
    public void TypedReadsNeverThrow()
    {
        var o = Json.O("n", "12", "s", 3, "b", "true");
        Assert.Equal(12, o.Int("n"));
        Assert.Equal("3", o.Str("s"));
        Assert.True(o.Bool("b"));
        Assert.Equal("x", o.Str("missing", "x"));
        Assert.Empty(o.ArrOrEmpty("missing"));
    }
}

public class LineFramerTests
{
    [Fact]
    public void SplitsLinesAcrossChunksAndMultibyteBoundaries()
    {
        var all = Encoding.UTF8.GetBytes("{\"a\":\"中文\"}\r\n\n{\"b\":2}\n{\"c\":");
        var lines = new List<string>();
        var f = new LineFramer();
        // 一个字节一个字节喂，汉字的 UTF-8 字节被切开也要正确解码
        for (var i = 0; i < all.Length; i++) f.Feed(new[] { all[i] }, 1, lines.Add);
        Assert.Equal(new[] { "{\"a\":\"中文\"}", "{\"b\":2}" }, lines);
        f.Finish(lines.Add);
        Assert.Equal("{\"c\":", lines[2]);
    }

    [Fact]
    public void DropsOverlongLines()
    {
        var f = new LineFramer { MaxLine = 8 };
        var lines = new List<string>();
        var b = Encoding.UTF8.GetBytes("0123456789abc\nok\n");
        f.Feed(b, b.Length, lines.Add);
        Assert.Equal(new[] { "ok" }, lines);
        Assert.Equal(1, f.Dropped);
    }
}

public class BlockLedgerTests
{
    private static JObj P(string id, string text) => Json.O("type", "paragraph", "attrs", Json.O("id", id), "content", Json.A(Json.O("type", "text", "text", text)));

    private static JObj Server(string id, string pos, string text, long version = 1, long seq = 0) =>
        Json.O("id", id, "type", "paragraph", "position", pos, "data", P(id, text), "version", version, "seq", seq);

    [Fact]
    public void NoOpsWhenUnchanged()
    {
        var l = new BlockLedger();
        l.Reset(new[] { Server("a", "a0", "x"), Server("b", "a1", "y") });
        Assert.Empty(l.ComputeOps(new[] { P("a", "x"), P("b", "y") }));
    }

    [Fact]
    public void PutChangedBlockKeepsPositionAndSendsBaseSeq()
    {
        var l = new BlockLedger();
        l.Reset(new[] { Server("a", "a0", "x", 3, 17), Server("b", "a1", "y") });
        var ops = l.ComputeOps(new[] { P("a", "xx"), P("b", "y") });
        var op = Assert.Single(ops);
        Assert.Equal("put", op.Str("op"));
        Assert.Equal("a0", op.Str("position"));
        Assert.Equal(3, op.Int("base_version"));
        Assert.Equal(17, op.Int("base_seq"));
        // 合并基准：上次确认的内容（§9.7 base_data）
        Assert.Equal("x", Leaves.PlainText(op.Obj("base_data")!));
        Assert.False(BlockLedger.Wire(ops).Objs().First().Has("$json"));
    }

    [Fact]
    public void NewBlockGetsPositionBetweenNeighboursAndDeletedBlockIsDel()
    {
        var l = new BlockLedger();
        l.Reset(new[] { Server("a", "a0", "x"), Server("b", "a1", "y"), Server("c", "a2", "z") });
        var ops = l.ComputeOps(new[] { P("a", "x"), P("n", "new"), P("c", "z") });
        var put = ops.Single(o => o.Str("op") == "put");
        Assert.Equal("n", put.Str("id"));
        Assert.True(string.CompareOrdinal("a0", put.Str("position")) < 0 && string.CompareOrdinal(put.Str("position"), "a2") < 0);
        Assert.Equal("b", ops.Single(o => o.Str("op") == "del").Str("id"));
    }

    [Fact]
    public void MovedBlockGetsNewPosition()
    {
        var l = new BlockLedger();
        l.Reset(new[] { Server("a", "a0", "x"), Server("b", "a1", "y"), Server("c", "a2", "z") });
        var ops = l.ComputeOps(new[] { P("c", "z"), P("a", "x"), P("b", "y") });
        var op = Assert.Single(ops);
        Assert.Equal("c", op.Str("id"));
        Assert.True(string.CompareOrdinal(op.Str("position"), "a0") < 0);
    }

    [Fact]
    public void AcknowledgeReturnsServerMergedData()
    {
        var l = new BlockLedger();
        l.Reset(new[] { Server("a", "a0", "x", 1, 5) });
        var ops = l.ComputeOps(new[] { P("a", "xy") });
        var merged = l.Acknowledge(ops, Json.A(Json.O("id", "a", "version", 2, "seq", 9, "data", P("a", "xyz"))), out var conflict);
        Assert.False(conflict);
        Assert.Single(merged);
        Assert.False(l.IsDirty(P("a", "xyz")));
        Assert.Equal("xyz", Leaves.PlainText(l.Known["a"].Data!));
        Assert.Equal(9, l.Known["a"].Seq);
    }
}

public class UndoStackTests
{
    private static JObj P(string id, string text) => Json.O("type", "paragraph", "attrs", Json.O("id", id), "content", Json.A(Json.O("type", "text", "text", text)));

    [Fact]
    public void TypingWithin500msMergesIntoOneStep()
    {
        var s = new UndoStack();
        var v0 = new List<JObj> { P("a", "") };
        var v1 = new List<JObj> { P("a", "h") };
        var v2 = new List<JObj> { P("a", "hi") };
        s.Push(UndoStack.Diff(v0, v1, "typing"), 1000);
        s.Push(UndoStack.Diff(v1, v2, "typing"), 1300);
        Assert.Equal(1, s.Count);
        var u = s.Undo()!;
        var cur = v2.Select(x => x.Clone()).ToList();
        UndoStack.Apply(cur, u);
        Assert.Equal(Json.Canonical(P("a", "")), Json.Canonical(cur[0]));
        var r = s.Redo()!;
        UndoStack.Apply(cur, r);
        Assert.Equal(Json.Canonical(P("a", "hi")), Json.Canonical(cur[0]));
    }

    [Fact]
    public void TypingAfterPauseIsNewStep()
    {
        var s = new UndoStack();
        s.Push(UndoStack.Diff(new[] { P("a", "") }, new[] { P("a", "h") }, "typing"), 1000);
        s.Push(UndoStack.Diff(new[] { P("a", "h") }, new[] { P("a", "hi") }, "typing"), 1600);
        Assert.Equal(2, s.Count);
    }

    [Fact]
    public void SplitIsUndoneByRemovingNewBlock()
    {
        var before = new List<JObj> { P("a", "hello") };
        var after = new List<JObj> { P("a", "he"), P("b", "llo") };
        var s = new UndoStack();
        s.Push(UndoStack.Diff(before, after, "split"), 0);
        var cur = after.Select(x => x.Clone()).ToList();
        UndoStack.Apply(cur, s.Undo()!);
        Assert.Single(cur);
        Assert.Equal("hello", Leaves.PlainText(cur[0]));
    }

    [Fact]
    public void ReinsertsDeletedBlockAtItsIndex()
    {
        var before = new List<JObj> { P("a", "1"), P("b", "2"), P("c", "3") };
        var after = new List<JObj> { P("a", "1"), P("c", "3") };
        var s = new UndoStack();
        s.Push(UndoStack.Diff(before, after, "delete"), 0);
        var cur = after.Select(x => x.Clone()).ToList();
        UndoStack.Apply(cur, s.Undo()!);
        Assert.Equal(new[] { "a", "b", "c" }, cur.Select(BlockLedger.IdOf));
    }
}

public class TextAndLayoutTests
{
    [Theory]
    [InlineData("hello", "hello world", 5, 5)]
    [InlineData("hello", "hello world", 4, 4)]
    [InlineData("hello", "XXhello", 3, 5)]
    [InlineData("abcdef", "abXYef", 1, 1)]
    [InlineData("abcdef", "abXYef", 5, 5)]
    [InlineData("abcdef", "abef", 3, 2)]
    public void MapOffset(string a, string b, int off, int want) => Assert.Equal(want, TextDiff.MapOffset(a, b, off));

    [Fact]
    public void Splice()
    {
        Assert.Equal((2, 4, "XY"), TextDiff.Splice("abcdef", "abXYef"));
        Assert.Equal((5, 5, "!"), TextDiff.Splice("hello", "hello!"));
    }

    [Fact]
    public void HeightIndexFindsBlocks()
    {
        var h = new HeightIndex();
        h.Reset(new double[] { 10, 20, 30, 40 });
        Assert.Equal(100, h.Total);
        Assert.Equal(30, h.Top(2));
        Assert.Equal(0, h.IndexAt(5));
        Assert.Equal(1, h.IndexAt(10));
        Assert.Equal(2, h.IndexAt(59.9));
        Assert.Equal(3, h.IndexAt(1000));
        h.Set(0, 100);
        Assert.Equal(190, h.Total);
        Assert.Equal(1, h.IndexAt(110));
        h.Insert(1, 5);
        Assert.Equal(195, h.Total);
        h.RemoveAt(0);
        Assert.Equal(95, h.Total);
    }

    [Fact]
    public void LeavesAndInlineModel()
    {
        var list = Json.O("type", "bulletList", "attrs", Json.O("id", "L"), "content", Json.A(
            Json.O("type", "listItem", "content", Json.A(
                Json.O("type", "paragraph", "content", Json.A(Json.O("type", "text", "text", "one"))),
                Json.O("type", "bulletList", "content", Json.A(Json.O("type", "listItem", "content", Json.A(Json.O("type", "paragraph"))))))),
            Json.O("type", "listItem", "content", Json.A(Json.O("type", "paragraph", "content", Json.A(
                Json.O("type", "text", "text", "a", "marks", Json.A(Json.O("type", "bold"))),
                Json.O("type", "mention", "attrs", Json.O("kind", "page", "id", "p1", "label", "X")),
                Json.O("type", "text", "text", "b")))))));
        var leaves = Leaves.Enumerate(list);
        Assert.Equal(3, leaves.Count);
        Assert.Equal(new[] { 0, 1, 0, 0 }, leaves[1].Path);
        Assert.Equal("a￼b", Leaves.PlainText(leaves[2].Node));
        var spans = InlineModel.FromContent(leaves[2].Node.Arr("content"));
        Assert.Equal(3, InlineModel.Length(spans));
        spans.Insert(1, new InlineSpan { Text = "c", Marks = Json.A(Json.O("type", "bold")) });
        var content = InlineModel.ToContent(spans);
        Assert.Equal("ac", content.Objs().First().Str("text"));
        Assert.Equal(3, content.Count);
    }
}

public class ShortcutAndFuzzyTests
{
    [Theory]
    [InlineData("Mod+Shift+p", "Ctrl+Shift+P")]
    [InlineData("shift+mod+O", "Ctrl+Shift+O")]
    [InlineData("Alt+Enter", "Alt+Enter")]
    [InlineData("Mod+\\", "Ctrl+\\")]
    [InlineData("Ctrl+ArrowUp", "Ctrl+Up")]
    [InlineData("", "")]
    public void Normalize(string input, string want) => Assert.Equal(want, Shortcut.Normalize(input));

    [Fact]
    public void Conflicts()
    {
        var b = new Dictionary<string, string> { ["a"] = "Mod+P", ["b"] = "Ctrl+P", ["c"] = "Ctrl+O" };
        Assert.Equal(new[] { "b" }, Shortcut.Conflicts(b, "a", "Mod+P"));
    }

    [Fact]
    public void FuzzyPrefersContiguousAndPrefix()
    {
        Assert.True(Fuzzy.Score("new", "New page") > Fuzzy.Score("new", "Open in new tab"));
        Assert.True(Fuzzy.Score("np", "New page") > 0);
        Assert.Equal(0, Fuzzy.Score("xyz", "New page"));
        Assert.True(Fuzzy.Score("分屏", "向右分屏") > 0);
    }
}

public class ResourceCounterTests
{
    [Fact]
    public void CountsAndDetectsDoubleRelease()
    {
        ResourceCounter.ResetForTests();
        var before = ResourceCounter.Snapshot();
        var a = new CountedResource("block_view");
        var b = new CountedResource("bitmap_bytes", 1024);
        Assert.Equal(1, ResourceCounter.Get("block_view"));
        a.Dispose();
        a.Dispose();
        b.Dispose();
        Assert.Empty(ResourceCounter.Diff(before, ResourceCounter.Snapshot()));
        Assert.Equal(0, ResourceCounter.Underflows);
        ResourceCounter.Remove("scene");
        Assert.Equal(1, ResourceCounter.Underflows);
    }
}

public class TimeZoneTests
{
    [Xunit.Fact]
    public void WindowsIdsMapToIana()
    {
        Xunit.Assert.Equal("Asia/Shanghai", LemonNote.TimeZones.ToIana("China Standard Time", System.TimeSpan.FromHours(8)));
        Xunit.Assert.Equal("Etc/GMT-5", LemonNote.TimeZones.ToIana("Unknown Zone", System.TimeSpan.FromHours(5)));
        Xunit.Assert.Equal("Etc/GMT+3", LemonNote.TimeZones.ToIana("Unknown Zone", System.TimeSpan.FromHours(-3)));
        Xunit.Assert.Equal("", LemonNote.TimeZones.ToIana("Unknown Zone", new System.TimeSpan(5, 30, 0)));
        Xunit.Assert.Equal("Europe/Berlin", LemonNote.TimeZones.ToIana("Europe/Berlin", System.TimeSpan.Zero));
    }
}

public class MentionLinkTests
{
    [Xunit.Fact]
    public void ReplacesFirstPlainOccurrence()
    {
        var block = (LemonNote.JObj)LemonNote.Json.Parse("{\"type\":\"paragraph\",\"attrs\":{\"id\":\"b1\"},\"content\":[{\"type\":\"text\",\"text\":\"Alpha\",\"marks\":[{\"type\":\"code\"}]},{\"type\":\"text\",\"text\":\"see alpha notes\",\"marks\":[{\"type\":\"bold\"}]}]}")!;
        var r = LemonNote.MentionLink.Apply(block, "p9", "Alpha", new[] { "Alpha" });
        Xunit.Assert.NotNull(r);
        var c = (LemonNote.JArr)r!["content"]!;
        Xunit.Assert.Equal(4, c.Count);
        Xunit.Assert.Equal("Alpha", ((LemonNote.JObj)c[0]!).Str("text"));
        Xunit.Assert.Equal("see ", ((LemonNote.JObj)c[1]!).Str("text"));
        Xunit.Assert.Equal("mention", ((LemonNote.JObj)c[2]!).Str("type"));
        Xunit.Assert.Equal("p9", ((LemonNote.JObj)c[2]!).Obj("attrs")!.Str("id"));
        Xunit.Assert.Equal(" notes", ((LemonNote.JObj)c[3]!).Str("text"));
        // 原块不变
        Xunit.Assert.Equal(2, ((LemonNote.JArr)block["content"]!).Count);
    }

    [Xunit.Fact]
    public void ReturnsNullWhenOnlyInLinksOrCode()
    {
        var block = (LemonNote.JObj)LemonNote.Json.Parse("{\"type\":\"paragraph\",\"content\":[{\"type\":\"text\",\"text\":\"Alpha\",\"marks\":[{\"type\":\"link\",\"attrs\":{\"href\":\"x\"}}]}]}")!;
        Xunit.Assert.Null(LemonNote.MentionLink.Apply(block, "p9", "Alpha", new[] { "Alpha" }));
    }
}

public class RenderThemeTests
{
    [Xunit.Fact]
    public void StampOverridesStaleThemeAndKeepsOriginal()
    {
        var args = LemonNote.Json.O("code", "graph TD;A-->B", "theme", "dark");
        var s = LemonNote.RenderTheme.Stamp(args, "light", "green");
        Xunit.Assert.Equal("light", s.Str("theme"));
        Xunit.Assert.Equal("green", s.Str("accent"));
        Xunit.Assert.Equal("dark", args.Str("theme"));
        Xunit.Assert.False(args.Has("accent"));
    }

    [Xunit.Fact]
    public void KeyChangesWithThemeAndAccent()
    {
        var a = LemonNote.Json.O("latex", "x^2", "size", 16);
        var light = LemonNote.RenderTheme.Key("render.math", LemonNote.RenderTheme.Stamp(a, "light", "blue"));
        var dark = LemonNote.RenderTheme.Key("render.math", LemonNote.RenderTheme.Stamp(a, "dark", "blue"));
        var green = LemonNote.RenderTheme.Key("render.math", LemonNote.RenderTheme.Stamp(a, "light", "green"));
        var again = LemonNote.RenderTheme.Key("render.math", LemonNote.RenderTheme.Stamp(LemonNote.Json.O("size", 16, "latex", "x^2"), "light", "blue"));
        Xunit.Assert.NotEqual(light, dark);
        Xunit.Assert.NotEqual(light, green);
        Xunit.Assert.Equal(light, again);
        Xunit.Assert.NotEqual(light, LemonNote.RenderTheme.Key("render.math", LemonNote.RenderTheme.Stamp(a, "light", "blue"), "640"));
    }
}
