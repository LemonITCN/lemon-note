package cn.lemonit.note.core

/**
 * 界面文案（§12.2）：以核心 core.strings 为准（web → desktop → android 三层合并，英文缺的键退回中文）。
 * 核心还没起来或没有接上时用 assets 里打包的同一份 JSON 兜底（构建时从仓库复制，见 app/build.gradle.kts）。
 *
 * 占位符写作 {name}，[t] 按顺序或按名替换。
 */
class Strings(val lang: String, val map: Map<String, String>) {
    operator fun get(key: String): String = map[key] ?: fallbackKey(key)

    fun has(key: String) = map.containsKey(key)

    /** 取文案并替换占位符：t("a.b", "name" to "x") 或 t("a.b", 3)（按出现顺序替换）。 */
    fun t(key: String, vararg args: Any?): String {
        var s = get(key)
        if (args.isEmpty()) return s
        if (args.all { it is Pair<*, *> }) {
            for (a in args) {
                val p = a as Pair<*, *>
                s = s.replace("{${p.first}}", p.second?.toString() ?: "")
            }
            return s
        }
        val sb = StringBuilder()
        var i = 0
        var n = 0
        while (i < s.length) {
            val c = s[i]
            if (c == '{') {
                val j = s.indexOf('}', i)
                if (j > i && n < args.size) {
                    sb.append(args[n++]?.toString() ?: "")
                    i = j + 1
                    continue
                }
            }
            sb.append(c)
            i++
        }
        return sb.toString()
    }

    /** 没有这个键时显示键的最后一段，开发时一眼能看出缺了哪个文案（测试会检查键齐全）。 */
    private fun fallbackKey(key: String) = key.substringAfterLast('.')

    val isZh get() = lang != "en"

    companion object {
        val EMPTY = Strings("zh-CN", emptyMap())

        /** 把若干层 {键: 文本} 按顺序合并（后面的覆盖前面的）；平台后缀 `.android` 的键同时写到不带后缀的键上。 */
        fun merge(layers: List<Map<String, String>>): Map<String, String> {
            val m = LinkedHashMap<String, String>()
            for (l in layers) m.putAll(l)
            val over = HashMap<String, String>()
            for ((k, v) in m) if (k.endsWith(".android")) over[k.removeSuffix(".android")] = v
            m.putAll(over)
            return m
        }

        /** 解析一个文案 JSON 文件：支持平铺 {键: 文本} 与嵌套对象（展开为点号键）。 */
        fun flatten(v: Any?, prefix: String = "", out: MutableMap<String, String> = LinkedHashMap()): MutableMap<String, String> {
            when (v) {
                is Map<*, *> -> for ((k, x) in v) flatten(x, if (prefix.isEmpty()) k.toString() else "$prefix.$k", out)
                is String -> out[prefix] = v
                null -> {}
                else -> out[prefix] = v.toString()
            }
            return out
        }
    }
}
