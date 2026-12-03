<script setup lang="ts">
// 局部图谱：当前页面周围 N 层的链接关系。
import { ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import GraphCanvas from '@/components/graph/GraphCanvas.vue'
import Segmented from '@/components/ui/Segmented.vue'
import IconBtn from '@/components/ui/IconBtn.vue'
import { getGraph, type GraphData, type GraphNode } from '@/api/notes'
import { realtime } from '@/lib/realtime'
import { errorText } from '@/i18n'

const props = defineProps<{ pageId: string; spaceId: string }>()
const { t } = useI18n()
const router = useRouter()
const data = ref<GraphData | null>(null)
const depth = ref<string>(localStorage.getItem('ln.localGraphDepth') || '1')
const showTags = ref(localStorage.getItem('ln.localGraphTags') === '1')
const failed = ref('')
let ctrl: AbortController | null = null
let timer: number | undefined

async function load() {
  ctrl?.abort()
  ctrl = new AbortController()
  try {
    data.value = await getGraph({ scope: 'local', page: props.pageId, space: props.spaceId, depth: Number(depth.value) || 1, filters: { show_tags: showTags.value, show_orphans: true } }, ctrl.signal)
    failed.value = ''
  } catch (e: any) { if (e?.name !== 'AbortError') failed.value = errorText(e) }
}
watch(() => [props.pageId, depth.value, showTags.value], () => {
  try { localStorage.setItem('ln.localGraphDepth', depth.value); localStorage.setItem('ln.localGraphTags', showTags.value ? '1' : '0') } catch {}
  load()
}, { immediate: true })
const off = realtime.on('page', () => { clearTimeout(timer); timer = window.setTimeout(load, 2000) })
onBeforeUnmount(() => { off(); ctrl?.abort(); clearTimeout(timer) })

function open(n: GraphNode) {
  if (n.kind === 'tag') router.push({ name: 'tag', params: { tag: n.title } })
  else if (n.kind === 'page' && n.id !== props.pageId) router.push(`/p/${n.id}`)
}
</script>

<template>
  <div class="lg">
    <div class="bar">
      <Segmented v-model="depth" class="dep" :options="[{ value: '1', label: '1' }, { value: '2', label: '2' }, { value: '3', label: '3' }]" />
      <span class="lbl">{{ t('graph.depth') }}</span>
      <span class="ln-spacer" />
      <IconBtn icon="hash" :size="15" :active="showTags" :label="t('graph.showTags')" @click="showTags = !showTags" />
      <IconBtn icon="expand" :size="15" :label="t('graph.openFull')" @click="router.push({ name: 'graph', query: { focus: pageId } })" />
    </div>
    <div class="cv">
      <GraphCanvas :data="data" :focus="pageId" compact @open="open" />
      <p v-if="failed" class="err">{{ failed }}</p>
    </div>
  </div>
</template>

<style scoped>
.lg { display: flex; flex-direction: column; height: 100%; min-height: 360px; }
.bar { display: flex; align-items: center; gap: 6px; padding: 8px 10px; }
.dep :deep(button) { height: 24px; padding: 0 9px; }
.lbl { font-size: 12px; color: var(--text-3); }
.cv { flex: 1; position: relative; min-height: 300px; margin: 0 8px 8px; border: 1px solid var(--border); border-radius: var(--radius-m); background: var(--bg); }
.err { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; color: var(--text-3); font-size: 13px; margin: 0; padding: 16px; text-align: center; }
</style>
