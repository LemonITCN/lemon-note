package cn.lemonit.note.editor

/**
 * 分数索引，与服务端 internal/fracidx、网页版 lib/fracidx.ts 同一算法（rocicorp/fractional-indexing），共用测试向量。
 */
object FracIdx {
    private const val DIGITS = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
    private val SMALLEST = "A" + "0".repeat(26)

    private fun idx(c: Char) = DIGITS.indexOf(c)

    private fun midpoint(a: String, b: String?): String {
        if (b != null && a >= b) throw IllegalArgumentException("fracidx: a >= b")
        if (a.lastOrNull() == '0' || (b != null && b.lastOrNull() == '0')) throw IllegalArgumentException("fracidx: trailing zero")
        if (b != null) {
            var n = 0
            while ((a.getOrNull(n) ?: '0') == b.getOrNull(n)) n++
            if (n > 0) return b.substring(0, n) + midpoint(a.substring(minOf(n, a.length)), b.substring(n))
        }
        val digitA = if (a.isNotEmpty()) idx(a[0]) else 0
        val digitB = if (b != null) idx(b[0]) else DIGITS.length
        if (digitB - digitA > 1) return DIGITS[Math.round(0.5 * (digitA + digitB)).toInt()].toString()
        if (b != null && b.length > 1) return b.substring(0, 1)
        return DIGITS[digitA] + midpoint(if (a.isNotEmpty()) a.substring(1) else "", null)
    }

    private fun intLength(head: Char): Int = when (head) {
        in 'a'..'z' -> head.code - 'a'.code + 2
        in 'A'..'Z' -> 'Z'.code - head.code + 2
        else -> throw IllegalArgumentException("fracidx: invalid head")
    }

    private fun intPart(key: String): String {
        val l = intLength(key[0])
        if (l > key.length) throw IllegalArgumentException("fracidx: invalid key")
        return key.substring(0, l)
    }

    fun validate(key: String): Boolean = try {
        if (key.isEmpty() || key == SMALLEST) false
        else {
            val i = intPart(key)
            val f = key.substring(i.length)
            f.lastOrNull() != '0' && key.all { idx(it) >= 0 }
        }
    } catch (_: Exception) {
        false
    }

    private fun increment(x: String): String? {
        val head = x[0]
        val digs = x.substring(1).toCharArray().toMutableList()
        var carry = true
        var i = digs.size - 1
        while (carry && i >= 0) {
            val d = idx(digs[i]) + 1
            if (d == DIGITS.length) digs[i] = '0' else {
                digs[i] = DIGITS[d]
                carry = false
            }
            i--
        }
        if (carry) {
            if (head == 'Z') return "a0"
            if (head == 'z') return null
            val h = head + 1
            if (h > 'a') digs.add('0') else digs.removeAt(digs.size - 1)
            return h + digs.joinToString("")
        }
        return head + digs.joinToString("")
    }

    private fun decrement(x: String): String? {
        val head = x[0]
        val digs = x.substring(1).toCharArray().toMutableList()
        var borrow = true
        var i = digs.size - 1
        while (borrow && i >= 0) {
            val d = idx(digs[i]) - 1
            if (d == -1) digs[i] = DIGITS.last() else {
                digs[i] = DIGITS[d]
                borrow = false
            }
            i--
        }
        if (borrow) {
            if (head == 'a') return "Z" + DIGITS.last()
            if (head == 'A') return null
            val h = head - 1
            if (h < 'Z') digs.add(DIGITS.last()) else digs.removeAt(digs.size - 1)
            return h + digs.joinToString("")
        }
        return head + digs.joinToString("")
    }

    /** 严格位于 a 与 b 之间的键；null（或空串）表示开头 / 结尾。 */
    fun between(aIn: String?, bIn: String?): String {
        val a = aIn?.ifEmpty { null }
        val b = bIn?.ifEmpty { null }
        if (a != null && b != null && a >= b) throw IllegalArgumentException("fracidx: a >= b")
        if (a == null) {
            if (b == null) return "a0"
            val ib = intPart(b)
            val fb = b.substring(ib.length)
            if (ib == SMALLEST) return ib + midpoint("", fb)
            if (ib < b) return ib
            return decrement(ib) ?: throw IllegalArgumentException("fracidx: cannot decrement")
        }
        if (b == null) {
            val ia = intPart(a)
            val fa = a.substring(ia.length)
            val i = increment(ia)
            return i ?: (ia + midpoint(fa, null))
        }
        val ia = intPart(a)
        val fa = a.substring(ia.length)
        val ib = intPart(b)
        val fb = b.substring(ib.length)
        if (ia == ib) return ia + midpoint(fa, fb)
        val i = increment(ia) ?: throw IllegalArgumentException("fracidx: cannot increment")
        if (i < b) return i
        return ia + midpoint(fa, null)
    }

    /** 最长严格递增子序列的下标（保持相对顺序不变的块沿用原位置）。 */
    fun lis(a: List<String>): List<Int> {
        val tails = ArrayList<Int>()
        val prev = IntArray(a.size) { -1 }
        for (i in a.indices) {
            var lo = 0
            var hi = tails.size
            while (lo < hi) {
                val mid = (lo + hi) ushr 1
                if (a[tails[mid]] < a[i]) lo = mid + 1 else hi = mid
            }
            prev[i] = if (lo > 0) tails[lo - 1] else -1
            if (lo == tails.size) tails.add(i) else tails[lo] = i
        }
        val out = ArrayList<Int>()
        var k = if (tails.isNotEmpty()) tails.last() else -1
        while (k >= 0) {
            out.add(k)
            k = prev[k]
        }
        out.reverse()
        return out
    }
}
