<script setup lang="ts">
// 反向链接（含未链接的提及一键链接）与出链。
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import type { Editor } from '@tiptap/core'
import Icon from '@/components/icons/Icon.vue'
import IconBtn from '@/components/ui/IconBtn.vue'
import PageIcon from '@/components/page/PageIcon.vue'
import { getLinks, type PageLinks, type LinkRef, type Unlinked } from '@/api/notes'
import { linkUnlinked } from '@/lib/linkify'
import { realtime } from '@/lib/realtime'
import { useWorkspace } from '@/stores/workspace'
import { useToast } from '@/stores/toast'
import { errorText } from '@/i18n'

const props = defineProps<{ pageId: string; mode: 'backlinks' | 'outgoing'; title: string; aliases: string[]; editor: Editor | null | undefined; canEdit: boolean }>()
const { t } = useI18n()
const router = useRouter()
const ws = useWorkspace()
const toast = useToast()
const data = ref<PageLinks | null>(null)
const loading = ref(false)
const failed = ref('')
const showUnlinked = ref(false)
const busy = ref<Record<string, boolean>>({})
let timer: number | undefined

async function load() {
  loading.value = true
  try { data.value = await getLinks(props.pageId); failed.value = '' } catch (e) { failed.value = errorText(e) } finally { loading.value = false }
}
watch(() => props.pageId, () => { data.value = null; load() }, { immediate: true })

// 有页面变化（别的页面写了链接、改了标题）时稍后刷新
function later() { clearTimeout(timer); timer = window.setTimeout(load, 1500) }
const offs = [realtime.on('page', later), realtime.on('open', later)]
onBeforeUnmount(() => { offs.forEach((f) => f()); clearTimeout(timer) })

const list = computed<LinkRef[]>(() => (props.mode === 'backlinks' ? data.value?.backlinks : data.value?.outgoing) || [])
const unlinked = computed<Unlinked[]>(() => (props.mode === 'backlinks' ? data.value?.unlinked : []) || [])

function plain(s: string) { return s.replace(/<[^>]+>/g, '') }
function meta(id: string) { return ws.pages.get(id) }
function open(page: string, block?: string) { router.push(`/p/${page}${block ? '#' + block : ''}`) }

async function createUnresolved(r: LinkRef) {
  try {
    const m = await ws.createPage({ title: r.title })
    router.push(`/p/${m.id}`)
  } catch (e) { toast.error(errorText(e)) }
}

async function link(u: Unlinked) {
  const schema = props.editor?.schema
  if (!schema) return
  const k = u.page + ':' + u.block
  busy.value[k] = true
  try {
    const ok = await linkUnlinked(schema, u.page, u.block, props.pageId, [u.text || '', props.title, ...props.aliases])
    if (!ok) toast.info(t('panel.linkGone'))
    await load()
  } catch (e) { toast.error(errorText(e)) } finally { busy.value[k] = false }
}
</script>

<template>
  <div class="lt">
    <div class="bar">
      <span class="cnt">{{ mode === 'backlinks' ? t('panel.backlinksCount', { n: list.length }) : t('panel.outgoingCount', { n: list.length }) }}</span>
      <span class="ln-spacer" />
      <IconBtn icon="refresh" :size="15" :label="t('panel.refresh')" :disabled="loading" @click="load" />
    </div>
    <p v-if="failed" class="empty">{{ failed }}</p>
    <div v-for="r in list" :key="r.page || r.title" class="grp">
      <div class="gh" :class="{ unres: r.unresolved }" @click="r.unresolved ? undefined : open(r.page)">
        <Icon v-if="r.unresolved" name="page-empty" :size="16" class="ln-faint" />
        <PageIcon v-else :icon="r.icon ?? meta(r.page)?.icon" :kind="meta(r.page)?.kind || 'page'" :size="16" />
        <span class="ln-ellipsis gt">{{ r.title || meta(r.page)?.title || t('common.untitled') }}</span>
        <button v-if="r.unresolved && canEdit" class="act" @click.stop="createUnresolved(r)">{{ t('panel.create') }}</button>
      </div>
      <div v-for="b in r.blocks" :key="b.id" class="snip" @click="open(r.page, b.id)">{{ plain(b.snippet) }}</div>
    </div>
    <p v-if="!loading && !failed && !list.length" class="empty">{{ mode === 'backlinks' ? t('panel.noBacklinks') : t('panel.noOutgoing') }}</p>
    <template v-if="mode === 'backlinks' && unlinked.length">
      <button class="sec" @click="showUnlinked = !showUnlinked">
        <Icon :name="showUnlinked ? 'chevron-down' : 'chevron-right'" :size="13" />{{ t('panel.unlinked', { n: unlinked.length }) }}
      </button>
      <template v-if="showUnlinked">
        <div v-for="u in unlinked" :key="u.page + u.block" class="grp">
          <div class="gh" @click="open(u.page, u.block)">
            <PageIcon :icon="u.icon ?? meta(u.page)?.icon" :kind="meta(u.page)?.kind || 'page'" :size="16" />
            <span class="ln-ellipsis gt">{{ u.title || meta(u.page)?.title || t('common.untitled') }}</span>
            <button v-if="canEdit" class="act" :disabled="busy[u.page + ':' + u.block]" @click.stop="link(u)">{{ t('panel.link') }}</button>
          </div>
          <div class="snip" @click="open(u.page, u.block)">{{ plain(u.snippet) }}</div>
        </div>
      </template>
    </template>
  </div>
</template>

<style scoped>
.lt { padding: 4px 8px 16px; }
.bar { display: flex; align-items: center; height: 32px; padding-left: 4px; }
.cnt { font-size: 12px; color: var(--text-3); }
.grp { margin-bottom: 6px; }
.gh { display: flex; align-items: center; gap: 6px; height: 28px; padding: 0 6px; border-radius: 5px; cursor: pointer; font-size: 13.5px; font-weight: 500; }
.gh:hover { background: var(--bg-hover); }
.gh.unres { cursor: default; color: var(--text-3); font-weight: 400; }
.gh.unres .gt { text-decoration: underline dashed; text-underline-offset: 3px; }
.gt { flex: 1; min-width: 0; }
.act { border: 1px solid var(--border-strong); background: var(--bg); color: var(--text-2); font-size: 12px; height: 22px; padding: 0 8px; border-radius: 4px; flex: none; }
.act:hover:not(:disabled) { border-color: var(--accent); color: var(--accent); }
.snip { margin: 2px 6px 4px 28px; padding: 5px 8px; font-size: 12.5px; line-height: 1.5; color: var(--text-2); background: var(--bg-soft); border-radius: 5px; cursor: pointer;
  display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; word-break: break-word; }
.snip:hover { color: var(--text); }
.sec { display: flex; align-items: center; gap: 4px; width: 100%; border: 0; background: none; color: var(--text-3); font-size: 12px; font-weight: 500; padding: 12px 6px 6px; text-align: left; }
.sec:hover { color: var(--text-2); }
.empty { color: var(--text-3); font-size: 13px; text-align: center; padding: 20px 0; margin: 0; }
</style>
