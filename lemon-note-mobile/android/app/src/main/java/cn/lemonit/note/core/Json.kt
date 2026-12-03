package cn.lemonit.note.core

/**
 * 极简 JSON：解析成 Kotlin 的 Map / List / String / Long / Double / Boolean / null，序列化反过来。
 *
 * 不引第三方库（§19.3），也不用 android 的 org.json（JVM 单元测试里是空实现）。
 * 对象一律是保持键顺序的 LinkedHashMap；整数（没有小数点与指数且在 Long 范围内）解析为 Long，其余为 Double。
 */
object Json {
    class ParseException(msg: String, val pos: Int) : RuntimeException("$msg（位置 $pos）")

    fun parse(text: String): Any? {
        val p = Parser(text)
        p.ws()
        val v = p.value()
        p.ws()
        if (p.i != text.length) throw ParseException("多余的内容", p.i)
        return v
    }

    fun parseOrNull(text: String?): Any? = try {
        if (text.isNullOrEmpty()) null else parse(text)
    } catch (_: Exception) {
        null
    }

    fun stringify(v: Any?): String = StringBuilder().also { write(it, v, false) }.toString()

    /** 键排序后的 JSON（与网页版 canonical()、服务端 Go 的 map 序列化顺序一致），用于比较块内容是否变化。 */
    fun canonical(v: Any?): String = StringBuilder().also { write(it, v, true) }.toString()

    fun write(sb: StringBuilder, v: Any?, sorted: Boolean) {
        when (v) {
            null -> sb.append("null")
            is String -> quote(sb, v)
            is Boolean -> sb.append(if (v) "true" else "false")
            is Int, is Long, is Short, is Byte -> sb.append(v.toString())
            is Double -> num(sb, v)
            is Float -> num(sb, v.toDouble())
            is Number -> num(sb, v.toDouble())
            is Map<*, *> -> {
                sb.append('{')
                val keys = if (sorted) v.keys.map { it.toString() }.sorted() else v.keys.map { it.toString() }
                var first = true
                for (k in keys) {
                    val value = if (sorted) v[k] else v[k]
                    if (sorted && value == null && !v.containsKey(k)) continue
                    if (!first) sb.append(',')
                    first = false
                    quote(sb, k)
                    sb.append(':')
                    write(sb, value, sorted)
                }
                sb.append('}')
            }
            is Collection<*> -> {
                sb.append('[')
                var first = true
                for (x in v) {
                    if (!first) sb.append(',')
                    first = false
                    write(sb, x, sorted)
                }
                sb.append(']')
            }
            is Array<*> -> write(sb, v.toList(), sorted)
            is IntArray -> write(sb, v.toList(), sorted)
            is LongArray -> write(sb, v.toList(), sorted)
            is DoubleArray -> write(sb, v.toList(), sorted)
            is FloatArray -> write(sb, v.toList(), sorted)
            is JsonRaw -> sb.append(v.text)
            else -> quote(sb, v.toString())
        }
    }

    private fun num(sb: StringBuilder, d: Double) {
        if (d.isNaN() || d.isInfinite()) {
            sb.append("null")
            return
        }
        if (d == Math.rint(d) && kotlin.math.abs(d) < 1e15) sb.append(d.toLong().toString())
        else sb.append(d.toString())
    }

    fun quote(sb: StringBuilder, s: String) {
        sb.append('"')
        for (c in s) {
            when (c) {
                '"' -> sb.append("\\\"")
                '\\' -> sb.append("\\\\")
                '\n' -> sb.append("\\n")
                '\r' -> sb.append("\\r")
                '\t' -> sb.append("\\t")
                '\b' -> sb.append("\\b")
                '\u000C' -> sb.append("\\f")
                ' ' -> sb.append("\\u2028")
                ' ' -> sb.append("\\u2029")
                else -> if (c < ' ') {
                    sb.append("\\u")
                    val h = Integer.toHexString(c.code)
                    repeat(4 - h.length) { sb.append('0') }
                    sb.append(h)
                } else sb.append(c)
            }
        }
        sb.append('"')
    }

    private class Parser(val s: String) {
        var i = 0

        fun ws() {
            while (i < s.length) {
                val c = s[i]
                if (c == ' ' || c == '\n' || c == '\r' || c == '\t') i++ else break
            }
        }

        fun value(): Any? {
            if (i >= s.length) throw ParseException("意外结束", i)
            return when (val c = s[i]) {
                '{' -> obj()
                '[' -> arr()
                '"' -> str()
                't' -> lit("true", true)
                'f' -> lit("false", false)
                'n' -> lit("null", null)
                else -> if (c == '-' || c in '0'..'9') number() else throw ParseException("无法识别的字符 '$c'", i)
            }
        }

        private fun lit(word: String, v: Any?): Any? {
            if (!s.startsWith(word, i)) throw ParseException("应为 $word", i)
            i += word.length
            return v
        }

        private fun obj(): Map<String, Any?> {
            i++
            val m = LinkedHashMap<String, Any?>()
            ws()
            if (i < s.length && s[i] == '}') {
                i++
                return m
            }
            while (true) {
                ws()
                if (i >= s.length || s[i] != '"') throw ParseException("应为键名", i)
                val k = str()
                ws()
                if (i >= s.length || s[i] != ':') throw ParseException("应为冒号", i)
                i++
                ws()
                m[k] = value()
                ws()
                if (i >= s.length) throw ParseException("对象没有结束", i)
                when (s[i]) {
                    ',' -> i++
                    '}' -> {
                        i++
                        return m
                    }
                    else -> throw ParseException("应为逗号或右花括号", i)
                }
            }
        }

        private fun arr(): List<Any?> {
            i++
            val out = ArrayList<Any?>()
            ws()
            if (i < s.length && s[i] == ']') {
                i++
                return out
            }
            while (true) {
                ws()
                out.add(value())
                ws()
                if (i >= s.length) throw ParseException("数组没有结束", i)
                when (s[i]) {
                    ',' -> i++
                    ']' -> {
                        i++
                        return out
                    }
                    else -> throw ParseException("应为逗号或右方括号", i)
                }
            }
        }

        private fun str(): String {
            i++
            val sb = StringBuilder()
            while (true) {
                if (i >= s.length) throw ParseException("字符串没有结束", i)
                val c = s[i++]
                when (c) {
                    '"' -> return sb.toString()
                    '\\' -> {
                        if (i >= s.length) throw ParseException("转义没有结束", i)
                        when (val e = s[i++]) {
                            '"' -> sb.append('"')
                            '\\' -> sb.append('\\')
                            '/' -> sb.append('/')
                            'b' -> sb.append('\b')
                            'f' -> sb.append('\u000C')
                            'n' -> sb.append('\n')
                            'r' -> sb.append('\r')
                            't' -> sb.append('\t')
                            'u' -> {
                                if (i + 4 > s.length) throw ParseException("\\u 转义不完整", i)
                                sb.append(s.substring(i, i + 4).toInt(16).toChar())
                                i += 4
                            }
                            else -> throw ParseException("未知转义 \\$e", i)
                        }
                    }
                    else -> sb.append(c)
                }
            }
        }

        private fun number(): Any {
            val start = i
            if (s[i] == '-') i++
            var isInt = true
            while (i < s.length) {
                val c = s[i]
                if (c in '0'..'9') i++
                else if (c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
                    isInt = false
                    i++
                } else break
            }
            val t = s.substring(start, i)
            if (isInt) t.toLongOrNull()?.let { return it }
            return t.toDoubleOrNull() ?: throw ParseException("数字格式错误 $t", start)
        }
    }
}

/** 原样嵌入的 JSON 文本（序列化时不转义）。 */
class JsonRaw(val text: String)

typealias JObj = Map<String, Any?>
typealias JArr = List<Any?>

// ---------- 取值小工具：类型不对时给默认值，不抛异常 ----------

@Suppress("UNCHECKED_CAST")
fun Any?.asObj(): JObj = (this as? Map<String, Any?>) ?: emptyMap()
fun Any?.asObjOrNull(): JObj? = @Suppress("UNCHECKED_CAST") (this as? Map<String, Any?>)
fun Any?.asArr(): JArr = (this as? List<Any?>) ?: emptyList()
fun Any?.asStr(def: String = ""): String = when (this) {
    null -> def
    is String -> this
    is Long, is Int -> this.toString()
    is Double -> if (this == Math.rint(this) && kotlin.math.abs(this) < 1e15) this.toLong().toString() else this.toString()
    is Boolean -> this.toString()
    else -> def
}
fun Any?.asLong(def: Long = 0): Long = when (this) {
    is Long -> this
    is Int -> this.toLong()
    is Double -> this.toLong()
    is String -> this.toLongOrNull() ?: def
    else -> def
}
fun Any?.asInt(def: Int = 0): Int = asLong(def.toLong()).toInt()
fun Any?.asDouble(def: Double = 0.0): Double = when (this) {
    is Double -> this
    is Long -> this.toDouble()
    is Int -> this.toDouble()
    is Float -> this.toDouble()
    is String -> this.toDoubleOrNull() ?: def
    else -> def
}
fun Any?.asFloat(def: Float = 0f): Float = asDouble(def.toDouble()).toFloat()
fun Any?.asBool(def: Boolean = false): Boolean = when (this) {
    is Boolean -> this
    is Long -> this != 0L
    is Int -> this != 0
    is String -> this == "true" || this == "1"
    else -> def
}

fun JObj.str(k: String, def: String = ""): String = this[k].asStr(def)
fun JObj.long(k: String, def: Long = 0): Long = this[k].asLong(def)
fun JObj.int(k: String, def: Int = 0): Int = this[k].asInt(def)
fun JObj.dbl(k: String, def: Double = 0.0): Double = this[k].asDouble(def)
fun JObj.bool(k: String, def: Boolean = false): Boolean = this[k].asBool(def)
fun JObj.obj(k: String): JObj = this[k].asObj()
fun JObj.arr(k: String): JArr = this[k].asArr()
fun JObj.strOrNull(k: String): String? = (this[k] as? String)?.takeIf { it.isNotEmpty() }

/** 按路径取值，例如 path("attrs", "id")。 */
fun Any?.at(vararg keys: Any): Any? {
    var cur: Any? = this
    for (k in keys) {
        cur = when (k) {
            is String -> (cur as? Map<*, *>)?.get(k)
            is Int -> (cur as? List<*>)?.getOrNull(k)
            else -> null
        }
    }
    return cur
}

/** 深拷贝成可变结构（编辑块 JSON 用）。 */
@Suppress("UNCHECKED_CAST")
fun deepMutable(v: Any?): Any? = when (v) {
    is Map<*, *> -> LinkedHashMap<String, Any?>().also { m -> v.forEach { (k, x) -> m[k.toString()] = deepMutable(x) } }
    is List<*> -> ArrayList<Any?>(v.size).also { l -> v.forEach { l.add(deepMutable(it)) } }
    else -> v
}

fun jsonOf(vararg pairs: Pair<String, Any?>): MutableMap<String, Any?> = linkedMapOf(*pairs)
