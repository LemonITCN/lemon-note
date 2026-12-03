package cn.lemonit.note

import cn.lemonit.note.core.Colors
import cn.lemonit.note.core.CoreEvent
import cn.lemonit.note.core.CoreTransport
import cn.lemonit.note.core.IconSet
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.RpcClient
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.Strings
import cn.lemonit.note.core.SvgPath
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.str
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.take
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.util.concurrent.CopyOnWriteArrayList

class JsonTest {
    @Test
    fun roundTrip() {
        val src = """{"a":1,"b":[true,false,null,1.5,-2],"c":{"d":"x\ny\"z中"},"e":12345678901234}"""
        val v = Json.parse(src).asObj()
        assertEquals(1L, v["a"])
        assertEquals(12345678901234L, v["e"])
        assertEquals("x\ny\"z中", v["c"].asObj().str("d"))
        assertEquals(Json.canonical(v), Json.canonical(Json.parse(Json.stringify(v))))
    }

    @Test
    fun canonicalSortsKeys() {
        assertEquals("""{"a":1,"b":{"x":2,"y":[3]}}""", Json.canonical(mapOf("b" to mapOf("y" to listOf(3), "x" to 2), "a" to 1)))
    }

    @Test
    fun numbers() {
        assertEquals("1", Json.stringify(1.0))
        assertEquals("1.25", Json.stringify(1.25))
        assertEquals(-0.5, Json.parse("-5e-1"))
    }

    @Test
    fun rejectsGarbage() {
        try {
            Json.parse("{\"a\":}")
            fail()
        } catch (_: Json.ParseException) {
        }
        assertNull(Json.parseOrNull("nope"))
    }

    @Test
    fun escapesControlAndSeparators() {
        val s = Json.stringify("a\u0001 ")
        assertEquals("\"a\\u0001\\u2028\"", s)
    }
}

/** 假核心：记下界面发出的每一行，测试里手动回复。 */
private class FakeTransport : CoreTransport {
    val sent = CopyOnWriteArrayList<String>()
    var onLine: ((String) -> Unit)? = null
    override fun start(config: String, onLine: (String) -> Unit) {
        this.onLine = onLine
    }

    override fun send(line: String) {
        sent.add(line)
    }

    override fun stop() {}
    fun reply(line: String) = onLine!!.invoke(line)
}

@OptIn(ExperimentalCoroutinesApi::class)
class RpcTest {
    @Test
    fun requestResponseAndError() = runTest {
        val t = FakeTransport()
        val rpc = RpcClient(t, UnconfinedTestDispatcher(testScheduler))
        rpc.start("{}")
        val a = async { rpc.call("core.hello", mapOf("ui" to "android")) }
        advanceUntilIdle()
        val req = Json.parse(t.sent.single()).asObj()
        assertEquals("core.hello", req["m"])
        assertEquals("android", req["p"].asObj()["ui"])
        t.reply("""{"id":${req["id"]},"r":{"version":"1"}}""")
        assertEquals("1", a.await().asObj()["version"])

        val b = async { runCatching { rpc.call("api", emptyMap()) } }
        advanceUntilIdle()
        val id2 = Json.parse(t.sent.last()).asObj()["id"]
        t.reply("""{"id":$id2,"e":{"code":"not_found","message":"x","status":404,"extra":{"k":1}}}""")
        val e = b.await().exceptionOrNull() as RpcException
        assertEquals("not_found", e.code)
        assertEquals(404, e.status)
        assertEquals(1L, e.extra["k"])
    }

    @Test
    fun eventsKeepOrder() = runTest {
        val t = FakeTransport()
        val rpc = RpcClient(t, UnconfinedTestDispatcher(testScheduler))
        rpc.start("{}")
        val got = CompletableDeferred<List<CoreEvent>>()
        val job = launch { got.complete(rpc.events.take(3).toList()) }
        advanceUntilIdle()
        for (i in 1..3) t.reply("""{"ev":"ws.event","p":{"n":$i}}""")
        advanceUntilIdle()
        assertEquals(listOf(1L, 2L, 3L), got.await().map { it.p["n"] })
        job.cancel()
    }

    @Test
    fun cancelSendsCancel() = runTest {
        val t = FakeTransport()
        val rpc = RpcClient(t, UnconfinedTestDispatcher(testScheduler))
        rpc.start("{}")
        val a = async { rpc.call("slow") }
        advanceUntilIdle()
        a.cancel()
        advanceUntilIdle()
        val last = Json.parse(t.sent.last()).asObj()
        assertEquals("cancel", last["m"])
    }

    @Test
    fun failAllAfterStop() = runTest {
        val t = FakeTransport()
        val rpc = RpcClient(t, UnconfinedTestDispatcher(testScheduler))
        rpc.start("{}")
        val a = async { runCatching { rpc.call("x") } }
        advanceUntilIdle()
        rpc.failAll("bye")
        assertEquals(RpcException.CORE_NOT_READY, (a.await().exceptionOrNull() as RpcException).code)
    }
}

class StringsTest {
    @Test
    fun placeholders() {
        val s = Strings("zh-CN", mapOf("a" to "共 {n} 项，{name}"))
        assertEquals("共 3 项，x", s.t("a", "n" to 3, "name" to "x"))
        assertEquals("共 3 项，x", s.t("a", 3, "x"))
        assertEquals("missing", s["a.b.missing"])
    }

    @Test
    fun mergeAndPlatformSuffix() {
        val m = Strings.merge(listOf(mapOf("k" to "web", "x.android" to "安卓"), mapOf("k" to "desk")))
        assertEquals("desk", m["k"])
        assertEquals("安卓", m["x"])
        assertEquals(mapOf("a.b" to "1", "a.c" to "2"), Strings.flatten(mapOf("a" to mapOf("b" to "1", "c" to "2"))))
    }
}

class VectorTest {
    @Test
    fun colors() {
        assertEquals(0xFFFFFFFF.toInt(), Colors.parse("#fff"))
        assertEquals(0x1A37352F, Colors.parse("#37352f1a"))
        assertEquals(0xFF2F6FDE.toInt(), Colors.parse("#2f6fde"))
        assertNull(Colors.parse("nope"))
    }

    @Test
    fun svgPathRelativeAndArc() {
        val segs = SvgPath.parse("M12 5v14M5 12h14")
        assertEquals("M12,5 L12,19 M5,12 L19,12", segs.joinToString(" "))
        val arc = SvgPath.parse("M4.5 12a7.5 7.5 0 1 0 2.2-5.3")
        assertTrue(arc.drop(1).all { it.op == 'C' })
        val last = arc.last().v
        assertEquals(6.7f, last[4], 0.01f)
        assertEquals(6.7f, last[5], 0.01f)
    }

    @Test
    fun iconsTs() {
        val src = """
            export const icons: Record<string, string> = {
              plus: '<path d="M12 5v14M5 12h14"/>',
              'star-filled': '<path d="M12 4l2 5z" fill="currentColor"/>',
              search: '<circle cx="11" cy="11" r="6.5"/><path d="M16 16l4 4"/>',
            }
        """.trimIndent()
        val set = IconSet.fromIconsTs(src)
        assertEquals(3, set.icons.size)
        assertTrue(set["star-filled"]!!.parts[0].fill)
        assertEquals(2, set["search"]!!.parts.size)
    }

    @Test
    fun coreIcons() {
        val r = Json.parse("""{"icons":{"x":{"w":24,"h":24,"parts":[{"d":[["M",1,2],["L",3,4],["Z"]],"stroke":true,"fill":false,"opacity":0.5}]}}}""").asObj()
        val i = IconSet.fromCore(r)["x"]!!
        assertEquals(3, i.parts[0].segs.size)
        assertEquals(0.5f, i.parts[0].opacity)
    }
}
