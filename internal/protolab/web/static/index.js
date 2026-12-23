const PRESETS = [
  { name: 'iPhone', w: 375, h: 812 },
  { name: 'Android', w: 360, h: 800 },
  { name: 'iPad', w: 768, h: 1024 },
  { name: '桌面', w: 1440, h: 900 },
];

let projects = [];

function openNewProject() {
  document.getElementById('np-name').value = '';
  setSize(375, 812);
  renderPresets();
  openModal('m-new');
  setTimeout(() => document.getElementById('np-name').focus(), 60);
}

function setSize(w, h) {
  document.getElementById('np-w').value = w;
  document.getElementById('np-h').value = h;
  document.querySelectorAll('#np-presets .preset').forEach((p) => {
    p.classList.toggle('on', +p.dataset.w === w && +p.dataset.h === h);
  });
}

function renderPresets() {
  const box = document.getElementById('np-presets');
  box.innerHTML = '';
  PRESETS.forEach((p) => {
    const b = document.createElement('button');
    b.className = 'preset';
    b.dataset.w = p.w;
    b.dataset.h = p.h;
    b.textContent = `${p.name} ${p.w}×${p.h}`;
    b.onclick = () => setSize(p.w, p.h);
    box.appendChild(b);
  });
  setSize(+document.getElementById('np-w').value, +document.getElementById('np-h').value);
}

async function createProject() {
  const name = document.getElementById('np-name').value.trim();
  const width = +document.getElementById('np-w').value;
  const height = +document.getElementById('np-h').value;
  if (!name) { toast('请填写项目名称', 'err'); return; }
  if (!(width > 0 && height > 0)) { toast('请填写有效的尺寸', 'err'); return; }
  const btn = document.getElementById('np-submit');
  btn.disabled = true;
  try {
    const p = await call('CreateProject', name, width, height);
    closeModal('m-new');
    toast('项目已创建', 'ok');
    location.href = `/project.html?id=${p.id}`;
  } catch (e) {
    toast(e.message, 'err');
    btn.disabled = false;
  }
}

/* ---------- 导入 JSON ---------- */

let pendingImport = null; // 待确认导入的导出文件内容

function pickImportFile() {
  const input = document.getElementById('import-file');
  input.value = ''; // 清空后才能连续选择同一个文件
  input.click();
}

async function onImportFile(e) {
  const file = (e.target.files || [])[0];
  if (!file) return;

  let data;
  try {
    data = JSON.parse(await file.text());
  } catch {
    toast('文件内容不是合法的 JSON', 'err');
    return;
  }
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    toast('文件内容不是合法的 JSON', 'err');
    return;
  }
  if (data.format !== 'protolab.export.v1') {
    toast('这不是 Protolab 导出的 JSON 文件', 'err');
    return;
  }

  const pages = (Array.isArray(data.pages) ? data.pages : []).filter((pg) => pg && typeof pg === 'object');
  if (!pages.length) {
    toast('文件里没有可导入的页面', 'err');
    return;
  }

  pendingImport = { data, rawName: suggestName(data, file.name) };
  document.getElementById('im-file').textContent = file.name;
  document.getElementById('im-meta').textContent = importMeta(pages, data);
  document.getElementById('im-name').value = uniqueProjectName(pendingImport.rawName);
  document.getElementById('im-submit').disabled = false;
  updateImportNote();
  openModal('m-import');
  setTimeout(() => document.getElementById('im-name').select(), 60);
}

// 项目名优先用文件里的，没有就退回文件名（去掉导出时的时间后缀）
function suggestName(data, filename) {
  const fromFile = data.project && typeof data.project.name === 'string' ? data.project.name.trim() : '';
  if (fromFile) return fromFile;
  const stem = filename.replace(/\.json$/i, '').replace(/-export-\d{8}-\d{4}$/, '').trim();
  return stem || '导入的项目';
}

function importMeta(pages, data) {
  const comps = pages.reduce((n, pg) => n + (Array.isArray(pg.components) ? pg.components.length : 0), 0);
  const first = pages[0] || {};
  const w = Math.round(Number(data.project && data.project.width) || Number(first.width) || 0);
  const h = Math.round(Number(data.project && data.project.height) || Number(first.height) || 0);
  return `${pages.length} 个页面 · ${comps} 个组件${w > 0 && h > 0 ? ` · ${w}×${h}` : ''}`;
}

// 与后端 uniqueProjectName 保持一致：重名时追加 " 2"、" 3"，
// 名字本身是上次自动编号的结果时从词干重新编号，避免 "原型 2 2"
function uniqueProjectName(name) {
  const taken = new Set(projects.map((p) => p.name));
  if (!taken.has(name)) return name;
  let stem = name;
  const m = /^(.*?)\s+\d+$/.exec(name);
  if (m && m[1] && taken.has(m[1])) stem = m[1];
  for (let i = 2; ; i++) {
    const cand = `${stem} ${i}`;
    if (!taken.has(cand)) return cand;
  }
}

function updateImportNote() {
  const el = document.getElementById('im-note');
  const name = document.getElementById('im-name').value.trim();
  if (!name) {
    el.className = 'imp-note warn';
    el.textContent = '请填写项目名称。';
    return;
  }
  if (projects.some((p) => p.name === name)) {
    el.className = 'imp-note warn';
    el.textContent = `已有同名项目「${name}」，导入后会保存为「${uniqueProjectName(name)}」，不会覆盖原项目；页面和组件都会重新生成 ID，父子关系一并保留。`;
    return;
  }
  el.className = 'imp-note';
  el.textContent = '导入后是一个独立的新项目：页面和组件都会重新生成 ID，父子关系一并保留，与原项目互不影响；遇到同名项目会自动编号。';
}

async function submitImport() {
  if (!pendingImport) return;
  const name = document.getElementById('im-name').value.trim();
  if (!name) { toast('请填写项目名称', 'err'); return; }
  const btn = document.getElementById('im-submit');
  btn.disabled = true;
  try {
    const payload = { ...pendingImport.data, project: { ...(pendingImport.data.project || {}), name } };
    const p = await call('ImportProject', payload);
    closeModal('m-import');
    pendingImport = null;
    // 提示放到项目页展示，否则会被这里的跳转冲掉
    const q = p.name === name ? 'imported=1' : 'imported=1&renamed=1';
    location.href = `/project.html?id=${p.id}&${q}`;
  } catch (e) {
    toast(e.message, 'err');
    btn.disabled = false;
  }
}

function projectCard(p) {
  const card = document.createElement('div');
  card.className = 'project-card';
  card.onclick = () => (location.href = `/project.html?id=${p.id}`);

  const thumb = document.createElement('div');
  thumb.className = 'project-thumb';
  const first = (p.pages || [])[0];
  if (first) {
    thumb.appendChild(renderMini(first, 150, 122));
  } else {
    thumb.innerHTML = '<span class="muted" style="font-size:12px">还没有页面</span>';
  }
  card.appendChild(thumb);

  const body = document.createElement('div');
  body.className = 'project-body';

  const title = document.createElement('div');
  title.className = 'project-title';
  title.innerHTML = `<span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${escapeHtml(p.name)}</span>`;
  const actions = document.createElement('div');
  actions.className = 'card-actions';
  const del = document.createElement('button');
  del.className = 'btn btn-sm btn-ghost btn-danger';
  del.title = '删除项目';
  del.textContent = '删除';
  del.style.height = '22px';
  del.style.fontSize = '11px';
  del.style.padding = '0 6px';
  del.onclick = (e) => { e.stopPropagation(); removeProject(p); };
  actions.appendChild(del);
  title.appendChild(actions);
  body.appendChild(title);

  const meta = document.createElement('div');
  meta.className = 'project-meta';
  const comps = (p.pages || []).reduce((n, pg) => n + (pg.components || []).length, 0);
  meta.innerHTML = `<span class="badge">${(p.pages || []).length} 页面</span>
    <span class="badge">${comps} 组件</span>
    <span>${timeAgo(p.updatedAt)}</span>`;
  body.appendChild(meta);

  card.appendChild(body);
  return card;
}

async function removeProject(p) {
  if (!confirm(`确定删除项目「${p.name}」？此操作不可恢复。`)) return;
  try {
    await call('DeleteProject', p.id);
    toast('已删除', 'ok');
    load();
  } catch (e) { toast(e.message, 'err'); }
}

async function load() {
  const list = document.getElementById('list');
  try {
    projects = await call('ListProjects');
  } catch (e) {
    list.innerHTML = `<div class="empty" style="grid-column:1/-1"><h3>加载失败</h3><p>${escapeHtml(e.message)}</p></div>`;
    return;
  }
  list.innerHTML = '';
  if (!projects.length) {
    list.innerHTML = `<div class="empty" style="grid-column:1/-1">
      <h3>还没有项目</h3>
      <p>创建第一个项目，或导入之前导出的 JSON。</p>
      <div class="empty-actions">
        <button class="btn" onclick="pickImportFile()">⤒ 导入 JSON</button>
        <button class="btn btn-primary" onclick="openNewProject()">＋ 新建项目</button>
      </div>
    </div>`;
    return;
  }
  projects.forEach((p) => list.appendChild(projectCard(p)));
}

document.getElementById('np-name').addEventListener('keydown', (e) => {
  if (e.key === 'Enter') createProject();
});

document.getElementById('import-file').addEventListener('change', onImportFile);
document.getElementById('im-name').addEventListener('input', updateImportNote);
document.getElementById('im-name').addEventListener('keydown', (e) => {
  if (e.key === 'Enter') submitImport();
});

load();
