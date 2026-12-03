// 文案键审计：源码里用到的每个键在中英文里都要有。
import { describe, it, expect } from 'vitest'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'
import zh from './zh-CN'
import en from './en'
import { COMMANDS } from '@/lib/commands'
import { PROP_TYPES } from '@/api/notes'

function files(dir: string): string[] {
  const out: string[] = []
  for (const n of readdirSync(dir)) {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) out.push(...files(p))
    else if (/\.(vue|ts)$/.test(n) && !n.endsWith('.test.ts')) out.push(p)
  }
  return out
}

function has(obj: any, key: string) {
  return key.split('.').reduce((o, k) => (o == null ? undefined : o[k]), obj) !== undefined
}

describe('文案键', () => {
  const keys = new Set<string>()
  for (const f of files(join(__dirname, '..'))) {
    const s = readFileSync(f, 'utf8')
    for (const m of s.matchAll(/(?:\$t|\bt|i18n\.global\.t)\(\s*'([a-zA-Z][\w]*(?:\.[\w]+)+)'\s*[,)]/g)) keys.add(m[1])
  }
  for (const c of COMMANDS) { keys.add('cmd.' + c.id); keys.add('cmd.groups.' + c.group) }
  for (const p of PROP_TYPES) keys.add('props.types.' + p)
  for (const x of ['outline', 'backlinks', 'outgoing', 'tags', 'graph', 'comments', 'info']) keys.add('panel.tabs.' + x)
  it('中文齐全', () => expect([...keys].filter((k) => !has(zh, k))).toEqual([]))
  it('英文齐全', () => expect([...keys].filter((k) => !has(en, k))).toEqual([]))
})
