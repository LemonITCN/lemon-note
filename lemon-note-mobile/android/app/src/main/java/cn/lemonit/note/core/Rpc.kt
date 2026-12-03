package cn.lemonit.note.core

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong
import kotlin.coroutines.cancellation.CancellationException

/**
 * 核心 RPC 的错误（§4.1）：code 是核心或服务端的错误码，status 是 HTTP 状态（核心自己的错误没有）。
 */
class RpcException(
    val code: String,
    override val message: String,
    val status: Int = 0,
    val extra: JObj = emptyMap(),
) : Exception(message) {
    companion object {
        const val CORE_NOT_READY = "core_not_ready"
        const val NOT_IMPLEMENTED = "not_implemented"
        const val SERVER_OFFLINE = "server_offline"
        const val AUTH_REQUIRED = "auth_required"
        const val TLS_UNTRUSTED = "tls_untrusted"
        const val NOT_CACHED = "not_cached"
        const val CANCELED = "canceled"
        const val TIMEOUT = "timeout"
        const val PENDING_CHANGES = "pending_changes"
    }

    val isOffline get() = code == SERVER_OFFLINE || code == NOT_CACHED || code == "network"
}

/** 核心推来的事件 {ev, p}。 */
data class CoreEvent(val ev: String, val p: JObj)

/** 与核心之间的一条消息通道：gomobile 的 mobilecore（真机）或测试里的假核心。 */
interface CoreTransport {
    /** 启动核心；之后核心的每一行输出都交给 [onLine]（在核心自己的线程上调用）。 */
    fun start(config: String, onLine: (String) -> Unit)
    fun send(line: String)
    fun stop()
}

/**
 * NDJSON RPC 客户端（§4.1，帧格式与桌面端完全相同）。
 *
 * - 请求一律异步：[call] 是挂起函数，在调用方的协程里等响应；协程被取消时自动给核心发 cancel。
 * - 核心的输出在核心线程上到达，按到达顺序放进单一队列，在 [main] 上逐条派发（事件顺序不乱）。
 */
class RpcClient(
    private val transport: CoreTransport,
    private val main: CoroutineDispatcher,
) {
    private val nextId = AtomicLong(0)
    private val pending = ConcurrentHashMap<Long, CompletableDeferred<Any?>>()
    private val inbox = Channel<CoreEvent>(Channel.UNLIMITED)
    private val scope = CoroutineScope(SupervisorJob() + main)
    private val _events = MutableSharedFlow<CoreEvent>(extraBufferCapacity = 256)

    /** 在主线程上按顺序到达的事件。 */
    val events: SharedFlow<CoreEvent> = _events

    /** 收不到订阅者也要处理的事件（例如存密钥），在主线程上同步回调。 */
    @Volatile
    var eventHook: ((CoreEvent) -> Unit)? = null

    @Volatile
    var closed = false
        private set

    init {
        scope.launch {
            for (ev in inbox) {
                try {
                    eventHook?.invoke(ev)
                } catch (_: Throwable) {
                }
                _events.emit(ev)
            }
        }
    }

    fun start(config: String) {
        closed = false
        transport.start(config, ::onLine)
    }

    /** 核心线程调用：解析一行并派发。不认识的行忽略。 */
    fun onLine(line: String) {
        val msg = try {
            Json.parse(line).asObj()
        } catch (_: Exception) {
            return
        }
        val ev = msg["ev"] as? String
        if (ev != null) {
            inbox.trySend(CoreEvent(ev, msg["p"].asObj()))
            return
        }
        val id = msg["id"].asLong(-1)
        val d = pending.remove(id) ?: return
        val e = msg["e"].asObjOrNull()
        if (e != null) {
            d.completeExceptionally(
                RpcException(e.str("code", "internal"), e.str("message"), e.int("status"), e.obj("extra"))
            )
        } else {
            d.complete(msg["r"])
        }
    }

    /**
     * 发请求并等响应，返回 r（成功响应一定有 r，没内容时是 {}）。
     * [timeoutMs] 只是界面侧的等待上限；到点后给核心发 cancel 并抛 timeout。
     */
    suspend fun call(method: String, params: Map<String, Any?> = emptyMap(), timeoutMs: Long = 0): Any? {
        if (closed) throw RpcException(RpcException.CORE_NOT_READY, "核心没有运行")
        val id = nextId.incrementAndGet()
        val d = CompletableDeferred<Any?>()
        pending[id] = d
        val line = StringBuilder(64).apply {
            append("{\"id\":").append(id).append(",\"m\":")
            Json.quote(this, method)
            append(",\"p\":")
            Json.write(this, params, false)
            append('}')
        }.toString()
        try {
            transport.send(line)
        } catch (t: Throwable) {
            pending.remove(id)
            throw RpcException(RpcException.CORE_NOT_READY, t.message ?: "核心没有运行")
        }
        try {
            return if (timeoutMs > 0) withTimeout(timeoutMs) { d.await() } else d.await()
        } catch (c: CancellationException) {
            if (pending.remove(id) != null) cancelRemote(id)
            if (c is kotlinx.coroutines.TimeoutCancellationException) throw RpcException(RpcException.TIMEOUT, "请求超时")
            throw c
        }
    }

    suspend fun obj(method: String, params: Map<String, Any?> = emptyMap(), timeoutMs: Long = 0): JObj =
        call(method, params, timeoutMs).asObj()

    private fun cancelRemote(id: Long) {
        val cid = nextId.incrementAndGet()
        try {
            transport.send("{\"id\":$cid,\"m\":\"cancel\",\"p\":{\"target\":$id}}")
        } catch (_: Throwable) {
        }
    }

    /** 核心退出（或进程内崩溃）时：所有等待中的请求以 core_not_ready 结束。 */
    fun failAll(reason: String) {
        closed = true
        val ex = RpcException(RpcException.CORE_NOT_READY, reason)
        for (k in pending.keys.toList()) pending.remove(k)?.completeExceptionally(ex)
    }

    fun stop() {
        failAll("核心已停止")
        try {
            transport.stop()
        } catch (_: Throwable) {
        }
    }

    /** 在调用方需要时投递一个本地合成事件（例如核心未打包时的状态）。 */
    fun postLocal(ev: CoreEvent) {
        inbox.trySend(ev)
    }
}
