// 日记与模板的动作（docs/desktop.md §13.6）：打开今天的日记、上一篇 / 下一篇、插入模板、从模板新建页面。
import type { Router } from 'vue-router'
import type { Editor } from '@tiptap/core'
import { api, ApiError } from '@/api/client'
import type { PageMeta, PageResponse } from '@/api/types'
import { openDaily, listTemplates, applyTemplate } from '@/api/notes'
import { useWorkspace } from '@/stores/workspace'
import { pageCtx } from './pageCtx'
import { parseDate, fillTemplate } from './dateFormat'
import { newBlockId } from '@/components/editor/extensions'

function spaceNow(): string {
  const ws = useWorkspace()
  return pageCtx.spaceId || ws.currentSpace?.space.id || ''
}

export async function openToday(router: Router, date?: string) {
  const space = spaceNow()
  const meta = await openDaily(space, date)
  const ws = useWorkspace()
  if (meta) {
    ws.upsert(meta)
    ws.revealPath(meta.id)
    router.push(`/p/${meta.id}`)
  }
}

/** 上一篇 / 下一篇日记：当前页面是日记时以它的日期为基准，否则以今天为基准。返回是否找到。 */
export async function dailyNeighbor(router: Router, dir: -1 | 1): Promise<boolean> {
  const ws = useWorkspace()
  const space = spaceNow()
  const s = await ws.settingsOf(space)
  const cur = pageCtx.id ? parseDate(pageCtx.title, s.daily.format || 'YYYY-MM-DD') : null
  const d = cur || new Date()
  const p2 = (n: number) => String(n).padStart(2, '0')
  const date = `${d.getFullYear()}-${p2(d.getMonth() + 1)}-${p2(d.getDate())}`
  try {
    const meta = await openDaily(space, date, dir < 0 ? 'prev' : 'next')
    if (!meta?.id) return false
    ws.upsert(meta)
    ws.revealPath(meta.id)
    router.push(`/p/${meta.id}`)
    return true
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return false
    throw e
  }
}

/** 当前空间的模板页面。服务器没有模板接口时，退回到「模板文件夹的子页面 + 标记为模板的页面」。 */
export async function templatesOf(space: string): Promise<PageMeta[]> {
  try { return await listTemplates(space) } catch (e) {
    if (!(e instanceof ApiError) || (e.status !== 404 && e.status !== 405)) throw e
  }
  const ws = useWorkspace()
  const s = await ws.settingsOf(space)
  const out = new Map<string, PageMeta>()
  if (s.templates.folder) for (const p of ws.children(space, s.templates.folder)) out.set(p.id, p)
  for (const p of ws.pages.values()) if (p.space_id === space && p.is_template && !p.trashed_at) out.set(p.id, p)
  return [...out.values()]
}

/** 递归替换文字里的模板变量、换掉全部块 id。 */
function prepare(node: any, vars: Parameters<typeof fillTemplate>[1]): any {
  if (!node || typeof node !== 'object') return node
  const out: any = Array.isArray(node) ? [] : {}
  for (const [k, v] of Object.entries(node)) {
    if (k === 'text' && typeof v === 'string') out[k] = fillTemplate(v, vars)
    else if (k === 'attrs' && v && typeof v === 'object') out[k] = { ...(v as any), ...('id' in (v as any) && (v as any).id ? { id: newBlockId() } : {}) }
    else out[k] = typeof v === 'object' ? prepare(v, vars) : v
  }
  if ((node as any).attrs?.id && out.attrs) out.attrs.id = newBlockId()
  return out
}

/** 把模板内容插到光标所在块的后面（光标在空段落里时替换它）。 */
export async function insertTemplate(editor: Editor, templateId: string, pageTitle: string, space: string) {
  const ws = useWorkspace()
  const s = await ws.settingsOf(space)
  const r = await api.get<PageResponse>(`/api/pages/${templateId}`)
  const vars = { title: pageTitle, dateFormat: s.templates.date_format || 'YYYY-MM-DD', timeFormat: s.templates.time_format || 'HH:mm' }
  const blocks = r.blocks.map((b) => prepare(b.data, vars))
  if (!blocks.length) return
  const { state } = editor
  const $p = state.selection.$from
  const top = $p.depth >= 1 ? $p.node(1) : null
  const start = $p.depth >= 1 ? $p.before(1) : state.selection.from
  if (top && top.type.name === 'paragraph' && top.content.size === 0) {
    editor.chain().focus().insertContentAt({ from: start, to: start + top.nodeSize }, blocks).run()
  } else {
    const at = top ? start + top.nodeSize : state.doc.content.size
    editor.chain().focus().insertContentAt(at, blocks).run()
  }
}

/** 从模板新建页面：当前页面下（没有打开页面时在空间根），服务器替换变量；旧服务器退回复制模板。 */
export async function createFromTemplate(router: Router, templateId: string) {
  const ws = useWorkspace()
  const space = spaceNow()
  const parentId = pageCtx.id && !pageCtx.isDb ? pageCtx.id : undefined
  let meta: PageMeta
  try {
    meta = await applyTemplate(templateId, { newPage: { space_id: space, parent_id: parentId || '' } })
  } catch (e) {
    if (!(e instanceof ApiError) || (e.status !== 404 && e.status !== 405)) throw e
    meta = await ws.createPage({ spaceId: space, parentId, templateId })
  }
  ws.upsert(meta)
  if (parentId) ws.toggleExpanded(parentId, true)
  router.push(`/p/${meta.id}`)
}
