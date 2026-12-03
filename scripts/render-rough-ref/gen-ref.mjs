// 生成白板手绘风的参考数据：
//   - lemon-note-service/internal/render/rough/testdata/rough-ref.json：roughjs 原版生成器的命令（逐点比对 Go 移植）
//   - lemon-note-service/internal/render/whiteboard/testdata/freehand-ref.json：perfect-freehand 原版的笔迹轮廓点
// 用法：npm install --registry=https://registry.npmmirror.com && node gen-ref.mjs
import { writeFileSync, mkdirSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { register } from 'node:module'
import { getStroke } from 'perfect-freehand'

register('./resolve-js.mjs', import.meta.url)
const { RoughGenerator } = await import('roughjs/bin/generator.js')
const { Random } = await import('roughjs/bin/math.js')

const here = dirname(fileURLToPath(import.meta.url))
const svc = join(here, '../../lemon-note-service/internal/render')

// dots 填充原版用 Math.random 抖动圆点；Go 移植改用同一个种子的随机数。这里让 Math.random 取「最近一次用过的
// roughjs 随机数对象」的下一个数，两边的取数顺序就完全一样了。
let lastRandom = null
const next = Random.prototype.next
Random.prototype.next = function () { lastRandom = this; return next.call(this) }
Math.random = () => { if (!lastRandom) throw new Error('Math.random 在随机数初始化之前被调用'); return lastRandom.next() }

const gen = new RoughGenerator()
const round = (v) => Math.round(v * 1e4) / 1e4

// Excalidraw 的 generateRoughOptions 常见取值
const exc = { seed: 1968410350, strokeWidth: 2, fillWeight: 1, hachureGap: 8, roughness: 1, stroke: '#1e1e1e', preserveVertices: true }
const excRound = { ...exc, preserveVertices: true }
const rrect = (w, h, r) => `M ${r} 0 L ${w - r} 0 Q ${w} 0, ${w} ${r} L ${w} ${h - r} Q ${w} ${h}, ${w - r} ${h} L ${r} ${h} Q 0 ${h}, 0 ${h - r} L 0 ${r} Q 0 0, ${r} 0`

const fills = ['hachure', 'solid', 'cross-hatch', 'zigzag', 'dots', 'dashed', 'zigzag-line']

const cases = [
  ['line-default', 'line', [10, 20, 180, 90], { seed: 1 }],
  ['line-rough2', 'line', [0, 0, 120, 40], { seed: 42, roughness: 2, bowing: 3 }],
  ['line-preserve', 'line', [5, 5, 300, 5], { seed: 7, preserveVertices: true }],
  ['line-long', 'line', [0, 0, 640, 300], { seed: 123456 }],
  ['line-single', 'line', [0, 0, 60, 60], { seed: 99, disableMultiStroke: true }],
  ['line-short', 'line', [0, 0, 6, 3], { seed: 5 }],
  ['line-bigseed', 'line', [0, 0, 100, 0], { seed: 2147483000 }],
  ['linear-path', 'linearPath', [[[0, 0], [50, 80], [120, 20], [200, 100]]], { seed: 3 }],
  ['linear-path-two', 'linearPath', [[[0, 0], [80, 30]]], { seed: 4 }],
  ['polygon-plain', 'polygon', [[[0, 0], [100, 10], [80, 90], [10, 70]]], { seed: 11 }],
  ['rect-plain', 'rectangle', [0, 0, 160, 90], { seed: 21 }],
  ['rect-r0', 'rectangle', [0, 0, 160, 90], { seed: 21, roughness: 0 }],
  ['rect-r2', 'rectangle', [0, 0, 160, 90], { seed: 21, roughness: 2 }],
  ['rect-exc', 'rectangle', [0, 0, 200, 120], { ...exc }],
  ['rect-dashed', 'rectangle', [0, 0, 200, 120], { ...exc, strokeLineDash: [8, 10], disableMultiStroke: true, strokeWidth: 2.5 }],
  ['ellipse-plain', 'ellipse', [80, 50, 160, 100], { seed: 31 }],
  ['ellipse-r0', 'ellipse', [80, 50, 160, 100], { seed: 31, roughness: 0 }],
  ['ellipse-exc', 'ellipse', [100, 60, 200, 120], { ...exc, curveFitting: 1 }],
  ['ellipse-small', 'ellipse', [5, 5, 10, 10], { seed: 8, roughness: 0.5 }],
  ['circle', 'circle', [50, 50, 80], { seed: 32 }],
  ['arc-open', 'arc', [100, 100, 150, 100, 0.3, 2.6, false], { seed: 41 }],
  ['arc-closed', 'arc', [100, 100, 150, 100, -0.5, 1.8, true], { seed: 42, fill: '#ffc9c9', fillStyle: 'solid' }],
  ['arc-closed-hachure', 'arc', [100, 100, 150, 150, 0, 3.5, true], { seed: 43, fill: '#a5d8ff' }],
  ['curve-3', 'curve', [[[0, 0], [60, 80], [140, 10]]], { seed: 51 }],
  ['curve-5', 'curve', [[[0, 0], [40, 60], [100, 30], [160, 90], [220, 0]]], { seed: 52 }],
  ['curve-r0', 'curve', [[[0, 0], [40, 60], [100, 30], [160, 90]]], { seed: 53, roughness: 0 }],
  ['curve-solid', 'curve', [[[0, 0], [100, 20], [120, 100], [20, 110], [0, 0]]], { ...exc, fill: '#b2f2bb', fillStyle: 'solid' }],
  ['curve-hachure', 'curve', [[[0, 0], [100, 20], [120, 100], [20, 110], [0, 0]]], { ...exc, fill: '#b2f2bb', fillStyle: 'hachure' }],
  ['curve-hachure-3', 'curve', [[[0, 0], [100, 20], [50, 100]]], { seed: 54, fill: '#b2f2bb' }],
  ['path-rrect', 'path', [rrect(200, 120, 30)], { ...excRound }],
  ['path-rrect-solid', 'path', [rrect(200, 120, 30)], { ...excRound, fill: '#ffec99', fillStyle: 'solid' }],
  ['path-rrect-hachure', 'path', [rrect(200, 120, 30)], { ...excRound, fill: '#ffec99', fillStyle: 'hachure' }],
  ['path-diamond', 'path', [`M 54 7.5 L 93 52.5
            C 101 61, 101 61, 93 69.5
            L 54 112.5
            C 51 121, 51 121, 46 112.5
            L 7 69.5
            C -1 61, -1 61, 7 52.5
            L 46 7.5
            C 51 -1, 51 -1, 54 7.5`], { ...excRound, fill: '#d0bfff', fillStyle: 'cross-hatch' }],
  ['path-arc', 'path', ['M 10 80 A 45 45 0 0 0 125 125 L 125 80 Z'], { seed: 61, fill: '#ccc', fillStyle: 'solid' }],
  ['path-arc-large', 'path', ['M 50 50 a 40 25 30 1 1 60 20'], { seed: 62 }],
  ['path-relative', 'path', ['m 10 10 h 50 v 30 l -20 20 c 0 10 10 20 20 20 s 20 -10 30 0 q 10 20 20 0 t 20 0 z'], { seed: 63, fill: '#eee' }],
  ['path-multi-solid', 'path', ['M0 0 L100 0 L100 100 L0 100 Z M30 30 L70 30 L70 70 L30 70 Z'], { seed: 64, fill: '#999', fillStyle: 'solid' }],
  ['path-simplify', 'path', ['M 0 0 C 30 80, 70 80, 100 0 S 170 -80, 200 0'], { seed: 65, simplification: 0.5 }],
  ['path-elbow', 'path', ['M 0 0 L 84 0 Q 100 0, 100 16 L 100 104 Q 100 120, 116 120 L 200 120'], { ...excRound }],
  ['path-implicit-m', 'path', ['L 10 10 L 50 20'], { seed: 66 }],
]
for (const f of fills) {
  cases.push(['rect-' + f, 'rectangle', [0, 0, 180, 110], { ...exc, fill: '#a5d8ff', fillStyle: f }])
  cases.push(['ellipse-' + f, 'ellipse', [90, 55, 180, 110], { ...exc, fill: '#ffc9c9', fillStyle: f, curveFitting: 1 }])
  cases.push(['polygon-' + f, 'polygon', [[[0, 0], [120, 30], [90, 130], [-10, 90]]], { seed: 71, fill: '#ffd8a8', fillStyle: f, hachureAngle: 30, hachureGap: 6 }])
}
cases.push(['rect-zigzag-offset', 'rectangle', [0, 0, 150, 100], { seed: 81, fill: '#eee', fillStyle: 'zigzag-line', zigzagOffset: 3, hachureGap: 10 }])
cases.push(['rect-dashed-gap', 'rectangle', [0, 0, 150, 100], { seed: 82, fill: '#eee', fillStyle: 'dashed', dashOffset: 5, dashGap: 3 }])
cases.push(['rect-fill-single', 'rectangle', [0, 0, 150, 100], { seed: 83, fill: '#eee', disableMultiStrokeFill: true, roughness: 0.5 }])

const out = []
for (const [name, method, args, options] of cases) {
  lastRandom = null
  // 原版会就地旋转多边形的点再转回来（留下浮点误差），这里传副本，输出原始参数
  const d = gen[method](...structuredClone(args), options)
  out.push({
    name, method, args, options,
    shape: d.shape,
    sets: d.sets.map((s) => ({ type: s.type, ops: s.ops.map((op) => [op.op, ...op.data.map(round)]) })),
  })
}
mkdirSync(join(svc, 'rough/testdata'), { recursive: true })
writeFileSync(join(svc, 'rough/testdata/rough-ref.json'), JSON.stringify(out, null, 0).replace(/\},\{"name"/g, '},\n{"name"') + '\n')
console.log('rough：' + out.length + ' 条')

// perfect-freehand：Excalidraw 的 getFreeDrawSvgPath 用的参数
const wave = (n, amp, step) => Array.from({ length: n }, (_, i) => [i * step, Math.round(Math.sin(i / 3) * amp * 100) / 100])
const spiral = Array.from({ length: 60 }, (_, i) => { const a = i / 6; const r = 4 + i * 1.2; return [Math.round(r * Math.cos(a) * 100) / 100, Math.round(r * Math.sin(a) * 100) / 100] })
const fh = [
  ['wave-sim', wave(40, 20, 4), true, 2, false],
  ['wave-sim-last', wave(40, 20, 4), true, 2, true],
  ['spiral-sim', spiral, true, 1, true],
  ['single', [[0, 0]], true, 2, false],
  ['two', [[0, 0], [30, 10]], true, 4, true],
  ['pressure', wave(30, 15, 5).map(([x, y], i) => [x, y, 0.2 + (i % 10) / 12]), false, 2, true],
  ['corner', [[0, 0], [10, 0], [20, 0], [30, 0], [40, 0], [40, 10], [40, 20], [40, 30], [30, 30], [20, 30]], true, 2, true],
]
const fout = []
for (const [name, pts, sim, sw, last] of fh) {
  const opts = { simulatePressure: sim, size: sw * 4.25, thinning: 0.6, smoothing: 0.5, streamline: 0.5, easing: (t) => Math.sin((t * Math.PI) / 2), last }
  const input = sim ? pts : pts.map(([x, y, p]) => [x, y, p ?? 0.5])
  fout.push({ name, points: pts, simulatePressure: sim, strokeWidth: sw, last, outline: getStroke(input, opts).map(([x, y]) => [round(x), round(y)]) })
}
mkdirSync(join(svc, 'whiteboard/testdata'), { recursive: true })
writeFileSync(join(svc, 'whiteboard/testdata/freehand-ref.json'), JSON.stringify(fout) + '\n')
console.log('freehand：' + fout.length + ' 条')

// 三角函数：Go 里移植了 fdlibm 的 sin / cos / atan，这里记下 V8 的结果（逐位）供比对
{
  let s = 12345
  const r = () => { s = (s * 1103515245 + 12345) % 2147483648; return s / 2147483648 }
  const xs = []
  for (let i = 0; i < 2000; i++) xs.push((r() - 0.5) * (i < 1000 ? 8 : 200))
  for (const d of [49, -49, 139, -139, 120, -120, 30, -30, 90, -90, 180, 45, 135, -41, 1, 2, 3, 0.5, 20, 25]) xs.push((Math.PI / 180) * d)
  const rows = xs.map((x) => [x, Math.cos(x), Math.sin(x), Math.atan(x)])
  writeFileSync(join(svc, 'rough/testdata/trig-ref.json'), JSON.stringify(rows) + '\n')
  console.log('三角函数：' + rows.length + ' 个')
}
