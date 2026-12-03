// 输入 [[ 弹出页面链接选择器（与 @ 提及并存）：按标题、别名模糊匹配，选中后插入页面提及；没有匹配时可直接新建页面。
import { Extension } from '@tiptap/core'
import Suggestion from '@tiptap/suggestion'
import { PluginKey } from '@tiptap/pm/state'
import { reactive } from 'vue'
import { useWorkspace } from '@/stores/workspace'
import { searchTitles } from '@/api/notes'
import { fuzzyScore } from '@/lib/fuzzy'
import { i18n } from '@/i18n'
import type { MentionItem } from './mention'

export const pageLinkState = reactive({ open: false, items: [] as MentionItem[], index: 0, rect: null as DOMRect | null, command: null as null | ((it: MentionItem) => void) })

let serverOK = true

async function items(query: string): Promise<MentionItem[]> {
  const ws = useWorkspace()
  const t = i18n.global.t
  const q = query.trim()
  const scored: { id: string; label: string; icon?: string; sub?: string; score: number }[] = []
  const seen = new Set<string>()
  if (q && serverOK) {
    try {
      for (const h of await searchTitles(q, 12)) {
        if (h.meta.trashed_at || seen.has(h.meta.id)) continue
        seen.add(h.meta.id)
        scored.push({ id: h.meta.id, label: h.meta.title || t('common.untitled'), icon: h.meta.icon, sub: h.alias ? '= ' + h.alias : undefined, score: 1e6 - scored.length })
      }
    } catch (e: any) { if (e?.status === 404 || e?.status === 400) serverOK = false }
  }
  for (const p of ws.pages.values()) {
    if (p.trashed_at || seen.has(p.id)) continue
    const s = q ? fuzzyScore(p.title || '', q) : p.updated_at / 1e10
    if (s <= 0) continue
    scored.push({ id: p.id, label: p.title || t('common.untitled'), icon: p.icon, score: s })
  }
  scored.sort((a, b) => b.score - a.score)
  const out: MentionItem[] = scored.slice(0, 10).map((x) => ({ kind: 'page', id: x.id, label: x.label, icon: x.icon, sub: x.sub }))
  if (q && !scored.some((x) => x.label.toLowerCase() === q.toLowerCase())) out.push({ kind: 'new', id: '', label: t('editor.newPageNamed', { name: q }), icon: 'new-page' })
  return out
}

export const PageLink = Extension.create({
  name: 'lnPageLink',
  addProseMirrorPlugins() {
    return [Suggestion<MentionItem, MentionItem>({
      editor: this.editor,
      char: '[[',
      allowSpaces: true,
      allowedPrefixes: null,
      pluginKey: new PluginKey('lnPageLink'),
      items: ({ query }) => items(query),
      command: async ({ editor, range, props }) => {
        const it = props
        const page = (editor.storage as any).lnPage as { pageId: string; spaceId: string } | undefined
        // 一并吃掉紧跟着的 ]]
        const after = editor.state.doc.textBetween(range.to, Math.min(range.to + 2, editor.state.doc.content.size), '')
        const to = after === ']]' ? range.to + 2 : range.to
        let id = it.id
        let label = it.label
        if (it.kind === 'new') {
          const query = editor.state.doc.textBetween(range.from + 2, range.to, '')
          try {
            const ws = useWorkspace()
            const m = await ws.createPage({ spaceId: page?.spaceId, parentId: page?.pageId, title: query.trim() })
            id = m.id
            label = m.title
          } catch { return }
        }
        editor.chain().focus().insertContentAt({ from: range.from, to }, [{ type: 'mention', attrs: { kind: 'page', id, label } }, { type: 'text', text: ' ' }]).run()
      },
      render: () => ({
        onStart: (p) => { Object.assign(pageLinkState, { open: true, items: p.items, index: 0, rect: p.clientRect?.() || null, command: (it: MentionItem) => p.command(it) }) },
        onUpdate: (p) => { Object.assign(pageLinkState, { items: p.items, index: 0, rect: p.clientRect?.() || null, command: (it: MentionItem) => p.command(it) }) },
        onKeyDown: ({ event }) => {
          if (!pageLinkState.open) return false
          const n = Math.max(1, pageLinkState.items.length)
          if (event.key === 'ArrowDown') { pageLinkState.index = (pageLinkState.index + 1) % n; return true }
          if (event.key === 'ArrowUp') { pageLinkState.index = (pageLinkState.index - 1 + n) % n; return true }
          if (event.key === 'Enter' || event.key === 'Tab') { const it = pageLinkState.items[pageLinkState.index]; if (it) pageLinkState.command?.(it); return true }
          if (event.key === 'Escape') { pageLinkState.open = false; return true }
          return false
        },
        onExit: () => { pageLinkState.open = false },
      }),
    })]
  },
})
