// 图谱的浏览器端兜底布局：服务器还没有接上公共引擎的力导向布局（/api/graph 回 laid_out: false）时用。
// 力导向（斥力用网格截断近似，复杂度近似线性），确定性初始位置（按 id 哈希），拖动过的节点固定。
import type { GraphData } from '@/api/notes'

function hash(s: string) {
  let h = 2166136261
  for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619) }
  return (h >>> 0) / 4294967296
}

export function layoutGraph(g: GraphData, pinned?: Record<string, [number, number]>) {
  const n = g.nodes.length
  if (!n) return
  const idx = new Map(g.nodes.map((x, i) => [x.id, i]))
  const xs = new Float64Array(n)
  const ys = new Float64Array(n)
  const fixed = new Uint8Array(n)
  const R = Math.sqrt(n) * 40
  g.nodes.forEach((nd, i) => {
    const p = pinned?.[nd.id]
    if (p) { xs[i] = p[0]; ys[i] = p[1]; fixed[i] = 1; return }
    const a = hash(nd.id) * Math.PI * 2
    const r = Math.sqrt(hash(nd.id + '#')) * R
    xs[i] = Math.cos(a) * r
    ys[i] = Math.sin(a) * r
  })
  const edges = g.edges.map((e) => [idx.get(e.a), idx.get(e.b)]).filter((e): e is [number, number] => e[0] !== undefined && e[1] !== undefined)
  const k = 60 // 理想边长
  const cut = k * 3
  const iters = n > 1500 ? 60 : n > 500 ? 120 : 220
  const dx = new Float64Array(n)
  const dy = new Float64Array(n)
  let temp = R / 4
  for (let it = 0; it < iters; it++) {
    dx.fill(0); dy.fill(0)
    // 斥力：只算同格与相邻格
    const grid = new Map<string, number[]>()
    for (let i = 0; i < n; i++) {
      const key = Math.floor(xs[i] / cut) + ',' + Math.floor(ys[i] / cut)
      let c = grid.get(key)
      if (!c) { c = []; grid.set(key, c) }
      c.push(i)
    }
    for (let i = 0; i < n; i++) {
      const gx = Math.floor(xs[i] / cut)
      const gy = Math.floor(ys[i] / cut)
      for (let ox = -1; ox <= 1; ox++) for (let oy = -1; oy <= 1; oy++) {
        const c = grid.get(gx + ox + ',' + (gy + oy))
        if (!c) continue
        for (const j of c) {
          if (j <= i) continue
          let ddx = xs[i] - xs[j]
          let ddy = ys[i] - ys[j]
          let d2 = ddx * ddx + ddy * ddy
          if (d2 < 0.01) { ddx = hash(i + ':' + j) - 0.5; ddy = hash(j + ':' + i) - 0.5; d2 = 0.01 }
          if (d2 > cut * cut) continue
          const f = (k * k) / d2
          dx[i] += ddx * f; dy[i] += ddy * f
          dx[j] -= ddx * f; dy[j] -= ddy * f
        }
      }
    }
    // 引力
    for (const [a, b] of edges) {
      const ddx = xs[a] - xs[b]
      const ddy = ys[a] - ys[b]
      const d = Math.sqrt(ddx * ddx + ddy * ddy) || 0.01
      const f = d / k
      dx[a] -= ddx * f; dy[a] -= ddy * f
      dx[b] += ddx * f; dy[b] += ddy * f
    }
    // 向心力，避免孤立点飘远
    for (let i = 0; i < n; i++) { dx[i] -= xs[i] * 0.02; dy[i] -= ys[i] * 0.02 }
    for (let i = 0; i < n; i++) {
      if (fixed[i]) continue
      const d = Math.sqrt(dx[i] * dx[i] + dy[i] * dy[i]) || 1
      const s = Math.min(d, temp) / d
      xs[i] += dx[i] * s
      ys[i] += dy[i] * s
    }
    temp = Math.max(1, temp * 0.96)
  }
  g.nodes.forEach((nd, i) => { nd.x = xs[i]; nd.y = ys[i] })
}
