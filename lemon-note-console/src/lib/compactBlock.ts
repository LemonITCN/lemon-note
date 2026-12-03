// 块 JSON 的紧凑形式：去掉值为 null / 未定义或等于结构默认值的属性（docs/desktop.md §11.1、§15）。
// 编辑语义核心与原生端产出的块就是紧凑的；网页版比较、提交都用紧凑形式，免得把原生端建的块因为多了一串默认属性整体重写。
import type { Schema } from '@tiptap/pm/model'
import { canonical } from './canonical'

function defaults(spec: any): Record<string, any> {
  const out: Record<string, any> = {}
  for (const [k, v] of Object.entries(spec?.attrs || {})) out[k] = (v as any)?.default
  return out
}

const cache = new WeakMap<Schema, Map<string, Record<string, any>>>()
function defsOf(schema: Schema, kind: 'node' | 'mark', name: string) {
  let m = cache.get(schema)
  if (!m) { m = new Map(); cache.set(schema, m) }
  const key = kind + ':' + name
  let d = m.get(key)
  if (!d) {
    const t = kind === 'node' ? schema.nodes[name] : schema.marks[name]
    d = defaults(t?.spec)
    m.set(key, d)
  }
  return d
}

function compactAttrs(attrs: any, defs: Record<string, any>, keepDefaults: boolean) {
  if (!attrs || typeof attrs !== 'object') return undefined
  const out: Record<string, any> = {}
  for (const [k, v] of Object.entries(attrs)) {
    if (v === null || v === undefined) continue
    if (!keepDefaults && k in defs && defs[k] !== undefined && canonical(defs[k]) === canonical(v)) continue
    out[k] = v
  }
  return Object.keys(out).length ? out : undefined
}

/**
 * keepDefaults 为真时只去掉 null（提交用：默认值照写，免得另一端对缺省值的理解不同，例如折叠块的 open）；
 * 为假时连默认值也去掉（比较用）。
 */
export function compactBlock(node: any, schema: Schema, keepDefaults = false): any {
  if (!node || typeof node !== 'object') return node
  const out: any = { type: node.type }
  const attrs = compactAttrs(node.attrs, defsOf(schema, 'node', node.type), keepDefaults)
  if (attrs) out.attrs = attrs
  if (node.text !== undefined) out.text = node.text
  if (Array.isArray(node.marks) && node.marks.length) {
    out.marks = node.marks.map((m: any) => {
      const a = compactAttrs(m.attrs, defsOf(schema, 'mark', m.type), keepDefaults)
      return a ? { type: m.type, attrs: a } : { type: m.type }
    })
  }
  if (Array.isArray(node.content) && node.content.length) out.content = node.content.map((c: any) => compactBlock(c, schema, keepDefaults))
  return out
}

/** 比较用签名：紧凑后按键排序。 */
export function blockSig(node: any, schema: Schema): string {
  return canonical(compactBlock(node, schema))
}
