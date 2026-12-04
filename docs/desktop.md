# Lemon Note 原生客户端契约

本文是 Lemon Note 原生客户端（macOS / Windows / Linux）、Go 公共核心、服务端同步协议与网页版改动共同遵守的契约。服务端原有接口、数据格式、块模型仍以 `docs/spec.md` 为准；本文新增或修改的内容以本文为准，并在落地时同步回 `docs/spec.md` 相应章节。改协议、文件格式、界面清单之前先改这里。

## 1. 定位与原则

- 一个客户端同时满足两种用法，界面完全相同：
  1. **本地仓库**（Obsidian 式）：打开本机任意一个文件夹作为笔记库，不需要服务器、不需要登录。笔记以「柠檬增强 Markdown」文件存放，别的编辑器和 git 都能直接读写，外部改动自动读回。
  2. **云端工作区**（Notion 式）：添加一台 Lemon Note 服务器作为数据源，多台客户端与网页版同时编辑，由服务器协调；字符级实时协同、多人光标可见；断网照常编辑，恢复连接后自动补传，**任何情况下都不丢改动**。
- 本地仓库可以「托管到服务器」，之后它就是该服务器上一个空间的完整副本；也可以「取消托管」变回纯本地。
- 三端界面各写一套原生：macOS Swift + AppKit，Windows C# WPF（.NET Framework 4.8，纯代码界面），Linux Rust + GTK4。**不嵌 WebView、不跳浏览器**（唯一例外：用户主动点「在浏览器中打开」或打开外部链接）。
- **公共部分只写一份，放在 Go 公共核心**：本地引擎（就是服务端同一套内核）、仓库文件投影、同步引擎与 CRDT、Markdown 转换、编辑语义、搜索、反向链接与标签索引、图谱、图表 / Mermaid / Graphviz / 公式 / 思维导图 / 白板的排版与绘制指令、代码着色、文案与图标。三端只做原生控件与原生绘制，不重复实现逻辑。
- 界面参考 Notion：克制、留白、浅灰侧栏、内容居中；三端外观尽量像素级一致（同一份设计令牌、同一份图标、同一份间距表，§14.3）。
- 轻量：界面程序 macOS ≤ 8 MB、Windows ≤ 4 MB、Linux ≤ 8 MB；核心约 35 MB（压缩后约 14 MB）。空闲内存目标：界面进程 ≤ 120 MB、核心 ≤ 120 MB（打开一个千页仓库、一个页面时）。**没有内存泄漏，不用的东西及时释放**（§14.8 的规则是硬要求，§17 有检测手段）。
- 界面专业克制：图标一律用核心下发的 SVG 图标（与网页版同一套），不用 emoji 当图标；不堆说明小字，说明放「i」按钮的弹出气泡；中英双语；浅色 / 深色跟随系统或手动。

## 2. 名词

| 名词 | 含义 |
|---|---|
| 核心 | `lemon-note-core`，即服务端同一个 Go 程序的 `desktop` 子命令，与界面进程用标准输入输出通信 |
| 引擎 | 核心里运行的一份完整 Lemon Note 内核实例（`internal/app` 桌面模式），每个打开的工作区一份 |
| 工作区（workspace，ws） | 侧栏顶部切换的单位：一个本地仓库，或一个服务器账号 |
| 本地仓库（vault） | 本机一个文件夹，里面是 Markdown 文件与 `.lemon/` 目录 |
| 数据源（server） | 一台 Lemon Note 服务器 + 一个账号 |
| 缓存模式 | 添加数据源时由用户选：完整副本 / 按需缓存（§8.2） |
| 副本引擎 | 云端工作区在本机的引擎，存服务器数据的副本与离线改动 |
| 外箱（outbox） | 本机尚未被服务器确认的改动，持久化在引擎数据目录里 |

## 3. 进程模型与目录

### 3.1 两个进程

```
┌────────────────────────────┐  stdin/stdout NDJSON（§4） ┌──────────────────────────────────────────────┐
│ 原生界面 LemonNote          │ ─────────────────────────▶ │ 核心 lemon-note-core desktop --rpc stdio        │
│ (Swift / WPF / GTK4)        │ ◀───────────────────────── │  ├ 工作区管理（§5）                              │
└────────────────────────────┘                             │  ├ 引擎 × N（本地仓库 / 副本，进程内 http.Handler）│
                                                            │  ├ 仓库投影：Markdown 文件 ⇄ 引擎（§7）          │
                                                            │  ├ 同步客户端（§9）+ CRDT（§10）                 │
                                                            │  ├ 服务器直连代理（HTTPS + WebSocket）            │
                                                            │  ├ 公共引擎：编辑语义、排版、着色、索引（§11、§12）│
                                                            │  └ 本机 MCP 监听（只听 127.0.0.1，§7.7）         │
                                                            └──────────────────────────────────────────────┘
```

- 进程模型、启动参数、退出顺序、崩溃重启、单实例、日志、标准输出保护等全部照 Lemi（`lemi/docs/desktop.md` §2.1）实现：`lemon-note-core desktop --rpc stdio [--data <目录>] [--lang zh-CN|en]`；核心读到标准输入 EOF 立即正常退出（先刷完所有外箱与投影、写快照）；核心的标准输出只用于协议。
- 开发时用环境变量 `LEMON_NOTE_CORE` 指定核心路径。

### 3.2 程序位置

| 平台 | 界面 | 核心 |
|---|---|---|
| macOS | `LemonNote.app/Contents/MacOS/LemonNote` | `LemonNote.app/Contents/Helpers/lemon-note-core` |
| Windows | `<安装目录>\LemonNote.exe` | `<安装目录>\lemon-note-core.exe` |
| Linux | `/opt/lemon-note/LemonNote` 或解压目录 | 同目录 `lemon-note-core` |

显示名一律「Lemon Note」/「柠檬笔记」。

### 3.3 客户端目录

| | macOS | Windows | Linux |
|---|---|---|---|
| 客户端数据目录 | `~/Library/Application Support/LemonNoteDesktop` | `%LOCALAPPDATA%\LemonNoteDesktop` | `$XDG_DATA_HOME/lemon-note-desktop` |
| 缓存目录 | `~/Library/Caches/LemonNoteDesktop` | `%LOCALAPPDATA%\LemonNoteDesktop\cache` | `$XDG_CACHE_HOME/lemon-note-desktop` |

客户端数据目录：

```
client.json            客户端设置（§14.7）、窗口与标签布局、最近打开的仓库
workspaces.json        工作区列表（§5.1）
secrets/               设备令牌等，用系统钥匙串之外的本机文件存（权限 0600；Windows 用 DPAPI 加密）
replicas/<ws>/         按需缓存模式的副本引擎数据目录（标准 Lemon Note 数据目录格式）
logs/                  核心日志（滚动，最多 5 × 5 MB）
desktop.lock           单实例锁
```

缓存目录：`engines/<引擎 id>/` 放各引擎的工作库、全文索引、缩略图（可随时删除，从数据目录重建）；`render/` 放绘制指令与位图缓存（LRU，总量上限 256 MB）。

## 4. RPC 协议

### 4.1 帧与线程

**完全照 Lemi**（`lemi/docs/desktop.md` §4.1、§4.2）：一行一条 JSON；请求 `{"id","m","p"}`，响应 `{"id","r"}` 或 `{"id","e":{code,message,status?,extra?}}`，事件 `{"ev","p"}`；`cancel` 取消；核心每个请求一个 goroutine；界面后台线程读、主线程派发，请求一律异步。核心自己的错误码：`core_not_ready`、`ws_unknown`、`ws_closed`、`server_offline`、`auth_required`、`tls_untrusted`、`version_unsupported`、`bad_request`、`canceled`、`io_error`、`timeout`、`not_implemented`、`internal`、`vault_locked`（仓库被另一台机器占用）、`vault_invalid`。

实现时把 Lemi 的 `internal/desktop/rpc.go` 等帧处理代码搬过来（同一个组织的代码，直接复制后改包名），不要重写。

### 4.2 方法总表

| 方法 | 参数 | 返回 / 说明 |
|---|---|---|
| `core.hello` | 同 Lemi（ui、ui_version、os_version、lang、theme、metrics、install_kind） | `{version, protocol: 1, data_dir, settings, strings_hash, lang, timezone, workspaces, active_ws, update_enabled, updated?, update_error?}`（`install_kind` 另认 `appimage`，见 §16） |
| `core.strings` / `core.icons` / `core.palette` / `core.set_theme` / `core.logs` / `core.shutdown` / `qr.encode` | 同 Lemi | 同 Lemi |
| `core.settings.get` / `core.settings.set` | — / 部分字段 | 客户端设置（§14.7） |
| `ws.list` | `{}` | `{workspaces: [Workspace], active}`；服务器工作区的 Workspace 带 `server: {seq, state, stage, user, username, error}`（与 `server.state` 事件同形） |
| `ws.open_vault` | `{path, create?: bool}` | `{ws}`：打开或新建本地仓库；文件夹里有 `.obsidian/` 且没有 `.lemon/` 时回 `e.code = "obsidian_vault"`，界面提示走导入（§7.8） |
| `ws.add_server` | `{url, cache_mode: "full"\|"ondemand", folder?, cache_limit_mb?}` | `{ws, needs_login: true}`；之后用 `server.*` 登录 |
| `ws.activate` | `{ws}` | `{}`：切换当前工作区（启动它的引擎） |
| `ws.update` | `{ws, name?, icon?, cache_mode?, folder?, cache_limit_mb?}` | 改名、换图标、改缓存模式（换模式会在后台迁移副本，不丢外箱） |
| `ws.remove` | `{ws, delete_files?: false}` | 从列表移除；本地仓库文件默认不删；云端副本有未上传改动时回 `e.code = "pending_changes"`，带 `extra.count` |
| `ws.host` | `{ws, server_ws, target: {kind: "new_space"\|"space"\|"page", name?, space_id?, page_id?}}` | 托管本地仓库到服务器（§8.4），返回任务 id，进度走 `ws.task` 事件（`progress: {phase, done, total, bytes, bytes_total}`） |
| `ws.unhost` | `{ws}` | 取消托管，仓库变回纯本地（§8.4） |
| `ws.reveal` / `ws.open_external` | `{ws, page_id?\|path?}` | 在访达 / 资源管理器 / 文件管理器里显示；用系统默认程序打开 |
| `server.login` / `server.mfa` / `server.logout` / `server.me` / `server.totp_setup` … | 照 Lemi §6 的远程服务器登录做法 | 设备令牌长期有效、自动续期；服务器信任新证书时走指纹确认 |
| `server.login` | `{ws, username, password, device_name?}` | `{stage: "done"\|"totp"\|"totp_setup", user?}`；`device_name` 写进设备令牌名称（不给时用本机主机名） |
| `server.change_password` | `{ws, old, new}` | `{stage: "done"\|"totp"}`：主动修改服务器账号口令（服务器没有「必须改口令」阶段） |
| `page.open` / `page.close` | `{ws, page}` | 实时订阅：云端工作区订阅这一页的块直推与在线状态（经 `api` 读页面时也自动订阅）；本地仓库的引擎消息本来就全部推给界面。不另设 `ws.sub` / `ws.subscribe` |
| `presence.send` | `{ws, page, state}` | 发送在线状态（§9.5）；收到的 `presence` 消息带发送方的 `conn` |
| `ws.send` | `{ws, type, data}` | 经实时连接发一条消息（同网页版 WebSocket 的 `{type, data}`）：`presence` 等同 `presence.send`，`client_tool_result`（§7.6）等交给本地引擎或服务器的实时连接；云端没连上回 `server_offline` |
| `agent.watch` / `agent.unwatch` | `{ws, run_id, after?, conversation_id?}` | 订阅智能体一次运行的事件（读 `/api/agent/runs/{id}/events`），从 `after` 之后补发再实时推；逐条推送，不攒批：流式正文 `{type: "text", data: {id, text}}`、思考 `{type: "reasoning", data: {id, text}}` 的每一小段一到就推（`text` 是增量，界面拼接），界面不需要轮询；事件经 `ws.event` 的 `{type: "run_event", data: {run_id, seq, type, data}}`，结束时 `data.type = "watch_end"`；运行不存在回 `not_found` |
| `api.save` | `{ws, path, query?, to, name?}` | `{path, size}`：把接口的二进制响应（例如导出 `/api/pages/{id}/export`）流式存到本机目录 `to`，不经 base64 |
| `api` | `{ws, method, path, query?, body?, files?, via?: "auto"\|"local"\|"server"}` | 调用工作区的 REST 接口（就是 `docs/spec.md` 里网页版用的那一套）。返回 `{status, body, headers?}`。路由见 §4.3 |
| `api.upload` | `{ws, local_path, page_id?, name?}` | 上传本机文件为附件，返回与 `POST /api/files` 相同的结构；本地仓库直接按附件设置复制进仓库（§6.5） |
| `api.download` | `{ws, file_id, to?}` | 把附件取到本机（副本里已有就直接给路径），返回 `{path}`；界面用这个路径做原生预览 |
| `edit.apply` / `edit.paste` | §11.1 | 编辑语义（纯函数）：命令 → 新块、新选区、副作用 |
| `edit.copy` / `edit.slash_items` / `edit.trigger` / `edit.leaves` / `edit.offsets` / `edit.config` / `edit.html_to_blocks` / `edit.merge3` | §11.5 | 复制、斜杠菜单、选择器触发、叶子展开、偏移换算、静态配置、HTML 转块、撤销用三方合并 |
| `md.parse` / `md.render` | `{text}` / `{blocks}` | 增强 Markdown 与块 JSON 互转（粘贴、复制为 Markdown） |
| `render.*` | §12 | 绘制指令 |
| `code.tokens` | `{lang, text}` | 代码着色 `[[开始, 长度, 类别]]`（UTF-16 偏移，§12.6） |
| `graph.get` | `{ws, scope: "all"\|"local", page_id?, depth?, filters?}` | 图谱数据与布局（§12.9） |
| `cmd.list` | `{}` | 命令面板命令与默认快捷键（§13.6） |
| `sync.status` | `{ws}` | `{state: "online"\|"offline"\|"syncing"\|"error", pending: 外箱条数, last_sync_at, error?, conflicts: n}` |
| `sync.now` / `sync.pause` / `sync.resume` | `{ws}` | 手动同步、暂停 / 恢复 |
| `sync.issues` / `sync.resolve` | `{ws}` / `{ws, id, action: "retry"\|"discard_local"\|"save_as_copy"}` | 服务器拒收的改动（例如权限被收回），见 §9.6 |
| `vault.settings.get` / `vault.settings.set` | `{ws}` / `{ws, …}` | 仓库设置（§6.7），云端工作区的完整副本也有这一组（只影响本机文件投影） |
| `vault.files` | `{ws, dir?}` | 仓库里非笔记文件（「显示所有文件类型」开启时用于文件树，§6.6） |
| `import.start` | `{ws, kind: "obsidian"\|"notion_zip"\|"markdown"\|"csv", source_path, parent_id?}` | 导入（本地路径，不走上传），进度走 `ws.task` 事件；`kind=obsidian` 且目标是新仓库时见 §7.8 |
| `import.obsidian_to_vault` | `{source_path, target_path}` | 把 Obsidian 库转换成一个新的本地仓库（源目录只读不改），返回 `{task}`，完成后自动 `ws.open_vault` |
| `mcp.status` / `mcp.set` | `{ws}` / `{ws, enabled}` | 本机 MCP（§7.7） |
| `update.*` | 同 Lemi §11.4 | 在线升级 |

事件：

| 事件 | 内容 |
|---|---|
| `ws.state` | `{ws, state: "closed"\|"starting"\|"ready"\|"error", error?}` |
| `ws.event` | `{ws, msg}`：引擎实时消息，内容与网页版 WebSocket 消息完全相同（`{type:"blocks"…}` 等，见 spec §5.3），另加 `presence`（§9.5）与 `tree`（页面树变化） |
| `ws.task` | `{ws, task, kind, status, progress, report?}`：导入、托管、迁移等后台任务 |
| `ws.external_change` | `{ws, pages: [id], files: [path]}`：外部编辑器改了仓库文件，已读回（界面刷新相应页面，提示「已从磁盘重新载入」） |
| `sync.state` | 同 `sync.status` 的返回，有变化就推 |
| `server.state` | `{ws, seq, state: "connected"\|"connecting"\|"offline"\|"auth_required", stage, user: {id, username, display_name}\|null, username, error}`（状态词照 Lemi；`seq` 递增，界面丢弃旧的） |
| `core.log` / `core.fatal` | 照 Lemi |

### 4.3 `api` 的路由

- 本地仓库：全部交给该仓库的引擎（进程内调用 `http.Handler`，以本机所有者身份免登录，§7.2）。
- 云端工作区：`via: "auto"` 时按路径前缀分流：
  - **走副本引擎**（离线可用，写入进外箱）：`/api/spaces/{id}/tree`、`/api/pages*`（除 `sharing`、`export`）、`/api/databases*`、`/api/views*`、`/api/rows*`、`/api/charts/query`、`/api/comment-threads*`、`/api/comments*`、`/api/favorites*`、`/api/files*`、`/api/search`、`/api/recent`、`/api/markdown/parse`、`/api/links*`、`/api/tags*`、`/api/daily*`、`/api/templates*`（后四类见 §13）。
  - **直连服务器**（需要在线，离线回 `server_offline`）：`/api/auth*`、`/api/me*`、`/api/admin*`、`/api/agent*`、`/api/import*`、`/api/pages/{id}/sharing*`、`/api/pages/{id}/export`、`/api/spaces`（增删改与成员）、`/api/notifications*`、`/api/shared-with-me`、`/api/users`、`/api/unfurl`、`/api/oauth*`。
  - 副本引擎里没有的页面（按需缓存模式未缓存）：核心先从服务器拉这个页面（§9.3），再交给副本引擎回答；离线又没缓存时回 `e.code = "not_cached"`。
  - 刚登录、副本首轮完整同步（拉 → 推 → 拉）还没完成时，走副本引擎的请求（读写都算）先等首轮完成再交给副本引擎：在线最多等 30 秒，仍没完成回 `e.code = "timeout"`（「正在首次同步这个云端工作区」），可被 `cancel` 取消；离线且从未完成过首轮回 `not_cached`。完成过首轮的副本（这次启动成功同步过，或以前存有拉取游标）不等，照常离线可用。
- 网页版的 `X-Lemon-Conn` 头（区分实时连接）由核心自动填，界面不用管。

实现补充（模块 C）：

- `api` 状态码 ≥ 400 时以 `e` 返回（`code` 是服务端错误码，`status` 是 HTTP 状态），成功时 `r = {status, body, headers}`（同 Lemi）。`files?` 参数不实现：上传一律用 `api.upload`（流式，本地仓库直接放进仓库）。
- 核心另有的方法：`ws.take_over {ws}`（接管被占用的仓库）、`server.spaces {ws}`、`server.reconnect {ws}`、`server.trust {ws|url, fingerprint}`、`server.totp_setup` / `server.totp_confirm`（登录流程里管理员要求绑定两步验证时）；
  `vault.conflicts {ws}` / `vault.resolve_conflict {ws, path, action: discard|take_theirs}`（同步盘冲突副本）、`vault.recovery {ws, days?}`（文件恢复列表）、`vault.secret.get` / `vault.secret.set {ws, api_key, local_only?}`（§7.6）；
  `task.list {ws?}` / `task.cancel {task}`；`mcp.reset_token {ws}`；`edit.text {ws, page, block, leaf, from, to, text, marks?}`（细粒度输入直接走 CRDT ApplyText，§11）；
  `page.open` / `page.close {ws, page}`（云端工作区订阅块直推与在线状态，经 `api` 读页面时也自动订阅）、`presence.send {ws, page, state}`；`core.trim_memory`、`sync.flush_all`（§19.2，桌面也可用）。
- `ws.task` 事件：`{task, ws, kind: import|obsidian_to_vault|host, status: running|done|failed|canceled, progress, report?, error?}`；`report` 与服务端导入报告同结构。
- `ws.event` 里另有 `{type: "tree", data: {pages}}`（页面树变化合并 100 ms）与 `{type: "vault.conflict", data: {page_id, path}}`（读回时发生冲突，界面在页面顶部提示）。
- 同步引擎的事件（presence、crdt 等）以 `ws.event {ws, msg: {type, data}}` 转发；服务器连接状态推 `server.state`（内容见上表）。

## 5. 工作区

### 5.1 `workspaces.json`

```jsonc
{
  "active": "w_01…",
  "items": [
    {"id": "w_01…", "kind": "vault", "name": "我的笔记", "path": "/Users/x/Notes", "icon": null, "opened_at": 1764…},
    {"id": "w_02…", "kind": "server", "name": "公司", "url": "https://note.example.com", "user_id": "…",
     "cache_mode": "full", "folder": "/Users/x/公司笔记", "cache_limit_mb": null, "hosted_from": null}
  ]
}
```

- Workspace（`ws.list` 返回）另带运行时字段：`state`、`sync`（§4.2 `sync.status`）、`spaces`（云端工作区的空间列表摘要）。
- 侧栏左上角是工作区切换器（同 Notion）：列出全部工作区，底部「打开文件夹作为仓库」「新建仓库」「导入 Obsidian 库」「添加服务器」。

### 5.2 引擎的生命周期（内存要求）

- 当前工作区的引擎常驻。切走的工作区：没有外箱、没有进行中的任务、没开 MCP 时，**5 分钟后关闭引擎**（刷投影、写快照、关数据库、释放全部缓存）；再切回来时重新打开（目标 < 1 秒）。
- 有外箱的云端工作区：引擎保持打开直到外箱清空；离线时不保持，下次联网由核心在后台短暂打开、推送后再关。
  实现：引擎关闭时把剩下的外箱条数记进 `workspaces.json` 的 `outbox`；核心每 30 秒对这些（引擎没开的）工作区探测服务器（`GET /api/bootstrap`），能连上就在后台打开引擎、推送，推完且不是当前工作区就再关，否则更新剩余条数。托管后的仓库同样适用。
  关闭的时序：空闲判断在锁外做，拿到引擎的锁后再看一次是否仍然空闲（这期间有请求拿到引擎就不关）；然后先「关门」——不再接新的进程内请求（回 `ws_closed`，界面重试时重新打开），等进行中的请求处理完（最多 30 秒），再统计外箱条数、停引擎。否则一个刚写进外箱的请求可能在统计之后才提交，记下的条数是 0，联网后不会在后台推送。
- 开了本机 MCP 的仓库：MCP 请求到来时按需打开引擎，空闲 5 分钟关闭。
- 核心退出前按顺序：停止接受请求 → 刷外箱（在线时最多等 5 秒）→ 刷投影 → 关引擎。

## 6. 本地仓库格式

### 6.1 目录布局

```
<仓库>/
  .lemon/                      本程序的元数据（别的工具忽略它即可）
    vault.json                 仓库信息与设置（§6.7）
    data/                      一个标准 Lemon Note 数据目录（spec §3.2：快照 + 日志 + 不含附件），引擎的真源之一
  欢迎.md                       页面（文件名 = 标题）
  项目 A.md                     页面「项目 A」
  项目 A/                       「项目 A」的子页面放在同名文件夹里（与 .md 同级）
    需求.md
    任务看板/                   数据库（文件夹里有 _database.json）
      _database.json
      修复登录.md               数据库的行
      新功能.md
    _attachments/              附件（位置按设置，§6.5）
      截图 1.png
  资料/                         没有同名 .md 的文件夹 = 「文件夹页」（正文为空的页面）
    合同.pdf                    非笔记文件（§6.6）
```

- 「子页面 = 同级同名文件夹」。另有仓库设置 `folder_note: "sibling"|"inside"`（默认 sibling）：`inside` 时页面文件放在自己的文件夹里（`项目 A/项目 A.md`，与 Obsidian「文件夹笔记」习惯一致）。读取时两种写法都认。
- 被排除的路径（§6.7 `excluded` 与固定排除 `.lemon`、`.obsidian`、`.git`、`.trash`、`.DS_Store`、`Thumbs.db`、`~$*`、`*.tmp`）不进页面树。
- 页面在同级之间的顺序、图标、封面等只在 `.lemon/data` 里记录（不往文件里写排序信息）；外部新建的文件排在末尾。

- 实现补充：「导入 Obsidian 库」转换时，只有子页面、没有自己内容（正文、图标、封面、属性）的新页面写成文件夹页，不另建空的 `.md`（保持库的文件夹布局）；平时在界面里新建的页面一律写 `.md`（lemon-id 要落在文件里）；外部新建的没有同名 .md 的文件夹读回成文件夹页；文件夹页一旦有了内容就写出 `X.md`。`X/X.md` 在没有同级 `X.md` 时认作文件夹笔记（记录类型 `note`，写回时保持这种布局）。附件文件夹（`attachment_subfolder` 同名的文件夹、`folder` 模式下的 `attachment_folder`）不建文件夹页。

### 6.2 页面文件

```markdown
---
lemon-id: 01JCX…              必有：页面 id（外部改名、移动后靠它认回来）
title: "项目 A: 二期"          只有标题与文件名不一致时才写（文件名不能含 / \ : * ? " < > | 等字符，§6.4）
icon: "lucide:rocket"          可选：图标（emoji 字符或 "lucide:<名>" / "file:<相对路径>"）
cover: "_attachments/封面.jpg" 可选
tags: [设计, 进行中]           可选：页面属性（§13.1），任意键值都按 Obsidian 属性写法
full-width: true               可选：页面开关（full_width、small_text、font、locked）
created: 2026-12-03T10:00:00+08:00
updated: 2026-12-03T11:20:00+08:00
---

正文：柠檬增强 Markdown（spec §6），链接按 §6.3 改写成路径形式。
```

- front matter 字段名固定：`lemon-id`、`title`、`icon`、`cover`、`full-width`、`small-text`、`font`、`locked`、`created`、`updated`、`aliases`（别名，参与链接解析与快速切换），其余键都是页面属性（§13.1）。数据库行的属性也写在 front matter 里（键 = 属性名，值按 §6.4.2）。
- 正文第一行不写标题（标题就是文件名）；导入时遇到与标题相同的一级标题会去掉。
- 写文件规则同 spec §3.2：`~$<随机>.tmp` 临时文件 → fsync → 原子改名；不改动内容时不写（比较规范化后的字节）。
- 编码 UTF-8 无 BOM，换行 `\n`（读入时兼容 CRLF；仓库设置可选 CRLF 写出，默认 LF）。

### 6.3 链接与路径

引擎内部的页面引用一律是页面 id（mention-page、link-to-page、childPage、页面链接 `lemon://page/<id>`、附件 `lemon://file/<id>`）。写文件时按仓库设置转换成路径，读回时再解析成 id：

| 设置 | 取值 | 默认 |
|---|---|---|
| `link_style` | `wikilink`（`[[路径\|显示文字]]`）/ `markdown`（`[显示文字](路径.md)`） | `wikilink` |
| `link_path` | `shortest`（能唯一确定时只写文件名）/ `relative`（相对当前文件）/ `absolute`（相对仓库根，以 `/` 开头） | `shortest` |
| `update_links_on_rename` | 改名、移动后自动改写引用它的文件 | 开 |

- 对应关系：行内提及页面 `<mention-page id>` ⇄ `[[路径|标题]]`；页面链接块 `<link-to-page>` ⇄ 独占一行的 `[[路径]]` 且前后为空行时加属性尾巴 `{block=link}`；子页面块 `<page>` 不写进文件（子页面由文件夹结构表达，位置记录在 `.lemon`）；内嵌数据库块写 `![[数据库路径]]`；图片 `![[附件路径]]` 或 `![说明](附件路径)`（随 `link_style`），宽度等属性照增强 Markdown 写在后面的 `{width=480}`；其他附件 `<file src="附件路径" name="…"/>`。
- 标题锚点：`[[路径#标题]]` 链到页面里的标题块（引擎存 `lemon://page/<id>#<块 id>`）。
- 读回时解析顺序：精确路径 → 相对当前文件 → 最短文件名（同名多个时取路径最短的）→ `aliases`。解析不到的保留为「未解析链接」（引擎里记作 `lemon://unresolved/<原文>`，界面显示为淡色虚线链接，点击可「新建该页面」，同 Obsidian）。
- 外部链接、`mailto:` 原样保留。
- 其余语法都是增强 Markdown（spec §6）原样：标注框 `<callout>`、折叠 `<details>`、分栏、公式、Mermaid、颜色、`<mention-user>`、`<mention-date>`、白板 `<whiteboard>`（白板内容存 `.lemon/data`，文件里只是占位）、`<synced-block>` 等。**不用 Obsidian 的 `> [!note]`、`==高亮==` 写法**（导入 Obsidian 库时转换，§7.8）。

实现补充（模块 C，`internal/lnmd` 的仓库写法选项 + `internal/vault/links.go`）：

- 行内提及 ⇄ `[[路径]]`（文件名就是标题时）或 `[[路径|标题]]`；页面链接标记 ⇄ 显示文字不等于标题且没有别的格式时写 `[[路径|显示文字]]`，否则写 `[显示文字](路径.md)`（读回时 Markdown 链接仍是链接标记，所以「文字等于标题的链接」与提及不会互相变）。`link_style = markdown` 时提及写成 `[标题](路径.md)`，读回时「链接文字等于页面标题且没有别的格式」认作提及。
- 页面链接块 `[[路径]]{block=link}`；内嵌数据库 `![[数据库文件夹路径]]`；数据库也可以被 `[[数据库文件夹]]` 提及。文件夹页的提及写文件夹路径。
- 图片：只有宽度时写 Obsidian 的 `![[附件|480]]`，有说明文字时 `![[附件|说明]]{width=480}`；找不到的嵌入图片记作 `lemon://unresolved/<原文>` 的图片，写回时还原成 `![[原文]]`。附件块、音视频的 `src` 写仓库内路径。
- 写不进双链的目标（路径含 `[ ] |`）退回 Markdown 链接；不在仓库里的页面（没有文件）按服务端写法 `<mention-page id>` 输出，读回无损。
- 读回分两遍（先建全部页面再写正文），同一次对账里新出现的页面之间的链接也能解析；标题锚点 `[[路径#标题]]` 指向的标题在同一轮稍后才写入时补写一次。

### 6.4 文件名、数据库与行

#### 6.4.1 文件名

- 标题里的 `/ \ : * ? " < > |` 与控制字符替换成全角或去掉（`/`→`／`、`:`→`：`、`?`→`？`、`*`→`＊`、`"`→`＂`、`<`→`＜`、`>`→`＞`、`|`→`｜`、`\`→`＼`），首尾空格与结尾的 `.` 去掉，Windows 保留名（CON、NUL…）后加 `_`；超过 120 字节截断。真实标题与文件名不同时写 `title`。
- 同一文件夹重名加「 (2)」「 (3)」。空标题用「未命名」。

#### 6.4.2 数据库

- 数据库是一个文件夹，里面有 `_database.json`：

```jsonc
{
  "lemon-id": "01J…",
  "title": "任务看板", "icon": "…", "cover": null,
  "description": "增强 Markdown 文本",
  "properties": [ {"id":"…","name":"状态","type":"status","options":[…], …} ],   // 与引擎 databases.schema 相同的结构
  "views": [ {"id":"…","name":"看板","type":"board","config":{…}} ],              // 与 db_views 相同
  "order": ["行 id", "…"]                                                        // 手动排序
}
```

- 每行是同文件夹下一个 `.md`（文件名 = 标题属性），front matter 写属性值：文本 / 数字 / 复选框 / 网址 / 邮箱 / 电话写原值；单选、状态写选项名；多选写选项名数组；日期写 `2026-12-03` 或 `{start, end, time_zone}`；人员写用户名数组（本地仓库里只有「我」）；关联写目标行的 `[[路径]]` 数组；文件属性写附件路径数组；公式、汇总、创建时间等计算属性不写。行可以有自己的子页面（同级同名文件夹）。
- 改 `_database.json` 或行文件都会读回；属性名改了以 `_database.json` 里的属性 id 对应。

- 实现补充：另把 `[ ] # ^` 换成全角（`［ ］ ＃ ＾`），保证页面总能写成 `[[路径]]`；以 `.` 或 `~$` 开头的名字前面加 `_`。

### 6.5 附件

| 设置 `attachment_location` | 含义 | Obsidian 对应 |
|---|---|---|
| `root` | 仓库根目录 | 仓库根目录 |
| `folder` + `attachment_folder` | 指定文件夹（相对仓库根） | 指定的附件文件夹 |
| `same` | 当前文件所在文件夹 | 当前文件所在文件夹 |
| `subfolder` + `attachment_subfolder` | 当前文件所在文件夹下的子文件夹，名字可设（默认 `_attachments`） | 当前文件所在文件夹下指定的子文件夹 |

默认 `subfolder` / `_attachments`。另有 `attachment_name`：`original`（保留原文件名，重名加「 1」）/ `timestamp`（`Pasted image 20261203102030.png`，粘贴的图片默认用这个）。

- 引擎的附件存储在仓库模式下换成「仓库附件适配器」：`files` 表照常记录元数据与 sha256，但文件内容就是仓库里那个文件，不再复制到 `.lemon/data/blobs`；按 sha256 → 仓库相对路径建索引。同一内容只存一份文件（第二次引用指向已有文件）。
- 附件文件被外部删掉：引用它的块显示「文件缺失」；外部改了内容：重新算 sha256，更新元数据。

- 实现补充：导入时明确给了位置的附件与散落文件照原位置放一份（即使同一内容已有文件）；同步引擎下载的附件按 `files` 表里的名字与所属页面放到附件位置，散落文件放回所在文件夹页的文件夹。

### 6.6 非笔记文件

- 仓库里的 PDF、图片、Office、压缩包等：开启「显示所有文件类型」（默认开）时在页面树里显示在所在文件夹页下面（文件图标，按扩展名）。
- 打开方式：图片、PDF、纯文本与代码、音视频用原生预览（macOS QuickLook / PDFKit / AVKit，Windows 内置 PDF 渲染（Windows.Data.Pdf）与 MediaElement，Linux Poppler-GLib / GStreamer，没有时只给「用默认程序打开」）；其他「用默认程序打开」「在访达 / 资源管理器中显示」。
- 引擎里这些文件记为 `files` 行，`page_id` = 所在文件夹页，标记 `loose = 1`（不被正文引用的散落文件）；托管到服务器后在服务器页面树里同样显示（§13.7）。

### 6.7 仓库设置（`.lemon/vault.json`）

```jsonc
{
  "format": 1, "vault_id": "…", "created_at": 1764…,
  "settings": {
    "folder_note": "sibling",
    "link_style": "wikilink", "link_path": "shortest", "update_links_on_rename": true,
    "attachment_location": "subfolder", "attachment_folder": "attachments", "attachment_subfolder": "_attachments", "attachment_name": "original",
    "new_note_location": "current",          // root | current（当前页面的子页面，Notion 式）| folder
    "new_note_folder": "",
    "delete_to": "system_trash",             // system_trash | vault_trash（仓库根 .trash/）| permanent；引擎回收站照常保留 30 天
    "excluded": ["归档/**", "*.bak"],        // glob
    "show_all_files": true,
    "line_ending": "lf",
    "auto_write_id": true,                   // 外部新建的文件自动补 lemon-id
    "file_recovery_minutes": 5,              // 文件恢复：编辑中每 N 分钟存一个历史版本
    "file_recovery_keep_days": 7,
    "daily": {"folder": "日记", "format": "YYYY-MM-DD", "template": "模板/日记.md", "open_on_start": false},
    "templates": {"folder": "模板", "date_format": "YYYY-MM-DD", "time_format": "HH:mm"},
    "remote": null                           // 托管后：{"server_ws":"…","url":"…","space_id":"…","root_page_id":null}
  }
}
```

- 每项设置都在客户端「设置 → 文件与链接 / 编辑器 / 日记 / 模板」里有原生界面，与 Obsidian 的对应设置一一对应（说明放 i 气泡）。
- 日记 / 模板设置只有一个真源（模块 C 定）：**引擎的空间设置**（`/api/daily/settings`、`/api/templates/settings`，settings 表 `space:<空间>:daily` / `templates`，随引擎数据同步，网页版、托管后的服务器同一份）。`vault.json` 的 `daily` / `templates` 只是投影，字段为 `daily: {folder, format, template, open_on_start, parent_id, template_id}`、`templates: {folder, date_format, time_format, parent_id}`——`folder` / `template` 是仓库内路径（模板不带 `.md`），`parent_id` / `template_id` 是对应页面 id，两者始终一致；空 `folder` 表示仓库根。
  - 读：`vault.settings.get` 先按引擎重算投影再返回；引擎设置变了（任一端改的、同步来的）或相关页面改名 / 移动后，核心自动重写 `vault.json` 的这两项。
  - 写：`vault.settings.set` 里的 `daily` / `templates` 先写进引擎（给了 id 用 id；只给路径时按路径找页面，找不到回 `bad_request`），再投影；界面也可以直接调引擎接口，效果相同。直接手改 `vault.json` 的这两项不生效（下次投影覆盖）。
  - 迁移：引擎里还没有设置、`vault.json` 里的路径都找得到时（老仓库第一次打开），先把 `vault.json` 的迁进引擎。新仓库默认是仓库根（与网页版默认一致），不再默认「日记 / 模板」文件夹。
- `vault.json` 是这里唯一的可变文件（原子替换写）；它在同步盘上产生冲突副本时以较新的 `written_at` 为准并提示。

## 7. 本地引擎（桌面模式）

### 7.1 组成

- 每个打开的仓库启动一个 `internal/app` 实例，模式 `desktop`：
  - 数据目录 = `<仓库>/.lemon/data`；缓存目录 = 客户端缓存目录 `engines/<vault_id>/`；不监听端口（`http.Handler` 进程内调用）。
  - 存储引擎固定 SQLite；占用锁照 spec §3.5（同一仓库另一台机器 5 分钟内有心跳时 `ws.open_vault` 回 `vault_locked`，界面提示占用者主机名并提供「接管」）。
  - 附件存储换成仓库附件适配器（§6.5）。
  - 只有一个本机用户「我」（id 固定写在 `vault.json`，显示名取系统用户名，可在设置里改），自动登录；系统角色 admin；一个个人空间 = 仓库根。
- 仓库没有 `.lemon/data`（新建或打开一个普通 Markdown 文件夹）时自动初始化，然后从文件全量建立页面（§7.3）。`.lemon/data` 损坏或丢失时同样从文件重建（失去的只是评论、历史、白板内容、排序、智能体会话等只在 `.lemon` 里的东西，界面明确提示）。

### 7.2 投影：引擎 → 文件

- 引擎每次提交（外箱写入）后，投影器收到变更的表与行 id，把受影响的页面标记为脏：页面本身（标题、图标、正文块、属性）、它的文件位置（父级变化、改名 → 移动文件 / 文件夹）、引用它的页面（改名且 `update_links_on_rename` 开时）、所在数据库（结构、视图、行顺序 → `_database.json`）。
- 脏页面合并 300 ms 后写出：渲染增强 Markdown（§6.2、§6.3）→ 与磁盘上内容比较 → 不同才原子写。改名 / 移动用 `rename`，跨卷时复制后删除。
- 每个写出的文件在引擎本机表 `vault_files(path, page_id, kind, sha256, size, mtime_ns, written_at)` 里记一笔，用来区分「我们写的」与「外部改的」。
- 页面移进回收站：按 `delete_to` 处理文件。系统回收站：macOS 移进该卷的回收站（`~/.Trash` 或卷根 `.Trashes/<uid>`，重名加序号；核心不用 cgo，也不调用 Finder 自动化）、Windows 用 `SHFileOperationW`（`FOF_ALLOWUNDO`，经 `golang.org/x/sys/windows` 调用）、Linux 按 freedesktop 回收站规范写 `~/.local/share/Trash/{files,info}`。从回收站恢复页面时写回原路径（被占用则加「 (2)」）。

实现补充（模块 C）：

- 投影范围：本地仓库是仓库自己的个人空间 → 仓库根；托管后的仓库是目标空间（`target=page` 时是该页面下面）→ 仓库根；云端工作区的完整副本是每个可见空间 → 仓库根下以空间名命名的文件夹。范围外的页面不写文件。
- 页面文件写出后在本机表 `vault_bases` 记下对应的各块内容，作读回的合并基准（§7.3）。
- 编辑中每次写出时，距上一个版本超过 `file_recovery_minutes` 就存一版（reason = auto），每 10 分钟清理超过 `file_recovery_keep_days` 的自动版本（每页至少留 5 个）。

### 7.3 读回：文件 → 引擎

- 文件监视：macOS FSEvents、Windows ReadDirectoryChangesW、Linux inotify（`github.com/fsnotify/fsnotify` 足够，macOS 下它用 kqueue，大仓库改用 FSEvents 的纯 Go 实现或按目录轮询兜底），事件合并 500 ms；另外每次引擎打开和每 10 分钟做一次全量对账（比较 mtime + size，变了再算 sha256），兜底同步盘这类不发事件的改动。
- 判定外部改动：文件 sha256 ≠ `vault_files` 记录。处理：
  - 正文：增强 Markdown 解析（§6.3 路径链接解析成 id）→ 与引擎现有块按 spec §6「局部修改」的最长公共子序列对齐（`lnmd` 的 reconcile，块 id、评论标记、颜色无损保留）→ 以操作者 `external` 写入引擎。写入前先存一个历史版本（reason=external）。
  - front matter：标题、图标、属性等字段级更新。
  - 新文件：没有 `lemon-id` 或 id 未知 → 新建页面（位置由文件夹决定），`auto_write_id` 开时把生成的 id 写回文件 front matter（只改 front matter，不动正文字节）。
  - 删除：文件消失且 2 秒内没有同 `lemon-id` 的新文件出现 → 页面移进引擎回收站（不再动文件）；出现了 → 视为改名 / 移动。
  - `_database.json` 与行文件同理。
- 冲突：引擎有尚未写出的改动，同一文件又被外部改了 → 以外部文件为准读回（读回前引擎版本存历史 reason=conflict），界面在该页面顶部提示「磁盘上的文件被其他程序修改，已载入；之前的内容在历史版本里」。
- 同步盘的冲突副本（`笔记 (1).md`、`笔记-主机名.md`、`笔记.conflict.md` 等带重复 `lemon-id` 的文件）：不当新页面，列进「设置 → 仓库 → 同步盘冲突」，可逐个对比后合并或丢弃。

实现补充（模块 C）：

- macOS 不用 fsnotify（kqueue 每个文件占一个句柄，大仓库会耗尽），改为每 2 秒按 mtime + size 轮询对账；Linux / Windows 用 fsnotify，事件合并 500 ms。另外每 10 分钟全量对账。
- 读回带合并基准：以 `vault_bases` 里这个文件上次写出时的块内容为基准，带 `base_data` 三方合并，外部编辑与同时到达的同步改动都保留；文件里删掉的块只有引擎里内容与基准相同时才删除；合并结果与文件不同时随后写回文件。没有基准（缓存目录丢了）时以当前内容为基准。
- 冲突副本的判定：同一个 `lemon-id` 的另一个文件还在原处时，新文件记为冲突副本（不看文件名），列在 `vault.conflicts`；`take_theirs` 用副本内容覆盖原文件（原内容先存历史 reason=conflict）后读回，`discard` 按 `delete_to` 删除副本。
- 删除宽限期 2 秒：文件消失后在下一轮对账（宽限期过后自动再跑一次）仍不见、也没有同 `lemon-id` 的新文件出现，页面才进引擎回收站；文件再出现时页面自动恢复。
- 外部新建的文件带了未知的 `lemon-id` 时沿用这个 id 建页（换仓库、从别的仓库拷文件过来时链接不断）。
- 大仓库打开：再次打开时 `vault_files` 的 mtime + size 对得上的文件一律跳过，只重算变了的。第一次打开（或本机缓存丢了、换了机器）时文件都没有记录：Markdown 与文件夹照常读回，其他文件的 sha256 前台只现算 64 MB 以内，其余这样处理，`ws.open_vault` 不等它们：引擎数据里已有同名同大小附件的，先按它临时登记（mtime 记 0），页面链接直接对上，后台核对；对不上的留给后台登记。后台核对就是再做一次全量对账，之后正文里还留着 `lemon://unresolved/` 的页面重读一遍，读回时引擎里的未解析链接按当前索引重新解析（嵌入的图片占位按扩展名换成视频、音频或文件块）。关仓库时后台核对中止，下次打开接着做。实测：4.2 GB 的转换仓库本机缓存为空时 `vault.Open` 0.8 秒返回，后台核对 9 秒；缓存在时 `ws.open_vault` 约 0.2 秒，不重算任何文件。

### 7.4 页面历史与文件恢复

- 用引擎现有的 page_versions：编辑中每 `file_recovery_minutes` 自动存一版，保留 `file_recovery_keep_days` 天（覆盖 spec 里 10 分钟的默认值，仅桌面仓库）；外部改动、冲突、智能体检查点照常存。
- 界面：页面「…」→「历史版本」（同网页版），另有「设置 → 文件恢复」列出最近被删除或覆盖的文件快照。

### 7.5 搜索

- 用引擎现有的全文索引（search.db，trigram），加文件名、别名、标签、属性的索引；`search` 接口加 `mode: "titles"` 走快速切换用的模糊匹配（§13.5）。

### 7.6 智能体

- 本地仓库的智能体在引擎里跑（同服务端 agent loop、同一套工具）。模型供应商在「设置 → 智能体 → 模型」里配置（同网页版管理员的模型页，本机所有者就是管理员）；密钥用仓库 `config/secret.key` 加密存进 `.lemon/data`——**仓库可能在同步盘上，界面在填写密钥处明确提示**，并提供「密钥只存本机」选项（存客户端 `secrets/`，不进仓库）。默认只存本机。
- 智能体专用工具 `ui_open`、`render_check` 由核心转给界面（`ws.event` 里的 `agent.client_tool` 消息，界面执行后用 `api` 回报，同网页版）。`render_check` 由核心直接用公共引擎排版检查，不需要界面：本地仓库引擎经进程内实时连接发来的、云端工作区服务器经同步引擎实时连接发来的 `client_tool {tool: "render_check", args: {kind: mermaid|graphviz|chart, code}}` 由核心拦下，调 `render.mermaid` / `render.graphviz` / `render.chart`（chart 的 code 可以是图表块数据、`{kind, option}` 或 ECharts option），按 `client_tool_result {call_id, result: {ok, error?}}` 回报，不转给界面。
- 云端工作区的智能体直连服务器（用服务器配置的模型，§4.3）。

- 实现：`vault.secret.set {ws, api_key, local_only: 默认 true}`。只存本机时密钥存在客户端本机密钥库（键为 `<vault_id>/<供应商 id>`），仓库数据库里的密钥清空；`local_only: false` 时用仓库 `secret.key` 加密存进仓库（本机的那份删掉）。`vault.secret.get` 只回 `{has_key, local_only, enabled}`，从不返回密钥。界面在本地仓库里配置模型时用这一对方法，不用网页版的管理员接口。

### 7.7 本机 MCP

- 客户端设置里按工作区开关「本机 MCP」（默认关）。开启后核心在 `127.0.0.1` 上监听一个固定端口（默认 47310，被占用时顺延，记在设置里），路径 `/v/<vault_id>/mcp`，由对应引擎的 MCP 处理器服务（同 spec §9.6，工具完全相同）。
- 认证：每个仓库一个个人访问令牌（引擎原有 `api_tokens`，权限读写），界面显示一次并给出 Claude Code / Cursor / Codex 的配置片段（复制按钮）；可重置。不支持 OAuth（本机场景用令牌即可）。
- 只监听回环地址；校验 `Host` 头是 `127.0.0.1:<端口>` 或 `localhost:<端口>`（防 DNS 重绑定）；拒绝带 `Origin` 的浏览器请求。
- 云端工作区不开本机 MCP（直接用服务器的 MCP）。

- 实现：所有开了 MCP 的仓库共用一个监听端口（实际端口写在客户端设置 `mcp_ports.listen`）；`mcp.set {ws, enabled}` 第一次开启时发令牌并在返回里给出明文（只此一次），`mcp.reset_token` 撤销旧令牌发新令牌，`mcp.status` 不含令牌；返回里带 `snippets.claude_code / cursor / codex` 三段配置。开了 MCP 的仓库照样空闲 5 分钟关闭引擎，请求到来时按需打开。

### 7.8 导入

- 「导入 Obsidian 库」→ 选源文件夹 → 选新仓库位置（默认源文件夹旁边「<名字>（柠檬笔记）」）→ 核心用服务端 `importer` 的 Obsidian 逻辑（双链、嵌入、附件、属性、标签、Canvas 转白板）把内容建进新仓库的引擎，再由投影器写出文件。**源文件夹只读，不做任何修改。**
- 需要补充的 Obsidian 转换（服务端导入同样受益）：
  - `> [!type] 标题` 标注框（含 `+`/`-` 折叠）→ 标注框（type 映射到图标与颜色；带折叠的转「折叠块」里套标注框）；
  - `==高亮==` → 黄色高亮；`%%注释%%` → 去掉（单独成段的注释写进页面评论）；
  - front matter → 页面属性（§13.1），`cssclasses` 丢弃；数据库行的属性按数据库结构转换；
  - `.base`（Obsidian Bases）→ 数据库：`filters` 里 `note["base"] == link("X.base")` 这类按属性归属的条件识别为「哪些笔记是行」，`properties.*.displayName` 为属性名，`views` 转视图（table/cards → 表格/画廊）；无法识别的条件写进导入报告；
  - `![[笔记]]` 嵌入笔记 → 同步块引用不了外部页面时转「页面链接块」；`![[笔记#标题]]` 同；
  - 文件夹笔记（`X/X.md`）识别为文件夹 X 对应的页面；
  - 指向仓库外或不存在文件的链接保留为普通链接 / 未解析链接，写进报告；
  - 非笔记文件（压缩包、Office、PDF 等）原样复制进新仓库对应位置，作为散落文件（§6.6）。
- 导入完成后显示报告（页面数、数据库、附件、降级项列表），与服务端导入报告同结构。
- 也可以把 Obsidian 库、Notion 导出包、Markdown 文件夹、CSV 导入到已打开的工作区的某个页面下（`import.start`，走引擎现有导入任务，本地路径直接读）。

实现补充（模块 C，服务端网页导入同样生效）：

- 属性区用 YAML 解析成页面属性（tags / aliases / 数字 / 复选框 / 日期 / 列表 / 文本）；导入记账字段一律丢弃（报告 `prop_dropped`）：`cssclasses` / `cssclass`，以及迁移工具留下的来源记录 `notion-id`、`notion-url`、`notion-uuid`、`notion-created`、`notion-last-edited`、`evernote-guid`、`evernote-id`、`bear-id`、`roam-uid`、`logseq-id`（不分大小写，`_` 与 `-` 等价；名单在 `internal/importer/obsidian.go` 的 `droppedProps`）；`cover` / `banner` → 页面封面，`icon` → 图标；obsidian-importer 写的 `> [!notion-cover]` 封面标注框在已有封面时去掉。
- 可折叠标注框 → 折叠块（`+` 默认展开、`-` 默认收起，标题放在折叠块标题上）里套标注框；没有对应样式的类型报告 `callout_type`。单独成段的 `%%…%%` → 页面讨论（报告 `comment_to_discussion`）。
- 双链指向不存在的笔记或附件 → 未解析链接（报告 `link_unresolved` / `file_missing`）；指向库外 → 普通链接（`link_outside`）。文件名带点的笔记（「001.项目」）按笔记解析，扩展名不像真扩展名时不当附件。
- `.base`：`X/X.base` 且文件夹 X 没有自己的笔记时文件夹本身变成数据库，否则在 .base 所在文件夹里新建；行从原位置移到数据库下；没有一个能识别的条件时同文件夹的笔记是行。报告 `base_converted`（detail 是行数）、`base_filter_unsupported`、`base_property_unsupported`、`base_view_unsupported`。
- Obsidian 库里的 `.csv` 按散落文件原样导入（Notion 的数据库已由 obsidian-importer 转成 .base + 笔记；把数据表展开成成千上万个行文件不合适）。Markdown 文件夹与单独的 CSV 导入仍建数据库。
- 没被笔记引用的非笔记文件全部导入为散落文件（报告 `loose_files`，detail 是数量），不再报告「未引用、未导入」。本机导入（`import.start` / `import.obsidian_to_vault`）不受服务器上传大小上限限制。

## 8. 服务器数据源

### 8.1 添加与登录

- 「添加服务器」：填地址 → 选缓存模式（§8.2）→ 登录（账号口令 + 两步验证，照 Lemi §6）→ 列出可见空间 → 完成。
- 设备令牌：服务端新增设备令牌（`api_tokens` 加 `kind = "device"`，名称为「<主机名> 上的 Lemon Note」，权限读写，60 天未用过期，每次使用续期），存客户端 `secrets/`。在网页版「设置 → 登录设备」里可见可撤销；被撤销后客户端提示重新登录，外箱保留。
- 落地（模块 B）：客户端照网页版走 `POST /api/auth/login`（+ `POST /api/auth/mfa`）拿到会话，再 `POST /api/auth/device-token {name}`（要求已通过两步验证的会话）换设备令牌 `{token, id, name, expires_at, user}`，之后可以 `POST /api/auth/logout` 丢掉会话，全程用 `Authorization: Bearer <设备令牌>`。设备令牌等同网页会话：可建实时连接（`/api/ws`）、可调只限网页的操作（建空间、改账号、管理员接口等）；个人访问令牌仍不行。`GET /api/me/devices` 列出、`DELETE /api/me/devices/{id}` 撤销；`GET /api/me/sessions` 的返回同时带 `devices`；`GET /api/me/tokens` 不再列设备令牌。过期时间 = max(创建时间, 最近使用时间) + 60 天，使用时每小时续期一次。

### 8.2 缓存模式

| 模式 | 本机存什么 | 断网 |
|---|---|---|
| `full` 完整副本 | 用户选一个本机文件夹（`folder`），里面是该账号**全部可见空间**的完整内容，按 §6 的仓库格式投影成 Markdown 文件（每个空间一个顶层文件夹，名字 = 空间名）；副本引擎数据目录在 `<folder>/.lemon/data`；附件全部下载 | 全部可看可改 |
| `ondemand` 按需缓存 | 页面树、数据库结构与视图、用户列表全量；页面正文、数据库行、附件在打开时拉取并缓存；超过 `cache_limit_mb`（默认 2048，可设不限）时按最近使用淘汰正文与附件；副本引擎数据目录在客户端 `replicas/<ws>/` | 缓存过的可看可改；没缓存的显示「离线，未缓存」 |

- 两种模式的**离线改动都进副本引擎的外箱并持久化**（与引擎同一个事务，崩溃也不丢），恢复连接后按顺序补传；有外箱的页面永不被淘汰。
- 完整副本的文件夹同样可以被外部编辑器修改（§7.3 读回 → 进外箱 → 同步上去）。
- 换模式：`full` → `ondemand` 时停止投影，文件夹保留（用户可删）；`ondemand` → `full` 时后台下载全部并投影。

实现补充（模块 C）：

- 副本引擎的数据目录一律在客户端 `replicas/<ws>/data`（不论缓存模式；与上表「完整副本在 `<folder>/.lemon/data`」不同），换缓存模式只是关引擎后按新模式重开，不搬数据、不丢外箱；完整副本选的文件夹里只有投影出来的文件。
- 移动端（§19）的完整副本不投影成文件。

### 8.3 界面上的同步状态

- 侧栏工作区名旁边一个状态点：已同步（不显示）/ 同步中（转圈）/ 离线（灰色云朵带斜线，悬停显示「离线，N 项改动待上传」）/ 出错（红点，点开看原因）。
- 页面顶栏右侧显示协作者头像（在线且打开同一页面的人），点击头像跳到对方光标。
- 设置 → 工作区 → 同步：上次同步时间、待上传条数、服务器拒收的改动（§9.6）、「立即同步」「暂停同步」。

### 8.4 托管与取消托管

- 落地（模块 B，`client.Host`）：①目标为新空间时经 `POST /api/spaces` 建空间；②在本地把全部页面与附件的 `space_id` 改成目标空间，target=page 时顶层页面的上级改成目标页面；③工作库设为副本角色，全部行按上级在前的顺序（页面按深度，再数据库、视图、块、评论、附件、历史、书签、用户级设置）放进外箱；④启动同步引擎照常推送（附件先查缺失再续传上传）。进度存 `sync_state.host`，中途退出后再调 `Host` 跳过前三步接着推；完成前本地照常可编辑。服务器覆盖新行的 `created_by` 为托管账号；仓库原来的本机用户「我」与空间行不上传，托管完成后核心要把引擎的本机身份换成服务器用户（`Syncer.User()`）。`client.Unhost` 去掉副本角色并清空同步状态、外箱与未能同步列表，内容保留。
- 托管：本地仓库 → 选服务器工作区（没有就先添加）→ 选目标：新建共享空间（默认，名 = 仓库名）/ 已有空间根 / 某个页面下面 → 上传（§9.4，保留全部页面 id、块、数据库、评论、历史、附件）→ 完成后这个仓库就是该服务器工作区的「完整副本」（`vault.json.settings.remote` 记录绑定，工作区列表里合并成一个条目，仓库文件夹就是副本文件夹）。上传中途断开可续传；完成前本地照常可编辑。
- 取消托管：解除绑定，仓库变回纯本地（内容保留到最后一次同步的状态加本机外箱）；服务器上的内容不删（提示用户可去服务器删除）。

实现补充（模块 C）：

- 托管后仓库在工作区列表里仍是一个「本地仓库」条目，带服务器绑定（`vault.json settings.remote`：`server_ws`、`url`、`space_id`、`root_page_id`、`user_id`、`host_done`），同步状态照常显示；同一服务器账号的工作区条目保留（浏览账号里其他空间用）。托管后仓库引擎的本机身份换成服务器用户。
- 流程：`new_space` 时核心先在服务器上建空间；关仓库引擎 → 写绑定 → 重开（打开时调 `client.Host` 把全部内容放进外箱上传，进度 `ws.task`，完成后记 `host_done`，之后打开只 `client.Start`）。
- 取消托管：关引擎 → 专门打开一次：`client.Unhost`、把目标空间里的页面挪回仓库自己的空间（`root_page_id` 下的顶层页面上级清空）、清掉绑定 → 关掉按普通仓库重开。文件布局全程不变。
- 上传（第四轮修）：外箱按批（每批 ≤ 2000 条、约 6 MB）连续推到清空；每批里 files 行引用的附件内容先问服务器缺哪些，再 4 个并发上传（8 MB 分段、可续传，服务器按附件分别加锁，不再全局串行）。服务器明确不收的附件（超过管理员设置的上限 `max_upload_mb`，默认 1024 MB（1 GB；2026-12-03 由 200 MB 调大），回 413 `too_large`；内容与哈希不符）不重试：对应的 files 行转进「未能同步」（`sync.issues`，code 即服务器错误码），同一批其余照常推，不挡后面的外箱；网络、登录失效等错误整轮稍后重试。托管进度 `ws.task.progress` 为 `{phase, done, total, bytes, bytes_total}`：`done / total` 是已推的外箱条数，`bytes / bytes_total` 是附件内容已传 / 要传的字节数（大附件上传期间条数不动，每秒报一次字节数）。
  - 实测（本机测试服务器，同一进程）：生成库 600 页、300 个 1 MB 附件、6602 条变更，托管 9 秒；真实 4.2 GB 库（3850 条变更、365 个附件，最大 675 MB）服务器上限调到 1 GB 时托管 10 秒，进程常驻内存峰值约 300 MB（核心、服务器、测试同进程；附件全程流式，不整份读进内存）；旧默认 200 MB 上限下 8 个大附件转进「未能同步」，其余 1.7 GB 照常上传。
- 去重（同一份数据本机只存一份）：托管后仓库的同步引擎拉的是这个账号能看到的全部内容（服务器同步不按空间筛选），仓库引擎本身就是这个账号的完整副本，文件只投影托管的空间（或页面下面）。所以托管完成（`host_done`）后：
  - 托管完成（外箱清空）后，等仓库的同步引擎在这之后完整推拉一轮（`client.Syncer.WaitRound`：拉 → 推 → 拉都成功，这个账号的空间、成员、页面树都到位）才记下绑定；在此之前账号工作区照常用自己的副本，切换过程中的请求不会因为仓库引擎还不认识别的空间被拒。以前已完整同步并记下的绑定重开时保留。
  - 仓库条目记下 `host_server` / `host_user`；同一服务器工作区、同一账号的请求（`api`、`page.open`、`presence.send`、`ws.send`、`sync.*`、空间列表）一律交给仓库的引擎，云端工作区不再打开自己的副本；`ws.list` 里它的 `state` 取仓库引擎的状态。
  - 它原来的副本（`replicas/<ws>` 与引擎缓存）在外箱推完后删除；外箱没推完时由 §5.2 的后台推送打开自己的副本推完再删。完整副本选过的文件夹不删、之后不再更新（托管的空间在仓库文件夹里，其他空间在应用里浏览）。
  - 仓库文件夹不在（移动硬盘没插）或打不开时，临时退回用自己的副本。
  - 投影范围外的附件（其他空间、托管页面以外的）放本机缓存 `engines/<仓库 id>/outside-blobs/<sha256>`，不进仓库文件夹，也不随同步盘同步。

## 9. 同步协议（服务端新增）

### 9.1 总体

- 状态型复制：每个被同步的行都能独立合并（字段级最后写入者胜 + 块正文 CRDT，§10），合并满足交换律、结合律、幂等，所以推送 / 拉取的顺序、重复、中断都不影响最终结果。
- 服务器是协调者：客户端只和服务器同步（不点对点）；服务器做权限检查、给每个变化分配全局递增的同步序号 `sseq`。
- 网页版仍用 spec §5.3 的块操作接口（§9.7 扩展），不需要实现 CRDT。

### 9.2 字段时钟

- 被同步的表（§9.3）加一列 `clk`（TEXT，JSON 对象 `{字段名: HLC}`）。HLC 字符串 = `<13 位毫秒>.<4 位十六进制计数>.<副本 id>`，按字符串比较即按时间比较（副本 id 打破平局）。
- 每个引擎（服务器、每个客户端副本）有一个副本 id（10 位小写 base32 随机，存本机表 `meta`），一个混合逻辑时钟（收到更大的 HLC 时推进）。
- `store.Tx.Put` 写行时与旧行逐字段比较，变了的字段把 `clk[字段]` 设为当前 HLC；合并远端行时逐字段取 HLC 大者。删除 = 把 `deleted_at`（新增列，墓碑）设为 HLC 时间并记 `clk._del`；删除与修改并发时**修改胜**（`clk` 任一字段晚于 `_del` 即复活），保证不丢内容。墓碑 90 天后由服务器清理（客户端离线超过 90 天重新整体同步）。
- `blocks` 的 `data` 字段不按 HLC 合并，而是由 `crdt` 列（§10）合并后重新物化；`position`、`type`、`page_id` 照常按 HLC。

### 9.3 被同步的表与范围

| 表 | 方向 | 范围 |
|---|---|---|
| spaces、space_members | 下行 | 用户所在的空间 |
| pages | 双向 | 可读的空间里的页面 + 分享给我的页面及子孙 |
| blocks | 双向 | 上述页面的块（按需缓存模式只拉已缓存页面的） |
| databases、db_views | 双向 | 上述页面里的数据库 |
| comment_threads、comments | 双向 | 上述页面的评论 |
| files（元数据） | 双向 | 上述页面引用的附件；内容走 §9.4 的 blobs 接口 |
| page_versions | 双向（只追加） | 按需拉取（打开历史时），客户端离线时存的版本推上去 |
| favorites | 双向 | 自己的 |
| settings | 双向 | 空间级与自己的用户级（日记、模板等 §13 设置） |
| users（公开字段：id、名字、头像、颜色） | 下行 | 与我同空间的人 |
| page_shares | 下行 | 我能管理的页面（只用于显示分享状态） |

### 9.4 接口

| 接口 | 说明 |
|---|---|
| `POST /api/sync/hello` | `{replica, device_name, protocol: 1}` → `{server_replica, server_hlc, user, protocol, features}`。客户端用 `server_hlc` 推进自己的时钟 |
| `POST /api/sync/pull` | `{cursor, limit?, pages?: [id]}` → `{changes: [Change], cursor, more, reset?, revoked?: [{kind:"space"\|"page", id}]}`。`cursor` 为 0 或服务器认不出（日志被清）时回 `reset: true` 并从头给全量。`pages` 用于按需缓存模式拉指定页面的全部块与行 |
| `POST /api/sync/push` | `{changes: [Change]}`（每批最多 2000 条 / 8 MB）→ `{results: [{t, id, ok, code?, message?}], cursor}`。服务器逐条做权限检查后合并；接受的变化分配 `sseq`、写日志、广播 |
| `GET /api/sync/blobs/{sha256}` / `HEAD` / `PUT` | 附件内容（按内容寻址，可续传：`PUT` 支持 `Content-Range`）；`PUT` 时服务器校验 sha256 |
| `GET /api/sync/blobs/missing?sha=…&sha=…` | 返回服务器上缺的哈希 |
| WebSocket 新消息 | `{type:"sync.poke", cursor}`（有新变化，客户端去拉）；`{type:"crdt", page, block, delta}`（低延迟：块的 CRDT 增量直推给打开该页面的客户端）；`presence`（§9.5） |

Change：

```jsonc
{"t": "pages", "id": "01J…", "row": {字段: 值…}, "clk": {字段: HLC…}, "sseq": 123}          // 行（push 时只带变了的字段）
{"t": "blocks", "id": "…", "row": {"page_id":…, "position":…, "type":…}, "clk": {…}, "crdt": "<base64 增量>"}
{"t": "pages", "id": "…", "del": "HLC"}                                                   // 墓碑
```

- 服务器端实现：新包 `internal/sync`；本机表 `sync_log(sseq, t, id, space_id, page_id)`（不进日志，丢了就让客户端 `reset`）；拉取按 `sseq` 取该用户可见范围内变化过的行的**当前状态**（同一行多次变化只给一次）。
- 权限：推送的每条变化按「该行所在页面的实际角色」检查（spec §7）：写正文、属性需要 editor 及以上；评论需要 commenter；新建页面需要父页面的 editor；不允许改 `created_by` 等系统字段（服务器覆盖）。
- 新建行用客户端生成的 ULID；与服务器上别的空间里的 id 冲突时拒收（`code: "id_conflict"`，客户端换 id 重写引用后重推）。
- 托管上传（§8.4）就是一次大推送：先 `blobs/missing` → 上传附件 → 按父子顺序分批推送全部行 → 最后推根页面的父级改动把整棵树挂到目标位置。

### 9.4.1 接口落地细节（模块 B）

- **游标是不透明字符串**（不是数字）：增量为 `"<纪元>.<sseq>"`，整体重新同步进行中为 `"<纪元>.r.<起点>.<表序号>.<上一个 id>"`。客户端原样保存、原样带回；空串或认不出时服务器从头整体同步（`reset: true`）。纪元存服务器本机 `meta.sync_epoch`：工作库重建（`sync_log` 丢了）时纪元自动变，所有客户端整体重新同步；墓碑清理后游标早于 `meta.sync_floor` 的客户端也整体重新同步。`sseq` 就是服务器提交的日志序号（同一事务分配，提交顺序 = 序号顺序，并发写入不会漏拉）。
- `pull` 请求另有：`mode: "full"|"ondemand"`、`cached: [页面 id]`（按需缓存模式下已缓存的页面，只给这些页面的块、评论、附件元数据与数据库行；页面树、数据库结构与视图、用户、空间、设置、书签总是全给）、`scope: {spaces, pages}`（客户端现有的范围，服务器据此算出 `revoked`，无状态）、`rows: [{t, id}]`（取指定行的当前状态，推送被拒收后用服务器版本原样覆盖本地；返回 `changes` 与 `missing`）。`pages` 与 `rows` 请求只给内容、游标原样返回。响应另有 `scope`（当前可见范围：所在空间 + 分享给我且我不在其空间里的根页面）与 `server_hlc`。整体重新同步按表扫描（用户、空间、成员、设置、页面、数据库、视图、分享、书签、块、评论、附件），扫完从起点 `sseq` 接着走增量。
- `pull` 不下发 `page_versions`（历史按需走 `GET /api/pages/{id}/versions`）；`users` 只下发 id、用户名、显示名、头像、状态、角色、时间（自己的另含语言）；`page_shares` 去掉口令哈希，不能管理该页面的人只看到分享给自己的那条、且没有公开链接令牌；`settings` 只下发 `user:<我>:*` 与可见空间的 `space:<空间>:*`，`system` 不下发也不接受推送。
- `push` 每条变化带**整行**（不只变了的字段；字段时钟决定谁胜，多带的字段幂等）。结果码：`id_conflict`（服务器上已有同 id、你对它所在位置没有任何权限的行）、`forbidden`、`read_only`（只下行的表）、`invalid`（字段类型不对、CRDT 数据坏了）、`deleted`（服务器墓碑晚于这次修改，删除胜）、`parent_missing` / `blob_missing`（上级页面或附件内容还没到，客户端重试几次后才转为拒收）。数据库错误（例如 MySQL 死锁）整批回滚重试，不当成拒收。系统字段：新建行的 `created_by`、页面与块的 `updated_by` 由服务器改成推送者，改了值就记服务器的时钟，客户端拉回时收敛。远端删除早于服务器上的修改时（修改胜）服务器重写一次该行，让发起删除的客户端拉回它。
- 附件：`HEAD /api/sync/blobs/{sha}` 已有回 200，没有回 404 并带 `X-Upload-Offset`（已收到的字节数）；`PUT` 可带 `Content-Range: bytes 起-止/总` 分段续传，位置对不上回 409 `offset_mismatch`（`extra.offset`）；收齐后按内容入库并校验哈希。下载 `GET` 支持 `Range`，要求能读到引用该内容的某个附件。缺失查询另支持 `POST /api/sync/blobs/missing {sha: [...]}`（列表长时用）。
- 实时连接：客户端同步引擎连上 `/api/ws` 后发 `{type:"sync.sub"}` 才收 `sync.poke`（`{cursor}`，只发给能看到这次提交里至少一行的连接）与 `crdt`（`{page, block, delta, seq}`，`delta` 是该块合并后的整份 CRDT（base64），只发给订阅了该页面、且不是这次提交发起者的同步连接；客户端只合并本地已有的块，新块等拉取）。推送请求带 `X-Lemon-Conn: <本连接 id>`。
- 只下行 / 双向以外的同步内部表：`sync_tombstones`（墓碑，进日志）、`sync_dirty`（副本外箱，进日志）、`sync_state`（游标、绑定、托管进度，进日志）、`sync_issues`（未能同步，进日志）、`sync_log`（服务器本机）、`sync_cache`（按需缓存的使用记录，本机）。
- **墓碑不加 `deleted_at` 列**（与 §9.2 原文不同）：`comments`、`files`、`spaces` 已经有同名列且含义不同（软删除、待回收），而且所有查询都要改过滤条件。改为删除时把旧行（含 clk、crdt）与删除时钟写进 `sync_tombstones`（键 `表:id`），行照常物理删除；远端修改的任一字段时钟晚于删除时钟时用墓碑里的旧行复活再合并。
- 字段时钟压缩：新建行只记 `{"*": HLC}`，之后改动的字段单独记；读某字段时没有单独记录就取 `*`。没有 clk 的旧数据所有字段时钟为空串（任何改动都胜）。
- 一轮同步顺序：hello（首次或断线后）→ 拉 → 推 → 再拉（先拉让收回的范围先处理，再拉取回服务器合并与覆盖后的结果）。
- 行锁：读出来要改写的行（合并字段时钟、CRDT，块操作接口读页面与块）在 MySQL / PostgreSQL 上用 `SELECT … FOR UPDATE`，并发推送不会互相覆盖合并结果。

### 9.5 在线状态与光标

- 客户端（核心 / 网页版）打开页面时经 WebSocket 发 `{type:"presence", page, state: {block, anchor, head, color, name}}`，服务器转发给同页面的其他连接（不落库，30 秒无更新视为离开）。`anchor` / `head` 是「块 id + 该块物化文本里的 UTF-16 偏移」；核心收到后用 CRDT 元素 id 换算成本地偏移（对方的改动还没到时按最近元素修正），网页版按偏移直接用。
- 界面在对方光标处画 2 px 竖线与名字小标签（对方颜色），选区画淡色底；页面顶栏头像列表。
- 落地：客户端发 `{type:"presence", data:{page, state}}`（`state` 为 null 表示离开），连接要先 `{type:"sub", channel:"page:<id>"}`。服务器转发 `{type:"presence", data:{page, conn, user:{id, name, username, avatar}, state}}` 给订阅了该页面的其他连接；某连接第一次报某页面时服务器回它一条 `{type:"presence.list", data:{page, peers:[{conn, user, state}]}}`；连接断开、30 秒没更新、换页面时服务器代发 `state: null`。单条消息上限 8 KB。

### 9.6 拒收与恢复

- 服务器拒收的变化（权限收回、页面被别人永久删除、id 冲突以外的校验失败）：客户端把它从外箱移到「未能同步」列表（本机表 `sync_issues`，保存原始改动），**不丢弃**。界面在同步状态里提示数量，逐条可：重试 / 另存为本地页面副本（放进「未能同步的内容」页面）/ 丢弃（二次确认）。
- 空间访问权被收回：拉取时 `revoked` → 副本删除该空间的数据前，先把该空间里外箱未推的改动按上一条另存，再删。
- 落地：`sync_issues` 保存整行（与 Change 同结构，块含 CRDT），之后与本地行无关（本地行已用服务器版本覆盖或已删除）。重试 = 把保存的内容作为一次新的本地改动写回（新时钟，推送时胜出）；另存 = 在个人空间根下的「未能同步的内容」页面里建一个子页面放内容；丢弃 = 删掉记录。只改了记账字段（`updated_at`、`updated_by`、`content_rev`、`version`）的拒收、以及历史版本的拒收不进列表（外箱记录每行本地改过哪些字段）。远端删除晚于本地未推的修改时（删除胜）本地内容同样先进列表（`deleted_remotely`）再删。

### 9.7 网页版与块操作接口的扩展

- `POST /api/pages/{id}/ops` 的 `put` 操作新增可选字段 `base_seq`（客户端上次拿到的该块 `seq`）；服务器：块有 CRDT 时，把 CRDT 物化到 `base_seq` 时刻的内容作为基准，与提交的 `data` 做差异，生成 CRDT 操作应用到当前状态（§10.5），返回合并后的 `data` 与新 `seq`。**不再有「后写者胜」覆盖**，`conflict` 只在结构性冲突（例如块已被删除又重建）时出现。
- 没带 `base_seq` 的旧客户端：按「当前内容为基准」处理（等同旧行为，但不会覆盖别人已经合并进来的字）。
- `GET /api/pages/{id}` 的块带 `seq`；WebSocket `blocks` 消息带合并后的 `data` 与 `seq`。
- 智能体与 MCP 的整块写入（`ReplaceBlocksTx`）同样走「物化当前 → 差异 → CRDT 操作」，所以用户打字与智能体改同一段时都保留。
- 落地（模块 B）：
  - `put` 另可带 `base_data`（客户端当时看到的块内容）：服务器做三方合并（「base_data → 提交」的改动应用到当前状态），优先于 `base_seq`。块还没有 CRDT 时网页版带它；**副本引擎上（核心）只能用 `base_data` 或 ApplyText**——副本里本地未推的内容没有服务器序号，`base_seq` 在副本上被忽略（按当前内容为基准）。
  - `base_seq` ≤ 0 而块已有 CRDT：按 1 处理（旧数据生成的初始内容都是 1 号）。
  - 结果 `results[i]` 带 `seq`；合并后的内容与提交的不同时另带 `data`。块有 CRDT 时不再存「冲突」历史版本，`conflict` 只在块被删除后又按旧版本提交（重建）时为真。
  - 块的 CRDT 维护在存储层（`store.Tx.Put`）：新建块用 `crdt.New()` + `ApplyJSON`（元素归属本引擎副本 id）；已有块正文变了而调用方没给新 CRDT 时，从当前 CRDT（没有时 `FromPM(旧 data)`）做 `ApplyJSON`；服务器上 CRDT 有未编号内容时分配序号 `max(旧 seq + 1, 文档最大序号 + 1)`。`blocks.seq` 就是该块 CRDT 的最大服务器序号（每块各自递增）。合并远端 CRDT 起源不同（`ErrEpoch`）时以服务器的文档为准，用 `Rebase` 把另一方的改动迁移过去。
  - 墓碑回收：服务器每周检查编码后超过 64 KB、存在超过 90 天、墓碑超过 2 万的块，`crdt.Compact` 成新纪元写回；客户端合并时遇到纪元变化按上一条迁移本地未推的改动。

## 10. CRDT（`internal/crdt`，服务端与核心共用）

### 10.1 粒度

- 页面的顶层块列表：块的存在、顺序（分数索引 `position`）、类型按 §9.2 字段 HLC 合并。拆块（回车）、合并（退格）是「改旧块文本 + 新建 / 删除块」两个独立变化。
- 每个顶层块内部是一个「块文档」CRDT：
  - **序列**：RGA 式序列，元素 id = `(lamport, 副本 id)`，每个元素记左侧来源 `origin`；同一来源的并发插入按 id 从大到小排（同一人连续输入的字永远连在一起，不交错）。元素种类：
    - `ch` 一个 Unicode 码点；
    - `inl` 行内节点（mention、mathInline、hardBreak），属性插入后不可变（改 = 删 + 插）；
    - `mk` 段落标记：每个文本块（paragraph、heading、codeBlock、toggleTitle、表格单元格里的段落、列表项里的段落…）和每个块内原子节点（分栏里的图片、横线等）在序列里以一个标记元素开头，标记带 LWW 寄存器 `{type, attrs, path}`；`path` 是祖先容器 key 的数组。
  - **容器表**：`containers: {key: {type, attrs(逐键 LWW)}}`，表示 bulletList、listItem、taskItem(checked)、table / tableRow / tableCell(colspan…)、columns / column(width)、callout、blockquote、toggle(open)、toggleBody、syncedBlock 等中间容器。
  - **根寄存器**：顶层节点的 `type` 与 `attrs`（逐键 LWW）。
  - **格式操作**（Peritext 式）：`{id, type, attrs|null, start:{elem, side}, end:{elem, side}}`，`null` 表示去掉该格式。每个字符每种格式（评论标记按 `comment:<threadId>` 各算一种）取覆盖它的 id 最大的操作。加粗、斜体、删除线、下划线、行内代码、颜色、高亮、上下标在范围末尾**向后扩展**（在范围末尾继续输入沿用格式）；链接、评论不扩展。
  - **文本型属性**：codeBlock 正文、mermaid / graphviz 的 `code`、mathBlock 的 `latex` 都是序列文本（字符级合并）。
  - **结构型数据**：白板 `data` 按元素 id 存 LWW（以 Excalidraw 的 `version`、`versionNonce` 为序，再以 HLC 兜底），`appState` 逐键 LWW，`files` 按 id 合并；思维导图 `data` 按节点 id 存 `{parent, position(分数索引), text, style, note, collapsed}` 逐字段 LWW，物化时组树（父节点被删则子节点挂到根下，不丢）；chart `data` 整体 LWW；其他原子块属性逐键 LWW。
- 每个元素、格式操作、寄存器写入都带服务器序号 `s`（到达服务器时分配，客户端未上传的为 0），用于 §9.7 的「物化到某个时刻」。删除记录 `del_s`。
- 实现说明（模块 A 的决定，细节见 `internal/crdt/FORMAT.md`）：
  - **path 改为父指针**：标记的 `path` 只存直接父容器（长度 0 或 1），容器表每项增加 `p`（它自己的父容器）。存完整祖先数组时，两人并发缩进相邻两项会把嵌套拆散（后一项的数组里还是前一项的旧位置）；父指针下缩进只改被缩进那一项的父指针，子项跟着走。容器父指针成环时，环里最后改父指针的那个挂到根。
  - 一次本地编辑的全部寄存器写入共用一个写入 id；文本类叶子之间、原子叶子同类型之间在差异里视为同一个标记（转换类型只改寄存器，不删插标记）。
  - 白板元素同 `version` 时 `versionNonce` 大者胜；新内容里不见了的元素写一份 `isDeleted: true`、`version + 1` 的副本（物化时不输出已删除元素），所以别人以更高版本修改的元素会复活。思维导图节点的删除标记只有晚于该节点其他字段的写入才生效（修改胜）。
  - 已知的 RGA 固有现象：一人在叶子末尾打字、另一人同时在同一位置回车拆出新叶子并继续输入时，若前者 id 较小，他的字会排到新叶子末尾。不丢字，结果确定。

### 10.2 物化

- `Materialize(doc) → ProseMirror JSON`（spec §5.2 的节点）：按序列顺序遍历标记与字符，按 `path` 把文本块放进容器，按容器表补全容器属性，最后做**确定性规范化**：listItem 第一个子节点必须是 paragraph（缺则补空段落）；表格每行补齐单元格；空容器删除；根是文本块时只取第一个标记的内容，其余标记的文字并进来（防止并发拆分造成的结构错误）……规则要穷举并有测试。任何输入都必须得到合法文档，**任何字符都不能在物化时被丢掉**。
- `MaterializeAt(doc, s)`：只看 `s` 及以前的元素与操作（删除也只认 `del_s ≤ s` 的），给 §9.7 用。
- 规范化规则穷举为 R1–R23（`internal/crdt/FORMAT.md` §3，每条都有测试）。其中「根是原子块却出现了字」（例如一人把空段落换成图片、另一人同时在里面打字）无法在一个节点里同时保留两者，规则是**根退化为两栏 columns**：第一栏放原根节点，第二栏放其余内容（columns 至少两栏是网页版 schema 的要求）。表格单元格按网页版 TipTap 实际的 `block+` 处理（不强制只放段落）。

### 10.3 本地编辑

- `ApplyText(doc, leafPath, from, to, text, marks)`：在第 N 个文本块的 UTF-16 偏移区间做替换（核心收到原生界面细粒度输入时用，最能保留意图）。Go 接口拆成 `ApplyText`（新字格式按锚点扩展规则）与 `ApplyTextMarks`（显式给出新字格式），叶子用 §10.6 的叶子编号。
- `ApplyJSON(doc, newPM)`：把整块新内容与当前物化结果展平成元素签名序列做 Myers 差异，生成插入、删除、格式、寄存器、容器操作（用于编辑命令、粘贴、智能体与网页版的整块提交）。差异必须是最小的：只改了一个字就只产生一个插入。
- 每次本地编辑产生一个增量（新元素、新删除、新格式、新寄存器值），用于推送与 WebSocket 直推。

### 10.4 编码与合并

- `Merge(a, b)`、`ApplyDelta(doc, delta)` 幂等、可交换。编码：紧凑二进制（变长整数、字符串表、连续字符合并为段），外层 zstd，存 `blocks.crdt`（base64 TEXT）。增量同格式。
- 块里没有 `crdt` 的旧数据：第一次被编辑时由服务器（或核心）从 `data` 生成初始 CRDT（所有元素归属副本 `0000000000`、`s = 1`）。生成规则确定性，不同节点各自生成的结果完全一致（这样离线的两端都从旧数据起步也能合并）。
- 墓碑回收：块里墓碑超过 2 万且最早的删除已超过 90 天时，服务器重新生成该块的 CRDT（新纪元），客户端拉到纪元变化时用「物化 → 差异」把本地未推的改动迁移到新纪元上。
- 实现说明：初始 CRDT 的服务器序号为 1；`Compact` 的新纪元所有内容序号为原文档的 `MaxSeq`，确定性生成。文档与增量头部带「纪元 + 起源指纹」（FromPM / Compact 生成时对内容取指纹），两端各自 FromPM 的数据不同、或纪元不同时 `ApplyDelta` 返回 `ErrEpoch` 而不是把错位的增量合进去；这时以服务器的整份 CRDT 为准，用 `Rebase`（以本地已同步部分为共同基准，在临时 CRDT 里三方合并后对新纪元做一次 ApplyJSON）迁移本地改动。客户端新建的块用 `New()` + `ApplyJSON`（增量可推送），不用 FromPM。`Stats.MinDelSeq` 给出最早删除的序号，服务器据 `sync_log` 换算时间判断 90 天。

### 10.5 测试要求

- 随机并发测试：3–5 个副本对同一块随机做插入、删除、格式、拆分合并、属性修改，随机顺序交换增量，最终物化结果必须一致且合法；每次至少 10 万轮（`go test -run Fuzz` 可选更多）。
- 意图测试向量（`internal/crdt/testdata/*.json`）：并发在同一位置输入、一方删除段落另一方在里面打字（打的字保留）、一方加粗另一方在末尾输入、列表并发缩进、表格并发加行等，各给出确定的期望结果。
- 差异最小性测试：随机编辑后 `ApplyJSON` 产生的元素数量 = 真实插入字数。
- 性能：1 万字的块，单次本地按键 < 0.2 ms；合并 1000 个增量 < 50 ms；编码后大小不超过物化 JSON 的 3 倍（不含墓碑时）。

### 10.6 Go 接口（`internal/crdt`）

```go
type ReplicaID string                     // 10 位小写 base32；GenesisReplica = "0000000000"
func NewReplicaID() ReplicaID
type Clock struct{ Lamport uint64 }       // 文档内 lamport，Doc 自己维护
type Delta []byte                         // 编码后的增量；len == 0 表示没有变化
type Anchor struct{ Elem string `json:"e"`; After bool `json:"a,omitempty"` } // 元素 id "<lamport>.<副本>" + 侧
type Stats struct{ Elements, Visible, Tombstones, Formats, Registers, Pending, Bytes int; MinDelSeq, MaxSeq, Epoch uint64 }
var ErrEpoch error                        // 增量与文档纪元 / 起源不一致

func New() *Doc                                           // 空文档（新建块用：New + ApplyJSON，增量可推送）
func FromPM(pm json.RawMessage) (*Doc, error)             // 旧数据确定性生成（§10.4），全部 s = 1
func Decode(b []byte) (*Doc, error)                       // 也接受 DeltaSince(0) 的输出
func (d *Doc) Encode() []byte
func (d *Doc) Materialize() (json.RawMessage, error)
func (d *Doc) MaterializeAt(s uint64) (json.RawMessage, error)
func (d *Doc) ApplyJSON(rep ReplicaID, pm json.RawMessage) (Delta, error)
func (d *Doc) ApplyJSONAt(rep ReplicaID, base uint64, pm json.RawMessage) (Delta, error) // §9.7 三方合并
func (d *Doc) ApplyText(rep ReplicaID, leaf, from, to int, text string) (Delta, error)
func (d *Doc) ApplyTextMarks(rep ReplicaID, leaf, from, to int, text string, marks json.RawMessage) (Delta, error)
func (d *Doc) ApplyDelta(delta Delta) error               // 幂等、可交换
func (d *Doc) Merge(o *Doc) error
func (d *Doc) DeltaSince(s uint64) Delta                  // s 之后（含未编号）的全部内容；s = 0 全部
func (d *Doc) PendingDelta() Delta                        // 未编号的全部内容
func (d *Doc) AssignSeq(next func() uint64)               // 每次最多调用一次 next，同批共用一个序号
func (d *Doc) MaxSeq() uint64
func (d *Doc) Clock() Clock
func (d *Doc) Epoch() uint64
func (d *Doc) Genesis() uint64                            // 起源指纹，只有指纹相同的文档之间能交换增量
func (d *Doc) AnchorAt(leaf, offset int) Anchor
func (d *Doc) Resolve(a Anchor) (leaf, offset int)        // 元素未到达时 (-1, -1)
func (d *Doc) Stats() Stats
func (d *Doc) Clone() *Doc
func Compact(d *Doc) (*Doc, error)                        // 新纪元，确定性
func Rebase(old, fresh *Doc, rep ReplicaID) (Delta, error) // 纪元变化时迁移本地未推改动
func TextLeaves(pm json.RawMessage) ([][]int, error)      // §10.3 叶子编号对应的子节点路径
```

- Doc 不是并发安全的，调用方加锁。
- **叶子编号**（ApplyText、AnchorAt、editcore 的 Selection.leaf 共用）：物化结果里 paragraph、heading、toggleTitle、codeBlock（以及内容是行内节点的未知类型）按文档顺序编号；根本身是文本块时它就是 0 号。mermaid / graphviz / mathBlock 的文本属性不计入。行内节点（mention、mathInline、hardBreak）各占 1 个 UTF-16 单位。
- `AssignSeq` 每批只调用一次 `next()`，同一批（一次推送）的全部内容共用一个序号；网页版的 `base_seq` 用块的 `MaxSeq()`。`DeltaSince(s)` 也包含尚未编号的内容。
- 性能实测（Apple M2 Max）见模块 A 汇报；编码格式见 `internal/crdt/FORMAT.md` §2。
- **新建块**用 `New()` 再 `ApplyJSON`（得到可推送的增量）；**旧数据**（没有 crdt 列）两端各自 `FromPM(data)`，起源指纹相同才能交换增量，不同则 ApplyDelta 返回 ErrEpoch，此时以服务器的整份 CRDT 为准再用 Rebase 迁移本地改动。

## 11. 编辑语义（`internal/editcore`，核心提供，三端共用）

原生界面自己处理「在一个文本块里打字、选择、输入法」，其余所有编辑行为由核心的纯函数决定，三端行为因此完全一致。行为基准是网页版编辑器（`lemon-note-console/src/components/editor/`，TipTap 3）与 Notion，两者不一致处的取舍见 §11.8。实现：`lemon-note-service/internal/editcore`，`editcore.Methods()` 返回下列 RPC 方法（签名 `func(ctx, json.RawMessage) (any, error)`，错误是 `*editcore.Error`，`RPCCode()` 为 `bad_request` / `internal` / `canceled`），由核心注入方法表。

### 11.1 `edit.apply`

请求：

```jsonc
{
  "blocks": [顶层块 JSON…],     // 一段在页面里连续的顶层块（通常就是选区所在的块；块选择时是选中的块，拖动时是从源到目标的整段）
  "before": 顶层块?,            // 紧挨着 blocks 的上一块：页面里有就必须带（退格合并、缩进、上移要用）
  "after": 顶层块?,             // 紧挨着 blocks 的下一块：页面里有就必须带（Delete 合并、下移要用）
  "sel": Selection,
  "cmd": "split", "args": {…},  // 命令与参数（§11.2）
  "marks": [Mark]?,             // 界面当前的「继续输入标记」（按了 Cmd+B 还没打字等），input / split / soft_break / replace_text 优先用它
  "new_ids": ["…"]?,            // 预先给定的新块 id（测试向量用，保证结果确定）；用完或缺省时用 ULID
  "lang": "zh-CN" | "en"        // 只影响插入的默认文字（Mermaid 示例）
}
```

返回：

```jsonc
{
  "blocks": [顶层块…],          // 整体替换窗口 before + blocks + after（含没变化的块，按新顺序）
  "changed": ["id"…],           // blocks 里内容变化或新建的块（只需要对这些发 put）；顺序变化由界面比较 id 序列得出（同网页版 blockSync 的 LIS 做法）
  "removed": ["id"…],           // 窗口里被删掉的块（发 del）
  "sel": Selection,             // 新选区
  "marks": [Mark]?,             // 出现时：光标处继续输入应使用的标记（[] 表示清空）；不出现时界面按默认规则（继承前一个字符，链接与评论不延续）
  "rule": "heading"?,           // input 触发的快捷输入规则名（heading / bullet_list / ordered_list / task_list / blockquote / toggle / code_block / math_block / divider / bold / italic / strike / code / inline_math / autolink；paste 加链接时为 link）
  "side_effects": [SideEffect]?, // §11.3
  "clipboard": Clipboard?,      // cut 的结果（§11.5 edit.copy 同结构）
  "noop": true?                 // 命令在此处不适用（内容与选区都没变），界面可交给系统默认行为（例如列表第一项按 Tab）
}
```

Selection（偏移一律 UTF-16）：

| 形式 | 含义 |
|---|---|
| `{kind:"text", block, leaf, anchor, head}` | 文本选区，只在一个文本叶子里（跨块拖选由界面转成块选择，§14.5） |
| `{kind:"node", block, path}` | 选中一个原子块（图片、分隔线、公式块、嵌套在分栏里的原子块……）。`path` 是它在顶层块里的子节点下标路径，顶层块本身是原子块时为 `[]` |
| `{kind:"blocks", ids:[…]}` | 块选择（顶层块，按页面顺序）。表格、分栏等非叶子整体被选中时也用它 |

- **叶子编号**：`leaf` 就是 §10.6 的 CRDT 叶子编号——paragraph、heading、toggleTitle、codeBlock 按文档顺序（先序）编号，顶层块本身是文本块时为 0，收起的折叠块里的照样计数，原子块不编号（用 node 选区的 `path` 定位）。核心把界面的细粒度输入直接交给 `crdt.ApplyText(leaf, from, to)`，所以两边必须一致：测试里用 `crdt.TextLeaves` 逐块核对，并把同一选区分别交给 `crdt.ApplyText` 与 `replace_text` 比较结果。`edit.leaves`（§11.5）给出展开结果，三端不必自己数。
- **偏移模型**：文本按 UTF-16 计；行内原子（hardBreak、mention、mathInline）各占 1 个单位（原生文本视图里分别是换行符 / U+FFFC 附件）；代码块里的换行是 `\n`。落在代理对中间的偏移向前取整。
- **单元**：命令以「单元」为粒度做缩进、移动、转换、复制、删除——列表项的第一个段落属于列表项，折叠标题属于折叠块，其余叶子就是它自己。
- **id**：新建的块（含嵌套的、网页版 UniqueID 要求带 id 的类型）都分配 id；**顶层块转换类型、被拆成只剩自身内容、被包进容器时沿用原顶层 id**（块链接 `lemon://page/<id>#<块id>` 与评论锚点不断，CRDT 也只是改类型而不是删了再建）；拆块时原块保留 id、新块是后半；复制、粘贴出来的块一律换新 id。
- **结果一定是合法块**：命令后对改动过的块做确定性规范化（规则写在 `normalize.go` 开头，与 §10.2 物化规范化一致），可用 `editcore.Validate` 自检；测试与随机命令测试都对每个结果校验。
- 属性输出紧凑：只写有意义的属性（缺省值不写）。网页版比较块是否变化时应忽略值为 null / 缺省的属性（§15，模块 E），否则会把原生端建的块整体重写一遍。

### 11.2 命令

| cmd | args | 行为（容器里的规则见各命令说明；完整用例见测试向量） |
|---|---|---|
| `split` | — | 回车。段落中间拆开（新块继承颜色、对齐与输入标记）；行首在上方插空块、光标留原块；标题末尾产生段落、中间拆成两个标题；列表项拆成两项（光标后的文字与原项子块归新项，待办新项未勾选）；空项回车：嵌套的取消缩进、顶层的退出列表（列表在此拆开）；代码块里插 `\n`，末尾已有两个空行时退出代码块；整行 ` ```语言 ` / `$$` 转代码块 / 公式块；展开的折叠标题：光标后文字成为内容第一块，收起的：后面新建折叠块，空折叠块：变回段落；表格单元格里插软换行；引用 / 标注框 / 折叠内容 / 同步块 / 列表项里最后一个空段落（且容器不止一块）：移出容器（连按两次回车退出）；选中原子块：下面新建段落；回车前的网址自动加链接 |
| `soft_break` | — | Shift+回车：hardBreak（代码块里 `\n`） |
| `backspace` | — | 有选中：删除；不在行首：删除前一个字形簇（表情、旗帜、ZWJ 序列、组合符整体删）；行首：空代码块变段落（非空不动）→ 标题变段落 → 折叠标题处拆掉折叠块 → 列表项变段落（列表拆开）→ 引用 / 标注框第一块移出容器 → 分栏列、单元格、同步块原件的开头不动（这三种容器是合并边界，退格 / 删除不跨出它们）→ 其余与前一个**可见**叶子合并（收起的折叠块只看标题；前面是原子块 / 表格 / 分栏时选中它，当前是空段落则先删掉）；节点选区、块选择：删除 |
| `delete` | — | 向后删除，与退格对称：行尾把下一个可见叶子并进来（下一个是折叠标题先拆掉折叠块；下一个列表项带子列表时子项提到外层） |
| `indent` | `{unit?}` | Tab：列表项进上一项子列表（第一项 noop）；非列表块成为上一块的子块（上一块是列表→进最后一项，折叠块→进内容并展开，引用 / 标注框 / 同步块原件→追加；否则 noop）；单元格→下一格全选（最后一格加一行）；代码块→插入 `unit`（缺省 `\t`），选中多行时每行加缩进；块选择逐块 |
| `outdent` | `{unit?}` | Shift+Tab：嵌套项移到外层（后面的兄弟项成为它的子项），顶层项变段落（同网页版 liftListItem）；折叠内容 / 同步块里的块移到容器后；引用 / 标注框中间的块移出并把容器拆成两段；列表项里的子块移到列表后（列表拆开）；单元格→上一格；代码块→去掉行首一个 `\t` 或最多 4 个空格 |
| `input` | `{text, rules?:true}` | 输入文字（替换选中）后做快捷输入：行首 `#`/`##`/`###`、`-`/`*`/`+`、`1.`（起始编号）、`[]`/`[ ]`/`[x]`、`>`、`"`、`>>`、```` ```语言 ````、`$$` + 空格，`---` / `___ ` / `*** `（分隔线插在上面）；行内闭合 `**x**` `__x__` `*x*` `_x_` `~~x~~` `~x~` `` `x` `` `$x$`（开头定界符前须是行首或空白）；空格前的网址自动链接。列表项第一行、单元格里不做块规则；挨着行内代码、代码块里不做任何规则。新列表与紧邻的同类型列表合并 |
| `replace_text` | `{from?, to?, text, marks?}` | 替换文字，不触发规则（界面不经 CRDT 时把本地输入同步进块 JSON） |
| `select_all` | — | Cmd/Ctrl+A：先选中整个叶子，已全选时变成块选择（窗口里除 before/after 外的全部块） |
| `slash` | `{key, range?, date?}` | 斜杠菜单项（§11.4）。先删掉「/查询」（range 缺省时自动识别光标前的 `/`）。转换类转换当前块（文字保留）；插入类：当前是空段落（或只有空段落的列表项）时替换，否则插在单元后面（列表在此拆开，单元格里插在表格后）；分隔线 / 目录 / 面包屑后光标进入下一行，表格 / 分栏 / 同步块光标进第一格，其余选中新块并给副作用 |
| `insert_block` | `{node}` 或 `{nodes}` | 插入给定块（建好子页面 / 数据库后插 childPage / childDatabase、插模板），规则同斜杠插入类 |
| `add_below` | — | 块左侧加号：在所在顶层块下插入「/」段落，光标在「/」后，副作用 `open_slash` |
| `turn_into` | `{type}` | 转换为：`text h1 h2 h3 bullet numbered todo toggle toggle_h1 toggle_h2 toggle_h3 quote callout code`。文字、颜色、对齐、子块保留：转列表 / 折叠 / 引用 / 标注框时原子块成为子块，转正文 / 标题 / 代码时子块提到后面。列表项只转这一项；引用、标注框的第一块代表整个容器；块选择逐块（整个列表被选中时整体换类型，转正文时每项一段），相邻同类型列表合并。目标与现状相同时 noop |
| `set_color` | `{color}` | 块颜色（`red`… 或 `red_background`…，null / "" / "default" 清除），作用于叶子往上第一个可着色块（同网页版 setBlockColor）；块选择逐块 |
| `set_align` | `{align}` | 段落 / 标题 `textAlign`，图片 `align` |
| `set_attrs` | `{attrs}` | 改节点属性（上传完成写回 `src`、代码语言、公式、标注框图标、子页面 `pageId`……），白名单见 `settableAttrs`，值 null 删除；节点选区作用于节点，文本选区作用于叶子或往上第一个有这些属性的祖先 |
| `toggle_task` | `{checked?}` | 勾选 / 取消待办；块选择：没全勾就全勾，否则全取消 |
| `toggle_open` | `{open?}` | 展开 / 收起折叠块；收起时光标在内容里则移到标题末尾 |
| `duplicate` | — | Cmd/Ctrl+D 复制单元（列表项复制为同级项，光标进副本同一位置）；块选择复制全部并选中副本；副本里的子页面 / 内嵌数据库产生 `duplicate_page` |
| `delete_blocks` | — | 删除块（块选择 / 节点 / 文本所在单元），光标到前一个可见叶子末尾（没有则后一个开头，页面删空留一个空段落）；分栏只剩一列时拆掉 |
| `move_up` / `move_down` | — | Cmd/Ctrl+Shift+↑/↓：与兄弟交换；容器（折叠内容、引用、标注框）首 / 末块移出容器；列表首 / 末项越过列表前 / 后一块；块选择整体移动（须连续） |
| `move_to` | `{target, leaf?, path?, side, page_id?}` | 拖动：放在目标（顶层块 id；`leaf` 文本叶子编号或 `path` 块内子节点路径给出时为该节点所属单元）`before` / `after`，或 `left` / `right` 并排成分栏（目标已在分栏里则新增一列，宽度重置等分；新分栏沿用目标顶层 id）；目标是列表项而源不是时列表拆开；拖出的列表项包回原类型列表；`page_id` 表示拖到页面树节点上：从本页删除并给 `move_to_page`；拖进自己 noop |
| `toggle_mark` | `{mark}` | `bold italic underline strike code subscript superscript`：范围全有则去掉，否则全加；折叠时只改继续输入标记；行内代码排斥其他标记（评论标记除外），上下标互斥；代码块里 noop；块选择作用于全部文字 |
| `set_mark` | `{mark, attrs}` | `textColor` / `highlight`（`{color}`，COLORS 之一）及可切换标记；attrs null 去掉 |
| `set_link` | `{href, text?}` | 有选中：加 / 改链接（无协议补 `https://`，拒绝 `javascript:` `data:` `vbscript:` `file:`）；光标在链接里：作用于整个链接；href 空：去链接；光标不在链接里且给了 text：插入带链接文字 |
| `clear_format` | — | 去掉选中文字的全部标记（链接、评论保留）；折叠时清空继续输入标记 |
| `inline_math` | — | 选中文字变行内公式（latex = 文字，同网页版格式栏）；折叠时插入空公式；结果选中公式并给 `edit_node`（带 range） |
| `pick` | `{kind, id?, date?, end?, title?, range?}` | `@` / `[[` 选择结果：删掉触发文字（range 缺省自动识别）后插入 `page` / `user` / `date` 提及加一个空格（`[[` 的结果也是页面提及，对应仓库文件里的 `[[路径\|标题]]`）；`link_to_page` 插页面链接块；`new_page` 给 `create_page`（界面建好后再以 `page` 调一次） |
| `insert_date` | `{date?, end?}` | `/日期`：插入日期提及（date 缺省为核心时区的今天） |
| `paste` | `{text?, html?, blocks?, inline?, mode?, files?}` | §11.5 |
| `cut` | `{titles?, users?}` | 剪切：结果带 `clipboard`，同时删掉选中内容 |
| `table` | `{op}` | 光标在单元格里：`add_row_before/after add_col_before/after delete_row delete_col toggle_header_row toggle_header_col delete_table`；删到没有行 / 列时删除表格 |

### 11.3 副作用（`side_effects`）

`{kind, block?, leaf?, path?, page_id?, title?, accept?, picker?, file?, data?, blocks?, range?, attr?, then?}`，`block` + `path`（块内子节点路径）指向结果里相关的节点，节点是文本叶子时另给 `leaf`：

| kind | 界面要做的事 |
|---|---|
| `choose_file` | 打开文件选择（`accept`：image / video / audio / file），上传后对 `block/leaf` 用 `set_attrs` 写回 `src` 等 |
| `upload` | 粘贴 / 拖入的文件（`file`：name、mime、size、path、token 原样带回）或 HTML 里的 data: 图片（`data`），上传后写回 |
| `edit_node` | 打开该原子块的编辑器（`attr`：url / latex / code；行内公式带 `range`） |
| `open_slash` | 在 `block/leaf` 处打开斜杠菜单（`range` 是「/」） |
| `open_picker` | 打开选择器（`picker`：link_to_page / mention），选好后调 `pick` |
| `create_page` / `create_database` | 建子页面 / 内嵌数据库（`title`），然后按 `then` 调 `insert_block` 或 `pick` |
| `duplicate_page` | 复制 `page_id` 页面，把新 id 用 `set_attrs` 写回 `block` 的 `pageId` |
| `move_to_page` | 把 `blocks` 追加到 `page_id` 页面末尾（`api` 块操作接口） |

### 11.4 斜杠菜单（`edit.slash_items {query?}` → `{items}`）

每项：`{key, icon, group(basic/media/diagrams/advanced), group_zh, group_en, name_zh, name_en, keywords, shortcut?, action(turn_into/insert/create/picker/inline), web}`。清单与顺序同网页版 `extensions/slash.ts`（32 项：text h1 h2 h3 bullet numbered todo toggle quote callout divider page link table columns2 columns3 code math toc breadcrumb database image file video audio bookmark embed mermaid mindmap whiteboard chart graphviz），图标名就是网页版 `icons.ts` 的名字。另加 Notion 有、网页版待补的 7 项（`web: false`，模块 E 请补上）：`toggle_h1/2/3`（折叠标题）、`synced`（同步块）、`mention`（提及）、`date`（日期）、`inline_math`（行内公式）。过滤规则同网页版：中英文名、拼音关键词、key 包含查询（不区分大小写），最多 40 项。

### 11.5 辅助方法

| 方法 | 参数 → 返回 | 说明 |
|---|---|---|
| `edit.paste` | 同 `edit.apply`（cmd 固定 paste） | 粘贴优先级：文件（插图片 / 视频 / 音频 / 附件占位块 + 每个文件一个 `upload`，同网页版 filedrop）> 代码块里一律纯文本 > `blocks`（本程序复制的块，原样并换新 id）> `mode: "plain"` > `html`（清洗后转换：认得网页版 / 本程序复制的 `div[data-type]`、Google 文档、GitHub 待办、表格、代码语言、`<details>`；去掉脚本样式注释与不安全链接）> `text`（像 Markdown 就按增强 Markdown 解析，否则按行成段落）。选中文字时粘贴一个网址 = 加链接。插入：单个段落并进当前行；多块时当前行拆开，首段并进前半、末段并进后半；空段落整体替换；列表项里粘多行成为同级新项；单元格里只粘文字（块间软换行）；块选择时替换选中块 |
| `edit.copy` | `{blocks, before?, after?, sel, titles?, users?}` → `{markdown, text, html, blocks, inline}` | 复制为增强 Markdown、纯文本、HTML（外部程序可读，结构与网页版 TipTap 相同，粘回网页版 / 本程序无损）与内部块 JSON（界面放进自定义剪贴板类型，粘贴时放进 `paste.blocks`）。文本选区复制一段文字（`inline: true`），节点 / 块选择复制整块，光标折叠时为空 |
| `edit.trigger` | `{block, sel}` → `{trigger: {kind: slash\|mention\|link, query, range} \| null}` | 界面每次输入后调用（或本地按同样规则判断）：`/`、`@` 前是行首或空白、查询里没有空白；`[[` 的查询可有空格，遇 `]]` 结束；`/` 只在段落与标题里；代码里不触发 |
| `edit.leaves` | `{block}` → `{leaves: [{index, path, type, attrs, text, length, runs:[{from,to,marks}], atoms:[{at,node}], ancestors:[{type,attrs,index,count}]}]}` | 顶层块按文档顺序展开成叶子（文本叶子与原子块），三端据此建原生视图：`index` 是文本叶子编号（原子块为 -1，用 `path`），`text` 里行内原子是 U+FFFC |
| `edit.offsets` | `{text, from, to, offsets:[…]}` → `{offsets}` | 单位 `utf16` / `cp`（码点，GtkTextIter）/ `utf8`（字节，Rust 字符串）互换；Go 侧另有 `UTF16ToCodepoint` 等函数 |
| `edit.config` | `{}` → `{commands, input_triggers, turn_into, colors, toggle_marks, table_ops, slash, textblock_types, atom_types, block_types}` | 静态配置。`input_triggers`（空格、`* _ ~ \` $ -`、不换行空格）：输入这些字符时走 `input` 命令，其余字符本地直接输入 |
| `edit.html_to_blocks` | `{html}` → `{blocks}` | HTML 转块（拖入网页内容等），导入也可复用 `editcore.HTMLToBlocks` |
| `edit.merge3` | `{base, ours, theirs}` → `{block, clean}` | 撤销用的三方合并（§11.6） |

### 11.6 撤销 / 重做（界面持有撤销栈，§14.5）

1. 按页面维护两个栈。一步 = `{blocks: [{id, before: 块 JSON | null, after: 块 JSON | null, pos_before, pos_after}], sel_before, sel_after}`：`before` 为 null 表示这一步新建了该块，`after` 为 null 表示删除了。由 `edit.apply` 的结果直接得出：`changed` 里的块取旧 / 新 JSON，`removed` 的块 `after = null`，新出现的 id `before = null`。
2. 合并：连续输入（同一叶子、本地打字或 `input` / `replace_text` 且没有触发规则）间隔 500 ms 内并成一步；其他命令（拆块、粘贴、转换、快捷输入触发的规则……）各自一步。快捷输入触发后紧接着撤销，恢复成触发前（含刚打的字符），与网页版 undoInputRule 一致。
3. 撤销一步：对其中每个块，现在的 JSON 与 `after` 相同 → 直接换成 `before`；不同（期间合并进了别人的改动）→ 调 `edit.merge3 {base: after, ours: before, theirs: 现在}`，`clean` 时用返回的块，否则这个块放弃撤销（保留别人的字），整步结束后轻提示「部分内容已被他人修改，未完全撤销」。`before = null` 的块：现在仍等于 `after` 才删除；`after = null` 的块：按 `pos_before` 重新插入（id 不变）。选区恢复成 `sel_before`（块不存在时放到最近的叶子）。
4. 撤销结果作为一次普通编辑经块操作接口提交（带 `base_seq`），CRDT 下它是新的编辑，不会撤掉别人的字；同时把对称的一步压进重做栈。任何新的本地编辑清空重做栈。远端改动不进撤销栈。
5. 栈深度 200 步；切走（标签不可见）时撤销栈与页面数据一起释放（§14.8），不跨会话保存。

### 11.7 测试向量（`internal/editcore/testdata/*.json`）

每个文件 `{comment, vectors: [{name, desc, input, expect?, error?}]}`：`input` 就是 `edit.apply` 的完整请求（带 `new_ids`，结果确定），`expect` 是完整返回，`error` 表示应返回该错误码（目前都是 `bad_request`）。三端回归：把 `input` 原样发给核心，结果与 `expect` 做 JSON 等价比较；界面侧把 `expect` 应用到视图、再提交，检查本地状态与 `expect.blocks` 一致。共 371 条（39 个文件，按命令或容器分组），覆盖每个命令在段落、标题、列表 / 待办、折叠块、标注框、引用、表格单元格、分栏、同步块、代码块里的情形。

向量由 `cases_*_test.go` 的用例表生成：用例用增强 Markdown 写窗口与期望（`ǀ` 是光标 / 焦点，`ǂ` 是锚点），先按 Markdown 期望核对语义，再与 JSON 逐字节比对；改了行为时 `EDITCORE_UPDATE=1 go test ./internal/editcore -run TestVectors` 重新生成。另有随机命令测试（各种容器 × 各种位置 × 全部命令，结果都必须通过 `Validate`）。

### 11.8 取舍与契约补充（模块 I 定）

- **窗口语义**：`blocks` + `before` / `after` 是一段连续的顶层块，结果整体替换这一段（含没变的块），另给 `changed` / `removed`，界面只为它们发操作。拖动到远处时窗口取源到目标的整段。
- **叶子编号只数文本块**（与 CRDT §10.6 一致）；原子块没有叶子编号，节点选区、副作用、拖动目标用块内子节点路径 `path` 定位。
- 已知 CRDT 问题（已报告模块 A）：`crdt.FromPM` 会丢掉容器里没有属性的空段落（例如引用里最后一个空段落），物化后叶子数比 `TextLeaves` 少一个；editcore 产出的空段落都带 id，不受影响。
- **顶层块转换沿用 id**（§11.1）；网页版目前包列表时新建 id，建议模块 E 跟进。
- **行首退格**按 Notion：标题、列表项、折叠标题、引用 / 标注框第一块先「降级 / 拆掉」，再按一次才合并；网页版（TipTap）对列表项是先与上一项合并。**顶层列表项 Shift+Tab** 按网页版变段落（Notion 不动）。
- **回车**：行首回车在上方插空块且光标留在原块（原块保留 id，对 CRDT 改动最小）；新块继承颜色与对齐（同网页版 keepOnSplit）。展开的折叠标题回车按 Notion 在内容开头新建一块（网页版是跳进已有的第一块）。**表格单元格里回车是软换行**（单元格在 Markdown 里只能写 `<br>`，网页版拆段落会在往返后变成同样结果）。
- **斜杠菜单的转换项**（标题、列表、折叠、标注框……）一律转换当前块并保留文字（Notion）；网页版的折叠 / 标注框是插入新块、列表是切换（再选一次会取消），建议模块 E 统一成转换。`link`（页面链接）打开页面选择器插入页面链接块（网页版是插入 `@`）。
- **链接与评论标记不向后延续**（同 CRDT §10.1）；网页版 autolink 打开时链接会延续，建议统一。行内代码排斥其他标记时**评论标记保留**。
- 斜杠「子页面 / 数据库」不在编辑语义里建页面，用副作用交给界面，界面建好后 `insert_block`。
- 新增辅助方法 `edit.paste`、`edit.copy`、`edit.trigger`、`edit.leaves`、`edit.offsets`、`edit.config`、`edit.html_to_blocks`、`edit.merge3`（§4.2 方法表已列）。
- HTML 清洗与转换在 `editcore` 里新写（`importer` 里没有现成的 HTML 转换），导入以后可复用 `editcore.HTMLToBlocks`。
- 偏移落在代理对 / 多字节字符中间时向前取整；超出长度截到末尾。

### 11.9 提交与远端改动

- 原生界面在本地把命令结果应用到视图上，再用 `api` 的块操作接口（`POST /api/pages/{id}/ops`，带 `base_seq`）提交给工作区引擎。普通打字：界面每 150 ms（静止时立即）把变化的块提交；核心若能拿到细粒度输入（界面传 `edit.text` 事件：`{ws, page, block, leaf, from, to, text}`）就直接 `ApplyText`。
- 远端改动（`ws.event` 的 `blocks`）：没有本地未提交改动的块直接替换；正在编辑的块由核心负责合并（核心持有 CRDT，界面收到的就是合并后的内容与修正后的光标位置 `sel_fix`），界面替换文本时保持光标、滚动位置与输入法状态（输入法组字期间推迟替换，组字结束立即应用）。

## 12. 公共引擎（核心）

### 12.1 来源与包结构

把 Lemi 的 `lemi-service/internal/render` 中可复用部分复制到 `lemon-note-service/internal/render`（`scene`、`theme`、`chart`、`mermaid`、`layout`、`icons` 的基础设施、`markdown` 里能用的部分、`golden` 测试工具），改包路径，删掉数据库相关（erd、explain、grid、lang、report）。绘制指令格式（Scene）与 Lemi §8.4 **完全相同**（元素类型字段是 `t`，路径 `d` 是命令数组），三端的 Scene 绘制代码也直接从 lemi-desktop 三端复制，再加上 §12.4 的扩展。

| 包 | 内容 |
|---|---|
| `render`（入口） | `Methods()` 方法表、`SetEnv(theme, metrics)`、`SetAccent(accent)`、`Theme(name, accent)`、结果缓存、错误 |
| `render/scene` | 绘制指令类型、JSON 编解码、SVG 导出、命中测试、文字度量 |
| `render/theme` | 设计令牌（§14.3）、代码着色配色、图表与图的配色 |
| `render/chart` | ECharts option 子集（Lemi §8.5 原样） |
| `render/mermaid`、`render/layout` | Mermaid 全部图类型、分层布局 |
| `render/graphviz` | DOT 解析与五种引擎 |
| `render/tex` | 公式排版（契约原写 `internal/render/math`，为免与标准库 `math` 重名改叫 `tex`） |
| `render/whiteboard`、`render/rough` | Excalidraw 白板渲染 / 命中 / 编辑，roughjs 手绘算法移植 |
| `render/mindmap` | 思维导图布局、渲染与编辑 |
| `render/graph`、`render/graphlink` | 图谱布局（纯函数）；`graphlink` 在包初始化时把它接到 `linkindex.Layout`（服务端 `internal/app` 已空导入，`/api/graph` 返回 `laid_out: true`） |
| `render/code` | 代码着色 |
| `render/markdown` | 智能体回复的 Markdown → 原生渲染块（口径同网页版 `lib/markdown.ts`：breaks、linkify、允许 `lemon:` 与站内链接） |
| `render/raster` | Scene → 位图（PNG）：图标位图、调试导出、金样人工检查 |
| `render/icons` | 图标集（生成器读 `lemon-note-console/src/components/icons/icons.ts`，`go generate`） |
| `render/fmath` | 跨架构逐位一致的初等函数（§12.11） |
| `render/golden` | 金样测试工具（`go test ./internal/render/... -update` 重新生成） |

接线（模块 C）：`render.Methods()` 的键就是 RPC 方法名，值处理 params 返回结果（按 JSON 编码作为 `r`）；`core.hello` / `core.set_theme` 时调 `render.SetEnv(theme, metrics)`，外观里换强调色时调 `render.SetAccent`。错误是 `*render.Error{Code, Message, Extra}`：`bad_request`（参数不对）、`render_failed`（渲染代码意外，`extra.stack` 带前 4 KB 调用栈，核心不崩溃）、`canceled`。所有方法都是纯计算，可以并发调用。

### 12.2 文案、图标、颜色

- 文案：`internal/desktop/strings/{desktop,macos,windows,linux}.{zh-CN,en}.json`，做法同 Lemi §8.1（公共键放 desktop，平台专属放各自文件，生成器检查键齐全）。网页版已有的界面文案（`lemon-note-console/src/i18n`）是用词基准：同一个概念三端与网页版用同一个词。
- 图标：`core.icons` 下发网页版 `components/icons/icons.ts` 里的全部图标（SVG 路径数据）、页面图标用的 Lucide 子集、文件类型图标；格式同 Lemi §8.2。实现只有一份：`internal/render/icons`（生成器读 icons.ts、`lucide.json` 子集与文件类型表；Lucide 与文件类型图标带 `sw: 2` 线宽，`icons.Draw` / `render.icon_bitmap` 照它画）；`core.icons {names?}` 另返回 `file_kinds`（扩展名 → 图标名）与 `default_file`。白板工具与视图图标三端统一用下列名字（不直接写 Lucide 名字）：`wb:select`（选择箭头）、`wb:hand`（抓手）、`wb:rectangle`、`wb:diamond`、`wb:ellipse`、`wb:arrow`、`wb:line`、`wb:pen`（画笔）、`wb:text`、`wb:image`、`wb:eraser`（橡皮）、`view:fit`（适应窗口）、`view:fill`（放大到窗口）。核心原来的 `internal/desktop/icons` 与 `core.palette` 实现已删除，颜色也只认 `render/theme`（与 `tokens.css` 逐项核对的测试在 `render/palette_css_test.go`）。
- 颜色：`core.palette {theme?, accent?}` 返回扁平对象，三类键：
  - §14.3 的设计令牌，键名就是 `tokens.css` 的 CSS 变量名去掉 `--`：`bg` `bg-elev` `bg-soft` `bg-sunken` `bg-hover` `bg-active` `text` `text-2` `text-3` `text-inverse` `border` `border-strong` `overlay` `danger` `danger-bg` `success` `warning` `code-bg` `code-text` `accent` `accent-hover` `accent-soft`、块颜色 `c-<色>` / `cb-<色>`（gray brown orange yellow green blue purple pink red）；`rgba(…)` 一律换成 `#rrggbbaa`。阴影 `shadow-pop`、`shadow-soft` 是层数组 `[{x, y, blur, spread, color}]`，从下往上叠画。
  - 强调色 7 种：blue（默认）、green、purple、orange、pink、lemon、graphite（深色下 graphite 另有一套）；参数没给 accent 时用 `SetAccent` 记下的。另返回 `accent_name`。
  - 代码着色 `syntax.keyword|string|number|comment|function|type|variable|operator|punct`（§12.6，颜色与网页版 editor.css 的 hljs 配色逐项一致：type 同 `.hljs-type` 用关键字色，variable 同 `.hljs-built_in` / `.hljs-variable`，operator / punct 网页版不着色取正文色 `text`；`render/syntax_css_test.go` 核对），`syntax.comment_italic: true`；图表 `chart.series` 等与 Lemi 同名的语义键（`accent`、`text_secondary`、`bg_alt`、`selection`…），从 lemi-desktop 复制来的代码直接可用。

### 12.3 方法清单

缺省值：`theme` 不给时用 `SetEnv` 记下的；`accent` 同理。返回里的 `scene` 都是 §12.4 的绘制指令，`scene.bg` 为空（透明，界面画在自己的底色上），`w`/`h` 是自然大小（界面放不下时自己整体缩放）。

| 方法 | 参数 | 返回 |
|---|---|---|
| `render.mermaid` | `{code, theme?, width?（= max_width）}` | `{scene, w, h, error?: {line, message}}`。流程图、时序图、类图、状态图、ER、甘特、饼图、旅程、思维导图、时间线、象限、git 图，另有 xy 图、桑基图、块图、需求图；C4、kanban、architecture 等返回「不支持的图类型」。语法错误时 scene 画出错误信息 |
| `render.graphviz` | `{code, engine?: dot\|neato\|fdp\|circo\|twopi, theme?, width?}` | `{scene, w, h, error?: {line, message}}`；图里的 `layout=` 属性优先于 engine |
| `render.math` | `{latex, display, size?（1 em 的像素，缺省 16）, color?, theme?}` | `{scene, w, h, baseline, width, height, depth, left, error?: {pos, message}}`（§12.5） |
| `render.chart` | `{data（spec §8.4 块数据）, option?, theme?, width?, height?, state?, camera?}` | `{scene}`。数据来源是数据库时核心先经引擎 `POST /api/charts/query`（带 data）取到 `option` 再传进来；没传 option 时回 `bad_request`。静态来源用 `data.source.option`，`data.title` 按网页版 ChartView 的写法补成居中标题。也接受 Lemi 的 `chart` 对象。缺省 640 × 320；`state` / `camera` 同 Lemi §8.5 |
| `render.chart_svg` | 同上 | `{svg}`（导出用，带主题底色） |
| `render.mindmap` | `{data, layout?: logical\|mind\|org\|tree, theme?, selected?: id \| [id], collapsed?: [id]}` | `{scene, nodes, links, layout}`（§12.8） |
| `mindmap.edit` | `{data, op, args}` | `{data, selected?}`（§12.8） |
| `render.whiteboard` | `{data, theme?, viewport?: {x, y, zoom, w, h}, selected?: [id], editing?: id}` | `{scene, w, h}`（§12.7） |
| `whiteboard.hit` | `{data, x, y, tolerance?, selected?, zoom?, include_locked?}` | `{id, handle?}`（§12.7） |
| `whiteboard.edit` | `{data, op, args}` | `{data, changed: [id]}`（§12.7） |
| `render.graph` | `{nodes: [{id, r?}], edges: [{a, b}], pinned?: {id: [x, y]}, prev?: {id: [x, y]}, iterations?}` | `{nodes: [{id, x, y, r}], bounds: [minX, minY, maxX, maxY]}`（§12.9，纯布局） |
| `render.icon_bitmap` | `{name, size（逻辑像素）, color?, scale?}` | `{png: base64, w, h}`（像素）：托盘、Dock 菜单等只能用位图的地方 |
| `render.scene_svg` | `{scene}` | `{svg}` |
| `render.scene_png` | `{scene, scale?, bg?}` | `{png: base64, w, h}`：调试导出（文字用核心所在机器的系统字体，只求大致像） |
| `render.markdown` | `{text, tokens?: true}` | `{blocks}`：智能体回复的原生渲染（块结构同 Lemi §8.7，去掉了 Lemi 的 `lemi` 引用块；代码块带 `code.tokens` 的着色；单个换行就是 `br`） |
| `code.tokens` | `{lang, text}` | `{tokens: [[开始, 长度, 类别]], lang}`（§12.6；`lang` 是网页版认的规范名，不认识为空串） |
| `core.icons` / `core.palette` | §12.2 | |
| `selftest.samples` | `{}` | 每类重内容的代表性输入（charts、mermaid、markdown、math、graphviz、mindmap、whiteboard），`--selftest` 与各端「渲染样例」用 |
| `md.parse` / `md.render` | | §4.2（模块 C / I） |

- 缓存：`render.*`（除 `scene_svg` / `scene_png`）与 `code.tokens` 的结果按「方法名 + 原始参数 + 生效的主题、强调色、字体度量」的 SHA-256 缓存编码好的 JSON，LRU 总量 64 MB、单条超过 8 MB 不缓存；出错不缓存；`SetEnv` 换了字体度量时整体清空。客户端缓存目录 `render/`（LRU 256 MB）由核心另做；界面收到 Scene 后只保留可见区域的（§14.8）。
- 实现补充（模块 C）：磁盘缓存 `<缓存目录>/render/<前两位>/<sha256>.json`，键同内存缓存（方法 + 参数 + 生效的主题、强调色、字体度量指纹），按最近使用（文件 mtime，命中时更新）淘汰到上限的 90%；进磁盘的是 `render.mermaid|graphviz|math|chart|chart_svg|mindmap|markdown|icon_bitmap`，白板、图谱、代码着色随编辑变化太快不进。`core.trim_memory` 调 `render.ClearCache()` 清内存缓存，磁盘缓存不动。核心空导入 `render/graphlink`，引擎的 `/api/graph`（本地仓库、云端副本、服务端同一个二进制）都带公共引擎的布局（`laid_out: true`）；`graph.get` 再给没带颜色的节点按类型上色（页面 `text-2`、局部图谱中心 `accent`、标签 `c-green`、附件 `c-orange`、未解析 `text-3`），参数可带 `theme` / `accent`。节点另带 `label_zoom`（标签显示阈值）：缩放比例（屏幕逻辑像素 / 图谱坐标单位）≥ 它时才画标题，0 表示总是画。规则：节点 ≤ 40 个时全部为 0；否则局部图谱的中心与链接数最多的前 12 个为 0，其余按「平均每个节点占的边长 d = √(外框面积 / 节点数)，标题约 72 逻辑像素宽」算出基准 72 / d，再按链接数排名乘 0.5～1.5，越重要越早出现。三端照它画，不自己定策略。

### 12.4 绘制指令扩展

在 Lemi Scene（§8.4）的基础上增加下列字段与元素类型。**写法与 Lemi 一致**：元素类型在 `t` 字段（契约早先写的 `k` 作废），路径 `d` 是命令数组 `[["M",x,y],["L",x,y],["Q",x1,y1,x,y],["C",x1,y1,x2,y2,x,y],["Z"]]`（不是 SVG 路径字符串，三端不需要 SVG 解析器）；数值两位小数；缺省值省略。三端都要支持：

| 位置 | 字段 | 含义 |
|---|---|---|
| `path` | `rule?: "evenodd"` | 填充规则，缺省 nonzero（**WPF 的 PathGeometry 默认 EvenOdd，要显式设 Nonzero**） |
| `path` | `rough?: {seed, roughness}` | 白板手绘风标记：核心已把路径抖动好，界面照常画，只是标记（可用于调试或导出时识别） |
| `text` | `italic?: true`、`deco?: "underline"\|"line-through"`、`lh?`（行高，逻辑像素） | 斜体、装饰线、显式行高（多行时每行占 lh，基线规则同 Lemi，只是行高换成 lh）。`font` 新增取值 `hand`（白板手写体；界面没有 Excalifont / Virgil 时用无衬线体） |
| `group` | `clip_r?` | 裁剪矩形的圆角 |
| 新元素 `image` | `{t:"image", src, x, y, w, h, crop?: [x, y, w, h], clip?: [x, y, w, h], r?, opacity?, rot?, flip_x?, flip_y?}` | 把图片缩放画进 (x, y, w, h)。`src`：`file:<附件 id>`（界面经 `api.download` 取到本机路径后解码）、`data:image/…;base64,…`、`https://…`（按需加载，加载前画浅灰占位）。`crop` 是原图上的取景框（原图像素）；`r` 圆角；`rot` 绕图片中心旋转（度，顺时针）、`flip_x` / `flip_y` 绕中心翻转（先翻转后旋转）；`clip` 与 `r` 在图片自身（旋转前）的坐标里。按显示尺寸解码（§14.8） |
| 新元素 `glyph` | `{t:"glyph", g, x, y, size, fill}` | 公式字形：画场景级字形表 `scene.glyphs[g]`，先缩放 size/1000、再平移到 (x, y)（基线左端），用 fill 非零环绕填充 |
| 场景 | `glyphs?: {名字: 路径命令}` | 本场景用到的字形轮廓，单位千分之一 em，原点在基线左端，y 向下；名字形如 `Main-Regular:61`。界面按场景缓存成系统路径，同一字形多次出现只建一次 |

命中测试：`image` 按矩形，`glyph` 按基线上 0.8 em、下 0.2 em 的方框。

### 12.5 公式

- `render/tex` 是 KaTeX 0.16.47（与网页版同版本）排版算法的 Go 移植：解析（含宏展开 `\def` `\newcommand` 等）→ 排版树 → 按 katex.css 的规则摆放成 Scene。覆盖：KaTeX 认得的 976 个命令里只缺 `\includegraphics`（保持红色）；38 个环境里只缺 `CD`（交换图，报「没有这个环境」）。不认识的命令只把该命令画成红色原文，其余照常排；真正的语法错误（括号不配对等）返回 `error: {pos, message}`，同时整条原文用危险色画出来。
- 字体：**改用 KaTeX 自带字体**（SIL OFL 1.1，契约原写 Latin Modern Math / STIX Two Math）：与网页版 KaTeX 同一套字形与度量，尺寸对齐最准。生成器 `tex/gen.go`（`//go:build ignore`）从 KaTeX 发行包抽出度量表（`zdata.go`）与度量表里出现的全部字形轮廓（`glyphs.bin`，压缩后约 240 KB，`go:embed`，首次用到时解压一次）。字形按 §12.4 的 `glyph` 元素 + 场景字形表输出；分数线等用 `rect`，根号、伸缩括号、宽重音等用 `path`（KaTeX 的 SVG 几何）。KaTeX 字体里没有的字符（`\text{中文}` 等）输出 `text`（无衬线体，宽度按界面字体度量）。许可证见 `tex/OFL.txt`、`tex/LICENSE-KaTeX.txt`。
- 返回：`w`/`h` 是场景大小（KaTeX 盒子与实际墨迹的并集，积分号、斜体伸出盒子的部分不会被裁），`baseline` 是基线到场景上边的距离（行内公式按它与正文基线对齐），`width`/`height`/`depth` 是 KaTeX 盒子（像素），`left` 是盒子左边在场景里的横坐标。`size` 是 1 em 的像素数：网页版 KaTeX 的 `.katex` 字号是正文的 1.21 倍，界面要与网页版一样大就传 正文字号 × 1.21。
- `\tag` 编号：核心不知道容器宽度，编号排在公式右边隔 2 em，包成 `id: "tag"` 的 group；界面要贴容器右边时单独平移这个 group。环境外的 `\\` 排成多行（块级居中、行内左对齐）。
- 保护：输入上限 100 KB、分组嵌套 120 层、宏展开 2 万次、单条 2 秒超时。性能：普通公式约 0.1 ms。
- 测试：与 KaTeX 对比宽、高、深（参考数据由 `scripts/render-math-ref` 用 node 跑 katex 生成，提交在 `tex/testdata/katex_ref.json`；高、深直接取 KaTeX，宽按 katex.css 规则模拟）的 364 条全部在 5% 内；25 条 SVG 金样。

### 12.6 代码着色

- `render/code` 用 `github.com/alecthomas/chroma/v2` 的词法器（纯 Go），类别 9 类：`keyword`、`string`、`number`、`comment`、`function`（含类名）、`type`（类型关键字）、`variable`（内置名、变量，原来归在 type 里，第三轮拆出）、`operator`、`punct`，偏移与长度都是 UTF-16 码元，只返回着色的片段（按位置排列、相邻同类合并、不含首尾空白）。颜色在调色板 `syntax.*`。
- 归类以网页版 hljs 配色为准：hljs 的 keyword / literal / type 同色 → `keyword`；title / function / section / 标签名 → `function`；built_in / variable 与类名、类型关键字 → `type`；string、属性名、JSON / YAML 的键、diff 新增行 → `string`；number 与预处理（hljs meta）→ `number`；comment → `comment`。
- 语言名：先按网页版 lowlight common 集合（37 种）的名字与别名表认（例如 `js` `ts` `golang` `c#` `yml` `toml` `html` `svg`），认出来的就是网页版会着色的语言；网页版不认识的名字再交给 chroma 自己的表（原生端多着色一些语言，例如 dockerfile，网页版显示为纯文本）；`text` / `plaintext` 与不认识的不着色。超过 512 KB 的代码不着色。

### 12.7 白板

- 数据就是 spec §8.3 的 Excalidraw 数据，核心负责渲染、命中、编辑；roughjs 4.6.6 生成器（含它依赖的 path-data-parser、points-on-curve、points-on-path、hachure-fill）与 perfect-freehand 移植到 Go（`render/rough`、`whiteboard/freehand.go`），种子取元素 `seed`，与原版逐点一致（三角函数用 fdlibm 移植，避开平台差异），三端结果一致。
- 渲染：rectangle、diamond、ellipse（含圆角）、arrow（直线 / 曲线 / 折线 elbowed，全部箭头样式）、line（含闭合填充）、freedraw、text（含容器内文字与连线标签）、image（`files[fileId].dataURL`；`lemon://file/<id>` 转成 `file:<id>`；crop、翻转、旋转）、frame / magicframe（名字标签、圆角裁剪子元素）、embeddable / iframe（占位框加网址）；描边样式、粗细、roughness、opacity、angle、填充 hachure / cross-hatch / solid / zigzag / dots 等，参数照 Excalidraw 的 generateRoughOptions。深色主题按 Excalidraw 的画布滤镜 invert(93%) hue-rotate(180deg) 换算颜色（图片不换）。`viewport` 给了时场景为 w × h，只输出与视口相交的元素（坐标已换算到屏幕）；不给时画全部（缩略图），场景 = 内容外框 + 16 边距。`selected` 画选中框、8 个缩放点与旋转点（线 / 箭头画各点），多选另画虚线公共框；`editing` 的文字不画（界面在那里放原生文本框，指向容器时容器里的文字也不画）。
- `whiteboard.hit {data, x, y, tolerance?, selected?, zoom?, include_locked?}`（画布坐标）→ `{id, handle?}`：先查选中元素的控制点（`n s e w ne nw se sw rotation`，线的 `start` `end` `point:<i>`），再按 z 序从上往下查元素；`tolerance` 缺省 10/zoom；锁定的元素缺省不命中；容器里的文字、连线标签命中时返回容器 / 连线的 id；编组由界面按 groupIds 扩选。
- `whiteboard.edit {data, op, args}` → `{data, changed}`（坐标为画布坐标，角度为弧度；ids 里给绑定文字等于给它的容器）：

| op | args |
|---|---|
| `add` | `{type, x, y, w\|width, h\|height, points?, text?, containerId?, fileId?, elbowed?, pressures?, simulatePressure?, id?, 样式字段}`，文字自动算宽高 |
| `move` | `{ids, dx, dy}`，绑定文字、框架里的元素、连线端点跟着动 |
| `resize` | `{id, handle, x, y, keepRatio?}`（把控制点拖到 (x, y)）或 `{id, x, y, w, h}`；多个 ids 时按公共外框等比缩放 |
| `rotate` | `{ids, angle, cx?, cy?, absolute?}` |
| `style` | `{ids, strokeColor, backgroundColor, fillStyle, strokeWidth, strokeStyle, roughness, opacity, roundness("round"\|"sharp"\|null), fontSize, fontFamily, textAlign, verticalAlign, lineHeight, startArrowhead, endArrowhead, arrowType(sharp\|round\|elbow), link, locked, name, angle, frameId, groupIds}` |
| `text` | `{id, text}`：容器或连线没有文字时新建，空文字删除文字元素 |
| `bind` | `{id, start?, end?}`（元素 id 或 null），端点吸到图形边上留 5 |
| `align` | `{ids, align: left\|center\|right\|top\|middle\|bottom}` |
| `distribute` | `{ids, direction: horizontal\|vertical}` |
| `order` | `{ids, order: front\|back\|forward\|backward}` |
| `group` / `ungroup` | `{ids}` |
| `delete` | `{ids, hard?}`：缺省软删除（isDeleted），容器连带文字、框架连带其中元素，连线解绑 |
| `duplicate` | `{ids, dx?, dy?}`（缺省偏移 10） |

  每次改动 version + 1、versionNonce 换新、updated 记毫秒；appState、files 与元素里不认识的字段原样保留；有分数索引 `index` 时保持递增（`internal/fracidx`）。
- 界面负责：画布平移缩放（视口变化只重新请求 Scene，限频 60 fps，核心按视口裁剪）、工具栏（与 Excalidraw 同样的工具集合与快捷键：V 选择、R 矩形、D 菱形、O 椭圆、A 箭头、L 线、P 画笔、T 文字、I 图片、E 橡皮）、拖动时的临时外框用原生绘制即时跟手，松手再提交 `whiteboard.edit`。
- 白板块在页面里显示为缩略图（不带 viewport 的 Scene），点击进入全屏编辑。
- 与 Excalidraw 已知差异：连线标签下垫画布底色（Excalidraw 用遮罩挖掉线段）；编辑时文字按度量估宽（网页版加载时会按真实字体重算）；dots 填充用元素种子（原版每次随机）；绑定吸附不做焦点计算，肘形箭头只走简单三段直角线；没画链接小图标、协作者选中色、绑定高亮。

### 12.8 思维导图

- `render/mindmap`：布局与渲染在核心，四种布局与网页版 simple-mind-map 对应：`logical` = logicalStructure（向右展开）、`mind` = mindMap（根的孩子前一半在右、后一半在左）、`org` = organizationStructure（向下展开）、`tree` = catalogOrganization（目录组织图：二级横排、更深的竖排缩进）；`layout` 参数也认 simple-mind-map 的名字，不给时取数据里的 layout。尺寸、间距、配色取 simple-mind-map 的 default 主题（深色取网页版 MindmapView.vue 覆盖的那组颜色），连线是带 5 像素圆角的折线；文字超过 500 自动折行。节点 `style` 里的 simple-mind-map 字段生效：fillColor、color、borderColor、borderWidth、borderRadius、borderDasharray、fontSize、fontWeight、fontStyle、textDecoration、lineColor、lineWidth、lineDasharray；有备注的节点带备注图标与悬停提示。
- `render.mindmap` 返回 `{scene, nodes: [{id, x, y, w, h, editable_text_rect: [x, y, w, h], depth, parent, children, side?, toggle?: [x, y, w, h]}], links: [{from, to}], layout}`：界面按节点框命中、在 editable_text_rect 放原生文本框改字；`toggle` 是展开 / 折叠按钮的位置（有孩子的节点才有；折叠时场景里画出带子孙数的圆钮并挂 `toggle_node` 动作，展开时由界面悬停才画）；`selected` 的节点画强调色选中框；`collapsed` 是界面临时折叠的 id（与数据里的 `collapsed` 合并）。场景里 `__links` group 是全部连线，每个节点一个 `id` = 节点 id 的 group。
- 没有 id 的节点（例如 Markdown 解析出来的）按位置给路径 id `p:0/1/2`（从根数第几个孩子），`mindmap.edit` 同样认；任何一次编辑后所有节点都补上真 id（26 位 ULID）。
- `mindmap.edit {data, op, args}` → `{data, selected?}`（selected 是编辑后建议选中的节点）：

| op | args |
|---|---|
| `add_child` | `{id, text?, index?}`（缺省末尾，父节点自动展开） |
| `add_sibling` | `{id, text?, before?}`（根不能加兄弟） |
| `add_parent` | `{id, text?}` |
| `delete` | `{ids}` 或 `{id}`（根不能删；selected 依次取后一个兄弟、前一个兄弟、父节点） |
| `move` | `{id, parent, index?}`（不能挪进自己的子树） |
| `set_text` | `{id, text}` |
| `set_style` | `{ids, style: {键: 值\|null}}`（null 删除该键） |
| `toggle_collapse` | `{id, collapsed?}`（缺省取反） |
| `set_note` | `{id, note}`（空串删除） |
| `set_layout` | `{layout}`（写回 simple-mind-map 的名字） |

- 界面负责命中、原生文本框改字、键盘操作（Tab 子节点、回车同级、Delete 删除、方向键移动选中、空格编辑、拖动改父节点）。

### 12.9 图谱

- 布局纯函数 `render/graph.Layout(nodes, edges, options)`：d3-force 口径的力导向（连线弹簧距离 40 + 两端半径、Barnes–Hut 多体斥力 θ = 0.9、向心力、碰撞），结果确定（同样输入同样坐标）。节点超过 2000 时先按边匹配两两合并粗化，排好粗图再逐级展开细化（5000 节点约 1.4 秒）。`pinned` 的节点不动、其余围绕它们排；`prev` 给上次位置时增量重排（只小步调整，不整体平移）。没有固定节点与初值时重心在原点。节点半径缺省 4 + 2√度数（与 linkindex 一致）。
- 服务端 `/api/graph`：`render/graphlink` 包初始化时设置 `linkindex.Layout`（`internal/app` 空导入），网页版、核心、服务端用同一个布局结果。
- `graph.get {ws, scope, page_id?, depth?, filters: {tags?, folders?, show_orphans, show_attachments, show_tags, show_unresolved}, size: {w, h}, pinned?}` → `{nodes: [{id, title, kind: page|tag|file|unresolved, x, y, r, color}], edges: [{a, b}], bounds}`：核心（模块 C）从链接索引（§13.2）取图后调 `graph.Layout`；节点颜色由核心按 kind 取调色板。坐标是布局空间的原始坐标（不按 size 缩放，`bounds` 给外框，界面自己适配视口），这样 `pinned` 带回来的坐标前后一致。
- 界面原生绘制、平移缩放、悬停高亮邻居、点击打开页面、拖动节点（本地移动，松手后 `graph.get` 带 `pinned: {id: [x, y]}` 重新布局）。全库图谱是一个标签页，局部图谱在右侧面板。

### 12.10 测试与金样

- `go test ./internal/render/...`：金样（`-update` 重新生成，数值允许 ±0.02）——图表 47（含 3 个深色）、Mermaid 77（含 14 个深色）、Graphviz 37（含 5 个深色）、公式 25 + 364 条 KaTeX 尺寸对比、白板 24（含深色）+ roughjs 64 条逐点比对 + perfect-freehand 7 条、思维导图 12（含 3 个深色）、图谱布局 10、代码着色 14 种语言、图标 1、Markdown 5；入口的方法表、调色板全部令牌、缓存、错误、并发测试。
- 位图：`render/raster` 把 Scene 画成 PNG（纯 Go），是三端原生绘制的参考实现（坐标、线宽、圆角、虚线、文字基线口径一致，不追求与各平台像素一致）。

### 12.11 实现约定：跨架构逐位一致

同一份文档在 Mac（arm64）、Windows / Linux（amd64、arm64）上的排版结果必须逐位相同（布局、手绘抖动、图谱坐标都是迭代或累积计算，末位的差别会被放大成不同的图）。`internal/render` 下的代码一律遵守：

- **每个浮点乘法写成显式转换** `float64(a*b)`（float32 同理）。Go 规范允许编译器把 `x*y + z` 融合成一条乘加指令（arm64 会融合，amd64 不会），只少一次舍入，结果末位就不同；显式类型转换会强制舍入、阻止融合（规范原文：An explicit floating-point type conversion rounds to the precision of the target type, preventing fusion）。融合可以跨语句发生（`t := x*y; u := t + z` 也会被融合），所以不能只看同一个表达式。常量乘法与除以 2 的幂（编译器改写成乘 0.5，结果精确）不受影响。
- **初等函数用 `render/fmath`**，不用 `math` 的 Sin、Cos、Tan、Asin、Acos、Atan、Atan2、Exp、Log、Log10、Log2、Pow、Hypot 等：标准库这些函数在 amd64 上有的是汇编、在 arm64 上纯 Go 部分又会被融合，各架构结果末位不同。`fmath` 是 Go 标准库对应函数纯 Go 实现的复制（BSD 许可），去掉架构分派、乘法全部加了舍入屏障。`Sqrt`、`Abs`、`Floor`、`Ceil`、`Trunc`、`Round`、`Mod`、`Frexp`、`Ldexp`、`Min`、`Max` 本来就精确，照常用 `math`。
- **检查**：`go test ./internal/render/` 的 `TestCrossArchDeterminismRules` 用类型检查找出没包转换的浮点乘法与禁用的 math 函数（会列出文件与行号）；`fmath` 有固定输入的位模式测试。改动排版代码后在 Apple 芯片的 Mac 上同时跑原生与 Rosetta：`go test ./internal/render/...` 与 `GOARCH=amd64 go test ./internal/render/...` 都要通过；重新生成金样时两种架构 `-update` 的结果必须逐字节相同（`git diff` 为空）。
- 不依赖 map 遍历顺序、并发调度顺序与当前时区；随机数一律用元素自带的种子或固定种子的确定性生成器。
- 三端界面只按 Scene 画，不重新计算坐标，所以这条约定只约束核心。

## 13. Obsidian 功能（本地仓库、云端工作区、网页版都有）

### 13.1 页面属性

- 普通页面（非数据库行）也可以有属性：`pages.props` 里存 `{键: {type: text|list|number|checkbox|date|datetime|tags|aliases, value}}`；属性显示在标题下方（同 Obsidian 属性面板 / Notion 页面属性），可增删改、改类型。`tags` 与 `aliases` 是保留键。
- 仓库文件里写成 front matter（§6.2）；增强 Markdown 渲染给智能体时也写 front matter（spec §6 补充）。

### 13.2 链接索引、反向链接、出链

- 服务端（引擎）新增链接索引（本机表，随时可重建）：每个页面的出链（提及、页面链接块、`lemon://page` 链接、内嵌数据库、未解析链接）、标签（正文里的 `#标签` 与属性 `tags`）、文件引用。块写入时增量更新。
- 接口：`GET /api/links/{page}` → `{backlinks: [{page, title, path, blocks: [{id, snippet}]}], outgoing: [...], unlinked: [{page, block, snippet}]}`（未链接提及 = 正文里出现了该页面标题或别名但没链接；可一键「链接」）；`GET /api/tags?space=` → 标签树（`a/b` 嵌套）与计数；`GET /api/tags/{tag}/pages`。
- 正文里的 `#标签` 识别规则同 Obsidian（`#` 后接非空白、非标点开头，可含 `/` `-` `_` 与中日韩文字，纯数字不算），作为普通文字存储，渲染时显示为标签胶囊，点击打开标签搜索。

### 13.3 右侧面板

页面右侧可展开的面板（与智能体面板同一侧栏位，分标签切换）：大纲（标题树，点击跳转，当前位置高亮）/ 反向链接 / 出链 / 标签 / 局部图谱 / 评论（已有）/ 页面信息（字数、字符数、创建修改时间与人，同 Obsidian 字数统计）。

### 13.4 书签

- 收藏（favorites）扩展为书签：可收藏页面、页面里的标题块、搜索条件、图谱视图；可建分组（拖动排序与归组）。表 favorites 加 `kind`、`target`（JSON）、`group_id`、`position`；新增 `bookmark_groups` 表（进日志、同步）。
- 侧栏「书签」区（原「收藏」改名「书签」，中英文：Bookmarks）。

### 13.5 快速切换与命令面板

- 快速切换（Cmd/Ctrl+O）：模糊匹配标题、别名、路径（拼音首字母也能匹配中文标题），最近打开的排前；回车打开、Cmd/Ctrl+回车新标签打开、Shift+回车不存在则新建。接口 `GET /api/search?mode=titles&q=`。
- 命令面板（Cmd/Ctrl+P）：全部命令（`cmd.list`：id、中英文名、分类、默认快捷键、是否需要当前页面），模糊搜索，最近用过的排前；快捷键可在「设置 → 快捷键」里改（存客户端设置；冲突检测）。网页版同样有（快捷键用 Mod+Shift+P / Mod+K 避开浏览器占用）。

### 13.6 日记与模板

- 日记：设置文件夹 / 上级页面、日期格式（moment 风格 `YYYY-MM-DD`，核心实现格式化）、模板；命令「打开今天的日记」（侧栏也有按钮）、「上一篇 / 下一篇日记」；启动时可自动打开。云端工作区设置存空间级 `settings`（`daily`），本地仓库存 `vault.json`。接口 `POST /api/daily {space, date?}` → 页面（不存在则按模板建）。
- 模板：模板文件夹 / 上级页面；命令「插入模板」列出模板页面，插入时替换 `{{title}}`、`{{date}}`、`{{time}}`、`{{date:格式}}`；也可「从模板新建页面」。接口 `GET /api/templates?space=`、`POST /api/templates/apply {page, template}`。

### 13.7 文件树与散落文件

- 页面树显示散落文件（§6.6）的开关在网页版与云端工作区同样生效（服务器 `tree` 接口带 `files=1` 时返回）；点击在网页版里下载或预览。

### 13.7.1 服务端接口落地（模块 B）

- 页面属性：`PATCH /api/pages/{id}` 的 `props`（整体替换）/ `props_patch`（只改给出的键，null 删除）对普通页面生效，值可以是 `{type, value}` 或直接给值（按键名与值推断类型：`tags` / `aliases` 键为标签 / 别名，布尔为 checkbox，数字为 number，`YYYY-MM-DD` 为 date，带时间为 datetime，数组为 list，其余 text）；标签去掉开头的 `#`；§6.2 的固定字段名不能当属性名；最多 200 个。`POST /api/pages` 也接受 `props`。给智能体的 `read_page` 在正文前输出 YAML front matter（`aliases`、`tags` 在前，其余按键排序，列表写成 `[a, b]`），`create_pages` 的正文开头写 front matter 即为属性；`update_page` 加 `props`。公共代码在 `lnmd`：`ParseProps`、`RenderFrontMatter`、`SplitFrontMatter`、`ReservedFrontMatter`。
- 链接索引 `internal/linkindex`：本机表 `link_edges(src_page, src_block, space_id, kind, target, snippet)`，`kind` 为 `page`（提及、页面链接块、内嵌数据库、`lemon://page/<id>[#块]` 链接）、`unresolved`、`tag`、`alias`、`file`；页面属性的标签与别名记在 `src_block = props:<页面>`。提交后后台增量更新，版本号（`meta.linkindex_version`）变了或表空而有块时整体重建。标签不区分大小写（存小写），`#` 前必须是开头或非字母数字，代码块与行内代码里的不算，纯数字不算。
  - `GET /api/links/{page}` → `{backlinks: [{page, title, icon, path, blocks: [{id, snippet}]}], outgoing: [{kind, target, title, path, count}], unlinked: [{page, title, path, block, snippet, text}], tags}`；文字等于本页标题或别名的未解析链接也算反向链接。
  - `GET /api/tags?space=` → `{tags: [{tag, name, count, children}]}`（count 含子标签的页面数）；`GET /api/tags/{tag}/pages?space=`，标签里有 `/` 时用 `GET /api/tags/pages?tag=a/b`。
  - `GET /api/graph?space=&under=&page=&depth=&tags=a,b&show_orphans=&show_tags=&show_attachments=&show_unresolved=&w=&h=&pinned={"id":[x,y]}`（`pinned` 多时 `POST /api/graph` 带 `{pinned}`）→ `{nodes: [{id, title, kind, x, y, r, links}], edges: [{a, b}], bounds, laid_out}`。节点 id：页面就是页面 id，其余为 `tag:<标签>`、`file:<附件 id>`、`unresolved:<原文>`。布局函数 `linkindex.Layout` 由公共引擎注入（§12.9，模块 D）；注入之前 `laid_out: false`，只有 `pinned` 的节点有坐标。
- 书签：`favorites` 加 `kind`（page / block / search / graph）、`target`（JSON：`{page_id, block_id?, title?, …}`）、`group_id`；新表 `bookmark_groups(user_id, name, position)`。`(user_id, page_id)` 有唯一索引，所以只有 `kind=page` 的 `page_id` 是真实页面 id，其他种类放书签自己的 id。接口 `GET /api/bookmarks`（`{groups, items}`）、`POST /api/bookmarks {kind, target, title?, group_id?, after_id?, first?}`、`PATCH /api/bookmarks/{id} {title?, group_id?, after_id?, first?, move?}`、`DELETE /api/bookmarks/{id}`、`POST|PATCH|DELETE /api/bookmark-groups[/{id}]`（删分组时书签回到未分组）。旧的 `/api/favorites` 只列 page 书签。
- 快速切换：`GET /api/search?mode=titles&q=&limit=` → `{results: [{meta, path, score, match: title|pinyin|alias|path|recent, alias?}]}`；q 为空返回最近打开的页面。拼音首字母用 GB2312 一级汉字（3755 个常用字）的拼音排序区间换算（`internal/pinyin`），二级汉字没有首字母。
- 日记与模板（`internal/daily`）：设置存 `settings` 表的 `space:<空间>:daily`（`{parent_id, format, template_id, open_on_start}`）与 `space:<空间>:templates`（`{parent_id, date_format, time_format}`），随同步走；`GET|PUT /api/daily/settings?space=`、`GET|PUT /api/templates/settings?space=`（改设置要空间管理员）。`POST /api/daily {space, date?, direction?: prev|next, tz?}` → `{page, created}`（按格式化后的标题在上级页面下找，没有就按模板建；prev / next 按标题解析日期找最近一篇，没有回 404）。`GET /api/templates?space=` 列出模板上级页面下的页面与标记为模板的页面；`POST /api/templates/apply {template, page?, mode?: append|prepend|replace, new_page?: {space_id, parent_id, title}, tz?}`。占位符 `{{title}}`、`{{date}}`、`{{time}}`、`{{date:格式}}`、`{{time:格式}}`（代码、公式源码里的也替换）。日期格式是 moment 写法（`YYYY MM DD Do dddd ddd dd MMMM MMM HH hh mm ss A Q W ww [文字]` 等），月份星期按用户语言（中文「星期四」「十二月」）。
- 散落文件：`GET /api/spaces/{id}/tree?files=1` 另返回 `files: [{id, name, page_id, size, mime, created_at}]`（`files.loose = 1`、未删除、所在页面可见）。
- 智能体工具：`search` 加 `tag` 参数（按标签找页面，query 可空）；新工具 `list_tags`、`page_links`。

### 13.8 多标签与分屏（只客户端）

- 主区多标签页（同 Obsidian：Cmd/Ctrl+T 新标签、Cmd/Ctrl+W 关闭、Cmd/Ctrl+Shift+T 恢复、中键关闭、拖动排序、固定标签）；分屏：标签拖到左 / 右 / 上 / 下边缘或命令「向右分屏」「向下分屏」，任意嵌套；按工作区记住布局（客户端设置 `layouts`）。
- 不可见的标签只保留轻量状态（页面 id、滚动位置、选区），视图与页面数据全部释放（§14.8）。

## 14. 三端界面

### 14.1 技术栈与最低系统

同 Lemi §9.1：

| | macOS | Windows | Linux |
|---|---|---|---|
| 语言 / 框架 | Swift 6 + AppKit | C# 12 + WPF，.NET Framework 4.8，界面全部用代码构建（不用需要编译的 XAML） | Rust + gtk4-rs |
| 工程 | `lemon-note-desktop/macos`（SwiftPM，产品名 LemonNote） | `lemon-note-desktop/windows`（`LemonNote.csproj`） | `lemon-note-desktop/linux`（Cargo） |
| 最低系统 | macOS 12 | Windows 10 1809（x64、ARM64） | GTK 4.6（Ubuntu 22.04、Debian 12、Fedora 36 起） |
| 第三方库 | 无 | 只允许 AvalonEdit（代码块编辑，MIT）；其余都用 WPF 自带控件与自绘 | gtk4、zbus（托盘）、serde_json |

- RPC 客户端、Scene 绘制、图标、托盘 / 菜单栏、在线升级、单实例、核心崩溃重启这些**直接从 lemi-desktop 对应平台复制后改名**。

### 14.2 主窗口布局（参考 Notion，与网页版电脑布局一致）

```
┌───────┬──────────────┬───────────────────────────────────────────────┬──────────────┐
│ 竖条  │ 侧栏 240px    │ 标签栏（多标签，§13.8）                          │ 右侧面板      │
│ 52px  │ 工作区切换器   │ 顶栏：面包屑 · 同步状态 · 协作者头像 · 分享 · … │ 320px 可拖宽   │
│ 智能体 │ 搜索 / 日记   │                                               │ 大纲/反链/出链│
│ 图谱  │ 收件箱 / 设置 │          页面（内容宽 708px 居中，全宽可选）       │ 标签/局部图谱 │
│ …     │ 书签          │                                               │ 评论/页面信息 │
│       │ 空间与页面树   │                                               │               │
│       │ 回收站 / 导入  │                                               │               │
└───────┴──────────────┴───────────────────────────────────────────────┴──────────────┘
```

- 智能体面板从最左竖条弹出，展开时挤窄右侧主区（同网页版，spec §13），可拖宽。
- 侧栏可折叠（Cmd/Ctrl+\），宽度可拖（200–480 px）；macOS 用全尺寸内容视图 + 透明标题栏，侧栏顶部留出红绿灯位置；Windows 自绘标题栏（与 Notion Windows 版一致：侧栏延伸到顶部，右上角三个窗口按钮）；Linux 用 GtkHeaderBar 合并进侧栏与主区顶部（客户端装饰）。三端视觉一致，只有窗口按钮按系统习惯。
- 设置是独立窗口（左侧分类列表 + 右侧内容，同 Notion 设置弹窗的样式，但用原生窗口），分类：我的账号 / 外观 / 编辑器 / 文件与链接 / 日记与模板 / 快捷键 / 智能体 / 工作区与同步 / 本机 MCP / 关于；连服务器且是管理员时另有：成员与用户 / 系统设置 / 模型 / 备份 / 审计 / 运行状态（与网页版设置中心逐项一致）。

### 14.3 设计令牌

三端从 `core.palette` 取颜色；字号、间距、圆角以本表为准（逻辑像素，按系统缩放）：

| 令牌 | 值 |
|---|---|
| 界面字体 | macOS：SF Pro + PingFang SC；Windows：Segoe UI + Microsoft YaHei UI；Linux：系统默认无衬线（Cantarell / Noto Sans CJK SC），可在外观里改 |
| 正文字体 | 默认同界面字体；可选衬线（New York / 宋体 / Noto Serif CJK）与等宽（SF Mono / Cascadia Mono / JetBrains Mono） |
| 字号 | 界面 14；正文 16（小号 14）；h1 30 / h2 24 / h3 20，字重 650（无 650 时用 600）；行高：正文 1.5，标题 1.3 |
| 页面标题 | 40，字重 700，上边距 80（有封面时 30），图标 78×78 |
| 页面内容宽 | 708（全宽时两侧各 96 边距） |
| 侧栏 | 宽 240，背景 `bg-soft`，行高 28（紧凑 26 / 宽松 30），行内边距 8，缩进每级 12，圆角 5，悬停 `bg-hover` |
| 块 | 段落上下内边距 3，块间距 2，拖动把手 18×24 在块左侧 −24 处，悬停才显示 |
| 圆角 | 3 / 4 / 6 / 10 |
| 弹出层 | `bg-elev`、阴影 `shadow-pop`、圆角 6，菜单项高 28 |
| 动画 | 120–200 ms，缓动 `cubic-bezier(.2,.8,.2,1)`；系统开启「减少动态效果」时关闭 |

浅色 / 深色与 7 种强调色同网页版 `tokens.css`（§12.2）。

### 14.4 功能清单（必须与网页版逐项一致，外加客户端专属）

以 lemon-note-console 的模块为准，实现时打开对应 Vue 文件对照（接口与行为照搬，界面用原生控件重新做）：

| 模块 | 网页版位置 | 要点 |
|---|---|---|
| 登录、首次设置 | `views/LoginView.vue`、`SetupView.vue` | 只用于服务器工作区；本地仓库免登录 |
| 侧栏与页面树 | `components/layout/*` | 空间切换、页面树懒加载、拖动排序与改父级（也能拖进分屏 / 标签栏）、右键菜单、新建页面 / 数据库、回收站、收件箱、书签、散落文件 |
| 页面 | `components/page/*` | 封面、图标、标题、属性、面包屑、全宽 / 小字 / 字体 / 锁定、历史版本对比与恢复、分享、导出、评论（段落批注与页面讨论）、复制链接 |
| 编辑器 | `components/editor/*` | spec §5.2 全部节点；斜杠菜单、块把手与块菜单、浮动格式栏、`@` 提及、`[[` 链接、拖拽上传、粘贴、Markdown 快捷输入、多块选择、查找替换（Cmd/Ctrl+F，客户端专属） |
| 数据库 | `components/database/*` | 七种视图、筛选排序分组、属性编辑、单元格编辑、行页面、公式、关联、汇总、图表视图 |
| 重内容 | `components/editor/nodes/*` | 全部原生：公式、Mermaid、Graphviz、图表、思维导图、白板、代码块着色 |
| 智能体 | `components/agent/*` | 会话列表、流式消息（Markdown 原生渲染）、思考、工具调用卡片、计划卡片、提问卡片、权限模式、停止、撤销本轮、引用（从页面树拖入、选中文字「添加到聊天」） |
| 设置 | `components/settings/*` | 全部页面（§14.2） |
| 导入导出 | `components/io/*` | 导入四种来源（本地路径直接选）、导出 Markdown / HTML（保存到本机） |
| 公开页 / 分享 | `views/PublicView.vue` | 客户端不需要渲染公开页；分享设置照做 |
| 客户端专属 | — | 工作区切换器、打开 / 新建仓库、导入 Obsidian 库、同步状态与拒收列表、多标签分屏、快速切换、命令面板、图谱、右侧面板、文件预览、本机 MCP、托盘 / 菜单栏、在线升级、Dock / 任务栏跳转列表（最近仓库与页面） |

### 14.5 编辑器实现要求

- 页面是一个虚拟化的纵向块列表：只为可见区域（上下各多一屏）创建原生视图，滚出去的回收复用；块高度先估算后测量并缓存。
- 每个文本块（含列表项、表格单元格、折叠标题、标注框里的段落）是一个原生文本编辑视图（macOS NSTextView / TextKit 2；Windows 自绘 TextBox 派生或 RichTextBox；GTK4 GtkTextView），支持富文本格式显示、输入法、拼写检查（可关）、系统查词 / 翻译菜单。行内提及、行内公式、标签胶囊用文本附件（NSTextAttachment / InlineUIContainer / GtkTextChildAnchor）显示。
- 跨块选择：鼠标从一个块拖到另一个块时转为块选择（整块高亮，同 Notion）；Shift+方向键跨块同理；块选择下 Cmd/Ctrl+C 复制为 Markdown + 纯文本 + HTML。
- 光标在块间移动：上下方向键在块首行 / 末行时移到上 / 下一块的对应水平位置。
- 撤销 / 重做：按页面维护撤销栈（界面持有，记录块级前后状态与选区），连续输入 500 ms 内合并为一步；撤销结果同样经块操作接口提交（CRDT 下撤销是新的编辑，不会撤掉别人的字）。
- 所有编辑命令走 `edit.apply`（§11）；界面只负责把结果画出来、提交、管理焦点与选区。

### 14.6 交互规范

- 键盘快捷键与 Notion / Obsidian 一致（macOS 用 Cmd，Windows / Linux 用 Ctrl），全部来自 `cmd.list` 的默认表，用户可改。
- 右键菜单、拖放（包括从系统拖文件进页面 = 上传附件，从页面拖附件出去 = 导出文件）、悬停预览（按住 Cmd/Ctrl 悬停在页面链接上显示页面预览浮窗，同 Obsidian 页面预览）。
- 错误与提示：底部居中轻提示（toast），3 秒消失；需要处理的放进页面顶部横条。
- 关闭窗口行为可选（同 Lemi §9.5）：直接退出 / 最小化到托盘（Windows、Linux）/ 缩到菜单栏（macOS）。默认：macOS 关窗不退出（Dock 图标保留，同一般 Mac 应用），Windows / Linux 直接退出。云端工作区有外箱时退出前提示「还有 N 项改动未上传，下次联网自动上传」（不阻止退出）。

### 14.7 客户端设置（`client.json`）

外观（主题、强调色、界面密度、正文字体、字号、减少动态效果）、编辑器（拼写检查、自动配对括号与 Markdown 符号、智能列表、Tab 缩进、显示块把手、默认全宽）、快捷键、语言、关闭窗口行为、启动时打开（上次的标签 / 日记 / 指定页面）、本机 MCP 端口、在线升级通道、布局（各工作区的标签与分屏）、最近仓库。

### 14.8 内存与资源（硬要求）

- 关闭标签 / 页面滚出可见区：对应的原生视图、Scene、位图、文本存储全部释放；不可见标签只留 `{ws, page, scroll, sel}`。
- 图片：按显示尺寸解码（不解码原图到内存）；位图缓存 LRU，总量 ≤ 64 MB；离开页面立即释放该页面的位图。
- Scene：只缓存可见块的；白板与图谱只保留当前视口的。
- 事件订阅、定时器、通知观察者、闭包捕获：每个视图控制器 / 窗口在释放时必须解除（macOS 用 weak self，Windows 解除事件处理器与 Dispatcher 定时器，GTK 断开信号）。各端写一个调试开关「资源计数」：统计存活的页面视图、块视图、Scene、位图数量，在「关于 → 诊断」里显示，用于自测。
- 核心：引擎按 §5.2 关闭；同步、投影、渲染的 goroutine 都有退出条件；`render` 缓存有上限；大文件（附件、导入）一律流式处理。
- 自测（§17）：脚本打开 / 关闭同一个大页面 50 次、切换工作区 20 次，前后内存差 < 10 MB。

### 14.9 Windows 实现约定（模块 G 的决定）

工程与构建
- `lemon-note-desktop/windows/LemonNote.csproj`：net48、C# 12（PolySharp 补语言特性）、AnyCPU 一个 exe 跑 x64 与 ARM64；第三方只有 AvalonEdit；PDF 预览用系统自带的 `Windows.Data.Pdf`（经 `Microsoft.Windows.SDK.Contracts` 引用，不带额外 DLL）。清单声明 PerMonitorV2、长路径、Windows 10 1809 起。
- 文案 `internal/desktop/strings/windows.{zh-CN,en}.json`（`win.*` 键，用词同 desktop.* 与网页版），编译时拷到 `Resources\strings`，核心起不来时启动失败页从这里取。
- 纯逻辑（JSON、RPC 帧、分数索引、块账本、撤销、文本差异、高度索引、快捷键、模糊匹配、时区）在 `windows.tests`（.NET 8 xunit，链接同一份源码）里测；界面在 macOS 上只做编译检查。
- `scripts/build-windows.sh`：产物名 `LemonNote-Desktop-<版本>-windows-<x64|arm64>-setup.exe` / `-portable.zip`（与服务端的 `LemonNote-<版本>-windows-amd64` 系列区分，核心在线升级按这个名字找资产）；交叉编译 `lemon-note-core.exe`（x64 / arm64）、编译界面、组装便携包 zip、可选签名、`installer/LemonNote.iss`（Inno Setup，按用户安装，文件夹右键「用柠檬笔记打开为仓库」，.md 只进「打开方式」，卸载时询问是否删客户端数据目录，仓库文件夹从不删除）、`SHA256SUMS-windows`。`--selftest` 在 Windows 上跑 `LemonNote.exe --selftest-ui <目录>`。
- 自测 `--selftest-ui <目录> [--vault <仓库>] [--rounds 50] [--switches 20]`：用临时数据目录启动真核心，主窗口放屏幕外，遍历页面、同一个大页面开关 50 次、切换工作区 20 次，前后完整 GC 比较私有内存（差 < 10 MB）与资源计数（页面视图、块视图、文本视图、Scene、位图、标签页回到起点），结果写 `report.json`，退出码 0 为通过。基准取「遍历完全部页面、关掉全部标签」之后（与结束时同一状态）；报告按阶段（loaded / after_traverse / after_open_close / after_switches / end）记私有内存、托管堆、句柄、GDI / USER 对象、资源计数，以及完整 GC 之后仍存活的视图对象（页面编辑器、文本框、分屏等，用弱引用统计；Dispose 了却回收不掉的对象在这里现形）；`--hold <毫秒>` 写完报告后停留，便于外部工具抓堆快照。消息泵收尾用 SystemIdle 优先级，空闲任务（拼写检查等）与真实消息循环一样会被处理。
- 输入链路排查：`--trace-input` 把组字开始 / 更新、提交输入、文本变化、编辑命令与暂存补插写进 `ui-windows.log`（INPUT 行），平时不写。

窗口与布局
- `WindowChrome` 自绘标题栏：侧栏与标签栏延伸到顶部，右上角三个窗口按钮共 138 px，最大化按钮回 `HTMAXBUTTON` 以支持 Windows 11 贴靠布局；标签栏在标题栏里，空白处可拖动窗口。
- 右侧面板一个面板多个页签（大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息），宽 320 可拖；状态按工作区记在 `client.json` 的布局里。
- 轻提示在窗口底部居中，3 秒消失；需要处理的（核心退出、磁盘上的文件被改、同步盘冲突）放页面顶部横条。
- 托盘：关闭行为选「最小化到通知区域」时关窗只隐藏，第一次弹气泡说明；托盘菜单：打开、今天的日记、快速切换、同步状态、退出。任务栏跳转列表：最近仓库（`--open-vault`）与最近页面（`--open-page <ws> <page>`），资源管理器传来的文件夹 / .md 路径直接打开。

与核心的约定（界面侧）
- 实时消息：打开页面 `page.open {ws, page}`（引用计数，同一页最后一个视图关闭才 `page.close`）；发消息 `ws.send {ws, type, data}`（`presence`、`client_tool_result`）。
- 导出用 `api.save {ws, path, query, to, name}`；保存对话框已确认覆盖时先删旧文件，免得核心另存为「 (2)」。
- 智能体运行事件用 `agent.watch {ws, run_id, after}`，事件经 `ws.event` 的 `run_event` 到达，`watch_end` 后运行还没结束就按最后的 `seq` 重新订阅；核心没有这个方法时每秒拉一次会话。
- 登录按 `server.login` 返回的 `stage` 走：`totp` → `server.mfa`；`totp_setup` → `server.totp_setup` 取密钥与二维码（核心编好的 `qr` 原生绘制）→ `server.totp_confirm`，完成后显示恢复码；`device_name` 传计算机名。
- 书签用 §15.1 最终口径 `/api/bookmarks`、`/api/bookmark-groups`（target 写 `page_id` / `block_id`），第一次 404 时退回 `/api/favorites`；日记与模板设置用 `/api/daily/settings`、`/api/templates/settings`，上级页面与模板用页面选择器选；`tz` 传 IANA 名（.NET Framework 没有转换函数，界面内置常用时区表，表外按整点偏移给 `Etc/GMT±N`）。
- 未链接的提及一键链接照 §15.1 在界面里做：取那一页，在匹配的块里把第一处标题或别名（不在代码、链接、代码块里）换成页面提及，带 `base_version` / `base_seq` / `base_data` 经块操作接口提交。
- 块提交按 §9.7 / §15.1 带 `base_version`、`base_seq` 与 `base_data`（块账本里记的上次确认内容），确认后以响应的 `data` 为准；`edit.text` 细粒度输入不受影响。
- 命令 id 用界面自带的表（`app.*`、`page.*`、`tab.*`、`pane.*`、`nav.*`、`view.*`、`right.*`、`daily.*`、`template.*`、`graph.open`、`agent.toggle`、`sidebar.toggle`、`editor.replace` 等），`cmd.list` 里 id 对得上的用核心的名字与默认快捷键覆盖。
- `edit.apply` 回 `not_implemented` 时，块级操作（在下面添加、删除、复制、上下移动、移到某处、粘贴纯文本与文件）在界面里做简化处理并照常提交，同时轻提示一次「核心还不支持」；文本内命令不做本地兜底。
- `render.*`、`mindmap.edit`、`whiteboard.edit / hit`、`code.tokens` 回 `not_implemented` 时：重内容显示源码与「这个构建还不能在本机绘制」占位（可编辑源码），代码块不着色；接上后无需改界面。
- `install_kind`：程序目录有 `unins*.exe` 报 `installer`；否则核心在旁边且没有 `LemonNote.pdb` 报 `portable`；开发目录不报（不提供在线安装）。
- `server.state` 单独记在工作区的服务器状态上（按 `seq` 丢旧的），不覆盖引擎状态；`auth_required` 时清掉账号显示登录入口，重新 `connected` 时重新载入；`ws.list` 的 `server` 字段同样处理。
- 图谱节点标题按核心的 `label_zoom` 显示（缩放 ≥ 它才画，0 总是画）；白板工具与视图图标用 `wb:*`、`view:fit`，另有抓手工具（H）。
- Scene 指令额外认 `t`（文字）、`k`（字形）与 SVG 路径字符串 `d`；白板编辑操作名按 `whiteboard.edit`：`create / move / resize / rotate / set_style / set_text / delete / duplicate / group / ungroup / layer / align / distribute`。
- 在线状态偏移按 §15.1 口径从叶子编号与叶子内 UTF-16 偏移换算，行内原子按 U+FFFC 计 1；顶层原子块偏移恒为 0。

数据库与智能体
- 行内数据库总显示标题行；筛选值格式同网页版；有排序时不允许拖动排序（同网页版）；画廊每次加载 60 张。
- 智能体面板第一次展开才连接；消息列表虚拟化，只为可见消息建视图；运行中的消息按帧合并重绘。

内存（§14.8）
- 资源计数种类：`page_view`、`block_view`、`text_view`、`scene`、`bitmap`、`bitmap_bytes`、`event`、`timer`、`window`、`tab`、`agent_store`，在「设置 → 关于 → 诊断」里显示，可开调用位置记录；位图缓存 LRU 64 MB，按显示尺寸解码，页面关闭时按页面令牌释放。
### 14.10 macOS 界面落地约定（模块 F 实现补充）

契约里没写死、macOS 端实现时定下的做法，Windows / Linux 端照此对齐：

- **工程**：`lemon-note-desktop/macos`（SwiftPM，产品 LemonNote，最低 macOS 12，界面库 LemonNoteKit 默认 MainActor 隔离）；打包 `lemon-note-desktop/scripts/build-macos.sh`：arm64 + x86_64 通用二进制，核心放 `Contents/Helpers/lemon-note-core`，兜底文案放 `Contents/Resources/strings/`，Bundle ID `cn.lemonit.lemonnote.desktop`（与服务器带界面版 `LemonNote.app` 区分），DMG 名 `LemonNote-Desktop-<版本>-macos-universal.dmg`；有 `MACOS_SIGN_IDENTITY` 时用证书签名（核心子程序、.app、DMG 都带安全时间戳 `--timestamp`，.app 与核心开 hardened runtime，可直接公证），否则临时签名（不带时间戳）。图标按网页版 favicon 现画。
- **文案**：`strings/macos.<语言>.json` 只放 macOS 专属的键（`mac.*`），扁平的「键 → 字符串」；网页版与 desktop 的键由核心合并下发，界面直接用（`settings.*`、`backup.*`、`desktop.*` 等）。
- **edit.apply 结果的应用**：返回的 `blocks` 整体替换请求里 `before + blocks + after` 的窗口（按顶层块 id 对齐），`changed` 只用于决定哪些块要重新提交；没有 `blocks` 时按 `changed` / `removed` 原地替换。
- **块提交**：`put` 一律带 `base_data`（上次确认的块内容）与 `base_seq`；返回的 `data` 作为新的已确认内容，与提交内容不同就把编辑器里的块原地换成它（组字中推迟）。
- **在线状态偏移**：`anchor` / `head` 按 §15.1 口径换算（文本块开头 1 + UTF-16 码元 + 行内原子 1）；跨块时另带 `anchor_block`。页面频道用核心 `page.open` / `page.close`，发送用 `presence.send`；开发桥接（无核心二进制时）用 `ws.subscribe` / `ws.unsubscribe` / `ws.send`。
- **命令 id**：菜单与快捷键设置用核心 `cmd.list` 的命名空间 id（`nav.quick_switch` 等）；用户改的快捷键按核心 id 存进客户端设置 `shortcuts`，界面内部另有别名表把它映射到自己的处理函数。核心命令表之外的客户端命令（复制链接、导入等）沿用界面 id。
- **最近页面**：客户端设置 `ui.recent_<ws>`（最多 30 条，快速切换空查询时列出）；侧栏展开状态 `ui.expanded_<ws>`；当前空间 `ui.space_<ws>`；标签与分屏布局存 `layouts.<ws>`（`{root: 分屏树, active}`，每个标签 `{kind: page|graph|file|welcome, target, title, pinned, state: {scroll, sel}}`）。
- **设置窗口**：左侧顶部是工作区选择（设置作用于所选工作区，不必是当前打开的），分组「本机」（外观、编辑器、快捷键、启动与窗口、关于）/「<工作区名>」（服务器：我的账号、安全、访问令牌、日记与模板、智能体、空间、工作区与同步；本地仓库：文件与链接、日记与模板、智能体（含模型与密钥）、工作区与同步、本机 MCP）/「系统管理」（服务器管理员：用户、系统设置、智能体与模型、备份、审计日志、运行状态，与网页版逐项一致）。日记与模板设置一律走 `/api/daily/settings`、`/api/templates/settings`（§6.7 唯一真源，界面不写 `vault.json`）。
- **外观即时生效**：强调色、主题只重画；密度、正文字体与字号、显示块把手、默认全宽会重建当前标签内容（保留滚动与选区）。缩放命令（`view.zoom_*`）在客户端改正文字号（12–24），不做整窗缩放。
- **重内容**：主路径是核心（`render.*` 排版、`mindmap.edit`、`whiteboard.edit` / `whiteboard.hit`、`graph.get` 带布局与 `label_zoom`，`code.tokens` 着色）；数据库来源的图表先经 `POST /api/charts/query` 取 option 再交给 `render.chart`。核心回 `not_implemented` 时（旧核心、开发桥接）思维导图与白板才由界面原生排版绘制、图谱才由界面做力导向，其余重内容显示源码与提示。智能体运行用 `agent.watch` 逐条推送，没有时才轮询。
- **视觉**：标签栏高 36，标签宽 120–220，激活标签与内容同底色、其余透明；面包屑超过 4 级时中间折叠成「…」（点开列出）；侧栏分节「书签（含分组）/ 分享给我 / 页面」，书签分组可新建、改名、删除、拖入；右侧面板宽 320 可拖；代码着色 8 类颜色取 Palette 的 syntax 表；设置窗口内容宽 600，行高 ≥ 28，说明一律放 i 气泡。白板工具与视图按钮用核心的 `wb:*`、`view:fit`（§12.2）；图标的线宽按核心给的 `sw`（缺省 1.6）。
- **资源计数**：「设置 → 关于 → 资源计数」打开后每秒刷新：存活的页面视图、块视图、叶子文本视图、Scene、位图（张数与字节）、图谱、预览、编辑器窗口与进程内存；`--selftest-ui <目录>` 打开 / 关闭最大页面 50 次、切换工作区 20 次，前后内存差写进 `<目录>/report.json`。

### 14.11 Linux 实现约定（模块 H 的决定）

工程与构建
- `lemon-note-desktop/linux`（Cargo，程序名 `LemonNote`）：gtk4-rs 0.10（特性 `v4_6`，GTK 4.6 起）、pangocairo、zbus（托盘 StatusNotifierItem）、serde_json、async-channel、libc；RPC、Scene、图标、托盘、单实例、核心崩溃重启从 `lemi-desktop/linux` 复制后改名。核心路径：环境变量 `LEMON_NOTE_CORE`，否则程序同目录的 `lemon-note-core`。
- 文案 `internal/desktop/strings/linux.{zh-CN,en}.json`（`linux.*` 键）；核心起不来时启动失败页用界面内置的几条兜底文案。
- `scripts/build-linux.sh [--arch x86_64|aarch64|all] [--only tar|deb|rpm] [--selftest] [--no-docker]`：宿主机交叉编译 `lemon-note-core`（`CGO_ENABLED=0`，版本与 ldflags 用 `scripts/lib.sh`），界面在构建镜像 `lemon-note-gtk-build:<架构>`（`linux/docker/build.Dockerfile`，Ubuntu 22.04 + GTK 4.6，缓存卷 `lemon-note-gtk-cargo-registry`、`lemon-note-gtk-target-<架构>`）里编；组装成 `/opt/lemon-note/{LemonNote, lemon-note-core, install-kind, share/}`，`/usr/bin/lemon-note-desktop` 链接、菜单项 `cn.lemonit.LemonNote.desktop`、AppStream `cn.lemonit.LemonNote.metainfo.xml`、hicolor 图标（16–512 PNG 由 rsvg-convert 从 SVG 生成 + scalable SVG）。产物 `LemonNote-Desktop-<版本>-linux-<x86_64|aarch64>.{tar.gz,deb,rpm}` 与 `SHA256SUMS-linux-desktop`。deb / rpm 的版本号把预发布的 `-` 换成 `~`（`0.1.0-dev` → `0.1.0~dev`）。
- 与服务器带界面版（Wails，`scripts/package-linux.sh`：deb 包名 `lemon-note`、`/usr/bin/lemon-note-gui`、`/usr/share/doc/lemon-note`）可以同时安装：原生客户端的 deb / rpm 包名是 `lemon-note-desktop`，命令 `/usr/bin/lemon-note-desktop`（不占用服务器命令行程序的名字 `lemon-note`），文档目录 `/usr/share/doc/lemon-note-desktop`，桌面项与图标 id `cn.lemonit.LemonNote`（带界面版是 `cn.lemonit.note`）。
- AppImage（`--only appimage`，默认与另三种一起出）：AppDir 根目录放 `AppRun`（`exec usr/lib/lemon-note/LemonNote "$@"`）、`cn.lemonit.LemonNote.desktop`、256 像素图标与 `.DirIcon`；界面与核心都在 `usr/lib/lemon-note/`（界面按自己的路径找同目录的核心），`usr/share/` 放 hicolor 图标、桌面项与 AppStream。**不打包 GTK**，用系统的（与主流 GTK 应用的 AppImage 做法一致）：最低要求 GTK 4.6，且 glibc 不低于构建机（CI 在 Ubuntu 24.04 构建，即 glibc 2.39：Ubuntu 24.04、Debian 13、Fedora 40 起）。工具固定版本：appimagetool 1.9.1 与 type2 运行时 20251108，从官方 GitHub Release 下载并核对 sha256（脚本里写死），`--runtime-file` 指定运行时、`--no-appstream`；容器与 CI 没有 FUSE，用 `APPIMAGE_EXTRACT_AND_RUN=1` 运行工具。也可用 `APPIMAGETOOL` 指定现成的工具、`LN_TOOLS_DIR` 指定下载缓存。AppImage 里不放 `install-kind` 文件，界面按运行时设的 `APPIMAGE` / `APPDIR` 报告 `appimage`。
- 依赖：deb `Depends: libgtk-4-1 (>= 4.6)`，`Recommends: libpoppler-glib8, libgtk-4-media-gstreamer`；rpm `Requires: gtk4 >= 4.6`，`Recommends: poppler-glib`（`AutoReqProv: no`，核心是静态程序）。
- 程序目录里的 `install-kind` 文件写 `tarball` / `deb` / `rpm`，界面读它作为 `core.hello` 的 `install_kind`（在线升级据此决定替换方式）；在 AppImage 里运行（设了 `APPIMAGE`、`APPDIR` 且程序在 `APPDIR` 下）时报告 `appimage`。在线升级在核心 `update_enabled: false` 时只显示当前版本与「这个构建没有启用在线升级」，不检查、不显示按钮。
- 自测 `LemonNote --selftest-ui <目录> [--vault <仓库>] [--lang zh-CN|en]`：用临时数据目录启动真核心，建示例页面（或打开给定仓库），截图 01–13（含 02b 重内容），编辑冒烟（输入、回车拆块、提交），虚拟化检查（400 块的大页面只为可见附近建视图），同一大页面开关 50 次、切换工作区 20 次，前后 `malloc_trim` 后比较私有内存（`/proc/self/smaps_rollup` 的 Private_*，差 < 10 MB）与资源计数（等计数连续两次不变再取起点与终点），结果写 `report.json`，退出码 0 为通过。仓库被宿主机占用（`vault_locked`）时自测自动 `take_over`。容器里跑：`xvfb-run` + `dbus-run-session`，`GSK_RENDERER=cairo`。

窗口与布局
- 客户端装饰：隐藏系统标题栏，竖条 52 + 智能体面板 | 侧栏 | 工作台 | 右侧面板用嵌套 `GtkPaned`；标签栏所在行是 `GtkWindowHandle`（空白处拖动窗口），右上角 `GtkWindowControls`（按系统设置显示按钮）。窗口大小、侧栏 / 右侧面板宽度与开关记在 `ui.linux_window`。
- 客户端设置的界面自有键一律放 `ui` 下的第一层独立键（核心只按第一层合并 `ui`）：`ui.linux_window`、`ui.linux_zoom`（界面缩放）、`ui.linux_space_<ws>`（当前空间）、`ui.linux_expanded_<ws>`（页面树展开）、`ui.linux_agent_conv_<ws>`（智能体当前会话）；主题写顶层 `theme`，密度 `appearance.density` 取 `compact|comfortable|spacious`，界面字体 `appearance.ui_font_family`，启动时打开 `startup_open`（`last_tabs|daily|page`）与 `startup_page`（`<ws>:<page_id>`），标签与分屏 `layouts.<ws>`。
- 页面树是虚拟化的 `GtkListView`，行的键里带展开状态（`pg:<深度>:<id>:<open>`），折叠箭头随重建刷新；行右侧的「…」「+」悬停才显示，不挤占标题。
- 页面内容列宽 708 + 左侧把手栏 48（`GUTTER`）居中；查找栏在滚动区上方。文本块是 `GtkTextView`，建好后与布局变化时补一次延迟 60 ms 的 `queue_resize`（GTK 4.6 在分配过程中丢掉的重新测量会让文本视图停在旧高度，表现为大页面 / 数据库标题空白）。
- 托盘（StatusNotifierItem，没有托盘宿主时不显示）：显示窗口、新建页面、立即同步、待上传数、退出。关闭行为同 §14.6（默认直接退出）。

与核心的约定（界面侧）
- 实时：`page.open` / `page.close {ws, page}`（引用计数），在线状态 `presence.send`，偏移按 §15.1 口径（每个文本块开头计 1，再加 UTF-16 单位，行内原子计 1），另带 `leaf` 便于同端精确定位；`ws.send {ws, type, data}` 只用于 `client_tool_result`。
- 块提交按 §9.7 带 `base_version`、`base_seq`、`base_data`，响应有 `data` 时以它为准；撤销遇他人改动走 `edit.merge3`；远端 `seq` ≤ 已知的丢弃。
- 服务器工作区：接 `server.state`（`seq` 小于已知的丢弃），当前工作区变成 `auth_required` 时弹一次登录；切换到未登录的服务器工作区先登录；`server.login` 带 `device_name`（主机名），按 `stage` 走 `totp` → `server.mfa`、`totp_setup` → `server.totp_setup`（`qr` 原生绘制）→ `server.totp_confirm`、`must_change_password` → `server.change_password`。
- 导出用 `api.save {ws, path: /api/pages/{id}/export, query, to: 目标文件夹, name}`，保存对话框已确认覆盖时先删旧文件；老核心没有 `api.save` 时退回经 `api` 取内容再写文件。
- 日记与模板设置只走引擎接口 `GET|PUT /api/daily/settings?space=`、`/api/templates/settings?space=`（本地仓库与服务器相同，整体 PUT，`vault.json` 由核心投影，界面不写）；上级页面与日记模板用页面选择器选，空表示空间根目录；「启动时打开今天的日记」读日记设置的 `open_on_start`。
- 书签用 `/api/bookmarks`（块书签 `kind: "block"`），404 时退回 `/api/favorites`；未链接的提及一键链接照 §15.1 在界面里做（取那一页、把块里第一处标题或别名换成页面提及、带 `base_data` 提交）。
- 图谱：用 `graph.get` 的坐标与颜色，标题按节点的 `label_zoom` 显示（缩放 ≥ 它才画，0 总是画）；核心没有布局（`laid_out: false` 或节点都在一点）时界面先做一次简单力导向兜底，老核心没有 `label_zoom` 时按缩放 > 0.7 或节点少于 60 个显示。白板工具与「适应窗口」用 `wb:*`、`view:fit` 图标。
- 重内容：`render.*`、`mindmap.edit`、`whiteboard.hit / edit`、`code.tokens` 回 `not_implemented` 或未知方法时显示源码与占位；Scene 认 `t` / `k` 两种类型键、SVG 路径字符串 `d`、`glyph` + 场景字形表、`image`。块公式按场景自然宽度居中显示。
- 图标：`core.icons` 的部件线宽取部件 `sw`，没有时取图标级 `sw`，再没有用 1.6。
- 换深浅色（手动或跟随系统门户）、强调色：先 `core.set_theme`、再 `core.palette`，到了以后才重载样式并通知各视图重画（连续切换只认最后一次）；重内容请求都带当前 `theme`（图谱另带 `accent`），公式等颜色参数取新调色板；界面侧不缓存绘制指令，代码着色标签随调色板改色。启动时设置里的主题与握手时报的系统深浅色不同，握手后补一次 `core.set_theme`。自测核对深色→浅色→深色→浅色每次的调色板与重内容文字颜色。
- 文件预览：图片按显示尺寸解码；PDF 运行时 `dlopen("libpoppler-glib.so.8")`（可选依赖，只渲染可见页），没有时只给「用默认程序打开」；音视频用 `GtkVideo` + `GtkMediaFile`（GStreamer 媒体后端可选）。

内存（§14.8）
- 资源计数种类：`page_view`、`editor`、`block_view`、`text_view`、`scene`、`scene_editor`、`scene_image`、`bitmap`、`db_view`、`db_rowprops`、`tab_view`、`graph_view`、`file_preview`、`pdf_doc`、`comments_panel`、`agent_message`、`palette`、`subscription`，在「设置 → 关于 → 诊断」里显示；位图缓存 LRU 64 MB，按显示尺寸解码，按页面令牌释放；退出时先清工作台再断开主窗口引用，计数在线程局部存储析构后不再访问。

## 15. 网页版改动（lemon-note-console）

- 块同步（`components/editor/blockSync.ts`）：提交带 `base_seq`，收到响应用合并后的 `data` 更新已确认状态；编辑中的块收到远端改动：提交本地改动后用服务器合并结果替换（保持光标，用文本差异映射光标位置），保证不丢本地输入。
- 在线状态与光标：发送 / 接收 `presence`，画协作者光标与头像。
- Obsidian 功能：页面属性、右侧面板（大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 页面信息）、书签分组、快速切换、命令面板、日记、模板、标签胶囊与标签页、全库图谱页（网页用 Canvas 2D 照核心同一份布局结果画：服务器新增 `GET /api/graph`，由服务端调用同一个布局函数）、散落文件显示。
- 设置里「登录设备」列出客户端设备令牌。

### 15.1 网页版实现约定（模块 E 落地时补充）

- **块同步**：`put` 同时带 `base_version`（旧服务器用）与 `base_seq`；`base_seq` 取该块最近一次确认的 `seq`。块还没有 CRDT（已确认 `seq` 为 0）时另带 `base_data`（已确认的块内容），服务器据此做三方合并。响应的每条结果读 `{id, version, seq?, data?, conflict?, deleted?}`：有 `data` 就以它作为已确认内容，它与提交内容不同（服务器合并进了别人的字）时把编辑器里的块原地换成它。
- 已确认内容换进编辑器时只替换真正变了的区间（块展平成记号做最小差异，逐段替换，光标、选区随映射移动）；替换不成立时退一步整段替换，再不行整块替换。输入法组字期间推迟到组字结束。
- 提交在路上时又打了字：以「提交的内容」为基准，对「当前内容」与「服务器合并结果」做三方合并（任一方删掉的删掉，双方插入都保留，同一处远端在前、本地在后，相同插入只留一份），把结果换进编辑器并接着提交。合不出合法结构时保留本地版本、下次提交，并给「结构性冲突」轻提示。
- 远端 `blocks` 消息里 `seq` 不大于已确认 `seq` 的直接丢弃；编辑中或提交中的块收到远端改动时不直接替换，而是立即提交本地，用服务器合并结果替换。`conflict: true` 只当作结构性冲突提示，不再有「写者胜」提示。
- **在线状态**：发送 `{type:"presence", data:{page, state}}`，`state = {block, anchor, head, color, name, anchor_block?}`；`anchor` 与 `head` 不在同一块时 `block` 是 head 所在块、`anchor_block` 是 anchor 所在块。偏移口径（与 CRDT 序列一致）：块内按文档顺序，每个文本块开头计 1（段落标记），每个 UTF-16 码元计 1，每个行内节点（提及、行内公式、换行）计 1，块内原子节点计 1，容器的开头结尾不计；顶层是原子块时偏移恒为 0。每 10 秒重发一次当作心跳，离开页面发 `state: null`；收到陌生连接的在线状态时立即回发一次（不必等心跳），也接受服务器的 `presence.list`。头像只显示别人（同一人多个窗口合并成一个），点头像滚到其光标处。
- **页面属性**：`PATCH /api/pages/{id}` 带整份 `props: {键: {type, value}}`（不是逐键补丁），响应带回 `props`；`GET /api/pages/{id}` 的 `props` 对普通页面同此结构（只给值时网页按值推断类型）。
- **书签**：沿用 `/api/favorites` 前缀。`GET /api/favorites` → `{items: [{id, kind, target, title, group_id, position, page?}], groups: [{id, name, position}], pages}`（`pages` 留给旧客户端）；`POST /api/favorites {kind, target, title?, group_id?}` → `{item}`；`PATCH /api/favorites/{id} {title?, group_id?, position?}`；`DELETE /api/favorites/{id}`（`id` 是书签 id，旧数据里页面书签的 id 也可以是页面 id）；分组 `POST /api/favorites/groups {name}` → `{group}`、`PATCH /api/favorites/groups/{id} {name?, position?}`、`DELETE /api/favorites/groups/{id}`（组里的书签移到未分组）。`target`：page `{page}`、block `{page, block}`、search `{query}`、graph `{query: 图谱页地址参数}`。书签变化时服务器推 `{type:"favorites"}`，网页重新拉取。
- **日记与模板设置**：`GET /api/spaces/{id}/settings` → `{daily: {folder, format, template, open_on_start}, templates: {folder, date_format, time_format}}`，`PUT` 同结构整份保存；`folder` / `template` 是页面 id，空串表示空间根 / 不用模板。「上一篇 / 下一篇日记」网页在页面树里按日期格式解析日记文件夹下的标题自己算，不需要接口。「插入模板」在浏览器里替换变量后插到光标处（随普通块提交）；「从模板新建页面」先建空页面再 `POST /api/templates/apply`，服务器没有这个接口时退回 `POST /api/pages` 的 `template_id`。
- **链接 / 标签 / 图谱接口的查询参数**：`GET /api/links/{page}` 的 `blocks[].snippet`、`unlinked[].snippet` 按纯文本显示（带标签会被去掉）。`GET /api/tags?space=` 可以给树（`children`）也可以给扁平列表（`tag` 为完整路径）。`GET /api/tags/{tag}/pages?space=` → `{pages: [PageMeta 或 {meta, snippet}]}`。`GET /api/graph?scope=all|local&space=&page=&depth=&tag=…&folder=…&tags=0|1&attachments=0|1&orphans=0|1&unresolved=0|1&w=&h=&pinned=<JSON>` → `{nodes: [{id, title, kind, x, y, r, color?}], edges: [{a, b}]}`；`tags` 是「显示标签节点」开关，过滤用重复的 `tag`。
- **未链接的提及一键链接**：网页自己做：取那一页、找到块里第一处标题或别名（不在代码、链接里），换成页面提及，带 `base_seq` 经块操作接口提交。
- **标题搜索**：`GET /api/search?mode=titles&q=&limit=` → `{results: [{meta, alias?, path?}]}`，按相关度排好序；网页再与本地页面树的模糊匹配合并（本地不做拼音）。
- **散落文件**：`GET /api/spaces/{id}/tree?files=1` 额外返回 `files: [{id, page_id, name, size, mime}]`，`page_id` 为空表示在空间根。预览：图片、音视频直接用 `/api/files/{id}`；PDF 取成 blob 再嵌入（附件接口带沙箱 CSP，浏览器的 PDF 阅读器在里面打不开）；纯文本最多显示 200 KB；下载用 `?download=1`。
- **快捷键**：命令面板 Mod+K / Mod+Shift+P，快速切换 Mod+O，全文搜索 Mod+Shift+F（原来的 Mod+K 搜索改为命令面板），右侧面板 Mod+Shift+\\。浏览器无法拦截的组合（Mod+Shift+I、Mod+Shift+T 等）不作默认快捷键，命令都能从面板执行。
- **块比较与提交的紧凑形式**：网页比较块是否变化时，两边都先去掉值为 null 或等于 TipTap 结构默认值的属性再比（原生端 / 编辑语义核心建的紧凑块不会被整块重写）；提交时只去掉 null，默认值照写（避免另一端对缺省值理解不同，例如折叠块的 `open`）。
- **斜杠菜单与编辑语义对齐（§11.8）**：补上折叠标题 1–3、同步块、提及、日期、行内公式（`editcore/slash.go` 里这 7 项的 `web` 已改为真，只改了这一处）；列表、待办、引用、标注框、折叠块、折叠标题、代码块一律「转换当前块并保留文字」（已经是该类型时不再切换回去；列表项第一段等结构不允许处退回插入新块）；顶层块被包进列表、引用、标注框、折叠块时沿用原顶层 id，里面的段落换新 id。链接标记不向后延续（`inclusive: false`）。
- **书签、日记模板、图谱的最终接口以服务端为准**（模块 B）：书签 `GET/POST /api/bookmarks`、`PATCH/DELETE /api/bookmarks/{id}`（排序用 `after_id` / `first` / `move`，target 里是 `page_id` / `block_id`）、分组 `/api/bookmark-groups`；日记设置 `GET/PUT /api/daily/settings?space=`（`parent_id, format, template_id, open_on_start`）、模板设置 `/api/templates/settings?space=`（`parent_id, date_format, time_format`）；`POST /api/daily {space, date?, direction?: prev|next, tz}`；`POST /api/templates/apply {template, page? | new_page: {space_id, parent_id, title}, tz}`；按标签找页面 `GET /api/tags/pages?tag=&space=`；图谱参数 `show_orphans / show_attachments / show_tags / show_unresolved / tags=a,b`。本节上面几条里与此不同的写法作废。图谱 `laid_out: false`（公共引擎布局还没接上）时网页在浏览器里先做一次力导向布局；「只看某页面下」在浏览器里筛。
- **设备令牌**：网页「设置 → 安全 → 客户端设备」用 `GET /api/me/devices` 列出、`DELETE /api/me/devices/{id}` 撤销；「访问令牌」列表不显示 `kind = device` 的令牌。

## 16. 构建、发布与仓库布局

```
lemon-note/
  docs/desktop.md                         本文
  lemon-note-service/
    cmd/lemon-note/desktop.go             desktop 子命令
    internal/desktop/                     RPC、工作区、服务器直连、MCP 监听、在线升级、文案
    internal/vault/                       仓库格式、投影、读回、文件监视、仓库附件适配器、仓库设置
    internal/crdt/                        块文档 CRDT
    internal/sync/                        服务端同步接口 + 客户端同步引擎（client 子包）
    internal/editcore/                    编辑语义
    internal/linkindex/                   链接、标签索引、图谱数据
    internal/render/                      公共引擎（自 Lemi 复制并扩展：tex（公式）、graphviz、whiteboard、rough、mindmap、graph、code、raster）
  lemon-note-desktop/
    macos/  windows/  linux/  scripts/    三端界面与打包脚本（结构同 lemi-desktop）
  .github/workflows/build.yml             增加三端客户端构建与打包
```

- 产物：macOS 通用 DMG（arm64 + x86_64）；Windows x64 / ARM64 安装包与免安装 zip；Linux x86_64 / aarch64 的 deb、rpm、tar.gz、AppImage（AppImage 不带 GTK，要求系统有 GTK 4.6 以上、glibc 2.39 以上，见 §14.11）。核心按平台编译后放进各自安装包。
- 发布：随服务端同一个 Release（每次推送 main 全部通过即发布，同 spec §15）。原生客户端资产一律 `LemonNote-Desktop-<版本>-<平台>-<架构>.<扩展名>`：`macos-universal.dmg`、`windows-<x64|arm64>-setup.exe`、`windows-<x64|arm64>-portable.zip`、`linux-<x86_64|aarch64>.<deb|rpm|tar.gz|AppImage>`；安卓 `LemonNote-Android-<版本>.apk`；Wails 托盘版服务端的 `LemonNote-<版本>-…` 不变（两者靠 `-Desktop-` 区分，在线升级只认前者）。
- CI（`.github/workflows/build.yml`，模块 C 接线，脚本归各端模块）：`desktop-macos`（macos 运行器，`lemon-note-desktop/scripts/build-macos.sh` 出 DMG，核心自测）、`desktop-windows`（windows 运行器，`build-windows.sh --arch all --installer --test`：核心按架构交叉编译、net48 界面、Inno Setup，x64 / ARM64）、`desktop-linux`（ubuntu x86_64 与 ubuntu-arm aarch64，跑 `lemon-note-desktop/scripts/build-linux.sh`，要求出 deb / rpm / tar.gz；脚本进 main 之前这个任务只提示跳过）、`android`（`build-android.sh release`）、`ios`（`build-ios.sh Release` 未签名构建检查，不出资产）。全部通过才发布；版本号带 `-`（如 `0.2.0-beta.1`）时发成 GitHub 预发布。配置了 `RELEASE_SIGNING_KEY` 时公钥编进各端核心（`ln_ldflags`），`SHA256SUMS` 覆盖全部资产并签出 `SHA256SUMS.sig`。macOS 客户端的公证步骤目前允许失败（打包脚本用 `--timestamp=none` 签名，公证要求安全时间戳）。
- 在线升级：照 Lemi §11.4（Ed25519 签名清单、后台下载、替换重启），签名私钥放仓库 Secrets，没配置时关闭在线升级。
- 签名：macOS 有证书就签名公证，没有就临时签名；Windows 有证书就签。

- 在线升级实现说明（模块 C，`internal/selfupdate` + `internal/desktop/update*.go`；协议、字段、联网规则、错误码与界面流程照 Lemi §11.4，下面只写不同之处）：
  - 签名与公钥：Release 附带 `SHA256SUMS` 与 `SHA256SUMS.sig`（Ed25519 签 `SHA256SUMS` 原始字节，内容是签名的标准 base64）。公钥构建时经 `-ldflags "-X github.com/LemonITCN/lemon-note/lemon-note-service/internal/selfupdate.releasePublicKey=<base64>"` 写入，`scripts/lib.sh` 的 `ln_ldflags` 在设置了 `LEMON_NOTE_RELEASE_PUBKEY` 时自动加上。CI：仓库 Secret `RELEASE_SIGNING_KEY`（32 字节种子的 base64，`go run ./internal/selfupdate/releasesign keygen <目录>` 生成）存在时，`cli`、`macos` 任务用 `releasesign pubkey` 算出公钥编进核心，`release` 任务用 `releasesign sign` 签出 `SHA256SUMS.sig` 一起上传；没配置时跳过。私钥用于正式发布后不要更换（换了以后旧客户端验不过新签名，只能手动下载）。
  - 没有公钥的构建（本机开发版、没配 Secret 的 CI）：`update.check` / `update.download` / `update.apply` 一律回 `update_unavailable`（`extra.reason = "unsigned_build"`），不联网；`core.hello` 的 `update_enabled: false`（有公钥且不是移动模式时为 `true`）。移动模式下 `update.*` 回 `unsupported`。
  - 版本：GitHub `LemonITCN/lemon-note` 版本列表里 `v*` 标签中版本号最大的正式版（草稿、预发布不算；CI 构建号版本 `0.1.0.42` 按数字段比较）。不接受降级与同版本。客户端设置 `update_channel`：`stable`（默认）只看正式版，版本号带预发布标记的也跳过；`beta` 连 GitHub 预发布一起比，取版本号最大的；`off` 不自动检查（用户点「检查更新」仍按正式版查）。换了通道后上次的查询结果作废、下次立即重新查询。自动检查还受 `check_update` 控制。
  - 安装包与安装方式（`install_kind` 共七种：`app_bundle`、`installer`、`portable`、`deb`、`rpm`、`tarball`、`appimage`——Linux 界面按自己的安装方式在 `core.hello` 里报告，从 AppImage 运行时报 `appimage`；文件名与各端打包脚本逐字一致，Go 的 `amd64` / `arm64` 在 Windows 写成 `x64` / `arm64`、Linux 写成 `x86_64` / `aarch64`）：

| install_kind | 安装包 | 安装办法 |
|---|---|---|
| `app_bundle` | `LemonNote-Desktop-<版本>-macos-universal.dmg` | 挂载 DMG，拷出 `LemonNote.app`，代码签名须与当前 .app 同一签名身份，新核心 `Contents/Helpers/lemon-note-core version` 对得上，原子交换后 `open` 重新打开 |
| `installer` | `LemonNote-Desktop-<版本>-windows-<x64\|arm64>-setup.exe` | 静默运行（Inno Setup 参数 `/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CLOSEAPPLICATIONS /SP- /LOG=…`），再打开 `LemonNote.exe` |
| `portable` | `LemonNote-Desktop-<版本>-windows-<x64\|arm64>-portable.zip` | 解压到程序目录旁的临时目录，须有 `LemonNote.exe` 与 `lemon-note-core.exe` 且新核心版本对，整目录交换后打开 |
| `tarball` | `LemonNote-Desktop-<版本>-linux-<x86_64\|aarch64>.tar.gz` | 解压到程序目录旁的临时目录，须有界面程序 `LemonNote` 与 `lemon-note-core` 且新核心版本对，整目录交换后打开（Linux 客户端的目录布局以它的打包脚本为准，进 main 后核对） |
| `appimage` | `LemonNote-Desktop-<版本>-linux-<x86_64\|aarch64>.AppImage` | 位置取 AppImage 运行时设的 `APPIMAGE`（核心在 `APPDIR` 下的相对路径经 `--core` 传给替换程序）；新文件拷到原文件旁，`--appimage-extract <核心路径>` 解出核心检查版本，再改名替换原 `.AppImage`，打开新的 |
| `deb` | `LemonNote-Desktop-<版本>-linux-<x86_64\|aarch64>.deb` | 下载校验后给出 `sudo apt install '<路径>'`（没有 apt 时 `sudo dpkg -i`），`action: manual` |
| `rpm` | `LemonNote-Desktop-<版本>-linux-<x86_64\|aarch64>.rpm` | 下载校验后给出 `sudo dnf install '<路径>'`（或 zypper / `rpm -U`），`action: manual` |

  - 替换程序：`lemon-note-core desktop-update --data … --kind … --package … --sha256 … --version … --target … [--core …] --wait-pid <界面> --wait-pid <核心> [--relaunch …]`，由 `update.apply` 把核心拷到 `<数据目录>/update/helper-*/` 后独立启动（Unix 新会话、Windows 脱离控制台与作业对象）；同一时间只运行一个（`update/helper.lock`）。流程：等界面与核心退出（最多 10 分钟）→ 再核对 SHA-256、拒绝降级 → 按上表安装（检查都在临时目录里做，失败保留原程序）→ 写 `update/last.json`（`{ok, from, to, message, at}`，`message` 只有中文）→ 重新打开 → 删掉自己。日志 `<数据目录>/logs/update.log`。核心下次启动时读走 `last.json`，`core.hello` 带 `updated: {from, to, at}` 或 `update_error: {version, message, at}`，并清理用过的替换程序、半截文件与不比当前新的安装包。
  - 下载进度：`update.download {op}` 发 `file.progress {op, done, total, finished?}`（最多每 100 毫秒一次）。

## 17. 自测与验收

- Go：`go test ./...` 全绿；`internal/crdt` 随机并发测试；`internal/vault` 往返测试（引擎 → 文件 → 引擎无损，外部编辑读回、改名、移动、删除、冲突副本）；`internal/sync` 端到端测试（一个服务器 + 三个客户端副本，随机在线 / 离线编辑同一组页面，最终一致且无字丢失；权限收回、拒收、托管续传）；`internal/editcore` 测试向量；`internal/render` 金样例。
- 核心自测：`lemon-note-core desktop --selftest`（同 Lemi）跑通 RPC 全部方法的冒烟。
- 三端：各端有 `--selftest-ui` 开关：自动打开测试仓库、遍历页面、打开 / 关闭标签、切换工作区，输出资源计数与内存，判定 §14.8 的内存要求。
- **验收用例**：把 `~/Downloads/柠檬笔记验收/我的笔记（副本）`（Obsidian 库，含 Notion 迁移来的 197 个页面、2 个数据库、`.base`、大量附件与压缩包）用「导入 Obsidian 库」转换成新仓库，三端打开后：页面树、标题图标、正文排版、标注框、代码块、图片、附件、数据库视图、链接与反向链接全部正确美观；导入报告里没有未说明的降级。另把该仓库托管到本机起的测试服务器，两个客户端 + 网页版同时编辑同一页面，验证字符级合并与断网补传。

## 18. 分期与分工

不分期交付，全部完成后交给用户。工作按下列模块并行（每个模块的负责者在自己的 git 工作树里开发，按本文接口对接，由总负责人合并与对账）：

| 模块 | 内容 |
|---|---|
| A crdt | §10 全部 |
| B sync | §9 服务端与客户端同步引擎、设备令牌、在线状态、§9.7 块操作扩展、§13 的服务端接口（属性、链接索引、标签、书签、日记、模板、图谱、散落文件） |
| C core | §3–§8 核心：RPC、工作区、桌面模式引擎、仓库格式与投影读回、导入（含 Obsidian 补充转换）、本机 MCP、文案图标颜色、命令表、在线升级 |
| I editcore | §11 编辑语义（`internal/editcore`、`edit.*` 方法的纯函数部分） |
| D render | §12 公共引擎：从 Lemi 复制、Mermaid 补全、Graphviz、公式、代码着色、白板、思维导图、图谱布局 |
| E web | §15 网页版 |
| F macOS / G Windows / H Linux | §14 三端界面 |
| J iOS / K Android | §19 移动端界面（mobilecore 绑定由 C 负责） |

## 19. 移动端（iOS / Android）

### 19.1 定位

- 手机与平板**只连服务器作为数据源**，不支持本地仓库。原因：iOS 上 OneDrive 只是按需下载的文件提供程序，没有后台双向同步，也没有文件变化通知；Android 版 OneDrive 根本不做文件夹双向同步（只有手动「离线可用」，文件在它自己的私有目录里）。再加上仓库 `.lemon/data` 是「同一时间只能一台机器写」的设计，手机经同步盘与电脑同时改会频繁撞占用锁、产生冲突副本。所以移动端与本地仓库的协作方式是：电脑上把仓库「托管到服务器」（§8.4），手机连同一台服务器。
- 缓存模式两种：「全部离线可用」（完整副本，存在应用沙盒里，**不投影成 Markdown 文件**）/「按需缓存」（同 §8.2）。两种都断网可编辑，离线改动持久化、恢复连接后补传，规则与桌面完全相同（§9）。
- 移动端不做：本地仓库、本机 MCP、多标签与分屏、在线升级（走应用商店 / 安装包）。其余功能与网页版一致：页面与编辑器、数据库全部视图、评论、分享、历史、回收站、智能体、§13 的 Obsidian 功能、重内容原生绘制（白板与思维导图在手机上可编辑但以查看为主，平板完整编辑）、管理员设置。

### 19.2 核心

- Go 核心用 gomobile bind 编成库（iOS `LemonNoteCore.xcframework`、Android `lemon-note-core.aar`），在应用进程内运行。包 `lemon-note-service/mobile/mobilecore`：`Start(configJSON string, listener Listener) error`、`Send(line string)`、`Stop()`；`Listener.OnMessage(line string)`。消息就是 §4 的 NDJSON 行（请求、响应、事件格式完全相同），所以 RPC 客户端逻辑与桌面端一致。
- 移动模式（`core.hello` 的 `ui` 为 `ios` / `android`）关闭：本地仓库、文件监视、仓库投影、本机 MCP、对外服务、在线升级。数据目录由宿主传入：iOS `Application Support/LemonNote`（标记不备份到 iCloud 的缓存放 `Caches`），Android `filesDir` / `cacheDir`。
- 构建：`lemon-note-mobile/scripts/build-mobilecore.sh [ios|android|all]`（gomobile bind；输出到 `lemon-note-mobile/build/core/`：`LemonNoteCore.xcframework` 含真机 arm64 与模拟器 arm64/x86_64，最低 iOS 16；`lemon-note-core.aar` 含 arm64-v8a、armeabi-v7a、x86_64，最低 API 26，Java 包 `cn.lemonit.note.core.mobilecore`）。`Start` 的 `configJSON`：`{"data_dir": 必填, "cache_dir"?, "lang"?: "zh-CN"|"en", "hostname"?: 设备令牌名称里的设备名}`；另认 `ui`（`ios` / `android`）、`temp_dir`（宿主临时目录）、`secrets_key`（base64 的 32 字节机密主钥，见下）；`OnMessage` 在核心的协程里调用，宿主自己切回主线程；`Stop` 刷外箱、关引擎后返回（最多 10 秒）。
- 移动模式下桌面专属方法（`ws.open_vault`、`ws.take_over`、`ws.host`、`ws.unhost`、`ws.reveal`、`ws.open_external`、`vault.*`、`import.obsidian_to_vault`、`mcp.*`、`update.*`）回 `e.code = "unsupported"`；`core.hello` 返回 `mobile: true`。
- 机密（统一做法，两端相同）：宿主生成 32 字节机密主钥，存在钥匙串 / Keystore（不随备份迁移），每次 `Start` 经 configJSON 的 `secrets_key` 交给核心；核心用它代替 `secrets/master.key`，以 AES-256-GCM 加密 `secrets/secrets.json` 里的设备令牌、证书指纹、只存本机的模型密钥（相当于桌面 Windows 的 DPAPI；macOS / Linux 桌面仍是 0600 的 `master.key`）。换机、重装后主钥变了，旧令牌解不开，服务器工作区回到 `auth_required`，重新登录即可。没给 `secrets_key` 时退回生成 `master.key`。不做明文 `secrets` 传入，也没有 `secrets.changed` 事件。
- 移动端专用方法：`core.trim_memory {level?}` → `{closed: [ws], heap_mb, freed_mb}`（关闭非当前工作区的引擎、调 `render.ClearCache()` 释放绘制结果的内存缓存、把空闲内存还给系统）；`sync.flush_all {timeout_ms?: 默认 25000}` → `{done, pending, errors: [{ws, message}]}`（把所有云端工作区的外箱推到服务器，`done` 表示全部推完；后台任务据此决定是否还要再排一次）。桌面端也可以调用。
- 后台：iOS 进入后台时用 `beginBackgroundTask` 刷完外箱，另注册 `BGAppRefreshTask` 定期推送；Android 用 WorkManager（有网络约束）在联网后补传。收到内存警告（iOS `didReceiveMemoryWarning`、Android `onTrimMemory`）时核心释放渲染缓存、关闭非当前工作区的引擎。

### 19.3 界面

| | iOS / iPadOS | Android |
|---|---|---|
| 语言 / 框架 | Swift 6 + UIKit（编辑器用 TextKit 2 的 UITextView） | Kotlin + Jetpack Compose；文本块编辑用 Android View 的 EditText（经 AndroidView 嵌入，保证输入法与富文本 Span 完整） |
| 工程 | `lemon-note-mobile/ios` | `lemon-note-mobile/android`（Gradle，包名 `cn.lemonit.note`） |
| 最低系统 | iOS 16 | Android 8.0（API 26） |
| 第三方库 | 无 | AndroidX、Compose、WorkManager；不引其他库 |

- 手机布局参考 Notion 手机版：首页（最近、书签、日记入口）、搜索、收件箱、新建；页面树是从左侧滑出的抽屉；页面全屏编辑；键盘上方编辑工具条（斜杠菜单、转换为、格式、缩进 / 取消缩进、`@`、`[[`、图片、撤销重做、收起键盘）；长按块出块菜单、拖动把手排序。
- 平板布局同桌面 §14.2（侧栏 + 主区 + 右侧面板，智能体面板从左侧竖条弹出），无多标签分屏。
- 设计令牌同 §14.3（字号按平台习惯：手机正文 16、界面 15），颜色与图标同样来自核心；浅色 / 深色跟随系统。
- 编辑语义同样走 `edit.apply`（§11），绘制同样照 Scene（§12，iOS 用 CoreGraphics，Android 用 Canvas）。
- 内存：同 §14.8 的原则（虚拟化列表、离屏释放、位图按显示尺寸解码与 LRU 上限，手机上限 32 MB）。

- 核心实现（模块 C，与 iOS 约定 §19.5 对应）：
  - 文案：`ios`、`android` 与桌面三端一样合并 `<ui>.<lang>.json`、处理平台后缀键，生成器同样检查中英文键齐全。
  - 机密：configJSON 的 `secrets_key`（见 §19.2）；不做明文 `secrets` 与 `secrets.changed`。
  - 实时：用 `page.open` / `page.close` / `presence.send`（§4.2），不设 `ws.sub` / `ws.subscribe`；通用的 `ws.send {ws, type, data}`。直连服务器的请求带同步引擎实时连接的 `X-Lemon-Conn`，服务器发来的 `client_tool`、`notifications` 以 `ws.event` 转给界面。
  - `agent.watch` / `agent.unwatch {ws, run_id, after?, conversation_id?}`、`api.save`、`server.change_password`、`server.login` 的 `device_name`：见 §4.2；两步验证阶段名是 `totp`。
  - `ws.list` 的服务器工作区带 `server: {seq, state, stage, user, username, error}`，`server.state` 事件同形且带 `ws`。
  - 在线状态消息来自服务器，已带 `conn`（服务器发出时附上连接 id）。
  - 移动模式下 `server.*`、`ws.add_server`、`ws.remove`、`sync.*`、`import.start`（带 `space_id`）都是完整实现；`EngineMethods()` 含编辑语义与公共渲染引擎（`render.Methods()`，含 `core.icons` / `core.palette`）全部方法，桌面与 mobilecore 共用。

### 19.4 构建与验证

- iOS：xcodebuild 构建；本机暂无 iOS 模拟器运行时，先只做构建与单元测试（XCTest 的逻辑部分可在 macOS 目标上跑）；没有签名证书时产出未签名构建。
- Android：Gradle 构建 APK / AAB；不开模拟器，只做编译与 JVM 单元测试，真机测试由用户插手机时进行。
- CI：两端都进 `.github/workflows/build.yml`，产物随同一个 Release 发布（Android APK；iOS 有证书时才出 ipa）。

### 19.5 iOS 实现约定（模块 J 定稿，Android 可参照）

**工程与构建**

- 代码：`lemon-note-mobile/ios/LemonNote/`（UIKit 界面）+ `lemon-note-mobile/ios/Packages/LemonNoteShared/`（SwiftPM 纯逻辑包：JSON、RPC 客户端、设计令牌、图标路径、Scene 绘制、分数索引、块文档与行内内容、块同步账本、撤销栈、Markdown 简易解析、模糊匹配、LRU；iOS 与 macOS 共用，`swift test` 在 Mac 上跑单元测试）。
- 工程由 `lemon-note-mobile/scripts/gen-xcodeproj.py` 生成（不依赖 XcodeGen；用 Xcode 16 起的「文件系统同步文件夹」，增删源文件不用改工程）。`lemon-note-mobile/build/core/LemonNoteCore.xcframework`（`build-mobilecore.sh ios` 产出）存在时才链接，代码里 `#if canImport(LemonNoteCore)`，没有核心时界面照常编译、启动时提示。
- 一键构建：`lemon-note-mobile/scripts/build-ios.sh [Debug|Release]`（缺核心先编核心 → 生成工程 → 共享包单元测试 → generic iOS 真机与模拟器 SDK 两次 xcodebuild；没有证书时 `CODE_SIGNING_ALLOWED=NO`，设了 `DEVELOPMENT_TEAM` 才签名）。
- 文案：构建阶段把 `web.*`、`desktop.*`、`ios.*` 三层 JSON 复制进应用包 `strings/`，只在核心就绪前（启动画面、核心起不来的提示）使用；就绪后一律以 `core.strings` 为准（核心已合并 `ios.<lang>.json`）。

**核心启动配置与机密主钥（钥匙串）**

- `Start` 的 configJSON：`ui: "ios"`、`data_dir`、`cache_dir`、`temp_dir`、`lang`、`hostname`、`secrets_key`（§19.2）。
- 机密主钥：首次启动用 `SecRandomCopyBytes` 生成 32 字节，存钥匙串（`kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`，后台刷新也能读，不随备份迁移），写入后读回一致才交给核心；核心用它加密 `secrets/`。界面不经手设备令牌，没有明文 `secrets` 与 `secrets.changed`。

**用到的核心接口（以 §4.2 为准，这里只记 iOS 的用法）**

- 实时：页面打开时 `page.open {ws, page}`、关闭时 `page.close`（同一页多处打开按引用计数）；自己的光标 `presence.send {ws, page, state}`；`client_tool_result` 等其他实时消息用 `ws.send {ws, type, data}`。
- 连接状态：`server.state {ws, seq, state, stage, user, username, error}`，`seq` 比已知旧的丢弃；`ws.list` 的服务器工作区读 `server` 同形字段。`auth_required` 回到登录页（带上次的账号名），`connecting` / `offline` 时侧栏同步标记按离线显示，从别的状态变成 `connected` 时刷新空间、页面树、书签与未读数；「设置 → 工作区与同步」显示连接状态与错误。
- 智能体：`agent.watch {ws, run_id, after, conversation_id}` 逐条推送，`text` / `reasoning` 是增量，界面拼接并合并到每 50 ms 只刷新进行中的那一行；收到 `watch_end` 而运行还没结束（没收到 `run_done`）时按 1、2、4…最多 30 秒退避续订，不轮询。
- 其他：`api.save`（导出存文件后用系统分享面板）、`server.login {ws, username, password, device_name}` 与两步验证阶段 `totp` / `totp_setup`、`server.trust`、`ws.add_server`（移动端不传 `folder`）、`ws.remove`（有外箱时 `pending_changes`，二次确认后 `force: true`）、`import.start`（带 `space_id`）、`sync.flush_all`。

**编辑与同步（按 §9.7、§11、§15.1 对齐）**

- 提交走块操作接口 `POST /api/pages/{id}/ops`：`put` 一律带合并基准 `base_data`（该块上次确认的内容，新块没有）以及 `base_seq` / `base_version`；不带基准会把别人刚合并进来的字当成删掉（副本引擎上只认 `base_data`）。普通打字由 UITextView 改叶子内容，150 ms 合并提交；结果里的 `data`（服务器合并后的内容）在本地没再改时替换进来，光标按文本差异映射。**提交在路上时本地又改了**：以「提交的内容」作已确认基准（不采用这次的 `data`），下一次 `put` 的 `base_data` 就是它，服务器把「提交 → 本地」的改动合到它那边的最新内容上。iOS 不发 `edit.text`（同一改动走两条路径会重复应用）。
- 远端 `blocks` 消息：`seq` 不大于已确认的丢弃；本地有未提交改动的块不替换，立即提交，用服务器合并结果替换；输入法组字期间推迟。
- 全部编辑命令按 §11.2 的命令名与参数调 `edit.apply`（`split`、`soft_break`、`backspace`（只在叶子开头发）、`indent`、`outdent`、`input`、`slash {key, range}`、`pick {kind, id?, date?, title?, range}`、`turn_into {type}`、`set_color`、`set_attrs {attrs}`（节点选区）、`toggle_task` / `toggle_open`（单元第一个叶子上的文本选区）、`duplicate`、`delete_blocks`、`move_up` / `move_down`、`move_to {target, side}`（窗口取源到目标整段）、`toggle_mark`、`set_mark`（批注 `comment`）、`set_link`、`clear_format`、`inline_math`、`paste`、`insert_block`、`table {op}`）；复制用 `edit.copy`（内部块放进剪贴板类型 `cn.lemonit.note.blocks`，粘贴时作 `paste.blocks`），撤销三方合并用 `edit.merge3`。请求带 `marks`（当前继续输入标记）与 `lang`；结果 `noop` 时不动，`marks` 用作光标处继续输入的格式。
- 快捷输入：只有 `edit.config.input_triggers` 里的字符（空格、`* _ ~ \` $ -`、不换行空格）且本地判断「可能触发规则」时才把这个字符交给 `input`（核心负责插入并套规则），否则本地直接输入，打字不等往返。`/`、`@`、`[[` 由界面识别后打开选择器，选中后 `slash` / `pick`（`[[` 新页面用 `pick {kind: new_page}`，按副作用建好页面再 `pick {kind: page}`）。
- 副作用按 §11.3 处理：`choose_file` / `upload`（选图片 / 文件上传后 `set_attrs` 写回 `src`）、`edit_node`（网址弹输入框，公式与代码类进源码编辑）、`open_slash`、`open_picker`、`create_page` / `create_database`（按 `then` 调 `insert_block` 或 `pick`）、`duplicate_page`、`move_to_page`（块操作接口追加到目标页面末尾，新 id）。
- 编辑语义与绘制都在 mobilecore 里（§19.2），主路径上没有界面侧兜底：`edit.apply` 出错时提示并保持原样，斜杠菜单清单只取 `edit.slash_items`。删除评论线程后去掉正文里的批注标记由界面只去这一个线程的标记（不影响别的线程），作为普通编辑提交。
- 撤销栈按 §11.6：一步记受影响块的前后内容、页面顺序与选区（连续输入 500 ms 合并），撤销时现在仍等于「之后」就直接换回，否则 `edit.merge3`，合不干净的块放弃撤销并轻提示；结果经块操作接口提交。

**在线状态**：按 §15.1 的口径用 `presence.send` 发 `state: {block, anchor, head, name, color}`（偏移是块内序列偏移：每个文本块开头计 1、UTF-16 码元与行内节点各计 1、块内原子节点计 1，共享包 `DocModel.blockOffset` / `leafOffset` 换算），每 10 秒重发当心跳，离开页面发 `state: null`，收到陌生连接立即回发。收到的 `presence {page, conn, user, state}` 按 `conn` 区分（同一用户多台设备各一个光标），首次发送后收到的 `presence.list {page, peers: [{conn, user, state}]}` 同样处理；30 秒无更新视为离开。

**其他接口约定**：页面树 `GET /api/spaces/{id}/tree?files=1` 返回 `files`（散落文件，§13.7）；书签用 `/api/bookmarks`（老服务器退回 `/api/favorites`），侧栏按分组显示，块菜单可「添加到书签」；日记 `POST /api/daily {space, date?, direction?, tz}`（上一篇 / 下一篇以当前日记标题为日期）；模板 `GET /api/templates?space=`、插入 `POST /api/templates/apply {template, page, tz}`、新建 `{template, new_page, tz}`；按标签找页面 `GET /api/tags/pages?tag=&space=`；客户端设备 `GET/DELETE /api/me/devices`；未链接提及一键链接 `POST /api/links/{page}/link {page, block}`（服务器没有时按 §15.1 由界面改写块，iOS 暂未做这条退路）；白板缩略图 `render.whiteboard` 不带 `viewport`（核心画全部内容，场景 = 内容外框加边距），界面按宽高等比缩进块里；全屏白板打开时按内容外框「适应窗口」，工具图标用 `wb:*`，视图菜单 `view:fit`（适应窗口，最多 100%）/ `view:fill`（放大到窗口）；`whiteboard.edit` 用到的 `op`：`add {type, x, y, w, h | points, id?}`（文字先 `add` 空文字再 `text {id, text}`）、`move {ids, dx, dy}`、`delete {ids}`、`duplicate {ids}`、`style {ids, strokeColor…}`、`text {id, text}`，返回 `{data, changed}`；`mindmap.edit` 返回的 `selected` 用作编辑后的选中节点。图谱节点按 `label_zoom` 决定是否画标题（当前缩放比例 ≥ 它；高亮节点及邻居、局部图谱中心总是画），`bounds` 是 `[minX, minY, maxX, maxY]`。

**界面布局**

- 手机：底部「首页 / 搜索 / 收件箱 / 新建」；页面树是左侧抽屉（左边缘右滑打开）；页面全屏，压栈最多保留 8 层（更早的释放）；智能体全屏弹出；右侧面板（大纲、反链、出链、标签、局部图谱、评论、页面信息）在手机上是底部弹出面板；分栏在手机与平板上都纵向排列；内嵌数据库视图高度上限 380 点、内部滚动；表格横向滚动；看板横滑，卡片长按「移到」另一组，也可拖动。
- 平板：竖条（智能体、搜索、首页、侧栏开关、收件箱、设置）→ 智能体面板 → 侧栏 → 主区（页面内容宽 708）→ 右侧面板；支持硬件键盘（Cmd+K 搜索、Cmd+O 快速切换、Cmd+P 命令面板、Cmd+J 智能体、Cmd+\ 侧栏、Cmd+B/I/U、Tab / Shift+Tab、方向键跨块）。iPad 分屏变窄时自动换成手机布局。
- 深浅色与强调色：每个 `render.*`、`graph.get` 请求都显式带 `theme` 与 `accent`（共享包 `RenderEnv.stamp`），界面的 Scene 缓存键 = 方法 + 带这两项的参数（`RenderCache`），所以不同主题的结果不会混用。主题取「应用实际显示的」：设置里选了浅色 / 深色以它为准，否则跟随系统；不读单个视图的 `traitCollection`（改了应用内外观后 trait 要等下一次布局才传到子视图）。变化时（系统深浅色、应用内外观、强调色）依次：`core.set_theme` → 清 Scene 缓存与带颜色的图标缓存、重新解析登记过的 layer 颜色 → 通知可见的重内容块、行内公式、图表、图谱、全屏的白板 / 思维导图 / 源码预览重画；`core.hello` 的 `theme` 同样按应用实际显示的深浅色给。
- 后台：进入后台 `beginBackgroundTask` 内先提交编辑器未提交的块，再调 `sync.flush_all`；`BGAppRefreshTask` 标识 `cn.lemonit.note.refresh`，最早 15 分钟后；没推完再排一次。内存警告：清位图与绘制缓存、调 `core.trim_memory`。
- 资源计数（§14.8）在「设置 → 关于与诊断」：存活的页面、编辑器、块视图、文字叶子、原子视图、Scene 视图、位图缓存、事件订阅数与内存占用。
### 19.6 Android 实现说明（模块 K 的决定）

- **工程**：`lemon-note-mobile/android`（Gradle Wrapper 8.13、AGP 8.10、Kotlin 2.1.20、Compose BOM 2025.04.01，minSdk 26 / targetSdk 36，包名 `cn.lemonit.note`），依赖只有 AndroidX、Compose、WorkManager 与 kotlinx-coroutines；JSON 自带极简解析器（不用 org.json，便于 JVM 测试）。`lemon-note-mobile/scripts/build-android.sh [debug|release|bundle|test]` 先跑 `build-mobilecore.sh android` 把 aar 放进 `app/libs/`（不进仓库），再出 APK / AAB 到 `lemon-note-mobile/build/android/`（资产名 `LemonNote-Android-<版本>.apk`）；只打 arm64-v8a、armeabi-v7a。核心类经反射加载（`cn.lemonit.note.core.mobilecore.Mobilecore`），没有 aar 时照常编译，启动显示「核心未打包」。release 开 R8（保留 `cn.lemonit.note.core.mobilecore.**`、`go.**`）。发布签名读环境变量 `LEMON_NOTE_KEYSTORE`（PKCS12 文件）、`LEMON_NOTE_KEYSTORE_PASSWORD`、`LEMON_NOTE_KEY_ALIAS`（`scripts/make-signing-key.sh` 生成），没有时用调试签名。版本号 `0.1.<提交数>`，versionCode `1000 + 提交数`。
- **Start 的 configJSON**：另加 `secrets_key`（base64 的 32 字节机密主钥）。主钥由 Android Keystore 里不可导出的 AES-256-GCM 密钥包裹后存在应用的 `noBackupFilesDir`，核心用它加密 `secrets/` 里的设备令牌（相当于 Windows 的 DPAPI）；换机、恢复备份都解不开，令牌失效后重新登录。`hostname` 取「厂商 型号」。数据目录 `filesDir/core`、缓存 `cacheDir/core`；云备份与设备迁移排除全部数据。
- **核心方法**（第二轮已全部由核心提供，签名见 §4.2）：`server.login {ws, username, password, device_name}`（device_name 为「厂商 型号」）/ `server.mfa` / `server.totp_setup` / `server.totp_confirm` / `server.change_password {ws, old, new}` / `server.logout` / `server.trust`；`server.state` 状态词 connected / connecting / offline / auth_required，带 `ws`、`seq`、`stage`、`user`，按 `seq` 取新；`ws.list` 的服务器工作区带 `server: {seq, state, stage, user, username, error}`。实时订阅用 `page.open` / `page.close {ws, page}`（界面按页面引用计数），在线状态用 `presence.send {ws, page, state}`，其余实时消息用 `ws.send {ws, type, data}`（`client_tool_result`）。智能体用 `agent.watch` / `agent.unwatch`，事件经 `ws.event` 的 `run_event` 逐条增量推送；收到 `watch_end` 而运行没结束时按最后的 `seq` 重新订阅，`not_found` 视为运行已结束，只有核心没有该方法（`not_implemented`）时才退回拉会话。渲染（`edit.*`、`render.*`、`code.tokens`、`core.icons`、`core.palette`、`graph.get`）已在 mobilecore 里；文案平台列表已含 `android`。
- **文案**：`internal/desktop/strings/android.{zh-CN,en}.json`（键前缀 `android.`），其余直接用网页版词条。核心没接上前用打包进 assets 的同一份 JSON 兜底，图标同理（解析网页版 `icons.ts`）。JVM 测试检查源码用到的键在两个文件里齐全。
- **编辑器**：每个文本叶子一个 `EditText`（AndroidView），按叶子展开成行（列表标记、折叠箭头、引用竖线、标注框底色；平板上分栏并排、手机竖排；表格是可横向滚动的网格）。输入回车 / 行首退格 / 行尾 Delete / Tab 走 `edit.apply`；软键盘的 `commitText("\n")` 与硬件键都拦截。快捷输入：只有输入的字符在 `input_triggers` 里且本地预判可能命中时，才以「按键前的块」调 `input`，结果有 `rule` 且这期间没有再输入才套用。`/`、`@`、`[[` 在本地按 `edit.trigger` 的规则识别，选中后调 `slash` / `pick`（带 `range`）。不发 `edit.text`（核心每个请求一个协程，细粒度输入的顺序无法保证），改为 150 ms 合并后 `put`，**每个 put 带 `base_data`（上次确认的块内容）与 `base_seq`**；结果带 `data` 时以它为已确认内容，与提交不同就原地换成它（光标按文字差异映射）。顶层块拖动排序在界面本地改顺序，位置由提交时的最长递增子序列重新分配。远端改动：本地没提交的块不替换，输入法组字期间推迟到组字结束。撤销栈界面持有，与 §11.6 一致（他人改过的块走 `edit.merge3`）。
- **在线状态**：按 §15.1 口径发 `{block, anchor, head, name, color}`，偏移是块内序列偏移（每个文本块开头计 1、UTF-16 码元与行内节点各计 1、块内原子计 1，顶层原子块恒为 0），由叶子编号与叶子内偏移换算（`Doc.blockOffset` / `leafOffset`）；进页面立即发、之后每 10 秒心跳，离开页面发 `state: null`，出现陌生 `conn` 时立即回发，也接受 `presence.list`。协作者光标画在 EditText 上，顶栏显示头像，点头像滚到对方所在块。
- **重内容**：Scene 用 `android.graphics.Canvas` 画（含 `image`、`glyph`、`rule: evenodd`），图标部件认 `sw` 线宽。白板按 §12.7：缩略图不带 `viewport`；`whiteboard.edit` 用 `add {type, x, y, w, h}`（线 / 箭头 / 画笔的 `points` 相对 `x, y`）、`move {ids, dx, dy}`、`delete {ids}`、`duplicate {ids}`、`style {ids, strokeColor}`；工具与视图图标用 `wb:*`、`view:fit` / `view:fill`（按元素外框算视口）。思维导图按 §12.8：`mindmap.edit` 用 `add_child` / `add_sibling` / `delete {ids}` / `set_text` / `toggle_collapse` / `set_layout`，返回的 `selected` 作为新选中；核心没接上绘制时退回大纲编辑。图表数据来源是数据库时界面先 `POST /api/charts/query` 取 option 再 `render.chart`。图谱 `graph.get` 带 `theme`，标题按节点 `label_zoom` 显示，`bounds` 认 `[minX, minY, maxX, maxY]`；没有 graph.get 时直接调服务器 `GET /api/graph`。
- **附件**：相册 / 文件用系统文件选择器（GetContent），相机用 TakePicture（FileProvider，不申请相机权限），先复制到 `cacheDir/core/upload/` 再 `api.upload`；预览：图片（双指缩放）、PDF（PdfRenderer 逐页按屏宽渲染）、音视频（系统 VideoView + MediaController）、文本；其余「用其他应用打开」（复制到 `cacheDir/core/share/` 经 FileProvider）。从别的应用分享文字 / 文件进来存成新页面。
- **导出**用 `api.save {ws, path: "/api/pages/{id}/export", query, to: <缓存目录>}` 流式存成文件，再用系统「保存到」复制过去（不经 base64）；导入用 `import.start {ws, kind, source_path, parent_id, space_id}`，源文件从文件选择器复制到缓存目录。从模板新建页面用 `POST /api/templates/apply {template, new_page: {space_id, parent_id, title}}`，插入模板用 `{template, page, mode: "append"}`。
- **内存**（§14.8、§19.3）：位图按显示尺寸解码，LRU 上限 32 MB，按页面登记，离开页面立即释放；Scene 缓存 24 张；`onTrimMemory`（Activity 与 Application）清位图与 Scene 缓存并调 `core.trim_memory`。「设置 → 关于 → 诊断」显示存活的页面视图、块视图、Scene、位图数量与核心日志。
- **后台补传**：应用进入后台（`onStop`）排一次 WorkManager 任务（要求联网、指数退避），任务里必要时在后台拉起核心，调 `sync.flush_all {timeout_ms: 25000}`，没推完就重试。
- **版式**：宽度 ≥ 840 dp 用桌面式三栏（竖条 52 + 智能体面板 380 + 侧栏 272 + 主区 + 右侧面板 320），否则手机版式（底部首页 / 搜索 / 收件箱 / 新建，左侧抽屉页面树）。菜单在手机与平板上一律是底部面板。平板接键盘时 Ctrl+O 快速切换、Ctrl+P / Ctrl+K 命令面板，文本里 Ctrl+B/I/U/E/Z/Y/D、Tab、Shift+Tab、方向键跨块。
- **书签**按 §13.7.1 用 `/api/bookmarks` 与 `/api/bookmark-groups`（种类 page / block / search / graph），旧服务器退回 `/api/favorites`；日记 `POST /api/daily {space, date?, direction?, tz}`、设置 `GET|PUT /api/daily/settings`、`/api/templates/settings`。
