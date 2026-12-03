import { describe, it, expect } from 'vitest'
import { getSchema } from '@tiptap/core'
import StarterKit from '@tiptap/starter-kit'
import { compactBlock, blockSig } from './compactBlock'

const schema = getSchema([StarterKit])

describe('紧凑块', () => {
  it('去掉 null 与默认值属性，保留有意义的', () => {
    const full = schema.nodeFromJSON({ type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: 'x', marks: [{ type: 'bold' }] }] }).toJSON()
    expect(compactBlock(full, schema)).toEqual({ type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: 'x', marks: [{ type: 'bold' }] }] })
  })
  it('原生端的紧凑块与本地完整块签名相同', () => {
    const compact = { type: 'orderedList', content: [{ type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'a' }] }] }] }
    const full = schema.nodeFromJSON(compact).toJSON()
    expect(full.attrs).toBeDefined()
    expect(blockSig(full, schema)).toBe(blockSig(compact, schema))
  })
})
