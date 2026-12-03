<script setup lang="ts">
// 顶栏协作者头像：在线且打开同一页面的人，点击跳到对方光标。
import { computed, ref, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PagePresence, Peer } from '@/lib/presence'
import { useSession } from '@/stores/session'

const props = defineProps<{ presence: PagePresence | null }>()
const emit = defineEmits<{ reveal: [conn: string] }>()
const { t } = useI18n()
const session = useSession()
const tick = ref(0)
let off: (() => void) | null = null
watch(() => props.presence, (p) => { off?.(); off = p ? p.onChange(() => tick.value++) : null }, { immediate: true })
onBeforeUnmount(() => off?.())

/** 每个人只显示一个头像（同一人开了多个窗口时取最近活动的那个连接），不显示自己。 */
const people = computed(() => {
  void tick.value
  const by = new Map<string, Peer>()
  for (const p of props.presence?.peers.values() || []) {
    if (p.user && p.user === session.user?.id) continue
    const k = p.user || p.conn
    const old = by.get(k)
    if (!old || p.movedAt > old.movedAt) by.set(k, p)
  }
  return [...by.values()].sort((a, b) => a.name.localeCompare(b.name))
})
const shown = computed(() => people.value.slice(0, 4))
const extra = computed(() => people.value.length - shown.value.length)
</script>

<template>
  <div v-if="people.length" class="pa" :aria-label="t('presence.here', { n: people.length })">
    <button v-for="p in shown" :key="p.conn" class="av" :style="{ background: p.color }" :title="p.state?.block ? t('presence.jump', { name: p.name }) : p.name" @click="emit('reveal', p.conn)">
      {{ (p.name || '?').slice(0, 1).toUpperCase() }}
    </button>
    <span v-if="extra > 0" class="av more" :title="people.slice(4).map((p) => p.name).join('、')">+{{ extra }}</span>
  </div>
</template>

<style scoped>
.pa { display: flex; align-items: center; padding: 0 4px; }
.av { width: 24px; height: 24px; border-radius: 50%; border: 2px solid var(--bg); color: #fff; font-size: 11px; font-weight: 600; display: flex; align-items: center; justify-content: center;
  margin-left: -6px; padding: 0; cursor: pointer; transition: transform .12s; }
.av:first-child { margin-left: 0; }
.av:hover { transform: translateY(-1px); z-index: 1; }
.av.more { background: var(--bg-active); color: var(--text-2); cursor: default; }
</style>
