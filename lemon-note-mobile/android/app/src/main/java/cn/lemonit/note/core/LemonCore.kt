package cn.lemonit.note.core

import android.annotation.SuppressLint
import android.content.Context
import android.content.res.Configuration
import android.graphics.Paint
import android.graphics.Typeface
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.util.Locale

/** 核心的运行状态。 */
sealed class CoreStatus {
    data object Starting : CoreStatus()
    data object Ready : CoreStatus()

    /** 应用里没有打包核心 aar（开发构建）。 */
    data object Missing : CoreStatus()
    data class Failed(val message: String) : CoreStatus()
}

/**
 * 进程内核心的唯一入口：启动、握手、文案 / 图标 / 颜色、RPC 调用与事件。
 *
 * 线程：[call] 在任何协程里都能调；事件在主线程上按顺序到达（[events]）。
 */
@SuppressLint("StaticFieldLeak")
object LemonCore {
    private const val TAG = "LemonCore"

    lateinit var app: Context
        private set
    lateinit var rpc: RpcClient
        private set

    val status = MutableStateFlow<CoreStatus>(CoreStatus.Starting)
    val strings = MutableStateFlow(Strings.EMPTY)
    val icons = MutableStateFlow(IconSet.EMPTY)

    /** core.palette 的原始返回（键 → 颜色）；界面在 ui/theme 里按令牌名取，缺的用内置值。 */
    val palette = MutableStateFlow<Map<String, Any?>>(emptyMap())
    var hello: JObj = emptyMap()
        private set
    var methods: Set<String> = emptySet()
        private set

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var ready = CompletableDeferred<Unit>()
    private var started = false
    private var fallbackStrings: Strings? = null

    val events: SharedFlow<CoreEvent> get() = rpc.events

    val isReady get() = status.value == CoreStatus.Ready

    fun init(context: Context) {
        if (::app.isInitialized) return
        app = context.applicationContext
        rpc = RpcClient(MobileCoreTransport(app), Dispatchers.Main.immediate)
        // 兜底文案先就位：核心起来之前的界面（启动页、错误页）也有字
        strings.value = loadFallbackStrings(systemLang())
        icons.value = loadFallbackIcons()
    }

    /** 启动核心并握手（重复调用只启动一次）；[theme] 为 light / dark。 */
    fun start(theme: String) {
        if (started) return
        started = true
        status.value = CoreStatus.Starting
        scope.launch {
            try {
                if (!MobileCoreTransport.available()) {
                    status.value = CoreStatus.Missing
                    ready.completeExceptionally(RpcException(RpcException.CORE_NOT_READY, "核心未打包"))
                    return@launch
                }
                val cfg = withContext(Dispatchers.IO) { configJson() }
                withContext(Dispatchers.IO) { rpc.start(cfg) }
                handshake(theme)
                status.value = CoreStatus.Ready
                ready.complete(Unit)
            } catch (t: Throwable) {
                Log.e(TAG, "核心启动失败", t)
                status.value = CoreStatus.Failed(t.message ?: t.javaClass.simpleName)
                ready.completeExceptionally(t)
            }
        }
    }

    /** 重新启动（启动失败后点「重试」）。 */
    fun restart(theme: String) {
        runCatching { rpc.stop() }
        started = false
        ready = CompletableDeferred()
        start(theme)
    }

    /** 等核心就绪（WorkManager 等后台入口用）。 */
    suspend fun awaitReady() = ready.await()

    private suspend fun handshake(theme: String) {
        val lang = systemLang()
        val r = rpc.obj(
            "core.hello",
            mapOf(
                "ui" to "android",
                "ui_version" to uiVersion(),
                "os_version" to "Android ${Build.VERSION.RELEASE}; ${Build.MANUFACTURER} ${Build.MODEL}",
                "lang" to lang,
                "theme" to theme,
                "metrics" to fontMetrics(),
            ),
        )
        hello = r
        methods = r.arr("methods").map { it.asStr() }.toSet()
        loadStrings(r.str("lang", lang))
        loadIcons()
        loadPalette(theme, r.obj("settings").str("accent"))
    }

    suspend fun loadStrings(lang: String) {
        try {
            val r = rpc.obj("core.strings", mapOf("lang" to lang))
            val m = HashMap<String, String>()
            for ((k, v) in r.obj("strings")) m[k] = v.asStr()
            // 核心里还没合并 android 平台文件时，用打包的同一份补上缺的键
            val fb = loadFallbackStrings(lang)
            strings.value = Strings(r.str("lang", lang), Strings.merge(listOf(fb.map, m)))
        } catch (e: RpcException) {
            strings.value = loadFallbackStrings(lang)
        }
    }

    private suspend fun loadIcons() {
        try {
            val set = IconSet.fromCore(rpc.obj("core.icons"))
            if (set.icons.isNotEmpty()) icons.value = IconSet(icons.value.icons + set.icons)
        } catch (_: RpcException) {
            // 公共引擎没接上：继续用 assets 里的网页版图标源
        }
    }

    suspend fun loadPalette(theme: String, accent: String) {
        try {
            val p = HashMap<String, Any?>()
            p.putAll(rpc.obj("core.palette", mapOf("theme" to theme, "accent" to accent.ifEmpty { "blue" })))
            p["\$theme"] = theme
            palette.value = p
        } catch (_: RpcException) {
            palette.value = mapOf("\$theme" to theme)
        }
    }

    /** 系统切深浅色、字体大小变化时通知核心（之后的绘制指令按新主题出）。 */
    fun setTheme(theme: String, accent: String) {
        if (!isReady) return
        scope.launch {
            runCatching { rpc.call("core.set_theme", mapOf("theme" to theme, "accent" to accent, "metrics" to fontMetrics())) }
            loadPalette(theme, accent)
        }
    }

    suspend fun call(method: String, params: Map<String, Any?> = emptyMap(), timeoutMs: Long = 0): Any? {
        if (!isReady) {
            try {
                ready.await()
            } catch (t: Throwable) {
                throw RpcException(RpcException.CORE_NOT_READY, t.message ?: "核心没有就绪")
            }
        }
        return rpc.call(method, params, timeoutMs)
    }

    suspend fun obj(method: String, params: Map<String, Any?> = emptyMap(), timeoutMs: Long = 0): JObj =
        call(method, params, timeoutMs).asObj()

    fun has(method: String) = methods.isEmpty() || methods.contains(method)

    /** 收到系统内存警告（onTrimMemory）：核心释放绘制缓存、关闭非当前工作区的引擎。 */
    fun trimMemory(level: String) {
        if (!isReady) return
        scope.launch { runCatching { rpc.call("core.trim_memory", mapOf("level" to level)) } }
    }

    // ---------- 启动参数 ----------

    private fun configJson(): String {
        val data = File(app.filesDir, "core").apply { mkdirs() }
        val cache = File(app.cacheDir, "core").apply { mkdirs() }
        val cfg = mapOf(
            "data_dir" to data.absolutePath,
            "cache_dir" to cache.absolutePath,
            "lang" to systemLang(),
            "hostname" to deviceName(),
            "ui" to "android",
            "temp_dir" to File(app.cacheDir, "core/tmp").apply { mkdirs() }.absolutePath,
            // §19 决定：机密主钥由 Android Keystore 包裹保存，交给核心加密 secrets/ 里的设备令牌
            "secrets_key" to KeystoreVault(app).masterKey(),
        )
        return Json.stringify(cfg)
    }

    fun deviceName(): String {
        val m = Build.MODEL ?: "Android"
        val b = Build.MANUFACTURER ?: ""
        return if (b.isNotEmpty() && !m.startsWith(b, ignoreCase = true)) "${b.replaceFirstChar { it.uppercase() }} $m" else m
    }

    fun systemLang(): String {
        val l = Locale.getDefault()
        return if (l.language == "zh") "zh-CN" else "en"
    }

    fun uiVersion(): String = try {
        app.packageManager.getPackageInfo(app.packageName, 0).versionName ?: "0"
    } catch (_: Exception) {
        "0"
    }

    fun systemTheme(): String {
        val night = app.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK
        return if (night == Configuration.UI_MODE_NIGHT_YES) "dark" else "light"
    }

    /** 界面字体度量（Lemi §4.3 metrics），核心排版图表、Mermaid 时用来测文字。 */
    fun fontMetrics(): Map<String, Any?> {
        val size = 14f
        val p = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = size; typeface = Typeface.DEFAULT }
        val fm = p.fontMetrics
        val ascii = (32..126).map { (Math.round(p.measureText(it.toChar().toString()) * 100) / 100.0) }
        val mono = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = size; typeface = Typeface.MONOSPACE }
        return mapOf(
            "font" to "sans-serif",
            "size" to size,
            "line_height" to Math.round(size * 1.4),
            "ascent" to Math.round(-fm.ascent * 100) / 100.0,
            "descent" to Math.round(fm.descent * 100) / 100.0,
            "ascii" to ascii,
            "cjk" to Math.round(p.measureText("中") * 100) / 100.0,
            "default" to Math.round(p.measureText("n") * 100) / 100.0,
            "mono" to mapOf("font" to "monospace", "char" to Math.round(mono.measureText("m") * 100) / 100.0),
        )
    }

    // ---------- 兜底资源（assets，构建时从仓库复制） ----------

    private fun readAsset(path: String): String? = try {
        app.assets.open(path).bufferedReader().use { it.readText() }
    } catch (_: Exception) {
        null
    }

    private fun loadFallbackStrings(lang: String): Strings {
        fallbackStrings?.let { if (it.lang == lang) return it }
        fun layer(l: String): List<Map<String, String>> = listOf("web", "desktop", "android").mapNotNull { name ->
            readAsset("strings/$name.$l.json")?.let { Strings.flatten(Json.parseOrNull(it)) }
        }
        val layers = ArrayList<Map<String, String>>()
        layers.addAll(layer("zh-CN"))
        if (lang == "en") layers.addAll(layer("en"))
        return Strings(lang, Strings.merge(layers)).also { fallbackStrings = it }
    }

    private fun loadFallbackIcons(): IconSet = readAsset("icons/icons.ts")?.let { IconSet.fromIconsTs(it) } ?: IconSet.EMPTY

    fun mainHandler() = Handler(Looper.getMainLooper())
}

