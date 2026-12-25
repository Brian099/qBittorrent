// qBittorrent Admin for fnOS — browser UI.
// The page is served exclusively through the fnOS unified gateway. Identity
// comes from gateway-injected X-Trim-* headers; nothing here stores a
// qBittorrent username or password. qBittorrent's WebUI API is loopback-only.

let TrimAppCtor = null;
try {
  const mod = await import('../vendor/trimapp.js');
  TrimAppCtor = mod.TrimApp || mod.default;
} catch (err) {
  console.warn('fnOS web SDK is not available:', err);
}

const APP_BASE = new URL('./', window.location.href);
const APP_NAME = 'qbittorrent-admin';
const ROUTES = ['overview', 'torrents', 'folders', 'settings'];
const ROUTE_META = {
  overview: { title: '概览', doc: 'qBittorrent 下载管理' },
  torrents: { title: '下载任务', doc: '下载任务 · qBittorrent 下载管理' },
  folders: { title: '下载目录', doc: '下载目录 · qBittorrent 下载管理' },
  settings: { title: '速度与设置', doc: '速度与设置 · qBittorrent 下载管理' },
};
const FILTERS = [
  ['all', '全部'],
  ['downloading', '下载中'],
  ['seeding', '做种中'],
  ['stopped', '已暂停'],
];
const THEME_KEY = 'qbittorrent-admin-theme';
const AUTH_PENDING_KEY = 'qbittorrent-admin-pick';
const MAX_TORRENT_FILE = 16 * 1024 * 1024;

const $ = (id) => document.getElementById(id);
const icon = (name, cls = '') =>
  `<svg class="icon${cls ? ' ' + cls : ''}" aria-hidden="true"><use href="#i-${name}"></use></svg>`;
const esc = (value) =>
  String(value ?? '').replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const clampPercent = (n) => Math.max(0, Math.min(100, Math.round((Number(n) || 0) * 100)));

let state = null;
let sdk = null;
let sdkInitPromise = null;
let platformConfig = { theme: 'light', language: 'zh-CN' };
let sdkInitialized = false;
let stateRequestSeq = 0;
let pollBusy = false;
let manualRefreshBusy = false;
let settingsDirty = false;
let searchTimer = null;
let composingSearch = false;
let lastStateError = null;

const ui = {
  view: 'overview',
  filter: 'all',
  search: '',
  selected: new Set(),
  directoryPicking: false,
  actionBusy: false,
  modal: null,
};

class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

// ---------------------------------------------------------------------------
// Formatting helpers

function formatBytes(bytes, digits = 1) {
  if (bytes === null || bytes === undefined || Number.isNaN(Number(bytes))) return '—';
  let n = Number(bytes);
  if (!Number.isFinite(n) || n < 0) return '—';
  if (n < 1024) return `${Math.round(n)} B`;
  const units = ['KB', 'MB', 'GB', 'TB', 'PB'];
  let i = -1;
  do {
    n /= 1024;
    i += 1;
  } while (n >= 1024 && i < units.length - 1);
  return `${n.toFixed(n >= 100 ? 0 : digits)} ${units[i]}`;
}

function formatSpeed(bytesPerSec) {
  if (bytesPerSec === null || bytesPerSec === undefined) return '—';
  const n = Number(bytesPerSec);
  if (!Number.isFinite(n) || n <= 0) return '0 B/s';
  return `${formatBytes(n)}/s`;
}

function formatDuration(seconds) {
  const n = Number(seconds);
  if (!Number.isFinite(n) || n < 0) return '—';
  if (n < 60) return `${Math.round(n)} 秒`;
  if (n < 3600) return `${Math.floor(n / 60)} 分`;
  if (n < 86400) return `${Math.floor(n / 3600)} 时 ${Math.floor((n % 3600) / 60)} 分`;
  return `${Math.floor(n / 86400)} 天 ${Math.floor((n % 86400) / 3600)} 时`;
}

function formatDate(unixSeconds) {
  if (!unixSeconds) return '—';
  try {
    return new Intl.DateTimeFormat('zh-CN', {
      month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
    }).format(new Date(unixSeconds * 1000));
  } catch {
    return '—';
  }
}

function formatRatio(ratio) {
  const n = Number(ratio);
  if (!Number.isFinite(n) || n < 0) return '—';
  if (n > 999) return '∞';
  return n.toFixed(2);
}

function statusInfo(t) {
  if (t.error > 0) return { label: '错误', cls: 'badge-danger', category: 'stopped' };
  switch (t.status) {
    case 0: return { label: '已暂停', cls: 'badge-muted', category: 'stopped' };
    case 1: return { label: '等待校验', cls: 'badge-warning', category: 'downloading' };
    case 2: return { label: '校验中', cls: 'badge-info', category: 'downloading' };
    case 3: return { label: '排队下载', cls: 'badge-primary', category: 'downloading' };
    case 4: return { label: '下载中', cls: 'badge-success', category: 'downloading' };
    case 5: return { label: '排队做种', cls: 'badge-primary', category: 'seeding' };
    case 6: return { label: '做种中', cls: 'badge-purple', category: 'seeding' };
    default: return { label: '未知状态', cls: 'badge-muted', category: 'stopped' };
  }
}

function statusBadge(t) {
  const s = statusInfo(t);
  return `<span class="badge ${s.cls}"><span class="badge-dot"></span>${s.label}</span>`;
}

function progressClass(t) {
  if (t.error > 0) return 'is-error';
  if (t.status === 1 || t.status === 2) return 'is-indeterminate';
  if (t.status === 5 || t.status === 6 || t.percentDone >= 1) return 'is-complete';
  if (t.status === 0) return 'is-paused';
  return '';
}

function progressMarkup(t, extraClass = '') {
  const cls = progressClass(t);
  const width = cls === 'is-indeterminate' ? 100 : clampPercent(t.percentDone);
  return `<div class="progress ${extraClass}"><span class="progress-bar ${cls}" style="width:${width}%"></span></div>`;
}

function dirLabelFor(p) {
  if (!state || !p) return '未知目录';
  const dir = state.directories.find((d) => d.path === p);
  if (dir) return dir.label;
  if (p === state.session.downloadDir) return state.session.downloadDirLabel;
  if (p === state.managedDownloadDir) return '应用内部默认目录';
  const parts = String(p).split('/').filter(Boolean);
  return parts.length ? parts[parts.length - 1] : '目录';
}

// ---------------------------------------------------------------------------
// Toasts and modal infrastructure

function showToast(message, type = 'success', title = '') {
  const region = $('toast-region');
  if (!region) return;
  const defaultTitles = { success: '操作成功', error: '操作未完成', warning: '请注意', info: '提示' };
  const icons = { success: 'check', error: 'alert', warning: 'alert', info: 'info' };
  const el = document.createElement('div');
  el.className = `toast toast-${type}`;
  el.setAttribute('role', type === 'error' ? 'alert' : 'status');
  el.innerHTML = `${icon(icons[type] || 'info')}<div><strong>${esc(title || defaultTitles[type] || '提示')}</strong><span>${esc(message)}</span></div><button type="button" class="toast-close" aria-label="关闭通知">${icon('x')}</button>`;
  region.appendChild(el);
  const remove = () => el.remove();
  el.querySelector('.toast-close').addEventListener('click', remove);
  setTimeout(remove, type === 'error' ? 7000 : 4500);
}

function closeSidebar() {
  $('sidebar').classList.remove('is-open');
  $('sidebar-backdrop').classList.remove('is-open');
  $('menu-toggle').setAttribute('aria-expanded', 'false');
  document.body.classList.remove('sidebar-open');
}

function openSidebar() {
  $('sidebar').classList.add('is-open');
  $('sidebar-backdrop').classList.add('is-open');
  $('menu-toggle').setAttribute('aria-expanded', 'true');
  document.body.classList.add('sidebar-open');
}

function modalIsBusy() {
  return Boolean(ui.modal && ui.modal.busy);
}

function closeModal(force = false) {
  if (!ui.modal || (modalIsBusy() && !force)) return;
  ui.modal = null;
  renderModal();
  renderMain();
}

function renderModal() {
  const root = $('modal-root');
  if (!root) return;
  if (!ui.modal) {
    root.innerHTML = '';
    document.body.classList.remove('modal-open');
    return;
  }
  let html = '';
  if (ui.modal.kind === 'add') html = addModalHtml();
  else if (ui.modal.kind === 'remove') html = removeModalHtml();
  root.innerHTML = html;
  document.body.classList.add('modal-open');
  const auto = root.querySelector('[data-autofocus]');
  if (auto) requestAnimationFrame(() => auto.focus());
}

function modalHeaderHtml(iconName, title, subtitle, extraClass = '') {
  return `<div class="modal-header">
    <div class="modal-heading-icon ${extraClass}">${icon(iconName)}</div>
    <div class="modal-heading">
      <h2 class="modal-title" id="modal-title">${esc(title)}</h2>
      <p class="modal-subtitle">${esc(subtitle)}</p>
    </div>
    <button class="icon-btn modal-close" type="button" data-modal-action="close" aria-label="关闭对话框" ${modalIsBusy() ? 'disabled' : ''}>${icon('x')}</button>
  </div>`;
}

function allowedAddDirs() {
  if (!state) return [];
  const options = [];
  const seen = new Set();
  for (const d of state.directories) {
    if (!d.path || seen.has(d.path)) continue;
    seen.add(d.path);
    options.push({ path: d.path, label: d.label });
  }
  const ses = state.session;
  if (ses.downloadDirAuthorized && !seen.has(ses.downloadDir)) {
    options.unshift({ path: ses.downloadDir, label: ses.downloadDirLabel });
  }
  return options;
}

function defaultAddDir() {
  if (!state) return '';
  if (state.session.downloadDirAuthorized) return state.session.downloadDir;
  const options = allowedAddDirs();
  return options.length ? options[0].path : '';
}

function addModalHtml() {
  if (!state) return '';
  const m = ui.modal;
  const busy = m.busy ? 'disabled' : '';
  const options = allowedAddDirs();
  const selected = m.dir || defaultAddDir();
  const optHtml = options.map((o) => `<option value="${esc(o.path)}" ${o.path === selected ? 'selected' : ''}>${esc(o.label)}${o.path === state.session.downloadDir ? '（当前）' : ''}</option>`).join('');
  let body = '';
  if (m.tab === 'link') {
    body = `<div class="field">
      <label class="field-label" for="add-source">磁力链接或种子地址</label>
      <textarea class="textarea" id="add-source" data-autofocus placeholder="magnet:?xt=urn:btih:…&#10;或 https://example.com/file.torrent" ${busy}>${esc(m.source || '')}</textarea>
      <p class="field-help">支持 magnet 链接，以及以 http:// 或 https:// 开头的 .torrent 地址。</p>
    </div>`;
  } else {
    const fileName = m.file ? m.file.name : '';
    body = `<div class="field">
      <label class="field-label">选择 .torrent 种子文件</label>
      <label class="file-drop ${m.file ? 'has-file' : ''}" for="add-file-input">
        <span class="file-drop-icon">${icon(m.file ? 'file' : 'upload')}</span>
        <span><strong>${m.file ? esc(fileName) : '点击选择文件，或拖放到这里'}</strong><span>${m.file ? formatBytes(m.file.size) + ' · 点击可重新选择' : '仅支持 .torrent 文件，最大 16 MB'}</span></span>
        <input id="add-file-input" type="file" accept=".torrent,application/x-bittorrent" ${busy}>
      </label>
    </div>`;
  }
  const optionsNote = options.length
    ? '<p class="field-help">这里只列出飞牛已授权目录以及当前目录。要保存到新位置，请先在「下载目录」中使用目录选择器授权。</p>'
    : `<div class="banner banner-warning" style="margin-top:8px">${icon('alert')}<div>还没有可用的下载目录。请先到「下载目录」页选择并授权一个文件夹。</div></div>`;
  return `<div class="modal-backdrop" data-modal-backdrop>
    <div class="modal modal-wide" role="dialog" aria-modal="true" aria-labelledby="modal-title">
      ${modalHeaderHtml('download', '添加下载任务', '把一个磁力链接、种子地址或 .torrent 文件交给 qBittorrent')}
      <div class="modal-body">
        ${m.error ? `<div class="banner banner-danger" style="margin-bottom:15px">${icon('alert')}<div>${esc(m.error)}</div></div>` : ''}
        <div class="input-tabs" role="tablist" aria-label="任务来源">
          <button type="button" role="tab" aria-selected="${m.tab === 'link'}" class="input-tab ${m.tab === 'link' ? 'active' : ''}" data-modal-action="add-tab" data-tab="link" ${busy}>${icon('link')}磁力链接 / URL</button>
          <button type="button" role="tab" aria-selected="${m.tab === 'file'}" class="input-tab ${m.tab === 'file' ? 'active' : ''}" data-modal-action="add-tab" data-tab="file" ${busy}>${icon('file')}.torrent 文件</button>
        </div>
        <form id="add-form" autocomplete="off">
          ${body}
          <div class="field">
            <label class="field-label" for="add-dir">保存到</label>
            <select class="select-input" id="add-dir" ${busy} ${options.length ? '' : 'disabled'}>${options.length ? optHtml : '<option value="">暂无可用目录</option>'}</select>
            ${optionsNote}
          </div>
          <label class="check-row"><input type="checkbox" id="add-paused" ${m.paused ? 'checked' : ''} ${busy}> 添加后暂停，稍后手动开始</label>
        </form>
      </div>
      <div class="modal-footer">
        <button class="btn btn-secondary" type="button" data-modal-action="close" ${busy}>取消</button>
        <button class="btn btn-primary" type="submit" form="add-form" ${busy || options.length === 0 ? 'disabled' : ''}>
          ${m.busy ? '<span class="spinner" style="width:16px;height:16px;margin:0"></span>' : icon('download')} ${m.busy ? '正在添加…' : '添加到 qBittorrent'}
        </button>
      </div>
    </div>
  </div>`;
}

function removeModalHtml() {
  if (!ui.modal || !state) return '';
  const count = ui.modal.ids.length;
  const names = ui.modal.ids.slice(0, 2).map((id) => state.torrents.find((t) => t.id === id)?.name).filter(Boolean);
  const naming = names.length ? `：${names.map(esc).join('、')}${count > names.length ? ' 等' : ''}` : '';
  const busy = ui.modal.busy ? 'disabled' : '';
  return `<div class="modal-backdrop" data-modal-backdrop>
    <div class="modal modal-small" role="dialog" aria-modal="true" aria-labelledby="modal-title">
      ${modalHeaderHtml('trash', `移除 ${count} 个任务`, '请选择是否同时删除已经下载到磁盘的文件', 'danger')}
      <div class="modal-body">
        ${ui.modal.error ? `<div class="banner banner-danger" style="margin-bottom:15px">${icon('alert')}<div>${esc(ui.modal.error)}</div></div>` : ''}
        <div class="modal-result">
          ${icon('info')}
          <div><strong>任务${naming}</strong><p>「仅移除任务」会保留磁盘上的下载文件；「同时删除文件」会通过 qBittorrent 删除这些任务的数据文件，且无法恢复。</p></div>
        </div>
      </div>
      <div class="modal-footer">
        <button class="btn btn-secondary" type="button" data-modal-action="close" data-autofocus ${busy}>取消</button>
        <button class="btn btn-danger-soft" type="button" data-modal-action="confirm-remove" data-delete="0" ${busy}>仅移除任务</button>
        <button class="btn btn-danger" type="button" data-modal-action="confirm-remove" data-delete="1" ${busy}>同时删除文件</button>
      </div>
    </div>
  </div>`;
}

function openAddModal(tab = 'link') {
  if (!state) return;
  ui.modal = {
    kind: 'add', tab, source: '', file: null, dir: defaultAddDir(), paused: false,
    busy: false, error: '',
  };
  renderModal();
}

function openRemoveModal(ids) {
  if (!ids.length) return;
  ui.modal = { kind: 'remove', ids: [...ids], busy: false, error: '' };
  renderModal();
}

function captureAddForm() {
  if (!ui.modal || ui.modal.kind !== 'add') return;
  const source = $('add-source');
  if (source) ui.modal.source = source.value;
  const dir = $('add-dir');
  if (dir) ui.modal.dir = dir.value;
  const paused = $('add-paused');
  if (paused) ui.modal.paused = paused.checked;
}

// ---------------------------------------------------------------------------
// API

async function apiFetch(path, options = {}) {
  const url = new URL(path, APP_BASE);
  const init = {
    credentials: 'same-origin',
    cache: 'no-store',
    ...options,
    headers: {
      Accept: 'application/json',
      'X-Requested-With': APP_NAME,
      ...(options.body ? { 'Content-Type': 'application/json' } : {}),
      ...(options.headers || {}),
    },
  };
  let response;
  try {
    response = await fetch(url, init);
  } catch (err) {
    throw new ApiError(0, '无法连接飞牛网关，请检查网络后重试');
  }
  const text = await response.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiError(response.status, '飞牛网关返回了无法识别的响应，请重新从飞牛桌面打开应用');
  }
  if (!response.ok || (data && data.ok === false)) {
    throw new ApiError(response.status, data?.error || `请求失败（HTTP ${response.status}）`);
  }
  return data;
}

function apiPost(path, body) {
  return apiFetch(path, { method: 'POST', body: JSON.stringify(body) });
}

function pruneSelection() {
  if (!state) {
    ui.selected.clear();
    return;
  }
  const ids = new Set(state.torrents.map((t) => t.id));
  for (const id of [...ui.selected]) if (!ids.has(id)) ui.selected.delete(id);
}

function visibleTorrents() {
  if (!state) return [];
  const q = ui.search.trim().toLowerCase();
  return state.torrents.filter((t) => {
    const category = statusInfo(t).category;
    if (ui.filter !== 'all' && category !== ui.filter) return false;
    if (!q) return true;
    return String(t.name || '').toLowerCase().includes(q) || String(t.hashString || '').toLowerCase().includes(q);
  });
}

// ---------------------------------------------------------------------------
// Theme, SDK, standalone directory authorization

function applyTheme(theme, persist = false) {
  const next = theme === 'dark' ? 'dark' : 'light';
  document.documentElement.dataset.theme = next;
  const use = $('theme-toggle')?.querySelector('use');
  if (use) use.setAttribute('href', next === 'dark' ? '#i-sun' : '#i-moon');
  if (persist) {
    try { localStorage.setItem(THEME_KEY, next); } catch { /* storage can be disabled */ }
  }
}

function initialTheme() {
  try {
    const stored = localStorage.getItem(THEME_KEY);
    if (stored === 'light' || stored === 'dark') return stored;
  } catch { /* ignore */ }
  if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) return 'dark';
  return 'light';
}

function toggleTheme() {
  applyTheme(document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark', true);
}

async function initSdk() {
  if (!TrimAppCtor) return;
  try {
    sdk = new TrimAppCtor({ appName: APP_NAME });
    const ready = await Promise.race([sdk.ready().then(() => true), sleep(8000).then(() => false)]);
    if (!ready) {
      console.warn('fnOS SDK host detection timed out');
      sdk = null;
      return;
    }
    try {
      const cfg = await Promise.race([sdk.getPlatformConfig(), sleep(2500).then(() => null)]);
      if (cfg && typeof cfg === 'object') {
        platformConfig = { ...platformConfig, ...cfg };
        if (cfg.theme === 'dark' || cfg.theme === 'light') {
          let override = null;
          try { override = localStorage.getItem(THEME_KEY); } catch { /* ignore */ }
          if (!override) applyTheme(cfg.theme);
        }
        if (typeof cfg.language === 'string' && cfg.language) platformConfig.language = cfg.language;
      }
    } catch (err) {
      console.debug('getPlatformConfig unavailable:', err);
    }
    if (sdk.isWeb === true && sdk.isStandaloneWeb === false) {
      try {
        sdk.$on('os/theme', (theme) => {
          let override = null;
          try { override = localStorage.getItem(THEME_KEY); } catch { /* ignore */ }
          if (!override && (theme === 'light' || theme === 'dark')) applyTheme(theme);
        }).catch((err) => console.debug('theme subscription unavailable:', err));
        sdk.$on('os/language', (language) => {
          if (typeof language === 'string' && language) {
            platformConfig.language = language;
            refreshState({ forceRender: true }).catch(() => {});
          }
        }).catch((err) => console.debug('language subscription unavailable:', err));
      } catch (err) {
        console.debug('host event subscription unavailable:', err);
      }
    }
    sdkInitialized = true;
  } catch (err) {
    console.debug('fnOS SDK initialization failed:', err);
    sdk = null;
  }
}

function readAuthCallback(href = window.location.href) {
  if (!sdk || typeof sdk.parseAppAuthCallback !== 'function') return null;
  try {
    const result = sdk.parseAppAuthCallback(href);
    if (!result || !result.status || !result.method) return null;
    return result;
  } catch (err) {
    console.debug('parseAppAuthCallback failed:', err);
    return null;
  }
}

function cleanAuthQuery() {
  if (!window.location.search) return;
  const clean = window.location.pathname + window.location.hash;
  history.replaceState({}, '', clean);
}

async function handleAuthCallback(result) {
  if (!result) return;
  let pending = null;
  try {
    const raw = sessionStorage.getItem(AUTH_PENDING_KEY);
    if (raw) pending = JSON.parse(raw);
    sessionStorage.removeItem(AUTH_PENDING_KEY);
  } catch { /* ignore */ }
  if (result.method !== 'pickSharedFile') return;
  if (!pending || !pending.state || result.state !== pending.state) {
    showToast('授权回调校验未通过，请重新点击「选择下载目录」', 'error');
    return;
  }
  if (result.status === 'success') {
    if (pending.returnHash && window.location.hash !== pending.returnHash) {
      window.location.hash = pending.returnHash;
    }
    const paths = Array.isArray(result.path) ? result.path : (typeof result.path === 'string' ? [result.path] : []);
    await finishDirectoryPick(paths, pending.before || []);
  } else if (result.status === 'cancel') {
    showToast('已取消目录授权', 'info');
  } else {
    showToast(`目录授权失败：${result.error || result.status || '未知错误'}`, 'error');
  }
}

async function pickDirectory() {
  if (ui.directoryPicking) return;
  if (sdkInitPromise) await sdkInitPromise;
  if (!sdk) {
    showToast('未检测到飞牛宿主环境，请从飞牛桌面或飞牛 App 打开本应用', 'error');
    return;
  }
  ui.directoryPicking = true;
  renderMain();
  try {
    const params = {
      title: '选择下载保存位置',
      okText: '授权并设为下载位置',
      creatable: true,
      sidebarGroup: ['myFiles', 'otherShare', 'external', 'remote', 'favorites', 'team'],
    };
    if (sdk.isStandaloneWeb) {
      const token = (crypto.randomUUID ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(36).slice(2)}`);
      sessionStorage.setItem(AUTH_PENDING_KEY, JSON.stringify({
        state: token,
        before: state ? state.directories.map((d) => d.path) : [],
        returnHash: window.location.hash || '#/folders',
      }));
      await sdk.openAppAuth('pickSharedFile', {
        appName: APP_NAME,
        redirectUri: APP_BASE.pathname,
        state: token,
        sidebarGroup: params.sidebarGroup,
      }, { target: '_self' });
      return;
    }
    const before = state ? state.directories.map((d) => d.path) : [];
    const result = await sdk.pickSharedFile(params);
    if (!result) {
      showToast('已取消目录选择', 'info');
      return;
    }
    if (result.code !== 0) throw new Error(result.msg || '飞牛目录选择器返回失败');
    const paths = Array.isArray(result.data) ? result.data : [];
    await finishDirectoryPick(paths, before);
  } catch (err) {
    const message = String(err?.message || err || '');
    if (/^Operation failed$/i.test(message) || err?.name === 'AbortError') {
      // The fnOS host rejects pickSharedFile when the user closes or cancels
      // the native directory picker. That is a normal choice, not a failure.
      showToast('已取消目录选择', 'info');
    } else {
      console.error('pickDirectory failed:', err);
      showToast(`打开飞牛目录选择器失败：${message}`, 'error');
    }
  } finally {
    ui.directoryPicking = false;
    if (state) renderMain();
  }
}

async function finishDirectoryPick(returnedPaths, beforePaths) {
  // The picker result can be the selected directory or the full authorized set
  // depending on fnOS version. Re-query the authoritative backend list and use
  // a single clear candidate when possible; otherwise let the user pick from
  // the now-visible authorized list.
  const returned = [...new Set((returnedPaths || []).filter((p) => typeof p === 'string' && p.startsWith('/')))];
  let found = false;
  for (let attempt = 0; attempt < 4; attempt += 1) {
    const ok = await refreshState({ forceRender: true, manual: true });
    if (!ok || !state) return;
    found = returned.length === 0 || returned.some((p) => state.directories.some((d) => d.path === p));
    if (found) break;
    await sleep(350);
  }
  const dirs = state.directories.map((d) => d.path);
  const fromResult = returned.filter((p) => dirs.includes(p));
  const added = dirs.filter((p) => !beforePaths.includes(p));
  let candidate = null;
  if (fromResult.length === 1) candidate = fromResult[0];
  else if (added.length === 1) candidate = added[0];
  else if (fromResult.length > 1) candidate = fromResult[fromResult.length - 1];
  if (!candidate) {
    showToast('目录已授权。请在已授权目录列表中选择要使用的下载位置', 'info', '授权完成');
    if (ui.view !== 'folders') location.hash = '#/folders';
    return;
  }
  await setDownloadDir(candidate);
}

async function setDownloadDir(target) {
  if (!target || ui.actionBusy) return;
  ui.actionBusy = true;
  try {
    await apiPost('api/settings/download-dir', { path: target });
    await refreshState({ forceRender: true });
    showToast('qBittorrent 的默认下载位置已更新', 'success', '目录已生效');
  } catch (err) {
    showToast(err.message || String(err), 'error', '无法设置下载目录');
  } finally {
    ui.actionBusy = false;
  }
}

// ---------------------------------------------------------------------------
// State polling and chrome

async function refreshState({ initial = false, forceRender = false, manual = false } = {}) {
  const seq = ++stateRequestSeq;
  try {
    const next = await apiFetch(`api/state?language=${encodeURIComponent(platformConfig.language || 'zh-CN')}`);
    if (seq !== stateRequestSeq) return false;
    state = next;
    lastStateError = null;
    pruneSelection();
    setGatewayPill(true);
    syncChrome();
    const active = document.activeElement;
    const modalOpen = Boolean($('modal-root')?.querySelector('.modal-backdrop'));
    const editingSearch = ui.view === 'torrents' && active && active.id === 'torrent-search';
    const preserveSettings = ui.view === 'settings';
    if (forceRender && !preserveSettings && !modalOpen && !editingSearch) renderMain();
    else if (!forceRender && !modalOpen && !editingSearch && !preserveSettings) renderMain();
    else if (!modalOpen) syncSelectionUi();
    return true;
  } catch (err) {
    if (seq !== stateRequestSeq) return false;
    lastStateError = err;
    setGatewayPill(false);
    if (initial) throw err;
    if (manual) showToast(err.message || String(err), 'error', '刷新失败');
    return false;
  }
}

async function manualRefresh() {
  if (manualRefreshBusy) return;
  manualRefreshBusy = true;
  const btn = $('refresh-button');
  btn?.classList.add('is-spinning');
  if (btn) btn.disabled = true;
  try {
    const ok = await refreshState({ forceRender: true, manual: true });
    if (ok && ui.view !== 'settings') {
      // A toast on every click would be noisy; visual data changes are enough.
    }
  } finally {
    manualRefreshBusy = false;
    btn?.classList.remove('is-spinning');
    if (btn) btn.disabled = false;
  }
}

function setGatewayPill(online) {
  const pill = $('gateway-pill');
  if (!pill) return;
  pill.classList.toggle('offline', !online);
  const text = pill.querySelector('span:last-child');
  if (text) text.textContent = online ? '飞牛网关已连接' : '连接中断，正在重试';
  pill.title = online ? '当前页面由飞牛统一网关提供并校验登录态' : (lastStateError?.message || '无法连接飞牛网关');
}

function syncChrome() {
  if (!state) return;
  const meta = ROUTE_META[ui.view] || ROUTE_META.overview;
  $('topbar-title').textContent = meta.title;
  document.title = meta.doc;
  document.querySelectorAll('.nav-link').forEach((link) => {
    link.classList.toggle('active', link.dataset.route === ui.view);
  });
  const username = state.user.username || `用户 ${state.user.uid}`;
  $('sidebar-username').textContent = username;
  $('sidebar-userrole').textContent = state.user.isAdmin ? '飞牛管理员' : '飞牛用户';
  $('avatar-letter').textContent = Array.from(username)[0]?.toUpperCase() || 'U';
  $('nav-torrent-count').textContent = String(state.torrents.length);
  $('footer-version').textContent = `v${state.app.version}`;
  $('sidebar-user').title = `飞牛账号 UID ${state.user.uid} · 通过统一网关验证`;
}

function globalWarningsHtml() {
  if (!state) return '';
  const parts = [];
  for (const warning of state.warnings || []) {
    parts.push(`<div class="banner banner-warning">${icon('alert')}<div>${esc(warning)}</div></div>`);
  }
  if (!state.session.downloadDirAuthorized) {
    parts.push(`<div class="banner banner-warning">${icon('alert')}<div>当前下载目录还没有获得飞牛授权，qBittorrent 可能无法写入。请前往<a href="#/folders">下载目录</a>重新选择。</div></div>`);
  }
  return parts.length ? `<div class="warning-stack">${parts.join('')}</div>` : '';
}

function pageActionsHtml(actionsHtml = '') {
  if (!actionsHtml.trim()) return '';
  return `<div class="page-actions-bar">
    <div class="page-actions">${actionsHtml}</div>
  </div>`;
}

function captureFocus() {
  const el = document.activeElement;
  if (!el || !$('page-content')?.contains(el) || !el.id) return null;
  return {
    id: el.id,
    start: typeof el.selectionStart === 'number' ? el.selectionStart : null,
    end: typeof el.selectionEnd === 'number' ? el.selectionEnd : null,
  };
}

function restoreFocus(saved) {
  if (!saved) return;
  const el = document.getElementById(saved.id);
  if (!el) return;
  try {
    el.focus({ preventScroll: true });
    if (saved.start !== null && typeof el.setSelectionRange === 'function') {
      el.setSelectionRange(saved.start, saved.end ?? saved.start);
    }
  } catch { /* ignore */ }
}

function renderMain() {
  if (!state) return;
  const focus = captureFocus();
  const page = $('page-content');
  let html = '';
  if (ui.view === 'torrents') html = renderTorrents();
  else if (ui.view === 'folders') html = renderFolders();
  else if (ui.view === 'settings') html = renderSettings();
  else html = renderOverview();
  page.innerHTML = html;
  restoreFocus(focus);
  syncChrome();
  if (ui.view === 'torrents') syncSelectionUi();
}

// ---------------------------------------------------------------------------
// Overview page

function statCard(kind, iconName, label, value, sub) {
  return `<article class="stat-card stat-${kind}">
    <div class="stat-card-icon">${icon(iconName)}</div>
    <div class="stat-card-body">
      <div class="stat-label">${esc(label)}</div>
      <div class="stat-value">${value}</div>
      <div class="stat-sub">${esc(sub)}</div>
    </div>
  </article>`;
}

function miniTorrentHtml(t) {
  const s = statusInfo(t);
  return `<div class="mini-torrent">
    <div class="mini-torrent-body">
      <span class="mini-torrent-name" title="${esc(t.name)}">${esc(t.name)}</span>
      <div class="mini-torrent-meta">
        <span class="badge ${s.cls}">${s.label}</span>
        ${progressMarkup(t)}
        <span class="mini-torrent-percent">${clampPercent(t.percentDone)}%</span>
        ${t.status === 4 && t.rateDownload > 0 ? `<span class="speed-down nowrap">${formatSpeed(t.rateDownload)}</span>` : ''}
      </div>
    </div>
  </div>`;
}

function renderOverview() {
  const s = state;
  const ses = s.session;
  const st = s.stats;
  const downloading = s.torrents.filter((t) => ['downloading'].includes(statusInfo(t).category)).length;
  const seeding = s.torrents.filter((t) => statusInfo(t).category === 'seeding').length;
  const paused = s.torrents.filter((t) => statusInfo(t).category === 'stopped').length;
  const recent = [...s.torrents].sort((a, b) => (b.addedDate || 0) - (a.addedDate || 0)).slice(0, 5);
  const freeValue = ses.downloadDirFreeBytes !== null && ses.downloadDirFreeBytes !== undefined ? formatBytes(ses.downloadDirFreeBytes) : '—';
  let dirBadge;
  if (ses.downloadDirManaged) dirBadge = '<span class="badge badge-primary">应用默认目录</span>';
  else if (ses.downloadDirAuthorized) dirBadge = '<span class="badge badge-success"><span class="badge-dot"></span>已授权</span>';
  else dirBadge = '<span class="badge badge-warning"><span class="badge-dot"></span>需要授权</span>';
  const hasRecent = recent.length > 0;
  return `${pageActionsHtml(
    `<button class="btn btn-primary" type="button" data-action="open-add">${icon('plus')}添加下载任务</button>
     <button class="btn btn-secondary" type="button" data-action="refresh-state">${icon('refresh')}刷新</button>`,
  )}
  ${globalWarningsHtml()}
  <div class="stat-grid">
    ${statCard('blue', 'download', '下载速度', formatSpeed(st.downloadSpeed), `当前会话 · ${st.activeTorrentCount} 个活动任务`)}
    ${statCard('green', 'upload', '上传速度', formatSpeed(st.uploadSpeed), `累计上传 ${formatBytes(st['cumulative-stats']?.uploadedBytes)}`)}
    ${statCard('amber', 'list', '任务总数', `${st.torrentCount}`, `${downloading} 下载中 · ${seeding} 做种中 · ${paused} 已暂停`)}
    ${statCard('purple', 'hard-drive', '下载目录可用空间', freeValue, ses.downloadDirLabel)}
  </div>
  <div class="dashboard-grid">
    <div class="stack">
      <section class="card current-dir-panel">
        <div class="current-dir-glow" aria-hidden="true"></div>
        <div class="card-body">
          <div class="current-dir-content">
            <div class="dir-mark">${icon('folder')}</div>
            <div class="dir-main">
              <div class="dir-kicker"><span>当前下载位置</span>${dirBadge}</div>
              <h3 class="dir-label" title="${esc(ses.downloadDirLabel)}">${esc(ses.downloadDirLabel)}</h3>
              <div class="dir-sub">
                <span>可用空间 <strong>${freeValue}</strong></span>
                <span>网页入口 <strong>仅飞牛网关</strong></span>
              </div>
            </div>
          </div>
          <div class="dir-actions">
            <button class="btn btn-primary" type="button" data-action="pick-directory" ${ui.directoryPicking ? 'disabled' : ''}>
              ${ui.directoryPicking ? '<span class="spinner" style="width:15px;height:15px;margin:0;border-width:2px"></span>' : icon('folder')} ${ui.directoryPicking ? '等待飞牛目录选择器…' : '选择下载目录'}
            </button>
            <a class="btn btn-secondary" href="#/folders">管理已授权目录 ${icon('chevron-right')}</a>
            <span class="hint">通过飞牛目录选择器授权，立即生效</span>
          </div>
        </div>
      </section>
      <section class="card">
        <div class="card-header">
          <div class="card-title-wrap">
            <h3 class="card-title">最近添加的任务</h3>
            <p class="card-subtitle">按添加时间显示最近 5 个任务</p>
          </div>
          <div class="card-tools">
            <a class="btn btn-ghost btn-sm btn-text-keep" href="#/torrents">查看全部 ${icon('chevron-right')}</a>
            <button class="btn btn-primary btn-sm btn-text-keep" type="button" data-action="open-add">${icon('plus')}<span>添加</span></button>
          </div>
        </div>
        <div class="card-body">
          ${hasRecent ? recent.map(miniTorrentHtml).join('') : `<div class="empty-state">
            <div class="empty-state-icon">${icon('download')}</div>
            <h3>还没有下载任务</h3>
            <p>粘贴一个磁力链接、种子地址，或上传 .torrent 文件，开始你的第一个下载。</p>
            <button class="btn btn-primary" type="button" data-action="open-add">${icon('plus')}添加下载任务</button>
          </div>`}
        </div>
      </section>
    </div>
    <div class="stack">
      <section class="card">
        <div class="card-header">
          <div class="card-title-wrap">
            <h3 class="card-title">运行状态</h3>
            <p class="card-subtitle">qBittorrent 会话与网关入口</p>
          </div>
          <div class="card-tools"><span class="badge badge-success"><span class="badge-dot"></span>运行中</span></div>
        </div>
        <div class="card-body">
          <dl class="session-list">
            <div class="session-row"><dt class="session-key">${icon('server')}qBittorrent</dt><dd class="session-value">${esc(ses.version || s.app.qbittorrentVersion)}</dd></div>
            <div class="session-row"><dt class="session-key">${icon('globe')}访问方式</dt><dd class="session-value">飞牛统一网关 · iframe</dd></div>
            <div class="session-row"><dt class="session-key">${icon('shield')}登录账号</dt><dd class="session-value">${esc(s.user.username || s.user.uid)} · 管理员</dd></div>
            <div class="session-row"><dt class="session-key">${icon('link')}内部 API 通道</dt><dd class="session-value">${s.app.apiTransport === 'loopback' ? '本机回环地址' : '未知'} · 内部免密</dd></div>
            <div class="session-row"><dt class="session-key">${icon('wifi')}Peer 端口</dt><dd class="session-value">${ses.peerPort || '—'} / TCP+UDP</dd></div>
            <div class="session-row"><dt class="session-key">${icon('activity')}DHT / LSD</dt><dd class="session-value">${ses.dhtEnabled ? 'DHT 已启用' : 'DHT 未启用'} · LSD ${ses.lpdEnabled ? '开' : '关'}</dd></div>
          </dl>
        </div>
      </section>
      <section class="card">
        <div class="card-header">
          <div class="card-title-wrap">
            <h3 class="card-title">访问安全</h3>
            <p class="card-subtitle">由飞牛网关统一保护</p>
          </div>
        </div>
        <div class="card-body">
          <div class="security-note">
            ${icon('shield')}
            <div>
              <strong>飞牛账号 = 唯一登录入口</strong>
              <p>本页面通过飞牛统一网关访问，登录态和请求转发由 fnOS 校验。qBittorrent 的 WebUI 仅监听本机回环地址、不设置自定义账号密码，只供本机管理服务调用，不会对外开放。</p>
            </div>
          </div>
        </div>
      </section>
    </div>
  </div>`;
}

// ---------------------------------------------------------------------------
// Torrents page

function filterCounts() {
  const counts = { all: 0, downloading: 0, seeding: 0, stopped: 0 };
  for (const t of state?.torrents || []) {
    counts.all += 1;
    const c = statusInfo(t).category;
    if (counts[c] !== undefined) counts[c] += 1;
  }
  return counts;
}

function syncSelectionUi() {
  if (!state) return;
  const visible = visibleTorrents();
  const allIds = visible.map((t) => t.id);
  const selectedCount = ui.selected.size;
  const allSelected = allIds.length > 0 && allIds.every((id) => ui.selected.has(id));
  const someSelected = allIds.some((id) => ui.selected.has(id));
  const checkAll = $('check-all');
  if (checkAll) {
    checkAll.checked = allSelected;
    checkAll.indeterminate = !allSelected && someSelected;
  }
  const bulkCount = $('bulk-count');
  if (bulkCount) bulkCount.textContent = selectedCount > 0 ? `已选择 ${selectedCount} 项` : '选择任务后可批量操作';
  document.querySelectorAll('[data-action="bulk-start"], [data-action="bulk-stop"], [data-action="bulk-remove"]').forEach((btn) => {
    btn.disabled = selectedCount === 0;
  });
}

function renderTorrentRow(t) {
  const s = statusInfo(t);
  const percent = clampPercent(t.percentDone);
  const selected = ui.selected.has(t.id);
  const size = t.sizeWhenDone || t.totalSize || 0;
  let primaryAction;
  if (t.status === 0) primaryAction = `<button class="btn btn-ghost btn-icon btn-sm" type="button" data-action="torrent-start" data-ids="${t.id}" title="开始任务" aria-label="开始任务 ${esc(t.name)}">${icon('play')}</button>`;
  else primaryAction = `<button class="btn btn-ghost btn-icon btn-sm" type="button" data-action="torrent-stop" data-ids="${t.id}" title="暂停任务" aria-label="暂停任务 ${esc(t.name)}">${icon('pause')}</button>`;
  const errorLine = t.error > 0 && t.errorString ? `<div class="cell-error" title="${esc(t.errorString)}">${esc(t.errorString)}</div>` : '';
  return `<tr data-torrent-id="${t.id}">
    <td class="cell-check"><input class="row-check" type="checkbox" data-id="${t.id}" ${selected ? 'checked' : ''} aria-label="选择任务 ${esc(t.name)}"></td>
    <td class="torrent-title-cell">
      <span class="torrent-name" title="${esc(t.name)}">${esc(t.name)}</span>
      <div class="torrent-sub">
        <span class="mono" title="${esc(t.hashString || t.id)}">#${esc(String(t.id).slice(0, 8))}</span><span class="dot">·</span>
        <span>保存至 ${esc(dirLabelFor(t.downloadDir))}</span><span class="dot">·</span>
        <span>${formatDate(t.addedDate)}</span>
      </div>
      <div class="torrent-progress-line">
        ${progressMarkup(t, 'progress-lg')}
        <span class="torrent-percent">${percent}%</span>
      </div>
      ${errorLine}
    </td>
    <td>${statusBadge(t)}${t.isStalled && t.status === 4 ? '<div class="torrent-sub" style="margin-top:4px">暂无新进度</div>' : ''}</td>
    <td class="cell-size torrent-cell-value">${formatBytes(size)}<small>${t.leftUntilDone > 0 ? `剩余 ${formatBytes(t.leftUntilDone)}` : '已完成'}</small></td>
    <td class="cell-speed torrent-cell-value">
      <span class="speed-down">↓ ${formatSpeed(t.rateDownload)}</span>
      <small><span class="speed-up">↑ ${formatSpeed(t.rateUpload)}</span></small>
    </td>
    <td class="cell-ratio torrent-cell-value">${formatRatio(t.uploadRatio)}<small>分享率</small></td>
    <td class="cell-actions">
      <div class="row-actions">
        ${primaryAction}
        <button class="btn btn-ghost btn-icon btn-sm" type="button" data-action="torrent-remove" data-ids="${t.id}" title="移除任务" aria-label="移除任务 ${esc(t.name)}">${icon('trash')}</button>
      </div>
    </td>
  </tr>`;
}

function renderTorrents() {
  const counts = filterCounts();
  const tabs = FILTERS.map(([key, label]) => `<button type="button" class="filter-tab ${ui.filter === key ? 'active' : ''}" role="tab" aria-selected="${ui.filter === key}" data-action="set-filter" data-filter="${key}">${label}<span class="count">${counts[key] ?? 0}</span></button>`).join('');
  const visible = visibleTorrents();
  const noTorrents = state.torrents.length === 0;
  const selectedCount = ui.selected.size;
  const disabled = selectedCount === 0 ? 'disabled' : '';
  let body;
  if (noTorrents) {
    body = `<div class="empty-state">
      <div class="empty-state-icon">${icon('download')}</div>
      <h3>还没有下载任务</h3>
      <p>使用磁力链接、种子 URL 或 .torrent 文件添加一个任务。新任务会保存到当前下载目录。</p>
      <button class="btn btn-primary" type="button" data-action="open-add">${icon('plus')}添加第一个任务</button>
    </div>`;
  } else if (visible.length === 0) {
    body = `<div class="empty-state">
      <div class="empty-state-icon">${icon('search')}</div>
      <h3>没有符合条件的任务</h3>
      <p>当前筛选或搜索条件下没有任务。可以清除搜索，或切换上方的状态筛选。</p>
      <button class="btn btn-secondary" type="button" data-action="clear-filters">清除筛选条件</button>
    </div>`;
  } else {
    body = `<div class="table-wrap"><table class="data-table">
      <thead><tr>
        <th class="cell-check"><input type="checkbox" id="check-all" aria-label="全选当前列表"></th>
        <th>任务</th><th>状态</th><th class="cell-size">大小</th><th class="cell-speed">速度</th><th class="cell-ratio">分享率</th><th class="cell-actions">操作</th>
      </tr></thead>
      <tbody>${visible.map(renderTorrentRow).join('')}</tbody>
    </table></div>
    <div class="table-footer">
      <span>显示 ${visible.length} / ${state.torrents.length} 个任务${ui.search.trim() ? ` · 搜索「${esc(ui.search.trim())}」` : ''}</span>
      <span>每 3 秒自动刷新</span>
    </div>`;
  }
  return `${pageActionsHtml(
    `<button class="btn btn-primary" type="button" data-action="open-add">${icon('plus')}添加任务</button>
     <button class="btn btn-secondary" type="button" data-action="refresh-state">${icon('refresh')}刷新</button>`,
  )}
  ${globalWarningsHtml()}
  <section class="card">
    <div class="toolbar">
      <div class="filter-tabs" role="tablist" aria-label="任务状态筛选">${tabs}</div>
      <label class="search-box">
        <span class="sr-only">搜索下载任务</span>
        ${icon('search')}
        <input id="torrent-search" type="search" placeholder="搜索任务名称…" value="${esc(ui.search)}" autocomplete="off">
      </label>
      <div class="bulk-actions">
        <span class="bulk-count" id="bulk-count">${selectedCount > 0 ? `已选择 ${selectedCount} 项` : '选择任务后可批量操作'}</span>
        <button class="btn btn-secondary btn-sm" type="button" data-action="bulk-start" title="开始所选任务" ${disabled}>${icon('play')}<span>开始</span></button>
        <button class="btn btn-secondary btn-sm" type="button" data-action="bulk-stop" title="暂停所选任务" ${disabled}>${icon('pause')}<span>暂停</span></button>
        <button class="btn btn-danger-soft btn-sm" type="button" data-action="bulk-remove" title="移除所选任务" ${disabled}>${icon('trash')}<span>移除</span></button>
      </div>
    </div>
    ${body}
  </section>`;
}

// ---------------------------------------------------------------------------
// Folders page

function renderFolders() {
  const ses = state.session;
  const dirs = state.directories.map((d, index) => ({ ...d, index })).sort((a, b) => Number(b.isCurrent) - Number(a.isCurrent));
  let dirBadge;
  if (ses.downloadDirManaged) dirBadge = '<span class="badge badge-primary">应用默认目录</span>';
  else if (ses.downloadDirAuthorized) dirBadge = '<span class="badge badge-success"><span class="badge-dot"></span>已通过飞牛授权</span>';
  else dirBadge = '<span class="badge badge-warning"><span class="badge-dot"></span>需要重新授权</span>';
  const free = ses.downloadDirFreeBytes !== null && ses.downloadDirFreeBytes !== undefined ? `可用空间 <strong>${formatBytes(ses.downloadDirFreeBytes)}</strong>` : '';
  const writableWarning = ses.downloadDirWritable === false
    ? `<div class="banner banner-danger" style="margin-top:14px">${icon('alert')}<div>当前飞牛账号对该目录没有写入权限。请重新选择一个有写入权限的目录。</div></div>`
    : '';
  const dirRows = dirs.map((d) => `<div class="folder-row">
    <div class="folder-row-icon">${icon('folder')}</div>
    <div class="folder-row-main">
      <h3 class="folder-row-name" title="${esc(d.label)}">${esc(d.label)}</h3>
      <div class="folder-row-meta">
        ${d.isCurrent ? '<span class="badge badge-success"><span class="badge-dot"></span>当前下载位置</span>' : '<span class="badge badge-muted">已授权给 qBittorrent</span>'}
        ${d.freeBytes !== null && d.freeBytes !== undefined ? `<span>${icon('hard-drive', 'icon-sm')} 可用 ${formatBytes(d.freeBytes)}</span>` : ''}
      </div>
    </div>
    <div class="folder-row-actions">
      ${d.isCurrent
        ? `<span class="badge badge-success">正在使用</span>`
        : `<button class="btn btn-secondary btn-sm" type="button" data-action="use-directory" data-index="${d.index}">${icon('check')}设为下载位置</button>`}
    </div>
  </div>`).join('');
  const listBody = dirs.length ? `<div class="folder-list">${dirRows}</div>` : `<div class="empty-state">
      <div class="empty-state-icon">${icon('folder')}</div>
      <h3>还没有授权目录</h3>
      <p>点击「选择下载目录」，在飞牛目录选择器中选择一个文件夹。完成后，系统会把该目录授权给本应用并立即设为 qBittorrent 的默认保存位置。</p>
      <button class="btn btn-primary" type="button" data-action="pick-directory">${icon('folder')}选择下载目录</button>
    </div>`;
  return `${pageActionsHtml(
    `<button class="btn btn-primary" type="button" data-action="pick-directory" ${ui.directoryPicking ? 'disabled' : ''}>${ui.directoryPicking ? '<span class="spinner" style="width:15px;height:15px;margin:0;border-width:2px"></span>' : icon('folder')}${ui.directoryPicking ? '等待选择…' : '选择下载目录'}</button>
     <button class="btn btn-secondary" type="button" data-action="refresh-state">${icon('refresh')}刷新授权</button>`,
  )}
  ${globalWarningsHtml()}
  <section class="folder-hero">
    <div class="folder-hero-content">
      <span class="eyebrow">当前下载保存位置</span>
      <h2>${esc(ses.downloadDirLabel)}</h2>
      <p>${ses.downloadDirManaged
        ? '目前使用应用内部默认目录。建议通过飞牛目录选择器选择你在飞牛上的文件夹，这样下载文件也会出现在你的文件管理中。'
        : ses.downloadDirAuthorized
          ? '该目录已通过飞牛目录选择器授权。qBittorrent 的新任务会默认保存到这里；没有选目录的已有任务不会改变位置。'
          : '当前下载目录尚未通过飞牛授权，qBittorrent 可能无法写入。请重新选择该文件夹，或授权一个新的下载位置。'}</p>
      <div class="folder-hero-actions">
        <button class="btn btn-primary" type="button" data-action="pick-directory" ${ui.directoryPicking ? 'disabled' : ''}>${icon('folder')}${ui.directoryPicking ? '等待选择…' : '选择下载目录'}</button>
        <a class="btn btn-secondary" href="#/torrents">${icon('list')}查看下载任务</a>
      </div>
      <div class="folder-meter">
        ${dirBadge}
        ${free}
        ${ses.downloadDirWritable === false ? '<span class="badge badge-danger">当前账号无写入权限</span>' : ''}
      </div>
      ${writableWarning}
    </div>
  </section>
  <section class="card">
    <div class="card-header">
      <div class="card-title-wrap">
        <h3 class="card-title">已授权目录 <span class="badge badge-primary">${state.directories.length}</span></h3>
        <p class="card-subtitle">飞牛已授权给 qBittorrent 应用的文件夹</p>
      </div>
    </div>
    <div class="card-body">
      ${listBody}
    </div>
  </section>
  <div class="banner banner-info folder-hint">
    ${icon('info')}
    <div><strong>目录是怎么授权的？</strong> 点击「选择下载目录」会打开飞牛目录选择器。选定目录后，飞牛会把访问权限授予 qBittorrent 的应用用户，本应用再通过 qBittorrent 的内部 API 把默认下载位置设为该目录。整个过程不需要手动输入路径，也不需要设置 qBittorrent 账号密码。</div>
  </div>`;
}

// ---------------------------------------------------------------------------
// Settings page

function renderSettings() {
  const ses = state.session;
  const checked = (b) => (b ? 'checked' : '');
  return `${globalWarningsHtml()}
  <div class="settings-grid">
    <section class="card">
      <div class="card-header">
        <div class="card-title-wrap">
          <h3 class="card-title">速度限制</h3>
          <p class="card-subtitle">单位为 KB/s，保存后立即写入 qBittorrent 设置并生效。</p>
        </div>
        <div class="card-tools"><span class="badge ${ses.altSpeedEnabled ? 'badge-success' : 'badge-muted'}">${ses.altSpeedEnabled ? '备用限速使用中' : '常规限速'}</span></div>
      </div>
      <div class="card-body">
        <form id="speed-form" autocomplete="off">
          <div class="form-grid">
            <div class="field">
              <label class="check-row" for="setting-down-enabled"><input type="checkbox" id="setting-down-enabled" ${checked(ses.speedLimitDownEnabled)}> 启用下载限速</label>
              <div class="input-unit">
                <input class="text-input" type="number" id="setting-down" min="0" max="1048576" step="1" inputmode="numeric" value="${Number(ses.speedLimitDown) || 0}" aria-label="下载限速 KB/s">
                <span>KB/s</span>
              </div>
              <p class="field-help">0 表示不做速度限制。</p>
            </div>
            <div class="field">
              <label class="check-row" for="setting-up-enabled"><input type="checkbox" id="setting-up-enabled" ${checked(ses.speedLimitUpEnabled)}> 启用上传限速</label>
              <div class="input-unit">
                <input class="text-input" type="number" id="setting-up" min="0" max="1048576" step="1" inputmode="numeric" value="${Number(ses.speedLimitUp) || 0}" aria-label="上传限速 KB/s">
                <span>KB/s</span>
              </div>
              <p class="field-help">0 表示不做速度限制。</p>
            </div>
            <div class="field field-full">
              <label class="check-row" for="setting-alt-enabled"><input type="checkbox" id="setting-alt-enabled" ${checked(ses.altSpeedEnabled)}> 启用备用限速（替代速度）</label>
              <p class="field-help">打开后会使用下面的备用速度，适合在需要安静或节省带宽时快速切换。</p>
            </div>
            <div class="field">
              <label class="field-label" for="setting-alt-down">备用下载限速</label>
              <div class="input-unit">
                <input class="text-input" type="number" id="setting-alt-down" min="0" max="1048576" step="1" inputmode="numeric" value="${Number(ses.altSpeedDown) || 0}" aria-label="备用下载限速 KB/s">
                <span>KB/s</span>
              </div>
            </div>
            <div class="field">
              <label class="field-label" for="setting-alt-up">备用上传限速</label>
              <div class="input-unit">
                <input class="text-input" type="number" id="setting-alt-up" min="0" max="1048576" step="1" inputmode="numeric" value="${Number(ses.altSpeedUp) || 0}" aria-label="备用上传限速 KB/s">
                <span>KB/s</span>
              </div>
            </div>
          </div>
          <div class="form-actions">
            <span class="note">限速的单位是 KB/s。保存后会立即应用到 qBittorrent。</span>
            <button class="btn btn-secondary" type="button" data-action="reset-settings">恢复当前值</button>
            <button class="btn btn-primary" type="submit">${icon('check')}保存速度设置</button>
          </div>
        </form>
      </div>
    </section>
    <div class="stack">
      <section class="card">
        <div class="card-header">
          <div class="card-title-wrap">
            <h3 class="card-title">运行与安全</h3>
            <p class="card-subtitle">当前会话连接信息</p>
          </div>
        </div>
        <div class="card-body">
          <dl class="info-list">
            <div class="info-row"><dt>${icon('server')}qBittorrent</dt><dd>${esc(ses.version || state.app.qbittorrentVersion)}</dd></div>
            <div class="info-row"><dt>${icon('shield')}qBittorrent 登录</dt><dd>仅本机回环 · 飞牛网关鉴权</dd></div>
            <div class="info-row"><dt>${icon('lock')}内部 API 通道</dt><dd>${state.app.apiTransport === 'loopback' ? '本机回环地址' : '未知'}</dd></div>
            <div class="info-row"><dt>${icon('globe')}网页访问</dt><dd>iframe · 统一网关</dd></div>
            <div class="info-row"><dt>${icon('wifi')}Peer 端口</dt><dd>${ses.peerPort || '—'} / TCP+UDP</dd></div>
            <div class="info-row"><dt>${icon('activity')}DHT / LSD</dt><dd>${ses.dhtEnabled ? 'DHT 已启用' : 'DHT 未启用'} · LSD ${ses.lpdEnabled ? '开' : '关'}</dd></div>
            <div class="info-row"><dt>${icon('list')}下载队列</dt><dd>${ses.downloadQueueEnabled ? `${ses.downloadQueueSize} 个任务` : '未启用'}</dd></div>
            <div class="info-row"><dt>${icon('clock')}做种队列</dt><dd>${ses.seedQueueEnabled ? `${ses.seedQueueSize} 个任务` : '未启用'}</dd></div>
          </dl>
        </div>
      </section>
      <section class="card">
        <div class="card-header">
          <div class="card-title-wrap">
            <h3 class="card-title">关于 qBittorrent 管理面板</h3>
          </div>
        </div>
        <div class="card-body">
          <dl class="info-list">
            <div class="info-row"><dt>面板版本</dt><dd>v${esc(state.app.version)}</dd></div>
            <div class="info-row"><dt>上游主程序</dt><dd>qBittorrent ${esc(state.app.upstreamVersion)}</dd></div>
            <div class="info-row"><dt>当前飞牛用户</dt><dd>${esc(state.user.username || state.user.uid)} · 管理员</dd></div>
            <div class="info-row"><dt>许可证</dt><dd>GPL-3.0+（qBittorrent）</dd></div>
          </dl>
          <p class="field-help" style="margin-top:14px">管理界面仅对飞牛管理员开放。所有请求先由飞牛统一网关校验登录态，再转发给应用本机的 Unix Socket 服务。</p>
        </div>
      </section>
    </div>
  </div>`;
}

// ---------------------------------------------------------------------------
// Actions

function selectedIds() {
  return [...ui.selected];
}

function idsFromButton(button) {
  return String(button.dataset.ids || '').split(',').map((id) => id.trim()).filter(Boolean);
}

async function performTorrentAction(action, ids) {
  if (!ids.length || ui.actionBusy) return;
  ui.actionBusy = true;
  try {
    await apiPost('api/torrents/action', { ids, action });
    const labels = { start: '已开始', stop: '已暂停', verify: '已开始校验', reannounce: '已重新汇报', remove: '已移除', 'remove-data': '已移除并删除文件' };
    showToast(`${ids.length} 个任务${labels[action] || '操作完成'}`, 'success');
    if (action === 'remove' || action === 'remove-data') for (const id of ids) ui.selected.delete(id);
    await refreshState({ forceRender: true });
  } catch (err) {
    showToast(err.message || String(err), 'error', '任务操作失败');
  } finally {
    ui.actionBusy = false;
  }
}

async function confirmRemove(deleteData) {
  if (!ui.modal || ui.modal.kind !== 'remove' || ui.modal.busy) return;
  const ids = ui.modal.ids;
  ui.modal.busy = true;
  ui.modal.error = '';
  renderModal();
  try {
    await apiPost('api/torrents/action', { ids, action: deleteData ? 'remove-data' : 'remove' });
    for (const id of ids) ui.selected.delete(id);
    ui.modal = null;
    renderModal();
    showToast(deleteData ? `已移除 ${ids.length} 个任务并删除本地文件` : `已移除 ${ids.length} 个任务，下载文件保留`, 'success', '任务已移除');
    await refreshState({ forceRender: true });
  } catch (err) {
    ui.modal.busy = false;
    ui.modal.error = err.message || String(err);
    renderModal();
  }
}

function readFileAsBase64(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const result = String(reader.result || '');
      const comma = result.indexOf(',');
      resolve(comma >= 0 ? result.slice(comma + 1) : result);
    };
    reader.onerror = () => reject(reader.error || new Error('读取文件失败'));
    reader.readAsDataURL(file);
  });
}

function collectSpeedForm() {
  const num = (id) => Number($(id)?.value);
  return {
    speedLimitDown: num('setting-down'),
    speedLimitDownEnabled: Boolean($('setting-down-enabled')?.checked),
    speedLimitUp: num('setting-up'),
    speedLimitUpEnabled: Boolean($('setting-up-enabled')?.checked),
    altSpeedDown: num('setting-alt-down'),
    altSpeedUp: num('setting-alt-up'),
    altSpeedEnabled: Boolean($('setting-alt-enabled')?.checked),
  };
}

async function saveSpeedSettings(event) {
  event.preventDefault();
  const payload = collectSpeedForm();
  for (const [key, label] of [['speedLimitDown', '下载限速'], ['speedLimitUp', '上传限速'], ['altSpeedDown', '备用下载限速'], ['altSpeedUp', '备用上传限速']]) {
    if (!Number.isFinite(payload[key]) || payload[key] < 0 || payload[key] > 1048576) {
      showToast(`${label}需在 0–1048576 KB/s 之间`, 'error', '无法保存设置');
      return;
    }
  }
  const submit = event.submitter || $('speed-form')?.querySelector('button[type="submit"]');
  if (submit) submit.disabled = true;
  try {
    await apiPost('api/settings/speed', payload);
    settingsDirty = false;
    showToast('速度设置已保存并立即生效', 'success', '设置已更新');
    await refreshState({ forceRender: true });
    renderMain();
  } catch (err) {
    showToast(err.message || String(err), 'error', '保存速度设置失败');
  } finally {
    if (submit) submit.disabled = false;
  }
}

// ---------------------------------------------------------------------------
// Event wiring

function routeFromHash() {
  const match = window.location.hash.match(/^#\/([a-z]+)/);
  return match && ROUTES.includes(match[1]) ? match[1] : 'overview';
}

function onRouteChange() {
  const next = routeFromHash();
  if (next !== ui.view) {
    ui.view = next;
    ui.filter = 'all';
    ui.search = '';
    ui.selected.clear();
    settingsDirty = false;
    window.scrollTo({ top: 0, behavior: 'auto' });
  }
  closeSidebar();
  if (state) {
    renderMain();
    syncChrome();
  }
}

function openModalFromTab(tab) {
  captureAddForm();
  ui.modal.tab = tab;
  ui.modal.error = '';
  renderModal();
}

async function handleAddFile(file) {
  if (!file) return;
  if (!/\.torrent$/i.test(file.name)) {
    showToast('请选择扩展名为 .torrent 的种子文件', 'error');
    return;
  }
  if (file.size > MAX_TORRENT_FILE) {
    showToast('种子文件不能超过 16 MB', 'error');
    return;
  }
  ui.modal.file = file;
  ui.modal.error = '';
  renderModal();
}

async function submitAddForm(event) {
  event.preventDefault();
  if (!ui.modal || ui.modal.kind !== 'add' || ui.modal.busy) return;
  captureAddForm();
  const m = ui.modal;
  m.error = '';
  let source;
  if (m.tab === 'link') {
    source = (m.source || '').trim();
    if (!source) {
      m.error = '请输入磁力链接或种子地址。';
      renderModal();
      return;
    }
  } else if (!m.file) {
    m.error = '请先选择一个 .torrent 种子文件。';
    renderModal();
    return;
  }
  if (!m.dir) {
    m.error = '还没有可用的下载目录，请先在「下载目录」中授权目录。';
    renderModal();
    return;
  }
  m.busy = true;
  renderModal();
  try {
    const payload = { source: '', metainfo: '', fileName: '', downloadDir: m.dir, paused: Boolean(m.paused) };
    if (m.tab === 'link') payload.source = source;
    else {
      payload.fileName = m.file?.name || '';
      payload.metainfo = await readFileAsBase64(m.file);
    }
    const result = await apiPost('api/torrents/add', payload);
    const name = result.torrent?.name || (m.tab === 'file' ? m.file?.name : '新任务') || '新任务';
    ui.modal = null;
    renderModal();
    showToast(result.status === 'duplicate' ? `该任务已经存在：${name}` : `已添加并开始处理：${name}`, result.status === 'duplicate' ? 'info' : 'success', result.status === 'duplicate' ? '任务已存在' : '已添加下载任务');
    await refreshState({ forceRender: true });
  } catch (err) {
    m.busy = false;
    m.error = err.message || String(err);
    renderModal();
  }
}

async function handleAction(action, button, event) {
  switch (action) {
    case 'refresh-state':
      event.preventDefault();
      await manualRefresh();
      break;
    case 'open-add':
      event.preventDefault();
      openAddModal('link');
      break;
    case 'pick-directory':
      event.preventDefault();
      await pickDirectory();
      break;
    case 'use-directory': {
      event.preventDefault();
      const index = Number(button.dataset.index);
      const dir = state?.directories?.[index];
      if (dir) await setDownloadDir(dir.path);
      break;
    }
    case 'set-filter':
      ui.filter = button.dataset.filter || 'all';
      ui.selected.clear();
      renderMain();
      break;
    case 'clear-filters':
      ui.filter = 'all';
      ui.search = '';
      ui.selected.clear();
      renderMain();
      break;
    case 'torrent-start':
      await performTorrentAction('start', idsFromButton(button));
      break;
    case 'torrent-stop':
      await performTorrentAction('stop', idsFromButton(button));
      break;
    case 'torrent-remove':
      openRemoveModal(idsFromButton(button));
      break;
    case 'bulk-start':
      await performTorrentAction('start', selectedIds());
      break;
    case 'bulk-stop':
      await performTorrentAction('stop', selectedIds());
      break;
    case 'bulk-remove':
      openRemoveModal(selectedIds());
      break;
    case 'reset-settings':
      settingsDirty = false;
      renderMain();
      break;
    default:
      break;
  }
}

document.addEventListener('click', async (event) => {
  const target = event.target instanceof Element ? event.target : null;
  if (!target) return;

  if (target.closest('.toast-close')) {
    target.closest('.toast')?.remove();
    return;
  }

  const modalAction = target.closest('[data-modal-action]');
  if (modalAction) {
    const action = modalAction.dataset.modalAction;
    if (action === 'close') {
      event.preventDefault();
      closeModal();
    } else if (action === 'add-tab') {
      if (!modalIsBusy()) openModalFromTab(modalAction.dataset.tab === 'file' ? 'file' : 'link');
    } else if (action === 'confirm-remove') {
      event.preventDefault();
      await confirmRemove(modalAction.dataset.delete === '1');
    }
    return;
  }

  if (target.matches('[data-modal-backdrop]') && !modalIsBusy()) {
    closeModal();
    return;
  }

  const actionEl = target.closest('[data-action]');
  if (actionEl && $('page-content')?.contains(actionEl)) {
    await handleAction(actionEl.dataset.action, actionEl, event);
  }
});

document.addEventListener('change', async (event) => {
  const target = event.target;
  if (!(target instanceof HTMLElement)) return;
  if (target.classList.contains('row-check')) {
    const id = String(target.dataset.id || '');
    if (!id) return;
    if (target.checked) ui.selected.add(id); else ui.selected.delete(id);
    syncSelectionUi();
    return;
  }
  if (target.id === 'check-all') {
    const ids = visibleTorrents().map((t) => t.id);
    if (target.checked) for (const id of ids) ui.selected.add(id);
    else for (const id of ids) ui.selected.delete(id);
    renderMain();
    return;
  }
  if (target.id === 'add-file-input') {
    await handleAddFile(target.files && target.files[0]);
    return;
  }
  if (target.closest('#speed-form')) {
    settingsDirty = true;
    return;
  }
});

document.addEventListener('submit', async (event) => {
  if (event.target?.id === 'add-form') await submitAddForm(event);
  else if (event.target?.id === 'speed-form') await saveSpeedSettings(event);
});

document.addEventListener('input', (event) => {
  const target = event.target;
  if (!(target instanceof HTMLElement)) return;
  if (target.id === 'torrent-search') {
    ui.search = target.value;
    ui.selected.clear();
    if (composingSearch) return;
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      if (ui.view === 'torrents') renderMain();
    }, 160);
  } else if (target.closest('#speed-form')) {
    settingsDirty = true;
  }
});

document.addEventListener('compositionstart', (event) => {
  if (event.target?.id === 'torrent-search') composingSearch = true;
});
document.addEventListener('compositionend', (event) => {
  if (event.target?.id !== 'torrent-search') return;
  composingSearch = false;
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => { if (ui.view === 'torrents') renderMain(); }, 40);
});

document.addEventListener('dragenter', (event) => {
  if (ui.modal?.kind === 'add' && ui.modal.tab === 'file' && event.target instanceof Element) {
    const drop = event.target.closest('.file-drop');
    if (drop) { event.preventDefault(); drop.classList.add('dragover'); }
  }
});
document.addEventListener('dragover', (event) => {
  if (ui.modal?.kind === 'add' && ui.modal.tab === 'file' && event.target instanceof Element) {
    const drop = event.target.closest('.file-drop');
    if (drop) { event.preventDefault(); drop.classList.add('dragover'); }
  }
});
document.addEventListener('dragleave', (event) => {
  if (event.target instanceof Element) event.target.closest('.file-drop')?.classList.remove('dragover');
});
document.addEventListener('drop', async (event) => {
  if (ui.modal?.kind !== 'add' || ui.modal.tab !== 'file' || !(event.target instanceof Element)) return;
  const drop = event.target.closest('.file-drop');
  if (!drop) return;
  event.preventDefault();
  drop.classList.remove('dragover');
  const file = event.dataTransfer?.files?.[0];
  await handleAddFile(file);
});

document.addEventListener('keydown', (event) => {
  if (!ui.modal) return;
  if (event.key === 'Escape') {
    if (!modalIsBusy()) closeModal();
    return;
  }
  if (event.key === 'Tab') {
    const focusables = [...$('modal-root').querySelectorAll('button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])')]
      .filter((el) => el.offsetParent !== null);
    if (!focusables.length) return;
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  }
});

window.addEventListener('hashchange', onRouteChange);
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible' && state) refreshState().catch(() => {});
});

$('menu-toggle').addEventListener('click', () => {
  if ($('sidebar').classList.contains('is-open')) closeSidebar(); else openSidebar();
});
$('sidebar-backdrop').addEventListener('click', closeSidebar);
document.querySelectorAll('.nav-link').forEach((link) => link.addEventListener('click', () => closeSidebar()));
$('refresh-button').addEventListener('click', manualRefresh);
$('theme-toggle').addEventListener('click', toggleTheme);
$('boot-retry').addEventListener('click', () => window.location.reload());

// ---------------------------------------------------------------------------
// Boot

function showBootError(title, message) {
  const card = document.querySelector('.boot-card');
  if (card) card.classList.add('is-error');
  $('boot-title').textContent = title;
  $('boot-message').textContent = message;
  $('boot-retry').hidden = false;
  const spinner = $('boot-spinner');
  if (spinner) spinner.hidden = true;
}

function hideBoot() {
  const boot = $('boot-screen');
  if (boot) boot.hidden = true;
  document.body.classList.remove('is-loading');
}

function startPolling() {
  if (startPolling.timer) return;
  startPolling.timer = setInterval(async () => {
    if (document.visibilityState !== 'visible' || pollBusy) return;
    pollBusy = true;
    try { await refreshState(); } finally { pollBusy = false; }
  }, 3000);
}

async function boot() {
  applyTheme(initialTheme());
  sdkInitPromise = initSdk();
  const initialHref = window.location.href;
  // parseAppAuthCallback is a pure query parser, so the callback can be
  // handled right after the first state load. If the SDK was not ready yet,
  // retry after sdkInitPromise below.
  let authResult = readAuthCallback(initialHref);
  cleanAuthQuery();
  ui.view = routeFromHash();
  try {
    await refreshState({ initial: true, forceRender: false });
  } catch (err) {
    console.error('initial state failed:', err);
    if (err instanceof ApiError && err.status === 401) {
      showBootError('无法验证飞牛登录状态', '请先登录飞牛 fnOS，再从飞牛桌面或飞牛 App 打开 qBittorrent 下载。');
    } else if (err instanceof ApiError && err.status === 403) {
      showBootError('仅限飞牛管理员使用', err.message || '当前飞牛账号没有管理 qBittorrent 的权限。');
    } else if (err instanceof ApiError && err.status === 503) {
      showBootError('qBittorrent 服务正在启动', err.message || '后台服务尚未就绪，请稍后重试。');
    } else {
      showBootError('无法连接到 qBittorrent 管理服务', err.message || '请确认应用正在运行，并从飞牛桌面重新打开。');
    }
    return;
  }
  hideBoot();
  renderMain();
  startPolling();
  let authHandled = false;
  if (authResult) {
    await handleAuthCallback(authResult);
    authHandled = true;
  }
  await sdkInitPromise;
  if (!authHandled) {
    const lateResult = readAuthCallback(initialHref);
    if (lateResult) await handleAuthCallback(lateResult);
  }
  if (ui.view === 'settings') {
    // Bind initial values without triggering dirty tracking; polling is skipped
    // for this view while the user edits.
    settingsDirty = false;
  }
}

boot().catch((err) => {
  console.error('boot failed:', err);
  showBootError('页面初始化失败', err.message || String(err));
});
