import { describe, it, expect } from 'vitest'
import { getSchema } from '@tiptap/core'
import StarterKit from '@tiptap/starter-kit'
import { EditorState, TextSelection } from '@tiptap/pm/state'
import { tokenize, untokenize, diff, merge3, replaceBlockMinimal, relPosToOffset, offsetToRelPos } from './pmTokens'

const schema = getSchema([StarterKit])
const p = (text: string, marks?: any[]) => ({ type: 'paragraph', content: text ? [{ type: 'text', text, ...(marks ? { marks } : {}) }] : undefined })
const list = (...items: string[]) => ({ type: 'bulletList', content: items.map((t) => ({ type: 'listItem', content: [p(t)] })) })
const node = (j: any) => schema.nodeFromJSON(j)

describe('记号与位置', () => {
  it('记号数等于节点大小', () => {
    for (const j of [p('你好 world'), list('一', '二三'), { type: 'horizontalRule' }]) {
      const n = node(j)
      expect(tokenize(n).length).toBe(n.nodeSize)
    }
  })
  it('往返', () => {
    const j = { type: 'paragraph', content: [{ type: 'text', text: 'ab' }, { type: 'text', text: 'cd', marks: [{ type: 'bold' }] }] }
    expect(node(untokenize(tokenize(node(j)))).eq(node(j))).toBe(true)
  })
})

describe('差异', () => {
  it('只插一个字只有一处改动', () => {
    const h = diff('abcdef'.split(''), 'abcXdef'.split(''))
    expect(h).toEqual([{ a0: 3, a1: 3, b0: 3, b1: 4 }])
  })
  it('两处改动', () => {
    const h = diff('hello world'.split(''), 'Hello worlds'.split(''))
    expect(h.length).toBe(2)
  })
})

describe('三方合并', () => {
  it('两边在不同位置打字都保留', () => {
    const r = merge3(schema, p('hello world'), p('hello brave world'), p('hello world!'))
    expect(node(r).textContent).toBe('hello brave world!')
  })
  it('同一处插入：远端在前、本地在后', () => {
    const r = merge3(schema, p('ab'), p('aXb'), p('aYb'))
    expect(node(r).textContent).toBe('aYXb')
  })
  it('一方删除另一方在旁边打字', () => {
    const r = merge3(schema, p('one two three'), p('one three'), p('one two three four'))
    expect(node(r).textContent).toBe('one three four')
  })
  it('相同改动不重复', () => {
    const r = merge3(schema, p('ab'), p('abc'), p('abc'))
    expect(node(r).textContent).toBe('abc')
  })
  it('列表里两人各改一项', () => {
    const r = merge3(schema, list('a', 'b'), list('a1', 'b'), list('a', 'b2'))
    expect(node(r).eq(node(list('a1', 'b2')))).toBe(true)
  })
})

describe('最小替换保持光标', () => {
  it('远端在光标前插字，光标后移', () => {
    const doc = schema.nodeFromJSON({ type: 'doc', content: [p('hello world')] })
    let state = EditorState.create({ schema, doc })
    // 光标放在 world 的 w 前（段落起点 1 + 6）
    state = state.apply(state.tr.setSelection(TextSelection.create(state.doc, 7)))
    const tr = state.tr
    replaceBlockMinimal(tr, 0, node(p('hi, hello world')))
    const s2 = state.apply(tr)
    expect(s2.doc.firstChild!.textContent).toBe('hi, hello world')
    expect(s2.selection.from).toBe(11)
  })
  it('远端在光标后改字，光标不动', () => {
    const doc = schema.nodeFromJSON({ type: 'doc', content: [p('hello world')] })
    let state = EditorState.create({ schema, doc })
    state = state.apply(state.tr.setSelection(TextSelection.create(state.doc, 3)))
    const tr = state.tr
    replaceBlockMinimal(tr, 0, node(p('hello World!')))
    const s2 = state.apply(tr)
    expect(s2.doc.firstChild!.textContent).toBe('hello World!')
    expect(s2.selection.from).toBe(3)
  })
  it('结构变化也能得到正确结果', () => {
    const doc = schema.nodeFromJSON({ type: 'doc', content: [list('a', 'b')] })
    const state = EditorState.create({ schema, doc })
    const tr = state.tr
    replaceBlockMinimal(tr, 0, node(list('a', 'x', 'b')))
    expect(tr.doc.firstChild!.eq(node(list('a', 'x', 'b')))).toBe(true)
  })
})

describe('光标偏移口径', () => {
  it('段落：开头算 1', () => {
    const b = node(p('abc'))
    expect(relPosToOffset(b, 1)).toBe(1)
    expect(relPosToOffset(b, 3)).toBe(3)
    expect(offsetToRelPos(b, 3)).toBe(3)
  })
  it('列表：容器不计数，每段开头算 1', () => {
    const b = node(list('ab', 'cd'))
    // bulletList(0) listItem(1) paragraph(2) a(3) b(4) /p /li li p c(9)
    expect(relPosToOffset(b, 3)).toBe(1)
    expect(relPosToOffset(b, 9)).toBe(4)
    expect(offsetToRelPos(b, 4)).toBe(9)
    expect(offsetToRelPos(b, 1)).toBe(3)
  })
})
