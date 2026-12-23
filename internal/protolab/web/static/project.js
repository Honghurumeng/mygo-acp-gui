let project = null;
let sel = {}; // pageId -> Set(componentId)

const pid = qs('id');

async function load() {
  try {
    project = await call('GetProject', pid);
  } catch (e) {
    document.getElementById('pages').innerHTML =
      `<div class="empty" style="grid-column:1/-1"><h3>找不到项目</h3><p>${escapeHtml(e.message)}</p><a class="btn" href="/">返回项目列表</a></div>`;
    return;
  }
  document.title = `${project.name} · Protolab`;
  document.getElementById('pj-name').textContent = project.name;
  document.getElementById('h-title').textContent = project.name;
  renderSummary();
  renderPages();
  if (qs('imported')) {
    toast(qs('renamed') ? `项目重名，已保存为「${project.name}」` : `已导入项目「${project.name}」`, 'ok');
    // 去掉一次性参数，刷新时不再重复提示
    history.replaceState(null, '', `${location.pathname}?id=${pid}`);
  }
}

function renderSummary() {
  const pages = project.pages || [];
  const comps = pages.reduce((n, p) => n + (p.components || []).length, 0);
  document.getElementById('summary').innerHTML = `
    <div class="stat"><span class="k">页面尺寸</span><span class="v">${project.width} × ${project.height}</span></div>
    <div class="stat"><span class="k">页面</span><span class="v">${pages.length}</span></div>
    <div class="stat"><span class="k">组件</span><span class="v">${comps}</span></div>
    <div class="stat"><span class="k">创建时间</span><span class="v" style="font-size:13px;font-weight:500">${timeAgo(project.createdAt)}</span></div>
    <div class="stat"><span class="k">最近更新</span><span class="v" style="font-size:13px;font-weight:500">${timeAgo(project.updatedAt)}</span></div>
  `;
}

function renderPages() {
  const box = document.getElementById('pages');
  box.innerHTML = '';
  (project.pages || []).forEach((pg) => box.appendChild(pageCard(pg)));

  const add = document.createElement('div');
  add.className = 'new-card';
  add.innerHTML = '<div class="txt"><span class="plus">＋</span><span>新建页面</span></div>';
  add.onclick = openNewPage;
  box.appendChild(add);
}

function pageCard(pg) {
  const el = document.createElement('div');
  el.className = 'page-card';

  const thumb = document.createElement('div');
  thumb.className = 'thumb';
  thumb.appendChild(renderMini(pg, 150, 186));
  thumb.onclick = () => (location.href = `/editor.html?pageId=${pg.id}`);
  el.appendChild(thumb);

  const body = document.createElement('div');
  body.className = 'body';

  const info = document.createElement('div');
  info.style.cssText = 'flex:1;min-width:0';
  info.innerHTML = `<div class="name">${escapeHtml(pg.name)}</div>
    <div class="sub">${pg.width}×${pg.height} · ${(pg.components || []).length} 组件</div>`;
  body.appendChild(info);

  const open = document.createElement('button');
  open.className = 'btn btn-sm';
  open.textContent = '打开';
  open.onclick = () => (location.href = `/editor.html?pageId=${pg.id}`);
  body.appendChild(open);

  const more = document.createElement('button');
  more.className = 'btn btn-sm btn-ghost';
  more.textContent = '⋯';
  more.title = '页面设置';
  more.onclick = () => pageMenu(pg);
  body.appendChild(more);

  el.appendChild(body);
  return el;
}

async function pageMenu(pg) {
  openPageModal(pg);
}

/* ---------- 新建 / 编辑页面 ---------- */

let editingPage = null;
let autoName = ''; // 由「复制自」自动填出来的名称，用户改过就不再覆盖

function openNewPage() {
  openPageModal(null);
}

function openPageModal(pg) {
  editingPage = pg;
  const create = !pg;
  const pages = project.pages || [];

  document.getElementById('mp-title').textContent = pg ? '页面设置' : '新建页面';
  document.getElementById('mp-submit').textContent = pg ? '保存' : '创建并编辑';
  document.getElementById('mp-del').style.display = pg ? '' : 'none';
  document.getElementById('mp-dup').style.display = pg ? '' : 'none';

  // 「复制自」只在新建时出现，且项目里至少已有一个页面才有意义
  const copyWrap = document.getElementById('mp-copy-wrap');
  copyWrap.style.display = create && pages.length ? '' : 'none';
  if (create && pages.length) {
    fillCopyOptions(pages);
    document.getElementById('npag-copy').value = '';
  }

  autoName = '';
  document.getElementById('npag-name').value = pg ? pg.name : '';
  document.getElementById('npag-w').value = pg ? pg.width : project.width;
  document.getElementById('npag-h').value = pg ? pg.height : project.height;
  document.getElementById('mp-note').textContent = pg
    ? '修改画布尺寸后，页面内组件坐标保持不变。'
    : '默认沿用项目的页面尺寸，可自行调整。';
  openModal('m-page');
  setTimeout(() => document.getElementById('npag-name').focus(), 60);
}

function fillCopyOptions(pages) {
  const el = document.getElementById('npag-copy');
  el.innerHTML = '<option value="">空白页面</option>';
  pages.forEach((pg) => {
    const o = document.createElement('option');
    o.value = pg.id;
    const n = (pg.components || []).length;
    o.textContent = `${pg.name} · ${pg.width}×${pg.height} · ${n} 个组件`;
    el.appendChild(o);
  });
}

// 「X 副本」「X 副本 2」都归一到「X 副本」，再加编号避免层层叠加
function copyName(base) {
  const stem = base.replace(/ 副本( \d+)?$/, '');
  return uniquePageName(`${stem} 副本`);
}

function uniquePageName(name) {
  const taken = new Set((project.pages || []).map((p) => p.name));
  if (!taken.has(name)) return name;
  for (let i = 2; ; i++) {
    const cand = `${name} ${i}`;
    if (!taken.has(cand)) return cand;
  }
}

function onCopySourceChange() {
  const id = document.getElementById('npag-copy').value;
  const src = (project.pages || []).find((p) => p.id === id);
  const nameEl = document.getElementById('npag-name');
  const note = document.getElementById('mp-note');

  if (!src) {
    if (!nameEl.value.trim() || nameEl.value === autoName) nameEl.value = '';
    document.getElementById('npag-w').value = project.width;
    document.getElementById('npag-h').value = project.height;
    note.textContent = '默认沿用项目的页面尺寸，可自行调整。';
    autoName = '';
    return;
  }

  autoName = copyName(src.name);
  if (!nameEl.value.trim() || nameEl.value === autoName) {
    nameEl.value = autoName;
  }
  document.getElementById('npag-w').value = src.width;
  document.getElementById('npag-h').value = src.height;

  const n = (src.components || []).length;
  note.textContent = n
    ? `将复制「${src.name}」的 ${n} 个组件（含名称、备注、颜色与位置），源页面不受影响。`
    : `「${src.name}」暂无组件，只沿用它的画布尺寸。`;
}

// 名称输入后就不再被「复制自」覆盖
document.getElementById('npag-name').addEventListener('input', () => {
  autoName = '';
});

async function submitPage() {
  const name = document.getElementById('npag-name').value.trim();
  const width = +document.getElementById('npag-w').value;
  const height = +document.getElementById('npag-h').value;
  if (!(width > 0 && height > 0)) { toast('请填写有效的尺寸', 'err'); return; }
  try {
    if (editingPage) {
      await call('UpdatePage', editingPage.id, { name: name || editingPage.name, width, height });
      closeModal('m-page');
      toast('已保存', 'ok');
      load();
    } else {
      const copyFrom = document.getElementById('npag-copy').value;
      const pg = await call('CreatePage', pid, copyFrom || '', name, width, height);
      location.href = `/editor.html?pageId=${pg.id}`;
    }
  } catch (e) { toast(e.message, 'err'); }
}

// 页面设置里的「复制为副本」：直接以当前页为模板新建一页并打开
async function duplicateCurrentPage() {
  if (!editingPage) return;
  const btn = document.getElementById('mp-dup');
  btn.disabled = true;
  try {
    const pg = await call('CreatePage', pid, editingPage.id, copyName(editingPage.name), editingPage.width, editingPage.height);
    closeModal('m-page');
    toast('已复制为副本', 'ok');
    location.href = `/editor.html?pageId=${pg.id}`;
  } catch (e) {
    toast(e.message, 'err');
    btn.disabled = false;
  }
}

async function deleteCurrentPage() {
  if (!editingPage) return;
  if (!confirm(`确定删除页面「${editingPage.name}」及其所有组件？此操作不可恢复。`)) return;
  try {
    await call('DeletePage', editingPage.id);
    closeModal('m-page');
    toast('页面已删除', 'ok');
    load();
  } catch (e) { toast(e.message, 'err'); }
}

/* ---------- 编辑项目 ---------- */

function openRename() {
  document.getElementById('rn-name').value = project.name;
  document.getElementById('rn-w').value = project.width;
  document.getElementById('rn-h').value = project.height;
  openModal('m-rename');
}

async function saveProject() {
  const name = document.getElementById('rn-name').value.trim();
  const width = +document.getElementById('rn-w').value;
  const height = +document.getElementById('rn-h').value;
  if (!name) { toast('请填写项目名称', 'err'); return; }
  try {
    await call('UpdateProject', pid, name, width, height);
    closeModal('m-rename');
    toast('已保存', 'ok');
    load();
  } catch (e) { toast(e.message, 'err'); }
}

/* ---------- 导出 ---------- */

function openExport() {
  sel = {};
  (project.pages || []).forEach((pg) => {
    sel[pg.id] = new Set((pg.components || []).map((c) => c.id));
  });
  buildTree();
  updateCount();
  openModal('m-export');
}

function buildTree() {
  const tree = document.getElementById('ex-tree');
  tree.innerHTML = '';
  const pages = project.pages || [];
  if (!pages.length) {
    tree.innerHTML = '<div style="padding:24px;text-align:center;color:var(--text-3);font-size:13px">还没有页面可导出</div>';
    return;
  }

  pages.forEach((pg) => {
    const group = document.createElement('div');
    group.className = 'tree-group';

    const head = document.createElement('div');
    head.className = 'tree-page';

    const caret = document.createElement('span');
    caret.className = 'caret';
    caret.textContent = '▼';
    caret.onclick = (e) => { e.stopPropagation(); group.classList.toggle('collapsed'); };
    head.appendChild(caret);

    const cb = document.createElement('input');
    cb.type = 'checkbox';
    cb.onclick = (e) => {
      e.stopPropagation();
      const on = cb.checked;
      sel[pg.id] = on ? new Set((pg.components || []).map((c) => c.id)) : new Set();
      group.querySelectorAll('.tree-comp input').forEach((i) => (i.checked = on));
      updateCount();
    };
    head.appendChild(cb);

    const label = document.createElement('span');
    label.textContent = pg.name;
    head.appendChild(label);

    const dims = document.createElement('span');
    dims.className = 'dims';
    dims.textContent = `${pg.width}×${pg.height} · ${(pg.components || []).length} 组件`;
    head.appendChild(dims);

    head.onclick = () => { cb.checked = !cb.checked; cb.onclick({ stopPropagation() {}, target: cb }); };
    group.appendChild(head);

    const compsBox = document.createElement('div');
    compsBox.className = 'tree-comps';
    (pg.components || []).forEach((c) => {
      const row = document.createElement('label');
      row.className = 'tree-comp';

      const ccb = document.createElement('input');
      ccb.type = 'checkbox';
      ccb.checked = true;
      ccb.onchange = () => {
        if (ccb.checked) sel[pg.id].add(c.id); else sel[pg.id].delete(c.id);
        updateCount();
      };
      row.appendChild(ccb);

      const sw = document.createElement('span');
      sw.className = 'swatch';
      sw.style.background = c.fill;
      row.appendChild(sw);

      const nm = document.createElement('span');
      nm.className = 'nm';
      nm.textContent = c.name;
      row.appendChild(nm);

      if (c.note) {
        const nd = document.createElement('span');
        nd.style.cssText = 'width:5px;height:5px;border-radius:50%;background:#f0a500;flex:none';
        row.title = c.note;
        row.appendChild(nd);
      }

      const cd = document.createElement('span');
      cd.className = 'dims';
      cd.textContent = `${Math.round(c.w)}×${Math.round(c.h)}${c.shape === 'rounded' ? ' · R' + Math.round(c.radius || 0) : ''}`;
      row.appendChild(cd);

      compsBox.appendChild(row);
    });

    if (!(pg.components || []).length) {
      const none = document.createElement('div');
      none.className = 'tree-comp';
      none.style.color = 'var(--text-3)';
      none.textContent = '（该页面暂无组件）';
      compsBox.appendChild(none);
    }

    group.appendChild(compsBox);
    tree.appendChild(group);
  });
}

function updateCount() {
  let total = 0, picked = 0;
  const pages = project.pages || [];
  pages.forEach((pg) => {
    const n = (pg.components || []).length;
    total += n;
    picked += Math.min(sel[pg.id] ? sel[pg.id].size : 0, n);
    const cb = document.querySelectorAll('#ex-tree .tree-page input')[pages.indexOf(pg)];
    if (cb) {
      cb.checked = n > 0 ? sel[pg.id].size === n : false;
      cb.indeterminate = n > 0 && sel[pg.id].size > 0 && sel[pg.id].size < n;
    }
  });
  document.getElementById('ex-count').textContent = `${picked} / ${total} 个组件`;
  const all = document.getElementById('ex-all');
  all.checked = total > 0 && picked === total;
  all.indeterminate = picked > 0 && picked < total;
  document.getElementById('ex-submit').disabled = picked === 0;
}

document.getElementById('ex-all').addEventListener('change', (e) => {
  const on = e.target.checked;
  (project.pages || []).forEach((pg) => {
    sel[pg.id] = on ? new Set((pg.components || []).map((c) => c.id)) : new Set();
  });
  document.querySelectorAll('#ex-tree .tree-comp input').forEach((i) => (i.checked = on));
  updateCount();
});

async function doExport() {
  const pages = (project.pages || [])
    .filter((pg) => (sel[pg.id] ? sel[pg.id].size : 0) > 0)
    .map((pg) => ({ pageId: pg.id, componentIds: [...sel[pg.id]] }));

  if (!pages.length) { toast('请至少选择一个组件', 'err'); return; }

  const btn = document.getElementById('ex-submit');
  btn.disabled = true;
  try {
    const file = await call('Export', pid, { pages });
    downloadBlob(new Blob([file.content], { type: 'application/json;charset=utf-8' }), file.filename);
    closeModal('m-export');
    toast('已导出 JSON 文件', 'ok');
  } catch (e) {
    toast(e.message, 'err');
  } finally {
    btn.disabled = false;
  }
}

if (!pid) {
  location.href = '/';
} else {
  load();
}
