<script setup lang="ts">
// 大纲：标题树，点击跳转，当前阅读位置高亮。
import { ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Editor } from '@tiptap/core'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ editor: Editor | null | undefined; scrollEl: HTMLElement | null | undefined }>()
const emit = defineEmits<{ bookmark: [blockId: string, text: string] }>()
const { t } = useI18n()
interface Item { level: number; text: string; pos: number; id: string }
const items = ref<Item[]>([])
const current = ref(-1)
let timer: number | undefined

function collect() {
  const e = props.editor
  if (!e || e.isDestroyed) { items.value = []; return }
  const out: Item[] = []
  e.state.doc.descendants((n, pos) => {
    if (n.type.name === 'heading') out.push({ level: n.attrs.level, text: n.textContent, pos, id: topId(e, pos) })
    else if (n.type.name === 'toggle' && n.attrs.level) out.push({ level: n.attrs.level, text: n.firstChild?.textContent || '', pos, id: topId(e, pos) })
  })
  items.value = out
  track()
}

function topId(e: Editor, pos: number): string {
  const $p = e.state.doc.resolve(pos)
  return ($p.depth === 0 ? e.state.doc.nodeAt(pos)?.attrs.id : $p.node(1).attrs.id) || ''
}

function schedule() { clearTimeout(timer); timer = window.setTimeout(collect, 250) }

function track() {
  const e = props.editor
  const sc = props.scrollEl
  if (!e || !sc || e.isDestroyed) return
  const top = sc.getBoundingClientRect().top + 80
  let cur = -1
  items.value.forEach((it, i) => {
    const dom = e.view.nodeDOM(it.pos) as HTMLElement | null
    if (dom && dom.getBoundingClientRect().top <= top) cur = i
  })
  current.value = cur
}

function go(it: Item) {
  const e = props.editor
  if (!e) return
  const dom = e.view.nodeDOM(it.pos) as HTMLElement | null
  dom?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

let offEditor: (() => void) | null = null
watch(() => props.editor, (e) => {
  offEditor?.()
  offEditor = null
  if (e) { e.on('update', schedule); offEditor = () => e.off('update', schedule) }
  collect()
}, { immediate: true })
watch(() => props.scrollEl, (el, old) => {
  old?.removeEventListener('scroll', track)
  el?.addEventListener('scroll', track, { passive: true })
}, { immediate: true })
onBeforeUnmount(() => { offEditor?.(); props.scrollEl?.removeEventListener('scroll', track); clearTimeout(timer) })

const minLevel = () => Math.min(...items.value.map((i) => i.level), 3)
</script>

<template>
  <div class="ol">
    <div v-for="(it, i) in items" :key="it.pos" class="oi" :class="{ cur: i === current }" :style="{ paddingLeft: 10 + (it.level - minLevel()) * 14 + 'px' }" @click="go(it)">
      <span class="ln-ellipsis">{{ it.text || t('common.untitled') }}</span>
      <button v-if="it.id" class="bm" :title="t('bookmarks.add')" @click.stop="emit('bookmark', it.id, it.text)"><Icon name="star" :size="13" /></button>
    </div>
    <p v-if="!items.length" class="empty">{{ t('panel.noHeadings') }}</p>
  </div>
</template>

<style scoped>
.ol { padding: 8px 6px; }
.oi { display: flex; align-items: center; gap: 4px; height: 28px; padding-right: 4px; border-radius: 5px; color: var(--text-2); cursor: pointer; font-size: 13.5px; position: relative; }
.oi:hover { background: var(--bg-hover); color: var(--text); }
.oi.cur { color: var(--accent); }
.oi.cur::before { content: ''; position: absolute; left: 2px; top: 7px; bottom: 7px; width: 2px; border-radius: 1px; background: var(--accent); }
.oi > span { flex: 1; min-width: 0; }
.bm { border: 0; background: none; color: var(--text-3); padding: 3px; border-radius: 4px; display: none; }
.oi:hover .bm { display: flex; }
.bm:hover { color: var(--text); background: var(--bg-active); }
.empty { color: var(--text-3); font-size: 13px; text-align: center; padding: 24px 0; margin: 0; }
</style>
