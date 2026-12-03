<script setup lang="ts">
// 页面属性（docs/desktop.md §13.1）：标题下方，增删改、改类型；tags 与 aliases 是保留键。
import { ref, watch, nextTick, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { DropdownMenuRoot, DropdownMenuTrigger, DropdownMenuPortal, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubTrigger, DropdownMenuSubContent } from 'reka-ui'
import Icon from '@/components/icons/Icon.vue'
import { PROP_TYPES, savePageProps, type PageProps, type PropType } from '@/api/notes'
import { useToast } from '@/stores/toast'
import { errorText } from '@/i18n'

const props = defineProps<{ pageId: string; editable: boolean }>()
const model = defineModel<PageProps>({ required: true })
const { t } = useI18n()
const router = useRouter()
const toast = useToast()

interface Row { key: string; name: string; type: PropType; value: any }
const rows = ref<Row[]>([])
const adding = ref(false)
const drafts = ref<Record<string, string>>({})
const root = ref<HTMLElement>()
let saveTimer: number | undefined
let lastSaved = ''

function fromModel() {
  const r: Row[] = []
  for (const [k, v] of Object.entries(model.value || {})) r.push({ key: k, name: k, type: v.type, value: v.value })
  rows.value = r
  lastSaved = JSON.stringify(model.value || {})
}
watch(model, (v) => { if (JSON.stringify(v || {}) !== lastSaved) fromModel() }, { immediate: true, deep: true })

const ICONS: Record<PropType, string> = { text: 'text', list: 'list-bullet', number: 'number', checkbox: 'checkbox', date: 'calendar', datetime: 'clock', tags: 'tags', aliases: 'link' }
const isList = (ty: PropType) => ty === 'list' || ty === 'tags' || ty === 'aliases'

function toObject(): PageProps {
  const out: PageProps = {}
  for (const r of rows.value) {
    const k = r.name.trim()
    if (!k || out[k]) continue
    out[k] = { type: r.type, value: r.value }
  }
  return out
}

function scheduleSave(delay = 500) {
  clearTimeout(saveTimer)
  saveTimer = window.setTimeout(save, delay)
}

async function save() {
  saveTimer = undefined
  const obj = toObject()
  const js = JSON.stringify(obj)
  if (js === lastSaved) return
  lastSaved = js
  try {
    const saved = await savePageProps(props.pageId, obj)
    lastSaved = JSON.stringify(saved)
    model.value = saved
  } catch (e) { toast.error(errorText(e)); lastSaved = '' }
}

function convert(v: any, from: PropType, to: PropType): any {
  if (isList(to)) {
    if (Array.isArray(v)) return v.map(String)
    if (v === null || v === undefined || v === '') return []
    return String(v).split(/[,，]/).map((s) => s.trim()).filter(Boolean)
  }
  const s = Array.isArray(v) ? v.join(', ') : v
  if (to === 'number') { const n = parseFloat(s); return Number.isFinite(n) ? n : null }
  if (to === 'checkbox') return s === true || s === 'true' || s === 1 || s === '1'
  if (to === 'date') return typeof s === 'string' && /^\d{4}-\d{2}-\d{2}/.test(s) ? s.slice(0, 10) : ''
  if (to === 'datetime') return typeof s === 'string' && /^\d{4}-\d{2}-\d{2}/.test(s) ? (s.length > 10 ? s.slice(0, 16) : s + 'T00:00') : ''
  if (from === 'checkbox') return s ? 'true' : 'false'
  return s === null || s === undefined ? '' : String(s)
}

function setType(r: Row, ty: PropType) {
  r.value = convert(r.value, r.type, ty)
  r.type = ty
  scheduleSave(0)
}

function remove(r: Row) {
  rows.value = rows.value.filter((x) => x !== r)
  scheduleSave(0)
}

async function add(type: PropType = 'text', name = '') {
  let base = name || t('props.newName')
  let n = base
  let i = 2
  while (rows.value.some((r) => r.name === n)) n = `${base} ${i++}`
  rows.value.push({ key: '__new' + Date.now(), name: n, type, value: isList(type) ? [] : type === 'checkbox' ? false : '' })
  adding.value = false
  await nextTick()
  const inputs = root.value?.querySelectorAll<HTMLInputElement>('.pk input')
  const last = inputs?.[inputs.length - 1]
  last?.focus()
  last?.select()
  scheduleSave()
}

function addChip(r: Row) {
  const v = (drafts.value[r.key] || '').trim().replace(/^#/, '')
  if (!v) return
  if (!Array.isArray(r.value)) r.value = []
  if (!r.value.includes(v)) r.value.push(v)
  drafts.value[r.key] = ''
  scheduleSave(0)
}
function chipKey(e: KeyboardEvent, r: Row) {
  if ((e.key === 'Enter' || e.key === ',' || e.key === '，') && !e.isComposing) { e.preventDefault(); addChip(r) }
  if (e.key === 'Backspace' && !drafts.value[r.key] && Array.isArray(r.value) && r.value.length) { r.value.pop(); scheduleSave(0) }
}
function removeChip(r: Row, i: number) { r.value.splice(i, 1); scheduleSave(0) }

function openTag(tag: string) { router.push({ name: 'tag', params: { tag } }) }

const reserved = computed(() => new Set(rows.value.map((r) => r.name)))
defineExpose({ add, flush: () => { if (saveTimer) { clearTimeout(saveTimer); return save() } } })
</script>

<template>
  <div v-if="rows.length || adding" ref="root" class="pp">
    <div v-for="r in rows" :key="r.key" class="pr">
      <DropdownMenuRoot :modal="false">
        <DropdownMenuTrigger as-child :disabled="!editable">
          <button class="pt" :title="t('props.types.' + r.type)"><Icon :name="ICONS[r.type] || 'text'" :size="15" /></button>
        </DropdownMenuTrigger>
        <DropdownMenuPortal>
          <DropdownMenuContent class="ln-menu" align="start" :side-offset="4" style="min-width: 200px">
            <DropdownMenuSub>
              <DropdownMenuSubTrigger class="ln-menu-item"><Icon name="sort" :size="16" /><span class="ln-menu-label">{{ t('props.type') }}</span><Icon name="chevron-right" :size="14" /></DropdownMenuSubTrigger>
              <DropdownMenuPortal>
                <DropdownMenuSubContent class="ln-menu" :side-offset="4" style="min-width: 170px">
                  <DropdownMenuItem v-for="ty in PROP_TYPES" :key="ty" class="ln-menu-item" @select="setType(r, ty)">
                    <Icon :name="ICONS[ty]" :size="16" /><span class="ln-menu-label">{{ t('props.types.' + ty) }}</span><Icon v-if="r.type === ty" name="check" :size="15" class="ln-menu-check" />
                  </DropdownMenuItem>
                </DropdownMenuSubContent>
              </DropdownMenuPortal>
            </DropdownMenuSub>
            <DropdownMenuSeparator class="ln-menu-sep" />
            <DropdownMenuItem class="ln-menu-item danger" @select="remove(r)"><Icon name="trash" :size="16" /><span class="ln-menu-label">{{ t('props.remove') }}</span></DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenuRoot>
      <div class="pk"><input v-model="r.name" :readonly="!editable" spellcheck="false" @input="scheduleSave()" @blur="scheduleSave(0)" /></div>
      <div class="pv">
        <template v-if="isList(r.type)">
          <div class="chips">
            <span v-for="(c, i) in (Array.isArray(r.value) ? r.value : [])" :key="i" class="chip" :class="{ tag: r.type === 'tags' }">
              <a v-if="r.type === 'tags'" href="#" @click.prevent="openTag(c)">#{{ c }}</a><span v-else>{{ c }}</span>
              <button v-if="editable" class="x" :aria-label="t('common.remove')" @click="removeChip(r, i)"><Icon name="close" :size="11" /></button>
            </span>
            <input v-if="editable" v-model="drafts[r.key]" class="chip-in" :placeholder="(Array.isArray(r.value) && r.value.length) ? '' : t('props.empty')" @keydown="chipKey($event, r)" @blur="addChip(r)" />
          </div>
        </template>
        <input v-else-if="r.type === 'checkbox'" v-model="r.value" type="checkbox" class="cb" :disabled="!editable" @change="scheduleSave(0)" />
        <input v-else-if="r.type === 'number'" v-model.number="r.value" type="number" class="vi" :readonly="!editable" :placeholder="t('props.empty')" @input="scheduleSave()" />
        <input v-else-if="r.type === 'date'" v-model="r.value" type="date" class="vi" :readonly="!editable" @change="scheduleSave(0)" />
        <input v-else-if="r.type === 'datetime'" v-model="r.value" type="datetime-local" class="vi" :readonly="!editable" @change="scheduleSave(0)" />
        <input v-else v-model="r.value" class="vi" :readonly="!editable" :placeholder="t('props.empty')" @input="scheduleSave()" />
      </div>
    </div>
    <div v-if="editable" class="add-row">
      <DropdownMenuRoot v-model:open="adding" :modal="false">
        <DropdownMenuTrigger as-child><button class="add"><Icon name="plus" :size="14" />{{ t('props.add') }}</button></DropdownMenuTrigger>
        <DropdownMenuPortal>
          <DropdownMenuContent class="ln-menu" align="start" :side-offset="4" style="min-width: 190px">
            <DropdownMenuItem v-if="!reserved.has('tags')" class="ln-menu-item" @select="add('tags', 'tags')"><Icon name="tags" :size="16" /><span class="ln-menu-label">tags</span></DropdownMenuItem>
            <DropdownMenuItem v-if="!reserved.has('aliases')" class="ln-menu-item" @select="add('aliases', 'aliases')"><Icon name="link" :size="16" /><span class="ln-menu-label">aliases</span></DropdownMenuItem>
            <DropdownMenuSeparator v-if="!reserved.has('tags') || !reserved.has('aliases')" class="ln-menu-sep" />
            <DropdownMenuItem v-for="ty in PROP_TYPES.filter((x) => x !== 'tags' && x !== 'aliases')" :key="ty" class="ln-menu-item" @select="add(ty)">
              <Icon :name="ICONS[ty]" :size="16" /><span class="ln-menu-label">{{ t('props.types.' + ty) }}</span>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenuRoot>
    </div>
  </div>
</template>

<style scoped>
.pp { margin: -4px 0 14px; display: flex; flex-direction: column; gap: 1px; font-size: 14px; }
.pr { display: flex; align-items: flex-start; gap: 4px; min-height: 32px; border-radius: 5px; }
.pr:hover { background: var(--bg-hover); }
.pt { width: 26px; height: 32px; border: 0; background: none; color: var(--text-3); display: flex; align-items: center; justify-content: center; padding: 0; border-radius: 4px; flex: none; }
.pt:hover:not(:disabled) { color: var(--text); }
.pk { width: 150px; flex: none; }
.pk input { width: 100%; height: 32px; border: 0; background: none; color: var(--text-2); font: inherit; font-size: 13.5px; padding: 0 4px; outline: none; border-radius: 4px; }
.pk input:focus { background: var(--bg); box-shadow: 0 0 0 1px var(--border-strong); }
.pv { flex: 1; min-width: 0; display: flex; align-items: center; min-height: 32px; }
.vi { width: 100%; height: 30px; border: 0; background: none; color: var(--text); font: inherit; font-size: 14px; padding: 0 6px; outline: none; border-radius: 4px; }
.vi:focus { background: var(--bg); box-shadow: 0 0 0 1px var(--border-strong); }
.vi::placeholder, .chip-in::placeholder { color: var(--text-3); }
.cb { width: 16px; height: 16px; margin: 0 6px; accent-color: var(--accent); }
.chips { display: flex; flex-wrap: wrap; align-items: center; gap: 4px; padding: 4px 4px; width: 100%; }
.chip { display: inline-flex; align-items: center; gap: 2px; height: 22px; padding: 0 4px 0 7px; border-radius: 11px; background: var(--bg-active); font-size: 13px; color: var(--text); }
.chip.tag { background: var(--accent-soft); }
.chip.tag a { color: var(--accent); text-decoration: none; }
.x { border: 0; background: none; color: var(--text-3); padding: 1px; display: flex; border-radius: 50%; }
.x:hover { color: var(--text); background: var(--bg-hover); }
.chip-in { flex: 1; min-width: 80px; height: 22px; border: 0; background: none; color: var(--text); font: inherit; font-size: 13.5px; outline: none; }
.add-row { padding-left: 2px; }
.add { display: inline-flex; align-items: center; gap: 5px; height: 28px; border: 0; background: none; color: var(--text-3); font-size: 13px; padding: 0 6px; border-radius: 5px; }
.add:hover { background: var(--bg-hover); color: var(--text-2); }
@media (max-width: 760px) { .pk { width: 104px; } }
</style>
