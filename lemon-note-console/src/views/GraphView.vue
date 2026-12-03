<script setup lang="ts">
// 全库图谱：Canvas 2D 照服务器 /api/graph 的布局结果画；筛选（搜索、标签、附件、孤立页、未解析链接、标签过滤、只看某页面下）可收藏为书签。
import { ref, reactive, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter, useRoute } from 'vue-router'
import GraphCanvas from '@/components/graph/GraphCanvas.vue'
import Icon from '@/components/icons/Icon.vue'
import IconBtn from '@/components/ui/IconBtn.vue'
import Switch from '@/components/ui/Switch.vue'
import { getGraph, getTags, type GraphData, type GraphNode, type TagCount } from '@/api/notes'
import { useWorkspace } from '@/stores/workspace'
import { useUI } from '@/stores/ui'
import { useToast } from '@/stores/toast'
import { errorText } from '@/i18n'
import { realtime } from '@/lib/realtime'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const ws = useWorkspace()
const ui = useUI()
const toast = useToast()
const canvasRef = ref<InstanceType<typeof GraphCanvas>>()
const data = ref<GraphData | null>(null)
const loading = ref(false)
const failed = ref('')
const panelOpen = ref(!ui.isMobile)
const allTags = ref<TagCount[]>([])
const tagInput = ref('')
let ctrl: AbortController | null = null
let timer: number | undefined
let pinned: Record<string, [number, number]> = {}

const q1 = (k: string) => { const v = route.query[k]; return Array.isArray(v) ? v[0] || '' : v || '' }
const qa = (k: string) => { const v = route.query[k]; return (Array.isArray(v) ? v : v ? [v] : []).filter((x): x is string => !!x) }
const f = reactive({
  q: q1('q'),
  tags: q1('show_tags') === '1',
  attachments: q1('attachments') === '1',
  orphans: q1('orphans') !== '0',
  unresolved: q1('unresolved') === '1',
  tagFilter: qa('tag'),
  folder: q1('folder'),
})
const focus = computed(() => q1('focus'))
const space = computed(() => ws.currentSpace?.space.id || '')

/** 当前筛选写成地址参数（书签里存的就是它）。 */
function asQuery(): Record<string, any> {
  const o: Record<string, any> = {}
  if (f.q) o.q = f.q
  if (f.tags) o.show_tags = '1'
  if (f.attachments) o.attachments = '1'
  if (!f.orphans) o.orphans = '0'
  if (f.unresolved) o.unresolved = '1'
  if (f.tagFilter.length) o.tag = [...f.tagFilter]
  if (f.folder) o.folder = f.folder
  return o
}

async function load() {
  ctrl?.abort()
  ctrl = new AbortController()
  loading.value = true
  try {
    const g = await getGraph({ scope: 'all', space: space.value, filters: { tags: f.tagFilter, folders: f.folder ? [f.folder] : [], show_tags: f.tags, show_attachments: f.attachments, show_orphans: f.orphans, show_unresolved: f.unresolved },
      pinned, w: window.innerWidth, h: window.innerHeight }, ctrl.signal)
    data.value = f.folder ? underFolder(g, f.folder) : g
    failed.value = ''
  } catch (e: any) { if (e?.name !== 'AbortError') failed.value = errorText(e) } finally { loading.value = false }
}

/** 只留某页面（含自身）下的页面，以及与它们相连的标签、附件、未创建链接节点。 */
function underFolder(g: GraphData, root: string): GraphData {
  const inside = (id: string) => {
    let p = ws.pages.get(id)
    let guard = 0
    while (p && guard++ < 64) { if (p.id === root) return true; p = p.parent_id ? ws.pages.get(p.parent_id) : undefined }
    return false
  }
  const keep = new Set(g.nodes.filter((n) => n.kind === 'page' && inside(n.id)).map((n) => n.id))
  for (const e of g.edges) {
    const na = g.nodes.find((n) => n.id === e.a)
    const nb = g.nodes.find((n) => n.id === e.b)
    if (keep.has(e.a) && nb && nb.kind !== 'page') keep.add(e.b)
    if (keep.has(e.b) && na && na.kind !== 'page') keep.add(e.a)
  }
  return { nodes: g.nodes.filter((n) => keep.has(n.id)), edges: g.edges.filter((e) => keep.has(e.a) && keep.has(e.b)) }
}

function schedule(delay = 250) { clearTimeout(timer); timer = window.setTimeout(load, delay) }
watch(() => [f.tags, f.attachments, f.orphans, f.unresolved, f.tagFilter.join('|'), f.folder, space.value], () => {
  router.replace({ query: { ...asQuery(), ...(focus.value ? { focus: focus.value } : {}) } })
  pinned = {}
  schedule()
})
watch(() => f.q, () => router.replace({ query: { ...asQuery(), ...(focus.value ? { focus: focus.value } : {}) } }))
// 从书签打开另一组筛选
watch(() => route.query, () => {
  if (route.name !== 'graph') return
  const want = JSON.stringify(asQuery())
  const nq = { ...route.query }
  delete nq.focus
  if (JSON.stringify(nq) === want) return
  Object.assign(f, { q: q1('q'), tags: q1('show_tags') === '1', attachments: q1('attachments') === '1', orphans: q1('orphans') !== '0', unresolved: q1('unresolved') === '1', tagFilter: qa('tag'), folder: q1('folder') })
})

const off = realtime.on('page', () => schedule(3000))
onMounted(async () => {
  load()
  try { allTags.value = await getTags(space.value) } catch { allTags.value = [] }
  document.title = t('nav.graph') + ' - ' + (document.title.split(' - ').pop() || 'Lemon Note')
})
onBeforeUnmount(() => { off(); ctrl?.abort(); clearTimeout(timer) })

function open(n: GraphNode, ev: MouseEvent) {
  if (n.kind === 'tag') router.push({ name: 'tag', params: { tag: n.title } })
  else if (n.kind === 'file') toast.info(n.title)
  else if (n.kind === 'unresolved') toast.info(t('graph.unresolvedNode', { name: n.title }))
  else if (ev.metaKey || ev.ctrlKey) window.open(`/p/${n.id}`, '_blank')
  else router.push(`/p/${n.id}`)
}

function onPinned(p: Record<string, [number, number]>) { pinned = p; schedule(400) }
function relayout() { pinned = {}; canvasRef.value?.resetMoved(); load().then(() => canvasRef.value?.fit()) }

function addTag() {
  const v = tagInput.value.trim().replace(/^#/, '')
  if (v && !f.tagFilter.includes(v)) f.tagFilter = [...f.tagFilter, v]
  tagInput.value = ''
}
const tagSuggest = computed(() => {
  const s = tagInput.value.trim().replace(/^#/, '').toLowerCase()
  if (!s) return []
  return allTags.value.filter((x) => x.tag.toLowerCase().includes(s) && !f.tagFilter.includes(x.tag)).slice(0, 6)
})
const folderOptions = computed(() => [...ws.pages.values()].filter((p) => p.space_id === space.value && !p.trashed_at && !p.database_id && ws.hasChildren(p.id)).sort((a, b) => a.title.localeCompare(b.title)))

async function bookmark() {
  try {
    await ws.bookmark('graph', { query: asQuery() }, f.tagFilter.length ? t('bookmarks.graph') + ' · #' + f.tagFilter.join(' #') : f.q ? t('bookmarks.graph') + ' · ' + f.q : '')
    toast.success(t('bookmarks.added'))
  } catch (e) { toast.error(errorText(e)) }
}

const stats = computed(() => (data.value ? t('graph.stats', { nodes: data.value.nodes.length, edges: data.value.edges.length }) : ''))
</script>

<template>
  <div class="gv">
    <header class="top">
      <Icon name="graph" :size="17" class="ln-faint" />
      <span class="tt">{{ t('nav.graph') }}</span>
      <span class="st">{{ stats }}</span>
      <span class="ln-spacer" />
      <IconBtn icon="minus" :label="t('graph.zoomOut')" @click="canvasRef?.zoom(1 / 1.3)" />
      <IconBtn icon="plus" :label="t('graph.zoomIn')" @click="canvasRef?.zoom(1.3)" />
      <IconBtn icon="expand" :label="t('graph.fit')" @click="canvasRef?.fit()" />
      <IconBtn icon="refresh" :label="t('graph.relayout')" :disabled="loading" @click="relayout" />
      <IconBtn icon="star" :label="t('bookmarks.add')" @click="bookmark" />
      <IconBtn icon="filter" :label="t('graph.filters')" :active="panelOpen" @click="panelOpen = !panelOpen" />
    </header>
    <div class="body">
      <GraphCanvas ref="canvasRef" :data="data" :focus="focus" :filter="f.q" @open="open" @pinned="onPinned" />
      <p v-if="failed" class="msg">{{ failed }}</p>
      <p v-else-if="data && !data.nodes.length && !loading" class="msg">{{ t('graph.empty') }}</p>
      <aside v-if="panelOpen" class="fp">
        <div class="fh">{{ t('graph.filters') }}</div>
        <div class="srch"><Icon name="search" :size="15" /><input v-model="f.q" :placeholder="t('graph.searchPh')" /></div>
        <label class="sw"><span>{{ t('graph.showTags') }}</span><Switch v-model="f.tags" /></label>
        <label class="sw"><span>{{ t('graph.showAttachments') }}</span><Switch v-model="f.attachments" /></label>
        <label class="sw"><span>{{ t('graph.showOrphans') }}</span><Switch v-model="f.orphans" /></label>
        <label class="sw"><span>{{ t('graph.showUnresolved') }}</span><Switch v-model="f.unresolved" /></label>
        <div class="flb">{{ t('graph.onlyTags') }}</div>
        <div class="chips">
          <span v-for="tg in f.tagFilter" :key="tg" class="chip">#{{ tg }}<button :aria-label="t('common.remove')" @click="f.tagFilter = f.tagFilter.filter((x) => x !== tg)"><Icon name="close" :size="11" /></button></span>
          <input v-model="tagInput" class="tin" :placeholder="t('graph.tagPh')" @keydown.enter.prevent="addTag" />
        </div>
        <div v-if="tagSuggest.length" class="sug">
          <button v-for="x in tagSuggest" :key="x.tag" @click="f.tagFilter = [...f.tagFilter, x.tag]; tagInput = ''">#{{ x.tag }}<span>{{ x.count }}</span></button>
        </div>
        <div class="flb">{{ t('graph.onlyUnder') }}</div>
        <select v-model="f.folder" class="sel">
          <option value="">{{ t('graph.wholeSpace') }}</option>
          <option v-for="p in folderOptions" :key="p.id" :value="p.id">{{ p.title || t('common.untitled') }}</option>
        </select>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.gv { height: 100%; display: flex; flex-direction: column; min-width: 0; }
.top { display: flex; align-items: center; gap: 6px; height: 44px; padding: 0 10px 0 16px; flex: none; border-bottom: 1px solid var(--border); }
.tt { font-weight: 600; }
.st { font-size: 12.5px; color: var(--text-3); margin-left: 6px; }
.body { flex: 1; position: relative; min-height: 0; }
.msg { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; color: var(--text-3); margin: 0; pointer-events: none; }
.fp { position: absolute; top: 12px; right: 12px; width: 260px; max-height: calc(100% - 24px); overflow-y: auto; background: var(--bg-elev); border: 1px solid var(--border); border-radius: var(--radius-l); box-shadow: var(--shadow-pop); padding: 10px 12px 12px; display: flex; flex-direction: column; gap: 6px; }
.fh { font-size: 12px; font-weight: 600; color: var(--text-3); }
.srch { display: flex; align-items: center; gap: 6px; height: 30px; border: 1px solid var(--border-strong); border-radius: var(--radius-m); padding: 0 8px; color: var(--text-3); }
.srch input { flex: 1; min-width: 0; border: 0; outline: none; background: none; color: var(--text); font: inherit; font-size: 13.5px; }
.sw { display: flex; align-items: center; justify-content: space-between; font-size: 13.5px; min-height: 30px; }
.flb { font-size: 12px; color: var(--text-3); margin-top: 6px; }
.chips { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; border: 1px solid var(--border-strong); border-radius: var(--radius-m); padding: 4px; }
.chip { display: inline-flex; align-items: center; gap: 2px; background: var(--accent-soft); color: var(--accent); border-radius: 10px; padding: 1px 4px 1px 8px; font-size: 12.5px; }
.chip button { border: 0; background: none; color: inherit; display: flex; padding: 1px; }
.tin { flex: 1; min-width: 60px; border: 0; outline: none; background: none; color: var(--text); font: inherit; font-size: 13px; height: 22px; }
.sug { display: flex; flex-direction: column; }
.sug button { display: flex; justify-content: space-between; border: 0; background: none; text-align: left; padding: 4px 6px; border-radius: 4px; color: var(--text-2); font-size: 13px; }
.sug button:hover { background: var(--bg-hover); }
.sug span { color: var(--text-3); font-size: 12px; }
.sel { height: 30px; border: 1px solid var(--border-strong); border-radius: var(--radius-m); background: var(--bg); color: var(--text); font: inherit; font-size: 13.5px; padding: 0 6px; }
@media (max-width: 760px) { .fp { left: 12px; width: auto; } .st { display: none; } }
</style>
