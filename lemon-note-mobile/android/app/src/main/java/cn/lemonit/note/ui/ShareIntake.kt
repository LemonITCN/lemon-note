package cn.lemonit.note.ui

import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

/** 从别的应用分享进来的文字或文件（存成新页面 / 附件，在主界面里处理）。 */
object ShareIntake {
    data class Shared(val text: String?, val subject: String?, val uri: Uri?, val mime: String?)

    var pending by mutableStateOf<Shared?>(null)

    fun accept(intent: Intent?) {
        if (intent?.action != Intent.ACTION_SEND) return
        val uri = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
        else @Suppress("DEPRECATION") intent.getParcelableExtra(Intent.EXTRA_STREAM) as? Uri
        pending = Shared(intent.getStringExtra(Intent.EXTRA_TEXT), intent.getStringExtra(Intent.EXTRA_SUBJECT), uri, intent.type)
    }
}
