// 协作者光标：对方光标处画 2px 竖线与名字小标签（对方颜色），选区画淡色底（docs/desktop.md §9.5）。
// 协作者列表由 Editor.vue 放进 editor.storage.lnPeers，变化时派发带 PEERS_META 的空事务触发重画。
import { Extension } from '@tiptap/core'
import { Plugin, PluginKey } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import type { Node as PMNode } from '@tiptap/pm/model'
import type { Peer } from '@/lib/presence'
import { offsetToRelPos } from '@/lib/pmTokens'
import { REMOTE_META } from '../blockSync'

export const PEERS_META = 'lnPeers'
const key = new PluginKey<DecorationSet>('lnCollabCursors')
/** 光标移动后名字标签常显的时长 */
export const LABEL_MS = 4000

function blockIndex(doc: PMNode) {
  const m = new Map<string, { pos: number; node: PMNode }>()
  doc.forEach((n, offset) => { if (n.attrs.id) m.set(n.attrs.id, { pos: offset, node: n }) })
  return m
}

function hexA(hex: string, a: number) {
  const h = hex.replace('#', '')
  const n = parseInt(h.length === 3 ? h.split('').map((c) => c + c).join('') : h, 16)
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${a})`
}

function build(doc: PMNode, peers: Peer[]): DecorationSet {
  if (!peers.length) return DecorationSet.empty
  const idx = blockIndex(doc)
  const decos: Decoration[] = []
  const now = Date.now()
  for (const p of peers) {
    const st = p.state
    if (!st?.block) continue
    const hb = idx.get(st.block)
    if (!hb) continue
    const clamp = (v: number) => Math.max(0, Math.min(doc.content.size, v))
    const head = clamp(hb.pos + offsetToRelPos(hb.node, st.head))
    const ab = st.anchor_block ? idx.get(st.anchor_block) : hb
    const anchor = ab ? clamp(ab.pos + offsetToRelPos(ab.node, st.anchor)) : head
    if (anchor !== head) {
      const from = Math.min(anchor, head)
      const to = Math.max(anchor, head)
      decos.push(Decoration.inline(from, to, { class: 'ln-rsel', style: `background-color: ${hexA(p.color, 0.2)}` }, { conn: p.conn }))
    }
    const fresh = now - p.movedAt < LABEL_MS
    decos.push(Decoration.widget(head, () => {
      const el = document.createElement('span')
      el.className = 'ln-rcursor' + (fresh ? ' fresh' : '')
      el.dataset.conn = p.conn
      el.style.setProperty('--peer', p.color)
      el.setAttribute('contenteditable', 'false')
      const label = document.createElement('span')
      label.className = 'ln-rcursor-label'
      label.textContent = p.name
      el.appendChild(label)
      return el
    }, { key: `c:${p.conn}:${fresh ? 1 : 0}:${p.color}:${p.name}`, side: 1, ignoreSelection: true }))
  }
  return DecorationSet.create(doc, decos)
}

export const CollabCursors = Extension.create({
  name: 'lnCollabCursors',
  addStorage() { return { peers: [] as Peer[] } },
  addProseMirrorPlugins() {
    const storage = this.storage as { peers: Peer[] }
    return [new Plugin<DecorationSet>({
      key,
      state: {
        init: (_, state) => build(state.doc, storage.peers),
        apply: (tr, old, _o, state) => {
          // 对方的偏移是按它那边的块内容算的：远端内容到达后、或协作者变化时按最新内容重新换算
          if (tr.getMeta(PEERS_META) || (tr.docChanged && tr.getMeta(REMOTE_META))) return build(state.doc, storage.peers)
          return tr.docChanged ? old.map(tr.mapping, tr.doc) : old
        },
      },
      props: { decorations: (state) => key.getState(state) },
    })]
  },
})
