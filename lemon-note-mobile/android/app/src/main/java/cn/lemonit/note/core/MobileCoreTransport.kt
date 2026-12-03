package cn.lemonit.note.core

import android.content.Context
import java.lang.reflect.InvocationHandler
import java.lang.reflect.InvocationTargetException
import java.lang.reflect.Proxy

/**
 * 进程内核心（§19.2）：gomobile bind 生成的 `cn.lemonit.note.core.mobilecore.Mobilecore.start(config, listener)` / `send(line)` / `stop()`，
 * 监听器 `cn.lemonit.note.core.mobilecore.Listener.onMessage(line)`。
 *
 * 用反射加载：没有打包 aar（scripts/build-core-aar.sh 还没跑）时照常编译运行，界面显示「核心未打包」，
 * 也不需要为测试准备桩代码。gomobile 生成的 Java 接口是普通接口，动态代理可以直接实现它。
 */
class MobileCoreTransport(private val context: Context) : CoreTransport {
    class MissingCore(msg: String) : Exception(msg)

    private var cls: Class<*>? = null
    private var sendMethod: java.lang.reflect.Method? = null

    override fun start(config: String, onLine: (String) -> Unit) {
        val core = try {
            Class.forName(CORE_CLASS)
        } catch (_: Throwable) {
            throw MissingCore("lemon-note-core.aar 没有打包进应用")
        }
        val listener = Class.forName(LISTENER_CLASS)
        // gomobile 的 Seq 需要应用上下文（部分系统接口要用）；有就设，没有不影响
        runCatching {
            Class.forName("go.Seq").getMethod("setContext", Context::class.java).invoke(null, context.applicationContext)
        }
        val handler = InvocationHandler { proxy, m, args ->
            when (m.name) {
                "onMessage" -> {
                    (args?.getOrNull(0) as? String)?.let(onLine)
                    null
                }
                "hashCode" -> System.identityHashCode(proxy)
                "equals" -> proxy === args?.getOrNull(0)
                "toString" -> "LemonNoteCoreListener"
                else -> null
            }
        }
        val proxy = Proxy.newProxyInstance(listener.classLoader, arrayOf(listener), handler)
        try {
            core.getMethod("start", String::class.java, listener).invoke(null, config, proxy)
        } catch (e: InvocationTargetException) {
            throw e.targetException ?: e
        }
        cls = core
        sendMethod = core.getMethod("send", String::class.java)
    }

    override fun send(line: String) {
        val m = sendMethod ?: throw IllegalStateException("核心没有启动")
        try {
            m.invoke(null, line)
        } catch (e: InvocationTargetException) {
            throw e.targetException ?: e
        }
    }

    override fun stop() {
        val c = cls ?: return
        sendMethod = null
        cls = null
        runCatching { c.getMethod("stop").invoke(null) }
    }

    companion object {
        // gomobile bind -javapkg=cn.lemonit.note.core（lemon-note-mobile/scripts/build-mobilecore.sh）
        const val CORE_CLASS = "cn.lemonit.note.core.mobilecore.Mobilecore"
        const val LISTENER_CLASS = "cn.lemonit.note.core.mobilecore.Listener"

        /** 应用里有没有打包核心（不加载本地库，只查类）。 */
        fun available(): Boolean = try {
            Class.forName(CORE_CLASS, false, MobileCoreTransport::class.java.classLoader)
            true
        } catch (_: Throwable) {
            false
        }
    }
}
