// Package client 是客户端同步引擎（docs/desktop.md §9），运行在核心的「副本引擎」上：
// 副本引擎就是一个桌面模式的 internal/app 实例，它的工作库保存服务器数据的副本与离线改动。
//
// # 给核心（模块 C）的接入方式
//
//  1. 打开副本引擎（app 桌面模式）得到 *store.Store 与附件存储，然后调用
//
//     s, err := client.Start(ctx, client.Config{
//     BaseURL: "https://note.example.com", Token: 设备令牌, Store: st,
//     Blobs: client.DirBlobs{Dir: inst.Dir, TmpDir: 缓存目录/tmp}, Mode: client.ModeFull 或 client.ModeOnDemand,
//     DeviceName: "某某的 MacBook", OnStatus: 推 sync.state 事件, OnEvent: 推 ws.event（presence 等）})
//
//     Start 会把工作库设为副本角色（写进 meta，下次打开自动恢复）：此后经 store.Tx.Put / Delete 的本地改动
//     与业务写入同一个事务进外箱表 sync_dirty（进日志，崩溃不丢）；同步引擎合并远端改动用 PutMerged，不进外箱。
//     离线时也照常 Start：网络不通时状态是 offline，后台按退避自动重连，恢复后按顺序补传。
//     **副本引擎打开后、处理任何写请求之前就要 Start（或至少 st.SetSyncRole(store.SyncReplica)）**，否则那段时间的改动不进外箱。
//
//  2. 本机用户 = 服务器用户：副本引擎的本机登录身份必须是 Hello 返回的服务器用户 id（Syncer.User()）。
//     users 表由服务器下发（只有公开字段），副本里不要再建「我」这个用户。
//
//  3. 按需缓存模式：`api` 路由到副本引擎之前先 EnsurePages(页面 id)；离线又没缓存时 EnsurePages 返回 ErrNotCached，
//     核心回 e.code = "not_cached"。打开附件前调 FetchBlob(sha)。
//
//  4. 页面打开 / 关闭时调 Watch / Unwatch（订阅块 CRDT 直推与在线状态）；SendPresence 发自己的光标。
//
//  5. sync.status / sync.now / sync.pause / sync.resume / sync.issues / sync.resolve 直接对应
//     Status / SyncNow / Pause / Resume / Issues / Resolve。
//
//  6. 托管本地仓库：Host（返回的 Syncer 就是之后的同步引擎），进度经 Config.OnEvent 的 "host.progress" 事件；
//     中途退出后再调用 Host 会接着传。取消托管：Unhost。
//
//  7. 设备令牌被撤销（401）时状态变为 error、Error = "auth_required"，外箱保留；重新登录后 SetToken 再 Resume。
//
//  8. 关闭引擎前调 Close（在线时会先尽量把外箱推完，最多等 5 秒）。
package client
