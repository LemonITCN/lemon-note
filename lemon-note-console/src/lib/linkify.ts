// 「未链接的提及」一键链接：把另一个页面某块里出现的标题（或别名）换成页面提及，经块操作接口提交（带 base_seq，服务器字符级合并）。
import type { Schema, Node as PMNode } from '@tiptap/pm/model'
import { Transform } from '@tiptap/pm/transform'
import { api } from '@/api/client'
import type { PageResponse } from '@/api/types'

/** 在块里找第一处可链接的出现位置（不在代码、链接、已有提及里）。 */
function findMatch(doc: PMNode, names: string[]): { from: number; to: number } | null {
  const lower = names.filter(Boolean).map((n) => n.toLowerCase()).sort((a, b) => b.length - a.length)
  let hit: { from: number; to: number } | null = null
  doc.descendants((n, pos, parent) => {
    if (hit) return false
    if (n.type.name === 'codeBlock') return false
    if (!n.isText || !n.text) return
    if (parent?.type.name === 'codeBlock') return
    if (n.marks.some((m) => m.type.name === 'code' || m.type.name === 'link')) return
    const text = n.text.toLowerCase()
    for (const name of lower) {
      const i = text.indexOf(name)
      if (i >= 0) { hit = { from: pos + i, to: pos + i + name.length }; return false }
    }
  })
  return hit
}

export async function linkUnlinked(schema: Schema, otherPageId: string, blockId: string, targetPageId: string, names: string[]): Promise<boolean> {
  const r = await api.get<PageResponse>(`/api/pages/${otherPageId}`)
  const b = r.blocks.find((x) => x.id === blockId)
  if (!b) return false
  let doc: PMNode
  try { doc = schema.nodeFromJSON({ type: 'doc', content: [b.data] }) } catch { return false }
  const m = findMatch(doc, names)
  if (!m || !schema.nodes.mention) return false
  const tr = new Transform(doc)
  tr.replaceWith(m.from, m.to, schema.nodes.mention.create({ kind: 'page', id: targetPageId }))
  const data = tr.doc.firstChild!.toJSON()
  await api.post(`/api/pages/${otherPageId}/ops`, { ops: [{ op: 'put', id: b.id, type: b.type, data, position: b.position, base_version: b.version, base_seq: b.seq ?? b.version }] })
  return true
}
