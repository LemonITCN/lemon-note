<script setup lang="ts">
// 快速切换（Mod+O）：按标题、别名、路径模糊匹配（服务器还支持拼音首字母），最近打开的排前；
// 回车打开、Mod+回车新标签页打开、Shift+回车不存在则新建。
import { ref, computed, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { DialogRoot, DialogPortal, DialogOverlay, DialogContent, DialogTitle } from 'reka-ui'
import Icon from '@/components/icons/Icon.vue'
import PageIcon from './PageIcon.vue'
import { useUI } from '@/stores/ui'
import { useWorkspace } from '@/stores/workspace'
import { useToast } from '@/stores/toast'
import { api } from '@/api/client'
import type { PageMeta } from '@/api/types'
import { searchTitles } from '@/api/notes'
import { fuzzyScore, fuzzyMatches } from '@/lib/fuzzy'
import { keyLabel } from '@/lib/commands'
import { errorText } from '@/i18n'

const { t } = useI18n()
const ui = useUI()
const ws = useWorkspace()
const router = useRouter()
const toast = useToast()
const q = ref('')
const sel = ref(0)
const input = ref<HTMLInputElement>()
const listEl = ref<HTMLElement>()
const recent = ref<string[]>([])
const remote = ref<{ meta: PageMeta; alias?: string; path?: string }[]>([])
let ctrl: AbortController | null = null
let timer: number | undefined

interface Row { meta: PageMeta; alias?: string; path: string; score: number }

function pathOf(p: PageMeta) {
  const names: string[] = []
  let cur = p.parent_id ? ws.pages.get(p.parent_id) : undefined
  let guard = 0
  while (cur && guard++ < 8) { names.unshift(cur.title || t('common.untitled')); cur = cur.parent_id ? ws.pages.get(cur.parent_id) : undefined }
  return names.join(' / ')
}

const rows = computed<Row[]>(() => {
  const s = q.value.trim()
  const rank = new Map(recent.value.map((id, i) => [id, recent.value.length - i]))
  const out = new Map<string, Row>()
  remote.value.forEach((r, i) => {
    if (r.meta.trashed_at) return
    out.set(r.meta.id, { meta: ws.pages.get(r.meta.id) || r.meta, alias: r.alias, path: r.path ?? pathOf(r.meta), score: 5000 - i + (rank.get(r.meta.id) || 0) * 3 })
  })
  for (const p of ws.pages.values()) {
    if (p.trashed_at || out.has(p.id)) continue
    if (!s) {
      const r = rank.get(p.id)
      if (r) out.set(p.id, { meta: p, path: pathOf(p), score: r })
      continue
    }
    const path = pathOf(p)
    const sc = Math.max(fuzzyScore(p.title || '', s), fuzzyScore(path + ' / ' + (p.title || ''), s) * 0.6)
    if (sc > 0) out.set(p.id, { meta: p, path, score: sc + (rank.get(p.id) || 0) * 8 })
  }
  if (!s && out.size < 8) for (const p of [...ws.pages.values()].filter((x) => !x.trashed_at && !out.has(x.id)).sort((a, b) => b.updated_at - a.updated_at).slice(0, 12 - out.size)) out.set(p.id, { meta: p, path: pathOf(p), score: 0 })
  return [...out.values()].sort((a, b) => b.score - a.score).slice(0, 50)
})
const canCreate = computed(() => !!q.value.trim() && !rows.value.some((r) => (r.meta.title || '').toLowerCase() === q.value.trim().toLowerCase()))
const total = computed(() => rows.value.length + (canCreate.value ? 1 : 0))

watch(() => ui.switcherOpen, async (v) => {
  if (!v) return
  q.value = ''
  sel.value = 0
  remote.value = []
  try { recent.value = ((await api.get('/api/recent')).pages || []).map((x: any) => x.meta?.id || x.id).filter(Boolean) } catch { recent.value = [] }
  await nextTick()
  input.value?.focus()
})

watch(q, (v) => {
  sel.value = 0
  clearTimeout(timer)
  ctrl?.abort()
  if (!v.trim()) { remote.value = []; return }
  timer = window.setTimeout(async () => {
    ctrl = new AbortController()
    try { remote.value = await searchTitles(v.trim(), 30, ctrl.signal) } catch { remote.value = [] }
  }, 120)
})

watch(sel, async () => { await nextTick(); listEl.value?.querySelector('.sel')?.scrollIntoView({ block: 'nearest' }) })

function open(r: Row, newTab = false) {
  ui.switcherOpen = false
  if (newTab) window.open(`/p/${r.meta.id}`, '_blank')
  else router.push(`/p/${r.meta.id}`)
}

async function create() {
  const title = q.value.trim()
  if (!title) return
  ui.switcherOpen = false
  try {
    const m = await ws.createPage({ title })
    router.push(`/p/${m.id}`)
  } catch (e) { toast.error(errorText(e)) }
}

function onKey(e: KeyboardEvent) {
  if (e.isComposing) return
  if (e.key === 'ArrowDown') { e.preventDefault(); sel.value = Math.min(sel.value + 1, total.value - 1) }
  else if (e.key === 'ArrowUp') { e.preventDefault(); sel.value = Math.max(sel.value - 1, 0) }
  else if (e.key === 'Enter') {
    e.preventDefault()
    if (e.shiftKey) { const exact = rows.value.find((r) => (r.meta.title || '').toLowerCase() === q.value.trim().toLowerCase()); if (exact) open(exact); else create(); return }
    const r = rows.value[sel.value]
    if (r) open(r, e.metaKey || e.ctrlKey)
    else if (canCreate.value) create()
  }
}

/** 标题里命中的字加粗。 */
function marked(text: string) {
  const idx = new Set(fuzzyMatches(text, q.value.trim()))
  return [...text].map((ch, i) => ({ ch, on: idx.has(i) }))
}
</script>

<template>
  <DialogRoot v-model:open="ui.switcherOpen">
    <DialogPortal>
      <DialogOverlay class="qs-overlay" />
      <DialogContent class="qs" :aria-describedby="undefined">
        <DialogTitle class="sr">{{ t('cmd.switcher') }}</DialogTitle>
        <div class="bar">
          <Icon name="switcher" :size="18" />
          <input ref="input" v-model="q" :placeholder="t('switcher.placeholder')" @keydown="onKey" />
        </div>
        <div ref="listEl" class="list">
          <div v-for="(r, i) in rows" :key="r.meta.id" class="row" :class="{ sel: i === sel }" @mouseenter="sel = i" @click="open(r, $event.metaKey || $event.ctrlKey)">
            <PageIcon :icon="r.meta.icon" :kind="r.meta.kind" :size="17" />
            <div class="txt">
              <div class="tt ln-ellipsis"><span v-for="(c, k) in marked(r.meta.title || t('common.untitled'))" :key="k" :class="{ hit: c.on }">{{ c.ch }}</span><span v-if="r.alias" class="al"> = {{ r.alias }}</span></div>
              <div v-if="r.path" class="pt ln-ellipsis">{{ r.path }}</div>
            </div>
          </div>
          <div v-if="canCreate" class="row" :class="{ sel: sel === rows.length }" @mouseenter="sel = rows.length" @click="create">
            <Icon name="new-page" :size="17" />
            <div class="txt"><div class="tt ln-ellipsis">{{ t('switcher.create', { name: q.trim() }) }}</div></div>
            <span class="ln-kbd">{{ keyLabel('Shift') }} ↵</span>
          </div>
          <p v-if="!total" class="empty">{{ t('editor.noResults') }}</p>
        </div>
        <div class="foot">
          <span><span class="ln-kbd">↑↓</span> {{ t('switcher.nav') }}</span>
          <span><span class="ln-kbd">↵</span> {{ t('common.open') }}</span>
          <span><span class="ln-kbd">{{ keyLabel('Mod') }} ↵</span> {{ t('switcher.newTab') }}</span>
          <span><span class="ln-kbd">{{ keyLabel('Shift') }} ↵</span> {{ t('switcher.createHint') }}</span>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style>
.qs-overlay { position: fixed; inset: 0; background: var(--overlay); z-index: 1000; }
.qs { position: fixed; top: 12vh; left: 50%; transform: translateX(-50%); width: 600px; max-width: calc(100vw - 24px); background: var(--bg-elev); border-radius: 12px; box-shadow: var(--shadow-pop); z-index: 1001; overflow: hidden; outline: none; display: flex; flex-direction: column; }
.qs .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
.qs .bar { display: flex; align-items: center; gap: 10px; padding: 0 16px; height: 52px; border-bottom: 1px solid var(--border); color: var(--text-3); }
.qs .bar input { flex: 1; border: 0; outline: none; background: none; font-size: 16px; color: var(--text); }
.qs .list { max-height: 52vh; overflow: auto; padding: 6px; }
.qs .row { display: flex; align-items: center; gap: 10px; padding: 7px 10px; border-radius: 6px; cursor: pointer; color: var(--text-2); }
.qs .row.sel { background: var(--bg-hover); }
.qs .txt { flex: 1; min-width: 0; }
.qs .tt { color: var(--text); }
.qs .tt .hit { font-weight: 650; color: var(--accent); }
.qs .al { color: var(--text-3); font-size: 12.5px; }
.qs .pt { font-size: 12px; color: var(--text-3); margin-top: 1px; }
.qs .empty { text-align: center; color: var(--text-3); padding: 24px; margin: 0; }
.qs .foot { display: flex; gap: 16px; flex-wrap: wrap; padding: 8px 16px; border-top: 1px solid var(--border); font-size: 12px; color: var(--text-3); }
@media (max-width: 760px) { .qs .foot { display: none; } .qs { top: 8vh; } }
</style>
