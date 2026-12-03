// 编辑器与服务器之间的块级同步（docs/desktop.md §9.7、§15）：
// - 本地改动 400ms 后按块 id 比对出 put / del 操作提交，put 带 base_seq（上次确认的该块序号）；
// - 服务器把提交内容与别人已合并进来的字做字符级合并，返回合并后的 data 与新 seq，这里用它更新「已确认状态」；
// - 远端改动：没有本地未提交改动的块原地按差异替换（光标、选区随之映射）；正在编辑的块先立即提交本地，
//   再用服务器合并结果替换；提交期间又打了字的，用三方合并把新输入接在合并结果上，绝不丢本地输入。
import type { Editor } from '@tiptap/core'
import type { Node as PMNode } from '@tiptap/pm/model'
import { TextSelection } from '@tiptap/pm/state'
import { api, getConnId, getCsrf } from '@/api/client'
import type { BlockDoc } from '@/api/types'
import { between, lis } from '@/lib/fracidx'
import { compactBlock, blockSig } from '@/lib/compactBlock'
import { merge3, replaceBlockMinimal } from '@/lib/pmTokens'

interface Known { version: number; seq: number; position: string; json: string; data: any }
export interface RemoteOp { op: 'put' | 'del' | 'move'; id: string; type?: string; data?: any; position?: string; version?: number; seq?: number }
export type SaveState = 'saved' | 'saving' | 'error' | 'offline'

export interface SyncHooks {
  onState?: (s: SaveState) => void
  /** 结构性冲突（块被别人删掉又被这里重建、或同一块的结构被同时改得无法合并）时的轻提示 */
  onStructuralConflict?: () => void
  onError?: (e: unknown) => void
}

interface OpResult { id: string; version: number; seq?: number; data?: any; conflict?: boolean; deleted?: boolean }
interface PutOp { op: 'put'; id: string; type: string; data: any; position: string; base_version: number; base_seq: number; base_data?: any; _json: string }
interface DelOp { op: 'del'; id: string; base_version: number; base_seq: number }

export const REMOTE_META = 'lnRemote'

export class BlockSync {
  private known = new Map<string, Known>()
  private timer: number | undefined
  private inflight: Promise<void> | null = null
  private inflightIds = new Set<string>()
  private pending = false
  private destroyed = false
  /** 编辑中（或提交中）的块收到的远端改动，等本地提交完成后再处理 */
  private deferred = new Map<string, RemoteOp>()
  /** 服务器合并进了别人改动、还没换进编辑器的块（组字期间推迟） */
  private stashed = new Map<string, { sent: any; sentJson: string; merged: any }>()
  /** 输入法组字期间推迟的远端改动 */
  private composingQueue: RemoteOp[] = []
  private onCompositionEnd = () => {
    // ProseMirror 自己也在 compositionend 里收尾，稍等它结束
    window.setTimeout(() => {
      if (this.destroyed) return
      if (this.editor.view.composing) return this.onCompositionEnd()
      this.applyStashed()
      if (this.composingQueue.length) { const q = this.composingQueue; this.composingQueue = []; this.applyRemote(q) }
    }, 30)
  }

  constructor(private pageId: string, private editor: Editor, initial: BlockDoc[], private hooks: SyncHooks = {}) {
    for (const b of initial) this.known.set(b.id, { version: b.version, seq: seqOf(b), position: b.position, json: this.sig(b.data), data: b.data })
    editor.view.dom.addEventListener('compositionend', this.onCompositionEnd)
  }

  /** 块内容签名：紧凑形式（去掉 null 与默认值属性）按键排序，原生端建的紧凑块与本地完整块才能比得上。 */
  private sig(json: any) { return blockSig(json, this.editor.schema) }

  /** 本地内容变化后调用。 */
  schedule(delay = 400) {
    if (this.destroyed) return
    this.pending = true
    this.hooks.onState?.('saving')
    clearTimeout(this.timer)
    this.timer = window.setTimeout(() => { this.timer = undefined; this.flush() }, delay)
  }

  get dirty() { return this.pending || !!this.inflight }

  /** 某个块已确认的序号（在线光标、调试用）。 */
  seqOf(id: string) { return this.known.get(id)?.seq ?? 0 }

  private topNodes(): PMNode[] {
    const out: PMNode[] = []
    this.editor.state.doc.forEach((n) => out.push(n))
    return out
  }

  /** 空页面上编辑器自己补的那个空段落：没人输入前不提交（否则同时打开空页面的每个人都会各交一个空段落）。 */
  private isPlaceholder(nodes: PMNode[]) {
    return this.known.size === 0 && nodes.length === 1 && nodes[0].type.name === 'paragraph' && nodes[0].content.size === 0
  }

  private computeOps(): (PutOp | DelOp)[] {
    const nodes = this.topNodes()
    if (this.isPlaceholder(nodes)) return []
    const ops: (PutOp | DelOp)[] = []
    const seen = new Set<string>()
    // 保持相对顺序不变的已有块沿用原位置
    const idxs: number[] = []
    const poss: string[] = []
    nodes.forEach((n, i) => {
      const k = this.known.get(n.attrs.id)
      if (k && !seen.has(n.attrs.id)) { idxs.push(i); poss.push(k.position) }
      seen.add(n.attrs.id)
    })
    const keep = new Set(lis(poss).map((k) => idxs[k]))
    seen.clear()
    let prev: string | null = null
    const positions: string[] = []
    for (let i = 0; i < nodes.length; i++) {
      const id = nodes[i].attrs.id as string
      let pos: string
      if (keep.has(i) && !seen.has(id)) pos = this.known.get(id)!.position
      else {
        let next: string | null = null
        for (let j = i + 1; j < nodes.length; j++) if (keep.has(j)) { next = this.known.get(nodes[j].attrs.id)!.position; break }
        try { pos = between(prev, next) } catch { pos = between(prev, null) }
      }
      positions.push(pos)
      prev = pos
      seen.add(id)
    }
    const present = new Set<string>()
    nodes.forEach((n, i) => {
      const id = n.attrs.id as string
      if (!id || present.has(id)) return
      present.add(id)
      const json = compactBlock(n.toJSON(), this.editor.schema, true)
      const cj = this.sig(json)
      const k = this.known.get(id)
      if (k && k.json === cj && k.position === positions[i]) return
      if (this.stashed.has(id)) { this.pending = true; return } // 等合并结果换进来再提交，免得把别人的字当成删除
      // 块还没有 CRDT（seq 为 0）时一并带上基准内容，服务器据此做三方合并
      ops.push({ op: 'put', id, type: n.type.name, data: json, position: positions[i], base_version: k?.version || 0, base_seq: k?.seq || 0, ...(k && !k.seq ? { base_data: k.data } : {}), _json: cj })
    })
    for (const [id, k] of this.known) if (!present.has(id)) ops.push({ op: 'del', id, base_version: k.version, base_seq: k.seq })
    return ops
  }

  /** 立即提交（keepalive 用于离开页面时）。 */
  async flush(keepalive = false): Promise<void> {
    clearTimeout(this.timer)
    this.timer = undefined
    if (this.inflight) {
      await this.inflight
      if (this.pending) return this.flush(keepalive)
      return
    }
    if (!this.pending) return
    this.pending = false
    const ops = this.computeOps()
    if (!ops.length) { this.hooks.onState?.(this.pending ? 'saving' : 'saved'); this.drainDeferred(); return }
    const body = { ops: ops.map((o) => { const { _json, ...rest } = o as PutOp; return rest }) }
    if (keepalive) {
      fetch(`/api/pages/${this.pageId}/ops`, { method: 'POST', keepalive: true, credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCsrf(), 'X-Lemon-Conn': getConnId() }, body: JSON.stringify(body) }).catch(() => {})
      return
    }
    for (const o of ops) this.inflightIds.add(o.id)
    this.inflight = (async () => {
      try {
        const res = await api.post<{ results: OpResult[] }>(`/api/pages/${this.pageId}/ops`, body)
        this.inflightIds.clear()
        this.onResults(ops, res.results || [])
        this.hooks.onState?.(this.pending ? 'saving' : 'saved')
      } catch (e: any) {
        this.inflightIds.clear()
        this.pending = true
        this.hooks.onState?.(e?.code === 'network' ? 'offline' : 'error')
        this.hooks.onError?.(e)
        if (!this.destroyed) this.timer = window.setTimeout(() => { this.timer = undefined; this.flush() }, e?.code === 'network' ? 5000 : 3000)
      } finally {
        this.inflight = null
      }
    })()
    await this.inflight
    if (!this.destroyed) this.drainDeferred()
    if (this.pending && !this.timer && !this.inflight) this.schedule(this.deferred.size ? 0 : 400)
  }

  /** 用服务器结果更新已确认状态；服务器合并进了别人的字时，把编辑器里的块换成合并结果。 */
  private onResults(ops: (PutOp | DelOp)[], results: OpResult[]) {
    let structural = false
    for (const r of results) {
      const op = ops.find((o) => o.id === r.id)
      if (!op) continue
      if (op.op === 'del' || r.deleted) {
        this.known.delete(r.id)
        continue
      }
      if (r.conflict) structural = true
      const merged = r.data ?? op.data
      const mj = r.data ? this.sig(r.data) : op._json
      this.known.set(r.id, { version: r.version, seq: r.seq ?? 0, position: op.position, json: mj, data: merged })
      // 同一块更早的远端改动已包含在服务器结果里
      const d = this.deferred.get(r.id)
      if (d && d.op !== 'del' && (d.seq ?? 0) <= (r.seq ?? 0)) this.deferred.delete(r.id)
      if (d && d.op === 'del' && r.conflict) this.deferred.delete(r.id) // 别人删了、这里的提交又把它恢复了
      if (mj !== op._json) this.stashed.set(r.id, { sent: op.data, sentJson: op._json, merged })
    }
    if (structural) this.hooks.onStructuralConflict?.()
    this.applyStashed()
  }

  /** 把服务器合并结果换进编辑器；组字期间推迟到组字结束。 */
  private applyStashed() {
    if (!this.stashed.size || this.destroyed) return
    if (this.editor.view.composing) return
    const schema = this.editor.state.schema
    const tr = this.editor.state.tr
    let changed = false
    let structural = false
    for (const [id, x] of this.stashed) {
      const k = this.known.get(id)
      let at: { pos: number; node: PMNode } | null = null
      tr.doc.forEach((n, offset) => { if (!at && n.attrs.id === id) at = { pos: offset, node: n } })
      if (!at || !k) continue
      const { pos, node: cur } = at as { pos: number; node: PMNode }
      const cj = this.sig(cur.toJSON())
      let target: any = k.data
      if (cj !== x.sentJson) {
        // 提交期间又打了字：把新输入接到合并结果上
        target = merge3(schema, x.sent, cur.toJSON(), k.data)
        if (!target) { structural = true; this.pending = true; continue } // 合不出来：保留本地版本，下次提交
        if (this.sig(target) !== k.json) this.pending = true
      }
      let next: PMNode
      try { next = schema.nodeFromJSON(target) } catch { continue }
      replaceBlockMinimal(tr, pos, next)
      changed = true
    }
    this.stashed.clear()
    if (changed) {
      tr.setMeta(REMOTE_META, true).setMeta('addToHistory', false)
      this.editor.view.dispatch(tr)
    }
    if (structural) this.hooks.onStructuralConflict?.()
    if (this.pending && !this.timer && !this.inflight) this.schedule()
  }

  /** 本地提交完成后，处理之前推迟的远端改动。 */
  private drainDeferred() {
    if (!this.deferred.size) return
    const list = [...this.deferred.values()]
    this.deferred.clear()
    this.applyRemote(list)
  }

  private isDirty(id: string, cur: PMNode | undefined): boolean {
    if (this.inflightIds.has(id) || this.stashed.has(id)) return true
    const k = this.known.get(id)
    if (!cur) return false
    if (!k) return true // 本地新建还没提交的块
    return this.sig(cur.toJSON()) !== k.json
  }

  /** 应用服务器推来的块变化。 */
  applyRemote(ops: RemoteOp[]) {
    if (this.destroyed) return
    if (this.editor.view.composing) { this.composingQueue.push(...ops); return }
    const { state } = this.editor
    let tr = state.tr
    const schema = state.schema
    let changed = false
    let needFlush = false
    // 本地还只是空页面的占位段落：远端内容到了就拿它替换
    const placeholder = this.isPlaceholder(this.topNodes()) && ops.some((o) => o.op !== 'del' && o.data !== undefined) ? state.doc.firstChild : null
    const findPos = (id: string): { pos: number; node: PMNode } | null => {
      let found: { pos: number; node: PMNode } | null = null
      tr.doc.forEach((n, offset) => { if (!found && n.attrs.id === id) found = { pos: offset, node: n } })
      return found
    }
    for (const op of ops) {
      const k = this.known.get(op.id)
      // 比已确认状态旧的消息（自己的提交结果已经包含它）直接丢弃
      if (k && op.seq != null && op.seq <= k.seq && op.op !== 'del') continue
      const at = findPos(op.id)
      if (this.isDirty(op.id, at?.node)) {
        // 编辑中的块：先提交本地，用服务器合并结果替换
        this.deferred.set(op.id, op)
        needFlush = true
        continue
      }
      if (op.op === 'del') {
        if (at) { tr = tr.delete(at.pos, at.pos + at.node.nodeSize); changed = true }
        this.known.delete(op.id)
        continue
      }
      const position = op.position || k?.position || ''
      if (op.op === 'move' || op.data === undefined) {
        // 只移动位置
        if (at && k && position !== k.position) { tr = this.moveBlock(tr, at, position); changed = true }
        if (k) this.known.set(op.id, { ...k, position, version: op.version ?? k.version, seq: op.seq ?? k.seq })
        continue
      }
      let node: PMNode
      try { node = schema.nodeFromJSON(op.data) } catch { continue }
      if (at && (!k || k.position === position)) {
        replaceBlockMinimal(tr, at.pos, node)
      } else {
        if (at) tr = tr.delete(at.pos, at.pos + at.node.nodeSize)
        tr = tr.insert(this.insertPoint(tr.doc, op.id, position), node)
      }
      this.known.set(op.id, { version: op.version || 1, seq: op.seq ?? 0, position, json: this.sig(op.data), data: op.data })
      changed = true
    }
    if (changed && placeholder) {
      const at = findPos(placeholder.attrs.id)
      if (at && tr.doc.childCount > 1 && at.node.content.size === 0) tr = tr.delete(at.pos, at.pos + at.node.nodeSize)
    }
    if (changed) {
      tr.setMeta(REMOTE_META, true).setMeta('addToHistory', false)
      this.editor.view.dispatch(tr)
    }
    if (needFlush) {
      if (this.inflight) this.pending = true
      else this.schedule(0)
    }
  }

  private insertPoint(doc: PMNode, id: string, position: string) {
    let insertAt = doc.content.size
    let placed = false
    doc.forEach((n, offset) => {
      if (placed) return
      const k = this.known.get(n.attrs.id)
      if (k && n.attrs.id !== id && k.position > position) { insertAt = offset; placed = true }
    })
    return insertAt
  }

  /** 把块移到新位置；光标在块里时跟着走。 */
  private moveBlock(tr: any, at: { pos: number; node: PMNode }, position: string) {
    const sel = tr.selection
    const inside = sel.from > at.pos && sel.to < at.pos + at.node.nodeSize
    const rel = inside ? [sel.anchor - at.pos, sel.head - at.pos] : null
    tr = tr.delete(at.pos, at.pos + at.node.nodeSize)
    const ins = this.insertPoint(tr.doc, at.node.attrs.id, position)
    tr = tr.insert(ins, at.node)
    if (rel) {
      try { tr = tr.setSelection(TextSelection.create(tr.doc, ins + rel[0], ins + rel[1])) } catch { /* 选区不合法时保持映射结果 */ }
    }
    return tr
  }

  destroy() {
    this.destroyed = true
    clearTimeout(this.timer)
    this.editor.view.dom?.removeEventListener('compositionend', this.onCompositionEnd)
  }
}

function seqOf(b: BlockDoc): number {
  return b.seq ?? 0
}
