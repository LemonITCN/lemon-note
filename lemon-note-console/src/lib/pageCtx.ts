// 当前打开的页面（命令面板、快捷键用）：PageView 挂载时登记，卸载时清掉。
import { shallowReactive } from 'vue'
import type { Editor } from '@tiptap/core'

export interface PageActions {
  toggleFullWidth: () => void
  toggleLock: () => void
  history: () => void
  export: () => void
  share: () => void
  copyLink: () => void
  duplicate: () => void
  trash: () => void
  toggleBookmark: () => void
  addProperty: () => void
  focusTitle: () => void
}

export const pageCtx = shallowReactive<{ id: string; spaceId: string; title: string; editable: boolean; isDb: boolean; editor: Editor | null; actions: PageActions | null }>({
  id: '', spaceId: '', title: '', editable: false, isDb: false, editor: null, actions: null,
})

export function clearPageCtx(id: string) {
  if (pageCtx.id !== id) return
  Object.assign(pageCtx, { id: '', spaceId: '', title: '', editable: false, isDb: false, editor: null, actions: null })
}
