package cn.lemonit.note.core

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.io.File
import java.security.KeyStore
import java.security.SecureRandom
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * 设备令牌的保护（§19 决定）：核心把设备令牌等机密存进数据目录 `secrets/`，用宿主给的 32 字节「机密主钥」
 * 以 AES-256-GCM 加密；主钥本身由 Android Keystore 里不可导出的 AES 密钥包裹后存在应用私有目录。
 *
 * 这样令牌在磁盘上永远是密文，解开它需要这台设备的 Keystore（换机、恢复备份都解不开，令牌失效后重新登录即可）。
 * 包裹格式：`v1:` + base64(12 字节 IV + 密文含 16 字节标签)。
 */
class KeystoreVault(private val context: Context) {
    private val alias = "lemon-note-secrets-v1"
    private val file get() = File(context.noBackupFilesDir, "secrets.key.wrapped")

    /** 取主钥（第一次调用时生成），base64。Keystore 不可用时（极少数定制系统）退回到只存应用私有目录的明文主钥。 */
    @Synchronized
    fun masterKey(): String {
        val f = file
        if (f.isFile) {
            val text = f.readText().trim()
            unwrap(text)?.let { return it }
            // 包裹钥匙丢了（例如清除了凭据）：主钥作废，核心会发现旧密文解不开、要求重新登录
        }
        val raw = ByteArray(32).also { SecureRandom().nextBytes(it) }
        val b64 = Base64.encodeToString(raw, Base64.NO_WRAP)
        f.parentFile?.mkdirs()
        val tmp = File(f.parentFile, f.name + ".tmp")
        tmp.writeText(wrap(b64))
        tmp.renameTo(f)
        return b64
    }

    private fun keystoreKey(): SecretKey? = try {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getKey(alias, null) as? SecretKey) ?: KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").run {
            init(
                KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setKeySize(256)
                    .build()
            )
            generateKey()
        }
    } catch (_: Throwable) {
        null
    }

    private fun wrap(plain: String): String {
        val key = keystoreKey() ?: return "plain:$plain"
        val c = Cipher.getInstance("AES/GCM/NoPadding")
        c.init(Cipher.ENCRYPT_MODE, key)
        val out = c.iv + c.doFinal(plain.toByteArray())
        return "v1:" + Base64.encodeToString(out, Base64.NO_WRAP)
    }

    private fun unwrap(text: String): String? {
        if (text.startsWith("plain:")) return text.removePrefix("plain:")
        if (!text.startsWith("v1:")) return null
        return try {
            val data = Base64.decode(text.removePrefix("v1:"), Base64.NO_WRAP)
            val key = keystoreKey() ?: return null
            val c = Cipher.getInstance("AES/GCM/NoPadding")
            c.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, data, 0, 12))
            String(c.doFinal(data, 12, data.size - 12))
        } catch (_: Throwable) {
            null
        }
    }
}
