package cn.lemonit.note

import cn.lemonit.note.core.Json
import cn.lemonit.note.core.Strings
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/**
 * 文案齐全（§12.2：生成器检查键齐全）：源码里用到的 android.* 键在中英文两个文件里都有，两个文件的键一一对应；
 * 用到的网页版 / 客户端通用键在 web.*.json、desktop.*.json 里存在。
 */
class StringsKeysTest {
    private val root = File("../../..").canonicalFile
    private val dir = File(root, "lemon-note-service/internal/desktop/strings")
    private fun load(name: String): Map<String, String> =
        File(dir, name).takeIf { it.isFile }?.let { Strings.flatten(Json.parse(it.readText())) } ?: emptyMap()

    @Test
    fun androidKeysComplete() {
        val zh = load("android.zh-CN.json")
        val en = load("android.en.json")
        assertTrue("android.zh-CN.json 不能为空", zh.isNotEmpty())
        assertEquals(zh.keys, en.keys)
        val known = zh.keys + load("web.zh-CN.json").keys + load("desktop.zh-CN.json").keys
        val src = File("src/main/java")
        val re = Regex("""\bs(?:\.t)?[\[(]"((?:android|common|nav|page|editor|db|share|history|trash|comments|settings|agent|io|login|setup|inbox|boot|colors|backup)\.[A-Za-z0-9_.]+)"(?!\s*\+)""")
        val missing = sortedSetOf<String>()
        src.walkTopDown().filter { it.extension == "kt" }.forEach { f ->
            for (m in re.findAll(f.readText())) {
                val k = m.groupValues[1]
                if (k.endsWith(".")) continue
                if (k !in known) missing.add(k)
            }
        }
        // 网页版文案在核心分支里生成（web.*.json），没合并进来时只检查 android.* 键
        val check = if (load("web.zh-CN.json").isEmpty()) missing.filter { it.startsWith("android.") } else missing.toList()
        assertTrue("缺少文案：$check", check.isEmpty())
    }
}
