/* Protolab 编辑器：fabric.js 画布 + 图层树 + 属性面板 + 撤销/重做 */

let canvas = null;
let page = null;
let inspectorMode = null;   // 'page' | 'object' | 'multi'
let saveTimer = null;
let currentSave = 'saved';  // saved | dirty | saving | error
const pageId = qs('pageId');
const projectId = () => (page ? page.projectId : '');

const PRESETS = [
  { name: '矩形', w: 200, h: 120, r: 0, fill: '#d7dbe3' },
  { name: '圆角矩形', w: 200, h: 120, r: 12, fill: '#d7dbe3' },
  { name: '按钮', w: 160, h: 44, r: 22, fill: '#4c6ef5' },
  { name: '输入框', w: 240, h: 44, r: 8, fill: '#f1f2f5' },
  { name: '图片占位', w: 200, h: 140, r: 8, fill: '#e9ecef' },
  { name: '圆形', w: 64, h: 64, r: 32, fill: '#ffd43b' },
  { name: '标签', w: 80, h: 28, r: 6, fill: '#e7f5ff' },
  { name: '分割线', w: 240, h: 2, r: 0, fill: '#dee2e6' },
];

/* ---------- 图标 ---------- */

// 每个图标 = [参考线（淡）, 内容块]
const ICONS = {
  left: ['<rect x="1" y="1" width="1.6" height="12" rx=".8"/>', '<rect x="5" y="3" width="8" height="3" rx="1.2"/><rect x="5" y="8" width="5" height="3" rx="1.2"/>'],
  hcenter: ['<rect x="6.2" y="1" width="1.6" height="12" rx=".8"/>', '<rect x="2" y="3" width="10" height="3" rx="1.2"/><rect x="4" y="8" width="6" height="3" rx="1.2"/>'],
  right: ['<rect x="11.4" y="1" width="1.6" height="12" rx=".8"/>', '<rect x="1" y="3" width="8" height="3" rx="1.2"/><rect x="4" y="8" width="5" height="3" rx="1.2"/>'],
  top: ['<rect x="1" y="1" width="12" height="1.6" rx=".8"/>', '<rect x="3" y="5" width="3" height="8" rx="1.2"/><rect x="8" y="5" width="3" height="5" rx="1.2"/>'],
  vcenter: ['<rect x="1" y="6.2" width="12" height="1.6" rx=".8"/>', '<rect x="3" y="2" width="3" height="10" rx="1.2"/><rect x="8" y="4" width="3" height="6" rx="1.2"/>'],
  bottom: ['<rect x="1" y="11.4" width="12" height="1.6" rx=".8"/>', '<rect x="3" y="3" width="3" height="8" rx="1.2"/><rect x="8" y="6" width="3" height="5" rx="1.2"/>'],
  dh: ['', '<rect x="1" y="2" width="2" height="10" rx="1"/><rect x="6" y="2" width="2" height="10" rx="1"/><rect x="11" y="2" width="2" height="10" rx="1"/>'],
  dv: ['', '<rect x="2" y="1" width="10" height="2" rx="1"/><rect x="2" y="6" width="10" height="2" rx="1"/><rect x="2" y="11" width="10" height="2" rx="1"/>'],
};

const ALIGN_DEFS = [
  { k: 'left', label: '左对齐' },
  { k: 'hcenter', label: '水平居中' },
  { k: 'right', label: '右对齐' },
  { k: 'top', label: '顶对齐' },
  { k: 'vcenter', label: '垂直居中' },
  { k: 'bottom', label: '底对齐' },
];

function svgIcon(name) {
  const [guide, content] = ICONS[name];
  const g = guide ? `<g opacity=".34">${guide}</g>` : '';
  return `<svg viewBox="0 0 14 14" width="14" height="14" fill="currentColor">${g}${content}</svg>`;
}

function alignGridHTML() {
  return `<div class="align-grid">${ALIGN_DEFS.map(
    (d) => `<button type="button" class="al" data-align="${d.k}" title="${d.label}">${svgIcon(d.k)}<span>${d.label}</span></button>`
  ).join('')}</div>`;
}

function distGridHTML() {
  return `<div class="align-grid two">
    <button type="button" class="al" data-dist="h" title="水平等距分布">${svgIcon('dh')}<span>水平等距</span></button>
    <button type="button" class="al" data-dist="v" title="垂直等距分布">${svgIcon('dv')}<span>垂直等距</span></button>
  </div>`;
}

/* ---------- 工具 ---------- */

function uid() {
  return 'c_' + Math.random().toString(36).slice(2, 10);
}

function round2(n) { return Math.round(n * 100) / 100; }

function toHex(c) {
  if (!c) return '#d7dbe3';
  if (c[0] === '#') return c.length === 4
    ? '#' + c[1] + c[1] + c[2] + c[2] + c[3] + c[3]
    : c.slice(0, 7);
  return c;
}

function textColorFor(fill) {
  const hex = toHex(fill).replace('#', '');
  const r = parseInt(hex.slice(0, 2), 16);
  const g = parseInt(hex.slice(2, 4), 16);
  const b = parseInt(hex.slice(4, 6), 16);
  const lum = (0.299 * r + 0.587 * g + 0.114 * b) / 255;
  return lum > 0.62 ? 'rgba(22,24,29,.62)' : 'rgba(255,255,255,.92)';
}

/* ---------- 自定义组件对象：矩形 + 名称标签 ---------- */

const ComponentRect = fabric.util.createClass(fabric.Rect, {
  type: 'componentRect',

  initialize: function (options) {
    options = options || {};
    this.callSuper('initialize', options);
    this.compId = options.compId || uid();
    this.compName = options.compName || '组件';
    this.compNote = options.compNote || '';
    this.compParent = options.compParent || '';
  },

  _render: function (ctx) {
    this.callSuper('_render', ctx);
    const w = this.width, h = this.height;
    if (w < 46 || h < 24) return;
    ctx.save();
    ctx.beginPath();
    ctx.rect(-w / 2, -h / 2, w, h);
    ctx.clip();
    ctx.font = '600 12px -apple-system, BlinkMacSystemFont, "PingFang SC", sans-serif';
    ctx.textBaseline = 'middle';
    ctx.fillStyle = textColorFor(this.fill);
    let label = this.compName;
    const maxW = w - 20;
    while (label.length > 2 && ctx.measureText(label).width > maxW) {
      label = label.slice(0, -1);
    }
    if (label !== this.compName) label = label.slice(0, -1) + '…';
    ctx.fillText(label, -w / 2 + 10, -h / 2 + 15);
    ctx.restore();
  },
});

/* ---------- 对象工厂 ---------- */

function makeObject(c) {
  const w = Math.max(2, c.w), h = Math.max(2, c.h);
  const r = Math.max(0, Math.min(c.radius || 0, Math.min(w, h) / 2));
  return new ComponentRect({
    left: c.x + w / 2,
    top: c.y + h / 2,
    originX: 'center',
    originY: 'center',
    width: w,
    height: h,
    rx: r,
    ry: r,
    fill: c.fill || '#d7dbe3',
    angle: c.rotation || 0,          // fabric 用 angle 表示旋转，rotation 只是模型字段
    opacity: c.opacity == null ? 1 : c.opacity,
    strokeWidth: 0,
    stroke: null,
    compId: c.id,
    compName: c.name || '组件',
    compNote: c.note || '',
    compParent: c.parentId || '',
    objectCaching: true,
    cornerColor: '#ffffff',
    cornerStrokeColor: '#4c6ef5',
    cornerStyle: 'circle',
    cornerSize: 9,
    transparentCorners: false,
    borderColor: '#4c6ef5',
    borderScaleFactor: 1.2,
    padding: 0,
    hoverCursor: 'move',
    moveCursor: 'move',
  });
}

// 取组件的绝对几何：多选时子对象的 left/top 是组内相对坐标，必须走变换矩阵
function absBox(o) {
  const w = o.width * o.scaleX;
  const h = o.height * o.scaleY;
  const m = o.calcTransformMatrix(); // 含父级（ActiveSelection）变换
  const cx = m[4], cy = m[5];
  const rad = ((o.angle || 0) * Math.PI) / 180;
  const cos = Math.abs(Math.cos(rad)), sin = Math.abs(Math.sin(rad));
  const bw = w * cos + h * sin;
  const bh = w * sin + h * cos;
  return {
    cx, cy, w, h, bw, bh,
    width: bw, height: bh,
    left: cx - bw / 2, top: cy - bh / 2,
    right: cx + bw / 2, bottom: cy + bh / 2,
  };
}

function serializeObject(o) {
  const box = absBox(o);
  const w = box.w;
  const h = box.h;
  const radius = Math.max(0, Math.min(o.rx * ((o.scaleX + o.scaleY) / 2), Math.min(w, h) / 2));
  return {
    id: o.compId,
    name: o.compName,
    parentId: o.compParent || '',
    note: o.compNote || '',
    shape: radius > 0 ? 'rounded' : 'rect',
    x: round2(box.cx - w / 2),
    y: round2(box.cy - h / 2),
    w: round2(w),
    h: round2(h),
    radius: round2(radius),
    fill: toHex(o.fill),
    rotation: round2(o.angle || 0),
    opacity: round2(o.opacity == null ? 1 : o.opacity),
  };
}

function serializePage() {
  return allComponents().map(serializeObject);
}

/* ---------- 层级关系 ---------- */

function allComponents() {
  return canvas.getObjects().filter((o) => o.type === 'componentRect');
}

function objById(id) {
  return allComponents().find((o) => o.compId === id) || null;
}

function parentOf(o) {
  return o.compParent ? objById(o.compParent) : null;
}

// compId（'' 表示顶层）-> 直接子组件
function childMap() {
  const map = new Map();
  allComponents().forEach((o) => {
    const k = o.compParent || '';
    if (!map.has(k)) map.set(k, []);
    map.get(k).push(o);
  });
  return map;
}

// 所有后代（不含自己），带环保护
function descendantsOf(o) {
  const map = childMap();
  const seen = new Set([o.compId]);
  const out = [];
  const walk = (id) => {
    (map.get(id) || []).forEach((c) => {
      if (seen.has(c.compId)) return;
      seen.add(c.compId);
      out.push(c);
      walk(c.compId);
    });
  };
  walk(o.compId);
  return out;
}

// 自己 + 后代，按画布层级（从下到上）排序，便于整体移动/排序
function subtreeOf(o) {
  const ids = new Set([o.compId]);
  descendantsOf(o).forEach((d) => ids.add(d.compId));
  return allComponents().filter((x) => ids.has(x.compId));
}

function isAncestor(a, b) {
  let p = parentOf(b), guard = 0;
  while (p && guard++ < 200) {
    if (p === a) return true;
    p = parentOf(p);
  }
  return false;
}

function zIndexOf(o) {
  return canvas._objects.indexOf(o);
}

// 选中的对象里，父级没有一起被选中的那些（真正要被整体移动的根）
function rootsOf(objs) {
  const set = new Set(objs);
  return objs.filter((o) => {
    let p = parentOf(o), guard = 0;
    while (p && guard++ < 200) {
      if (set.has(p)) return false;
      p = parentOf(p);
    }
    return true;
  });
}

// 清理父级引用：指向不存在的组件 / 指向自己 / 形成环时都退回顶层
function normalizeRelations() {
  const objs = allComponents();
  const ids = new Set(objs.map((o) => o.compId));
  objs.forEach((o) => {
    if (o.compParent && (!ids.has(o.compParent) || o.compParent === o.compId)) o.compParent = '';
  });
  objs.forEach((o) => {
    let cur = o.compParent, guard = 0;
    while (cur && guard++ <= objs.length) {
      if (cur === o.compId) { o.compParent = ''; break; }
      const p = objById(cur);
      cur = p ? p.compParent : '';
    }
  });
}

function moveSubtreeBy(root, dx, dy) {
  if (!dx && !dy) return;
  subtreeOf(root).forEach((o) => {
    o.set({ left: o.left + dx, top: o.top + dy });
    o.setCoords();
  });
}

// 画布拖动时 fabric 已经移动了父级本身，这里只补后代，避免父级被移动两次
function moveDescendantsBy(root, dx, dy) {
  if (!dx && !dy) return;
  descendantsOf(root).forEach((o) => {
    o.set({ left: o.left + dx, top: o.top + dy });
    o.setCoords();
  });
}

// 组件尺寸/位置的参照框：有父级时是父级，否则是页面
function refBox(o) {
  const p = parentOf(o);
  if (p) return absBox(p);
  return {
    left: 0, top: 0, right: page.width, bottom: page.height,
    width: page.width, height: page.height,
    cx: page.width / 2, cy: page.height / 2, w: page.width, h: page.height,
  };
}

/* ---------- 撤销 / 重做（仅当前会话，不落盘） ---------- */

const HISTORY_LIMIT = 100;
let historyStack = [];
let historyIndex = -1;
let historySuspended = false;
let historyKind = '';
let historyAt = 0;
let commitTimer = null;

function snapshotState() {
  return JSON.stringify({
    name: page.name,
    width: page.width,
    height: page.height,
    components: serializePage(),
  });
}

function updateHistoryButtons() {
  const u = document.getElementById('undo-btn');
  const r = document.getElementById('redo-btn');
  if (u) u.disabled = historyIndex <= 0;
  if (r) r.disabled = historyIndex >= historyStack.length - 1;
}

function commitHistory(kind = 'action') {
  if (historySuspended || !page) return;
  const snap = snapshotState();
  if (historyIndex >= 0 && historyStack[historyIndex] === snap) return;

  const now = Date.now();
  const windowMs = kind === 'nudge' ? 1000 : 1500;
  const merge = historyIndex >= 0 && historyIndex === historyStack.length - 1 &&
    kind === historyKind && (kind === 'nudge' || kind === 'edit') && now - historyAt < windowMs;

  if (merge) {
    historyStack[historyIndex] = snap;
  } else {
    historyStack = historyStack.slice(0, historyIndex + 1);
    historyStack.push(snap);
    if (historyStack.length > HISTORY_LIMIT) historyStack.shift();
    historyIndex = historyStack.length - 1;
  }
  historyKind = kind;
  historyAt = now;
  updateHistoryButtons();
}

// 输入框连续编辑：停顿一下再记一步
function commitSoon(delay = 450) {
  clearTimeout(commitTimer);
  commitTimer = setTimeout(() => {
    commitTimer = null;
    commitHistory('edit');
  }, delay);
}

function flushCommit() {
  if (!commitTimer) return;
  clearTimeout(commitTimer);
  commitTimer = null;
  commitHistory('edit');
}

function applySnapshot(state) {
  const prevIds = canvas.getActiveObjects().map((o) => o.compId);
  historySuspended = true;

  page.name = state.name || page.name;
  page.width = state.width || page.width;
  page.height = state.height || page.height;
  document.getElementById('crumb-page').textContent = page.name;
  document.title = `${page.name} · Protolab`;

  canvas.getObjects().slice().forEach((o) => canvas.remove(o));
  (state.components || []).forEach((c) => canvas.add(makeObject(c)));
  normalizeRelations();

  canvas.discardActiveObject();
  const restored = prevIds.map(objById).filter(Boolean);
  if (restored.length === 1) canvas.setActiveObject(restored[0]);
  else if (restored.length > 1) canvas.setActiveObject(new fabric.ActiveSelection(restored, { canvas }));

  applyZoom(canvas.getZoom());
  canvas.requestRenderAll();
  renderLayers();
  renderInspector();
  markDirty();

  historySuspended = false;
}

function undo() {
  flushCommit();
  if (historyIndex <= 0) return;
  historyIndex--;
  applySnapshot(JSON.parse(historyStack[historyIndex]));
  updateHistoryButtons();
}

function redo() {
  flushCommit();
  if (historyIndex >= historyStack.length - 1) return;
  historyIndex++;
  applySnapshot(JSON.parse(historyStack[historyIndex]));
  updateHistoryButtons();
}

/* ---------- 初始化 ---------- */

async function init() {
  try {
    page = await call('GetPage', pageId);
  } catch (e) {
    document.body.innerHTML = `<div class="empty" style="margin:80px auto;max-width:420px">
      <h3>页面不存在</h3><p>${escapeHtml(e.message)}</p><a class="btn" href="/">返回项目列表</a></div>`;
    return;
  }

  document.title = `${page.name} · Protolab`;
  document.getElementById('crumb-page').textContent = page.name;
  document.getElementById('crumb-project').href = `/project.html?id=${page.projectId}`;

  canvas = new fabric.Canvas('cv', {
    backgroundColor: '#ffffff',
    preserveObjectStacking: true,
    selectionColor: 'rgba(76,110,245,.10)',
    selectionBorderColor: 'rgba(76,110,245,.5)',
    selectionLineWidth: 1,
  });

  (page.components || []).forEach((c) => canvas.add(makeObject(c)));
  normalizeRelations();

  fitZoom();
  renderPalette();
  renderLayers();
  renderInspector();
  bindCanvas();
  bindKeys();
  bindInspectorActions();
  commitHistory();
  window.addEventListener('resize', debounce(() => {
    if (!canvas.getActiveObject()) fitZoom();
  }, 200));
}

function debounce(fn, ms) {
  let t;
  return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
}

function fitZoom() {
  const stage = document.getElementById('stage');
  const availW = stage.clientWidth - 96;
  const availH = stage.clientHeight - 88;
  const z = Math.max(0.08, Math.min(availW / page.width, availH / page.height, 1.4));
  applyZoom(z);
}

function applyZoom(z) {
  canvas.setZoom(z);
  canvas.setDimensions({ width: Math.round(page.width * z), height: Math.round(page.height * z) });
  canvas.requestRenderAll();
  const tag = document.getElementById('zoom-tag');
  tag.textContent = `${Math.round(z * 100)}%　${page.width}×${page.height}`;
  tag.style.display = '';
}

/* ---------- 画布事件 ---------- */

let expanding = false;
let dragTrack = null;

// 多选（框选 / shift 点选）时，把所选组件的后代一并纳入，拖起来才是一整块
function expandSelection() {
  if (expanding) return;
  const sel = canvas.getActiveObject();
  if (!sel || sel.type !== 'activeSelection') return;
  const current = canvas.getActiveObjects().filter((o) => o.type === 'componentRect');
  const all = new Set(current);
  current.forEach((o) => descendantsOf(o).forEach((d) => all.add(d)));
  if (all.size === current.length) return;
  expanding = true;
  canvas.discardActiveObject();
  canvas.setActiveObject(new fabric.ActiveSelection([...all], { canvas }));
  expanding = false;
}

function afterSelectionChange() {
  renderLayers();
  renderInspector();
}

function bindCanvas() {
  canvas.on('selection:created', () => { expandSelection(); afterSelectionChange(); });
  canvas.on('selection:updated', () => { expandSelection(); afterSelectionChange(); });
  canvas.on('selection:cleared', () => { renderInspector(); renderLayers(); });

  // 拖动父组件时，后代跟着走（边距保持不变）
  canvas.on('object:moving', (e) => {
    const o = e.target;
    if (!o || o.type !== 'componentRect') return;
    if (!dragTrack || dragTrack.o !== o) dragTrack = { o, left: o.left, top: o.top };
    const dx = o.left - dragTrack.left;
    const dy = o.top - dragTrack.top;
    moveDescendantsBy(o, dx, dy);
    dragTrack.left = o.left;
    dragTrack.top = o.top;
    syncInspector();
  });

  canvas.on('object:scaling', () => syncInspector());

  canvas.on('object:modified', (e) => {
    const o = e.target;
    if (o && o.type === 'componentRect') normalize(o);
    dragTrack = null;
    renderLayers();
    syncInspector();
    markDirty();
    commitHistory();
  });

  canvas.on('mouse:up', () => { dragTrack = null; });

  canvas.on('after:render', drawRelationHints);

  canvas.on('mouse:down', (e) => {
    if (!e.target) canvas.discardActiveObject();
    // 记录拖动起点，object:moving 里才能算出完整位移（首个事件也不丢）
    else if (e.target.type === 'componentRect') {
      dragTrack = { o: e.target, left: e.target.left, top: e.target.top };
    }
    canvas.requestRenderAll();
  });
}

// 选中父级时给子组件描虚线，选中子级时给父级描虚线，层级关系一眼可见
function drawRelationHints() {
  const o = canvas.getActiveObject();
  if (!o || o.type !== 'componentRect') return;
  const kids = descendantsOf(o);
  const par = parentOf(o);
  if (!kids.length && !par) return;

  const ctx = canvas.contextContainer;
  const v = canvas.viewportTransform;
  const z = canvas.getZoom() || 1;
  const ratio = canvas.getRetinaScaling();

  ctx.save();
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
  ctx.transform(v[0], v[1], v[2], v[3], v[4], v[5]);

  // 先画一层白底再压色，深色组件上也能看清
  const strokeDashed = (b, color, dash) => {
    ctx.setLineDash(dash);
    ctx.strokeStyle = 'rgba(255,255,255,.85)';
    ctx.lineWidth = 3 / z;
    ctx.strokeRect(b.left, b.top, b.width, b.height);
    ctx.strokeStyle = color;
    ctx.lineWidth = 1 / z;
    ctx.strokeRect(b.left, b.top, b.width, b.height);
  };

  if (par) {
    const pb = absBox(par);
    strokeDashed(pb, 'rgba(110,120,140,.65)', [3 / z, 3 / z]);
  }
  if (kids.length) {
    kids.forEach((k) => strokeDashed(absBox(k), 'rgba(76,110,245,.8)', [5 / z, 4 / z]));
  }
  ctx.restore();
}

function normalize(o) {
  const w = Math.max(4, o.width * o.scaleX);
  const h = Math.max(4, o.height * o.scaleY);
  const s = (o.scaleX + o.scaleY) / 2;
  const r = Math.max(0, Math.min(o.rx * s, Math.min(w, h) / 2));
  o.set({ width: w, height: h, scaleX: 1, scaleY: 1, rx: r, ry: r });
  o.setCoords();
}

/* ---------- 组件库 ---------- */

function renderPalette() {
  const box = document.getElementById('palette');
  box.innerHTML = '';
  PRESETS.forEach((p) => {
    const b = document.createElement('button');
    b.className = 'pal';
    b.innerHTML = `<span class="sw${p.r > 0 ? ' r' : ''}" style="background:${p.fill}"></span><span>${p.name}</span>`;
    b.onclick = () => addComponent(p);
    box.appendChild(b);
  });
}

function addComponent(p) {
  const offset = (allComponents().length % 6) * 14;
  const c = {
    id: uid(),
    name: p.name,
    parentId: '',
    x: Math.round((page.width - p.w) / 2) + offset,
    y: Math.round((page.height - p.h) / 2) + offset,
    w: p.w, h: p.h, radius: p.r, fill: p.fill, rotation: 0, opacity: 1,
  };
  const o = makeObject(c);
  canvas.add(o);
  canvas.setActiveObject(o);
  canvas.requestRenderAll();
  renderLayers();
  renderInspector();
  markDirty();
  commitHistory();
}

/* ---------- 图层树 ---------- */

const collapsed = new Set();
let dragLayerId = null;
let dropWhere = null;

function selectSingle(o) {
  expanding = true;
  canvas.discardActiveObject();
  canvas.setActiveObject(o);
  expanding = false;
  canvas.requestRenderAll();
  renderLayers();
  renderInspector();
}

function toggleCollapse(id) {
  if (collapsed.has(id)) collapsed.delete(id); else collapsed.add(id);
  renderLayers();
}

function renderLayers() {
  const box = document.getElementById('layers');
  const objs = allComponents();
  document.getElementById('layer-count').textContent = objs.length;
  box.innerHTML = '';

  if (!objs.length) {
    box.innerHTML = '<div class="layers-empty">还没有组件。<br>从上方组件库点击添加。</div>';
    return;
  }

  const map = childMap();
  const active = canvas.getActiveObject();
  const activeIds = new Set(canvas.getActiveObjects().map((o) => o.compId));
  const subIds = new Set();
  if (active && active.type === 'componentRect') descendantsOf(active).forEach((d) => subIds.add(d.compId));

  const frag = document.createDocumentFragment();
  const rendered = new Set();
  const walk = (parentId, depth) => {
    (map.get(parentId) || [])
      .slice()
      .sort((a, b) => zIndexOf(b) - zIndexOf(a)) // 上层显示在前
      .forEach((o) => {
        if (rendered.has(o.compId)) return;
        rendered.add(o.compId);
        const kids = (map.get(o.compId) || []).length;
        frag.appendChild(layerRow(o, depth, kids, activeIds.has(o.compId), subIds.has(o.compId)));
        if (kids && !collapsed.has(o.compId)) walk(o.compId, depth + 1);
      });
  };
  walk('', 0);

  // 父级数据异常时兜底展示，避免组件在列表里消失
  objs.forEach((o) => {
    if (!rendered.has(o.compId)) frag.appendChild(layerRow(o, 0, 0, activeIds.has(o.compId), false));
  });
  box.appendChild(frag);

  const rootDrop = document.createElement('div');
  rootDrop.id = 'root-drop';
  rootDrop.className = 'root-drop';
  rootDrop.textContent = '拖到这里移到顶层';
  rootDrop.addEventListener('dragover', (e) => {
    if (!dragLayerId) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    rootDrop.classList.add('over');
  });
  rootDrop.addEventListener('dragleave', () => rootDrop.classList.remove('over'));
  rootDrop.addEventListener('drop', (e) => {
    if (!dragLayerId) return;
    e.preventDefault();
    const id = dragLayerId;
    endLayerDrag();
    const drag = objById(id);
    if (!drag || !drag.compParent) return;
    drag.compParent = '';
    normalizeRelations();
    canvas.requestRenderAll();
    renderLayers();
    renderInspector();
    markDirty();
    commitHistory();
  });
  box.appendChild(rootDrop);
}

function layerRow(o, depth, kidCount, isActive, isSub) {
  const row = document.createElement('div');
  const hasKids = kidCount > 0;
  row.className = 'layer' + (isActive ? ' on' : '') + (isSub ? ' sub' : '');
  row.dataset.id = o.compId;
  row.draggable = true;
  row.style.paddingLeft = `${6 + depth * 14}px`;
  row.title = o.compName + (o.compParent ? '（子组件）' : '');
  row.innerHTML = `<span class="caret${hasKids ? '' : ' blank'}${collapsed.has(o.compId) ? ' closed' : ''}">${hasKids ? '▾' : ''}</span>
    <span class="dot" style="background:${toHex(o.fill)}"></span>
    <span class="nm">${escapeHtml(o.compName)}</span>
    ${o.compNote ? `<span class="ndot" title="${escapeHtml(o.compNote)}"></span>` : ''}
    <span class="dim">${Math.round(o.width * o.scaleX)}×${Math.round(o.height * o.scaleY)}</span>`;

  if (hasKids) {
    row.querySelector('.caret').onclick = (e) => {
      e.stopPropagation();
      toggleCollapse(o.compId);
    };
  }

  row.onclick = () => selectSingle(o);
  row.ondblclick = () => {
    const n = prompt('组件名称', o.compName);
    if (n && n.trim()) {
      o.compName = n.trim();
      o.dirty = true;
      canvas.requestRenderAll();
      renderLayers();
      syncInspector();
      markDirty();
      commitHistory();
    }
  };

  bindLayerDrag(row, o);
  return row;
}

function bindLayerDrag(row, o) {
  row.addEventListener('dragstart', (e) => {
    dragLayerId = o.compId;
    e.dataTransfer.effectAllowed = 'move';
    try { e.dataTransfer.setData('text/plain', o.compId); } catch (_) { /* 忽略 */ }
    row.classList.add('dragging');
    document.getElementById('layers').classList.add('dragging');
  });

  row.addEventListener('dragend', endLayerDrag);

  row.addEventListener('dragover', (e) => {
    if (!dragLayerId) return;
    const drag = objById(dragLayerId);
    if (!drag || drag === o || isAncestor(drag, o)) {
      clearDropMarks();
      return; // 不 preventDefault：这里不允许放下
    }
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    const r = row.getBoundingClientRect();
    const y = e.clientY - r.top;
    const where = y < r.height * 0.25 ? 'before' : y > r.height * 0.75 ? 'after' : 'in';
    dropWhere = where;
    markDrop(row, where);
  });

  row.addEventListener('dragleave', (e) => {
    if (!row.contains(e.relatedTarget)) clearDropMarks();
  });

  row.addEventListener('drop', (e) => {
    if (!dragLayerId) return;
    e.preventDefault();
    e.stopPropagation();
    const id = dragLayerId;
    const where = dropWhere || 'in';
    endLayerDrag();
    applyReparent(id, o, where);
  });
}

function clearDropMarks() {
  document.querySelectorAll('.layer.drop-in, .layer.drop-before, .layer.drop-after')
    .forEach((el) => el.classList.remove('drop-in', 'drop-before', 'drop-after'));
  const rd = document.getElementById('root-drop');
  if (rd) rd.classList.remove('over');
}

function markDrop(row, where) {
  clearDropMarks();
  row.classList.add('drop-' + where);
}

function endLayerDrag() {
  dragLayerId = null;
  dropWhere = null;
  document.querySelectorAll('.layer.dragging').forEach((el) => el.classList.remove('dragging'));
  const layers = document.getElementById('layers');
  if (layers) layers.classList.remove('dragging');
  clearDropMarks();
}

// 把 block 整体移到 target 之上（above=true）或之下
function reorderBlock(block, target, above) {
  const list = canvas._objects;
  const set = new Set(block);
  const rest = list.filter((o) => !set.has(o));
  const ti = rest.indexOf(target);
  if (ti < 0) return;
  rest.splice(above ? ti + 1 : ti, 0, ...block);
  list.length = 0;
  list.push(...rest);
  canvas.requestRenderAll();
}

// where: 'in' 放进目标组件 / 'before' 排到目标之前 / 'after' 排到目标之后（同级）
function applyReparent(dragId, target, where) {
  const drag = objById(dragId);
  if (!drag || !target) return;
  if (drag === target || isAncestor(drag, target)) {
    toast('不能把组件放进自己的子级', 'err');
    return;
  }

  const block = subtreeOf(drag);
  if (where === 'in') {
    drag.compParent = target.compId;
    collapsed.delete(target.compId);
    // 子组件应该在父组件上层，否则容易被父组件盖住
    if (zIndexOf(drag) < zIndexOf(target)) reorderBlock(block, target, true);
  } else {
    drag.compParent = target.compParent || '';
    reorderBlock(block, target, where === 'before');
  }

  normalizeRelations();
  canvas.requestRenderAll();
  renderLayers();
  renderInspector();
  markDirty();
  commitHistory();
}

/* ---------- 属性面板 ---------- */

function renderInspector() {
  const o = canvas.getActiveObject();
  const box = document.getElementById('inspector');

  if (!o) {
    inspectorMode = 'page';
    box.innerHTML = `
      <div class="ins-title">页面设置</div>
      <div class="field"><label>页面名称</label><input class="input" id="p-name"></div>
      <div class="grid2">
        <div class="field"><label>宽（px）</label><input class="input input-num" id="p-w" type="number" min="100"></div>
        <div class="field"><label>高（px）</label><input class="input input-num" id="p-h" type="number" min="100"></div>
      </div>
      <div class="hint">修改画布尺寸后，组件坐标保持不变。</div>
      <div class="ins-title" style="margin-top:6px">快捷键</div>
      <div class="hint">
        <span class="kbd">Del</span> 删除所选　<span class="kbd">⌘D</span> 复制<br>
        <span class="kbd">↑</span><span class="kbd">↓</span><span class="kbd">←</span><span class="kbd">→</span> 微调位置（按住 <span class="kbd">⇧</span> 步进 10px）<br>
        <span class="kbd">⌘Z</span> 撤销　<span class="kbd">⇧⌘Z</span> 重做　<span class="kbd">⌘S</span> 保存<br>
        shift 点击可多选，图层列表里拖动可调整层级
      </div>`;
    document.getElementById('p-name').value = page.name;
    document.getElementById('p-w').value = page.width;
    document.getElementById('p-h').value = page.height;

    document.getElementById('p-name').oninput = (e) => {
      page.name = e.target.value.trim() || '未命名页面';
      document.getElementById('crumb-page').textContent = page.name;
      document.title = `${page.name} · Protolab`;
      markDirty();
      commitSoon();
    };
    ['p-w', 'p-h'].forEach((id) => {
      document.getElementById(id).onchange = (e) => {
        const v = Math.max(50, +e.target.value || 0);
        if (id === 'p-w') page.width = v; else page.height = v;
        fitZoom();
        markDirty();
        commitHistory();
      };
    });
    return;
  }

  if (o.type === 'activeSelection' || o.type === 'ActiveSelection') {
    inspectorMode = 'multi';
    box.innerHTML = `
      <div class="ins-title">多选</div>
      <div class="hint">已选择 ${canvas.getActiveObjects().length} 个组件，对齐与分布以选区边界为参照；拖动时会带着各自的子组件一起移动。</div>
      <div class="ins-title" style="margin-top:2px">选区范围</div>
      <div class="stat2" id="m-stats"></div>
      <div class="ins-title">对齐</div>
      ${alignGridHTML()}
      <div class="ins-title">分布</div>
      ${distGridHTML()}
      <div class="ins-actions" style="grid-template-columns:1fr">
        <button class="btn btn-danger" onclick="deleteSelected()">删除所选</button>
      </div>`;
    syncMultiStats();
    return;
  }

  inspectorMode = 'object';
  const parent = parentOf(o);
  const kids = descendantsOf(o).length;
  const refName = parent ? `父级「${escapeHtml(parent.compName)}」` : '页面';
  const marginHint = parent
    ? `左 / 上 / 右 / 下 都以${refName}为参照；改动会伸缩宽高，左 / 上 基准点保持不动。`
    : '右边距 / 下边距由页面尺寸推算，改动它会伸缩宽高，X / Y 保持不动。';

  box.innerHTML = `
    <div class="ins-title"><span>组件属性</span><span class="muted" style="font-weight:400;font-size:11px">${o.compId}</span></div>
    ${parent || kids ? `<div class="hier">
      ${parent ? `<span class="hier-p">父级：${escapeHtml(parent.compName)}</span>` : ''}
      ${kids ? `<span class="hier-k">含 ${kids} 个子组件</span>` : ''}
      ${parent ? '<button class="btn btn-ghost" id="f-unparent">移出父级</button>' : ''}
    </div>` : ''}
    <div class="field"><label>名称</label><input class="input" id="f-name"></div>
    <div class="field">
      <label>备注</label>
      <textarea class="input ta" id="f-note" rows="2" placeholder="选填：交互说明、跳转逻辑、数据来源…"></textarea>
    </div>
    <div class="field">
      <label>形状</label>
      <div class="seg" id="f-shape">
        <button data-s="rect">方角</button>
        <button data-s="rounded">圆角</button>
      </div>
    </div>
    <div class="field" id="radius-wrap"><label>圆角半径</label><input class="input input-num" id="f-radius" type="number" min="0" step="1"></div>
    <div class="field">
      <label>颜色</label>
      <div class="color-row">
        <input type="color" id="f-color">
        <input class="input" id="f-hex" maxlength="7">
      </div>
    </div>
    <div class="grid2">
      <div class="field"><label>${parent ? '左（距父级）' : 'X（左）'}</label><input class="input input-num" id="f-x" type="number" step="1"></div>
      <div class="field"><label>${parent ? '上（距父级）' : 'Y（上）'}</label><input class="input input-num" id="f-y" type="number" step="1"></div>
    </div>
    <div class="grid2">
      <div class="field"><label>宽</label><input class="input input-num" id="f-w" type="number" min="2" step="1"></div>
      <div class="field"><label>高</label><input class="input input-num" id="f-h" type="number" min="2" step="1"></div>
    </div>
    <div class="grid2">
      <div class="field"><label>${parent ? '右（距父级）' : '右边距'}</label><input class="input input-num" id="f-r" type="number" step="1"></div>
      <div class="field"><label>${parent ? '下（距父级）' : '下边距'}</label><input class="input input-num" id="f-b" type="number" step="1"></div>
    </div>
    <div class="hint" style="margin-top:-4px">${marginHint}</div>
    ${kids ? `<div class="hint" style="margin-top:-4px">${kids} 个子组件会跟随移动；在图层列表里拖动可以调整父子关系。</div>` : ''}
    <div class="grid2">
      <div class="field"><label>旋转（°）</label><input class="input input-num" id="f-rot" type="number" step="1"></div>
      <div class="field"><label>不透明度</label><input class="input input-num" id="f-op" type="number" min="0" max="1" step="0.1"></div>
    </div>
    <div class="ins-title" style="margin-top:2px">对齐（相对${parent ? '父级' : '页面'}）</div>
    ${alignGridHTML()}
    <div class="ins-actions">
      <button class="btn" onclick="bringTo('front')">置顶</button>
      <button class="btn" onclick="bringTo('back')">置底</button>
      <button class="btn" onclick="duplicateSelected()">复制</button>
      <button class="btn btn-danger" onclick="deleteSelected()">删除</button>
    </div>`;

  bindInspectorInputs();
  syncInspector();
}

function bindInspectorInputs() {
  const o = () => canvas.getActiveObject();
  if (!o()) return;

  document.getElementById('f-name').oninput = (e) => {
    const obj = o(); if (!obj) return;
    obj.compName = e.target.value || '组件';
    obj.dirty = true;
    canvas.requestRenderAll();
    renderLayers();
    markDirty();
    commitSoon();
  };

  document.getElementById('f-note').oninput = (e) => {
    const obj = o(); if (!obj) return;
    obj.compNote = e.target.value;
    renderLayers();
    markDirty();
    commitSoon();
  };

  const unparent = document.getElementById('f-unparent');
  if (unparent) {
    unparent.onclick = () => {
      const obj = o(); if (!obj) return;
      obj.compParent = '';
      normalizeRelations();
      canvas.requestRenderAll();
      renderLayers();
      renderInspector();
      markDirty();
      commitHistory();
    };
  }

  document.querySelectorAll('#f-shape button').forEach((b) => {
    b.onclick = () => {
      const obj = o(); if (!obj) return;
      if (b.dataset.s === 'rect') {
        obj.set({ rx: 0, ry: 0 });
      } else {
        const r = Math.min(12, Math.min(obj.width, obj.height) / 2);
        obj.set({ rx: r, ry: r });
      }
      canvas.requestRenderAll();
      syncInspector();
      markDirty();
      commitHistory();
    };
  });

  document.getElementById('f-radius').oninput = (e) => {
    const obj = o(); if (!obj) return;
    const r = Math.max(0, Math.min(+e.target.value || 0, Math.min(obj.width, obj.height) / 2));
    obj.set({ rx: r, ry: r });
    canvas.requestRenderAll();
    markDirty();
    commitSoon();
  };

  document.getElementById('f-color').oninput = (e) => {
    const obj = o(); if (!obj) return;
    obj.set('fill', e.target.value);
    obj.dirty = true;
    document.getElementById('f-hex').value = e.target.value.toUpperCase();
    canvas.requestRenderAll();
    markDirty();
    commitSoon();
  };

  document.getElementById('f-hex').onchange = (e) => {
    const obj = o(); if (!obj) return;
    let v = e.target.value.trim();
    if (!/^#?[0-9a-fA-F]{6}$/.test(v)) { toast('请输入 #RRGGBB 格式的颜色', 'err'); syncInspector(); return; }
    if (v[0] !== '#') v = '#' + v;
    obj.set('fill', v);
    obj.dirty = true;
    canvas.requestRenderAll();
    syncInspector();
    markDirty();
    commitHistory();
  };

  const num = (id, fn) => {
    document.getElementById(id).oninput = (e) => {
      const obj = o(); if (!obj) return;
      const v = +e.target.value;
      if (Number.isNaN(v)) return;
      fn(obj, v);
      canvas.requestRenderAll();
      renderLayers();
      syncInspector();
      markDirty();
      commitSoon();
    };
  };

  // 位置：相对父级（没有父级时相对页面），移动时子组件跟随
  num('f-x', (obj, v) => {
    const ref = refBox(obj);
    const box = absBox(obj);
    moveSubtreeBy(obj, ref.left + v - box.left, 0);
  });
  num('f-y', (obj, v) => {
    const ref = refBox(obj);
    const box = absBox(obj);
    moveSubtreeBy(obj, 0, ref.top + v - box.top);
  });

  // 改宽/高时保持左边缘、上边缘不动（和 Figma 的行为一致），右边距随之变化
  num('f-w', (obj, v) => {
    const box = absBox(obj);
    const w = Math.max(2, v);
    obj.set({ width: w, scaleX: 1, left: box.cx - box.w / 2 + w / 2 });
    obj.setCoords();
  });
  num('f-h', (obj, v) => {
    const box = absBox(obj);
    const h = Math.max(2, v);
    obj.set({ height: h, scaleY: 1, top: box.cy - box.h / 2 + h / 2 });
    obj.setCoords();
  });

  // 改右边距/下边距：以父级（或页面）的右/下边缘为基准，左/上固定
  num('f-r', (obj, v) => {
    const ref = refBox(obj);
    const box = absBox(obj);
    const left = box.cx - box.w / 2;
    const w = Math.max(2, ref.right - v - left);
    obj.set({ width: w, scaleX: 1, left: left + w / 2 });
    obj.setCoords();
  });
  num('f-b', (obj, v) => {
    const ref = refBox(obj);
    const box = absBox(obj);
    const top = box.cy - box.h / 2;
    const h = Math.max(2, ref.bottom - v - top);
    obj.set({ height: h, scaleY: 1, top: top + h / 2 });
    obj.setCoords();
  });

  num('f-rot', (obj, v) => { obj.set({ angle: v }); obj.setCoords(); });
  num('f-op', (obj, v) => { obj.set({ opacity: Math.max(0, Math.min(1, v)) }); });
}

/* ---------- 多选：合并范围统计 ---------- */

function syncMultiStats() {
  const el = document.getElementById('m-stats');
  if (!el) return;
  const objs = canvas.getActiveObjects().filter((o) => o.type === 'componentRect');
  if (!objs.length) return;
  const b = unionBounds(rootsOf(objs));
  const right = b.left + b.width;
  const bottom = b.top + b.height;
  const cells = [
    ['左', b.left],
    ['上', b.top],
    ['右', page.width - right],
    ['下', page.height - bottom],
    ['合并宽', b.width],
    ['合并高', b.height],
  ];
  el.innerHTML = cells
    .map(([k, v]) => `<div class="st"><span class="k">${k}</span><span class="v">${Math.round(v)}</span></div>`)
    .join('');
}

function syncInspector() {
  const o = canvas.getActiveObject();
  if (inspectorMode === 'multi') { syncMultiStats(); return; }
  if (!o || o.type !== 'componentRect' || inspectorMode !== 'object') return;
  const set = (id, v) => {
    const el = document.getElementById(id);
    if (el && document.activeElement !== el) el.value = v;
  };
  const box = absBox(o);
  const ref = refBox(o);
  set('f-name', o.compName);
  set('f-note', o.compNote || '');
  set('f-x', Math.round(box.left - ref.left));
  set('f-y', Math.round(box.top - ref.top));
  set('f-w', Math.round(box.w));
  set('f-h', Math.round(box.h));
  set('f-r', Math.round(ref.right - box.right));
  set('f-b', Math.round(ref.bottom - box.bottom));
  set('f-radius', Math.round(o.rx));
  set('f-rot', Math.round(o.angle || 0));
  set('f-op', o.opacity);
  set('f-hex', toHex(o.fill).toUpperCase());

  const colorEl = document.getElementById('f-color');
  if (colorEl && document.activeElement !== colorEl) colorEl.value = toHex(o.fill);

  document.querySelectorAll('#f-shape button').forEach((b) => {
    b.classList.toggle('on', b.dataset.s === (o.rx > 0 ? 'rounded' : 'rect'));
  });
  const rw = document.getElementById('radius-wrap');
  if (rw) rw.style.opacity = o.rx > 0 ? '1' : '.45';
}

/* ---------- 操作 ---------- */

function deleteSelected() {
  const picked = canvas.getActiveObjects().filter((o) => o.type === 'componentRect');
  if (!picked.length) return;
  const all = new Set();
  rootsOf(picked).forEach((r) => subtreeOf(r).forEach((o) => all.add(o)));
  all.forEach((o) => canvas.remove(o));
  canvas.discardActiveObject();
  canvas.requestRenderAll();
  renderLayers();
  renderInspector();
  markDirty();
  commitHistory();
  if (all.size > 1) toast(`已删除 ${all.size} 个组件（含子组件）`, 'ok');
}

function duplicateSelected() {
  const o = canvas.getActiveObject();
  if (!o || o.type !== 'componentRect') return;
  const block = subtreeOf(o);
  const idMap = new Map(block.map((x) => [x.compId, uid()]));
  let rootCopy = null;

  block.forEach((x) => {
    const c = serializeObject(x);
    c.id = idMap.get(x.compId);
    // 副本内部保持原来的父子关系；根副本与源组件同级
    c.parentId = x === o ? (o.compParent || '') : (idMap.get(x.compParent) || '');
    c.name = x === o ? o.compName + ' 副本' : x.compName;
    c.x += 16;
    c.y += 16;
    const n = makeObject(c);
    canvas.add(n);
    if (x === o) rootCopy = n;
  });

  if (rootCopy) {
    selectSingle(rootCopy);
  }
  canvas.requestRenderAll();
  markDirty();
  commitHistory();
}

function bringTo(pos) {
  const o = canvas.getActiveObject();
  if (!o || o.type !== 'componentRect') return;
  const block = subtreeOf(o);
  const set = new Set(block);
  const list = canvas._objects;
  const rest = list.filter((x) => !set.has(x));
  const next = pos === 'front' ? [...rest, ...block] : [...block, ...rest];
  list.length = 0;
  list.push(...next);
  canvas.requestRenderAll();
  renderLayers();
  markDirty();
  commitHistory();
}

/* ---------- 对齐 / 分布 ---------- */

// 组件的外接矩形（已考虑旋转），坐标系为画布绝对坐标
function boundsOf(o) {
  return absBox(o);
}

function unionBounds(objs) {
  let l = Infinity, t = Infinity, r = -Infinity, b = -Infinity;
  objs.forEach((o) => {
    const x = boundsOf(o);
    l = Math.min(l, x.left); t = Math.min(t, x.top);
    r = Math.max(r, x.right); b = Math.max(b, x.bottom);
  });
  return { left: l, top: t, width: r - l, height: b - t };
}

// 单选：相对父级（顶层时相对页面）；多选：相对选区外框。都以整棵子树为单位移动
function alignSelected(mode) {
  const picked = canvas.getActiveObjects().filter((o) => o.type === 'componentRect');
  if (!picked.length) return;
  const roots = rootsOf(picked);
  const multi = roots.length > 1;
  const wasGroup = canvas.getActiveObject() && canvas.getActiveObject().type === 'activeSelection';

  // 必须先解散选区，子对象坐标才会回到画布绝对坐标系，否则外框会算错
  if (wasGroup) canvas.discardActiveObject();

  const target = multi
    ? unionBounds(roots)
    : refBox(roots[0]);

  roots.forEach((o) => {
    const b = boundsOf(o);
    let dx = 0, dy = 0;
    switch (mode) {
      case 'left': dx = target.left - b.left; break;
      case 'right': dx = target.left + target.width - b.right; break;
      case 'hcenter': dx = target.left + (target.width - b.width) / 2 - b.left; break;
      case 'top': dy = target.top - b.top; break;
      case 'bottom': dy = target.top + target.height - b.bottom; break;
      case 'vcenter': dy = target.top + (target.height - b.height) / 2 - b.top; break;
      default: return;
    }
    moveSubtreeBy(o, dx, dy);
  });

  if (wasGroup) {
    canvas.setActiveObject(new fabric.ActiveSelection(picked, { canvas }));
  }
  canvas.requestRenderAll();
  renderLayers();
  syncInspector();
  markDirty();
  commitHistory();
}

// 等间距分布：首尾不动，中间组件均匀铺开
function distributeSelected(mode) {
  const picked = canvas.getActiveObjects().filter((o) => o.type === 'componentRect');
  const roots = rootsOf(picked);
  if (roots.length < 3) {
    toast('请先多选 3 个以上组件', 'err');
    return;
  }
  const horiz = mode === 'h';

  // 同上：先解散选区，再取各组件的外接矩形，否则拿到的是组内相对坐标
  canvas.discardActiveObject();

  const items = roots.map((o) => ({ o, ...boundsOf(o) }));
  items.sort((a, b) => (horiz ? a.left - b.left : a.top - b.top));

  const start = horiz ? items[0].left : items[0].top;
  const end = horiz ? items[items.length - 1].right : items[items.length - 1].bottom;
  const totalSize = items.reduce((n, it) => n + (horiz ? it.width : it.height), 0);
  const gap = (end - start - totalSize) / (items.length - 1);

  let cursor = start + (horiz ? items[0].width : items[0].height);
  for (let i = 1; i < items.length - 1; i++) {
    const it = items[i];
    const want = cursor + gap;
    const delta = want - (horiz ? it.left : it.top);
    if (delta) moveSubtreeBy(it.o, horiz ? delta : 0, horiz ? 0 : delta);
    cursor = want + (horiz ? it.width : it.height);
  }

  canvas.setActiveObject(new fabric.ActiveSelection(picked, { canvas }));
  canvas.requestRenderAll();
  renderLayers();
  syncInspector();
  markDirty();
  commitHistory();
}

function bindInspectorActions() {
  document.getElementById('inspector').addEventListener('click', (e) => {
    const a = e.target.closest('[data-align]');
    if (a) { alignSelected(a.dataset.align); return; }
    const d = e.target.closest('[data-dist]');
    if (d) distributeSelected(d.dataset.dist);
  });
}

/* ---------- 键盘 ---------- */

function bindKeys() {
  document.addEventListener('keydown', (e) => {
    const tag = (e.target.tagName || '').toLowerCase();
    if (tag === 'input' || tag === 'textarea' || tag === 'select') return;

    const mod = e.metaKey || e.ctrlKey;

    if (mod && e.key.toLowerCase() === 's') { e.preventDefault(); save(true); return; }
    if (mod && e.key.toLowerCase() === 'z') {
      e.preventDefault();
      if (e.shiftKey) redo(); else undo();
      return;
    }
    if (mod && e.key.toLowerCase() === 'y') { e.preventDefault(); redo(); return; }
    if (mod && e.key.toLowerCase() === 'd') { e.preventDefault(); duplicateSelected(); return; }

    if (e.key === 'Delete' || e.key === 'Backspace') {
      if (canvas.getActiveObject()) { e.preventDefault(); deleteSelected(); }
      return;
    }

    const step = e.shiftKey ? 10 : 1;
    const sel = canvas.getActiveObject();
    if (!sel) return;
    const picked = canvas.getActiveObjects().filter((o) => o.type === 'componentRect');
    if (!picked.length) return;

    let dx = 0, dy = 0;
    if (e.key === 'ArrowLeft') dx = -step;
    else if (e.key === 'ArrowRight') dx = step;
    else if (e.key === 'ArrowUp') dy = -step;
    else if (e.key === 'ArrowDown') dy = step;
    else return;

    e.preventDefault();
    const wasGroup = sel.type === 'activeSelection';
    if (wasGroup) canvas.discardActiveObject();
    rootsOf(picked).forEach((o) => moveSubtreeBy(o, dx, dy));
    if (wasGroup) canvas.setActiveObject(new fabric.ActiveSelection(picked, { canvas }));
    canvas.requestRenderAll();
    renderLayers();
    syncInspector();
    markDirty();
    commitHistory('nudge');
  });
}

/* ---------- 保存 ---------- */

function setSaveState(s) {
  currentSave = s;
  const el = document.getElementById('save-state');
  const txt = document.getElementById('save-text');
  el.className = 'save-state ' + ({ saved: 'ok', dirty: 'dirty', saving: 'saving', error: 'error' }[s] || '');
  txt.textContent = { saved: '已保存', dirty: '未保存', saving: '保存中…', error: '保存失败' }[s];
}

function markDirty() {
  setSaveState('dirty');
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => save(false), 700);
}

let savingNow = false;
let pendingSave = false;

async function save(manual) {
  clearTimeout(saveTimer);
  if (savingNow) { pendingSave = true; return; }
  savingNow = true;
  pendingSave = false;
  setSaveState('saving');
  const payload = {
    name: page.name,
    width: page.width,
    height: page.height,
    components: serializePage(),
  };
  try {
    const updated = await call('UpdatePage', pageId, payload);
    page = { ...page, ...updated };
    setSaveState(pendingSave ? 'dirty' : 'saved');
    if (manual) toast('已保存', 'ok');
  } catch (e) {
    setSaveState('error');
    toast(e.message, 'err');
  } finally {
    savingNow = false;
    if (pendingSave) { pendingSave = false; save(false); }
  }
}

window.addEventListener('beforeunload', (e) => {
  if (currentSave === 'dirty' || currentSave === 'saving') {
    e.preventDefault();
    e.returnValue = '';
  }
});

if (!pageId) location.href = '/';
else init();
