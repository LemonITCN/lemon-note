<script setup lang="ts">
// 日记与模板设置（docs/desktop.md §13.6）：按空间保存（空间级 settings 的 daily / templates）。
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Section from './Section.vue'
import Row from './Row.vue'
import Switch from '@/components/ui/Switch.vue'
import TextField from '@/components/ui/TextField.vue'
import PagePicker from '@/components/ui/PagePicker.vue'
import { useWorkspace } from '@/stores/workspace'
import { useToast } from '@/stores/toast'
import { saveNoteSettings, DEFAULT_NOTE_SETTINGS, type NoteSettings } from '@/api/notes'
import { formatDate } from '@/lib/dateFormat'
import { roleAtLeast } from '@/api/types'
import { errorText } from '@/i18n'

const { t } = useI18n()
const ws = useWorkspace()
const toast = useToast()
const spaceId = ref(ws.currentSpace?.space.id || '')
const s = ref<NoteSettings>(structuredClone(DEFAULT_NOTE_SETTINGS))
const loaded = ref(false)
const canEdit = computed(() => roleAtLeast(ws.spaceRole(spaceId.value), 'editor'))
let timer: number | undefined
let last = ''

watch(spaceId, async (id) => {
  loaded.value = false
  if (!id) return
  await ws.loadTree(id)
  s.value = structuredClone(await ws.settingsOf(id, true))
  last = JSON.stringify(s.value)
  loaded.value = true
}, { immediate: true })

watch(s, () => {
  if (!loaded.value || !canEdit.value) return
  const js = JSON.stringify(s.value)
  if (js === last) return
  clearTimeout(timer)
  timer = window.setTimeout(async () => {
    try {
      await saveNoteSettings(spaceId.value, s.value)
      last = js
      ws.noteSettings.set(spaceId.value, structuredClone(s.value))
      toast.success(t('common.saved'))
    } catch (e) { toast.error(errorText(e)) }
  }, 600)
}, { deep: true })

const now = new Date()
const preview = (f: string) => { try { return formatDate(now, f || 'YYYY-MM-DD') } catch { return '' } }
</script>

<template>
  <Section :title="t('notes.space')">
    <Row :label="t('notes.space')">
      <select v-model="spaceId" class="sel">
        <option v-for="x in ws.spaces" :key="x.space.id" :value="x.space.id">{{ x.space.name }}</option>
      </select>
    </Row>
  </Section>
  <template v-if="loaded">
    <Section :title="t('notes.daily')" :tip="t('notes.dailyTip')">
      <Row :label="t('notes.dailyFolder')" :tip="t('notes.dailyFolderTip')"><PagePicker v-model="s.daily.folder" :space-id="spaceId" :placeholder="t('notes.spaceRoot')" /></Row>
      <Row :label="t('notes.dateFormat')" :tip="t('notes.formatTip')">
        <span class="pv">{{ preview(s.daily.format) }}</span>
        <TextField v-model="s.daily.format" size="sm" mono :disabled="!canEdit" placeholder="YYYY-MM-DD" />
      </Row>
      <Row :label="t('notes.dailyTemplate')"><PagePicker v-model="s.daily.template" :space-id="spaceId" /></Row>
      <Row :label="t('notes.openOnStart')"><Switch v-model="s.daily.open_on_start" :disabled="!canEdit" /></Row>
    </Section>
    <Section :title="t('notes.templates')" :tip="t('notes.templatesTip', { vars: '{{title}}、{{date}}、{{time}}、{{date:YYYY-MM-DD}}' })">
      <Row :label="t('notes.templateFolder')"><PagePicker v-model="s.templates.folder" :space-id="spaceId" /></Row>
      <Row :label="t('notes.tplDate', { v: '{{date}}' })" :tip="t('notes.formatTip')">
        <span class="pv">{{ preview(s.templates.date_format) }}</span>
        <TextField v-model="s.templates.date_format" size="sm" mono :disabled="!canEdit" placeholder="YYYY-MM-DD" />
      </Row>
      <Row :label="t('notes.tplTime', { v: '{{time}}' })">
        <span class="pv">{{ preview(s.templates.time_format || 'HH:mm') }}</span>
        <TextField v-model="s.templates.time_format" size="sm" mono :disabled="!canEdit" placeholder="HH:mm" />
      </Row>
    </Section>
  </template>
</template>

<style scoped>
.sel { height: 30px; min-width: 200px; border: 1px solid var(--border-strong); border-radius: var(--radius-m); background: var(--bg); color: var(--text); font: inherit; font-size: 13.5px; padding: 0 6px; }
.pv { font-size: 12.5px; color: var(--text-3); white-space: nowrap; }
:deep(.field) { width: 150px; }
</style>
