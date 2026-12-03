package cn.lemonit.note

import android.content.ComponentCallbacks2
import android.content.Intent
import android.content.res.Configuration
import android.os.Bundle
import android.view.KeyEvent
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.data.AppState
import cn.lemonit.note.render.Renderer
import cn.lemonit.note.sync.OutboxWorker
import cn.lemonit.note.ui.Navigator
import cn.lemonit.note.ui.Root
import cn.lemonit.note.ui.ShareIntake
import cn.lemonit.note.ui.media.Images

class MainActivity : ComponentActivity() {
    private val nav = Navigator()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        AppState.init(this)
        LemonCore.start(AppState.effectiveTheme())
        ShareIntake.accept(intent)
        setContent { Root(nav) }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        ShareIntake.accept(intent)
    }

    /** 平板接键盘时的全局快捷键（§13.5：Ctrl+O 快速切换，Ctrl+P / Ctrl+K 命令面板）。 */
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.action == KeyEvent.ACTION_DOWN && (event.isCtrlPressed || event.isMetaPressed)) {
            when (event.keyCode) {
                KeyEvent.KEYCODE_O -> {
                    nav.palette = "quick"
                    return true
                }
                KeyEvent.KEYCODE_P, KeyEvent.KEYCODE_K -> {
                    nav.palette = "command"
                    return true
                }
            }
        }
        return super.dispatchKeyEvent(event)
    }

    /** 系统切换深浅色（configChanges 含 uiMode）：通知核心，之后的调色板与绘制指令按新主题出。 */
    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        LemonCore.setTheme(AppState.effectiveTheme(), AppState.appearance.accent)
        Renderer.clear()
    }

    override fun onStop() {
        super.onStop()
        // 进入后台：有外箱时交给 WorkManager 在联网后补传（§19.2）
        OutboxWorker.schedule(this)
    }

    @Deprecated("系统回调")
    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        onMemoryPressure(level)
    }

    companion object {
        /** 内存警告（§19.2）：界面释放位图与绘制缓存，核心关闭非当前工作区的引擎、释放渲染缓存。 */
        fun onMemoryPressure(level: Int) {
            if (level >= ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN) {
                Images.clear()
                Renderer.clear()
            }
            @Suppress("DEPRECATION")
            val critical = level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL && level != ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN
            LemonCore.trimMemory(if (critical || level >= ComponentCallbacks2.TRIM_MEMORY_COMPLETE) "critical" else "moderate")
        }
    }
}
