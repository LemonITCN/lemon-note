<script setup lang="ts">
// 标签页：左边是当前空间的标签树（带计数），右边是带这个标签的页面（含子标签）。
import { ref, computed, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import IconBtn from '@/components/ui/IconBtn.vue'
import PageIcon from '@/components/page/PageIcon.vue'
import TagTreeNode from '@/components/tags/TagTreeNode.vue'
import { getTags, getTagPages, tagTree, type TagCount, type TaggedPage } from '@/api/notes'
import { useWorkspace } from '@/stores/workspace'
import { useUI } from '@/stores/ui'
import { useToast } from '@/stores/toast'
import { formatRelative } from '@/lib/time'
import { errorText } from '@/i18n'

const props = defineProps<{ tag?: string }>()
const { t } = useI18n()
const router = useRouter()
const ws = useWorkspace()
const ui = useUI()
const toast = useToast()
const tags = ref<TagCount[]>([])
const pages = ref<TaggedPage[]>([])
const loading = ref(false)
const failed = ref('')
const filter = ref('')
const space = computed(() => ws.currentSpace?.space.id || '')
const tree = computed(() => {
  const s = filter.value.trim().toLowerCase()
  return tagTree(s ? tags.value.filter((x) => x.tag.toLowerCase().includes(s)) : tags.value)
})
const current = computed(() => (props.tag || '').replace(/^#/, ''))

async function loadTags() { try { tags.value = await getTags(space.value) } catch (e) { failed.value = errorText(e) } }
async function loadPages() {
  pages.value = []
  if (!current.value) return
  loading.value = true
  try { pages.value = await getTagPages(current.value, space.value); failed.value = '' } catch (e) { failed.value = errorText(e) } finally { loading.value = false }
}
onMounted(loadTags)
watch(space, () => { loadTags(); loadPages() })
watch(current, () => {
  loadPages()
  document.title = (current.value ? '#' + current.value : t('nav.tags')) + ' - ' + (document.title.split(' - ').pop() || 'Lemon Note')
}, { immediate: true })

function open(tag: string) { router.push({ name: 'tag', params: { tag } }) }
function plain(s?: string) { return (s || '').replace(/<[^>]+>/g, '') }

async function bookmark() {
  try { await ws.bookmark('search', { query: '#' + current.value }, '#' + current.value); toast.success(t('bookmarks.added')) } catch (e) { toast.error(errorText(e)) }
}
</script>

<template>
  <div class="tv" :class="{ mobile: ui.isMobile }">
    <aside class="side">
      <div class="sh"><Icon name="tags" :size="16" class="ln-faint" /><span>{{ t('nav.tags') }}</span></div>
      <div class="flt"><input v-model="filter" :placeholder="t('tags.filter')" /></div>
      <div class="tree">
        <TagTreeNode v-for="n in tree" :key="n.full" :node="n" :depth="0" :active="current" @open="open" />
        <p v-if="!tree.length" class="empty">{{ t('tags.none') }}</p>
      </div>
    </aside>
    <main class="main">
      <template v-if="current">
        <header class="mh">
          <h1>#{{ current }}</h1>
          <span class="ct">{{ t('tags.pages', { n: pages.length }) }}</span>
          <span class="ln-spacer" />
          <IconBtn icon="search" :label="t('tags.searchText')" @click="ui.openSearch('#' + current)" />
          <IconBtn icon="star" :label="t('bookmarks.add')" @click="bookmark" />
        </header>
        <p v-if="failed" class="empty">{{ failed }}</p>
        <div v-for="p in pages" :key="p.id" class="pg" @click="router.push(`/p/${p.id}${p.block ? '#' + p.block : ''}`)">
          <PageIcon :icon="p.icon ?? ws.pages.get(p.id)?.icon" :kind="ws.pages.get(p.id)?.kind || 'page'" :size="18" />
          <div class="pt">
            <div class="ptt ln-ellipsis">{{ p.title || t('common.untitled') }}<span v-if="p.path && p.path !== p.title" class="pp"> · {{ p.path }}</span></div>
            <div v-if="p.snippet" class="ps ln-ellipsis">{{ plain(p.snippet) }}</div>
          </div>
          <span v-if="p.updated_at" class="tm">{{ formatRelative(p.updated_at) }}</span>
        </div>
        <p v-if="!loading && !failed && !pages.length" class="empty">{{ t('tags.noPages') }}</p>
      </template>
      <p v-else class="empty big">{{ t('tags.pick') }}</p>
    </main>
  </div>
</template>

<style scoped>
.tv { height: 100%; display: flex; min-width: 0; }
.side { width: 260px; flex: none; border-right: 1px solid var(--border); display: flex; flex-direction: column; min-height: 0; }
.sh { display: flex; align-items: center; gap: 8px; height: 44px; padding: 0 14px; font-weight: 600; flex: none; }
.flt { padding: 0 10px 8px; }
.flt input { width: 100%; height: 30px; border: 1px solid var(--border-strong); border-radius: var(--radius-m); background: var(--bg); color: var(--text); padding: 0 8px; font: inherit; font-size: 13.5px; outline: none; }
.flt input:focus { border-color: var(--accent); }
.tree { flex: 1; overflow-y: auto; padding: 0 6px 12px; }
.main { flex: 1; min-width: 0; overflow-y: auto; padding: 24px 40px; }
.mh { display: flex; align-items: center; gap: 10px; margin-bottom: 14px; }
.mh h1 { font-size: 26px; margin: 0; font-weight: 700; color: var(--accent); word-break: break-all; }
.ct { color: var(--text-3); font-size: 13px; }
.pg { display: flex; align-items: center; gap: 10px; padding: 8px 10px; border-radius: 6px; cursor: pointer; max-width: 860px; }
.pg:hover { background: var(--bg-hover); }
.pt { flex: 1; min-width: 0; }
.ptt { font-weight: 500; }
.pp { font-weight: 400; font-size: 12.5px; color: var(--text-3); }
.ps { font-size: 12.5px; color: var(--text-2); margin-top: 2px; }
.tm { font-size: 12px; color: var(--text-3); flex: none; }
.empty { color: var(--text-3); font-size: 13.5px; padding: 16px 6px; margin: 0; }
.empty.big { text-align: center; padding: 80px 0; }
.tv.mobile { flex-direction: column; }
.tv.mobile .side { width: 100%; max-height: 38vh; border-right: 0; border-bottom: 1px solid var(--border); }
.tv.mobile .main { padding: 16px; }
</style>
