package cn.lemonit.note

import android.app.Application
import cn.lemonit.note.core.LemonCore

class LemonNoteApp : Application() {
    override fun onCreate() {
        super.onCreate()
        LemonCore.init(this)
    }
}
