package cn.lemonit.note.data

import java.security.SecureRandom

/** 26 位小写 ULID（spec §4：主键一律 ULID；新块由客户端生成，§9.4）。 */
object Ids {
    private const val ALPHABET = "0123456789abcdefghjkmnpqrstvwxyz"
    private val rnd = SecureRandom()

    fun ulid(now: Long = System.currentTimeMillis()): String {
        val sb = StringBuilder(26)
        var t = now
        val time = CharArray(10)
        for (i in 9 downTo 0) {
            time[i] = ALPHABET[(t and 31).toInt()]
            t = t ushr 5
        }
        sb.append(time)
        val bytes = ByteArray(10).also { rnd.nextBytes(it) }
        // 80 位随机数 → 16 个 base32 字符
        var acc = 0L
        var bits = 0
        var k = 0
        while (sb.length < 26) {
            if (bits < 5) {
                acc = (acc shl 8) or (bytes[k++ % 10].toLong() and 0xff)
                bits += 8
            }
            bits -= 5
            sb.append(ALPHABET[((acc ushr bits) and 31).toInt()])
        }
        return sb.toString()
    }
}
