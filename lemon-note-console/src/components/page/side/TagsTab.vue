<script setup lang="ts">
// 标签：本页标签（属性 tags + 正文 #标签）与当前空间全部标签树（带计数）。
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import type { Editor } from '@tiptap/core'
import IconBtn from '@/components/ui/IconBtn.vue'
import TagTreeNode from '@/components/tags/TagTreeNode.vue'
import { getTags, tagTree, type TagCount } from '@/api/notes'
import { findTags } from '@/lib/tags'

const props = defineProps<{ spaceId: string; editor: Editor | null | undefined; propTags: string[] }>()
const { t } = useI18n()
const router = useRouter()
const all = ref<TagCount[]>([])
const bodyTags = ref<string[]>([])
const loading = ref(false)
let timer: number | undefined

async function load() {
  loading.value = true
  try { all.value = await getTags(props.spaceId) } catch { all.value = [] } finally { loading.value = false }
}
watch(() => props.spaceId, load, { immediate: true })

function collect() {
  const e = props.editor
  if (!e || e.isDestroyed) { bodyTags.value = []; return }
  const s = new Set<string>()
  e.state.doc.descendants((n) => {
    if (n.type.name === 'codeBlock') return false
    if (n.isTextblock) { for (const h of findTags(n.textBetween(0, n.content.size, '\n', '\n'))) s.add(h.tag); return false }
  })
  bodyTags.value = [...s]
}
function schedule() { clearTimeout(timer); timer = window.setTimeout(collect, 400) }
let off: (() => void) | null = null
watch(() => props.editor, (e) => { off?.(); off = null; if (e) { e.on('update', schedule); off = () => e.off('update', schedule) } collect() }, { immediate: true })
onBeforeUnmount(() => { off?.(); clearTimeout(timer) })

const mine = computed(() => [...new Set([...props.propTags, ...bodyTags.value])].sort())
const tree = computed(() => tagTree(all.value))
function open(tag: string) { router.push({ name: 'tag', params: { tag } }) }
</script>

<template>
  <div class="tt">
    <div class="sec">{{ t('panel.pageTags') }}</div>
    <div v-if="mine.length" class="chips">
      <a v-for="tg in mine" :key="tg" href="#" class="chip" @click.prevent="open(tg)">#{{ tg }}</a>
    </div>
    <p v-else class="empty">{{ t('panel.noPageTags') }}</p>
    <div class="sec row">{{ t('panel.allTags') }}<span class="ln-spacer" /><IconBtn icon="refresh" :size="14" :label="t('panel.refresh')" :disabled="loading" @click="load" /></div>
    <TagTreeNode v-for="n in tree" :key="n.full" :node="n" :depth="0" @open="open" />
    <p v-if="!loading && !tree.length" class="empty">{{ t('tags.none') }}</p>
  </div>
</template>

<style scoped>
.tt { padding: 4px 8px 16px; }
.sec { font-size: 12px; font-weight: 500; color: var(--text-3); padding: 12px 6px 6px; display: flex; align-items: center; }
.sec.row { padding-top: 16px; }
.chips { display: flex; flex-wrap: wrap; gap: 6px; padding: 0 6px; }
.chip { background: var(--accent-soft); color: var(--accent); border-radius: 11px; padding: 2px 9px; font-size: 12.5px; text-decoration: none; }
.chip:hover { filter: brightness(.95); }
.empty { color: var(--text-3); font-size: 13px; padding: 4px 6px; margin: 0; }
</style>
