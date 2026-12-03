import { defineStore } from 'pinia'
import { ref, computed, reactive } from 'vue'
import { api } from '@/api/client'
import type { PageMeta, Space, Role } from '@/api/types'
import { realtime } from '@/lib/realtime'
import { getBookmarks, addBookmark, removeBookmark, getNoteSettings, DEFAULT_NOTE_SETTINGS, type Bookmarks, type BookmarkKind, type LooseFile, type NoteSettings } from '@/api/notes'

export interface SpaceEntry { space: Space; role: Role }

export const useWorkspace = defineStore('workspace', () => {
  const spaces = ref<SpaceEntry[]>([])
  const currentSpaceId = ref<string>('')
  const pages = reactive(new Map<string, PageMeta>()) // 所有已加载空间的页面
  const loadedSpaces = new Set<string>()
  const bookmarks = ref<Bookmarks>({ items: [], groups: [], legacy: true })
  /** 页面书签对应的页面（兼容原来的「收藏」用法） */
  const favorites = computed<PageMeta[]>(() => bookmarks.value.items.filter((b) => b.kind === 'page').map((b) => pages.get(b.target.page) || b.page).filter((p): p is PageMeta => !!p && !p.trashed_at))
  /** 页面树里的散落文件（docs/desktop.md §13.7），按所在页面 id 分组，空串是空间根 */
  const looseFiles = reactive(new Map<string, LooseFile[]>())
  const noteSettings = reactive(new Map<string, NoteSettings>())
  const shared = ref<PageMeta[]>([])
  const expanded = reactive(new Set<string>(JSON.parse(localStorage.getItem('ln.expanded') || '[]')))

  const currentSpace = computed(() => spaces.value.find((s) => s.space.id === currentSpaceId.value) || spaces.value[0])

  function persistExpanded() {
    try { localStorage.setItem('ln.expanded', JSON.stringify([...expanded].slice(-500))) } catch {}
  }

  async function loadSpaces() {
    const r = await api.get<{ spaces: SpaceEntry[] }>('/api/spaces')
    spaces.value = r.spaces || []
    const saved = localStorage.getItem('ln.space')
    if (!currentSpaceId.value || !r.spaces.some((s) => s.space.id === currentSpaceId.value)) {
      currentSpaceId.value = r.spaces.find((s) => s.space.id === saved)?.space.id || r.spaces[0]?.space.id || ''
    }
  }

  async function loadTree(spaceId: string, force = false) {
    if (!spaceId || (loadedSpaces.has(spaceId) && !force)) return
    const r = await api.get<{ pages: PageMeta[]; files?: LooseFile[] }>(`/api/spaces/${spaceId}/tree?files=1`)
    for (const [id, p] of pages) if (p.space_id === spaceId && !p.database_id) pages.delete(id)
    for (const p of r.pages || []) pages.set(p.id, p)
    // 散落文件：先清掉这个空间的旧记录
    const inSpace = new Set((r.pages || []).map((p) => p.id))
    for (const k of [...looseFiles.keys()]) if (k === spaceId || inSpace.has(k)) looseFiles.delete(k)
    for (const f of r.files || []) {
      const k = f.page_id || spaceId
      if (!looseFiles.has(k)) looseFiles.set(k, [])
      looseFiles.get(k)!.push(f)
    }
    for (const list of looseFiles.values()) list.sort((a, b) => a.name.localeCompare(b.name))
    loadedSpaces.add(spaceId)
  }

  async function loadSide() {
    const [f, s] = await Promise.all([getBookmarks(), api.get<{ pages: PageMeta[] }>('/api/shared-with-me')])
    bookmarks.value = f
    shared.value = s.pages || []
  }

  async function init() {
    await loadSpaces()
    await Promise.all([loadTree(currentSpaceId.value), loadSide()])
    realtime.on('page', ({ meta }: { meta: PageMeta }) => upsert(meta))
    realtime.on('page_removed', ({ id }: { id: string }) => pages.delete(id))
    realtime.on('shares', () => { loadSide(); loadSpaces() })
    // 别的设备改了书签
    realtime.on('favorites', () => loadBookmarks())
    realtime.on('bookmarks', () => loadBookmarks())
    realtime.on('settings', (d: any) => { if (d?.space) noteSettings.delete(d.space) })
    realtime.on('open', () => {
      // 重连后刷新，避免断线期间漏掉的变化
      for (const sid of loadedSpaces) loadTree(sid, true)
      loadSide()
    })
  }

  function setSpace(id: string) {
    currentSpaceId.value = id
    try { localStorage.setItem('ln.space', id) } catch {}
    loadTree(id)
  }

  function upsert(meta: PageMeta) {
    pages.set(meta.id, meta)
    for (const b of bookmarks.value.items) if (b.page && b.page.id === meta.id) b.page = meta
  }

  async function loadBookmarks() {
    try { bookmarks.value = await getBookmarks() } catch { /* 保持原样 */ }
  }

  function children(spaceId: string, parentId: string | undefined) {
    const out: PageMeta[] = []
    for (const p of pages.values()) {
      if (p.space_id === spaceId && (p.parent_id || '') === (parentId || '') && !p.trashed_at && !p.database_id) out.push(p)
    }
    return out.sort((a, b) => (a.position < b.position ? -1 : a.position > b.position ? 1 : a.id < b.id ? -1 : 1))
  }

  function hasChildren(id: string) {
    for (const p of pages.values()) if (p.parent_id === id && !p.trashed_at && !p.database_id) return true
    return !!looseFiles.get(id)?.length
  }

  function toggleExpanded(id: string, open?: boolean) {
    const want = open ?? !expanded.has(id)
    if (want) expanded.add(id)
    else expanded.delete(id)
    persistExpanded()
  }

  function revealPath(id: string) {
    let p = pages.get(id)
    const seen = new Set<string>()
    while (p?.parent_id && !seen.has(p.parent_id)) {
      seen.add(p.parent_id)
      expanded.add(p.parent_id)
      p = pages.get(p.parent_id)
    }
    persistExpanded()
  }

  async function createPage(opts: { spaceId?: string; parentId?: string; title?: string; afterId?: string; first?: boolean; templateId?: string }) {
    const body = { space_id: opts.spaceId || currentSpaceId.value, parent_id: opts.parentId || '', title: opts.title || '', after_id: opts.afterId || '', first: !!opts.first, template_id: opts.templateId || '' }
    const r = await api.post<{ meta: PageMeta }>('/api/pages', body)
    upsert(r.meta)
    if (opts.parentId) toggleExpanded(opts.parentId, true)
    return r.meta
  }

  async function movePage(id: string, target: { spaceId?: string; parentId?: string; afterId?: string; first?: boolean }) {
    const r = await api.post<{ meta: PageMeta }>(`/api/pages/${id}/move`, { space_id: target.spaceId || '', parent_id: target.parentId || '', after_id: target.afterId || '', first: !!target.first })
    upsert(r.meta)
    return r.meta
  }

  async function trashPage(id: string) {
    await api.del(`/api/pages/${id}`)
    const p = pages.get(id)
    if (p) pages.set(id, { ...p, trashed_at: Date.now(), trash_root: id })
  }

  async function duplicatePage(id: string, withChildren = true) {
    const r = await api.post<{ meta: PageMeta }>(`/api/pages/${id}/duplicate`, { with_children: withChildren, suffix: '' })
    upsert(r.meta)
    return r.meta
  }

  function pageBookmark(id: string) { return bookmarks.value.items.find((b) => b.kind === 'page' && b.target.page === id) }

  async function setFavorite(id: string, on: boolean) {
    if (on) await addBookmark({ kind: 'page', target: { page: id } })
    else {
      const b = pageBookmark(id)
      if (b) await removeBookmark(b.id, bookmarks.value.legacy ? id : undefined)
    }
    await loadBookmarks()
  }

  function isFavorite(id: string) { return !!pageBookmark(id) }

  /** 收藏标题块、搜索条件、图谱视图等。 */
  async function bookmark(kind: BookmarkKind, target: Record<string, any>, title = '') {
    await addBookmark({ kind, target, title })
    await loadBookmarks()
  }

  /** 空间的日记与模板设置（带缓存）。 */
  async function settingsOf(spaceId: string, force = false): Promise<NoteSettings> {
    if (!force && noteSettings.has(spaceId)) return noteSettings.get(spaceId)!
    let s: NoteSettings
    try { s = await getNoteSettings(spaceId) } catch { s = structuredClone(DEFAULT_NOTE_SETTINGS) }
    noteSettings.set(spaceId, s)
    return s
  }

  function spaceRole(spaceId: string): Role { return spaces.value.find((s) => s.space.id === spaceId)?.role || '' }

  return { spaces, currentSpaceId, currentSpace, pages, favorites, bookmarks, looseFiles, noteSettings, shared, expanded, init, loadSpaces, loadTree, loadSide, loadBookmarks, setSpace, upsert,
    children, hasChildren, toggleExpanded, revealPath, createPage, movePage, trashPage, duplicatePage, setFavorite, isFavorite, bookmark, settingsOf, spaceRole }
})
