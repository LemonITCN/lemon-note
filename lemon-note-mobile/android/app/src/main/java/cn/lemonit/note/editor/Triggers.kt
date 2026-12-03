package cn.lemonit.note.editor

/**
 * 光标前正在输入的选择器触发（/、@、[[），规则与核心 editcore 的 triggerAt 一致（网页版 TipTap suggestion）：
 * 触发符前是行首或空白，查询里没有空白；[[ 的查询可以有空格，遇到 ]] 结束。
 * 在本地判断（每次按键不必往返核心），选中结果时把区间交给 edit.apply 的 slash / pick 命令。
 */
data class Trigger(val kind: String, val query: String, val from: Int, val to: Int)

object Triggers {
    fun detect(text: String, caret: Int, code: Boolean): Trigger? {
        if (code || caret <= 0 || caret > text.length) return null
        val before = text.substring(0, caret)
        // [[
        val bi = before.lastIndexOf("[[")
        if (bi >= 0) {
            val q = before.substring(bi + 2)
            if (!q.contains("]]") && !q.contains('\n') && q.length <= 80) return Trigger("[[", q, bi, caret)
        }
        var i = caret - 1
        while (i >= 0) {
            val c = before[i]
            if (c == '/' || c == '@') {
                val prev = if (i == 0) ' ' else before[i - 1]
                if (prev.isWhitespace() || prev == Doc.OBJ || i == 0) {
                    val q = before.substring(i + 1)
                    if (q.length > 40) return null
                    return Trigger(c.toString(), q, i, caret)
                }
                return null
            }
            if (c.isWhitespace() || c == Doc.OBJ) return null
            i--
        }
        return null
    }

    /** 可能触发快捷输入的字符（核心 editcore InputTriggers）；只有这些字符才问核心，省掉每个字的往返。 */
    private val INPUT_CHARS = setOf(" ", "*", "_", "~", "`", "$", "-", " ", "=")

    fun mayTriggerRule(beforeText: String, caret: Int, inserted: String): Boolean {
        if (inserted !in INPUT_CHARS) return false
        val line = beforeText.substring(0, caret.coerceIn(0, beforeText.length))
        return when (inserted) {
            " ", " " -> line.matches(Regex("""^(#{1,3}|[-*+]|\d+[.)]|\[ ?[xX]?]|>|"|>>|```\w*)$""")) || line.endsWith("**") || line.endsWith("*") || line.endsWith("`") || line.endsWith("~~") || line.endsWith("==")
            "-" -> line == "--"
            "`" -> line == "``" || line.contains('`')
            "$" -> line == "$" || line.contains('$')
            else -> line.contains(inserted) || line.contains(inserted + inserted)
        }
    }
}
