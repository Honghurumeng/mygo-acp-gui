/* Protolab UI 语言：源文案是中文；ACP GUI 语言为英文时，在页面上翻译成英文。
   不改动项目/页面/组件等用户数据之外的结构，只翻译匹配到的界面文案。 */

(function () {
  const DICT = {
    'Protolab · 原型设计': 'Protolab · Prototyping',
    '项目': 'Projects',
    '项目详情 · Protolab': 'Project · Protolab',
    '编辑器 · Protolab': 'Editor · Protolab',
    '⤒ 导入 JSON': '⤒ Import JSON',
    '＋ 新建项目': '＋ New project',
    '原型项目': 'Prototype projects',
    '用基础组件快速搭出页面，随时导出为 JSON 结构文档。': 'Sketch pages with basic components and export them as JSON whenever you like.',
    '新建项目': 'New project',
    '导入项目': 'Import project',
    '项目名称': 'Project name',
    '默认页面尺寸': 'Default page size',
    '宽（px）': 'Width (px)',
    '高（px）': 'Height (px)',
    '取消': 'Cancel',
    '创建': 'Create',
    '导入并打开': 'Import and open',
    '例如：电商 App 原型': 'e.g. E-commerce app prototype',
    '例如：首页、商品详情': 'e.g. Home, Product details',
    '删除': 'Delete',
    '删除项目': 'Delete project',
    '导入的项目': 'Imported project',
    '已删除': 'Deleted',
    '项目已创建': 'Project created',
    '请填写项目名称': 'Enter a project name',
    '请填写项目名称。': 'Enter a project name.',
    '请填写有效的尺寸': 'Enter a valid size',
    '文件内容不是合法的 JSON': 'The file is not valid JSON',
    '文件里没有可导入的页面': 'The file contains no pages to import',
    '这不是 Protolab 导出的 JSON 文件': 'This is not a Protolab export file',
    '桌面': 'Desktop',
    '导入后是一个独立的新项目：页面和组件都会重新生成 ID，父子关系一并保留，与原项目互不影响；遇到同名项目会自动编号。': 'The import creates an independent project: pages and components get fresh IDs, parent/child relations are kept, and the original project is untouched. A duplicate name is numbered automatically.',
    '还没有页面': 'No pages yet',
    '加载失败': 'Failed to load',
    '还没有项目': 'No projects yet',
    '创建第一个项目，或导入之前导出的 JSON。': 'Create your first project or import a previously exported JSON file.',
    '重命名': 'Rename',
    '⤓ 导出 JSON': '⤓ Export JSON',
    '＋ 新建页面': '＋ New page',
    '页面列表 — 点击任意页面进入编辑': 'Pages — click a page to edit it',
    '新建页面': 'New page',
    '页面设置': 'Page settings',
    '复制自': 'Copy from',
    '空白页面': 'Blank page',
    '页面名称': 'Page name',
    '默认沿用项目的页面尺寸，可自行调整。': 'Defaults to the project page size; you can adjust it.',
    '删除页面': 'Delete page',
    '复制为副本': 'Duplicate page',
    '创建并编辑': 'Create and edit',
    '编辑项目': 'Edit project',
    '默认页面宽（px）': 'Default page width (px)',
    '默认页面高（px）': 'Default page height (px)',
    '仅影响之后新建页面的默认尺寸，已有页面尺寸不变。': 'Only affects new pages; existing page sizes stay unchanged.',
    '保存': 'Save',
    '导出 JSON': 'Export JSON',
    '全选': 'Select all',
    '0 / 0 个组件': '0 / 0 components',
    '导出内容包含：项目信息、所选页面的画布尺寸，以及每个组件的名称、形状、圆角、颜色、宽高、坐标（x / y）、旋转与透明度。': 'The export includes project info, the canvas size of selected pages, and each component\'s name, shape, radius, color, size, x/y position, rotation and opacity.',
    '下载 JSON': 'Download JSON',
    '还没有页面可导出': 'No pages to export yet',
    '还没有组件。': 'No components yet.',
    '从上方组件库点击添加。': 'Click a component in the palette above to add one.',
    '拖到这里移到顶层': 'Drop here to move to top level',
    '打开': 'Open',
    '已保存': 'Saved',
    '保存中…': 'Saving…',
    '保存失败': 'Save failed',
    '未保存': 'Unsaved',
    '← 返回项目': '← Back to project',
    '组件库': 'Components',
    '点击添加': 'Click to add',
    '图层': 'Layers',
    '撤销（⌘Z）': 'Undo (⌘Z)',
    '撤销': 'Undo',
    '重做（⇧⌘Z）': 'Redo (⇧⌘Z)',
    '重做': 'Redo',
    '页面不存在': 'Page not found',
    '找不到项目': 'Project not found',
    '返回项目列表': 'Back to projects',
    '已删除页面': 'Page deleted',
    '页面已删除': 'Page deleted',
    '已复制为副本': 'Duplicated',
    '已导出 JSON 文件': 'JSON file exported',
    '请至少选择一个组件': 'Select at least one component',
    '修改画布尺寸后，页面内组件坐标保持不变。': 'Changing the canvas size keeps component coordinates unchanged.',
    '页面设置': 'Page settings',
    '还没有页面可导出': 'No pages to export yet',
    '（该页面暂无组件）': '（This page has no components）',
    '组件属性': 'Component properties',
    '多选': 'Multi-selection',
    '选区范围': 'Selection bounds',
    '对齐': 'Align',
    '分布': 'Distribute',
    '删除所选': 'Delete selected',
    '页面设置': 'Page settings',
    '页面名称': 'Page name',
    '快捷键': 'Shortcuts',
    '删除所选　': 'Delete selected　',
    '复制': 'Duplicate',
    '置顶': 'Bring to front',
    '置底': 'Send to back',
    '名称': 'Name',
    '备注': 'Note',
    '形状': 'Shape',
    '方角': 'Square',
    '圆角': 'Rounded',
    '圆角半径': 'Corner radius',
    '颜色': 'Color',
    '宽': 'W',
    '高': 'H',
    '左边距': 'Left margin',
    '上边距': 'Top margin',
    '右边距': 'Right margin',
    '下边距': 'Bottom margin',
    'X（左）': 'X (left)',
    'Y（上）': 'Y (top)',
    '左（距父级）': 'Left (from parent)',
    '上（距父级）': 'Top (from parent)',
    '右（距父级）': 'Right (from parent)',
    '下（距父级）': 'Bottom (from parent)',
    '旋转（°）': 'Rotation (°)',
    '不透明度': 'Opacity',
    '选填：交互说明、跳转逻辑、数据来源…': 'Optional: interaction notes, navigation, data source…',
    '移出父级': 'Detach from parent',
    '左对齐': 'Align left',
    '水平居中': 'Align center',
    '右对齐': 'Align right',
    '顶对齐': 'Align top',
    '垂直居中': 'Align middle',
    '底对齐': 'Align bottom',
    '水平等距': 'Distribute horizontally',
    '垂直等距': 'Distribute vertically',
    '水平等距分布': 'Distribute horizontally',
    '垂直等距分布': 'Distribute vertically',
    '左': 'Left',
    '上': 'Top',
    '右': 'Right',
    '下': 'Bottom',
    '合并宽': 'Width',
    '合并高': 'Height',
    '矩形': 'Rectangle',
    '圆角矩形': 'Rounded rectangle',
    '按钮': 'Button',
    '输入框': 'Input',
    '图片占位': 'Image placeholder',
    '圆形': 'Circle',
    '标签': 'Label',
    '分割线': 'Divider',
    '组件': 'Component',
    '组件名称': 'Component name',
    '未命名页面': 'Untitled page',
    '父级': 'Parent',
    '含': 'Contains',
    '上': 'Top',
    '下': 'Bottom',
    '页面': 'Page',
    '（子组件）': '(child component)',
    '删除所选': 'Delete selected',
    '删除所选　': 'Delete selected　',
    '保存中…': 'Saving…',
    '请输入 #RRGGBB 格式的颜色': 'Enter a color in #RRGGBB format',
    '请先多选 3 个以上组件': 'Select at least 3 components first',
    '不能把组件放进自己的子级': 'A component cannot be placed inside its own child',
    '未命名页面': 'Untitled page',
    '项目不存在': 'Project not found',
    '页面不存在': 'Page not found',
    '项目或来源页面不存在': 'Project or source page not found',
    '项目名称不能为空': 'Project name cannot be empty',
    '不是 Protolab 导出的 JSON 文件': 'This is not a Protolab export file',
    '文件里没有可导入的页面': 'The file contains no pages to import',
    '刚': 'Just now',
    '刚刚': 'Just now',
    'shift 点击可多选，图层列表里拖动可调整层级': 'Shift-click to multi-select; drag in Layers to restructure',
    '删除所选　': 'Delete selected　',
    '（该页面暂无组件）': '(This page has no components)',
    '水平等距': 'Distribute horizontally',
    '垂直等距': 'Distribute vertically',
    '合并宽': 'Width',
    '合并高': 'Height',
    '右边距 / 下边距由页面尺寸推算，改动它会伸缩宽高，X / Y 保持不动。': 'Right/bottom margins derive from the page size; changing them resizes width/height while X/Y stay put.',
    '删除所选　': 'Delete selected　',
    '父级：': 'Parent: ',
    '页面设置': 'Page settings',
    '点击添加': 'Click to add',
    '← 返回项目': '← Back to project',
    '删除页面': 'Delete page',
    '复制为副本': 'Duplicate',
    '创建并编辑': 'Create and edit',
  };

  // Template strings that carry user data. Each match keeps the data as-is.
  const PATTERNS = [
    [/^(\d+) 个页面 · (\d+) 个组件( · \d+×\d+)?$/, '$1 pages · $2 components$3'],
    [/^(\d+) 个页面$/, '$1 pages'],
    [/^(\d+) 页面$/, '$1 pages'],
    [/^(\d+) 组件$/, '$1 components'],
    [/^(\d+) 个组件$/, '$1 components'],
    [/^(\d+) \/ (\d+) 个组件$/, '$1 / $2 components'],
    [/^(.+) · (\d+)×(\d+) · (\d+) 个组件$/, '$1 · $2×$3 · $4 components'],
    [/^(\d+)×(\d+) · (\d+) 组件$/, '$1×$2 · $3 components'],
    [/^(\d+) 分钟前$/, '$1 min ago'],
    [/^(\d+) 小时前$/, '$1 h ago'],
    [/^(\d+) 天前$/, '$1 d ago'],
    [/^刚刚$/, 'Just now'],
    [/^已有同名项目「(.+)」，导入后会保存为「(.+)」，不会覆盖原项目；页面和组件都会重新生成 ID，父子关系一并保留。$/, 'A project named “$1” already exists; it will be saved as “$2” without overwriting the original. Pages and components get new IDs and parent/child relations are kept.'],
    [/^确定删除项目「(.+)」？此操作不可恢复。$/, 'Delete project “$1”? This cannot be undone.'],
    [/^确定删除页面「(.+)」及其所有组件？此操作不可恢复。$/, 'Delete page “$1” and all its components? This cannot be undone.'],
    [/^将复制「(.+)」的 (\d+) 个组件（含名称、备注、颜色与位置），源页面不受影响。$/, 'Copies the $2 components of “$1” (name, note, color and position); the source page is untouched.'],
    [/^「(.+)」暂无组件，只沿用它的画布尺寸。$/, '“$1” has no components; only its canvas size is reused.'],
    [/^已导入项目「(.+)」$/, 'Imported project “$1”'],
    [/^项目重名，已保存为「(.+)」$/, 'Name taken; saved as “$1”'],
    [/^已删除 (\d+) 个组件（含子组件）$/, 'Deleted $1 components (including children)'],
    [/^含 (\d+) 个子组件$/, 'Contains $1 child components'],
    [/^(\d+) 个子组件会跟随移动；在图层列表里拖动可以调整父子关系。$/, '$1 child components move along; drag in Layers to change the hierarchy.'],
    [/^父级：(.+)$/, 'Parent: $1'],
    [/^父级「(.+)」$/, 'Parent “$1”'],
    [/^左 \/ 上 \/ 右 \/ 下 都以(.+)为参照；改动会伸缩宽高，左 \/ 上 基准点保持不动。$/, 'Left/top/right/bottom are relative to $1; changing them resizes width/height while the left/top anchor stays put.'],
    [/^已选择 (\d+) 个组件，对齐与分布以选区边界为参照；拖动时会带着各自的子组件一起移动。$/, '$1 components selected; align and distribute use the selection bounds, and dragging moves their children too.'],
    [/^对齐（相对页面）$/, 'Align (to page)'],
    [/^对齐（相对父级）$/, 'Align (to parent)'],
    [/^左 \/ 上 \/ 右 \/ 下/, 'Left / top / right / bottom'],
  ];

  const CJK = /[\u4e00-\u9fff]/;
  let english = false;

  function translateRaw(s) {
    if (!english || !CJK.test(s)) return s;
    const m = /^(\s*)([\s\S]*?)(\s*)$/.exec(s);
    const key = m[2];
    if (Object.prototype.hasOwnProperty.call(DICT, key)) return m[1] + DICT[key] + m[3];
    for (const [re, out] of PATTERNS) {
      if (re.test(key)) return m[1] + key.replace(re, out) + m[3];
    }
    return s;
  }

  window.tr = translateRaw;

  const textSrc = new WeakMap();
  const textDst = new WeakMap();
  const attrState = new WeakMap(); // element -> Map(attr -> {src, dst})
  const ATTRS = ['placeholder', 'title', 'aria-label', 'alt'];

  function translateText(node, force) {
    const raw = node.nodeValue;
    if (!force) {
      const dst = textDst.get(node);
      if (dst !== undefined && raw === dst) return;
    }
    textSrc.set(node, raw);
    const out = translateRaw(raw);
    textDst.set(node, out);
    if (node.nodeValue !== out) node.nodeValue = out;
  }

  function translateAttrs(el, force) {
    for (const attr of ATTRS) {
      if (!el.hasAttribute(attr)) continue;
      let map = attrState.get(el);
      if (!map) { map = new Map(); attrState.set(el, map); }
      const raw = el.getAttribute(attr);
      let st = map.get(attr);
      if (!force && st && raw === st.dst) continue;
      st = { src: raw, dst: translateRaw(raw) };
      map.set(attr, st);
      if (raw !== st.dst) el.setAttribute(attr, st.dst);
    }
  }

  function walk(root, force) {
    if (!root) return;
    if (root.nodeType === Node.TEXT_NODE) {
      translateText(root, force);
      return;
    }
    if (root.nodeType !== Node.ELEMENT_NODE && root.nodeType !== Node.DOCUMENT_NODE) return;
    if (root.nodeType === Node.ELEMENT_NODE) {
      if (/^(SCRIPT|STYLE|NOSCRIPT|TEXTAREA)$/.test(root.tagName)) return;
      translateAttrs(root, force);
    }
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
      acceptNode(node) {
        const p = node.parentElement;
        if (!p || /^(SCRIPT|STYLE|NOSCRIPT|TEXTAREA|TITLE)$/.test(p.tagName)) return NodeFilter.FILTER_REJECT;
        return NodeFilter.FILTER_ACCEPT;
      },
    });
    let n;
    while ((n = walker.nextNode())) translateText(n, force);
    if (root.nodeType === Node.ELEMENT_NODE) {
      root.querySelectorAll('[placeholder],[title],[aria-label],[alt]').forEach((el) => translateAttrs(el, force));
    } else if (root.nodeType === Node.DOCUMENT_NODE) {
      document.querySelectorAll('[placeholder],[title],[aria-label],[alt]').forEach((el) => translateAttrs(el, force));
    }
  }

  function detectLanguage() {
    const raw = (window.mygo && window.mygo.locale) || navigator.language || 'zh-Hans';
    return /^zh/i.test(String(raw)) ? 'zh-Hans' : 'en';
  }

  function setLanguage(lang) {
    english = !/^zh/i.test(lang || '');
    document.documentElement.lang = english ? 'en' : 'zh-CN';
    walk(document.body, true);
  }

  // Native browser dialogs go through the same dictionary.
  const nativeConfirm = window.confirm ? window.confirm.bind(window) : null;
  if (nativeConfirm) window.confirm = (msg) => nativeConfirm(translateRaw(String(msg)));
  const nativeAlert = window.alert ? window.alert.bind(window) : null;
  if (nativeAlert) window.alert = (msg) => nativeAlert(translateRaw(String(msg)));
  const nativeToast = window.toast;
  if (typeof nativeToast === 'function') {
    window.toast = (msg, type) => nativeToast(translateRaw(String(msg)), type);
  }

  const observer = new MutationObserver((mutations) => {
    if (!english) return;
    for (const m of mutations) {
      if (m.type === 'characterData') {
        translateText(m.target, false);
      } else if (m.type === 'attributes') {
        translateAttrs(m.target, false);
      } else {
        m.addedNodes.forEach((n) => walk(n, false));
      }
    }
  });
  observer.observe(document.documentElement, {
    childList: true,
    subtree: true,
    characterData: true,
    attributes: true,
    attributeFilter: ATTRS,
  });

  if (window.mygo && typeof window.mygo.on === 'function') {
    try {
      window.mygo.on('mygo:locale', (p) => {
        const lang = typeof p === 'string' ? p : (p && p.locale) || detectLanguage();
        setLanguage(lang);
      });
    } catch {}
  }

  english = detectLanguage() !== 'zh-Hans';
  document.documentElement.lang = english ? 'en' : 'zh-CN';
  if (english) {
    if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', () => walk(document.body, false), { once: true });
    else walk(document.body, false);
  }
})();
