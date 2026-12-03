// 命令面板的命令表（docs/desktop.md §13.5）：id、名字（文案键）、分类、默认快捷键、是否需要当前页面。
import type { Router } from 'vue-router'
import { useUI } from '@/stores/ui'
import { useWorkspace } from '@/stores/workspace'
import { useToast } from '@/stores/toast'
import { i18n, errorText } from '@/i18n'
import { pageCtx } from './pageCtx'
import { openToday, dailyNeighbor } from './notesActions'

export interface Command {
  id: string
  /** 文案键：cmd.<id> */
  group: 'nav' | 'page' | 'panel' | 'notes' | 'view' | 'app'
  icon: string
  /** 默认快捷键（Mod = Mac 上的 ⌘、其他系统的 Ctrl） */
  keys?: string
  needsPage?: boolean
  needsEditor?: boolean
  run: (router: Router) => unknown
}

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)

/** 显示用的快捷键文字。 */
export function keyLabel(keys?: string): string {
  if (!keys) return ''
  return keys.split('+').map((k) => (k === 'Mod' ? (isMac ? '⌘' : 'Ctrl') : k === 'Shift' ? (isMac ? '⇧' : 'Shift') : k === 'Alt' ? (isMac ? '⌥' : 'Alt') : k)).join(isMac ? '' : '+')
}

function act(name: keyof NonNullable<typeof pageCtx.actions>) { return () => pageCtx.actions?.[name]() }

function panel(tab: string) { return () => useUI().toggleRight(tab, true) }

async function guard(p: Promise<unknown> | unknown) {
  try { await p } catch (e) { useToast().error(errorText(e)) }
}

export const COMMANDS: Command[] = [
  { id: 'switcher', group: 'nav', icon: 'switcher', keys: 'Mod+O', run: () => { useUI().switcherOpen = true } },
  { id: 'search', group: 'nav', icon: 'search', keys: 'Mod+Shift+F', run: () => useUI().openSearch() },
  { id: 'home', group: 'nav', icon: 'home', run: (r) => r.push('/') },
  { id: 'graph', group: 'nav', icon: 'graph', run: (r) => r.push({ name: 'graph' }) },
  { id: 'tags', group: 'nav', icon: 'tags', run: (r) => r.push({ name: 'tags' }) },
  { id: 'newPage', group: 'nav', icon: 'new-page', run: (r) => guard(useWorkspace().createPage({}).then((m) => r.push(`/p/${m.id}`))) },
  { id: 'dailyToday', group: 'notes', icon: 'daily', run: (r) => guard(openToday(r)) },
  { id: 'dailyPrev', group: 'notes', icon: 'chevron-left', run: (r) => guard(dailyNeighbor(r, -1).then((ok) => { if (!ok) useToast().info(i18n.global.t('daily.noPrev')) })) },
  { id: 'dailyNext', group: 'notes', icon: 'chevron-right', run: (r) => guard(dailyNeighbor(r, 1).then((ok) => { if (!ok) useToast().info(i18n.global.t('daily.noNext')) })) },
  { id: 'templateInsert', group: 'notes', icon: 'template', needsEditor: true, run: () => { useUI().templatePicker = 'insert' } },
  { id: 'templateCreate', group: 'notes', icon: 'template', run: () => { useUI().templatePicker = 'create' } },
  { id: 'bookmark', group: 'page', icon: 'star', needsPage: true, run: act('toggleBookmark') },
  { id: 'addProperty', group: 'page', icon: 'list', needsEditor: true, run: act('addProperty') },
  { id: 'fullWidth', group: 'page', icon: 'full-width', needsPage: true, run: act('toggleFullWidth') },
  { id: 'lock', group: 'page', icon: 'lock', needsPage: true, run: act('toggleLock') },
  { id: 'history', group: 'page', icon: 'history', needsPage: true, run: act('history') },
  { id: 'share', group: 'page', icon: 'share', needsPage: true, run: act('share') },
  { id: 'export', group: 'page', icon: 'download', needsPage: true, run: act('export') },
  { id: 'copyLink', group: 'page', icon: 'link', needsPage: true, run: act('copyLink') },
  { id: 'duplicate', group: 'page', icon: 'duplicate', needsPage: true, run: act('duplicate') },
  { id: 'trash', group: 'page', icon: 'trash', needsPage: true, run: act('trash') },
  { id: 'panelToggle', group: 'panel', icon: 'panel-right', keys: 'Mod+Shift+\\', needsPage: true, run: () => useUI().toggleRight() },
  { id: 'panelOutline', group: 'panel', icon: 'outline', needsPage: true, run: panel('outline') },
  { id: 'panelBacklinks', group: 'panel', icon: 'backlink', needsPage: true, run: panel('backlinks') },
  { id: 'panelOutgoing', group: 'panel', icon: 'outlink', needsPage: true, run: panel('outgoing') },
  { id: 'panelTags', group: 'panel', icon: 'tags', needsPage: true, run: panel('tags') },
  { id: 'panelGraph', group: 'panel', icon: 'graph', needsPage: true, run: panel('graph') },
  { id: 'panelComments', group: 'panel', icon: 'comment', needsPage: true, run: panel('comments') },
  { id: 'panelInfo', group: 'panel', icon: 'info', needsPage: true, run: panel('info') },
  { id: 'sidebar', group: 'view', icon: 'sidebar', keys: 'Mod+\\', run: () => useUI().toggleSidebar() },
  { id: 'agent', group: 'view', icon: 'assistant', keys: 'Mod+J', run: () => useUI().toggleAgent() },
  { id: 'theme', group: 'view', icon: 'moon', run: () => { const ui = useUI(); ui.appearance.theme = ui.effectiveTheme === 'dark' ? 'light' : 'dark' } },
  { id: 'settings', group: 'app', icon: 'settings', run: () => useUI().openSettings() },
  { id: 'notesSettings', group: 'app', icon: 'daily', run: () => useUI().openSettings('notes') },
]

/** 当前能用的命令。 */
export function available(): Command[] {
  return COMMANDS.filter((c) => (!c.needsPage || !!pageCtx.id) && (!c.needsEditor || (!!pageCtx.editor && pageCtx.editable && !pageCtx.isDb)))
}

const RECENT_KEY = 'ln.recentCmds'
export function recentCommands(): string[] {
  try { return JSON.parse(localStorage.getItem(RECENT_KEY) || '[]') } catch { return [] }
}
export function touchCommand(id: string) {
  const list = [id, ...recentCommands().filter((x) => x !== id)].slice(0, 12)
  try { localStorage.setItem(RECENT_KEY, JSON.stringify(list)) } catch {}
}

export function runCommand(c: Command, router: Router) {
  touchCommand(c.id)
  return c.run(router)
}

/** 全局快捷键：命中返回 true。 */
export function matchShortcut(e: KeyboardEvent): Command | null {
  const mod = isMac ? e.metaKey : e.ctrlKey
  if (!mod) return null
  for (const c of available()) {
    if (!c.keys) continue
    const parts = c.keys.split('+')
    const key = parts[parts.length - 1]
    const wantShift = parts.includes('Shift')
    const wantAlt = parts.includes('Alt')
    if (wantShift !== e.shiftKey || wantAlt !== e.altKey) continue
    const k = e.key.length === 1 ? e.key.toUpperCase() : e.key
    if (k === key.toUpperCase() || (key === '\\' && (e.code === 'Backslash'))) return c
  }
  return null
}
