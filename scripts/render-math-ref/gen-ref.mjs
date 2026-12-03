// 生成公式排版对比参考数据：对 cases.mjs 里每条公式，用 KaTeX 构建 HTML 树，
// 取根节点（katex-html）的 height、depth（em），并按 katex.css 的规则模拟行内排版求宽度（em）。
// 不用浏览器：宽度模拟只依赖 KaTeX 树上的类名、内联样式和字形度量（与浏览器渲染的差别只在像素级的细节，
// 例如 1px 的竖线最小宽度、vlist 的 2px 支柱，这些按 0 处理，Go 端同样处理）。
//
// 用法：node gen-ref.mjs            生成 ../../lemon-note-service/internal/render/tex/testdata/katex_ref.json
//       node gen-ref.mjs --dump 'x^2' [--display]   打印 KaTeX 树（调试 Go 移植用）

import fs from "node:fs";
import path from "node:path";
import {fileURLToPath} from "node:url";
import katex from "katex";
import {cases, displayOnly} from "./cases.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const require0 = (p) => path.join(here, "node_modules", "katex", p);

// 字形度量（KaTeX 源码里的 fontMetricsData.js，与 Go 端生成数据同源）
const metricsSrc = fs.readFileSync(require0("src/fontMetricsData.js"), "utf8");
const fontMetrics = new Function(metricsSrc.replace(/^[\s\S]*?export default/, "return "))();

const {SymbolNode, SvgNode, PathNode, LineNode} = katex.__domTree;

// 与 katex.css 的 .sizing.reset-sizeA.sizeB 一致
const sizeMult = [0.5, 0.6, 0.7, 0.8, 0.9, 1.0, 1.2, 1.44, 1.728, 2.074, 2.488];

function sizingFactor(classes) {
  if (!classes.includes("sizing") && !classes.includes("fontsize-ensurer")) {
    return 1;
  }
  let from = 0;
  let to = 0;
  for (const c of classes) {
    let m = /^reset-size(\d+)$/.exec(c);
    if (m) from = +m[1];
    m = /^size(\d+)$/.exec(c);
    if (m) to = +m[1];
  }
  if (!from || !to) return 1;
  return sizeMult[to - 1] / sizeMult[from - 1];
}

function em(v) {
  if (v == null) return null;
  const m = /^(-?[\d.]+)em$/.exec(String(v).trim());
  return m ? parseFloat(m[1]) : null;
}

// 字体按 katex.css 的规则层叠（只管 font-family / font-weight / font-style）。
// 规则按样式表顺序；specificity 更高的复合选择器放在后面单独处理。
const simpleRules = [
  [["textbf"], {weight: "bold"}],
  [["textit"], {style: "italic"}],
  [["textrm"], {family: "Main"}],
  [["textsf"], {family: "SansSerif"}],
  [["texttt"], {family: "Typewriter"}],
  [["mathnormal"], {family: "Math", style: "italic"}],
  [["mathit"], {family: "Main", style: "italic"}],
  [["mathrm"], {style: "normal"}],
  [["mathbf"], {family: "Main", weight: "bold"}],
  [["boldsymbol"], {family: "Math", style: "italic", weight: "bold"}],
  [["amsrm", "mathbb", "textbb"], {family: "AMS"}],
  [["mathcal"], {family: "Caligraphic"}],
  [["mathfrak", "textfrak"], {family: "Fraktur"}],
  [["mathboldfrak", "textboldfrak"], {family: "Fraktur", weight: "bold"}],
  [["mathtt"], {family: "Typewriter"}],
  [["mathscr", "textscr"], {family: "Script"}],
  [["mathsf", "textsf"], {family: "SansSerif"}],
  [["mathboldsf", "textboldsf"], {family: "SansSerif", weight: "bold"}],
  [["mathitsf", "mathsfit", "textitsf"], {family: "SansSerif", style: "italic"}],
  [["mainrm"], {family: "Main", style: "normal"}],
];

function cascadeFont(parent, classes, parentClasses) {
  const st = {...parent};
  for (const [sel, decl] of simpleRules) {
    if (sel.some((c) => classes.includes(c))) Object.assign(st, decl);
  }
  // .delimsizing.sizeN、.op-symbol.small-op / .large-op（3 个类）
  if (classes.includes("delimsizing")) {
    for (const n of [1, 2, 3, 4]) {
      if (classes.includes("size" + n)) st.family = "Size" + n;
    }
    if (classes.includes("mult")) st.inMult = true;
  }
  if (classes.includes("op-symbol")) {
    if (classes.includes("small-op")) st.family = "Size1";
    if (classes.includes("large-op")) st.family = "Size2";
  }
  // .delimsizing.mult .delim-sizeN > span
  if (parent.inMult && parentClasses) {
    if (parentClasses.includes("delim-size1")) st.family = "Size1";
    if (parentClasses.includes("delim-size4")) st.family = "Size4";
  }
  return st;
}

function fontName(st) {
  let v = "Regular";
  if (st.weight === "bold" && st.style === "italic") v = "BoldItalic";
  else if (st.weight === "bold") v = "Bold";
  else if (st.style === "italic") v = "Italic";
  const name = st.family + "-" + v;
  if (fontMetrics[name]) return name;
  // 没有这种字形变体时浏览器用最接近的字面；KaTeX 的类名组合不会走到这里，留个兜底
  for (const alt of ["Italic", "Regular", "Bold"]) {
    if (fontMetrics[st.family + "-" + alt]) return st.family + "-" + alt;
  }
  return "Main-Regular";
}

// 与 Go 端 scene.IsWide 同一范围（中日韩等宽字符按 1em）
function isWide(cp) {
  return (cp >= 0x1100 && cp <= 0x115f) || (cp >= 0x2e80 && cp <= 0xa4cf) ||
    (cp >= 0xac00 && cp <= 0xd7a3) || (cp >= 0xf900 && cp <= 0xfaff) ||
    (cp >= 0xfe30 && cp <= 0xfe4f) || (cp >= 0xff00 && cp <= 0xff60) ||
    (cp >= 0xffe0 && cp <= 0xffe6) || (cp >= 0x20000 && cp <= 0x3fffd);
}

let warnings = [];

// 浏览器按字体文件（TTF 的 hmtx）里的前进宽度摆字，不用 KaTeX 度量表的 width；两者在少数字形上不同
// （例如 Size2 的 ∬ ∭、° 等），所以这里直接读字体文件。只解析用得到的表：head、hhea、hmtx、cmap（格式 4 / 12）。
const ttfCache = new Map();

function readTTF(font) {
  if (ttfCache.has(font)) return ttfCache.get(font);
  let info = null;
  const file = require0(path.join("dist", "fonts", "KaTeX_" + font + ".ttf"));
  if (fs.existsSync(file)) {
    const b = fs.readFileSync(file);
    const tables = {};
    const n = b.readUInt16BE(4);
    for (let i = 0; i < n; i++) {
      const o = 12 + 16 * i;
      tables[b.toString("latin1", o, o + 4)] = b.readUInt32BE(o + 8);
    }
    const upem = b.readUInt16BE(tables.head + 18);
    const numH = b.readUInt16BE(tables.hhea + 34);
    const cmap = new Map();
    const nsub = b.readUInt16BE(tables.cmap + 2);
    for (let i = 0; i < nsub; i++) {
      const pid = b.readUInt16BE(tables.cmap + 4 + 8 * i);
      const st = tables.cmap + b.readUInt32BE(tables.cmap + 8 + 8 * i);
      const fmt = b.readUInt16BE(st);
      if (pid !== 3 && pid !== 0) continue;
      if (fmt === 4) {
        const seg = b.readUInt16BE(st + 6) / 2;
        const ends = st + 14;
        const starts = ends + 2 * seg + 2;
        const deltas = starts + 2 * seg;
        const ranges = deltas + 2 * seg;
        for (let s = 0; s < seg; s++) {
          const end = b.readUInt16BE(ends + 2 * s);
          const start = b.readUInt16BE(starts + 2 * s);
          const delta = b.readInt16BE(deltas + 2 * s);
          const ro = b.readUInt16BE(ranges + 2 * s);
          for (let c = start; c <= end && c !== 0xffff; c++) {
            let g;
            if (ro === 0) g = (c + delta) & 0xffff;
            else {
              g = b.readUInt16BE(ranges + 2 * s + ro + 2 * (c - start));
              if (g) g = (g + delta) & 0xffff;
            }
            if (g && !cmap.has(c)) cmap.set(c, g);
          }
        }
      } else if (fmt === 12) {
        const ng = b.readUInt32BE(st + 12);
        for (let k = 0; k < ng; k++) {
          const o = st + 16 + 12 * k;
          const s0 = b.readUInt32BE(o);
          const e0 = b.readUInt32BE(o + 4);
          const g0 = b.readUInt32BE(o + 8);
          for (let c = s0; c <= e0; c++) if (!cmap.has(c)) cmap.set(c, g0 + c - s0);
        }
      }
    }
    const advance = (cp) => {
      const g = cmap.get(cp);
      if (!g) return null;
      const gi = Math.min(g, numH - 1);
      return b.readUInt16BE(tables.hmtx + 4 * gi) / upem;
    };
    info = {advance};
  }
  ttfCache.set(font, info);
  return info;
}

function charWidth(ch, font) {
  const cp = ch.codePointAt(0);
  const m = fontMetrics[font] && fontMetrics[font][cp];
  if (m) {
    const t = readTTF(font);
    const a = t && t.advance(cp);
    // 字体单位取整带来的千分之 0.5 em 以内的差别忽略（与 Go 端 gen.go 的 advanceRows 同一阈值）
    return a == null || Math.abs(a - m[4]) <= 0.0005 ? m[4] : a;
  }
  if (isWide(cp)) return 1.0;
  warnings.push(`没有度量：${JSON.stringify(ch)} (${cp}) in ${font}`);
  return 0.6;
}

function symbolWidth(node, font) {
  let w = 0;
  for (const ch of node.text) w += charWidth(ch, font);
  return w;
}

const classPad = {
  "boxpad": 0.3 * 2,
  "x-arrow-pad": 0.5 * 2,
  "cd-arrow-pad": 0.55556 + 0.27778,
  "cancel-pad": 0.2 * 2,
  "anglpad": 0.03889 * 2,
};

function isSpanLike(node) {
  return node && Array.isArray(node.children) && !(node instanceof SvgNode);
}

// w 返回节点占的宽度（根 em）。fs 是当前字号（相对根），font 是层叠到父元素的字体状态。
function w(node, fs, font, parentClasses) {
  if (node instanceof SymbolNode) {
    const classes = node.classes || [];
    const st = cascadeFont(font, classes, parentClasses);
    const fn = fontName(st);
    let width = symbolWidth(node, fn);
    const fm = node.text.length === 1 && fontMetrics[fn][node.text.codePointAt(0)];
    if (fm && Math.abs(fm[4] - node.width) > 1e-9) {
      warnings.push(`字体层叠结果与 KaTeX 不一致：${node.text} ${fn} ${fm[4]} vs ${node.width}`);
    }
    if (node.italic > 0) width += node.italic;
    const sty = node.style || {};
    width += (em(sty.marginLeft) || 0) + (em(sty.marginRight) || 0);
    // \tiny、\Huge 等字号命令把 sizing 类直接加在符号上
    return width * fs * sizingFactor(classes);
  }
  if (node instanceof SvgNode || node instanceof PathNode || node instanceof LineNode) {
    return 0;
  }
  if (!isSpanLike(node)) {
    return 0;
  }
  const classes = node.classes || [];
  const f = fs * sizingFactor(classes);
  const st = cascadeFont(font, classes, parentClasses);
  const sty = node.style || {};
  const has = (c) => classes.includes(c);
  let content = 0;
  if (has("vlist-t")) {
    for (const row of node.children) content = Math.max(content, w(row, f, st, classes));
  } else if (has("vlist")) {
    for (const wrap of node.children) {
      const ws = wrap.style || {};
      const wst = cascadeFont(st, wrap.classes || [], classes);
      let x = (em(ws.marginLeft) || 0) * f + (em(ws.marginRight) || 0) * f;
      for (const c of wrap.children) x += w(c, f, wst, wrap.classes || []);
      content = Math.max(content, x);
    }
  } else if (has("vlist-s") || has("pstrut") || has("strut")) {
    content = 0;
  } else {
    for (const c of node.children) content += w(c, f, st, classes);
  }
  if ((has("accent-body") && !has("accent-full")) || has("llap") || has("rlap") || has("clap") || has("thinbox")) {
    content = 0;
  }
  if (has("nulldelimiter")) content = 0.12 * f;
  const ew = em(sty.width);
  if (ew != null) content = ew * f;
  const mw = em(sty.minWidth);
  if (mw != null) content = Math.max(content, mw * f);
  let extra = 0;
  extra += (em(sty.paddingLeft) || 0) + (em(sty.paddingRight) || 0);
  for (const c of classes) if (classPad[c]) extra += classPad[c];
  // 边框：\rule 用右边框画宽度；\fbox 的框线在 vlist 里是 100% 宽的块，不影响内容宽度
  if (has("rule")) extra += em(sty.borderRightWidth) || 0;
  // 外边距
  extra += (em(sty.marginLeft) || 0) + (em(sty.marginRight) || 0);
  if (has("root")) extra += 0.2777777778 - 0.5555555556;
  if (has("cancel-lap")) extra += -0.4;
  return content + extra * f;
}

function findHTML(node) {
  if (!node) return null;
  if ((node.classes || []).includes("katex-html")) return node;
  for (const c of node.children || []) {
    const r = findHTML(c);
    if (r) return r;
  }
  return null;
}

const rootFont = {family: "Main", weight: "normal", style: "normal"};

function measure(latex, display) {
  const tree = katex.__renderToHTMLTree(latex, {displayMode: display, throwOnError: true, strict: false});
  const html = findHTML(tree);
  const width = w(html, 1, rootFont, []);
  return {width, height: html.height, depth: html.depth, html};
}

function dump(node, indent = "") {
  if (node instanceof SymbolNode) {
    console.log(`${indent}sym ${JSON.stringify(node.text)} [${node.classes.join(" ")}] h=${node.height} d=${node.depth} i=${node.italic} w=${node.width} ${JSON.stringify(node.style)}`);
    return;
  }
  if (node instanceof SvgNode) {
    console.log(`${indent}svg ${JSON.stringify(node.attributes)}`);
    return;
  }
  if (!isSpanLike(node)) {
    console.log(`${indent}${node.constructor.name}`);
    return;
  }
  console.log(`${indent}span [${(node.classes || []).join(" ")}] h=${node.height} d=${node.depth} m=${node.maxFontSize} ${JSON.stringify(node.style || {})}`);
  for (const c of node.children) dump(c, indent + "  ");
}

const r5 = (v) => Math.round(v * 1e5) / 1e5;

const args = process.argv.slice(2);
if (args[0] === "--dump") {
  const display = args.includes("--display");
  const m = measure(args[1], display);
  dump(m.html);
  console.log(`width=${r5(m.width)} height=${r5(m.height)} depth=${r5(m.depth)}`);
  if (warnings.length) console.log(warnings.join("\n"));
} else {
  const out = [];
  const add = (latex, display) => {
    const m = measure(latex, display);
    out.push({latex, display, width: r5(m.width), height: r5(m.height), depth: r5(m.depth)});
  };
  for (const c of cases) {
    add(c, false);
    add(c, true);
  }
  for (const c of displayOnly) add(c, true);
  const file = path.join(here, "..", "..", "lemon-note-service", "internal", "render", "tex", "testdata", "katex_ref.json");
  fs.mkdirSync(path.dirname(file), {recursive: true});
  fs.writeFileSync(file, JSON.stringify(out, null, 1) + "\n");
  console.log(`${out.length} 条参考数据写入 ${file}`);
  if (warnings.length) console.log([...new Set(warnings)].join("\n"));
}
