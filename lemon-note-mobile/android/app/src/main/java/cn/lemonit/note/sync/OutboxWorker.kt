package cn.lemonit.note.sync

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.data.AppState
import kotlinx.coroutines.withTimeoutOrNull
import java.util.concurrent.TimeUnit

/**
 * 外箱补传（§19.2）：应用进入后台时排一次（要求有网络），由 WorkManager 在联网后执行 `sync.flush_all`。
 * 没推完（还在离线、服务器拒收以外的错误）就按指数退避重试；进程已被回收时这里会在后台重新拉起核心。
 */
class OutboxWorker(ctx: Context, params: WorkerParameters) : CoroutineWorker(ctx, params) {
    override suspend fun doWork(): Result {
        LemonCore.init(applicationContext)
        AppState.init(applicationContext)
        LemonCore.start(AppState.effectiveTheme())
        val ready = withTimeoutOrNull(20_000) {
            runCatching { LemonCore.awaitReady() }.isSuccess
        } ?: false
        if (!ready) return if (runAttemptCount < 8) Result.retry() else Result.failure()
        val r = runCatching { LemonCore.obj("sync.flush_all", mapOf("timeout_ms" to 25_000), timeoutMs = 40_000) }.getOrNull()
            ?: return Result.retry()
        return if (r.bool("done") || r.long("pending") == 0L) Result.success() else Result.retry()
    }

    companion object {
        private const val NAME = "lemon-note-outbox"

        fun schedule(ctx: Context) {
            val req = OneTimeWorkRequestBuilder<OutboxWorker>()
                .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
                .setInitialDelay(5, TimeUnit.SECONDS)
                .build()
            WorkManager.getInstance(ctx).enqueueUniqueWork(NAME, ExistingWorkPolicy.REPLACE, req)
        }
    }
}
