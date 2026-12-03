<script setup lang="ts">
// 图谱画布（Canvas 2D）：照服务器 /api/graph 给出的布局结果画节点与连线；平移、缩放、悬停高亮邻居、点击打开、拖动节点。
import { ref, watch, onMounted, onBeforeUnmount, computed } from 'vue'
import type { GraphData, GraphNode } from '@/api/notes'
import { useUI } from '@/stores/ui'

const props = withDefaults(defineProps<{ data: GraphData | null; focus?: string; compact?: boolean; filter?: string }>(), { focus: '', compact: false, filter: '' })
const emit = defineEmits<{ open: [n: GraphNode, ev: MouseEvent]; pinned: [p: Record<string, [number, number]>] }>()
const ui = useUI()
const wrap = ref<HTMLDivElement>()
const canvas = ref<HTMLCanvasElement>()
const hover = ref<GraphNode | null>(null)
const view = { x: 0, y: 0, k: 1 }
let W = 0
let H = 0
let dpr = 1
let raf = 0
let ro: ResizeObserver | null = null
let colors: Record<string, string> = {}
/** 本地拖动过的节点位置 */
const moved = new Map<string, [number, number]>()
let fitted = false

const index = computed(() => {
  const nodes = new Map<string, GraphNode>()
  const nbr = new Map<string, Set<string>>()
  for (const n of props.data?.nodes || []) { nodes.set(n.id, n); nbr.set(n.id, new Set()) }
  for (const e of props.data?.edges || []) { nbr.get(e.a)?.add(e.b); nbr.get(e.b)?.add(e.a) }
  return { nodes, nbr }
})

const matchSet = computed(() => {
  const q = props.filter.trim().toLowerCase()
  if (!q) return null
  const s = new Set<string>()
  for (const n of props.data?.nodes || []) if (n.title.toLowerCase().includes(q)) s.add(n.id)
  return s
})

function readColors() {
  const cs = getComputedStyle(document.documentElement)
  const v = (k: string) => cs.getPropertyValue(k).trim()
  colors = { bg: v('--bg'), text: v('--text'), text2: v('--text-2'), text3: v('--text-3'), border: v('--border-strong'), accent: v('--accent'),
    tag: v('--c-green'), file: v('--c-orange'), page: v('--text-3'), font: v('--font-ui') }
}

function pos(n: GraphNode): [number, number] { return moved.get(n.id) || [n.x, n.y] }

function fit() {
  const ns = props.data?.nodes || []
  if (!ns.length || !W || !H) return
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity
  for (const n of ns) { const [x, y] = pos(n); x0 = Math.min(x0, x - n.r); y0 = Math.min(y0, y - n.r); x1 = Math.max(x1, x + n.r); y1 = Math.max(y1, y + n.r) }
  const pad = props.compact ? 24 : 60
  const k = Math.min((W - pad * 2) / Math.max(1, x1 - x0), (H - pad * 2) / Math.max(1, y1 - y0))
  view.k = Math.max(0.05, Math.min(props.compact ? 2.2 : 3, k))
  view.x = W / 2 - ((x0 + x1) / 2) * view.k
  view.y = H / 2 - ((y0 + y1) / 2) * view.k
  fitted = true
}

function nodeColor(n: GraphNode): string {
  if (n.id === props.focus) return colors.accent
  if (n.color && /^#|^rgb/.test(n.color)) return n.color
  if (n.kind === 'tag') return colors.tag
  if (n.kind === 'file') return colors.file
  return colors.page
}

function draw() {
  raf = 0
  const c = canvas.value
  if (!c) return
  const ctx = c.getContext('2d')
  if (!ctx) return
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, W, H)
  const data = props.data
  if (!data) return
  const { nodes, nbr } = index.value
  const hv = hover.value
  const hiSet = hv ? nbr.get(hv.id) : null
  const ms = matchSet.value
  const dim = (id: string) => (hv ? !(id === hv.id || hiSet?.has(id)) : ms ? !ms.has(id) : false)
  const sx = (x: number) => x * view.k + view.x
  const sy = (y: number) => y * view.k + view.y
  // 连线
  ctx.lineWidth = Math.max(0.5, Math.min(1.5, view.k))
  for (const e of data.edges) {
    const a = nodes.get(e.a)
    const b = nodes.get(e.b)
    if (!a || !b) continue
    const on = hv && (e.a === hv.id || e.b === hv.id)
    ctx.strokeStyle = on ? colors.accent : colors.border
    ctx.globalAlpha = on ? 0.9 : dim(e.a) && dim(e.b) ? 0.12 : hv || ms ? 0.25 : 0.6
    const [ax, ay] = pos(a)
    const [bx, by] = pos(b)
    ctx.beginPath()
    ctx.moveTo(sx(ax), sy(ay))
    ctx.lineTo(sx(bx), sy(by))
    ctx.stroke()
  }
  // 节点
  for (const n of data.nodes) {
    const [x, y] = pos(n)
    const r = Math.max(2, n.r * Math.sqrt(view.k))
    ctx.globalAlpha = dim(n.id) ? 0.2 : 1
    const col = n === hv ? colors.accent : nodeColor(n)
    ctx.beginPath()
    ctx.arc(sx(x), sy(y), r, 0, Math.PI * 2)
    if (n.kind === 'unresolved') {
      ctx.fillStyle = colors.bg
      ctx.fill()
      ctx.setLineDash([2, 2])
      ctx.strokeStyle = colors.text3
      ctx.lineWidth = 1
      ctx.stroke()
      ctx.setLineDash([])
    } else {
      ctx.fillStyle = col
      ctx.fill()
    }
  }
  // 标签：缩放够大或与悬停节点相邻时显示
  const fontSize = props.compact ? 10.5 : 12
  ctx.font = `${fontSize}px ${colors.font || 'sans-serif'}`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'top'
  const showAll = view.k > (props.compact ? 0.9 : 0.75)
  for (const n of data.nodes) {
    const isHi = hv && (n.id === hv.id || hiSet?.has(n.id))
    const isMatch = ms?.has(n.id)
    if (!showAll && !isHi && !isMatch && n.id !== props.focus) continue
    const [x, y] = pos(n)
    const r = Math.max(2, n.r * Math.sqrt(view.k))
    ctx.globalAlpha = dim(n.id) ? 0.15 : showAll || isHi || isMatch ? 1 : 0.8
    ctx.fillStyle = n.id === hv?.id ? colors.text : colors.text2
    const label = n.kind === 'tag' ? '#' + n.title : n.title || '—'
    ctx.fillText(label.length > 28 ? label.slice(0, 27) + '…' : label, sx(x), sy(y) + r + 3)
  }
  ctx.globalAlpha = 1
}

function redraw() { if (!raf) raf = requestAnimationFrame(draw) }

function resize() {
  const el = wrap.value
  const c = canvas.value
  if (!el || !c) return
  const r = el.getBoundingClientRect()
  W = Math.max(1, r.width)
  H = Math.max(1, r.height)
  dpr = window.devicePixelRatio || 1
  c.width = Math.round(W * dpr)
  c.height = Math.round(H * dpr)
  c.style.width = W + 'px'
  c.style.height = H + 'px'
  if (!fitted) fit()
  redraw()
}

function hit(px: number, py: number): GraphNode | null {
  let best: GraphNode | null = null
  let bd = Infinity
  for (const n of props.data?.nodes || []) {
    const [x, y] = pos(n)
    const dx = x * view.k + view.x - px
    const dy = y * view.k + view.y - py
    const d = Math.hypot(dx, dy)
    const r = Math.max(2, n.r * Math.sqrt(view.k)) + 5
    if (d < r && d < bd) { bd = d; best = n }
  }
  return best
}

// ---- 指针交互 ----
const pointers = new Map<number, { x: number; y: number }>()
let drag: { kind: 'pan' | 'node' | 'pinch'; node?: GraphNode; sx: number; sy: number; moved: boolean; vx: number; vy: number; dist?: number; k?: number } | null = null

function local(e: PointerEvent | WheelEvent | MouseEvent) {
  const r = canvas.value!.getBoundingClientRect()
  return { x: e.clientX - r.left, y: e.clientY - r.top }
}

function onDown(e: PointerEvent) {
  canvas.value?.setPointerCapture(e.pointerId)
  const p = local(e)
  pointers.set(e.pointerId, p)
  if (pointers.size === 2) {
    const [a, b] = [...pointers.values()]
    drag = { kind: 'pinch', sx: (a.x + b.x) / 2, sy: (a.y + b.y) / 2, moved: true, vx: view.x, vy: view.y, dist: Math.hypot(a.x - b.x, a.y - b.y), k: view.k }
    return
  }
  const n = hit(p.x, p.y)
  drag = n ? { kind: 'node', node: n, sx: p.x, sy: p.y, moved: false, vx: 0, vy: 0 } : { kind: 'pan', sx: p.x, sy: p.y, moved: false, vx: view.x, vy: view.y }
}

function onMove(e: PointerEvent) {
  const p = local(e)
  if (pointers.has(e.pointerId)) pointers.set(e.pointerId, p)
  if (!drag) {
    const n = hit(p.x, p.y)
    if (n !== hover.value) { hover.value = n; redraw() }
    if (canvas.value) canvas.value.style.cursor = n ? 'pointer' : 'grab'
    return
  }
  if (drag.kind === 'pinch' && pointers.size === 2) {
    const [a, b] = [...pointers.values()]
    const dist = Math.hypot(a.x - b.x, a.y - b.y)
    const k = Math.max(0.05, Math.min(8, drag.k! * dist / drag.dist!))
    const cx = (a.x + b.x) / 2
    const cy = (a.y + b.y) / 2
    view.x = cx - ((drag.sx - drag.vx) / drag.k!) * k
    view.y = cy - ((drag.sy - drag.vy) / drag.k!) * k
    view.k = k
    redraw()
    return
  }
  const dx = p.x - drag.sx
  const dy = p.y - drag.sy
  if (!drag.moved && Math.hypot(dx, dy) < 4) return
  drag.moved = true
  if (drag.kind === 'pan') { view.x = drag.vx + dx; view.y = drag.vy + dy; if (canvas.value) canvas.value.style.cursor = 'grabbing' }
  else if (drag.node) { moved.set(drag.node.id, [(p.x - view.x) / view.k, (p.y - view.y) / view.k]); hover.value = drag.node }
  redraw()
}

function onUp(e: PointerEvent) {
  pointers.delete(e.pointerId)
  const d = drag
  if (pointers.size) return
  drag = null
  if (!d) return
  if (d.kind === 'node' && d.node) {
    if (!d.moved) emit('open', d.node, e)
    else emit('pinned', Object.fromEntries(moved))
  }
}

function onWheel(e: WheelEvent) {
  e.preventDefault()
  const p = local(e)
  if (!e.ctrlKey && !e.metaKey && Math.abs(e.deltaX) > Math.abs(e.deltaY) * 0.5 && e.deltaMode === 0 && !Number.isInteger(e.deltaY)) {
    // 触控板双指平移
    view.x -= e.deltaX
    view.y -= e.deltaY
  } else {
    const f = Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0018))
    const k = Math.max(0.05, Math.min(8, view.k * f))
    view.x = p.x - ((p.x - view.x) / view.k) * k
    view.y = p.y - ((p.y - view.y) / view.k) * k
    view.k = k
  }
  redraw()
}

function onLeave() { if (!drag && hover.value) { hover.value = null; redraw() } }

watch(() => props.data, (d, old) => {
  // 换了数据：保留拖动过且仍存在的节点位置；第一次或节点集合变化很大时重新适配视口
  if (d) for (const id of [...moved.keys()]) if (!d.nodes.some((n) => n.id === id)) moved.delete(id)
  if (!old || !fitted || (d && old && Math.abs(d.nodes.length - old.nodes.length) > old.nodes.length * 0.3)) { fitted = false; fit() }
  hover.value = null
  redraw()
})
watch(() => [props.focus, props.filter], redraw)
watch(() => [ui.effectiveTheme, ui.appearance.accent], () => { readColors(); redraw() })

onMounted(() => {
  readColors()
  ro = new ResizeObserver(resize)
  if (wrap.value) ro.observe(wrap.value)
  resize()
})
onBeforeUnmount(() => {
  ro?.disconnect()
  cancelAnimationFrame(raf)
  moved.clear()
})

defineExpose({ fit: () => { fit(); redraw() }, resetMoved: () => { moved.clear(); redraw() }, zoom: (f: number) => { const k = Math.max(0.05, Math.min(8, view.k * f)); view.x = W / 2 - ((W / 2 - view.x) / view.k) * k; view.y = H / 2 - ((H / 2 - view.y) / view.k) * k; view.k = k; redraw() } })
</script>

<template>
  <div ref="wrap" class="gc">
    <canvas ref="canvas" @pointerdown="onDown" @pointermove="onMove" @pointerup="onUp" @pointercancel="onUp" @pointerleave="onLeave" @wheel="onWheel" />
    <div v-if="hover && !compact" class="tip">{{ hover.kind === 'tag' ? '#' + hover.title : hover.title }}</div>
  </div>
</template>

<style scoped>
.gc { position: relative; width: 100%; height: 100%; overflow: hidden; touch-action: none; }
canvas { display: block; cursor: grab; }
.tip { position: absolute; left: 12px; bottom: 12px; background: var(--bg-elev); box-shadow: var(--shadow-pop); border-radius: 6px; padding: 4px 10px; font-size: 12.5px; color: var(--text); pointer-events: none; max-width: 60%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
