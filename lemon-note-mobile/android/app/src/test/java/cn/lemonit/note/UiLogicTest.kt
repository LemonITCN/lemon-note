package cn.lemonit.note

import cn.lemonit.note.core.Json
import cn.lemonit.note.core.asObj
import cn.lemonit.note.data.Ids
import cn.lemonit.note.data.PageIconSpec
import cn.lemonit.note.data.fileIdOf
import cn.lemonit.note.data.roleAtLeast
import cn.lemonit.note.render.SItem
import cn.lemonit.note.render.Scene
import cn.lemonit.note.ui.agent.Md
import cn.lemonit.note.ui.agent.MdBlock
import cn.lemonit.note.ui.database.DbProp
import cn.lemonit.note.ui.database.DbRow
import cn.lemonit.note.ui.database.DbState
import cn.lemonit.note.ui.editor.numberLabel
import cn.lemonit.note.ui.heavy.MindmapOutline
import cn.lemonit.note.ui.screens.Fuzzy
import cn.lemonit.note.ui.screens.QrBits
import cn.lemonit.note.ui.graph.parseGraph
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SceneTest {
    private val scene = Scene.parse(
        Json.parse(
            """{"w":200,"h":100,"bg":"#ffffff","items":[
              {"t":"rect","x":10,"y":10,"w":50,"h":20,"fill":"#ff0000","tip":0},
              {"t":"group","tx":100,"ty":0,"items":[{"t":"circle","cx":20,"cy":20,"r":10,"fill":{"lin":[0,0,1,1],"stops":[[0,"#000000"],[1,"#ffffff"]]},"act":0}]},
              {"t":"path","d":[["M",0,0],["L",5,5],["Z"]],"stroke":"#000","rule":"evenodd"},
              {"t":"text","x":1,"y":2,"s":"a\nb","size":12,"color":"#333","weight":700,"anchor":"middle"},
              {"t":"glyph","g":"m:1","x":0,"y":0,"size":20,"fill":"#000"},
              {"t":"image","src":"file:abc","x":0,"y":0,"w":10,"h":10},
              {"t":"future","x":0}
            ],"tips":[{"title":"T","rows":[{"color":"#f00","label":"L","value":"1"}]}],"acts":[{"kind":"toggle_series","index":2}],
            "glyphs":{"m:1":[["M",0,0],["L",100,0],["L",0,-100],["Z"]]},
            "axis_tips":[{"x0":0,"x1":10,"y0":0,"y1":100,"line_x":5,"tip":0}]}""",
        ).asObj(),
    )

    @Test
    fun parse() {
        assertEquals(6, scene.items.size)
        assertTrue((scene.items[2] as SItem.Path).evenOdd)
        assertTrue((scene.items[3] as SItem.Text).bold)
        assertEquals(1, scene.glyphs.size)
        assertEquals(7, scene.size)
    }

    @Test
    fun hitTest() {
        assertEquals(0, scene.hit(20f, 15f)?.tip)
        assertEquals(0, scene.hit(120f, 20f)?.act)
        assertNull(scene.hit(190f, 90f))
        assertEquals(5f, scene.axisTipAt(3f, 50f)?.lineX)
    }
}

class MiscTest {
    @Test
    fun ulid() {
        val a = Ids.ulid(1_700_000_000_000)
        assertEquals(26, a.length)
        assertTrue(a.all { it in "0123456789abcdefghjkmnpqrstvwxyz" })
        assertTrue(Ids.ulid(1_700_000_000_000) < Ids.ulid(1_800_000_000_000))
    }

    @Test
    fun icons() {
        assertEquals(PageIconSpec.Svg("rocket", "red"), PageIconSpec.parse("icon:rocket/red"))
        assertEquals(PageIconSpec.Svg("rocket", null), PageIconSpec.parse("lucide:rocket"))
        assertEquals(PageIconSpec.Image("file:x"), PageIconSpec.parse("file:x"))
        assertEquals(PageIconSpec.None, PageIconSpec.parse(""))
        assertEquals("abc", fileIdOf("lemon://file/abc"))
        assertEquals("abc", fileIdOf("/api/files/abc?x=1"))
        assertNull(fileIdOf("https://x"))
    }

    @Test
    fun roles() {
        assertTrue(roleAtLeast("owner", "editor"))
        assertTrue(!roleAtLeast("commenter", "editor"))
    }

    @Test
    fun qrBits() {
        // 3×3：第一行全黑，其余全白 → 位 111 000 000 → 字节 0xE0, 0x00
        val bits = byteArrayOf(0xE0.toByte(), 0)
        assertTrue(QrBits.isDark(bits, 3, 2, 0))
        assertTrue(!QrBits.isDark(bits, 3, 0, 1))
    }

    @Test
    fun listNumbers() {
        assertEquals("3", numberLabel(3, 0))
        assertEquals("c", numberLabel(3, 1))
        assertEquals("aa", numberLabel(27, 1))
        assertEquals("iv", numberLabel(4, 2))
    }

    @Test
    fun fuzzy() {
        assertTrue(Fuzzy.score("Project Alpha", "pa") > 0)
        assertTrue(Fuzzy.score("Project Alpha", "alpha") > Fuzzy.score("Project Alpha", "pa"))
        assertEquals(0, Fuzzy.score("abc", "xyz"))
        assertTrue(Fuzzy.score("会议记录", "会议") > 0)
    }

    @Test
    fun markdown() {
        val b = Md.parse("# T\n\npara **b**\n- one\n  - two\n```kt\nval x\n```\n| a | b |\n|---|---|\n| 1 | 2 |")
        assertEquals(MdBlock.Heading(1, "T"), b[0])
        assertEquals(MdBlock.Para("para **b**"), b[1])
        assertEquals(1, (b[3] as MdBlock.Item).depth)
        assertEquals(MdBlock.Code("kt", "val x"), b[4])
        assertEquals(2, (b[5] as MdBlock.Table).rows.size)
    }

    @Test
    fun dbFormat() {
        assertEquals("1,234.50", DbState.formatNumber(1234.5, "comma"))
        assertEquals("12.5%", DbState.formatNumber(0.125, "percent"))
        assertEquals("¥3.00", DbState.formatNumber(3, "yuan"))
        assertEquals("7", DbState.formatNumber(7L, "number"))
        assertEquals("2026-01-01 → 2026-01-03", DbState.dateText(mapOf("start" to "2026-01-01", "end" to "2026-01-03")))
        val p = DbProp("s", "S", "multi_select", mapOf("options" to listOf(mapOf("id" to "o1", "name" to "A"), mapOf("id" to "o2", "name" to "B"))))
        val row = DbRow("r", "t", "", "a0", mapOf("s" to listOf("o2", "o1")), emptyMap(), 0, "", 0, "")
        assertEquals("B, A", DbState.cellText(p, row, { it }) { null })
    }

    @Test
    fun mindmapOutline() {
        val d = Json.parse("""{"root":{"id":"r","text":"R","children":[{"id":"a","text":"A","children":[]}]}}""").asObj()
        val d2 = MindmapOutline.apply(d, "add_sibling", mapOf("id" to "a", "text" to "B"))
        assertEquals(2, (d2["root"].asObj()["children"] as List<*>).size)
        val d3 = MindmapOutline.apply(d2, "set_text", mapOf("id" to "a", "text" to "A2"))
        assertEquals("A2", MindmapOutline.find(d3["root"].asObj(), "a")!!["text"])
        val d4 = MindmapOutline.apply(d3, "delete", mapOf("id" to "a"))
        assertNull(MindmapOutline.find(d4["root"].asObj(), "a"))
    }

    @Test
    fun graph() {
        val g = parseGraph(Json.parse("""{"nodes":[{"id":"a","title":"A","x":0,"y":0,"r":4},{"id":"b","title":"B","x":10,"y":10,"r":6}],"edges":[{"a":"a","b":"b"},{"a":"a","b":"zz"}]}""").asObj())
        assertEquals(1, g.edges.size)
        assertNotNull(g.bounds)
        assertEquals(10f, g.bounds[2])
    }
}

class SyntaxPaletteTest {
    @Test
    fun dynamicSyntaxClasses() {
        val c = cn.lemonit.note.ui.theme.buildColors(false, "blue", mapOf("syntax.variable" to "#112233", "syntax.attr" to "#445566", "syntax.comment_italic" to true))
        assertEquals(androidx.compose.ui.graphics.Color(0xFF112233), c.syntax["variable"])
        assertEquals(androidx.compose.ui.graphics.Color(0xFF445566), c.syntax["attr"])
        assertNull(c.syntax["comment_italic"])
        assertNotNull(cn.lemonit.note.ui.theme.buildColors(true, "blue", emptyMap()).syntax["variable"])
    }
}

class RenderEnvTest {
    /** 切换深浅色 / 强调色后，同一块内容的请求参数与缓存键必须不同（不复用旧主题的 Scene）。 */
    @Test
    fun themeAndAccentInKey() {
        val r = cn.lemonit.note.render.Renderer
        val base = mapOf("code" to "graph LR; A-->B")
        val light = r.withEnv(base, "light", "blue")
        val dark = r.withEnv(base, "dark", "blue")
        val green = r.withEnv(base, "light", "green")
        assertEquals("light", light["theme"])
        assertEquals("blue", light["accent"])
        assertTrue(r.keyOf("render.mermaid", light) != r.keyOf("render.mermaid", dark))
        assertTrue(r.keyOf("render.mermaid", light) != r.keyOf("render.mermaid", green))
        // 调用方显式给的主题优先（白板全屏页按界面当前深浅色传）
        assertEquals("dark", r.withEnv(base + ("theme" to "dark"), "light", "blue")["theme"])
        assertEquals(r.keyOf("render.math", r.withEnv(base, "dark", "blue")), r.keyOf("render.math", dark))
    }
}
