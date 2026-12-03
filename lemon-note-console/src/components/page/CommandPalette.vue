<script setup lang="ts">
// 命令面板（Mod+K / Mod+Shift+P）：全部命令模糊搜索，最近用过的排前，右侧显示快捷键。
import { ref, computed, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { DialogRoot, DialogPortal, DialogOverlay, DialogContent, DialogTitle } from 'reka-ui'
import Icon from '@/components/icons/Icon.vue'
import { useUI } from '@/stores/ui'
import { available, recentCommands, runCommand, keyLabel, type Command } from '@/lib/commands'
import { fuzzyScore, fuzzyMatches } from '@/lib/fuzzy'

const { t } = useI18n()
const ui = useUI()
const router = useRouter()
const q = ref('')
const sel = ref(0)
const input = ref<HTMLInputElement>()
const listEl = ref<HTMLElement>()
const list = ref<Command[]>([])
const recent = ref<string[]>([])

watch(() => ui.paletteOpen, async (v) => {
  if (!v) return
  q.value = ''
  sel.value = 0
  list.value = available()
  recent.value = recentCommands()
  await nextTick()
  input.value?.focus()
})

const name = (c: Command) => t('cmd.' + c.id)
const group = (c: Command) => t('cmd.groups.' + c.group)

const rows = computed(() => {
  const s = q.value.trim()
  const rank = new Map(recent.value.map((id, i) => [id, recent.value.length - i]))
  const scored = list.value.map((c) => {
    const base = s ? Math.max(fuzzyScore(name(c), s), fuzzyScore(group(c) + ' ' + name(c), s) * 0.7, fuzzyScore(c.id, s) * 0.5) : 1
    return { c, score: base > 0 ? base + (rank.get(c.id) || 0) * (s ? 4 : 100) : 0 }
  }).filter((x) => x.score > 0)
  // 没输入时：最近用过的在前，其余按原顺序
  return s || rank.size ? scored.sort((a, b) => b.score - a.score).map((x) => x.c) : scored.map((x) => x.c)
})

watch(q, () => (sel.value = 0))
watch(sel, async () => { await nextTick(); listEl.value?.querySelector('.sel')?.scrollIntoView({ block: 'nearest' }) })

function run(c: Command) {
  ui.paletteOpen = false
  nextTick(() => runCommand(c, router))
}

function onKey(e: KeyboardEvent) {
  if (e.isComposing) return
  if (e.key === 'ArrowDown') { e.preventDefault(); sel.value = Math.min(sel.value + 1, rows.value.length - 1) }
  else if (e.key === 'ArrowUp') { e.preventDefault(); sel.value = Math.max(sel.value - 1, 0) }
  else if (e.key === 'Enter') { e.preventDefault(); const c = rows.value[sel.value]; if (c) run(c) }
}

function marked(text: string) {
  const idx = new Set(fuzzyMatches(text, q.value.trim()))
  return [...text].map((ch, i) => ({ ch, on: idx.has(i) }))
}
</script>

<template>
  <DialogRoot v-model:open="ui.paletteOpen">
    <DialogPortal>
      <DialogOverlay class="qs-overlay" />
      <DialogContent class="qs cp-pal" :aria-describedby="undefined">
        <DialogTitle class="sr">{{ t('palette.title') }}</DialogTitle>
        <div class="bar">
          <Icon name="command" :size="18" />
          <input ref="input" v-model="q" :placeholder="t('palette.placeholder')" @keydown="onKey" />
        </div>
        <div ref="listEl" class="list">
          <div v-for="(c, i) in rows" :key="c.id" class="row" :class="{ sel: i === sel }" @mouseenter="sel = i" @click="run(c)">
            <Icon :name="c.icon" :size="17" />
            <div class="txt"><span class="grp">{{ group(c) }}: </span><span class="tt"><span v-for="(x, k) in marked(name(c))" :key="k" :class="{ hit: x.on }">{{ x.ch }}</span></span></div>
            <span v-if="recent.includes(c.id) && !q" class="rc">{{ t('palette.recent') }}</span>
            <span v-if="c.keys" class="ln-kbd">{{ keyLabel(c.keys) }}</span>
          </div>
          <p v-if="!rows.length" class="empty">{{ t('palette.none') }}</p>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style>
.cp-pal .grp { color: var(--text-3); }
.cp-pal .rc { font-size: 11.5px; color: var(--text-3); }
</style>
