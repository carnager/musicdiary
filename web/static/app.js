/* musicdiary web interface. Plain JS, no build step. */
'use strict';

// ---------------------------------------------------------------- helpers
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
class Raw { constructor(s) { this.s = s; } toString() { return this.s; } }
const raw = (s) => new Raw(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
function safeURL(u) {
  if (!u || typeof u !== 'string') return '';
  try {
    const p = new URL(u);
    return (p.protocol === 'http:' || p.protocol === 'https:') ? p.href : '';
  } catch {
    return '';
  }
}
function val(v) {
  if (v instanceof Raw) return v.s;
  if (Array.isArray(v)) return v.map(val).join('');
  if (v === null || v === undefined || v === false) return '';
  return esc(v);
}
function html(strings, ...vals) {
  let out = strings[0];
  for (let i = 0; i < vals.length; i++) out += val(vals[i]) + strings[i + 1];
  return raw(out);
}
const store = {
  get(k, d) { try { const v = localStorage.getItem(k); return v === null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch { } },
};

const nf = new Intl.NumberFormat();
const fmt = (n) => nf.format(Math.round(n || 0));
const plural = (n, s, p) => `${fmt(n)} ${n === 1 ? s : (p || s + 's')}`;
function fmtDur(sec) {
  sec = Math.round(sec || 0);
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  if (d > 0) return raw(`${fmt(d)}<small>d</small> ${h}<small>h</small>`);
  if (h > 0) return raw(`${h}<small>h</small> ${m}<small>m</small>`);
  return raw(`${m}<small>m</small>`);
}
function fmtDurText(sec) {
  sec = Math.round(sec || 0);
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  if (d > 0) return `${fmt(d)}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}
const dateFmt = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
const dayFmt = new Intl.DateTimeFormat(undefined, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
const timeFmt = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' });
const monthFmt = new Intl.DateTimeFormat(undefined, { month: 'long', year: 'numeric' });
const fmtDate = (ts) => ts ? zoneFormat(ts, { day: 'numeric', month: 'short', year: 'numeric' }) : '—';
function ago(ts) {
  const s = Date.now() / 1000 - ts;
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 86400 * 7) return `${Math.floor(s / 86400)} d ago`;
  return fmtDate(ts);
}
const pct = (x, digits = 0) => `${(x * 100).toFixed(digits)}%`;
function debounce(fn, ms) { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; }
const isoDate = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

const icons = {
  heart: '<svg viewBox="0 0 24 24" width="18" height="18" stroke="currentColor" stroke-width="1.9" stroke-linejoin="round"><path d="M12 20s-7.5-4.6-7.5-10A4.3 4.3 0 0 1 12 7.4 4.3 4.3 0 0 1 19.5 10c0 5.4-7.5 10-7.5 10z"/></svg>',
  trash: '<svg viewBox="0 0 24 24"><path d="M5 7h14M10 7V5h4v2M7 7l1 13h8l1-13"/></svg>',
  left: '<svg viewBox="0 0 24 24"><path d="m14 6-6 6 6 6"/></svg>',
  right: '<svg viewBox="0 0 24 24"><path d="m10 6 6 6-6 6"/></svg>',
  down: '<svg viewBox="0 0 24 24"><path d="m6 10 6 6 6-6"/></svg>',
  refresh: '<svg viewBox="0 0 24 24"><path d="M19 12a7 7 0 1 1-2-4.9M19 4v4h-4"/></svg>',
  copy: '<svg viewBox="0 0 24 24"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3"/></svg>',
  close: '<svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>',
  pencil: '<svg viewBox="0 0 24 24"><path d="m5 19 1-4L16.5 4.5l3 3L9 18z"/></svg>',
  calendar: '<svg viewBox="0 0 24 24"><rect x="4" y="5.5" width="16" height="14.5" rx="2"/><path d="M8 3v4M16 3v4M4 10.5h16"/></svg>',
  plus: '<svg viewBox="0 0 24 24"><path d="M12 5v14M5 12h14"/></svg>',
};

const img = {
  artist: (id) => `/img/artist/${id}`,
  album: (id) => `/img/album/${id}`,
  listen: (l) => l.album_id ? `/img/album/${l.album_id}` : `/img/artist/${l.artist_id}`,
};

// ---------------------------------------------------------------- api
let ME = null;
let VIEW_USER = null;
let LAST_ME_PATH = undefined;
function mePath() {
  if (!VIEW_USER) return '/api/me';
  const video = /^\/u\/[^/]+\/video(?:\/|$)/.test(location.pathname);
  return '/api/me?user=' + encodeURIComponent(VIEW_USER) + (video ? '&module=video' : '');
}
const hasModule = (name) => (ME?.modules || ['music']).includes(name);
const canEdit = () => !!(ME && ME.authenticated && (!VIEW_USER || VIEW_USER.toLowerCase() === (ME.username || '').toLowerCase()));
const uPrefix = () => VIEW_USER ? `/u/${encodeURIComponent(VIEW_USER)}` : '';
function uHref(path) {
  if (!VIEW_USER) return path;
  if (path === '/') return uPrefix();
  return uPrefix() + path;
}
function dpath(path) {
  if (!VIEW_USER) return path;
  const sep = path.includes('?') ? '&' : '?';
  return `${path}${sep}user=${encodeURIComponent(VIEW_USER)}`;
}
const dapi = (path, opts) => api(dpath(path), opts);
function viewingCount() {
  if (VIEW_USER && ME?.viewing) return ME.viewing.listens || 0;
  return ME?.listens || 0;
}
class APIError extends Error { constructor(msg, code) { super(msg); this.code = code; } }
async function api(path, opts = {}) {
  const o = { headers: {}, credentials: 'same-origin', ...opts };
  if (o.body && !(o.body instanceof FormData) && !(o.body instanceof Blob) && typeof o.body !== 'string') {
    o.body = JSON.stringify(o.body);
    o.headers['Content-Type'] = 'application/json';
  }
  const r = await fetch(path, o);
  let data = null;
  try { data = await r.json(); } catch { }
  if (!r.ok) {
    if (r.status === 401 && !path.startsWith('/api/login')) {
      LAST_ME_PATH = undefined;
      ME && (ME.authenticated = false);
      if (!VIEW_USER && (!ME || !ME.can_read || opts.method)) { navigate('/login?next=' + encodeURIComponent(location.pathname + location.search)); }
    }
    throw new APIError((data && (data.error || data.message)) || `HTTP ${r.status}`, r.status);
  }
  return data;
}

function toast(msg, err) {
  const t = $('#toast');
  t.textContent = msg;
  t.className = 'toast' + (err ? ' err' : '');
  t.hidden = false;
  clearTimeout(toast.t);
  toast.t = setTimeout(() => (t.hidden = true), 3200);
}

async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch { /* fall back to execCommand on HTTP or denied permission */ }
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.cssText = 'position:fixed;top:-9999px;left:-9999px;opacity:0';
  document.body.appendChild(ta);
  ta.focus();
  ta.select();
  ta.setSelectionRange(0, text.length);
  let ok = false;
  try { ok = document.execCommand('copy'); } catch { ok = false; }
  ta.remove();
  return ok;
}

// ---------------------------------------------------------------- range
const PERIODS = [['week', 'Week'], ['month', 'Month'], ['year', 'Year'], ['all', 'All time']];
const ROLLING = [['7d', 'Last 7 days'], ['30d', 'Last 30 days'], ['90d', 'Last 90 days'], ['365d', 'Last 365 days'], ['custom', 'Custom…']];
function rangeParams(q) {
  const p = new URLSearchParams();
  const period = q.get('period') || store.get('md-period', 'week');
  p.set('period', period);
  for (const k of ['date', 'from', 'to']) if (q.get(k)) p.set(k, q.get(k));
  return p;
}
function periodControl(range, q) {
  const cur = range.period;
  const link = (changes) => {
    const p = new URLSearchParams(q);
    for (const [k, v] of Object.entries(changes)) { if (v === null) p.delete(k); else p.set(k, v); }
    return location.pathname + '?' + p.toString();
  };
  const rolling = ROLLING.some(([k]) => k === cur);
  return html`<div class="period">
    <div class="seg">${PERIODS.map(([k, l]) => html`<button data-go="${link({ period: k, date: null, from: null, to: null })}" data-period="${k}" class="${cur === k ? 'on' : ''}">${l}</button>`)}</div>
    <select class="period-more${rolling ? ' on' : ''}" aria-label="More periods">
      <option value="">${rolling ? '' : 'More…'}</option>
      ${ROLLING.map(([k, l]) => html`<option value="${k}" ${cur === k ? raw('selected') : ''}>${l}</option>`)}
    </select>
    ${cur === 'custom' ? html`<span class="row period-custom"><input type="date" class="cf" value="${q.get('from') || ''}"><span class="faint">–</span><input type="date" class="ct" value="${q.get('to') || ''}"><button class="small btn apply-custom">Apply</button></span>` : ''}
    ${range.prev ? html`<span class="period-nav">
      <button class="icon-btn" data-go="${link({ date: range.prev })}" title="Previous">${raw(icons.left)}</button>
      <button class="icon-btn" ${range.next ? raw(`data-go="${esc(link({ date: range.next }))}"`) : raw('disabled')} title="Next">${raw(icons.right)}</button>
    </span>` : ''}
  </div>`;
}
function bindPeriod(root, q, { persist = true } = {}) {
  $$('[data-go]', root).forEach((b) => b.addEventListener('click', () => {
    if (persist && b.dataset.period) store.set('md-period', b.dataset.period);
    navigate(b.dataset.go);
  }));
  const sel = $('.period-more', root);
  sel && sel.addEventListener('change', () => {
    const v = sel.value; if (!v) return;
    const p = new URLSearchParams(q);
    p.set('period', v); p.delete('date');
    if (v === 'custom') {
      const t = new Date(), f = new Date(Date.now() - 29 * 86400000);
      if (!p.get('from')) p.set('from', isoDate(f));
      if (!p.get('to')) p.set('to', isoDate(t));
    } else { p.delete('from'); p.delete('to'); if (persist) store.set('md-period', v); }
    navigate(location.pathname + '?' + p);
  });
  const ap = $('.apply-custom', root);
  ap && ap.addEventListener('click', () => {
    const p = new URLSearchParams(q);
    p.set('period', 'custom'); p.delete('date');
    p.set('from', $('.cf', root).value || '1970-01-01'); p.set('to', $('.ct', root).value || isoDate(new Date()));
    navigate(location.pathname + '?' + p);
  });
}

// ---------------------------------------------------------------- charts
function niceMax(v) {
  if (v <= 5) return 5;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10]) if (m * p >= v) return m * p;
  return v;
}
function bucketTip(b, unit) {
  if (unit === 'label') return b.tip || b.label;
  const d = new Date(b.start * 1000);
  let label;
  switch (unit) {
    case 'hour': label = `${String(d.getHours()).padStart(2, '0')}:00`; break;
    case 'day': label = dayFmt.format(d); break;
    case 'week': label = 'Week of ' + dateFmt.format(d); break;
    case 'month': label = monthFmt.format(d); break;
    default: label = String(d.getFullYear());
  }
  return label;
}
const chartReg = new Map();
let chartSeq = 0;
function barChart(buckets, opts = {}) {
  if (!buckets || !buckets.length) return html`<div class="empty">No data</div>`;
  const id = 'c' + (++chartSeq);
  chartReg.set(id, { buckets, opts });
  return raw(`<div class="chart" data-chart="${id}" style="height:${opts.h || 190}px"></div>`);
}
function drawChart(el) {
  const c = el._chart;
  if (!c) return;
  const { buckets } = c;
  const { unit = 'day', h = 190, cls = '', noun = 'scrobble', link = null } = c.opts;
  const W = Math.max(200, el.clientWidth), padL = 40, padB = 22, padT = 8;
  if (el._w === W) return;
  el._w = W;
  const max = niceMax(Math.max(1, ...buckets.map((b) => b.listens)));
  const n = buckets.length, slot = (W - padL) / n, bw = Math.max(1, Math.min(slot - 1, slot * (slot > 14 ? 0.7 : 0.82)));
  const innerH = h - padB - padT;
  let s = '';
  for (let i = 0; i <= 3; i++) {
    const y = Math.round(padT + innerH - innerH * i / 3) + 0.5;
    s += `<line class="grid" x1="${padL}" x2="${W}" y1="${y}" y2="${y}"/><text class="axis" x="${padL - 8}" y="${y + 4}" text-anchor="end">${fmt(max * i / 3)}</text>`;
  }
  const maxLabels = Math.max(2, Math.floor((W - padL) / 56));
  const every = Math.ceil(n / maxLabels);
  buckets.forEach((b, i) => {
    const x = padL + i * slot + (slot - bw) / 2;
    const bh = b.listens ? Math.max(2, innerH * b.listens / max) : 0;
    const href = b.listens && link ? link(b) : '';
    const goAttr = href ? ` data-bar-href="${esc(href)}"` : '';
    const clickCls = href ? ' clickable' : '';
    const tip = `<b>${fmt(b.listens)}</b> ${b.listens === 1 ? noun : noun + 's'} · ${esc(bucketTip(b, unit))}`;
    s += `<rect class="bar-bg${clickCls}" x="${padL + i * slot}" y="${padT}" width="${slot}" height="${innerH}" data-tip="${esc(tip)}"${goAttr}/>`;
    if (bh) s += `<rect class="bar-r ${cls}${clickCls}" x="${x}" y="${padT + innerH - bh}" width="${bw}" height="${bh}" rx="${Math.min(3, bw / 3)}" data-tip="${esc(tip)}"${goAttr}/>`;
    if (i % every === 0) {
      let lab = b.label;
      if (unit !== 'label') {
        const d = new Date(b.start * 1000);
        if (unit === 'day') lab = n > 10 ? String(d.getDate()) : b.label.split(' ')[0];
        if (unit === 'week') lab = d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
        if (unit === 'month') lab = n > 14 ? d.toLocaleDateString(undefined, { month: 'short', year: '2-digit' }) : d.toLocaleDateString(undefined, { month: 'short' });
      }
      s += `<text class="axis" x="${padL + i * slot + slot / 2}" y="${h - 5}" text-anchor="middle">${esc(lab)}</text>`;
    }
  });
  el.innerHTML = `<svg width="${W}" height="${h}" viewBox="0 0 ${W} ${h}">${s}</svg>`;
}
const chartRO = new ResizeObserver((entries) => entries.forEach((e) => drawChart(e.target)));
function hydrateCharts(root) {
  $$('.chart[data-chart]', root).forEach((el) => {
    const c = chartReg.get(el.dataset.chart);
    if (!c) return;
    chartReg.delete(el.dataset.chart);
    el._chart = c;
    chartRO.observe(el);
  });
}
const WD = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
function heatmap(clock) {
  const max = clock.max || 1;
  let s = '<div class="heat"><div></div>';
  for (let h = 0; h < 24; h++) s += `<div class="hh">${h % 3 === 0 ? h : ''}</div>`;
  clock.grid.forEach((row, d) => {
    s += `<div class="hl">${WD[d]}</div>`;
    row.forEach((v, h) => {
      const a = v ? 0.12 + 0.88 * Math.pow(v / max, 0.7) : 0;
      const style = v ? `background:color-mix(in srgb, var(--accent) ${Math.round(a * 100)}%, var(--surface-2))` : '';
      s += `<div class="c" style="${style}" data-tip="<b>${fmt(v)}</b> on ${WD[d]} ${String(h).padStart(2, '0')}:00–${String(h + 1).padStart(2, '0')}:00"></div>`;
    });
  });
  return raw(s + '</div>');
}
// tooltips
document.addEventListener('mouseover', (e) => {
  const t = e.target.closest('[data-tip]');
  const tip = $('#tip');
  if (!t) { tip.hidden = true; return; }
  tip.innerHTML = t.dataset.tip;
  const r = t.getBoundingClientRect();
  tip.style.left = `${Math.min(window.innerWidth - 80, Math.max(80, r.left + r.width / 2))}px`;
  tip.style.top = `${r.top}px`;
  tip.hidden = false;
});
window.addEventListener('scroll', () => ($('#tip').hidden = true), { passive: true });

// ---------------------------------------------------------------- shared pieces
function delta(cur, prev, prevLabel) {
  if (prev === undefined || prev === null) return '';
  const tip = prevLabel !== undefined ? `Previous period: ${prevLabel}` : 'vs previous period';
  if (!prev) return cur ? html`<span class="delta up" title="${tip}">new</span>` : html`<span class="delta" title="${tip}">0%</span>`;
  const d = (cur - prev) / prev;
  if (Math.abs(d) < 0.005) return html`<span class="delta" title="${tip}">0%</span>`;
  const sign = d > 0 ? '+' : '−';
  return html`<span class="delta ${d > 0 ? 'up' : 'down'}" title="${tip}">${sign}${Math.abs(d * 100).toFixed(0)}%</span>`;
}
function statCard(label, value, cur, prev, cls = '', prevLabel) {
  return html`<div class="stat ${cls}"><div class="label">${label}</div><div class="val-row"><div class="value">${value}</div>${prev !== undefined ? delta(cur, prev, prevLabel) : ''}</div></div>`;
}
function passwordNotice() {
  return !ME.password_set && canEdit() ? html`<div class="notice">No password is set, so anyone who can reach this server can change your data. <a href="/settings">Set a password</a></div>` : '';
}
function empty(title, text) { return html`<div class="empty"><div class="big">${title}</div>${text || ''}</div>`; }

// ---------------------------------------------------------------- modals
function openModal(title, body, { wide = false } = {}) {
  const bg = document.createElement('div');
  bg.className = 'modal-bg';
  bg.innerHTML = html`<div class="modal ${wide ? 'wide' : ''}" role="dialog" aria-modal="true">
    <div class="modal-head"><h2>${title}</h2><button class="icon-btn" data-close aria-label="Close">${raw(icons.close)}</button></div>
    <div class="modal-body">${body}</div>
  </div>`.s;
  const close = () => {
    document.removeEventListener('keydown', onKey);
    bg.remove();
  };
  const onKey = (e) => { if (e.key === 'Escape') close(); };
  bg.addEventListener('click', (e) => { if (e.target === bg || e.target.closest('[data-close]')) close(); });
  document.addEventListener('keydown', onKey);
  document.body.appendChild(bg);
  return { el: bg, close };
}

document.addEventListener('click', async (e) => {
  const button = e.target.closest('[data-copy]');
  if (!button) return;
  const ok = await copyText(button.dataset.copy);
  toast(ok ? 'Copied' : 'Copy failed', !ok);
});

async function pageLogin(view, q) {
  view.innerHTML = html`<div class="login">
    <div class="brand-mark" style="margin:0 auto;width:54px;height:54px"><svg viewBox="0 0 32 32" style="width:54px;height:54px"><path d="M8 6h13a3 3 0 0 1 3 3v17a1 1 0 0 1-1 1H9a3 3 0 0 1-3-3V8a2 2 0 0 1 2-2z" fill="none" stroke="currentColor" stroke-width="2"/><path d="M17 11v8.2a2.6 2.6 0 1 1-1.6-2.4V11h4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></div>
    <h1 class="page-title" style="margin-top:12px">musicdiary</h1>
    <form class="card" id="login">
      <label class="field">Username<input type="text" name="username" required autofocus autocomplete="username"></label>
      <label class="field">Password<input type="password" name="password" required autocomplete="current-password"></label>
      <button class="primary">Log in</button>
    </form>
  </div>`.s;
  $('#login', view).addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      await api('/api/login', { method: 'POST', body: { username: f.get('username'), password: f.get('password') } });
      VIEW_USER = null;
      await refreshMe();
      const next = q.get('next') || '/';
      navigate(next.startsWith('/') && !next.startsWith('//') ? next : '/', true);
    } catch (err) { toast(err.message, true); }
  });
}

// ---------------------------------------------------------------- router
let currentCleanup = null;
let currentLocationChange = null;
let renderSeq = 0;
const diaryModules = [musicModule, videoModule];
const sharedRoutes = [
  [/^\/diary$/, 'diary', (v, q) => pageDiary(v, q), true],
  [/^\/settings(?:\/([a-z]+))?$/, 'settings', (v, q, m) => pageSettings(v, m[1]), true],
  [/^\/login$/, '', (v, q) => pageLogin(v, q)],
];

let activeModule;
const musicMark = $('.side .brand-mark').innerHTML;
function availableModules() {
  if (VIEW_USER && ME?.viewing?.module === 'video') return [publicVideoModule];
  return diaryModules.filter(m => hasModule(m.id) && (!m.private || ME.authenticated && !VIEW_USER));
}

function updateNavLinks(path) {
  const available = availableModules();
  const multiple = available.length > 1;
  const scoped = VIEW_USER && ME.can_read;
  const mod = activeModule;
  const home = scoped ? uHref(mod === publicVideoModule ? mod.home : '/') : !multiple && mod === musicModule ? '/' : mod?.home || '/';
  const switcher = $('#module-switch');
  switcher.hidden = !multiple;
  switcher.innerHTML = val(available.map(m => html`<a href="${m.home}" data-module="${m.id}" ${m === mod ? raw('aria-current="true"') : ''}>${m.label}</a>`));
  const nav = $('#module-nav');
  nav.setAttribute('aria-label', mod?.label || 'Diary');
  nav.innerHTML = val((mod?.nav || []).map(([id, url, label, icon]) => {
    if (['import', 'devices'].includes(id) && (!ME.authenticated || scoped)) return '';
    const href = url === mod.home ? home : scoped ? uHref(url) : url;
    return html`<a href="${href}" data-nav="${id}"><svg viewBox="0 0 24 24" aria-hidden="true">${raw(icon)}</svg>${label}</a>`;
  }));
  const context = multiple && mod ? '?module=' + mod.id : '';
  $('[data-nav="diary"]').hidden = !multiple || !ME.journal && path !== '/diary';
  $('[data-nav="diary"]').href = '/diary' + context;
  $('[data-nav="settings"]').href = '/settings' + context;
  const video = mod?.id === 'video';
  $('.shared-nav').hidden = mod === publicVideoModule;
  const logo = $('.side .brand-mark');
  logo.innerHTML = video ? '<svg viewBox="0 0 32 32" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"><rect x="3" y="6" width="26" height="20" rx="3"/><path d="M13 11l8 5-8 5z"/></svg>' : musicMark;
  document.body.dataset.module = mod?.id || '';
  $$('.brand').forEach(a => {
    a.href = ME.can_read ? home : '/login';
    $('span:last-child', a).firstChild.textContent = multiple ? 'media' : video ? 'video' : 'music';
  });
  const search = $('#search');
  search.placeholder = mod?.search || '';
  if (document.activeElement !== search) search.value = path === '/video/search' ? new URLSearchParams(location.search).get('q') || '' : '';
  $('#search-results').hidden = true;
}

function updateChrome(path) {
  const authed = !!ME?.authenticated;
  const canRead = !!ME?.can_read;
  const onLogin = !VIEW_USER && path === '/login';
  const minimal = (!authed && !canRead) || onLogin;
  document.body.classList.toggle('no-auth', !authed);
  document.body.classList.toggle('no-read', minimal);
  document.body.classList.toggle('no-search', !canRead || onLogin || !activeModule?.search || path === '/diary');

  const tr = $('#top-right');
  if (authed) {
    const showLogout = ME.password_set || ME.multi_user;
    tr.innerHTML = html`${ME.multi_user ? html`<a class="user-pill" href="/" title="Your diary">${ME.username}</a>` : ''}${showLogout ? html`<button class="ghost small" id="logout">Log out</button>` : ''}`.s;
  } else if (!onLogin) {
    tr.innerHTML = html`<a class="btn small" href="/login">Log in</a>`.s;
  } else {
    tr.innerHTML = '';
  }
  const lo = $('#logout');
  lo && lo.addEventListener('click', async () => {
    await api('/api/logout', { method: 'POST' });
    VIEW_USER = null;
    await refreshMe();
    navigate(ME.can_read ? '/' : '/login');
  });
}

function navigate(url, replace) {
  const same = url === location.pathname + location.search && !replace;
  if (!same) history[replace ? 'replaceState' : 'pushState'](null, '', url);
  if (currentLocationChange?.()) return;
  render();
  if (!same) window.scrollTo(0, 0);
}

// Pages render into a new node. When the current page reloads after an edit,
// keep says how many entries were loaded and where the reader was.
async function render(keep) {
  const seq = ++renderSeq;
  selection?.close();
  currentLocationChange = null;
  if (currentCleanup) { try { currentCleanup(); } catch { } currentCleanup = null; }
  document.body.classList.remove('menu-open');
  const rawPath = location.pathname.replace(/\/+$/, '') || '/';
  const q = new URLSearchParams(location.search);
  const view = $('#view');

  let path = rawPath;
  const um = rawPath.match(/^\/u\/([^/]+)(\/.*)?$/);
  if (um) {
    try { VIEW_USER = decodeURIComponent(um[1]); } catch { VIEW_USER = um[1]; }
    path = um[2] || '/';
  } else {
    VIEW_USER = null;
  }

  const userChanged = LAST_ME_PATH !== mePath();
  if (userChanged) {
    await refreshMe();
    if (seq !== renderSeq) return;
  }
  const modules = availableModules();
  const preferred = modules.find(m => m.id === ME.home_module) || modules[0];
  if (!VIEW_USER && path === '/' && preferred && preferred !== musicModule && (!q.has('period') || !hasModule('music'))) {
    navigate(preferred.home, true);
    return;
  }
  if (path === '/video' && modules.includes(videoModule) && ['list', 'period', 'q', 'kind', 'date'].some(k => q.has(k))) {
    navigate(videoBookmark(q), true);
    return;
  }
  const previous = activeModule;
  const owner = modules.find(m => m.routes.some(([re]) => re.test(path)));
  activeModule = owner || modules.find(m => m.id === q.get('module')) || preferred;
  updateChrome(path);
  updateNavLinks(path);
  if (userChanged || previous !== activeModule) {
    playback = null;
    renderNowPlaying();
    pollNowPlaying();
  }

  if (!VIEW_USER && path === '/login' && ME?.authenticated) {
    navigate('/', true);
    return;
  }
  if (VIEW_USER && ME && !ME.can_read) {
    $$('.nav a').forEach((a) => a.classList.remove('active'));
    view.innerHTML = empty('Diary not found', html`This user does not exist or their diary is private.${ME.authenticated ? html`<div style="margin-top:12px"><a class="btn small" href="/">Back to my diary</a></div>` : ''}`).s;
    document.title = 'Diary not found · musicdiary';
    return;
  }
  if (!VIEW_USER && path !== '/login' && ME && !ME.can_read) {
    navigate('/login?next=' + encodeURIComponent(rawPath + location.search), true);
    return;
  }
  const route = (owner?.routes || sharedRoutes).find(([re]) => re.test(path));
  if (!route || (VIEW_USER && (route[3] || path === '/login'))) {
    $$('.nav a').forEach((a) => a.classList.remove('active'));
    view.innerHTML = empty('Page not found', html`<a href="${ME?.authenticated ? '/' : uHref('/')}">Back to overview</a>`).s;
    document.title = 'Page not found · musicdiary';
    return;
  }
  if ((owner?.private || route[3]) && ME && !ME.authenticated) {
    navigate('/login?next=' + encodeURIComponent(rawPath + location.search), true);
    return;
  }
  $$('.nav a').forEach(a => {
    const current = a.dataset.nav === route[1];
    a.classList.toggle('active', current);
    if (current) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  });
  const m = path.match(route[0]);
  const loader = setTimeout(() => { if (seq === renderSeq && !keep) view.innerHTML = '<div class="loading"><div class="spinner"></div></div>'; }, 120);
  const target = document.createElement('div');
  target._keep = keep;
  try {
    // render into a detached node so stale renders never flash
    await route[2](target, q, m);
    if (seq !== renderSeq) return;
    clearTimeout(loader);
    if (VIEW_USER && ME?.viewing && owner !== publicVideoModule) {
      const own = ME.authenticated && ME.username && ME.username.toLowerCase() === ME.viewing.username.toLowerCase();
      if (!own) {
        target.insertAdjacentHTML('afterbegin', html`<div class="profile-bar">
          <span>Viewing <b>${ME.viewing.username}</b>'s diary <span class="faint small">· ${plural(ME.viewing.listens, 'scrobble')}</span></span>
          <span class="spacer"></span>
          ${ME.authenticated ? html`<a class="btn small" href="/">Back to my diary</a>` : ''}
        </div>`.s);
      }
    }
    view.replaceChildren(target);
    currentLocationChange = target._onLocationChange || null;
    hydrateCharts(target);
    renderNowPlaying();
    if (target._afterAttach) target._afterAttach();
    const titleEl = $('.page-title, h1', target);
    const suffix = owner === publicVideoModule ? 'videodiary' : VIEW_USER && ME?.viewing ? `${ME.viewing.username} · musicdiary` : hasModule('video') ? 'mediadiary' : 'musicdiary';
    document.title = (titleEl ? titleEl.textContent.trim() + ' · ' : '') + suffix;
    if (keep) window.scrollTo(0, keep.y);
    else if (location.hash) { const el = document.getElementById(location.hash.slice(1)); el && el.scrollIntoView(); }
  } catch (err) {
    clearTimeout(loader);
    if (seq !== renderSeq) return;
    if (err.code === 401) return;
    view.innerHTML = empty(err.code === 404 ? 'Not found' : 'Error', esc(err.message)).s;
    console.error(err);
  }
}

document.addEventListener('click', (e) => {
  const bar = e.target.closest('[data-bar-href]');
  if (bar) { e.preventDefault(); $('#tip').hidden = true; navigate(bar.dataset.barHref); return; }
  const go = e.target.closest('button[data-go]');
  if (go && !go.closest('.period')) { e.preventDefault(); navigate(go.dataset.go); return; }
  const a = e.target.closest('a[href]');
  if (!a || a.target || a.hasAttribute('download') || e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  const href = a.getAttribute('href');
  if (!href.startsWith('/') || href.startsWith('//') || href.startsWith('/img/') || href.startsWith('/api/') || href.startsWith('/1/') || /^\/u\/[^/]+\/(?:video\/)?badge\//.test(href)) return;
  e.preventDefault();
  navigate(href);
});
window.addEventListener('popstate', () => {
  if (!currentLocationChange?.()) render();
});
$('#menu-btn').addEventListener('click', (e) => { e.stopPropagation(); document.body.classList.toggle('menu-open'); });
document.addEventListener('click', (e) => { if (document.body.classList.contains('menu-open') && !e.target.closest('.side')) document.body.classList.remove('menu-open'); });
$$('.theme-toggle').forEach((b) => b.addEventListener('click', () => {
  const cur = document.documentElement.dataset.theme === 'light' ? 'dark' : 'light';
  document.documentElement.dataset.theme = cur;
  try { localStorage.setItem('md-theme', cur); } catch { }
}));

async function refreshMe() {
  const path = mePath();
  const me = await api(path);
  if (path !== mePath()) return;
  LAST_ME_PATH = path;
  ME = me;
  const rawPath = location.pathname.replace(/\/+$/, '') || '/';
  const um = rawPath.match(/^\/u\/([^/]+)(\/.*)?$/);
  updateChrome(um ? (um[2] || '/') : rawPath);
}

// Only the latest request for the current diary may update the live slots.
let playback = null, playbackRequest = 0;
async function pollNowPlaying() {
  const request = ++playbackRequest;
  let next = null;
  try {
    if (ME?.can_read && activeModule === musicModule) next = (await dapi('/api/now-playing')).playing;
    if (ME?.can_read && activeModule?.id === 'video') next = await fetchNowWatching();
  } catch { /* Offline or signed out. Clear stale activity. */ }
  if (request !== playbackRequest) return;
  const previous = playback;
  if (previous === next || (previous && next &&
      Object.keys({...previous, ...next}).every(key => previous[key] === next[key]))) return;
  playback = next;
  renderNowPlaying();
  if (next?.metadata && next.metadata !== previous?.metadata) enrichNowWatching(next.metadata);
  if (activeModule === videoModule && location.pathname === '/video' &&
      previous?.id !== next?.id && $('.video-home-head') && !$('.modal-bg')) {
    // Reconcile Continue watching and Recently watched after playback changes.
    if (previous || $('.video-feature')?.dataset.titleId !== String(next?.id)) render();
  }
}

// The search box suggests titles from the active diary while you type.
function setupSearch() {
  const input = $('#search'), box = $('#search-results');
  let sel = -1, items = [];
  const close = () => { box.hidden = true; sel = -1; };
  const run = debounce(async () => {
    const module = activeModule, term = input.value.trim();
    if (!ME?.can_read || document.body.classList.contains('no-search') || !term) { close(); return; }
    let found;
    try { found = await module.find(term); } catch { return; }
    if (input.value.trim() !== term || activeModule !== module || document.activeElement !== input) return;
    box.innerHTML = found.s.trim() || '<div class="empty">No matches</div>';
    items = $$('.sr-item', box); sel = -1;
    box.hidden = false;
  }, 160);
  input.addEventListener('input', run);
  input.addEventListener('focus', () => input.value.trim() && run());
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { close(); input.blur(); return; }
    if (e.key === 'Enter' && sel < 0 && activeModule?.results && input.value.trim()) {
      e.preventDefault();
      navigate(activeModule.results + encodeURIComponent(input.value.trim()));
      input.blur();
      return;
    }
    if (box.hidden || !items.length) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      sel = (sel + (e.key === 'ArrowDown' ? 1 : sel < 0 ? 0 : -1) + items.length) % items.length;
      items.forEach((it, i) => it.classList.toggle('sel', i === sel));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      (items[sel] || items[0]).click();
    }
  });
  document.addEventListener('click', (e) => { if (!e.target.closest('.search')) close(); });
  box.addEventListener('click', (e) => { if (e.target.closest('a')) { close(); input.value = ''; } });
  document.addEventListener('keydown', (e) => {
    if (e.key === '/' && ME?.can_read && !document.body.classList.contains('no-search') && !$('.modal-bg') && !e.target.closest('input,textarea,select')) { e.preventDefault(); input.select(); }
  });
}

function renderNowPlaying() {
  const side = $('#side-np');
  const slot = $('#np-slot');
  if (activeModule?.id === 'video') renderNowWatching(playback, side, slot);
  else renderMusicPlaying(playback, side, slot);
}

(async function boot() {
  setupSearch();
  await render();
  const refresh = () => { if (!document.hidden && ME?.can_read) pollNowPlaying(); };
  document.addEventListener('visibilitychange', refresh);
  setInterval(refresh, 15000);
})();
