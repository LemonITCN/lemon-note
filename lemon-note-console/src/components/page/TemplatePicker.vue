<script setup lang="ts">
// 模板选择器：「插入模板」把模板内容插到光标处，「从模板新建页面」新建一页（{{title}} {{date}} {{time}} {{date:格式}} 会被替换）。
import { ref, computed, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { DialogRoot, DialogPortal, DialogOverlay, DialogContent, DialogTitle } from 'reka-ui'
import Icon from '@/components/icons/Icon.vue'
import Btn from '@/components/ui/Btn.vue'
import PageIcon from './PageIcon.vue'
import { useUI } from '@/stores/ui'
import { useWorkspace } from '@/stores/workspace'
import { useToast } from '@/stores/toast'
import type { PageMeta } from '@/api/types'
import { templatesOf, insertTemplate, createFromTemplate } from '@/lib/notesActions'
import { pageCtx } from '@/lib/pageCtx'
import { fuzzyScore } from '@/lib/fuzzy'
import { errorText } from '@/i18n'

const { t } = useI18n()
const ui = useUI()
const ws = useWorkspace()
const router = useRouter()
const toast = useToast()
const q = ref('')
const sel = ref(0)
const list = ref<PageMeta[]>([])
const loading = ref(false)
const input = ref<HTMLInputElement>()
const open = computed({ get: () => !!ui.templatePicker, set: (v: boolean) => { if (!v) ui.templatePicker = '' } })

watch(() => ui.templatePicker, async (m) => {
  if (!m) return
  q.value = ''
  sel.value = 0
  loading.value = true
  list.value = []
  try { list.value = await templatesOf(pageCtx.spaceId || ws.currentSpace?.space.id || '') } catch (e) { toast.error(errorText(e)) } finally { loading.value = false }
  await nextTick()
  input.value?.focus()
})

const rows = computed(() => {
  const s = q.value.trim()
  if (!s) return list.value
  return list.value.map((p) => ({ p, sc: fuzzyScore(p.title || '', s) })).filter((x) => x.sc > 0).sort((a, b) => b.sc - a.sc).map((x) => x.p)
})
watch(q, () => (sel.value = 0))

async function pick(p: PageMeta) {
  const mode = ui.templatePicker
  ui.templatePicker = ''
  try {
    if (mode === 'insert') {
      if (!pageCtx.editor || !pageCtx.editable) return
      await insertTemplate(pageCtx.editor, p.id, pageCtx.title, pageCtx.spaceId)
    } else await createFromTemplate(router, p.id)
  } catch (e) { toast.error(errorText(e)) }
}

function onKey(e: KeyboardEvent) {
  if (e.isComposing) return
  if (e.key === 'ArrowDown') { e.preventDefault(); sel.value = Math.min(sel.value + 1, rows.value.length - 1) }
  else if (e.key === 'ArrowUp') { e.preventDefault(); sel.value = Math.max(sel.value - 1, 0) }
  else if (e.key === 'Enter') { e.preventDefault(); const p = rows.value[sel.value]; if (p) pick(p) }
}

function settings() { ui.templatePicker = ''; ui.openSettings('notes') }
</script>

<template>
  <DialogRoot v-model:open="open">
    <DialogPortal>
      <DialogOverlay class="qs-overlay" />
      <DialogContent class="qs" :aria-describedby="undefined">
        <DialogTitle class="sr">{{ ui.templatePicker === 'create' ? t('cmd.templateCreate') : t('cmd.templateInsert') }}</DialogTitle>
        <div class="bar">
          <Icon name="template" :size="18" />
          <input ref="input" v-model="q" :placeholder="ui.templatePicker === 'create' ? t('templates.pickCreate') : t('templates.pickInsert')" @keydown="onKey" />
        </div>
        <div class="list">
          <div v-for="(p, i) in rows" :key="p.id" class="row" :class="{ sel: i === sel }" @mouseenter="sel = i" @click="pick(p)">
            <PageIcon :icon="p.icon" :kind="p.kind" :size="17" />
            <div class="txt"><div class="tt ln-ellipsis">{{ p.title || t('common.untitled') }}</div></div>
          </div>
          <div v-if="!loading && !list.length" class="tp-empty">
            <p>{{ t('templates.none') }}</p>
            <Btn size="sm" @click="settings">{{ t('templates.setFolder') }}</Btn>
          </div>
          <p v-else-if="!loading && !rows.length" class="empty">{{ t('editor.noResults') }}</p>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style>
.tp-empty { display: flex; flex-direction: column; align-items: center; gap: 10px; padding: 24px; color: var(--text-3); font-size: 13.5px; }
.tp-empty p { margin: 0; }
</style>
