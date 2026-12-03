// 在线状态与协作者光标（docs/desktop.md §9.5）：
// 打开页面时经实时连接发 {type:"presence", data:{page, state:{block, anchor, head, color, name}}}，服务器转发给同页面的其他连接（不落库）；
// 30 秒没有更新视为离开，所以这里每 10 秒重发一次；离开页面发 state: null。
import { reactive } from 'vue'
import { realtime } from './realtime'

export interface PresenceState {
  /** 光标（head）所在的顶层块 id；数据库页等没有正文时为空 */
  block: string
  anchor: number
  head: number
  /** anchor 与 head 不在同一块时 anchor 所在的块 */
  anchor_block?: string
  color: string
  name: string
}

export interface Peer {
  conn: string
  user: string
  name: string
  color: string
  state: PresenceState | null
  /** 最后收到消息的时间 */
  at: number
  /** 光标最后一次移动的时间（名字标签只在刚移动时常显） */
  movedAt: number
}

export const PEER_COLORS = ['#e5484d', '#f76b15', '#c99a00', '#30a46c', '#0090ff', '#8e4ec6', '#e93d82', '#12a594']

/** 按用户 id 稳定取色。 */
export function colorFor(id: string): string {
  let h = 0
  for (let i = 0; i < id.length; i++) h = (h * 31 + id.charCodeAt(i)) >>> 0
  return PEER_COLORS[h % PEER_COLORS.length]
}

const EXPIRE = 30000
const HEARTBEAT = 10000

export class PagePresence {
  readonly peers = reactive(new Map<string, Peer>())
  private last: PresenceState
  private offs: (() => void)[] = []
  private beat: number | undefined
  private sweep: number | undefined
  private sendTimer: number | undefined
  private lastSent = 0
  private listeners = new Set<() => void>()
  private destroyed = false

  constructor(readonly pageId: string, me: { id: string; name: string }) {
    this.last = { block: '', anchor: 0, head: 0, color: colorFor(me.id), name: me.name }
    this.offs.push(realtime.on('presence', (d: any) => this.onMessage(d)))
    // 服务器在我第一次发某页面的在线状态时回一份「已经在这个页面上的人」
    this.offs.push(realtime.on('presence.list', (d: any) => {
      if (!d || (d.page ?? d.page_id) !== this.pageId) return
      for (const p of d.peers || []) this.onMessage({ ...p, page: this.pageId }, true)
    }))
    this.offs.push(realtime.on('open', () => this.sendNow()))
    this.offs.push(realtime.on('close', () => { this.peers.clear(); this.emit() }))
    this.beat = window.setInterval(() => this.sendNow(), HEARTBEAT)
    this.sweep = window.setInterval(() => this.expire(), 5000)
    this.sendNow()
  }

  get color() { return this.last.color }

  /** 编辑器选区变化时调用（内部限频）。 */
  update(sel: Partial<PresenceState>) {
    if (this.destroyed) return
    const next = { ...this.last, ...sel }
    if (next.block === this.last.block && next.anchor === this.last.anchor && next.head === this.last.head && next.anchor_block === this.last.anchor_block) return
    this.last = next
    const wait = 80 - (Date.now() - this.lastSent)
    clearTimeout(this.sendTimer)
    if (wait <= 0) this.sendNow()
    else this.sendTimer = window.setTimeout(() => this.sendNow(), wait)
  }

  private sendNow() {
    if (this.destroyed) return
    this.lastSent = Date.now()
    realtime.send('presence', { page: this.pageId, state: this.last })
  }

  private onMessage(d: any, fromList = false) {
    if (!d || (d.page ?? d.page_id) !== this.pageId) return
    const conn = d.conn ?? d.conn_id ?? ''
    if (!conn) return
    const state: PresenceState | null = d.state ?? null
    if (!state) {
      if (this.peers.delete(conn)) this.emit()
      return
    }
    const old = this.peers.get(conn)
    const moved = !old?.state || old.state.block !== state.block || old.state.head !== state.head || old.state.anchor !== state.anchor
    // user 可能是 id 字符串，也可能是 {id, name, …}
    const u = d.user ?? d.user_id ?? ''
    const user = typeof u === 'string' ? u : u?.id || ''
    const uname = typeof u === 'object' && u ? u.name || u.username || '' : ''
    this.peers.set(conn, { conn, user, name: state.name || uname || d.name || '', color: state.color || colorFor(user || conn), state, at: Date.now(), movedAt: moved ? Date.now() : (old?.movedAt ?? Date.now()) })
    // 新来的人还不知道我在：马上回一次，不用等心跳
    if (!old && !fromList) window.setTimeout(() => this.sendNow(), 50 + Math.random() * 200)
    this.emit()
  }

  private expire() {
    const now = Date.now()
    let changed = false
    for (const [k, p] of this.peers) if (now - p.at > EXPIRE) { this.peers.delete(k); changed = true }
    if (changed) this.emit()
  }

  /** 协作者变化时通知（编辑器据此重画光标）。 */
  onChange(fn: () => void) {
    this.listeners.add(fn)
    return () => this.listeners.delete(fn)
  }

  private emit() { this.listeners.forEach((fn) => { try { fn() } catch (e) { console.error(e) } }) }

  destroy() {
    if (this.destroyed) return
    realtime.send('presence', { page: this.pageId, state: null })
    this.destroyed = true
    clearInterval(this.beat)
    clearInterval(this.sweep)
    clearTimeout(this.sendTimer)
    this.offs.forEach((f) => f())
    this.listeners.clear()
    this.peers.clear()
  }
}
