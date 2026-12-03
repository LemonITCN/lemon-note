<script setup lang="ts">
// 页面信息：字数、字符数、创建与修改时间和人。
import { ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Editor } from '@tiptap/core'
import type { Page } from '@/api/types'
import { countWords, countChars } from '@/lib/wordcount'
import { formatDate } from '@/lib/time'
import { userName, useUsers } from '@/lib/users'

const props = defineProps<{ page: Page; editor: Editor | null | undefined }>()
const { t } = useI18n()
useUsers()
const words = ref(0)
const chars = ref(0)
const charsNoSpace = ref(0)
const blocks = ref(0)
const sel = ref(0)
let timer: number | undefined

function text(e: Editor, from: number, to: number) { return e.state.doc.textBetween(from, to, '\n', ' ') }
function collect() {
  const e = props.editor
  if (!e || e.isDestroyed) return
  const s = text(e, 0, e.state.doc.content.size)
  words.value = countWords(s)
  chars.value = countChars(s)
  charsNoSpace.value = countChars(s, false)
  blocks.value = e.state.doc.childCount
  onSel()
}
function onSel() {
  const e = props.editor
  if (!e || e.isDestroyed) return
  const { from, to, empty } = e.state.selection
  sel.value = empty ? 0 : countWords(text(e, from, to))
}
function schedule() { clearTimeout(timer); timer = window.setTimeout(collect, 300) }
let off: (() => void) | null = null
watch(() => props.editor, (e) => {
  off?.(); off = null
  if (e) { e.on('update', schedule); e.on('selectionUpdate', onSel); off = () => { e.off('update', schedule); e.off('selectionUpdate', onSel) } }
  collect()
}, { immediate: true })
onBeforeUnmount(() => { off?.(); clearTimeout(timer) })
</script>

<template>
  <div class="it">
    <template v-if="editor">
      <div class="row"><span class="k">{{ t('panel.words') }}</span><span class="v">{{ words.toLocaleString() }}</span></div>
      <div class="row"><span class="k">{{ t('panel.chars') }}</span><span class="v">{{ chars.toLocaleString() }}</span></div>
      <div class="row"><span class="k">{{ t('panel.charsNoSpace') }}</span><span class="v">{{ charsNoSpace.toLocaleString() }}</span></div>
      <div class="row"><span class="k">{{ t('panel.blocks') }}</span><span class="v">{{ blocks.toLocaleString() }}</span></div>
      <div v-if="sel" class="row"><span class="k">{{ t('panel.selWords') }}</span><span class="v">{{ sel.toLocaleString() }}</span></div>
      <div class="sep" />
    </template>
    <div class="row"><span class="k">{{ t('panel.created') }}</span><span class="v">{{ formatDate(page.created_at, true) }}</span></div>
    <div class="row"><span class="k">{{ t('panel.createdBy') }}</span><span class="v">{{ userName(page.created_by) }}</span></div>
    <div class="row"><span class="k">{{ t('panel.updated') }}</span><span class="v">{{ formatDate(page.updated_at, true) }}</span></div>
    <div class="row"><span class="k">{{ t('panel.updatedBy') }}</span><span class="v">{{ userName(page.updated_by) }}</span></div>
  </div>
</template>

<style scoped>
.it { padding: 12px 14px; }
.row { display: flex; align-items: center; justify-content: space-between; height: 30px; font-size: 13.5px; }
.k { color: var(--text-2); }
.v { color: var(--text); font-variant-numeric: tabular-nums; }
.sep { height: 1px; background: var(--border); margin: 8px 0; }
</style>
