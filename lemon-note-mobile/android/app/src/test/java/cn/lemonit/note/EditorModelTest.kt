package cn.lemonit.note

import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.asObj
import cn.lemonit.note.editor.BlockSync
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.FracIdx
import cn.lemonit.note.editor.InlineCodec
import cn.lemonit.note.editor.MarkRange
import cn.lemonit.note.editor.RichText
import cn.lemonit.note.editor.Sel
import cn.lemonit.note.editor.TextMap
import cn.lemonit.note.editor.Triggers
import cn.lemonit.note.editor.UndoStack
import kotlinx.coroutines.test.TestScope
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private fun j(s: String): JObj = Json.parse(s).asObj()

class FracIdxTest {
    /** 与网页版 lib/fracidx.test.ts、服务端 internal/fracidx 共用的测试向量。 */
    @Test
    fun vectors() {
        val cases = listOf(
            Triple(null, null, "a0"), Triple(null, "a0", "Zz"), Triple(null, "Zz", "Zy"), Triple("a0", null, "a1"), Triple("a1", null, "a2"),
            Triple("a0", "a1", "a0V"), Triple("a1", "a2", "a1V"), Triple("a0V", "a1", "a0l"), Triple("Zz", "a0", "ZzV"), Triple("Zz", "a1", "a0"),
            Triple(null, "Y00", "Xzzz"), Triple("bzz", null, "c000"), Triple("a0", "a0V", "a0G"), Triple("a0", "a0G", "a08"), Triple("b125", "b129", "b127"),
            Triple("a0", "a1V", "a1"), Triple("Zz", "a01", "a0"), Triple(null, "a0V", "a0"), Triple(null, "b999", "b99"),
        )
        for ((a, b, want) in cases) assertEquals("$a $b", want, FracIdx.between(a, b))
        assertEquals(listOf(0, 2, 3), FracIdx.lis(listOf("a", "c", "b", "d")))
    }

    @Test
    fun manyInserts() {
        var prev: String? = null
        val keys = ArrayList<String>()
        repeat(200) { prev = FracIdx.between(prev, null); keys.add(prev!!) }
        assertEquals(keys.sorted(), keys)
        var lo = keys[0]
        val hi = keys[1]
        repeat(50) { lo = FracIdx.between(lo, hi).also { k -> assertTrue(k > lo && k < hi) } }
    }
}

class DocTest {
    private val list = j(
        """{"type":"bulletList","attrs":{"id":"b1"},"content":[
          {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]},
            {"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"nested"}]}]}]}]},
          {"type":"listItem","content":[{"type":"paragraph"},{"type":"image","attrs":{"src":"x"}}]}]}""",
    )

    @Test
    fun leavesInDocumentOrder() {
        // 叶子编号只数文本块（§11.8），原子块不编号
        assertEquals(listOf(listOf(0, 0), listOf(0, 1, 0, 0), listOf(1, 0)), Doc.leafPaths(list))
        val rows = Doc.rows(list)
        assertEquals(4, rows.size)
        assertEquals(Doc.MarkerKind.Bullet, rows[0].marker)
        assertEquals(0, rows[0].markerDepth)
        assertEquals(1, rows[1].indent)
        assertEquals(1, rows[1].markerDepth)
        assertEquals(Doc.MarkerKind.None, rows[3].marker)
        assertEquals("image", rows[3].type)
        assertEquals(-1, rows[3].leaf)
        assertEquals(listOf(1, 1), rows[3].path)
    }

    @Test
    fun toggleHidesBody() {
        val t = j("""{"type":"toggle","attrs":{"id":"t","open":false},"content":[{"type":"toggleTitle","content":[{"type":"text","text":"T"}]},
            {"type":"toggleBody","content":[{"type":"paragraph"}]}]}""")
        val rows = Doc.rows(t)
        assertEquals(Doc.MarkerKind.Toggle, rows[0].marker)
        assertFalse(rows[0].open)
        assertTrue(rows[1].hidden)
        assertEquals(1, rows[1].leaf)
    }

    @Test
    fun tableCells() {
        val t = j("""{"type":"table","attrs":{"id":"t"},"content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"paragraph"}]},{"type":"tableHeader","content":[{"type":"paragraph"}]}]},
            {"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph"}]},{"type":"tableCell","content":[{"type":"paragraph"}]}]}]}""")
        assertEquals(listOf(0 to 0, 0 to 1, 1 to 0, 1 to 1), Doc.rows(t).map { it.cell })
    }

    @Test
    fun updateLeafImmutable() {
        val nb = Doc.update(list, listOf(1, 0)) { InlineCodec.toNode(it, RichText("hi")) }
        assertEquals("hi", Doc.leafText(Doc.nodeAt(nb, listOf(1, 0))!!))
        assertEquals("", Doc.leafText(Doc.nodeAt(list, listOf(1, 0))!!))
    }

    @Test
    fun syncedRefIsAtom() {
        assertTrue(Doc.isAtom(j("""{"type":"syncedBlock","attrs":{"sourceId":"x"}}""")))
        assertFalse(Doc.isAtom(j("""{"type":"syncedBlock","attrs":{"sourceId":""}}""")))
    }
}

class InlineCodecTest {
    @Test
    fun roundTripMarksAtomsBreaks() {
        val content = j(
            """{"c":[{"type":"text","text":"ab","marks":[{"type":"bold"}]},{"type":"text","text":"c","marks":[{"type":"link","attrs":{"href":"u"}},{"type":"bold"}]},
            {"type":"hardBreak"},{"type":"mention","attrs":{"kind":"user","id":"u1"}},{"type":"text","text":"d"}]}""",
        )["c"] as List<*>
        val nodes = content.map { it.asObj() }
        val rt = InlineCodec.fromInline(nodes, false)
        assertEquals("abc\n￼d", rt.text)
        val back = InlineCodec.toInline(rt, false)
        assertEquals(Json.canonical(nodes), Json.canonical(back))
    }

    @Test
    fun adjacentMarksMerge() {
        val l = ArrayList<MarkRange>()
        InlineCodec.addMark(l, MarkRange(0, 2, "bold"))
        InlineCodec.addMark(l, MarkRange(2, 4, "bold"))
        InlineCodec.addMark(l, MarkRange(1, 3, "italic"))
        assertEquals(2, l.size)
        assertEquals(MarkRange(0, 4, "bold"), l.first { it.type == "bold" })
    }

    @Test
    fun codeBlockDropsMarks() {
        val rt = RichText("a\nb", listOf(MarkRange(0, 1, "bold")))
        assertEquals(listOf(mapOf("type" to "text", "text" to "a\nb")), InlineCodec.toInline(rt, true))
    }

    @Test
    fun markOrderMatchesCore() {
        val rt = RichText("x", listOf(MarkRange(0, 1, "code"), MarkRange(0, 1, "bold"), MarkRange(0, 1, "link", mapOf("href" to "h"))))
        val marks = (InlineCodec.toInline(rt, false)[0]["marks"] as List<*>).map { it.asObj()["type"] }
        assertEquals(listOf("link", "bold", "code"), marks)
    }

    @Test
    fun hasMarkAndLink() {
        val rt = RichText("hello", listOf(MarkRange(0, 3, "bold"), MarkRange(1, 4, "link", mapOf("href" to "https://x"))))
        assertTrue(InlineCodec.hasMark(rt, 0, 3, "bold"))
        assertFalse(InlineCodec.hasMark(rt, 0, 5, "bold"))
        assertTrue(InlineCodec.hasMark(rt, 2, 2, "bold"))
        assertEquals("https://x", InlineCodec.linkAt(rt, 2))
        assertNull(InlineCodec.linkAt(rt, 5))
    }
}

class TextMapTest {
    @Test
    fun mapsAroundRemoteEdit() {
        assertEquals(7, TextMap.map("hello world", "hey hello world", 3))
        assertEquals(2, TextMap.map("hello", "heXXllo", 2))
        assertEquals(9, TextMap.map("hello", "heXXXXllo", 5))
        assertEquals(1, TextMap.map("abc", "ac", 1))
    }
}

class TriggersTest {
    @Test
    fun detect() {
        assertEquals("/", Triggers.detect("hi /he", 6, false)!!.kind)
        assertEquals("he", Triggers.detect("hi /he", 6, false)!!.query)
        assertNull(Triggers.detect("a/b", 3, false))
        assertEquals("@", Triggers.detect("@bo", 3, false)!!.kind)
        val t = Triggers.detect("see [[my page", 13, false)!!
        assertEquals("[[" to "my page", t.kind to t.query)
        assertEquals(4, t.from)
        assertNull(Triggers.detect("see [[x]] y", 11, false))
        assertNull(Triggers.detect("/x", 2, true))
    }

    @Test
    fun ruleFilter() {
        assertTrue(Triggers.mayTriggerRule("#", 1, " "))
        assertTrue(Triggers.mayTriggerRule("1.", 2, " "))
        assertTrue(Triggers.mayTriggerRule("[]", 2, " "))
        assertTrue(Triggers.mayTriggerRule("--", 2, "-"))
        assertTrue(Triggers.mayTriggerRule("**bold*", 7, "*"))
        assertFalse(Triggers.mayTriggerRule("hello", 5, " "))
        assertFalse(Triggers.mayTriggerRule("hello", 5, "x"))
    }
}

class BlockSyncTest {
    private fun p(id: String, text: String) = Doc.paragraph(id, text)

    @Test
    fun opsForEditInsertDeleteMove() {
        val a = p("a", "A")
        val b = p("b", "B")
        val c = p("c", "C")
        val known = listOf(a to "a0", b to "a1", c to "a2").map { (n, pos) -> BlockSync.Known(Doc.id(n), pos, Json.canonical(n), 1, 5) }
        var cur = listOf(a, b, c)
        val sync = BlockSync(known, TestScope(), { cur }, { emptyMap() })
        assertTrue(sync.computeOps().isEmpty())
        // 改 b、在 a 后插入 x、删 c
        val b2 = p("b", "B2")
        val x = p("x", "X")
        cur = listOf(a, x, b2)
        val ops = sync.computeOps()
        val byId = ops.associateBy { it["id"] }
        assertEquals("put", byId["x"]!!["op"])
        // 合并基准：已确认的块带 base_data，新块不带（§9.7）
        assertEquals(Json.canonical(b), Json.canonical(byId["b"]!!["base_data"]))
        assertTrue(!byId["x"]!!.containsKey("base_data"))
        val px = byId["x"]!!["position"] as String
        assertTrue(px > "a0" && px < "a1")
        assertEquals("a1", byId["b"]!!["position"])
        assertEquals(5L, byId["b"]!!["base_seq"])
        assertEquals("del", byId["c"]!!["op"])
        assertFalse(byId.containsKey("a"))
        // 移动：c 移到最前
        cur = listOf(c, a, b)
        val mv = sync.computeOps()
        assertEquals(1, mv.size)
        assertEquals("c", mv[0]["id"])
        assertTrue((mv[0]["position"] as String) < "a0")
    }

    @Test
    fun mergedResultCallsBack() {
        val a = p("a", "A")
        var cur = listOf(a)
        val sync = BlockSync(listOf(BlockSync.Known("a", "a0", Json.canonical(a), 1, 1)), TestScope(), { cur }, { emptyMap() })
        cur = listOf(p("a", "AB"))
        val ops = sync.computeOps()
        var merged: JObj? = null
        sync.onMerged = { _, d, _, _ -> merged = d }
        val server = p("a", "ABC")
        sync.applyResults(ops, mapOf("results" to listOf(mapOf("id" to "a", "version" to 2, "seq" to 9, "data" to server))))
        assertEquals(Json.canonical(server), Json.canonical(merged))
        assertEquals(9, sync.knownSeq("a"))
        assertTrue(sync.isDirty("a", p("a", "AB")))
        assertFalse(sync.isDirty("a", server))
    }
}

class UndoTest {
    @Test
    fun typingMergesWithinWindow() {
        var now = 0L
        val u = UndoStack({ now }, 500)
        fun snap(t: String) = UndoStack.Snapshot(listOf("a"), mapOf("a" to Doc.paragraph("a", t)))
        u.record(snap(""), snap("h"), null, Sel.text("a", 0, 1), "a#0")
        now = 200
        u.record(snap("h"), snap("hi"), null, Sel.text("a", 0, 2), "a#0")
        now = 1000
        u.record(snap("hi"), snap("hi!"), null, Sel.text("a", 0, 3), "a#0")
        val e = u.popUndo()!!
        assertEquals("hi", Doc.leafText(e.before.blocks["a"]!!))
        val e2 = u.popUndo()!!
        assertEquals("", Doc.leafText(e2.before.blocks["a"]!!))
        assertFalse(u.canUndo)
        assertTrue(u.canRedo)
        assertEquals("hi", Doc.leafText(u.popRedo()!!.after.blocks["a"]!!))
    }

    @Test
    fun nodeSelUsesPath() {
        assertEquals(mapOf("kind" to "node", "block" to "b", "path" to listOf(0, 2)), Sel.node("b", listOf(0, 2)).toJson())
    }

    @Test
    fun selJson() {
        assertEquals(mapOf("kind" to "blocks", "ids" to listOf("a")), Sel.blocks(listOf("a")).toJson())
        assertEquals(Sel.text("b", 1, 2, 3), Sel.from(mapOf("kind" to "text", "block" to "b", "leaf" to 1L, "anchor" to 2L, "head" to 3L)))
    }
}

class PresenceOffsetTest {
    /** §15.1 口径：每个文本块开头计 1、码元与行内节点各 1、块内原子 1，顶层原子块恒为 0。 */
    @Test
    fun blockOffsets() {
        val list = Json.parse(
            """{"type":"bulletList","attrs":{"id":"b"},"content":[
              {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"ab"},{"type":"hardBreak"},{"type":"text","text":"c"}]},{"type":"image","attrs":{"src":"x"}}]},
              {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"xyz"}]}]}]}""",
        ).asObj()
        // 第一段 "ab\nc"：开头 1 + 4；图片 1；第二段从 7 开始
        assertEquals(1, Doc.blockOffset(list, 0, 0))
        assertEquals(5, Doc.blockOffset(list, 0, 4))
        assertEquals(8, Doc.blockOffset(list, 1, 1))
        assertEquals(1 to 1, Doc.leafOffset(list, 8))
        assertEquals(0 to 4, Doc.leafOffset(list, 5))
        assertEquals(0, Doc.blockOffset(Json.parse("""{"type":"image","attrs":{"id":"i"}}""").asObj(), 0, 3))
    }
}
