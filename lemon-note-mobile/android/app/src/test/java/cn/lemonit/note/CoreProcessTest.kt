package cn.lemonit.note

import cn.lemonit.note.core.CoreTransport
import cn.lemonit.note.core.RpcClient
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.editor.Doc
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files

/** 用标准输入输出跑桌面核心（`lemon-note desktop --rpc stdio`），帧格式与进程内 mobilecore 完全相同（§19.2）。 */
private class ProcessTransport(private val bin: String, private val dataDir: File) : CoreTransport {
    private var p: Process? = null
    override fun start(config: String, onLine: (String) -> Unit) {
        val proc = ProcessBuilder(bin, "desktop", "--rpc", "stdio", "--data", dataDir.path, "--cache", File(dataDir, "cache").path, "--lang", "zh-CN")
            .redirectError(ProcessBuilder.Redirect.to(File(dataDir, "stderr.log"))).start()
        p = proc
        Thread {
            proc.inputStream.bufferedReader().forEachLine(onLine)
        }.apply { isDaemon = true }.start()
    }

    override fun send(line: String) {
        val o = p!!.outputStream
        synchronized(o) {
            o.write((line + "\n").toByteArray())
            o.flush()
        }
    }

    override fun stop() {
        p?.outputStream?.close()
        p?.waitFor()
    }
}

/**
 * 联调：设置了 LEMON_NOTE_CORE（核心可执行文件路径）时跑，否则跳过。
 * 检查界面的 RPC 客户端与真实核心对得上：握手（ui=android）、文案、工作区列表、编辑语义（接上时）、未知方法与取消。
 */
class CoreProcessTest {
    @Test
    fun handshakeAndBasics() = runBlocking {
        val bin = System.getenv("LEMON_NOTE_CORE").orEmpty()
        assumeTrue("没有设置 LEMON_NOTE_CORE，跳过", bin.isNotEmpty() && File(bin).canExecute())
        val dir = Files.createTempDirectory("lemon-note-core").toFile()
        val t = ProcessTransport(bin, dir)
        val rpc = RpcClient(t, Dispatchers.Default)
        rpc.start("{}")
        try {
            val hello = rpc.obj("core.hello", mapOf("ui" to "android", "ui_version" to "test", "lang" to "zh-CN", "theme" to "light"), timeoutMs = 30_000)
            assertEquals(1L, hello["protocol"])
            assertTrue(hello.arr("methods").isNotEmpty())
            val strings = rpc.obj("core.strings", mapOf("lang" to "zh-CN"))
            assertTrue(strings.obj("strings").isNotEmpty())
            rpc.obj("ws.list")
            try {
                rpc.call("no.such.method")
            } catch (e: RpcException) {
                assertEquals("bad_request", e.code)
            }
            // 编辑语义：接上时回车拆块必须得到两个块
            try {
                val r = rpc.obj(
                    "edit.apply",
                    mapOf("blocks" to listOf(Doc.paragraph("01jcx0000000000000000000a1", "hello")), "sel" to mapOf("kind" to "text", "block" to "01jcx0000000000000000000a1", "leaf" to 0, "anchor" to 2, "head" to 2), "cmd" to "split"),
                )
                assertEquals(2, r.arr("blocks").size)
                assertEquals("he", Doc.leafText(r.arr("blocks")[0].asObj()))
            } catch (e: RpcException) {
                assertEquals(RpcException.NOT_IMPLEMENTED, e.code)
            }
            // 界面用到的白板 / 思维导图约定与核心一致（§12.7、§12.8）
            val wb = rpc.obj("whiteboard.edit", mapOf("data" to mapOf("elements" to emptyList<Any>()), "op" to "add", "args" to mapOf("type" to "rectangle", "x" to 10, "y" to 10, "w" to 100, "h" to 50)))
            assertEquals(1, wb.obj("data").arr("elements").size)
            val wb2 = rpc.obj("whiteboard.edit", mapOf("data" to wb["data"], "op" to "add", "args" to mapOf("type" to "arrow", "x" to 0, "y" to 0, "points" to listOf(listOf(0, 0), listOf(50, 20)))))
            assertEquals(2, wb2.obj("data").arr("elements").size)
            val sc = rpc.obj("render.whiteboard", mapOf("data" to wb2["data"], "theme" to "light"))
            assertTrue(sc.obj("scene").arr("items").isNotEmpty())
            val mm = mapOf("root" to mapOf("id" to "r", "text" to "R", "children" to listOf(mapOf("id" to "a", "text" to "A"))))
            val mr = rpc.obj("render.mindmap", mapOf("data" to mm, "theme" to "light"))
            assertEquals(2, mr.arr("nodes").size)
            val me = rpc.obj("mindmap.edit", mapOf("data" to mm, "op" to "add_sibling", "args" to mapOf("id" to "a", "text" to "B")))
            assertTrue(me.str("selected").isNotEmpty())
            println("核心方法：" + hello.arr("methods").size + "，mobile=" + hello.bool("mobile") + "，语言=" + hello.str("lang"))
        } finally {
            rpc.stop()
            dir.deleteRecursively()
        }
    }
}
