// 斜杠菜单的「转换为」：转换当前块并保留文字（docs/desktop.md §11.8，与编辑语义核心一致）；
// 顶层块被包进列表、引用、标注框、折叠块时沿用原顶层块 id（块链接、评论锚点、CRDT 都不断），里面的段落换新 id。
import type { Editor, Range } from '@tiptap/core'
import type { Node as PMNode } from '@tiptap/pm/model'
import { TextSelection } from '@tiptap/pm/state'
import { newBlockId } from './index'

export type TurnKind = 'bullet' | 'numbered' | 'todo' | 'quote' | 'callout' | 'toggle' | 'toggle_h1' | 'toggle_h2' | 'toggle_h3' | 'code'

/** 光标所在文本块与它所在的顶层块。 */
function locate(editor: Editor) {
  const $f = editor.state.selection.$from
  if ($f.depth < 1) return null
  return { $f, top: $f.node(1), topPos: $f.before(1), text: $f.parent, textPos: $f.before($f.depth), topIsText: $f.depth === 1 }
}

/** 包装命令执行后，把原顶层 id 挪到新的外层容器上。 */
function keepTopId(editor: Editor, oldId: string | undefined) {
  if (!oldId) return
  const st = editor.state
  const $n = st.selection.$from
  if ($n.depth < 1) return
  const top = $n.node(1)
  if (top.attrs.id === oldId) return
  let inner = -1
  let innerNode: PMNode | null = null
  top.descendants((n, p) => {
    if (inner < 0 && n.attrs?.id === oldId) { inner = p; innerNode = n; return false }
  })
  if (inner < 0 || !innerNode) return
  const topPos = $n.before(1)
  const tr = st.tr
  tr.setNodeMarkup(topPos + 1 + inner, undefined, { ...(innerNode as PMNode).attrs, id: newBlockId() })
  tr.setNodeMarkup(topPos, undefined, { ...top.attrs, id: oldId })
  editor.view.dispatch(tr)
}

/** 把光标所在的段落 / 标题原地换成一个容器（标注框 / 折叠块），文字搬进去，光标留在原文字里。 */
function replaceWithContainer(editor: Editor, build: (inline: PMNode['content'], id: string | undefined) => PMNode | null): boolean {
  const loc = locate(editor)
  if (!loc) return false
  const { $f, text, textPos } = loc
  const parent = $f.node($f.depth - 1)
  const index = $f.index($f.depth - 1)
  // 列表项的第一个段落不能换成容器（结构不允许），退回插入新块
  if ((parent.type.name === 'listItem' || parent.type.name === 'taskItem') && index === 0) return false
  const offset = $f.parentOffset
  const node = build(text.content, loc.topIsText ? text.attrs.id : undefined)
  if (!node || !parent.canReplaceWith(index, index + 1, node.type)) return false
  const tr = editor.state.tr.replaceWith(textPos, textPos + text.nodeSize, node)
  // 光标放回原文字的相同位置：容器开头 + 第一个文本块开头 + 原偏移
  try {
    const inner = textPos + 2 + offset
    tr.setSelection(TextSelection.near(tr.doc.resolve(inner)))
  } catch { /* 选区保持映射结果 */ }
  editor.view.dispatch(tr.scrollIntoView())
  return true
}

export function turnInto(editor: Editor, range: Range, kind: TurnKind) {
  editor.chain().focus().deleteRange(range).run()
  const loc = locate(editor)
  const oldId = loc?.topIsText ? (loc.top.attrs.id as string | undefined) : undefined
  const schema = editor.schema
  switch (kind) {
    case 'bullet':
    case 'numbered':
    case 'todo': {
      const name = kind === 'bullet' ? 'bulletList' : kind === 'numbered' ? 'orderedList' : 'taskList'
      if (editor.isActive(name)) return // 已经是这种列表：不再「切换回去」
      const c = editor.chain().focus()
      if (kind === 'bullet') c.toggleBulletList()
      else if (kind === 'numbered') c.toggleOrderedList()
      else c.toggleTaskList()
      c.run()
      keepTopId(editor, oldId)
      return
    }
    case 'quote':
      if (editor.isActive('blockquote')) return
      editor.chain().focus().setBlockquote().run()
      keepTopId(editor, oldId)
      return
    case 'code':
      if (editor.isActive('codeBlock')) return
      editor.chain().focus().setCodeBlock().run()
      return
    case 'callout': {
      if (editor.isActive('callout')) return
      const ok = replaceWithContainer(editor, (inline, id) => {
        const para = schema.nodes.paragraph.create({ id: id ? newBlockId() : null }, inline)
        return schema.nodes.callout.create({ color: 'gray_background', ...(id ? { id } : {}) }, [para])
      })
      if (!ok) editor.chain().focus().insertCallout().run()
      return
    }
    default: {
      const level = kind === 'toggle' ? 0 : Number(kind.slice(-1))
      const cur = loc?.text
      // 已经在折叠标题里：只改级别
      if (cur?.type.name === 'toggleTitle' && loc) {
        const $f = loc.$f
        const tg = $f.node($f.depth - 1)
        editor.view.dispatch(editor.state.tr.setNodeMarkup($f.before($f.depth - 1), undefined, { ...tg.attrs, level }))
        return
      }
      const ok = replaceWithContainer(editor, (inline, id) => {
        const title = schema.nodes.toggleTitle.create(null, inline)
        const body = schema.nodes.toggleBody.create(null, [schema.nodes.paragraph.create({ id: newBlockId() })])
        return schema.nodes.toggle.create({ open: true, level, ...(id ? { id } : {}) }, [title, body])
      })
      if (!ok) editor.chain().focus().insertToggle(level).run()
    }
  }
}
