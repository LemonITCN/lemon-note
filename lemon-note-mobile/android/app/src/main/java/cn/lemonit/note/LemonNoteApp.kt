package cn.lemonit.note

import android.app.Application
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.data.AppState

class LemonNoteApp : Application() {
    override fun onCreate() {
        super.onCreate()
        LemonCore.init(this)
        AppState.init(this)
    }

    @Deprecated("系统回调")
    override fun onTrimMemory(level: Int) {
        @Suppress("DEPRECATION")
        super.onTrimMemory(level)
        MainActivity.onMemoryPressure(level)
    }
}
