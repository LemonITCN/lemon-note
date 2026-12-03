// moment 风格的日期格式化与解析（日记标题、模板变量用）：YYYY YY MM M DD D Do HH H hh h mm m ss s A a dddd ddd d MMMM MMM WW W Q X x，
// 方括号里的是原样文字，例如 YYYY-MM-DD [周]W。
import { i18n } from '@/i18n'

const TOKENS = /\[[^\]]*\]|YYYY|YY|MMMM|MMM|MM|M|DD|Do|D|dddd|ddd|d|HH|H|hh|h|mm|m|ss|s|A|a|WW|W|Q|X|x/g

const zhW = ['星期日', '星期一', '星期二', '星期三', '星期四', '星期五', '星期六']
const zhWs = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const enW = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const enM = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']

function isoWeek(d: Date) {
  const t = new Date(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()))
  const day = t.getUTCDay() || 7
  t.setUTCDate(t.getUTCDate() + 4 - day)
  const y0 = new Date(Date.UTC(t.getUTCFullYear(), 0, 1))
  return Math.ceil(((t.getTime() - y0.getTime()) / 86400000 + 1) / 7)
}

const pad = (n: number, w = 2) => String(n).padStart(w, '0')

export function formatDate(d: Date, fmt: string, locale = i18n.global.locale.value): string {
  const zh = locale !== 'en'
  return fmt.replace(TOKENS, (tk) => {
    if (tk.startsWith('[')) return tk.slice(1, -1)
    const h = d.getHours()
    switch (tk) {
      case 'YYYY': return String(d.getFullYear())
      case 'YY': return pad(d.getFullYear() % 100)
      case 'MMMM': return zh ? `${d.getMonth() + 1}月` : enM[d.getMonth()]
      case 'MMM': return zh ? `${d.getMonth() + 1}月` : enM[d.getMonth()].slice(0, 3)
      case 'MM': return pad(d.getMonth() + 1)
      case 'M': return String(d.getMonth() + 1)
      case 'DD': return pad(d.getDate())
      case 'Do': { const n = d.getDate(); return zh ? `${n}日` : n + (n % 100 >= 11 && n % 100 <= 13 ? 'th' : ['th', 'st', 'nd', 'rd'][n % 10] || 'th') }
      case 'D': return String(d.getDate())
      case 'dddd': return zh ? zhW[d.getDay()] : enW[d.getDay()]
      case 'ddd': return zh ? zhWs[d.getDay()] : enW[d.getDay()].slice(0, 3)
      case 'd': return String(d.getDay())
      case 'HH': return pad(h)
      case 'H': return String(h)
      case 'hh': return pad(h % 12 || 12)
      case 'h': return String(h % 12 || 12)
      case 'mm': return pad(d.getMinutes())
      case 'm': return String(d.getMinutes())
      case 'ss': return pad(d.getSeconds())
      case 's': return String(d.getSeconds())
      case 'A': return zh ? (h < 12 ? '上午' : '下午') : h < 12 ? 'AM' : 'PM'
      case 'a': return zh ? (h < 12 ? '上午' : '下午') : h < 12 ? 'am' : 'pm'
      case 'WW': return pad(isoWeek(d))
      case 'W': return String(isoWeek(d))
      case 'Q': return String(Math.floor(d.getMonth() / 3) + 1)
      case 'X': return String(Math.floor(d.getTime() / 1000))
      case 'x': return String(d.getTime())
    }
    return tk
  })
}

/** 按格式解析出日期（只认年月日，其余部分按格式匹配但忽略）；解析不了返回 null。 */
export function parseDate(text: string, fmt: string): Date | null {
  let re = '^'
  const groups: string[] = []
  let last = 0
  fmt.replace(TOKENS, (tk, off: number) => {
    re += esc(fmt.slice(last, off))
    last = off + tk.length
    if (tk.startsWith('[')) { re += esc(tk.slice(1, -1)); return tk }
    const g: Record<string, string> = { YYYY: '(\\d{4})', YY: '(\\d{2})', MM: '(\\d{2})', M: '(\\d{1,2})', DD: '(\\d{2})', D: '(\\d{1,2})', Do: '(\\d{1,2})(?:日|st|nd|rd|th)' }
    if (g[tk]) { re += g[tk]; groups.push(tk) } else re += '.+?'
    return tk
  })
  re += esc(fmt.slice(last)) + '$'
  const m = new RegExp(re).exec(text.trim())
  if (!m) return null
  let y = NaN, mo = 1, day = 1
  groups.forEach((g, i) => {
    const v = parseInt(m[i + 1], 10)
    if (g === 'YYYY') y = v
    else if (g === 'YY') y = 2000 + v
    else if (g === 'MM' || g === 'M') mo = v
    else day = v
  })
  if (!Number.isFinite(y) || mo < 1 || mo > 12 || day < 1 || day > 31) return null
  const d = new Date(y, mo - 1, day)
  return d.getMonth() === mo - 1 ? d : null
}

function esc(s: string) { return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') }

/** 替换模板变量：{{title}} {{date}} {{time}} {{date:格式}} {{time:格式}}。 */
export function fillTemplate(text: string, vars: { title: string; dateFormat: string; timeFormat: string; now?: Date }): string {
  const now = vars.now || new Date()
  return text.replace(/\{\{\s*(title|date|time)(?::([^}]*))?\s*\}\}/g, (_m, k: string, f?: string) => {
    if (k === 'title') return vars.title
    if (k === 'date') return formatDate(now, f?.trim() || vars.dateFormat)
    return formatDate(now, f?.trim() || vars.timeFormat)
  })
}
