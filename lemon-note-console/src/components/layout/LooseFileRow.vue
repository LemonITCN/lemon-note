<script setup lang="ts">
// 页面树里的散落文件（docs/desktop.md §6.6、§13.7）：点击预览，菜单里可下载。
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import IconBtn from '@/components/ui/IconBtn.vue'
import type { LooseFile } from '@/api/notes'
import { previewFile, fileIcon } from '@/lib/filePreview'
import { formatSize } from '@/lib/files'

defineProps<{ file: LooseFile; depth: number }>()
const { t } = useI18n()

function download(f: LooseFile) {
  const a = document.createElement('a')
  a.href = `/api/files/${f.id}?download=1`
  a.download = f.name
  document.body.appendChild(a)
  a.click()
  a.remove()
}
</script>

<template>
  <div class="row" :style="{ paddingLeft: 26 + depth * 14 + 'px' }" :title="file.name + (file.size ? ' · ' + formatSize(file.size) : '')" @click="previewFile = file">
    <Icon :name="fileIcon(file)" :size="16" class="ic" />
    <span class="title ln-ellipsis">{{ file.name }}</span>
    <span class="actions" @click.stop><IconBtn icon="download" :size="15" :label="t('io.download')" @click="download(file)" /></span>
  </div>
</template>

<style scoped>
.row { display: flex; align-items: center; gap: 6px; height: var(--row-h); padding-right: 4px; margin: 0 6px; border-radius: 5px; color: var(--text-2); cursor: pointer; user-select: none; }
.row:hover { background: var(--bg-hover); color: var(--text); }
.ic { color: var(--text-3); }
.title { flex: 1; min-width: 0; font-size: 13.5px; }
.actions { display: none; }
.row:hover .actions { display: flex; }
.actions :deep(.icon-btn) { width: 22px; height: 22px; }
</style>
