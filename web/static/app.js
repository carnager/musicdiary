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

function settingsPicker(name, label, value, hint) {
  return html`<div class="settings-picker">
    <label class="field" for="${name}-input">${label}</label>
    <div class="picker-control">
      <input type="hidden" name="${name}" value="${value}">
      <input type="text" id="${name}-input" role="combobox" aria-expanded="false" aria-autocomplete="list"
        aria-controls="${name}-options" aria-describedby="${name}-hint" autocomplete="off" spellcheck="false">
      <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m4 6 4 4 4-4"/></svg>
      <div id="${name}-options" class="picker-menu" role="listbox" aria-label="${label}" hidden></div>
    </div>
    <span class="hint" id="${name}-hint">${hint}</span>
  </div>`;
}

function pickerChoices(name, value, wikiDefault) {
  if (name === 'timezone') {
    let zones = [];
    try { zones = Intl.supportedValuesOf('timeZone'); } catch { }
    return [...new Set([...zones, 'UTC', value].filter(Boolean))].sort().map(zone => [zone, zone]);
  }
  const tmdb = name === 'tmdb_language';
  const locales = ['en-US','en-GB','de-DE','es-ES','es-MX','fr-FR','it-IT','nl-NL','pl-PL','pt-BR','pt-PT','sv-SE','da-DK','fi-FI','no-NO','cs-CZ','tr-TR','uk-UA','ru-RU','ar-SA','he-IL','ja-JP','zh-CN','zh-TW','ko-KR','hi-IN'];
  const codes = new Set(locales.map(code => tmdb ? code : code.split('-')[0]));
  if (value) codes.add(value);
  const names = new Intl.DisplayNames(['en'], {type: 'language'});
  const display = code => {
    try { return names.of(code) || code; } catch { return code; }
  };
  const choices = [...codes].map(code => [code, display(code)]).sort((a,b) => a[1].localeCompare(b[1], 'en'));
  if (name === 'wikipedia_language') choices.unshift(['', 'Server default · ' + display(wikiDefault || 'en')]);
  if (tmdb) choices.unshift(['', 'Default · English (US)']);
  return choices;
}

// The visible field searches labels and codes. Submit only the provider code,
// including codes entered by hand for languages outside the suggested list.
function bindSettingsPicker(root, wikiDefault) {
  const field = $('input[type=hidden]', root);
  const input = $('[role=combobox]', root);
  const menu = $('[role=listbox]', root);
  const choices = pickerChoices(field.name, field.value, wikiDefault);
  const labels = new Map(choices);
  const norm = s => s.trim().toLowerCase().replaceAll('_', ' ');
  let matches, active, original = field.value;
  const showValue = () => { input.value = labels.get(field.value) ?? field.value; };
  showValue();

  function highlight(index) {
    menu.children[active]?.classList.remove('active');
    active = index;
    const option = menu.children[active];
    if (!option) { input.removeAttribute('aria-activedescendant'); return; }
    option.classList.add('active');
    input.setAttribute('aria-activedescendant', option.id);
    if (option.offsetTop < menu.scrollTop) menu.scrollTop = option.offsetTop - 4;
    if (option.offsetTop + option.offsetHeight > menu.scrollTop + menu.clientHeight)
      menu.scrollTop = option.offsetTop + option.offsetHeight - menu.clientHeight + 4;
  }
  function open(filter = '') {
    matches = choices.filter(([code, label]) => norm(label).includes(filter) || norm(code).includes(filter));
    const rect = input.getBoundingClientRect();
    const above = rect.top - $('.top').getBoundingClientRect().bottom;
    const below = (window.visualViewport?.height || innerHeight) - rect.bottom;
    const up = below < 225 && above > below;
    menu.classList.toggle('above', up);
    menu.style.maxHeight = Math.min(224, Math.max(90, (up ? above : below) - 12)) + 'px';
    menu.innerHTML = matches.length ? val(matches.map(([code, label], i) => html`<div role="option" id="${menu.id}-${i}" data-code="${code}"
      aria-selected="${String(code === field.value)}"><span>${label}</span>${code && code !== label ? html`<small>${code}</small>` : ''}</div>`)) :
      html`<div class="picker-note">${field.name === 'timezone' ? 'Use the entered time zone' : 'Use the entered language code'} · ${input.value}</div>`.s;
    menu.hidden = false;
    input.setAttribute('aria-expanded', 'true');
    menu.scrollTop = 0;
    highlight(matches.findIndex(([code]) => code === field.value));
  }
  function close(code = field.value) {
    field.value = original = code;
    showValue();
    menu.hidden = true;
    input.setAttribute('aria-expanded', 'false');
    input.removeAttribute('aria-activedescendant');
  }
  input.onfocus = () => input.select();
  input.onclick = () => {
    if (menu.hidden) {
      input.placeholder = field.name === 'timezone' ? 'Find a time zone…' : 'Language or code…';
      input.value = '';
      open();
    } else close();
  };
  input.oninput = () => {
    const term = norm(input.value);
    const exact = choices.find(([code, label]) => norm(code) === term || norm(label) === term);
    field.value = exact ? exact[0] : input.value.trim();
    open(term);
  };
  input.onblur = () => close();
  input.onkeydown = e => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (menu.hidden) open();
      else if (matches.length) {
        const next = e.key === 'ArrowDown' ? active + 1 : active - 1;
        highlight(Math.max(0, Math.min(next, matches.length - 1)));
      }
    } else if (!menu.hidden && ['Enter', 'Escape'].includes(e.key)) {
      e.preventDefault();
      close(e.key === 'Escape' ? original : matches[active]?.[0] ?? field.value);
      input.select();
    }
  };
  menu.onmousedown = e => e.preventDefault();
  menu.onclick = e => {
    const option = e.target.closest('[role=option]');
    if (option) {
      close(option.dataset.code);
      input.select();
    }
  };
}

async function pageSettings(view) {
  const music = hasModule('music');
  const reqs = [api('/api/settings'), hasModule('video') && api('/api/video/preferences'), music && api('/api/relay')];
  if (ME?.is_admin) reqs.push(music && api('/api/enrich'), api('/api/users'), api('/api/backups'));
  const [s, videoPrefs, rel, enr, usersRes, bak] = await Promise.all(reqs);
  const origin = location.origin;
  const c = enr?.counts;
  const pubURL = `${origin}/u/${encodeURIComponent(s.username || ME.username)}`;
  const videoURL = pubURL + '/video';
  const usersList = usersRes?.users || [];
  const shareLink = (url, title) => html`<div class="row wrap profile-link">
    <a class="small" href="${url}" target="_blank" rel="noopener">${url}</a>
    <button type="button" class="icon-btn" data-copy="${url}" title="Copy ${title} link" aria-label="Copy ${title} link">${raw(icons.copy)}</button>
    <a class="btn small" href="${url === pubURL ? '/badges' : '/video/badges'}">Badges &amp; signatures</a>
  </div>`;

  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">Settings</h1></div></div>
    <div class="grid-2">
      <form class="card" id="f-general" style="display:flex;flex-direction:column;gap:14px">
        <h3>General</h3>
        ${availableModules().length > 1 ? html`<label class="field">Default diary <span class="hint">opens when you sign in</span>
          <select name="home_module">${availableModules().map(m => html`<option value="${m.id}" ${m.id === s.home_module ? raw('selected') : ''}>${m.label}</option>`)}</select>
        </label>` : ''}
        <label class="field">Username<input type="text" name="username" value="${s.username || ME.username}"></label>
        ${settingsPicker('timezone', 'Time zone', s.timezone || ME.timezone, 'Used for diary dates and reports')}
        <div class="form-grid language-fields">
          ${music ? settingsPicker('wikipedia_language', 'Wikipedia language', s.wikipedia_language, 'Artist biographies') : ''}
          ${hasModule('video') ? settingsPicker('tmdb_language', 'TMDB language', s.tmdb_language, 'Titles, descriptions and artwork') : ''}
        </div>
        <h3 class="sharing-heading">Public profiles</h3>
        ${music ? html`<div>
          <label class="check"><input type="checkbox" name="public" ${s.public === '1' ? raw('checked') : ''}> Share my music history</label>
          ${s.public === '1' ? shareLink(pubURL, 'music') : ''}
        </div>` : ''}
        ${hasModule('video') ? html`<div>
          <label class="check"><input type="checkbox" name="video_public" ${s.video_public === '1' ? raw('checked') : ''}> Share my Movies &amp; TV history</label>
          <div class="hint sharing-hint">Anyone can see watched titles, dates and totals. Lists, ratings and resume points stay private.</div>
          <label class="check share-live" ${s.video_public === '1' ? '' : raw('hidden')}><input name="video_public_live" type="checkbox" ${s.video_public_live === '1' ? raw('checked') : ''}> Also show what I’m watching now</label>
          ${s.video_public === '1' ? shareLink(videoURL, 'Movies & TV') : ''}
        </div>` : ''}
        ${!s.password_set && !s.multi_user ? html`<strong class="small">Set a password before sharing. Anyone who can reach this server currently has full account access.</strong>` : ''}
        <div><button class="primary">Save</button></div>
      </form>
      <form class="card" id="f-pw" style="display:flex;flex-direction:column;gap:14px">
        <h3>Password</h3>
        <div class="muted small">${s.password_set ? 'A password protects your account on the web interface and native API.' : 'No password set. The web interface is open to anyone who can reach it.'}</div>
        ${s.password_set ? html`<label class="field">Current password<input type="password" name="current_password" autocomplete="current-password" required></label>` : ''}
        <label class="field">New password<input type="password" name="password" autocomplete="new-password" minlength="6"></label>
        <div class="row"><button class="primary">${s.password_set ? 'Change password' : 'Set password'}</button>${s.password_set && !s.multi_user ? html`<button type="button" class="danger" id="pw-remove">Remove password</button>` : ''}</div>
      </form>
    </div>
    ${s.is_admin ? html`
    <section class="section card" id="users">
      <div class="row"><h3>Users</h3><span class="spacer"></span><span class="faint small">${plural(usersList.length, 'account')}</span></div>
      <div style="overflow-x:auto;margin-top:12px">
        <table class="jobs">
          <thead><tr><th>User</th><th>Role</th>${music ? html`<th>Scrobbles</th>` : ''}<th>Created</th><th></th></tr></thead>
          <tbody>
            ${usersList.map((u) => {
              const isSelf = u.username.toLowerCase() === (s.username || ME.username).toLowerCase();
              return html`<tr>
                <td>
                  <b>${u.username}</b>${isSelf ? html`<span class="badge">you</span>` : ''}${[music && u.public && ['Music', ''], u.video_public && ['Movies & TV', '/video']].filter(Boolean).map(([label, path]) => html`
                    <div class="faint small"><span class="badge pub" style="margin-left:0">public</span> <a href="/u/${encodeURIComponent(u.username)}${path}">${label}</a></div>`)}
                </td>
                <td>${u.is_admin ? html`<span class="badge admin" style="margin-left:0">admin</span>` : html`<span class="faint">user</span>`}</td>
                ${music ? html`<td>${fmt(u.listens)}</td>` : ''}
                <td class="faint">${fmtDate(u.created_at)}</td>
                <td>
                  <div class="row" style="justify-content:flex-end;gap:6px">
                    <button type="button" class="ghost small" data-user-pw="${u.id}" data-user-name="${u.username}">Reset password</button>
                    ${!isSelf ? html`<button type="button" class="ghost small" data-user-admin="${u.id}" data-is-admin="${u.is_admin ? '1' : '0'}">${u.is_admin ? 'Remove admin' : 'Make admin'}</button>` : ''}
                    ${!isSelf ? html`<button type="button" class="danger small" data-user-del="${u.id}" data-user-name="${u.username}">Delete</button>` : ''}
                  </div>
                </td>
              </tr>`;
            })}
          </tbody>
        </table>
      </div>
      ${!s.password_set ? html`<div class="notice" style="margin:14px 0 0">Set a password on your admin account above before adding more users.</div>` : ''}
      <form class="user-add" id="f-add-user">
        <label class="field">New username<input type="text" name="username" required placeholder="alice" autocomplete="off" ${!s.password_set ? raw('disabled') : ''}></label>
        <label class="field">Password<input type="password" name="password" required minlength="6" autocomplete="new-password" ${!s.password_set ? raw('disabled') : ''}></label>
        <label class="check" style="margin-bottom:8px"><input type="checkbox" name="is_admin" ${!s.password_set ? raw('disabled') : ''}> Admin</label>
        <button class="primary" ${!s.password_set ? raw('disabled') : ''}>Add user</button>
      </form>
    </section>
    <section class="section card" id="backups">
      <div class="row wrap"><h3>Backups <span class="badge admin">server</span></h3><span class="spacer"></span><button type="button" class="btn" id="backup-now">Back up now</button></div>
      <p class="muted small">Complete copies of the database with every account, history and setting. They contain access tokens, so keep them private. Artwork is not included and is fetched again after a restore.</p>
      <form id="f-backup">
        <div class="form-grid">
          <label class="field">Automatic backup<select name="days">${[['0', 'Off'], ['1', 'Every day'], ['7', 'Every week'], ['30', 'Every 30 days'], ...([0, 1, 7, 30].includes(bak.days) ? [] : [[String(bak.days), `Every ${bak.days} days`]])].map(([v, label]) => html`<option value="${v}" ${v === String(bak.days) ? raw('selected') : ''}>${label}</option>`)}</select></label>
          <label class="field">Backups to keep<input type="number" name="keep" min="1" max="1000" required value="${bak.keep}"></label>
        </div>
        <div class="faint small">Saved in ${bak.dir}. When there are more, the oldest are deleted.${bak.error ? html`<br><span class="error">Last backup failed: ${bak.error}</span>` : ''}</div>
        <div><button class="primary">Save</button></div>
      </form>
      ${bak.backups.length ? html`<table class="jobs"><thead><tr><th>Date</th><th>Size</th><th></th></tr></thead><tbody>
        ${bak.backups.slice(0, 10).map(f => html`<tr><td>${fmtStamp(f.created_at)}</td><td class="faint">${fmt(Math.max(1, Math.round(f.size / 1024)))} kB</td><td style="text-align:right"><a class="ghost btn small" download href="/api/backups/${f.name}">Download</a></td></tr>`)}</tbody></table>
        ${bak.backups.length > 10 ? html`<div class="faint small">${fmt(bak.backups.length - 10)} older ones are in the folder.</div>` : ''}` : ''}
    </section>
    ` : ''}
    ${hasModule('video') ? html`<section class="section card"><div class="row wrap"><h3>Movies &amp; TV</h3><span class="spacer"></span><a class="btn" href="/video/import">Import &amp; export</a><a class="btn" href="/video/devices">Manage devices</a></div>
      <p class="muted">Your watch history is excluded from public music profiles.</p>
      <form id="f-video-prefs">
        <label class="check"><input type="checkbox" name="calendar" ${videoPrefs.auto_calendar ? raw('checked') : ''}> Refresh my release calendar automatically</label>
        <div class="muted small">When TMDB is connected, the server sends titles or IDs for active shows and watchlisted movies to TMDB in the background. Guides refresh daily.</div>
        <label class="check"><input type="checkbox" name="watchlist" ${videoPrefs.auto_watchlist ? raw('checked') : ''}> Remove movies from my watchlist when watched</label>
        <div class="muted small">Applies to new watches logged here or by paired devices. Imports and watches dated before the watchlist entry leave it in place.</div>
        <div><button class="primary">Save viewing preferences</button></div>
      </form>
      ${s.is_admin ? html`<form id="f-tmdb">
        <h3>TMDB metadata &amp; artwork <span class="badge admin">server</span></h3>
        <p class="muted small">When enabled, the server sends title searches and IDs to TMDB as you browse. Posters and details are cached locally.</p>
        <label class="field">API read access token or API key
          <input type="password" name="tmdb_token" autocomplete="off" maxlength="4096" required placeholder="${s.tmdb_configured ? 'Configured · enter to replace' : 'Not configured'}">
        </label>
        <div class="row wrap"><button class="primary">Save TMDB credential</button>
        ${s.tmdb_configured ? html`<button type="button" class="danger" id="tmdb-clear">Disable TMDB</button>` : ''}
        <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener">Get a credential</a></div>
      </form>` : ''}
      ${videoCredits()}</section>` : ''}
    ${music && s.is_admin ? html`<div class="grid-2 section">
      <form class="card" id="f-meta" style="display:flex;flex-direction:column;gap:14px">
        <h3>Metadata &amp; artwork <span class="badge admin">server</span></h3>
        <div class="muted small">Artist and album data comes from MusicBrainz, artwork from the Cover Art Archive, fanart.tv and Deezer, biographies from Wikipedia. Shared across all users.</div>
        ${settingsPicker('wiki_lang', 'Default Wikipedia language', s.wiki_lang || 'en', 'For public profiles and users without a preference')}
        <label class="field">fanart.tv API key <span class="hint">optional, for artist photos and backgrounds (<a href="https://fanart.tv/get-an-api-key/" target="_blank" rel="noopener">get one</a>)</span><input type="text" name="fanart_key" value="${s.fanart_key || ''}" autocomplete="off"></label>
        <label class="field">Last.fm API key <span class="hint">needed for Last.fm imports (<a href="https://www.last.fm/api/account/create" target="_blank" rel="noopener">create one</a>)</span><input type="text" name="lastfm_key" value="${s.lastfm_key || ''}" autocomplete="off"></label>
        <label class="check"><input type="checkbox" name="enrich" ${s.enrich_disabled === '1' ? '' : raw('checked')}> Fetch metadata in the background</label>
        <div class="row"><button class="primary">Save</button></div>
      </form>
      <div class="card">
        <div class="row"><h3>Enrichment status</h3><span class="spacer"></span><button class="ghost small" id="retry">Retry missing artwork</button></div>
        <div class="kv" style="margin-top:14px">
          <div><div class="k">Artists</div><div class="v">${fmt(c.artists_enriched)} <span class="faint small">/ ${fmt(c.artists_total)}</span></div><div class="progress"><i style="width:${c.artists_total ? 100 * c.artists_enriched / c.artists_total : 0}%"></i></div><div class="faint small" style="margin-top:4px">${fmt(c.artists_with_image)} with image</div></div>
          <div><div class="k">Albums</div><div class="v">${fmt(c.albums_enriched)} <span class="faint small">/ ${fmt(c.albums_total)}</span></div><div class="progress"><i style="width:${c.albums_total ? 100 * c.albums_enriched / c.albums_total : 0}%"></i></div><div class="faint small" style="margin-top:4px">${fmt(c.albums_with_image)} with cover</div></div>
        </div>
        <div class="faint small" style="margin-top:14px">${enr.worker.current ? html`Working on <b>${enr.worker.current}</b>` : (enr.worker.enabled ? 'Idle' : 'Disabled')}${enr.worker.error ? html`<br>Last error: ${enr.worker.error}` : ''}</div>
      </div>
    </div>` : ''}
    ${music ? html`<section class="section card"><div class="row wrap"><h3>Music</h3><span class="spacer"></span><a class="btn" href="/import">Import &amp; export</a><a class="btn" href="/devices">Manage devices</a></div>
    <form id="f-relay">
      <h3>Relay to ListenBrainz</h3>
      <div class="muted small">Forwards every scrobble and now-playing update your account receives to ListenBrainz (or another ListenBrainz compatible server). Imports are not relayed. Listens that cannot be delivered are kept and retried.</div>
      <label class="check"><input type="checkbox" name="relay_enabled" ${s.relay_enabled === '1' ? raw('checked') : ''}> Relay scrobbles</label>
      <label class="check"><input type="checkbox" name="relay_edits" ${s.relay_edits === '1' ? raw('checked') : ''}> Also change and delete listens there</label>
      <div class="muted small">When you edit or delete a listen here, its copy on the other server changes too. ListenBrainz applies deletions once an hour. Listens that have no copy there are not added.</div>
      <label class="field">User token <span class="hint">from <a href="https://listenbrainz.org/settings/" target="_blank" rel="noopener">your ListenBrainz settings</a></span><input type="password" name="relay_token" value="${s.relay_token}" autocomplete="off"></label>
      <label class="field">Server <span class="hint">leave empty for listenbrainz.org</span><input type="text" name="relay_url" value="${s.relay_url}" placeholder="https://api.listenbrainz.org" autocomplete="off"></label>
      <div class="faint small">${rel.enabled ? html`${fmt(rel.pending)} waiting${rel.last_sent ? html` · last delivery ${ago(rel.last_sent)}` : ''}${rel.error ? html`<br>Last error: ${rel.error}` : ''}` : (rel.pending ? html`Disabled, ${fmt(rel.pending)} listens waiting` : 'Disabled')}</div>
      <div class="row wrap"><button class="primary">Save</button><button type="button" class="btn" id="relay-test">Test token</button>${rel.pending ? html`<button type="button" class="ghost" id="relay-retry">Retry now</button><button type="button" class="danger" id="relay-clear">Discard queue</button>` : ''}</div>
    </form></section>` : ''}`.s;
  for (const root of $$('.settings-picker', view)) bindSettingsPicker(root, s.wikipedia_default);
  const save = async (body) => {
    try { await api('/api/settings', { method: 'PUT', body }); toast('Saved'); await refreshMe(); return true; }
    catch (err) { toast(err.message, true); return false; }
  };
  const videoPublic = $('[name=video_public]', view);
  if (videoPublic) videoPublic.onchange = () => {
    $('.share-live', view).hidden = !videoPublic.checked;
    if (!videoPublic.checked) $('[name=video_public_live]', view).checked = false;
  };
  $('#f-general', view).addEventListener('submit', async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    const values = { username: f.get('username'), timezone: f.get('timezone') };
    if (videoPublic) {
      values.video_public = f.has('video_public') ? '1' : '0';
      values.video_public_live = f.has('video_public_live') ? '1' : '0';
    }
    if (music) values.public = f.has('public') ? '1' : '0';
    for (const field of ['wikipedia_language', 'tmdb_language']) {
      if (f.has(field)) values[field] = f.get(field).trim();
    }
    if (f.has('home_module')) values.home_module = f.get('home_module');
    if (await save(values)) render();
  });
  $('#f-video-prefs', view)?.addEventListener('submit', async e => {
    e.preventDefault();
    const fields = e.target.elements;
    try {
      await api('/api/video/preferences', {method: 'PUT', body: {
        auto_calendar: fields.calendar.checked, auto_watchlist: fields.watchlist.checked
      }});
      toast('Viewing preferences saved');
    } catch (err) { toast(err.message, true); }
  });
  $('#f-tmdb', view)?.addEventListener('submit', async e => {
    e.preventDefault();
    if (await save({ tmdb_token: e.target.elements.tmdb_token.value.trim() })) render();
  });
  $('#tmdb-clear', view)?.addEventListener('click', async () => {
    if (await save({ tmdb_token: '' })) render();
  });
  const fMeta = $('#f-meta', view);
  fMeta && fMeta.addEventListener('submit', (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    save({ wiki_lang: f.get('wiki_lang'), fanart_key: f.get('fanart_key'), lastfm_key: f.get('lastfm_key'), enrich_disabled: f.get('enrich') ? '0' : '1' });
  });
  $('#f-backup', view)?.addEventListener('submit', async e => {
    e.preventDefault(); const f = new FormData(e.target);
    if (await save({ backup_days: f.get('days'), backup_keep: f.get('keep') })) refresh();
  });
  $('#backup-now', view)?.addEventListener('click', async e => {
    e.target.disabled = true;
    toast('Writing backup…');
    try { await api('/api/backups', { method: 'POST' }); toast('Backup written'); }
    catch (err) { toast(err.message, true); }
    if (view.isConnected) refresh();
  });
  const fAddUser = $('#f-add-user', view);
  fAddUser && fAddUser.addEventListener('submit', async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    try {
      await api('/api/users', { method: 'POST', body: { username: f.get('username'), password: f.get('password'), is_admin: !!f.get('is_admin') } });
      toast('User created');
      await refreshMe();
      render();
    } catch (err) { toast(err.message, true); }
  });
  $$('[data-user-pw]', view).forEach((b) => b.addEventListener('click', async () => {
    const pw = prompt(`New password for ${b.dataset.userName} (at least 6 characters):`);
    if (!pw) return;
    try {
      await api(`/api/users/${b.dataset.userPw}`, { method: 'PUT', body: { password: pw } });
      toast(`Password updated for ${b.dataset.userName}`);
    } catch (err) { toast(err.message, true); }
  }));
  $$('[data-user-admin]', view).forEach((b) => b.addEventListener('click', async () => {
    const next = b.dataset.isAdmin !== '1';
    try {
      await api(`/api/users/${b.dataset.userAdmin}`, { method: 'PUT', body: { is_admin: next } });
      toast('Role updated');
      render();
    } catch (err) { toast(err.message, true); }
  }));
  $$('[data-user-del]', view).forEach((b) => b.addEventListener('click', async () => {
    if (!confirm(`Delete user "${b.dataset.userName}" and all of their diary entries? This cannot be undone.`)) return;
    try {
      await api(`/api/users/${b.dataset.userDel}`, { method: 'DELETE' });
      toast(`Deleted ${b.dataset.userName}`);
      await refreshMe();
      render();
    } catch (err) { toast(err.message, true); }
  }));
  $('#f-relay', view)?.addEventListener('submit', async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    await save({ relay_enabled: f.get('relay_enabled') ? '1' : '0', relay_edits: f.get('relay_edits') ? '1' : '0', relay_token: f.get('relay_token'), relay_url: f.get('relay_url') }); render();
  });
  $('#relay-test', view)?.addEventListener('click', async () => {
    const f = new FormData($('#f-relay', view));
    try { const r = await api('/api/relay/test', { method: 'POST', body: { token: f.get('relay_token'), url: f.get('relay_url') } }); toast(`Token valid for ${r.user_name}`); }
    catch (err) { toast(err.message, true); }
  });
  const rr = $('#relay-retry', view);
  rr && rr.addEventListener('click', async () => { await api('/api/relay/retry', { method: 'POST' }); toast('Retrying'); setTimeout(render, 2000); });
  const rc = $('#relay-clear', view);
  rc && rc.addEventListener('click', async () => { if (confirm('Discard all listens and changes waiting to be relayed?')) { await api('/api/relay/queue', { method: 'DELETE' }); render(); } });
  $('#f-pw', view).addEventListener('submit', async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    const body = { password: f.get('password') };
    if (s.password_set) body.current_password = f.get('current_password') || '';
    if (await save(body)) render();
  });
  const rm = $('#pw-remove', view);
  rm && rm.addEventListener('click', async () => {
    const cur = new FormData($('#f-pw', view)).get('current_password') || '';
    if (!cur) { toast('Enter your current password first', true); return; }
    if (confirm('Remove the password? The interface will be open to everyone.')) { if (await save({ current_password: cur, password: '' })) render(); }
  });
  const retryBtn = $('#retry', view);
  retryBtn && retryBtn.addEventListener('click', async () => { await api('/api/enrich/retry', { method: 'POST' }); toast('Queued'); });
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
  [/^\/diary$/, 'diary', (v, q) => pageDiary(v, q, false), true],
  [/^\/settings$/, 'settings', (v) => pageSettings(v), true],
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
  $('[data-nav="diary"]').hidden = !multiple;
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
