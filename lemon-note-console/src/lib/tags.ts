// 正文 #标签 识别（docs/desktop.md §13.2，同 Obsidian）：# 后接非空白、非标点开头，可含 / - _ 与中日韩文字，纯数字不算；
// # 前面必须是行首、空白或中文标点（这样网址里的 #锚点、C# 之类不会被当成标签）。
const BODY = '[\\p{L}\\p{N}\\p{M}_\\-/]'
const START = '[\\p{L}\\p{N}\\p{M}_]'
export const TAG_RE = new RegExp(`(^|[\\s\\u3000-\\u303f\\uff08\\uff09\\uff0c\\uff1a\\uff1b\\uff01\\uff1f\\u201c\\u201d\\u2018\\u2019(\\[{])#(${START}${BODY}*)`, 'gu')

export interface TagHit { tag: string; index: number; length: number }

/** 找出文本里的全部标签（index 是 # 的位置，length 含 #）。 */
export function findTags(text: string): TagHit[] {
  const out: TagHit[] = []
  TAG_RE.lastIndex = 0
  let m: RegExpExecArray | null
  while ((m = TAG_RE.exec(text))) {
    let tag = m[2].replace(/\/+$/, '')
    if (!tag || /^\d+$/.test(tag)) continue
    const index = m.index + m[1].length
    out.push({ tag, index, length: tag.length + 1 })
  }
  return out
}

export function isValidTag(tag: string) {
  return !!tag && !/^\d+$/.test(tag) && new RegExp(`^${START}${BODY}*$`, 'u').test(tag)
}
