<script setup lang="ts">
// 标签树的一行（a/b 嵌套），右侧是计数。
import { ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import type { TagNode } from '@/api/notes'

const props = defineProps<{ node: TagNode; depth: number; active?: string }>()
const emit = defineEmits<{ open: [tag: string] }>()
const open = ref(props.depth < 1 || !!props.active?.startsWith(props.node.full + '/'))
</script>

<template>
  <div>
    <div class="tn" :class="{ on: active === node.full }" :style="{ paddingLeft: 4 + depth * 14 + 'px' }" @click="emit('open', node.full)">
      <button class="tw" :class="{ empty: !node.children.length }" @click.stop="open = !open"><Icon :name="open ? 'chevron-down' : 'chevron-right'" :size="12" /></button>
      <Icon name="hash" :size="14" class="ic" />
      <span class="ln-ellipsis nm">{{ node.name }}</span>
      <span class="ct">{{ node.count }}</span>
    </div>
    <template v-if="open">
      <TagTreeNode v-for="c in node.children" :key="c.full" :node="c" :depth="depth + 1" :active="active" @open="(t: string) => emit('open', t)" />
    </template>
  </div>
</template>

<style scoped>
.tn { display: flex; align-items: center; gap: 4px; height: 28px; padding-right: 8px; border-radius: 5px; cursor: pointer; color: var(--text-2); font-size: 13.5px; }
.tn:hover { background: var(--bg-hover); color: var(--text); }
.tn.on { background: var(--bg-active); color: var(--text); font-weight: 500; }
.tw { width: 18px; height: 18px; border: 0; background: none; color: var(--text-3); padding: 0; display: flex; align-items: center; justify-content: center; border-radius: 3px; flex: none; }
.tw.empty { visibility: hidden; }
.ic { color: var(--text-3); }
.nm { flex: 1; min-width: 0; }
.ct { font-size: 12px; color: var(--text-3); }
</style>
