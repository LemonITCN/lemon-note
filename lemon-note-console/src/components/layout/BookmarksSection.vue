<script setup lang="ts">
// 侧栏「书签」（docs/desktop.md §13.4）：页面、标题块、搜索条件、图谱视图；可建分组，拖动排序与归组。
import { ref, computed, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import IconBtn from '@/components/ui/IconBtn.vue'
import Menu from '@/components/ui/Menu.vue'
import PageIcon from '@/components/page/PageIcon.vue'
import { useWorkspace } from '@/stores/workspace'
import { useUI } from '@/stores/ui'
import { useToast } from '@/stores/toast'
import { errorText } from '@/i18n'
import { between } from '@/lib/fracidx'
import { confirmDialog } from '@/lib/confirm'
import { updateBookmark, removeBookmark, addBookmarkGroup, updateBookmarkGroup, removeBookmarkGroup, type Bookmark, type BookmarkGroup } from '@/api/notes'

const { t } = useI18n()
const ws = useWorkspace()
const ui = useUI()
const router = useRouter()
const toast = useToast()
const open = ref(localStorage.getItem('ln.bmOpen') !== '0')
const collapsed = ref<Set<string>>(new Set(JSON.parse(localStorage.getItem('ln.bmCollapsed') || '[]')))
const editing = ref('')
const editText = ref('')
const drag = ref<{ kind: 'item' | 'group'; id: string } | null>(null)
const drop = ref<{ id: string; where: 'before' | 'after' | 'inside' } | null>(null)

const bm = computed(() => ws.bookmarks)
const sortPos = <T extends { position: string; id: string }>(a: T, b: T) => (a.position < b.position ? -1 : a.position > b.position ? 1 : a.id < b.id ? -1 : 1)
const groups = computed(() => [...bm.value.groups].sort(sortPos))
const visible = (b: Bookmark) => b.kind !== 'page' || !(ws.pages.get(b.target.page) || b.page)?.trashed_at
const itemsOf = (gid: string) => bm.value.items.filter((b) => (b.group_id || '') === gid && visible(b)).sort(sortPos)
const ungrouped = computed(() => itemsOf(''))
const total = computed(() => bm.value.items.filter(visible).length + bm.value.groups.length)

function save() {
  try {
    localStorage.setItem('ln.bmOpen', open.value ? '1' : '0')
    localStorage.setItem('ln.bmCollapsed', JSON.stringify([...collapsed.value]))
  } catch {}
}
function toggleGroup(id: string) { const s = new Set(collapsed.value); if (s.has(id)) s.delete(id); else s.add(id); collapsed.value = s; save() }

// ---- 显示 ----
function pageOf(b: Bookmark) { return ws.pages.get(b.target.page) || b.page }
function label(b: Bookmark): string {
  if (b.title) return b.title
  if (b.kind === 'page') return pageOf(b)?.title || t('common.untitled')
  if (b.kind === 'block') return pageOf(b)?.title || t('common.untitled')
  if (b.kind === 'search') return b.target.query || t('nav.search')
  return t('bookmarks.graph')
}
function sub(b: Bookmark): string {
  if (b.kind === 'block' && b.title) return pageOf(b)?.title || ''
  return ''
}
function icon(b: Bookmark) { return b.kind === 'block' ? 'toc' : b.kind === 'search' ? 'search' : 'graph' }

function go(b: Bookmark) {
  if (b.kind === 'page') router.push(`/p/${b.target.page}`)
  else if (b.kind === 'block') router.push(`/p/${b.target.page}#${b.target.block}`)
  else if (b.kind === 'search') ui.openSearch(b.target.query || '')
  else router.push({ name: 'graph', query: b.target.query || {} })
  if (ui.isMobile) ui.mobileSidebar = false
}

// ---- 编辑 ----
async function startRename(id: string, text: string) {
  editing.value = id
  editText.value = text
  await nextTick()
  const el = document.querySelector<HTMLInputElement>('.bm-edit')
  el?.focus()
  el?.select()
}
async function commitRename() {
  const id = editing.value
  if (!id) return
  editing.value = ''
  const g = bm.value.groups.find((x) => x.id === id)
  try {
    if (g) { if (editText.value.trim() && editText.value !== g.name) { g.name = editText.value.trim(); await updateBookmarkGroup(id, { name: g.name }) } }
    else {
      const b = bm.value.items.find((x) => x.id === id)
      if (b && editText.value !== label(b)) { b.title = editText.value.trim(); await updateBookmark(id, { title: b.title }) }
    }
  } catch (e) { toast.error(errorText(e)); ws.loadBookmarks() }
}
function editKey(e: KeyboardEvent) {
  if (e.isComposing) return
  if (e.key === 'Enter') commitRename()
  if (e.key === 'Escape') editing.value = ''
}

async function newGroup() {
  try {
    const g = await addBookmarkGroup(t('bookmarks.newGroup'))
    await ws.loadBookmarks()
    open.value = true
    if (g?.id) startRename(g.id, g.name)
  } catch (e) { toast.error(errorText(e)) }
}

async function remove(b: Bookmark) {
  try { await removeBookmark(b.id, bm.value.legacy ? b.target.page : undefined); await ws.loadBookmarks() } catch (e) { toast.error(errorText(e)) }
}
async function removeGroup(g: BookmarkGroup) {
  if (!(await confirmDialog({ title: t('bookmarks.deleteGroup'), message: t('bookmarks.deleteGroupMsg', { name: g.name }), danger: true }))) return
  try { await removeBookmarkGroup(g.id); await ws.loadBookmarks() } catch (e) { toast.error(errorText(e)) }
}
async function moveTo(b: Bookmark, gid: string) {
  b.group_id = gid
  b.position = '\uffff'
  try { await updateBookmark(b.id, { group_id: gid, move: true }); await ws.loadBookmarks() } catch (e) { toast.error(errorText(e)); ws.loadBookmarks() }
}

function itemMenu(b: Bookmark) {
  return [
    { label: t('common.rename'), icon: 'edit', disabled: bm.value.legacy, run: () => startRename(b.id, label(b)) },
    ...(groups.value.length && !bm.value.legacy ? [{ heading: t('bookmarks.moveTo') },
      ...(b.group_id ? [{ label: t('bookmarks.ungrouped'), icon: 'bookmark', run: () => moveTo(b, '') }] : []),
      ...groups.value.filter((g) => g.id !== b.group_id).map((g) => ({ label: g.name, icon: 'folder', run: () => moveTo(b, g.id) })), { separator: true }] : [{ separator: true }]),
    { label: t('bookmarks.remove'), icon: 'star-off', danger: true, run: () => remove(b) },
  ]
}
function groupMenu(g: BookmarkGroup) {
  return [
    { label: t('common.rename'), icon: 'edit', run: () => startRename(g.id, g.name) },
    { separator: true },
    { label: t('bookmarks.deleteGroup'), icon: 'trash', danger: true, run: () => removeGroup(g) },
  ]
}

// ---- 拖动 ----
function onDragStart(e: DragEvent, kind: 'item' | 'group', id: string) {
  if (bm.value.legacy) return e.preventDefault()
  drag.value = { kind, id }
  e.dataTransfer!.effectAllowed = 'move'
  e.dataTransfer!.setData('text/plain', id)
}
function onDragOver(e: DragEvent, id: string, isGroup: boolean) {
  const d = drag.value
  if (!d || d.id === id) return
  if (d.kind === 'group' && !isGroup) return
  e.preventDefault()
  const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
  const y = (e.clientY - r.top) / r.height
  drop.value = { id, where: isGroup && d.kind === 'item' ? 'inside' : y < 0.5 ? 'before' : 'after' }
}
function onDragOverHeader(e: DragEvent) {
  if (drag.value?.kind !== 'item') return
  e.preventDefault()
  drop.value = { id: '', where: 'inside' }
}
/** 本地先挪到位（立刻看到效果），服务器按 after_id / first 排好后再拉一次。 */
async function onDrop(e: DragEvent) {
  e.preventDefault()
  const d = drag.value
  const target = drop.value
  drag.value = null
  drop.value = null
  if (!d || !target) return
  try {
    if (d.kind === 'group') {
      const list = groups.value.filter((g) => g.id !== d.id)
      const i = list.findIndex((g) => g.id === target.id)
      if (i < 0) return
      const [a, b] = target.where === 'before' ? [list[i - 1], list[i]] : [list[i], list[i + 1]]
      const g = bm.value.groups.find((x) => x.id === d.id)!
      g.position = between(a?.position || null, b?.position || null)
      await updateBookmarkGroup(d.id, a ? { after_id: a.id, move: true } : { first: true, move: true })
      await ws.loadBookmarks()
      return
    }
    const b = bm.value.items.find((x) => x.id === d.id)
    if (!b) return
    let gid: string
    let place: { after_id?: string; first?: boolean }
    let pos: string
    if (target.where === 'inside') {
      gid = target.id
      const last = itemsOf(gid).filter((x) => x.id !== b.id).at(-1)
      place = last ? { after_id: last.id } : { first: true }
      pos = between(last?.position || null, null)
      if (gid) { const s = new Set(collapsed.value); s.delete(gid); collapsed.value = s; save() }
    } else {
      const ref = bm.value.items.find((x) => x.id === target.id)
      if (!ref) return
      gid = ref.group_id || ''
      const list = itemsOf(gid).filter((x) => x.id !== b.id)
      const i = list.findIndex((x) => x.id === ref.id)
      const [x, y] = target.where === 'before' ? [list[i - 1], list[i]] : [list[i], list[i + 1]]
      place = x ? { after_id: x.id } : { first: true }
      pos = between(x?.position || null, y?.position || null)
    }
    b.group_id = gid
    b.position = pos
    await updateBookmark(b.id, { group_id: gid, move: true, ...place })
    await ws.loadBookmarks()
  } catch (err) { toast.error(errorText(err)); ws.loadBookmarks() }
}
function onDragEnd() { drag.value = null; drop.value = null }
const dropCls = (id: string) => (drop.value?.id === id ? 'drop-' + drop.value.where : '')
</script>

<template>
  <template v-if="total">
    <div class="sec" :class="{ droppable: drop?.id === '' }" @dragover="onDragOverHeader" @dragleave="drop = null" @drop="onDrop">
      <button class="sec-t" @click="open = !open; save()">{{ t('nav.favorites') }}<Icon :name="open ? 'chevron-down' : 'chevron-right'" :size="12" /></button>
      <IconBtn v-if="!bm.legacy" class="sec-add" icon="folder-plus" :size="14" :label="t('bookmarks.newGroup')" @click="newGroup" />
    </div>
    <template v-if="open">
      <template v-for="b in ungrouped" :key="b.id">
        <div class="item bm" :class="[dropCls(b.id), { missing: b.missing }]" draggable="true" @dragstart="onDragStart($event, 'item', b.id)" @dragend="onDragEnd"
          @dragover="onDragOver($event, b.id, false)" @dragleave="drop = null" @drop="onDrop" @click="editing !== b.id && go(b)">
          <PageIcon v-if="b.kind === 'page'" :icon="pageOf(b)?.icon" :kind="pageOf(b)?.kind || 'page'" :size="17" />
          <Icon v-else :name="icon(b)" :size="16" class="bi" />
          <input v-if="editing === b.id" v-model="editText" class="bm-edit" @keydown="editKey" @blur="commitRename" @click.stop />
          <span v-else class="ln-ellipsis lb">{{ label(b) }}<span v-if="sub(b)" class="sb"> · {{ sub(b) }}</span></span>
          <span class="acts" @click.stop><Menu :items="itemMenu(b)"><IconBtn icon="more" :size="15" :label="t('common.more')" /></Menu></span>
        </div>
      </template>
      <template v-for="g in groups" :key="g.id">
        <div class="item grp" :class="dropCls(g.id)" draggable="true" @dragstart="onDragStart($event, 'group', g.id)" @dragend="onDragEnd"
          @dragover="onDragOver($event, g.id, true)" @dragleave="drop = null" @drop="onDrop" @click="editing !== g.id && toggleGroup(g.id)">
          <Icon :name="collapsed.has(g.id) ? 'chevron-right' : 'chevron-down'" :size="13" class="bi tw" />
          <Icon name="folder" :size="16" class="bi" />
          <input v-if="editing === g.id" v-model="editText" class="bm-edit" @keydown="editKey" @blur="commitRename" @click.stop />
          <span v-else class="ln-ellipsis lb">{{ g.name }}</span>
          <span class="acts" @click.stop><Menu :items="groupMenu(g)"><IconBtn icon="more" :size="15" :label="t('common.more')" /></Menu></span>
        </div>
        <template v-if="!collapsed.has(g.id)">
          <div v-for="b in itemsOf(g.id)" :key="b.id" class="item bm in" :class="[dropCls(b.id), { missing: b.missing }]" draggable="true" @dragstart="onDragStart($event, 'item', b.id)" @dragend="onDragEnd"
            @dragover="onDragOver($event, b.id, false)" @dragleave="drop = null" @drop="onDrop" @click="editing !== b.id && go(b)">
            <PageIcon v-if="b.kind === 'page'" :icon="pageOf(b)?.icon" :kind="pageOf(b)?.kind || 'page'" :size="17" />
            <Icon v-else :name="icon(b)" :size="16" class="bi" />
            <input v-if="editing === b.id" v-model="editText" class="bm-edit" @keydown="editKey" @blur="commitRename" @click.stop />
            <span v-else class="ln-ellipsis lb">{{ label(b) }}<span v-if="sub(b)" class="sb"> · {{ sub(b) }}</span></span>
            <span class="acts" @click.stop><Menu :items="itemMenu(b)"><IconBtn icon="more" :size="15" :label="t('common.more')" /></Menu></span>
          </div>
          <div v-if="!itemsOf(g.id).length" class="empty-g">{{ t('bookmarks.emptyGroup') }}</div>
        </template>
      </template>
    </template>
  </template>
</template>

<style scoped>
.sec { display: flex; align-items: center; justify-content: space-between; padding: 8px 10px 2px 14px; }
.sec.droppable .sec-t { color: var(--accent); }
.sec-t { display: flex; align-items: center; gap: 4px; border: 0; background: none; font-size: 12px; font-weight: 500; color: var(--text-3); padding: 4px 0; }
.sec-add { width: 20px !important; height: 20px !important; opacity: 0; }
.sec:hover .sec-add { opacity: 1; }
.item { position: relative; display: flex; align-items: center; gap: 8px; height: var(--row-h); padding: 0 4px 0 10px; margin: 0 6px; border-radius: 5px; color: var(--text-2); cursor: pointer; user-select: none; }
.item:hover { background: var(--bg-hover); color: var(--text); }
.item.in { padding-left: 30px; }
.item.missing .lb { color: var(--text-3); text-decoration: line-through; }
.grp { gap: 4px; padding-left: 4px; }
.bi { color: var(--text-3); flex: none; }
.tw { width: 18px; }
.lb { flex: 1; min-width: 0; }
.sb { color: var(--text-3); font-size: 12.5px; }
.acts { display: none; }
.item:hover .acts { display: flex; }
.acts :deep(.icon-btn) { width: 22px; height: 22px; }
.bm-edit { flex: 1; min-width: 0; height: 22px; border: 1px solid var(--accent); border-radius: 4px; background: var(--bg); color: var(--text); font: inherit; padding: 0 4px; outline: none; }
.empty-g { font-size: 12.5px; color: var(--text-3); height: 26px; display: flex; align-items: center; padding-left: 50px; }
.drop-inside { background: var(--accent-soft) !important; box-shadow: inset 0 0 0 1px var(--accent); }
.drop-before::before, .drop-after::after { content: ''; position: absolute; left: 8px; right: 8px; height: 2px; background: var(--accent); border-radius: 2px; }
.drop-before::before { top: -1px; }
.drop-after::after { bottom: -1px; }
</style>
