/* 共享工具：绑定调用、提示、弹窗、页面缩略图渲染 */

// call 调用 Go 侧绑定的 Protolab 服务方法（无 HTTP、无端口）。
function call(method, ...args) {
  if (!window.mygo || typeof window.mygo.call !== 'function') {
    return Promise.reject(new Error('Protolab 只在 ACP GUI 中可用'));
  }
  return window.mygo.call('Protolab.' + method, ...args);
}

/* 宿主主题：ACP GUI 在首次加载时通过 query 传入 dark/light，之后用 Eval 更新。 */
const HOST_THEME_KEY = 'protolab.hostTheme';

function applyHostTheme(theme) {
  const dark = theme === 'dark' || (theme !== 'light' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
}

(function initHostTheme() {
  const q = new URLSearchParams(location.search).get('hostTheme');
  if (q === 'dark' || q === 'light') {
    try { localStorage.setItem(HOST_THEME_KEY, q); } catch {}
  }
  let stored = 'system';
  try { stored = localStorage.getItem(HOST_THEME_KEY) || 'system'; } catch {}
  applyHostTheme(stored);
  if (stored === 'system' && window.matchMedia) {
    window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => applyHostTheme('system'));
  }
})();

window.__protolabHost = function (state) {
  if (!state) return;
  if (state.theme === 'dark' || state.theme === 'light' || state.theme === 'system') {
    try { localStorage.setItem(HOST_THEME_KEY, state.theme); } catch {}
    applyHostTheme(state.theme);
  }
};

function toast(msg, type = '') {
  let root = document.getElementById('toast-root');
  if (!root) {
    root = document.createElement('div');
    root.id = 'toast-root';
    document.body.appendChild(root);
  }
  const el = document.createElement('div');
  el.className = 'toast ' + type;
  el.textContent = msg;
  root.appendChild(el);
  setTimeout(() => {
    el.style.transition = 'opacity .2s, transform .2s';
    el.style.opacity = '0';
    el.style.transform = 'translateY(-6px)';
    setTimeout(() => el.remove(), 220);
  }, 2200);
}

function escapeHtml(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  }[c]));
}

function qs(name) {
  return new URLSearchParams(location.search).get(name);
}

function openModal(id) {
  const m = document.getElementById(id);
  if (m) m.classList.add('open');
}
function closeModal(id) {
  const m = document.getElementById(id);
  if (m) m.classList.remove('open');
}
// 点击遮罩关闭
document.addEventListener('click', (e) => {
  if (e.target.classList && e.target.classList.contains('modal-mask')) {
    e.target.classList.remove('open');
  }
});
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') document.querySelectorAll('.modal-mask.open').forEach((m) => m.classList.remove('open'));
});

/* 用 DOM 按比例还原页面，生成缩略图 */
function renderMini(page, maxW, maxH) {
  const pw = page.width || 375, ph = page.height || 812;
  const scale = Math.min(maxW / pw, maxH / ph, 1);
  const el = document.createElement('div');
  el.className = 'mini';
  el.style.width = Math.round(pw * scale) + 'px';
  el.style.height = Math.round(ph * scale) + 'px';
  (page.components || []).forEach((c) => {
    const d = document.createElement('div');
    d.className = 'c';
    const rx = c.shape === 'rounded' ? Math.min(c.radius || 0, Math.min(c.w, c.h) / 2) : (c.radius || 0);
    d.style.cssText = [
      `left:${c.x * scale}px`,
      `top:${c.y * scale}px`,
      `width:${Math.max(c.w * scale, 1)}px`,
      `height:${Math.max(c.h * scale, 1)}px`,
      `background:${c.fill}`,
      `border-radius:${rx * scale}px`,
      `opacity:${c.opacity == null ? 1 : c.opacity}`,
      `transform:rotate(${c.rotation || 0}deg)`,
    ].join(';');
    el.appendChild(d);
  });
  return el;
}

function timeAgo(iso) {
  if (!iso) return '';
  const t = new Date(iso).getTime();
  const d = Date.now() - t;
  if (d < 60e3) return '刚刚';
  if (d < 3600e3) return Math.floor(d / 60e3) + ' 分钟前';
  if (d < 86400e3) return Math.floor(d / 3600e3) + ' 小时前';
  if (d < 30 * 86400e3) return Math.floor(d / 86400e3) + ' 天前';
  const dt = new Date(iso);
  return `${dt.getFullYear()}-${String(dt.getMonth() + 1).padStart(2, '0')}-${String(dt.getDate()).padStart(2, '0')}`;
}

function downloadBlob(blob, filename) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 4000);
}
