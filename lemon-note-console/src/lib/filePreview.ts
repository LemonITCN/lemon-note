// 散落文件的预览（页面树里点文件时打开）。
import { shallowRef } from 'vue'
import type { LooseFile } from '@/api/notes'

export const previewFile = shallowRef<LooseFile | null>(null)

export type PreviewKind = 'image' | 'pdf' | 'video' | 'audio' | 'text' | 'other'

const TEXT_EXT = /\.(txt|md|markdown|csv|tsv|json|ya?ml|toml|ini|log|xml|html?|css|js|ts|tsx|jsx|go|py|rb|rs|java|kt|swift|c|cc|cpp|h|hpp|cs|sh|sql|vue)$/i

export function previewKind(f: { name: string; mime: string }): PreviewKind {
  const m = (f.mime || '').toLowerCase()
  if (m.startsWith('image/')) return 'image'
  if (m === 'application/pdf' || /\.pdf$/i.test(f.name)) return 'pdf'
  if (m.startsWith('video/')) return 'video'
  if (m.startsWith('audio/')) return 'audio'
  if (m.startsWith('text/') || m === 'application/json' || TEXT_EXT.test(f.name)) return 'text'
  return 'other'
}

export function fileIcon(f: { name: string; mime: string }): string {
  const k = previewKind(f)
  if (k === 'image') return 'image'
  if (k === 'pdf') return 'file-pdf'
  if (k === 'video') return 'video'
  if (k === 'audio') return 'audio'
  if (k === 'text') return /\.(md|markdown)$/i.test(f.name) ? 'markdown' : 'file'
  if (/\.(zip|rar|7z|tar|gz|tgz|bz2|xz)$/i.test(f.name)) return 'file-zip'
  return 'file'
}
