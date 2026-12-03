// 正文 #标签 显示为胶囊（内容仍是普通文字），点击打开标签页。
import { Extension } from '@tiptap/core'
import { Plugin, PluginKey } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import type { Node as PMNode } from '@tiptap/pm/model'
import { findTags } from '@/lib/tags'

const key = new PluginKey<DecorationSet>('lnTagChips')

function scan(node: PMNode, base: number, decos: Decoration[]) {
  node.descendants((n, rel) => {
    const pos = base + rel
    if (n.type.name === 'codeBlock' || n.type.spec.code) return false
    if (!n.isTextblock) return
    // 按文本块整体找（标签可能横跨不同格式的文字段）
    let text = ''
    const map: number[] = []
    n.forEach((ch, off) => {
      if (ch.isText && !ch.marks.some((m) => m.type.name === 'code' || m.type.name === 'link')) {
        for (let i = 0; i < ch.text!.length; i++) { text += ch.text![i]; map.push(pos + 1 + off + i) }
      } else {
        text += '\n' // 行内节点、代码、链接都当作分隔
        map.push(-1)
      }
    })
    for (const h of findTags(text)) {
      const from = map[h.index]
      const last = map[h.index + h.length - 1]
      if (from < 0 || last < 0) continue
      decos.push(Decoration.inline(from, last + 1, { class: 'ln-tag', 'data-tag': h.tag, nodeName: 'span' }))
    }
    return false
  })
}

function build(doc: PMNode): DecorationSet {
  const decos: Decoration[] = []
  scan(doc, 0, decos)
  return DecorationSet.create(doc, decos)
}

/** 只重算这次改动碰到的顶层块，长文档打字时不必整篇扫描。 */
function update(old: DecorationSet, tr: import('@tiptap/pm/state').Transaction): DecorationSet {
  let set = old.map(tr.mapping, tr.doc)
  const ranges: [number, number][] = []
  tr.mapping.maps.forEach((m, i) => {
    m.forEach((_os, _oe, ns, ne) => {
      const rest = tr.mapping.slice(i + 1)
      ranges.push([rest.map(ns, -1), rest.map(ne, 1)])
    })
  })
  if (!ranges.length) return set
  const doc = tr.doc
  const seen = new Set<number>()
  for (const [a, b] of ranges) {
    doc.nodesBetween(Math.max(0, Math.min(a, doc.content.size)), Math.max(0, Math.min(b, doc.content.size)), (n, pos) => {
      if (!seen.has(pos)) {
        seen.add(pos)
        set = set.remove(set.find(pos, pos + n.nodeSize))
        const decos: Decoration[] = []
        scan(n, pos + 1, decos)
        if (n.isTextblock) scanSelf(n, pos, decos)
        set = set.add(doc, decos)
      }
      return false
    })
  }
  return set
}

/** 顶层块本身就是文本块时（段落、标题）。 */
function scanSelf(n: PMNode, pos: number, decos: Decoration[]) {
  const wrap = n.type.schema.topNodeType.create(null, [n])
  scan(wrap, pos, decos)
}

export const TagChips = Extension.create({
  name: 'lnTagChips',
  addProseMirrorPlugins() {
    return [new Plugin<DecorationSet>({
      key,
      state: {
        init: (_, state) => build(state.doc),
        apply: (tr, old) => (tr.docChanged ? update(old, tr) : old),
      },
      props: { decorations: (state) => key.getState(state) },
    })]
  },
})
