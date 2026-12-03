// Obsidian 功能相关接口（docs/desktop.md §13）：链接、标签、书签、日记、模板、标题搜索、图谱、散落文件、设备令牌。
// 服务端返回的字段在这里统一成前端用的形状，界面组件只依赖本文件的类型。
import { api, ApiError } from './client'
import type { PageMeta } from './types'

// ---------- 页面属性 ----------
export type PropType = 'text' | 'list' | 'number' | 'checkbox' | 'date' | 'datetime' | 'tags' | 'aliases'
export interface PageProp { type: PropType; value: any }
export type PageProps = Record<string, PageProp>
export const PROP_TYPES: PropType[] = ['text', 'list', 'number', 'checkbox', 'date', 'datetime', 'tags', 'aliases']

/** 把服务器给的属性统一成 {键: {type, value}}；只给了值的按值推断类型。 */
export function normalizeProps(raw: any): PageProps {
  const out: PageProps = {}
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return out
  for (const [k, v] of Object.entries(raw)) {
    if (v && typeof v === 'object' && !Array.isArray(v) && 'type' in (v as any)) out[k] = { type: (v as any).type, value: (v as any).value }
    else out[k] = { type: inferType(k, v), value: v }
  }
  return out
}

function inferType(k: string, v: any): PropType {
  if (k === 'tags') return 'tags'
  if (k === 'aliases') return 'aliases'
  if (Array.isArray(v)) return 'list'
  if (typeof v === 'boolean') return 'checkbox'
  if (typeof v === 'number') return 'number'
  if (typeof v === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(v)) return 'date'
  if (typeof v === 'string' && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(v)) return 'datetime'
  return 'text'
}

export async function savePageProps(pageId: string, props: PageProps) {
  const r = await api.patch(`/api/pages/${pageId}`, { props })
  return normalizeProps(r.props ?? props)
}

// ---------- 链接 ----------
export interface LinkRef { page: string; title: string; icon?: string; path?: string; kind?: string; unresolved?: boolean; blocks: { id: string; snippet: string }[] }
export interface Unlinked { page: string; title: string; icon?: string; block: string; snippet: string }
export interface PageLinks { backlinks: LinkRef[]; outgoing: LinkRef[]; unlinked: Unlinked[] }

function linkRef(x: any): LinkRef {
  return { page: x.page ?? x.page_id ?? x.id ?? '', title: x.title ?? '', icon: x.icon, path: x.path, kind: x.kind, unresolved: !!x.unresolved || x.kind === 'unresolved',
    blocks: (x.blocks || []).map((b: any) => ({ id: b.id ?? b.block ?? '', snippet: b.snippet ?? '' })) }
}

export async function getLinks(pageId: string): Promise<PageLinks> {
  const r = await api.get(`/api/links/${pageId}`)
  return {
    backlinks: (r.backlinks || []).map(linkRef),
    outgoing: (r.outgoing || []).map(linkRef),
    unlinked: (r.unlinked || []).map((x: any) => ({ page: x.page ?? x.page_id, title: x.title ?? '', icon: x.icon, block: x.block ?? x.block_id, snippet: x.snippet ?? '' })),
  }
}

// ---------- 标签 ----------
export interface TagCount { tag: string; count: number }
export interface TagNode { name: string; full: string; count: number; children: TagNode[] }

/** 拍平标签树（服务器可能给树也可能给列表）。 */
function flattenTags(list: any[], prefix = ''): TagCount[] {
  const out: TagCount[] = []
  for (const x of list || []) {
    const name = x.tag ?? x.name ?? ''
    const full = x.full ?? x.path ?? (prefix && !name.includes('/') ? prefix + '/' + name : name)
    out.push({ tag: full, count: x.count ?? 0 })
    if (x.children?.length) out.push(...flattenTags(x.children, full))
  }
  return out
}

export async function getTags(spaceId?: string): Promise<TagCount[]> {
  const r = await api.get(`/api/tags${spaceId ? '?space=' + encodeURIComponent(spaceId) : ''}`)
  const seen = new Map<string, number>()
  for (const t of flattenTags(r.tags || r.items || [])) seen.set(t.tag, Math.max(seen.get(t.tag) || 0, t.count))
  return [...seen].map(([tag, count]) => ({ tag, count })).sort((a, b) => a.tag.localeCompare(b.tag))
}

/** 按 a/b 嵌套组树；父标签的计数是自身与子标签的和（服务器给了父标签时以服务器为准）。 */
export function tagTree(list: TagCount[]): TagNode[] {
  const root: TagNode = { name: '', full: '', count: 0, children: [] }
  const index = new Map<string, TagNode>()
  for (const t of list) {
    let cur = root
    let full = ''
    for (const part of t.tag.split('/').filter(Boolean)) {
      full = full ? full + '/' + part : part
      let n = index.get(full)
      if (!n) { n = { name: part, full, count: 0, children: [] }; index.set(full, n); cur.children.push(n) }
      cur = n
    }
    cur.count = Math.max(cur.count, t.count)
  }
  return root.children
}

export interface TaggedPage { meta: PageMeta; snippet?: string }
export async function getTagPages(tag: string, spaceId?: string): Promise<TaggedPage[]> {
  const r = await api.get(`/api/tags/${encodeURIComponent(tag)}/pages${spaceId ? '?space=' + encodeURIComponent(spaceId) : ''}`)
  return (r.pages || r.results || []).map((x: any) => (x.meta ? { meta: x.meta, snippet: x.snippet } : { meta: x }))
}

// ---------- 书签 ----------
export type BookmarkKind = 'page' | 'block' | 'search' | 'graph'
export interface Bookmark { id: string; kind: BookmarkKind; target: Record<string, any>; title: string; group_id: string; position: string; page?: PageMeta }
export interface BookmarkGroup { id: string; name: string; position: string }
export interface Bookmarks { items: Bookmark[]; groups: BookmarkGroup[]; legacy: boolean }

export async function getBookmarks(): Promise<Bookmarks> {
  const r = await api.get('/api/favorites')
  if (Array.isArray(r.items)) {
    return {
      items: r.items.map((x: any) => ({ id: x.id, kind: x.kind || 'page', target: typeof x.target === 'string' ? safeJSON(x.target) : (x.target || {}), title: x.title || '',
        group_id: x.group_id || '', position: x.position || '', page: x.page || x.meta })),
      groups: (r.groups || []).map((g: any) => ({ id: g.id, name: g.name || '', position: g.position || '' })),
      legacy: false,
    }
  }
  // 旧服务器只有页面收藏
  return { items: (r.pages || []).map((p: PageMeta, i: number) => ({ id: p.id, kind: 'page' as const, target: { page: p.id }, title: '', group_id: '', position: String(i).padStart(6, '0'), page: p })), groups: [], legacy: true }
}

function safeJSON(s: string) { try { return JSON.parse(s) } catch { return {} } }

export async function addBookmark(b: { kind: BookmarkKind; target: Record<string, any>; title?: string; group_id?: string }) {
  if (b.kind === 'page') {
    try { return (await api.post('/api/favorites', b)).item as Bookmark | undefined } catch (e) {
      if (e instanceof ApiError && (e.status === 404 || e.status === 405)) { await api.put(`/api/favorites/${b.target.page}`); return undefined }
      throw e
    }
  }
  return (await api.post('/api/favorites', b)).item as Bookmark | undefined
}

export async function updateBookmark(id: string, patch: { title?: string; group_id?: string; position?: string }) {
  return api.patch(`/api/favorites/${id}`, patch)
}

export async function removeBookmark(id: string) { return api.del(`/api/favorites/${id}`) }

export async function addBookmarkGroup(name: string) { return (await api.post('/api/favorites/groups', { name })).group as BookmarkGroup }
export async function updateBookmarkGroup(id: string, patch: { name?: string; position?: string }) { return api.patch(`/api/favorites/groups/${id}`, patch) }
export async function removeBookmarkGroup(id: string) { return api.del(`/api/favorites/groups/${id}`) }

// ---------- 日记与模板设置 ----------
export interface DailySettings { folder: string; format: string; template: string; open_on_start: boolean }
export interface TemplateSettings { folder: string; date_format: string; time_format: string }
export interface NoteSettings { daily: DailySettings; templates: TemplateSettings }

export const DEFAULT_NOTE_SETTINGS: NoteSettings = {
  daily: { folder: '', format: 'YYYY-MM-DD', template: '', open_on_start: false },
  templates: { folder: '', date_format: 'YYYY-MM-DD', time_format: 'HH:mm' },
}

export async function getNoteSettings(spaceId: string): Promise<NoteSettings> {
  const r = await api.get(`/api/spaces/${spaceId}/settings`)
  const s = r.settings || r
  return { daily: { ...DEFAULT_NOTE_SETTINGS.daily, ...(s.daily || {}) }, templates: { ...DEFAULT_NOTE_SETTINGS.templates, ...(s.templates || {}) } }
}

export async function saveNoteSettings(spaceId: string, s: NoteSettings) {
  return api.put(`/api/spaces/${spaceId}/settings`, s)
}

export async function openDaily(spaceId: string, date?: string): Promise<PageMeta> {
  const r = await api.post('/api/daily', { space: spaceId, ...(date ? { date } : {}) })
  return r.meta || r.page
}

export async function listTemplates(spaceId: string): Promise<PageMeta[]> {
  const r = await api.get(`/api/templates?space=${encodeURIComponent(spaceId)}`)
  return (r.templates || r.pages || []).map((x: any) => x.meta || x)
}

export async function applyTemplate(pageId: string, templateId: string) {
  return api.post('/api/templates/apply', { page: pageId, template: templateId })
}

// ---------- 标题搜索 ----------
export interface TitleHit { meta: PageMeta; alias?: string; path?: string }
export async function searchTitles(q: string, limit = 30, signal?: AbortSignal): Promise<TitleHit[]> {
  const r = await api.get(`/api/search?mode=titles&q=${encodeURIComponent(q)}&limit=${limit}`, { signal })
  return (r.results || []).map((x: any) => ({ meta: x.meta || x, alias: x.alias, path: x.path }))
}

// ---------- 图谱 ----------
export interface GraphNode { id: string; title: string; kind: 'page' | 'tag' | 'file' | 'unresolved'; x: number; y: number; r: number; color?: string; icon?: string }
export interface GraphEdge { a: string; b: string }
export interface GraphData { nodes: GraphNode[]; edges: GraphEdge[] }
export interface GraphFilters { tags?: string[]; folders?: string[]; show_orphans?: boolean; show_attachments?: boolean; show_tags?: boolean; show_unresolved?: boolean; q?: string }

export async function getGraph(opts: { space?: string; scope: 'all' | 'local'; page?: string; depth?: number; filters?: GraphFilters; w?: number; h?: number; pinned?: Record<string, [number, number]> }, signal?: AbortSignal): Promise<GraphData> {
  const q = new URLSearchParams()
  q.set('scope', opts.scope)
  if (opts.space) q.set('space', opts.space)
  if (opts.page) q.set('page', opts.page)
  if (opts.depth) q.set('depth', String(opts.depth))
  if (opts.w) q.set('w', String(Math.round(opts.w)))
  if (opts.h) q.set('h', String(Math.round(opts.h)))
  const f = opts.filters || {}
  for (const t of f.tags || []) q.append('tag', t)
  for (const x of f.folders || []) q.append('folder', x)
  if (f.q) q.set('q', f.q)
  if (f.show_orphans !== undefined) q.set('orphans', f.show_orphans ? '1' : '0')
  if (f.show_attachments !== undefined) q.set('attachments', f.show_attachments ? '1' : '0')
  if (f.show_tags !== undefined) q.set('tags', f.show_tags ? '1' : '0')
  if (f.show_unresolved !== undefined) q.set('unresolved', f.show_unresolved ? '1' : '0')
  if (opts.pinned && Object.keys(opts.pinned).length) q.set('pinned', JSON.stringify(opts.pinned))
  const r = await api.get(`/api/graph?${q}`, { signal })
  return {
    nodes: (r.nodes || []).map((n: any) => ({ id: n.id, title: n.title ?? '', kind: n.kind || 'page', x: +n.x || 0, y: +n.y || 0, r: +n.r || 4, color: n.color, icon: n.icon })),
    edges: (r.edges || []).map((e: any) => ({ a: e.a ?? e.source ?? e.from, b: e.b ?? e.target ?? e.to })),
  }
}

// ---------- 散落文件 ----------
export interface LooseFile { id: string; page_id: string; name: string; size: number; mime: string; created_at?: number }

// ---------- 设备令牌 ----------
export interface DeviceToken { id: string; name: string; created_at: number; last_used_at?: number; expires_at?: number; prefix?: string }
export async function listDevices(): Promise<DeviceToken[]> {
  const r = await api.get('/api/me/tokens')
  return (r.tokens || []).filter((x: any) => x.kind === 'device')
}
export async function revokeDevice(id: string) { return api.del(`/api/me/tokens/${id}`) }
