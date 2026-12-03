// 字数统计（同 Obsidian 字数统计口径）：中日韩文字每个字算一个词，其他文字按连续字母数字算一个词。
const CJK = /[぀-ヿ㐀-䶿一-鿿豈-﫿가-힯]/gu
const WORD = /[\p{L}\p{N}][\p{L}\p{N}'’_-]*/gu

export function countWords(text: string): number {
  const cjk = text.match(CJK)?.length || 0
  const rest = text.replace(CJK, ' ')
  return cjk + (rest.match(WORD)?.length || 0)
}

export function countChars(text: string, spaces = true): number {
  const s = spaces ? text.replace(/\n/g, '') : text.replace(/\s/g, '')
  return [...s].length
}
