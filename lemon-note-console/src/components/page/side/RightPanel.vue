<script setup lang="ts">
// 页面右侧面板（docs/desktop.md §13.3）：大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息，标签切换；手机上是抽屉。
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Editor } from '@tiptap/core'
import type { Page } from '@/api/types'
import IconBtn from '@/components/ui/IconBtn.vue'
import CommentsPanel, { type CommentDraft } from '../CommentsPanel.vue'
import OutlineTab from './OutlineTab.vue'
import LinksTab from './LinksTab.vue'
import TagsTab from './TagsTab.vue'
import LocalGraphTab from './LocalGraphTab.vue'
import InfoTab from './InfoTab.vue'
import { useUI } from '@/stores/ui'
import { startResize } from '@/lib/resize'

const props = defineProps<{ page: Page; editor: Editor | null | undefined; scrollEl: HTMLElement | null | undefined; title: string; aliases: string[]; propTags: string[]; canEdit: boolean; isDb: boolean }>()
const draft = defineModel<CommentDraft | null>('draft', { default: null })
const emit = defineEmits<{ created: [d: CommentDraft, tid: string]; deleted: [tid: string]; focus: [tid: string]; bookmarkBlock: [id: string, text: string] }>()
const { t } = useI18n()
const ui = useUI()
const commentsRef = ref<InstanceType<typeof CommentsPanel>>()

export type PanelTab = 'outline' | 'backlinks' | 'outgoing' | 'tags' | 'graph' | 'comments' | 'info'
const TABS: { id: PanelTab; icon: string }[] = [
  { id: 'outline', icon: 'outline' }, { id: 'backlinks', icon: 'backlink' }, { id: 'outgoing', icon: 'outlink' }, { id: 'tags', icon: 'tags' },
  { id: 'graph', icon: 'graph' }, { id: 'comments', icon: 'comment' }, { id: 'info', icon: 'info' },
]
const tab = computed<PanelTab>(() => (TABS.some((x) => x.id === ui.layout.rightTab) ? ui.layout.rightTab : 'outline') as PanelTab)
const visible = computed(() => ui.rightVisible)

// 评论面板一直挂着（关着时负责正文批注高亮），开关映射到「右侧面板开着且停在评论页」
const commentsOpen = computed({
  get: () => visible.value && tab.value === 'comments',
  set: (v: boolean) => { if (v) ui.toggleRight('comments', true); else if (tab.value === 'comments') ui.toggleRight(undefined, false) },
})

const count = computed(() => commentsRef.value?.count ?? 0)
defineExpose({ count, focusThread: (id: string) => commentsRef.value?.focusThread(id) })
</script>

<template>
  <Transition name="rp-drawer">
    <div v-if="ui.isMobile && visible" class="rp-mask" @click="ui.toggleRight(undefined, false)" />
  </Transition>
  <aside v-show="visible" class="rp" :class="{ mobile: ui.isMobile }" :style="ui.isMobile ? undefined : { width: ui.layout.rightWidth + 'px' }">
    <div v-if="!ui.isMobile" class="rz" @pointerdown="startResize($event, () => ui.layout.rightWidth, (w) => (ui.layout.rightWidth = w), 260, 560, -1)" />
    <header class="rh">
      <div class="tabs" role="tablist">
        <span v-for="x in TABS" :key="x.id" class="tw">
          <IconBtn :icon="x.icon" :size="16" :label="t('panel.tabs.' + x.id)" :active="tab === x.id" role="tab" :aria-selected="tab === x.id" @click="ui.layout.rightTab = x.id" />
          <span v-if="x.id === 'comments' && count" class="badge">{{ count }}</span>
        </span>
      </div>
      <span class="ln-spacer" />
      <IconBtn icon="close" :size="16" :label="t('common.close')" @click="ui.toggleRight(undefined, false)" />
    </header>
    <div class="rt">{{ t('panel.tabs.' + tab) }}</div>
    <div class="rb">
      <template v-if="visible">
        <OutlineTab v-if="tab === 'outline'" :editor="editor" :scroll-el="scrollEl" @bookmark="(id, text) => emit('bookmarkBlock', id, text)" />
        <LinksTab v-else-if="tab === 'backlinks' || tab === 'outgoing'" :key="tab" :page-id="page.id" :mode="tab" :title="title" :aliases="aliases" :editor="editor" :can-edit="canEdit" />
        <TagsTab v-else-if="tab === 'tags'" :space-id="page.space_id" :editor="editor" :prop-tags="propTags" />
        <LocalGraphTab v-else-if="tab === 'graph'" :page-id="page.id" :space-id="page.space_id" />
        <InfoTab v-else-if="tab === 'info'" :page="page" :editor="isDb ? null : editor" />
      </template>
      <CommentsPanel ref="commentsRef" v-model:open="commentsOpen" v-model:draft="draft" embedded :page-id="page.id"
        @created="(d: CommentDraft, tid: string) => emit('created', d, tid)" @deleted="(tid: string) => emit('deleted', tid)" @focus="(tid: string) => emit('focus', tid)" />
    </div>
  </aside>
</template>

<style scoped>
.rp { position: relative; flex: none; border-left: 1px solid var(--border); background: var(--bg); display: flex; flex-direction: column; min-height: 0; }
.rz { position: absolute; left: -3px; top: 0; width: 6px; height: 100%; cursor: col-resize; z-index: 5; }
.rz:hover { background: linear-gradient(to right, transparent 2px, var(--accent) 2px, var(--accent) 4px, transparent 4px); }
.rh { display: flex; align-items: center; height: 44px; padding: 0 6px; border-bottom: 1px solid var(--border); flex: none; }
.tabs { display: flex; align-items: center; gap: 1px; min-width: 0; overflow-x: auto; scrollbar-width: none; }
.tabs :deep(.icon-btn) { width: 30px; height: 30px; }
.tw { position: relative; display: inline-flex; }
.badge { position: absolute; top: 0; right: -2px; min-width: 14px; height: 14px; padding: 0 3px; border-radius: 7px; background: var(--accent); color: #fff; font-size: 10px; line-height: 14px; text-align: center; pointer-events: none; }
.rt { font-size: 12px; font-weight: 600; color: var(--text-3); padding: 10px 16px 0; text-transform: none; flex: none; }
.rb { flex: 1; min-height: 0; overflow-y: auto; display: flex; flex-direction: column; }
.rb > :deep(*:not(.cp)) { flex: none; }
.rb > :deep(.lg) { flex: 1; }
.rp.mobile { position: fixed; top: 0; right: 0; bottom: 0; width: min(380px, 92vw); z-index: 520; box-shadow: var(--shadow-pop); border-left: 0; }
.rp-mask { position: fixed; inset: 0; background: var(--overlay); z-index: 510; }
.rp-drawer-enter-from, .rp-drawer-leave-to { opacity: 0; }
.rp-drawer-enter-active, .rp-drawer-leave-active { transition: opacity .18s; }
</style>
