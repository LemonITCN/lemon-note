// 模糊匹配打分：子序列匹配，连续、词首、前缀命中加分。返回 0 表示不匹配。
export function fuzzyScore(text: string, query: string): number {
  const t = text.toLowerCase()
  const q = query.toLowerCase().replace(/\s+/g, '')
  if (!q) return 1
  if (!t) return 0
  const sub = t.indexOf(q)
  if (sub >= 0) return 1000 - sub * 2 - (t.length - q.length) * 0.5 + (sub === 0 ? 200 : 0)
  let score = 0
  let ti = 0
  let streak = 0
  for (let qi = 0; qi < q.length; qi++) {
    const c = q[qi]
    let found = -1
    for (let i = ti; i < t.length; i++) if (t[i] === c) { found = i; break }
    if (found < 0) return 0
    const wordStart = found === 0 || /[\s\-_/.()（）·]/.test(t[found - 1])
    streak = found === ti ? streak + 1 : 0
    score += 10 + streak * 6 + (wordStart ? 8 : 0) - Math.min(8, found - ti)
    ti = found + 1
  }
  return Math.max(1, score - (t.length - q.length) * 0.2)
}

/** 命中字符的下标（用于高亮）。 */
export function fuzzyMatches(text: string, query: string): number[] {
  const t = text.toLowerCase()
  const q = query.toLowerCase().replace(/\s+/g, '')
  if (!q) return []
  const sub = t.indexOf(q)
  if (sub >= 0) return Array.from({ length: q.length }, (_, i) => sub + i)
  const out: number[] = []
  let ti = 0
  for (const c of q) {
    const i = t.indexOf(c, ti)
    if (i < 0) return []
    out.push(i)
    ti = i + 1
  }
  return out
}
