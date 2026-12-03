// 把一个顶层块展平成「记号」序列，用于块内容的最小差异替换、三方合并与在线光标偏移换算。
// 记号与 ProseMirror 位置一一对应：节点开头、每个 UTF-16 字符、行内叶子、节点结尾各占一个位置，
// 所以第 i 个记号前的边界就是「块起点 + i」。
import type { Node as PMNode, Schema } from '@tiptap/pm/model'
import type { Transaction } from '@tiptap/pm/state'
import { Transform } from '@tiptap/pm/transform'
import { canonical } from './canonical'

export interface Tok {
  /** o 节点开头 / c 节点结尾 / t 一个字符 / l 叶子节点（行内节点或块内原子块） */
  k: 'o' | 'c' | 't' | 'l'
  /** 比较用签名 */
  s: string
  /** o / l：节点类型与属性；t：字符 */
  type?: string
  attrs?: Record<string, any>
  ch?: string
  marks?: any[]
  /** o：是否文本块（段落、标题等） */
  tb?: boolean
  /** l：是否行内 */
  inl?: boolean
}

function marksJSON(marks: readonly { toJSON(): any }[]): any[] | undefined {
  return marks.length ? marks.map((m) => m.toJSON()) : undefined
}

/** 把节点展平成记号（包括节点自身的开头与结尾）。 */
export function tokenize(node: PMNode): Tok[] {
  const out: Tok[] = []
  const walk = (n: PMNode) => {
    if (n.isText) {
      const marks = marksJSON(n.marks)
      const ms = marks ? canonical(marks) : ''
      const text = n.text || ''
      for (let i = 0; i < text.length; i++) out.push({ k: 't', s: 't' + text[i] + ms, ch: text[i], marks })
      return
    }
    if (n.isLeaf) {
      const marks = marksJSON(n.marks)
      out.push({ k: 'l', s: 'l' + n.type.name + canonical(n.attrs) + (marks ? canonical(marks) : ''), type: n.type.name, attrs: n.attrs, marks, inl: n.isInline })
      return
    }
    out.push({ k: 'o', s: 'o' + n.type.name + canonical(n.attrs), type: n.type.name, attrs: n.attrs, tb: n.isTextblock })
    n.forEach(walk)
    out.push({ k: 'c', s: 'c' + n.type.name, type: n.type.name })
  }
  walk(node)
  return out
}

/** 从记号重建节点 JSON；结构不成立时返回 null。 */
export function untokenize(toks: Tok[]): any | null {
  const stack: { type: string; attrs?: any; content: any[] }[] = [{ type: '#root', content: [] }]
  for (const t of toks) {
    const top = stack[stack.length - 1]
    if (t.k === 'o') {
      stack.push({ type: t.type!, attrs: t.attrs, content: [] })
    } else if (t.k === 'c') {
      if (stack.length < 2 || top.type !== t.type) return null
      stack.pop()
      const node: any = { type: top.type }
      if (top.attrs && Object.keys(top.attrs).length) node.attrs = top.attrs
      if (top.content.length) node.content = top.content
      stack[stack.length - 1].content.push(node)
    } else if (t.k === 'l') {
      const node: any = { type: t.type }
      if (t.attrs && Object.keys(t.attrs).length) node.attrs = t.attrs
      if (t.marks) node.marks = t.marks
      top.content.push(node)
    } else {
      const last = top.content[top.content.length - 1]
      if (last && last.type === 'text' && canonical(last.marks || null) === canonical(t.marks || null)) last.text += t.ch
      else top.content.push(t.marks ? { type: 'text', text: t.ch, marks: t.marks } : { type: 'text', text: t.ch })
    }
  }
  if (stack.length !== 1 || stack[0].content.length !== 1) return null
  return stack[0].content[0]
}

export interface Hunk { a0: number; a1: number; b0: number; b1: number }

/** Myers 差异：返回 a→b 的改动区间（按位置升序）。 */
export function diff(a: string[], b: string[]): Hunk[] {
  let pre = 0
  while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre++
  let suf = 0
  while (suf < a.length - pre && suf < b.length - pre && a[a.length - 1 - suf] === b[b.length - 1 - suf]) suf++
  const A = a.slice(pre, a.length - suf)
  const B = b.slice(pre, b.length - suf)
  const n = A.length
  const m = B.length
  if (!n && !m) return []
  if (!n || !m) return [{ a0: pre, a1: pre + n, b0: pre, b1: pre + m }]
  // 太大时退化为整段替换，避免二次方开销
  if (n * m > 4e6 && (n > 3000 || m > 3000)) return [{ a0: pre, a1: pre + n, b0: pre, b1: pre + m }]
  const max = n + m
  const off = max
  const v = new Int32Array(2 * max + 2)
  const trace: Int32Array[] = []
  let found = false
  for (let d = 0; d <= max && !found; d++) {
    trace.push(v.slice())
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[off + k - 1] < v[off + k + 1]) ? v[off + k + 1] : v[off + k - 1] + 1
      let y = x - k
      while (x < n && y < m && A[x] === B[y]) { x++; y++ }
      v[off + k] = x
      if (x >= n && y >= m) { found = true; break }
    }
  }
  // 回溯出编辑脚本
  const ops: ('=' | '-' | '+')[] = []
  let x = n
  let y = m
  for (let d = trace.length - 1; d > 0; d--) {
    const vv = trace[d]
    const k = x - y
    const prevK = k === -d || (k !== d && vv[off + k - 1] < vv[off + k + 1]) ? k + 1 : k - 1
    const px = vv[off + prevK]
    const py = px - prevK
    while (x > px && y > py) { ops.push('='); x--; y-- }
    if (x === px) { ops.push('+'); y-- } else { ops.push('-'); x-- }
  }
  while (x > 0 && y > 0) { ops.push('='); x--; y-- }
  ops.reverse()
  const hunks: Hunk[] = []
  let i = 0
  let j = 0
  let cur: Hunk | null = null
  for (const op of ops) {
    if (op === '=') {
      if (cur) { hunks.push(cur); cur = null }
      i++; j++
      continue
    }
    if (!cur) cur = { a0: pre + i, a1: pre + i, b0: pre + j, b1: pre + j }
    if (op === '-') { i++; cur.a1 = pre + i } else { j++; cur.b1 = pre + j }
  }
  if (cur) hunks.push(cur)
  return hunks
}

const sigs = (t: Tok[]) => t.map((x) => x.s)

/**
 * 三方合并：base 是双方共同的起点，local / remote 是各自改过的结果（都是块 JSON）。
 * 规则与字符级 CRDT 一致：任何一方删掉的记号都删掉，双方插入的内容都保留（同一处先放远端、再放本地，完全相同的插入只留一份）。
 * 结构合不出来时返回 null，由调用方按结构性冲突处理。
 */
export function merge3(schema: Schema, base: any, local: any, remote: any): any | null {
  let B: Tok[], L: Tok[], R: Tok[]
  try {
    B = tokenize(schema.nodeFromJSON(base))
    L = tokenize(schema.nodeFromJSON(local))
    R = tokenize(schema.nodeFromJSON(remote))
  } catch { return null }
  const side = (X: Tok[]) => {
    const keep = new Array<boolean>(B.length).fill(true)
    const ins: Tok[][] = Array.from({ length: B.length + 1 }, () => [])
    for (const h of diff(sigs(B), sigs(X))) {
      for (let i = h.a0; i < h.a1; i++) keep[i] = false
      ins[h.a0].push(...X.slice(h.b0, h.b1))
    }
    return { keep, ins }
  }
  const l = side(L)
  const r = side(R)
  const out: Tok[] = []
  for (let i = 0; i <= B.length; i++) {
    const ri = r.ins[i]
    const li = l.ins[i]
    out.push(...ri)
    if (li.length && !(li.length === ri.length && li.every((t, k) => t.s === ri[k].s))) out.push(...li)
    if (i < B.length && l.keep[i] && r.keep[i]) out.push(B[i])
  }
  const json = untokenize(out)
  if (!json) return null
  try {
    const node = schema.nodeFromJSON(json)
    node.check()
    return node.toJSON()
  } catch { return null }
}

/**
 * 在事务里把位于 pos 的块原地改成 next：只替换真正变了的区间，光标、选区随之映射，
 * 打字中的人不会被打断。返回是否成功（失败时调用方整块替换）。
 */
export function replaceBlockMinimal(tr: Transaction, pos: number, next: PMNode): boolean {
  const cur = tr.doc.nodeAt(pos)
  if (!cur) return false
  if (cur.eq(next)) return true
  // 先在草稿上试，结果完全等于 next 才把步骤搬进事务
  const attempt = (fn: (t: Transform) => void) => {
    const t = new Transform(tr.doc)
    try { fn(t) } catch { return false }
    if (!t.doc.nodeAt(pos)?.eq(next)) return false
    for (const s of t.steps) tr.step(s)
    return true
  }
  const a = tokenize(cur)
  const b = tokenize(next)
  const hunks = diff(sigs(a), sigs(b))
  const touchesRoot = hunks.some((h) => h.a0 === 0 || h.a1 === a.length || h.b0 === 0 || h.b1 === b.length)
  if (!touchesRoot && hunks.length && attempt((t) => {
    for (let i = hunks.length - 1; i >= 0; i--) {
      const h = hunks[i]
      t.replace(pos + h.a0, pos + h.a1, next.slice(h.b0 - 1, h.b1 - 1))
    }
  })) return true
  // 退一步：只替换首尾之间的一整段
  const start = cur.content.findDiffStart(next.content)
  const end = cur.content.findDiffEnd(next.content)
  if (!touchesRoot && start != null && end) {
    let ea = end.a
    let eb = end.b
    const overlap = start - Math.min(ea, eb)
    if (overlap > 0) { ea += overlap; eb += overlap }
    if (attempt((t) => { t.replace(pos + 1 + start, pos + 1 + ea, next.slice(start, eb)) })) return true
  }
  // 最后：整块替换
  tr.replaceWith(pos, pos + cur.nodeSize, next)
  return true
}

// ---- 在线光标的偏移口径（docs/desktop.md §9.5 / §15）----
// 块内按文档顺序计数：每个文本块开头 1（段落标记）、每个字符 1（UTF-16 码元）、每个行内节点 1、每个块内原子节点 1；容器的开头结尾不计。

function weight(t: Tok, root: boolean): number {
  if (t.k === 't') return 1
  if (t.k === 'l') return root ? 0 : 1
  if (t.k === 'o') return t.tb ? 1 : 0
  return 0
}

/** 块内位置（相对块起点）→ 偏移。 */
export function relPosToOffset(block: PMNode, rel: number): number {
  const toks = tokenize(block)
  const root = toks.length === 1
  let acc = 0
  for (let i = 0; i < Math.min(rel, toks.length); i++) acc += weight(toks[i], root)
  return acc
}

/** 偏移 → 块内位置（落在文本块里的合法光标处）。 */
export function offsetToRelPos(block: PMNode, offset: number): number {
  const toks = tokenize(block)
  if (toks.length === 1) return 0
  let acc = 0
  let inText = 0
  let lastText = -1
  const stack: boolean[] = []
  for (let i = 0; i <= toks.length; i++) {
    if (inText > 0) {
      lastText = i
      if (acc >= offset) return i
    }
    if (i === toks.length) break
    const t = toks[i]
    acc += weight(t, false)
    if (t.k === 'o') { stack.push(!!t.tb); if (t.tb) inText++ } else if (t.k === 'c') { if (stack.pop()) inText-- }
  }
  return lastText >= 0 ? lastText : 1
}
