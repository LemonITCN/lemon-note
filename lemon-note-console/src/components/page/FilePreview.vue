<script setup lang="ts">
// 散落文件预览：图片、PDF、音视频、纯文本直接看，其他类型给下载。
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import Modal from '@/components/ui/Modal.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/icons/Icon.vue'
import { previewFile, previewKind, fileIcon } from '@/lib/filePreview'
import { formatSize } from '@/lib/files'

const { t } = useI18n()
const blobUrl = ref('')
const text = ref('')
const loading = ref(false)
const failed = ref(false)
const open = computed({ get: () => !!previewFile.value, set: (v: boolean) => { if (!v) previewFile.value = null } })
const f = computed(() => previewFile.value)
const kind = computed(() => (f.value ? previewKind(f.value) : 'other'))
const src = computed(() => (f.value ? `/api/files/${f.value.id}` : ''))

function revoke() { if (blobUrl.value) URL.revokeObjectURL(blobUrl.value); blobUrl.value = '' }

watch(f, async (x) => {
  revoke()
  text.value = ''
  failed.value = false
  if (!x) return
  const k = previewKind(x)
  if (k !== 'pdf' && k !== 'text') return
  loading.value = true
  try {
    const r = await fetch(src.value, { credentials: 'same-origin' })
    if (!r.ok) throw new Error(String(r.status))
    if (k === 'pdf') {
      // 附件接口带沙箱 CSP，浏览器的 PDF 阅读器在里面打不开；转成同源 blob 地址再嵌入
      const b = await r.blob()
      blobUrl.value = URL.createObjectURL(new Blob([b], { type: 'application/pdf' }))
    } else {
      const s = await r.text()
      text.value = s.length > 200000 ? s.slice(0, 200000) + '\n…' : s
    }
  } catch { failed.value = true } finally { loading.value = false }
})
onBeforeUnmount(revoke)

function download() {
  if (!f.value) return
  const a = document.createElement('a')
  a.href = `${src.value}?download=1`
  a.download = f.value.name
  document.body.appendChild(a)
  a.click()
  a.remove()
}
</script>

<template>
  <Modal v-model:open="open" :title="f?.name" width="min(920px, calc(100vw - 32px))" :padded="false">
    <div v-if="f" class="fp">
      <div class="view" :class="kind">
        <img v-if="kind === 'image'" :src="src" :alt="f.name" />
        <iframe v-else-if="kind === 'pdf' && blobUrl" :src="blobUrl" :title="f.name" />
        <video v-else-if="kind === 'video'" :src="src" controls />
        <audio v-else-if="kind === 'audio'" :src="src" controls />
        <pre v-else-if="kind === 'text' && !failed && !loading">{{ text }}</pre>
        <div v-else-if="!loading" class="none"><Icon :name="fileIcon(f)" :size="44" :stroke="1.2" /><span>{{ failed ? t('preview.failed') : t('preview.unsupported') }}</span></div>
      </div>
      <div class="bar">
        <span class="meta">{{ formatSize(f.size) }}<template v-if="f.mime"> · {{ f.mime }}</template></span>
        <span class="ln-spacer" />
        <Btn size="sm" icon="download" @click="download">{{ t('io.download') }}</Btn>
      </div>
    </div>
  </Modal>
</template>

<style scoped>
.fp { display: flex; flex-direction: column; min-height: 0; }
.view { display: flex; align-items: center; justify-content: center; background: var(--bg-sunken); min-height: 200px; max-height: 64vh; overflow: auto; }
.view img { max-width: 100%; max-height: 64vh; object-fit: contain; }
.view.pdf { height: 64vh; }
.view iframe { width: 100%; height: 100%; border: 0; background: #fff; }
.view video { max-width: 100%; max-height: 64vh; }
.view audio { width: 80%; }
.view.text { align-items: stretch; justify-content: flex-start; }
.view pre { margin: 0; padding: 14px 16px; font-family: var(--font-mono); font-size: 12.5px; line-height: 1.55; white-space: pre-wrap; word-break: break-word; width: 100%; color: var(--text); }
.none { display: flex; flex-direction: column; align-items: center; gap: 10px; color: var(--text-3); font-size: 13.5px; padding: 40px; }
.bar { display: flex; align-items: center; gap: 8px; padding: 10px 16px; border-top: 1px solid var(--border); }
.meta { font-size: 12.5px; color: var(--text-3); }
</style>
