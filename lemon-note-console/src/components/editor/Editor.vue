<script setup lang="ts">
import { onBeforeUnmount, ref, watch, shallowRef, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Editor, EditorContent } from '@tiptap/vue-3'
import { DragHandle } from '@tiptap/extension-drag-handle-vue-3'
import type { BlockDoc } from '@/api/types'
import { buildExtensions } from './extensions'
import { BlockSync, REMOTE_META, type SaveState, type RemoteOp } from './blockSync'
import { slashState } from './extensions/slash'
import { mentionState } from './extensions/mention'
import { pageLinkState } from './extensions/pageLink'
import { useRouter } from 'vue-router'
import FloatingList from './FloatingList.vue'
import FormatBar from './FormatBar.vue'
import BlockMenu from './BlockMenu.vue'
import Icon from '@/components/icons/Icon.vue'
import { useToast } from '@/stores/toast'
import { errorText } from '@/i18n'
import { realtime } from '@/lib/realtime'
import type { PagePresence } from '@/lib/presence'
import { relPosToOffset } from '@/lib/pmTokens'
import { PEERS_META, LABEL_MS } from './extensions/collabCursors'
import '@/styles/editor.css'

const props = defineProps<{ pageId: string; spaceId: string; blocks: BlockDoc[]; editable: boolean; pageTitle: string; presence?: PagePresence | null }>()
const emit = defineEmits<{ state: [s: SaveState]; createSubpage: []; createDatabase: []; ready: [e: Editor]; comment: [d: { from: number; to: number; quote: string; blockId: string }]; openThread: [id: string]; bookmarkBlock: [id: string, text: string] }>()
const { t } = useI18n()
const toast = useToast()
const router = useRouter()
const editor = shallowRef<Editor>()
let sync: BlockSync | null = null
const handlePos = ref<number | null>(null)
const blockMenuOpen = ref(false)
let conflictShown = 0 // 结构性冲突轻提示的节流

function create() {
  const e = new Editor({
    extensions: buildExtensions(),
    content: { type: 'doc', content: props.blocks.length ? props.blocks.map((b) => b.data) : [{ type: 'paragraph' }] },
    editable: props.editable,
    editorProps: { attributes: { class: 'ln-editor', spellcheck: 'false' } },
    enableContentCheck: true,
    onContentError: ({ error }) => { console.error('内容不符合结构', error) },
  })
  ;(e.storage as any).lnPage = { pageId: props.pageId, spaceId: props.spaceId }
  sync = new BlockSync(props.pageId, e, props.blocks, {
    onState: (s) => emit('state', s),
    onStructuralConflict: () => { if (Date.now() - conflictShown > 10000) { conflictShown = Date.now(); toast.info(t('page.structConflict')) } },
    onError: (err: any) => { if (err?.code !== 'network') toast.error(errorText(err)) },
  })
  e.on('update', ({ transaction }) => { if (!transaction.getMeta(REMOTE_META)) sync?.schedule() })
  e.on('lnCreateSubpage' as any, () => emit('createSubpage'))
  e.on('lnCreateDatabase' as any, () => emit('createDatabase'))
  e.on('lnComment' as any, (d: any) => emit('comment', d))
  e.on('lnBookmarkBlock' as any, (d: any) => emit('bookmarkBlock', d.id, d.text))
  e.on('selectionUpdate', () => sendSelection())
  e.on('focus', () => sendSelection())
  editor.value = e
  emit('ready', e)
}

/** 把本地选区换算成「块 id + 块内偏移」发给协作者。 */
function sendSelection() {
  const e = editor.value
  const pr = props.presence
  if (!e || !pr || e.isDestroyed) return
  const { doc, selection } = e.state
  const locate = (pos: number) => {
    const $p = doc.resolve(Math.min(pos, doc.content.size))
    let idx = $p.index(0)
    if ($p.depth === 0 && idx >= doc.childCount) idx = doc.childCount - 1
    if (idx < 0 || !doc.childCount) return null
    let start = 0
    for (let i = 0; i < idx; i++) start += doc.child(i).nodeSize
    const node = doc.child(idx)
    return { id: node.attrs.id as string, off: relPosToOffset(node, pos - start) }
  }
  const h = locate(selection.head)
  const a = locate(selection.anchor)
  if (!h?.id) return
  pr.update({ block: h.id, head: h.off, anchor: a && a.id === h.id ? a.off : (a?.off ?? h.off), anchor_block: a && a.id !== h.id ? a.id : undefined })
}

// 协作者变化：重画光标；名字标签过一会儿收起
let labelTimer: number | undefined
function redrawPeers() {
  const e = editor.value
  const pr = props.presence
  if (!e || e.isDestroyed) return
  ;(e.storage as any).lnCollabCursors.peers = pr ? [...pr.peers.values()].filter((p) => p.state?.block) : []
  e.view.dispatch(e.state.tr.setMeta(PEERS_META, true).setMeta('addToHistory', false))
  clearTimeout(labelTimer)
  labelTimer = window.setTimeout(redrawPeers, LABEL_MS + 50)
}
let offPeers: (() => void) | null = null
watch(() => props.presence, (pr) => {
  offPeers?.()
  offPeers = pr ? pr.onChange(() => redrawPeers()) : null
  if (pr) { redrawPeers(); sendSelection() }
}, { immediate: true })

create()
if (props.presence) redrawPeers()

const offBlocks = realtime.on('blocks', (d: { page_id: string; ops: RemoteOp[] }) => {
  if (d.page_id === props.pageId) sync?.applyRemote(d.ops)
})

watch(() => props.editable, (v) => editor.value?.setEditable(v))

function onBeforeUnload(e: BeforeUnloadEvent) {
  if (sync?.dirty) {
    sync.flush(true)
    e.preventDefault()
  }
}
onMounted(() => window.addEventListener('beforeunload', onBeforeUnload))

onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', onBeforeUnload)
  offBlocks()
  offPeers?.()
  clearTimeout(labelTimer)
  if (sync?.dirty) sync.flush()
  sync?.destroy()
  editor.value?.destroy()
})

function onNodeChange({ pos }: { pos: number }) { if (!blockMenuOpen.value) handlePos.value = pos ?? null }

function addBelow() {
  const e = editor.value
  if (!e || handlePos.value === null) return
  const node = e.state.doc.nodeAt(handlePos.value)
  if (!node) return
  const at = handlePos.value + node.nodeSize
  e.chain().insertContentAt(at, { type: 'paragraph', content: [{ type: 'text', text: '/' }] }).setTextSelection(at + 2).focus().run()
}

/** 给新建的批注线程打上标记；原文已经变了就不打（线程仍按原文保留）。 */
function applyComment(d: { from: number; to: number; quote: string }, threadId: string): boolean {
  const e = editor.value
  if (!e || !props.editable || d.to > e.state.doc.content.size) return false
  if (e.state.doc.textBetween(d.from, d.to, ' ') !== d.quote) return false
  e.chain().setTextSelection({ from: d.from, to: d.to }).setMark('comment', { threadId }).setTextSelection(d.to).run()
  return true
}

/** 线程删除后去掉正文里对应的标记。 */
function removeComment(threadId: string) {
  const e = editor.value
  if (!e || !props.editable) return
  const type = e.schema.marks.comment
  if (!type) return
  const tr = e.state.tr
  e.state.doc.descendants((node, pos) => {
    if (!node.isText) return
    const m = node.marks.find((x) => x.type === type && x.attrs.threadId === threadId)
    if (m) tr.removeMark(pos, pos + node.nodeSize, m)
  })
  if (tr.docChanged) e.view.dispatch(tr)
}

/** 滚到线程的批注位置。 */
function revealComment(threadId: string) {
  const el = editor.value?.view.dom.querySelector(`.ln-comment[data-thread="${CSS.escape(threadId)}"]`)
  el?.scrollIntoView({ block: 'center', behavior: 'smooth' })
}

/** 点标签胶囊打开标签页；光标已经在这个标签里时照常编辑。 */
function onMouseDown(ev: MouseEvent) {
  const el = (ev.target as HTMLElement | null)?.closest?.('.ln-tag') as HTMLElement | null
  const tag = el?.getAttribute('data-tag')
  const e = editor.value
  if (!tag || !e || ev.button !== 0 || ev.shiftKey) return
  if (e.isFocused && e.state.selection.empty) {
    const dom = e.view.domAtPos(e.state.selection.from)
    const at = (dom.node.nodeType === 3 ? dom.node.parentElement : dom.node as HTMLElement)?.closest?.('.ln-tag')
    if (at && at.getAttribute('data-tag') === tag && e.isEditable) return
  }
  // 捕获阶段处理：赶在 ProseMirror 把光标放进标签之前
  ev.preventDefault()
  ev.stopPropagation()
  router.push({ name: 'tag', params: { tag } })
}

/** 滚到并闪一下某个块（地址里的 #块 id、书签里的标题）。 */
function revealBlock(id: string) {
  const e = editor.value
  if (!e) return false
  let pos = -1
  e.state.doc.descendants((n, p) => { if (pos < 0 && n.attrs?.id === id) { pos = p; return false } })
  if (pos < 0) return false
  const dom = e.view.nodeDOM(pos) as HTMLElement | null
  if (!dom) return false
  dom.scrollIntoView({ block: 'center' })
  dom.classList.add('ln-flash')
  window.setTimeout(() => dom.classList.remove('ln-flash'), 1800)
  return true
}

function onClick(ev: MouseEvent) {
  const el = (ev.target as HTMLElement | null)?.closest?.('.ln-comment') as HTMLElement | null
  const id = el?.getAttribute('data-thread')
  if (id) emit('openThread', id)
}

/** 滚到某个协作者的光标处。 */
function revealPeer(conn: string) {
  const el = editor.value?.view.dom.querySelector(`.ln-rcursor[data-conn="${CSS.escape(conn)}"]`) as HTMLElement | null
  if (!el) return false
  el.scrollIntoView({ block: 'center', behavior: 'smooth' })
  el.classList.add('flash')
  window.setTimeout(() => el.classList.remove('flash'), 1600)
  return true
}

defineExpose({ flush: () => sync?.flush(), editor, applyComment, removeComment, revealComment, revealPeer, revealBlock })
</script>

<template>
  <div v-if="editor" class="ln-editor-wrap">
    <DragHandle v-if="editable" :editor="editor" :on-node-change="onNodeChange" class="ln-drag">
      <div class="ln-drag-inner">
        <button class="ln-drag-btn" :title="t('editor.basic')" @click="addBelow"><Icon name="plus" :size="16" /></button>
        <BlockMenu v-model:open="blockMenuOpen" :editor="editor" :pos="handlePos" :page-id="pageId" :page-title="pageTitle">
          <button class="ln-drag-btn grip"><Icon name="grip" :size="16" /></button>
        </BlockMenu>
      </div>
    </DragHandle>
    <EditorContent :editor="editor" @click="onClick" @mousedown.capture="onMouseDown" />
    <FormatBar v-if="editable" :editor="editor" :page-id="pageId" :page-title="pageTitle" />
    <FloatingList :open="slashState.open" :items="slashState.items" :index="slashState.index" :rect="slashState.rect" :empty="t('editor.noResults')"
      @hover="(i: number) => (slashState.index = i)" @pick="(i: number) => slashState.command?.(slashState.items[i])" />
    <FloatingList :open="pageLinkState.open" :items="pageLinkState.items" :index="pageLinkState.index" :rect="pageLinkState.rect" :empty="t('editor.noResults')"
      @hover="(i: number) => (pageLinkState.index = i)" @pick="(i: number) => pageLinkState.command?.(pageLinkState.items[i])" />
    <FloatingList :open="mentionState.open" :items="mentionState.items" :index="mentionState.index" :rect="mentionState.rect" :empty="t('editor.noResults')"
      @hover="(i: number) => (mentionState.index = i)" @pick="(i: number) => mentionState.command?.(mentionState.items[i])" />
  </div>
</template>

<style scoped>
.ln-editor-wrap { position: relative; }
.ln-drag-inner { display: flex; align-items: center; gap: 0; padding-right: 2px; }
.ln-drag-btn { width: 22px; height: 24px; border: 0; background: none; color: var(--text-3); display: flex; align-items: center; justify-content: center; border-radius: 4px; padding: 0; }
.ln-drag-btn:hover { background: var(--bg-hover); color: var(--text-2); }
.ln-drag-btn.grip { cursor: grab; width: 18px; }
</style>
