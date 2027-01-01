'use strict';

// Drawing helpers for the kbridge diagrams: Excalidraw-like shapes, arrows, icons and text, written as SVG.

const W = 1600;
const H = 900;
// The white band kept around the drawing when the image is cropped to it.
const CROP_MARGIN = 14;
const SVGNS = 'http://www.w3.org/2000/svg';
const FONT = 'Excalifont';
const WHITE = '#ffffff';

// The palette is the one of the site (site/assets/css/main.css) and of the logo (site/static/kbridge.svg).
// One entry per colour: outline, flat fill, hachure lines, and text where it differs from the outline.
const HUE = {
  ink: { line: '#2b2836', soft: '#f5f4f9', hatch: '#d6d3e4' },
  violet: { line: '#8b5cf6', soft: '#f1ecff', hatch: '#c4b5fd', text: '#6d3fe0' },
  deep: { line: '#6d3fe0', soft: '#f1ecff', hatch: '#c4b5fd' },
  cyan: { line: '#0891b2', soft: '#e6f8fb', hatch: '#a5e4ee', text: '#0e7490' },
  green: { line: '#059669', soft: '#e7f7f0', hatch: '#a7e3cb' },
  amber: { line: '#b45309', soft: '#fdf3e3', hatch: '#f3cf9a' },
  red: { line: '#dc2626', soft: '#fef2f2', hatch: '#fca5a5' },
};

// One entry per role of a shape, so that a colour always means the same thing.
const ROLE = {
  k8s: { c: HUE.violet },
  kbridge: { c: HUE.deep, fill: 'hachure' },
  descriptor: { c: HUE.deep, fill: 'solid' },
  api: { c: HUE.cyan, fill: 'solid' },
  outside: { c: HUE.ink, fill: 'solid' },
  ok: { c: HUE.green, fill: 'solid' },
  attention: { c: HUE.amber, fill: 'solid' },
  bad: { c: HUE.red, fill: 'solid' },
};

const SIZE = { label: 28, small: 22 };
const LINE_HEIGHT = 1.25;
const ICON = 46;

let root;
let svg;
let rand;
let measureCtx;
let warnings;
let clipSeq;

/** Returns a deterministic random generator, so that a diagram renders the same way each time. */
function makeRng(seedText) {
  let seed = 2166136261;
  for (const ch of seedText) {
    seed = Math.imul(seed ^ ch.charCodeAt(0), 16777619);
  }
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** Returns a random offset between -amount and +amount. */
function jit(amount) {
  return (rand() * 2 - 1) * amount;
}

/** Records a layout problem, shown in red on the image and reported by the renderer. */
function warn(message) {
  warnings.push(message);
}

/** Sets the two text sizes of a diagram: labels, and small text (second lines, tags, arrow labels). */
function sizes(label, small) {
  SIZE.label = label;
  SIZE.small = small;
}

/** Returns n start positions that spread items of one size evenly between two bounds. */
function spread(from, to, n, size) {
  const gap = (to - from - n * size) / (n - 1);
  return Array.from({ length: n }, (_, i) => from + i * (size + gap));
}

/** Moves everything drawn after this call, to centre a diagram without changing its coordinates. */
function offset(dx, dy) {
  svg = el('g', { transform: `translate(${dx} ${dy})` }, root);
}

/** Creates an SVG element with its attributes and appends it to the drawing. */
function el(tag, attrs, parent) {
  const node = document.createElementNS(SVGNS, tag);
  for (const [key, value] of Object.entries(attrs)) {
    node.setAttribute(key, value);
  }
  (parent || svg).appendChild(node);
  return node;
}

/** Draws a stroked path with round caps. */
function strokePath(d, o = {}) {
  const attrs = {
    d,
    fill: 'none',
    stroke: o.color || HUE.ink.line,
    'stroke-width': o.width || 3,
    'stroke-linecap': 'round',
    'stroke-linejoin': 'round',
  };
  if (o.dashed) {
    attrs['stroke-dasharray'] = '12 11';
  }
  if (o.clip) {
    attrs['clip-path'] = `url(#${o.clip})`;
  }
  return el('path', attrs);
}

/** Returns one wobbly pass of a straight line, as a cubic curve that starts with a move. */
function linePass(x1, y1, x2, y2, off) {
  const len = Math.hypot(x2 - x1, y2 - y1);
  const o = Math.min(off, len / 10);
  const diverge = 0.2 + rand() * 0.2;
  const bow = Math.min(off / 200, 2.5 / (len || 1));
  const bowX = jit(bow * (y2 - y1));
  const bowY = jit(bow * (x1 - x2));
  const j = () => jit(o);
  const c1 = [bowX + x1 + (x2 - x1) * diverge + j(), bowY + y1 + (y2 - y1) * diverge + j()];
  const c2 = [bowX + x1 + 2 * (x2 - x1) * diverge + j(), bowY + y1 + 2 * (y2 - y1) * diverge + j()];
  return `M${x1 + j()} ${y1 + j()} C${c1[0]} ${c1[1]}, ${c2[0]} ${c2[1]}, ${x2 + j()} ${y2 + j()}`;
}

/** Draws a hand-drawn line: two passes when solid, one when dashed. */
function roughLine(x1, y1, x2, y2, o = {}) {
  const d = o.dashed
    ? linePass(x1, y1, x2, y2, 1.2)
    : linePass(x1, y1, x2, y2, 1.6) + linePass(x1, y1, x2, y2, 0.9);
  return strokePath(d, o);
}

/** Returns a side of a shape as a slightly bowed curve that continues the current path. */
function sideCurve(from, to, off) {
  const len = Math.hypot(to[0] - from[0], to[1] - from[1]);
  const bow = Math.min(off * 1.6, len / 60);
  const nx = -(to[1] - from[1]) / (len || 1);
  const ny = (to[0] - from[0]) / (len || 1);
  const b1 = jit(bow);
  const b2 = jit(bow);
  const c1 = [from[0] + (to[0] - from[0]) / 3 + nx * b1, from[1] + (to[1] - from[1]) / 3 + ny * b1];
  const c2 = [from[0] + ((to[0] - from[0]) * 2) / 3 + nx * b2, from[1] + ((to[1] - from[1]) * 2) / 3 + ny * b2];
  return `C${c1[0]} ${c1[1]}, ${c2[0]} ${c2[1]}, ${to[0]} ${to[1]}`;
}

/** Returns the exact outline of a rounded rectangle, used for fills and clips. */
function rrectClean(x, y, w, h, r) {
  return `M${x + r} ${y} H${x + w - r} Q${x + w} ${y} ${x + w} ${y + r} V${y + h - r} Q${x + w} ${y + h} ${x + w - r} ${y + h} H${x + r} Q${x} ${y + h} ${x} ${y + h - r} V${y + r} Q${x} ${y} ${x + r} ${y} Z`;
}

/** Returns the exact outline of a polygon, used for fills and clips. */
function polyClean(points) {
  return `M${points.map((p) => p.join(' ')).join(' L')} Z`;
}

/** Returns the exact outline of an ellipse, used for fills and clips. */
function ellipseClean(cx, cy, rx, ry) {
  return `M${cx - rx} ${cy} a${rx} ${ry} 0 1 0 ${rx * 2} 0 a${rx} ${ry} 0 1 0 ${-rx * 2} 0 Z`;
}

/** Returns one wobbly pass of a rounded rectangle outline. */
function rrectPass(x, y, w, h, r, off) {
  const j = (p) => [p[0] + jit(off), p[1] + jit(off)];
  const p = [
    [x + r, y], [x + w - r, y], [x + w, y + r], [x + w, y + h - r],
    [x + w - r, y + h], [x + r, y + h], [x, y + h - r], [x, y + r],
  ].map(j);
  const c = [[x + w, y], [x + w, y + h], [x, y + h], [x, y]].map(j);
  const end = j([x + r, y]);
  let d = `M${p[0][0]} ${p[0][1]} `;
  for (let i = 0; i < 4; i++) {
    const a = p[i * 2];
    const b = p[i * 2 + 1];
    const next = i === 3 ? end : p[i * 2 + 2];
    d += `${sideCurve(a, b, off)} Q${c[i][0]} ${c[i][1]} ${next[0]} ${next[1]} `;
  }
  return d;
}

/** Returns one wobbly pass of a closed polygon outline. */
function polyPass(points, off) {
  const p = points.map((q) => [q[0] + jit(off), q[1] + jit(off)]);
  let d = `M${p[0][0]} ${p[0][1]} `;
  for (let i = 0; i < p.length; i++) {
    const next = i === p.length - 1 ? [p[0][0] + jit(off), p[0][1] + jit(off)] : p[i + 1];
    d += `${sideCurve(p[i], next, off)} `;
  }
  return d;
}

/** Returns one wobbly pass of an ellipse outline, which overlaps itself a little at the end. */
function ellipsePass(cx, cy, rx, ry, off) {
  const steps = 14;
  const start = rand() * Math.PI * 2;
  const pts = [];
  for (let i = 0; i <= steps + 1; i++) {
    const a = start + (i / steps) * Math.PI * 2;
    pts.push([cx + Math.cos(a) * (rx + jit(off)), cy + Math.sin(a) * (ry + jit(off))]);
  }
  let d = `M${pts[0][0]} ${pts[0][1]} `;
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[Math.max(i - 1, 0)];
    const p1 = pts[i];
    const p2 = pts[i + 1];
    const p3 = pts[Math.min(i + 2, pts.length - 1)];
    d += `C${p1[0] + (p2[0] - p0[0]) / 6} ${p1[1] + (p2[1] - p0[1]) / 6}, ${p2[0] - (p3[0] - p1[0]) / 6} ${p2[1] - (p3[1] - p1[1]) / 6}, ${p2[0]} ${p2[1]} `;
  }
  return d;
}

/** Draws the outline of a shape in its colour: two passes when solid, one when dashed. */
function outline(pass, o = {}) {
  const d = o.dashed ? pass(1.0) : pass(1.6) + pass(0.9);
  return strokePath(d, { color: (o.c || HUE.ink).line, width: o.width, dashed: o.dashed });
}

/** Draws loose diagonal hachure lines, clipped to a shape. */
function hachure(cleanPath, n, color) {
  clipSeq += 1;
  const id = `clip${clipSeq}`;
  const clip = el('clipPath', { id });
  el('path', { d: cleanPath }, clip);
  const gap = 11;
  let d = '';
  for (let c = n.x - n.h; c < n.x + n.w; c += gap) {
    d += `M${c + jit(1.5)} ${n.y + n.h + jit(1.5)} L${c + n.h + jit(1.5)} ${n.y + jit(1.5)} `;
  }
  strokePath(d, { color, width: 2, clip: id });
}

/** Fills a shape as its style asks: white, a flat soft colour or hachure lines. */
function fillShape(cleanPath, n, o) {
  const c = o.c || HUE.ink;
  el('path', { d: cleanPath, fill: o.fill === 'solid' ? c.soft : WHITE });
  if (o.fill === 'hachure') {
    hachure(cleanPath, n, c.hatch);
  }
}

/** Returns the width of a text in pixels at a given font size. */
function textW(str, size) {
  measureCtx.font = `${size}px ${FONT}`;
  return measureCtx.measureText(str).width;
}

/** Splits a text into lines that fit a maximum width, breaking only at spaces. */
function wrap(str, size, maxW) {
  const lines = [];
  for (const raw of String(str).split('\n')) {
    let line = '';
    for (const word of raw.split(' ')) {
      const candidate = line ? `${line} ${word}` : word;
      if (line && maxW && textW(candidate, size) > maxW) {
        lines.push(line);
        line = word;
      } else {
        line = candidate;
      }
    }
    lines.push(line);
  }
  return lines;
}

/** Draws a text block centred vertically on y, and returns its size. A white plate keeps it readable on hachure. */
function txt(x, y, str, o = {}) {
  const size = o.size || SIZE.label;
  const lines = wrap(str, size, o.maxW);
  const step = size * LINE_HEIGHT;
  const attrs = {
    x,
    'font-family': FONT,
    'font-size': size,
    fill: o.color || HUE.ink.line,
    'text-anchor': o.anchor || 'middle',
    'dominant-baseline': 'central',
  };
  const width = Math.max(...lines.map((line) => textW(line, size)));
  if (o.halo) {
    const left = { start: x, middle: x - width / 2, end: x - width }[attrs['text-anchor']];
    el('rect', { x: left - 9, y: y - (lines.length * step) / 2 - 1, width: width + 18, height: lines.length * step + 2, rx: 9, fill: WHITE });
  }
  const node = el('text', attrs);
  lines.forEach((line, i) => {
    const span = el('tspan', { x, y: y - ((lines.length - 1) * step) / 2 + i * step }, node);
    span.textContent = line;
  });
  return { w: width, h: lines.length * step };
}

/** Returns the geometry of a shape, used to attach arrows to it. */
function geom(x, y, w, h) {
  return { x, y, w, h, cx: x + w / 2, cy: y + h / 2 };
}

/** Returns a point on a side of a shape ('l', 'r', 't', 'b'), at a fraction of that side. */
function anchor(n, side, frac = 0.5, gap = 8) {
  if (side === 'l') return [n.x - gap, n.y + n.h * frac];
  if (side === 'r') return [n.x + n.w + gap, n.y + n.h * frac];
  if (side === 't') return [n.x + n.w * frac, n.y - gap];
  if (side === 'b') return [n.x + n.w * frac, n.y + n.h + gap];
  throw new Error(`unknown side: ${side}`);
}

/** Draws an icon at a centre and a scale. The icon itself draws around the origin. */
function drawIcon(icon, cx, cy, c, scale = 1) {
  const saved = svg;
  svg = el('g', { transform: `translate(${cx} ${cy}) scale(${scale})` });
  icon(c);
  svg = saved;
}

/** Draws the content of a shape: an optional icon (above or left), its label, an optional small second line. */
function shapeLabel(n, label, o, maxW) {
  if (!label) return;
  const c = o.c || HUE.ink;
  const size = o.size || SIZE.label;
  const subSize = o.subSize || SIZE.small;
  const iconSize = ICON * (o.is || 1);
  const left = Boolean(o.icon) && o.iconAt === 'left';
  const room = left ? maxW - iconSize - 14 : maxW;
  const labelLines = wrap(label, size, room);
  const subLines = o.sub ? wrap(o.sub, subSize, room) : [];
  const labelH = labelLines.length * size * LINE_HEIGHT;
  const subH = subLines.length * subSize * LINE_HEIGHT;
  const widest = Math.max(...labelLines.map((line) => textW(line, size)), ...subLines.map((line) => textW(line, subSize)));
  const iconH = o.icon && !left ? iconSize + 8 : 0;
  const total = iconH + labelH + subH;
  const top = n.cy - total / 2;
  const groupLeft = n.cx - (iconSize + 14 + widest) / 2;
  const cx = left ? groupLeft + iconSize + 14 + widest / 2 : n.cx;
  if (o.icon) {
    const iconColour = { ...c, soft: o.fill === 'solid' ? WHITE : c.soft };
    const at = left ? [groupLeft + iconSize / 2, n.cy] : [n.cx, top + iconSize / 2];
    drawIcon(o.icon, at[0], at[1], iconColour, o.is || 1);
  }
  const style = { maxW: room, color: c.text || c.line, halo: o.fill === 'hachure' };
  txt(cx, top + iconH + labelH / 2, label, { ...style, size });
  if (o.sub) {
    txt(cx, top + iconH + labelH + subH / 2, o.sub, { ...style, size: subSize });
  }
  if (widest > room + 4 || total > n.h - 6) {
    warn(`"${label}" does not fit its shape`);
  }
}

/** Draws a rounded rectangle in its colour, with an optional icon and a centred label. */
function box(x, y, w, h, label, o = {}) {
  const n = geom(x, y, w, h);
  const r = Math.min(22, Math.min(w, h) * 0.25);
  fillShape(rrectClean(x, y, w, h, r), n, o);
  outline((off) => rrectPass(x, y, w, h, r, off), o);
  shapeLabel(n, label, o, w - 24);
  return n;
}

/** Draws an ellipse in its colour, with a centred label. */
function ellipse(x, y, w, h, label, o = {}) {
  const n = geom(x, y, w, h);
  fillShape(ellipseClean(n.cx, n.cy, w / 2, h / 2), n, o);
  outline((off) => ellipsePass(n.cx, n.cy, w / 2, h / 2, off), o);
  shapeLabel(n, label, o, w * 0.74);
  return n;
}

/** Draws a diamond in its colour, with a centred label. */
function diamond(x, y, w, h, label, o = {}) {
  const n = geom(x, y, w, h);
  const pts = [[n.cx, y], [x + w, n.cy], [n.cx, y + h], [x, n.cy]];
  fillShape(polyClean(pts), n, o);
  outline((off) => polyPass(pts, off), o);
  shapeLabel(n, label, o, w * 0.66);
  return n;
}

/** Draws a zone: an outline in its colour (dashed unless solid), an optional fill, and a title. */
function zone(x, y, w, h, title, o = {}) {
  const n = geom(x, y, w, h);
  const c = o.c || HUE.violet;
  const r = 26;
  const clean = rrectClean(x, y, w, h, r);
  if (o.fill === 'solid') {
    el('path', { d: clean, fill: c.soft });
  }
  if (o.fill === 'hachure') {
    hachure(clean, n, '#e6deff');
  }
  outline((off) => rrectPass(x, y, w, h, r, off), { c, dashed: !o.solid });
  if (title) {
    const style = { size: o.size || SIZE.label, color: c.text || c.line, halo: o.fill === 'hachure' };
    const at = {
      left: [x + 24, y + 32, 'start'],
      right: [x + w - 24, y + 32, 'end'],
      center: [n.cx, y + 32, 'middle'],
      middle: [n.cx, n.cy, 'middle'],
    }[o.titleAt || 'left'];
    txt(at[0], at[1], title, { ...style, anchor: at[2] });
  }
  return n;
}

/** Draws a small tag sized to its text, centred on a point. */
function tag(cx, cy, label, o = {}) {
  const c = o.c || HUE.ink;
  const size = o.size || SIZE.small;
  const w = textW(label, size) + 34;
  const h = size + 20;
  const n = box(cx - w / 2, cy - h / 2, w, h, '', { ...o, width: 2 });
  txt(cx, cy, label, { size, color: c.text || c.line });
  return n;
}

/** Draws an open arrowhead at a point, for a line that arrives from another point. */
function arrowHead(tip, from, o) {
  const angle = Math.atan2(tip[1] - from[1], tip[0] - from[0]);
  const len = o.len || 18;
  for (const turn of [-0.46, 0.46]) {
    const bx = tip[0] - len * Math.cos(angle + turn);
    const by = tip[1] - len * Math.sin(angle + turn);
    strokePath(linePass(bx, by, tip[0], tip[1], 0.8) + linePass(bx, by, tip[0], tip[1], 0.5), { color: o.color, width: o.width });
  }
}

/** Draws the end of a blocked arrow: a cross on the line, then a short bar across it. */
function blockedEnd(tip, from, o) {
  const angle = Math.atan2(tip[1] - from[1], tip[0] - from[0]);
  const nx = -Math.sin(angle);
  const ny = Math.cos(angle);
  const style = { color: o.color, width: 3.5 };
  roughLine(tip[0] + nx * 16, tip[1] + ny * 16, tip[0] - nx * 16, tip[1] - ny * 16, style);
  const cx = tip[0] - Math.cos(angle) * 22;
  const cy = tip[1] - Math.sin(angle) * 22;
  for (const turn of [Math.PI / 4, -Math.PI / 4]) {
    const dx = Math.cos(angle + turn) * 10;
    const dy = Math.sin(angle + turn) * 10;
    roughLine(cx - dx, cy - dy, cx + dx, cy + dy, style);
  }
}

/** Places the label of an arrow next to its longest segment, never on the line, in the colour of the arrow. */
function arrowLabel(points, o, color) {
  let best = 0;
  for (let i = 1; i < points.length - 1; i++) {
    const cur = Math.hypot(points[i + 1][0] - points[i][0], points[i + 1][1] - points[i][1]);
    const top = Math.hypot(points[best + 1][0] - points[best][0], points[best + 1][1] - points[best][1]);
    if (cur > top) best = i;
  }
  const [a, b] = [points[best], points[best + 1]];
  const t = o.lt === undefined ? 0.5 : o.lt;
  const mx = a[0] + (b[0] - a[0]) * t;
  const my = a[1] + (b[1] - a[1]) * t;
  const size = o.lsize || SIZE.small;
  const lines = wrap(o.label, size, o.lmaxW).length;
  const away = size * 1.05 + ((lines - 1) * size * LINE_HEIGHT) / 2;
  const vertical = Math.abs(b[0] - a[0]) < Math.abs(b[1] - a[1]) * 0.5;
  let pos = { x: mx, y: my + (o.lbelow ? away : -away), anchor: 'middle' };
  if (vertical) {
    pos = o.lleft ? { x: mx - 16, y: my, anchor: 'end' } : { x: mx + 16, y: my, anchor: 'start' };
  }
  txt(pos.x + (o.ldx || 0), pos.y + (o.ldy || 0), o.label, {
    size,
    anchor: o.lanchor || pos.anchor,
    color,
    maxW: o.lmaxW,
  });
}

/** Draws an arrow through its points, with optional colour, dashes, label and blocked end. */
function arrow(points, o = {}) {
  const c = o.blocked ? HUE.red : o.c || HUE.ink;
  const style = { color: c.line, width: o.width || 3, dashed: o.dashed };
  const passes = o.dashed ? [1.2] : [1.6, 0.9];
  let d = '';
  for (const off of passes) {
    for (let i = 0; i < points.length - 1; i++) {
      d += linePass(points[i][0], points[i][1], points[i + 1][0], points[i + 1][1], off);
    }
  }
  strokePath(d, style);
  const last = points.length - 1;
  const heads = o.head || 'end';
  const headStyle = { color: style.color, width: style.width, len: style.width > 3 ? 24 : 18 };
  if (o.blocked) {
    blockedEnd(points[last], points[last - 1], style);
  } else if (heads === 'end' || heads === 'both') {
    arrowHead(points[last], points[last - 1], headStyle);
  }
  if (heads === 'both') {
    arrowHead(points[0], points[1], headStyle);
  }
  if (o.label) {
    arrowLabel(points, o, c.text || c.line);
  }
}

/** Picks the facing sides of two shapes, from their relative positions. */
function facingSides(a, b) {
  if (b.x >= a.x + a.w) return ['r', 'l'];
  if (b.x + b.w <= a.x) return ['l', 'r'];
  if (b.y >= a.y + a.h) return ['b', 't'];
  return ['t', 'b'];
}

/** Draws an arrow between two shapes, straight or with one right-angle bend ('hv' or 'vh'). */
function link(a, b, o = {}) {
  const [autoFrom, autoTo] = facingSides(a, b);
  const p1 = anchor(a, o.from || autoFrom, o.fa, o.gapA);
  const p2 = anchor(b, o.to || autoTo, o.fb, o.gapB);
  const points = [p1, p2];
  if (o.bend === 'hv') points.splice(1, 0, [p2[0], p1[1]]);
  if (o.bend === 'vh') points.splice(1, 0, [p1[0], p2[1]]);
  arrow(points, o);
}

/** Draws a loop arrow: an arc around a centre, clockwise from one angle to another, in degrees. */
function loop(cx, cy, r, fromDeg, toDeg, o = {}) {
  const c = o.c || HUE.ink;
  const style = { color: c.line, width: o.width || 3, len: 14 };
  const a0 = (fromDeg * Math.PI) / 180;
  const a1 = (toDeg * Math.PI) / 180;
  const large = (toDeg - fromDeg + 360) % 360 > 180 ? 1 : 0;
  const end = [cx + r * Math.cos(a1), cy + r * Math.sin(a1)];
  let d = '';
  for (const off of [1.2, 0.6]) {
    d += `M${cx + r * Math.cos(a0) + jit(off)} ${cy + r * Math.sin(a0) + jit(off)} A${r + jit(off)} ${r + jit(off)} 0 ${large} 1 ${end[0]} ${end[1]} `;
  }
  strokePath(d, style);
  arrowHead(end, [end[0] + Math.sin(a1) * 10, end[1] - Math.cos(a1) * 10], style);
}

// Icons: each one draws around the origin, in a square of 46 px, with the colours it receives:
// "line" for strokes, "soft" for fills.

/** Draws a straight stroke of an icon. */
function iconLine(x1, y1, x2, y2, c, width = 2.5) {
  roughLine(x1, y1, x2, y2, { color: c.line, width });
}

/** Draws a free path of an icon, with an optional fill. */
function iconPath(d, c, width = 2.5, fill = 'none') {
  strokePath(d, { color: c.line, width }).setAttribute('fill', fill);
}

/** Draws a closed polygon of an icon, filled with the soft colour. */
function iconPoly(points, c, width = 2.5) {
  el('path', { d: polyClean(points), fill: c.soft });
  strokePath(polyPass(points, 0.8) + polyPass(points, 0.5), { color: c.line, width });
}

/** Draws a circle of an icon. */
function iconDot(cx, cy, r, c, fill) {
  el('circle', { cx, cy, r, fill: fill || c.soft });
  strokePath(ellipsePass(cx, cy, r, r, 0.4), { color: c.line, width: 2.5 });
}

/** Icon: a folder. */
function iconFolder(c) {
  iconPoly([[-24, -18], [-7, -18], [-1, -10], [24, -10], [24, 18], [-24, 18]], c);
}

/** Icon: a document with a folded corner (used for descriptors and test cases). */
function iconFile(c) {
  iconPoly([[-16, -23], [6, -23], [17, -12], [17, 23], [-16, 23]], c);
  iconPath('M6 -23 L6 -12 L17 -12', c, 2);
  iconLine(-9, -1, 10, -1, c, 2);
  iconLine(-9, 7, 10, 7, c, 2);
  iconLine(-9, 15, 3, 15, c, 2);
}

/** Icon: a sync, two arrows that turn in a circle. */
function iconSync(c) {
  const style = { color: c.line, width: 2.5, len: 11 };
  const r = 19;
  for (const startDeg of [200, 20]) {
    const a0 = (startDeg * Math.PI) / 180;
    const a1 = ((startDeg + 135) * Math.PI) / 180;
    const end = [r * Math.cos(a1), r * Math.sin(a1)];
    let d = '';
    for (const off of [0.8, 0.4]) {
      d += `M${r * Math.cos(a0) + jit(off)} ${r * Math.sin(a0) + jit(off)} A${r + jit(off)} ${r + jit(off)} 0 0 1 ${end[0]} ${end[1]} `;
    }
    strokePath(d, style);
    arrowHead(end, [end[0] + Math.sin(a1) * 10, end[1] - Math.cos(a1) * 10], style);
  }
}

/** Icon: the Kubernetes wheel, a heptagon with seven spokes. */
function iconKubernetes(c) {
  const at = (i, r) => {
    const a = -Math.PI / 2 + (i * Math.PI * 2) / 7;
    return [r * Math.cos(a), r * Math.sin(a)];
  };
  iconPoly([0, 1, 2, 3, 4, 5, 6].map((i) => at(i, 24)), c);
  for (let i = 0; i < 7; i++) {
    iconLine(...at(i, 7), ...at(i, 17), c, 2);
  }
  iconDot(0, 0, 5, c, WHITE);
}

/** Icon: a cylinder (used for a volume). */
function iconDisk(c) {
  iconPath('M-19 -13 L-19 13 A19 7 0 0 0 19 13 L19 -13', c, 2.5, c.soft);
  el('ellipse', { cx: 0, cy: -13, rx: 19, ry: 7, fill: c.soft });
  strokePath(ellipsePass(0, -13, 19, 7, 0.4), { color: c.line, width: 2.5 });
  iconPath('M-19 0 A19 7 0 0 0 19 0', c, 2);
}

/** Icon: a key (used for credentials). */
function iconKey(c) {
  iconLine(-2, 0, 22, 0, c);
  iconLine(14, 0, 14, 8, c);
  iconLine(21, 0, 21, 7, c);
  iconDot(-11, 0, 9, c);
}

/** Icon: a cloud (used for an external API). */
function iconCloud(c) {
  iconPath('M-17 13 C-27 13, -27 -2, -16 -3 C-16 -17, 3 -20, 7 -9 C17 -14, 25 -3, 18 3 C26 5, 24 13, 16 13 Z', c, 2.5, c.soft);
}

/** Icon: a magnifying glass (used for discovery). */
function iconSearch(c) {
  iconLine(7, 7, 21, 21, c, 4);
  iconDot(-4, -4, 14, c);
}

/** Icon: a stack of two containers (used for a program that runs on its own). */
function iconContainers(c) {
  for (const y of [-21, 3]) {
    iconPoly([[-22, y], [22, y], [22, y + 18], [-22, y + 18]], c);
    for (const x of [-11, 0, 11]) {
      iconLine(x, y + 4, x, y + 14, c, 2);
    }
  }
}

/** Icon: a gear (used for the controller). */
function iconGear(c) {
  for (let i = 0; i < 8; i++) {
    const a = (i * Math.PI) / 4;
    iconLine(13 * Math.cos(a), 13 * Math.sin(a), 21 * Math.cos(a), 21 * Math.sin(a), c, 5);
  }
  iconDot(0, 0, 14, c);
  iconDot(0, 0, 5, c, WHITE);
}

/** Icon: a network switch with its ports (used for a gateway). */
function iconSwitch(c) {
  iconPoly([[-23, -12], [23, -12], [23, 12], [-23, 12]], c);
  for (const y of [-5, 5]) {
    for (let x = -15; x <= 15; x += 7.5) {
      el('circle', { cx: x, cy: y, r: 1.9, fill: c.line });
    }
  }
}

/** Icon: the Proxmox logo, four chevrons that form an X. */
function iconProxmox(c) {
  const chevrons = [
    [[-23, -17], [-6, 0], [-23, 17]],
    [[23, -17], [6, 0], [23, 17]],
    [[-12, -23], [0, -11], [12, -23]],
    [[-12, 23], [0, 11], [12, 23]],
  ];
  for (const [a, b, d] of chevrons) {
    iconPath(`M${a[0] + jit(0.8)} ${a[1] + jit(0.8)} L${b[0] + jit(0.6)} ${b[1] + jit(0.6)} L${d[0] + jit(0.8)} ${d[1] + jit(0.8)}`, c, 5);
  }
}

/** Returns the box of one drawn element in the coordinates of the image; a clipped path counts for the shape that clips it. */
function drawnBox(node) {
  const clip = node.getAttribute('clip-path');
  const shape = clip ? root.querySelector(`#${clip.slice(5, -1)} path`) : node;
  const b = shape.getBBox();
  const m = shape.getCTM() || node.getCTM();
  const corners = [[b.x, b.y], [b.x + b.width, b.y], [b.x, b.y + b.height], [b.x + b.width, b.y + b.height]];
  return corners.map(([x, y]) => [m.a * x + m.c * y + m.e, m.b * x + m.d * y + m.f]);
}

/** Crops the image to what is drawn, so that a diagram fills the width of the page it sits in. */
function cropToContent() {
  const background = root.firstChild;
  let [x1, y1, x2, y2] = [Infinity, Infinity, -Infinity, -Infinity];
  for (const node of root.querySelectorAll('path, text, circle, ellipse, line, polygon, polyline, rect')) {
    if (node === background || node.closest('clipPath')) continue;
    for (const [x, y] of drawnBox(node)) {
      [x1, y1, x2, y2] = [Math.min(x1, x), Math.min(y1, y), Math.max(x2, x), Math.max(y2, y)];
    }
  }
  const x = x1 - CROP_MARGIN;
  const y = y1 - CROP_MARGIN;
  const w = x2 - x1 + 2 * CROP_MARGIN;
  const h = y2 - y1 + 2 * CROP_MARGIN;
  const height = Math.round((W * h) / w);
  for (const [name, value] of [['x', x], ['y', y], ['width', w], ['height', h]]) {
    background.setAttribute(name, value);
  }
  root.setAttribute('viewBox', `${x} ${y} ${w} ${h}`);
  root.setAttribute('height', height);
  root.setAttribute('data-height', height);
}

/** Crops a clean image to its content, or writes the layout problems in red at the bottom of a full one. */
function finish() {
  svg = root;
  svg.setAttribute('data-status', warnings.length ? 'warn' : 'ok');
  svg.setAttribute('data-warnings', warnings.join(' | '));
  svg.setAttribute('data-height', H);
  if (!warnings.length) {
    cropToContent();
  }
  warnings.forEach((message, i) => {
    txt(20, H - 20 - i * 22, `WARNING: ${message}`, { size: 18, anchor: 'start', color: HUE.red.line });
  });
}

/** Renders one diagram by name into the page, after the font is loaded. */
async function renderDiagram(name) {
  svg = document.createElementNS(SVGNS, 'svg');
  svg.setAttribute('width', W);
  svg.setAttribute('height', H);
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  document.body.appendChild(svg);
  root = svg;
  el('rect', { x: 0, y: 0, width: W, height: H, fill: WHITE });
  rand = makeRng(String(name));
  measureCtx = document.createElement('canvas').getContext('2d');
  warnings = [];
  clipSeq = 0;
  await document.fonts.load(`${SIZE.label}px ${FONT}`);
  if (!document.fonts.check(`${SIZE.label}px ${FONT}`)) {
    warn(`font ${FONT} is not loaded`);
  }
  const draw = DIAGRAMS[name];
  if (draw) {
    draw();
  } else {
    warn(`unknown diagram: ${name}`);
  }
  finish();
}
