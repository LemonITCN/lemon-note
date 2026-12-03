<script setup lang="ts">
// 选一个页面（设置里选日记文件夹、模板文件夹等）：按标题搜索，可清空。
import { ref, computed, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { PopoverRoot, PopoverTrigger, PopoverPortal, PopoverContent } from 'reka-ui'
import Icon from '@/components/icons/Icon.vue'
import PageIcon from '@/components/page/PageIcon.vue'
import { useWorkspace } from '@/stores/workspace'
import { fuzzyScore } from '@/lib/fuzzy'

const model = defineModel<string>({ default: '' })
const props = defineProps<{ spaceId: string; placeholder?: string }>()
const { t } = useI18n()
const ws = useWorkspace()
const open = ref(false)
const q = ref('')
const input = ref<HTMLInputElement>()
const cur = computed(() => (model.value ? ws.pages.get(model.value) : undefined))
const list = computed(() => {
  const all = [...ws.pages.values()].filter((p) => p.space_id === props.spaceId && !p.trashed_at && !p.database_id && p.kind === 'page')
  const s = q.value.trim()
  if (!s) return all.sort((a, b) => b.updated_at - a.updated_at).slice(0, 40)
  return all.map((p) => ({ p, sc: fuzzyScore(p.title || '', s) })).filter((x) => x.sc > 0).sort((a, b) => b.sc - a.sc).slice(0, 40).map((x) => x.p)
})
function path(id: string) {
  const names: string[] = []
  let p = ws.pages.get(id)
  let guard = 0
  while (p?.parent_id && guard++ < 6) { p = ws.pages.get(p.parent_id); if (p) names.unshift(p.title || t('common.untitled')) }
  return names.join(' / ')
}
async function onOpen(v: boolean) { if (v) { q.value = ''; await nextTick(); input.value?.focus() } }
function pick(id: string) { model.value = id; open.value = false }
</script>

<template>
  <PopoverRoot v-model:open="open" @update:open="onOpen">
    <PopoverTrigger as-child>
      <button type="button" class="pp-btn">
        <template v-if="cur"><PageIcon :icon="cur.icon" :kind="cur.kind" :size="15" /><span class="ln-ellipsis">{{ cur.title || t('common.untitled') }}</span></template>
        <span v-else class="ph ln-ellipsis">{{ placeholder || t('common.none') }}</span>
        <Icon name="chevron-down" :size="13" />
      </button>
    </PopoverTrigger>
    <PopoverPortal>
      <PopoverContent class="pp-pop" align="end" :side-offset="4" :collision-padding="8">
        <input ref="input" v-model="q" class="pp-q" :placeholder="t('io.searchPages')" />
        <div class="pp-list">
          <button v-if="model" class="pp-it clear" @click="pick('')"><Icon name="close" :size="14" />{{ placeholder || t('common.none') }}</button>
          <button v-for="p in list" :key="p.id" class="pp-it" :class="{ on: p.id === model }" @click="pick(p.id)">
            <PageIcon :icon="p.icon" :kind="p.kind" :size="15" /><span class="ln-ellipsis">{{ p.title || t('common.untitled') }}</span><span v-if="path(p.id)" class="pp-path ln-ellipsis">{{ path(p.id) }}</span>
          </button>
          <p v-if="!list.length" class="pp-empty">{{ t('io.noPages') }}</p>
        </div>
      </PopoverContent>
    </PopoverPortal>
  </PopoverRoot>
</template>

<style>
.pp-btn { display: inline-flex; align-items: center; gap: 6px; width: 240px; height: 30px; border: 1px solid var(--border-strong); border-radius: var(--radius-m); background: var(--bg); color: var(--text); padding: 0 8px; font-size: 13.5px; text-align: left; }
.pp-btn > span { flex: 1; min-width: 0; }
.pp-btn .ph { color: var(--text-3); }
.pp-pop { width: 300px; background: var(--bg-elev); border-radius: var(--radius-m); box-shadow: var(--shadow-pop); padding: 6px; z-index: 1200; }
.pp-q { width: 100%; height: 30px; border: 1px solid var(--border-strong); border-radius: var(--radius-m); background: var(--bg); color: var(--text); padding: 0 8px; font: inherit; font-size: 13.5px; outline: none; margin-bottom: 4px; }
.pp-list { max-height: 280px; overflow-y: auto; }
.pp-it { display: flex; align-items: center; gap: 8px; width: 100%; height: 30px; border: 0; background: none; border-radius: 4px; padding: 0 6px; color: var(--text); font-size: 13.5px; text-align: left; }
.pp-it:hover, .pp-it.on { background: var(--bg-hover); }
.pp-it.clear { color: var(--text-3); }
.pp-it > .ln-ellipsis:first-of-type { flex: 1; min-width: 0; }
.pp-path { max-width: 45%; font-size: 12px; color: var(--text-3); }
.pp-empty { color: var(--text-3); font-size: 13px; text-align: center; padding: 12px; margin: 0; }
@media (max-width: 760px) { .pp-btn { width: 100%; } }
</style>
