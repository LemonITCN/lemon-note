import { describe, it, expect } from 'vitest'
import { formatDate, parseDate, fillTemplate } from './dateFormat'
import { findTags } from './tags'

describe('日期格式', () => {
  const d = new Date(2026, 11, 3, 9, 5, 7)
  it('格式化', () => {
    expect(formatDate(d, 'YYYY-MM-DD')).toBe('2026-12-03')
    expect(formatDate(d, 'YYYY/M/D HH:mm:ss')).toBe('2026/12/3 09:05:07')
    expect(formatDate(d, '[第]W[周]')).toBe('第49周')
    expect(formatDate(d, 'Do', 'en')).toBe('3rd')
  })
  it('解析', () => {
    expect(parseDate('2026-12-03', 'YYYY-MM-DD')?.getDate()).toBe(3)
    expect(parseDate('2026年12月3日 星期四', 'YYYY[年]M[月]D[日] dddd')?.getMonth()).toBe(11)
    expect(parseDate('2026-13-03', 'YYYY-MM-DD')).toBeNull()
    expect(parseDate('笔记', 'YYYY-MM-DD')).toBeNull()
  })
  it('模板变量', () => {
    expect(fillTemplate('# {{title}} {{date}} {{time}} {{date:YYYY}}', { title: 'A', dateFormat: 'YYYY-MM-DD', timeFormat: 'HH:mm', now: d })).toBe('# A 2026-12-03 09:05 2026')
  })
})

describe('标签识别', () => {
  it('常规', () => {
    expect(findTags('今天 #读书 #项目/前端 和 #a-b_c').map((x) => x.tag)).toEqual(['读书', '项目/前端', 'a-b_c'])
  })
  it('不算标签', () => {
    expect(findTags('#123 a#b http://x.com/#frag # 标题 C#')).toEqual([])
  })
  it('位置', () => {
    const h = findTags('x #tag.')
    expect(h[0]).toEqual({ tag: 'tag', index: 2, length: 4 })
  })
})
