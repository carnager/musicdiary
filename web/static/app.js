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
const fmtDate = (ts) => ts ? dateFmt.format(new Date(ts * 1000)) : '—';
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
let LAST_ME_USER = undefined;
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
  if (o.body && !(o.body instanceof FormData) && typeof o.body !== 'string') {
    o.body = JSON.stringify(o.body);
    o.headers['Content-Type'] = 'application/json';
  }
  const r = await fetch(path, o);
  let data = null;
  try { data = await r.json(); } catch { }
  if (!r.ok) {
    if (r.status === 401 && !path.startsWith('/api/login')) {
      LAST_ME_USER = undefined;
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
    p.set('period', 'custom'); p.set('from', $('.cf', root).value); p.set('to', $('.ct', root).value);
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
// "Janelle Monáe feat. Big Boi" with each credited artist linked
function artistLinks(it, idKey = 'artist_id', nameKey = 'artist') {
  if (it.artists && it.artists.length > 1) {
    return html`${it.artists.map((a) => html`<a href="${uHref(`/artist/${a.id}`)}">${a.name}</a>${a.join || ''}`)}`;
  }
  return html`<a href="${uHref(`/artist/${it[idKey]}`)}">${it[nameKey]}</a>`;
}
function movement(it) {
  if (it.prev_rank === undefined || it.prev_rank === null) {
    return it.is_new
      ? html`<span class="mv new" title="First time in this diary">new</span>`
      : html`<span class="mv same" title="Not played in previous period">—</span>`;
  }
  const d = it.prev_rank - it.rank;
  if (d > 0) return html`<span class="mv up" title="Up from #${it.prev_rank}">▲${d}</span>`;
  if (d < 0) return html`<span class="mv down" title="Down from #${it.prev_rank}">▼${-d}</span>`;
  return html`<span class="mv same" title="Same position">=</span>`;
}
function loveBtn(trackId, loved) {
  return html`<button class="icon-btn love ${loved ? 'on' : ''}" data-love="${trackId}" title="${loved ? 'Unlove' : 'Love'}">${raw(icons.heart)}</button>`;
}
function topRow(kind, it, max, { showMove = true, compact = false } = {}) {
  const href = uHref(kind === 'artists' ? `/artist/${it.id}` : kind === 'albums' ? `/album/${it.id}` : `/track/${it.id}`);
  const src = kind === 'artists' ? img.artist(it.id) : kind === 'albums' ? img.album(it.id) : (it.album_id ? img.album(it.album_id) : img.artist(it.artist_id));
  const sub = kind === 'artists' ? '' : artistLinks(it);
  return html`<div class="ritem ${kind === 'artists' ? 'artist' : ''}">
    <div class="rk">${it.rank}</div>
    <a href="${href}"><img src="${src}" loading="lazy" alt=""></a>
    <div class="info"><div class="t"><a href="${href}">${it.name}</a></div>${sub ? html`<div class="a">${sub}</div>` : ''}
      ${compact ? '' : html`<div class="bar"><i style="width:${(100 * it.plays / max).toFixed(1)}%"></i></div>`}</div>
    <div class="plays">${kind === 'tracks' && canEdit() ? loveBtn(it.id, it.loved) : ''}${fmt(it.plays)}<small>${showMove ? movement(it) : 'plays'}</small></div>
  </div>`;
}
function tile(kind, it, { rank, sub } = {}) {
  const isArtist = kind === 'artist';
  const href = uHref(isArtist ? `/artist/${it.id}` : `/album/${it.id}`);
  return html`<a class="tile ${kind}" href="${href}">
    <div class="art"><img src="${isArtist ? img.artist(it.id) : img.album(it.id)}" loading="lazy" alt="">${rank ? html`<span class="rank-badge">#${rank}</span>` : ''}</div>
    <div class="name">${it.name || it.title}</div>
    <div class="sub">${sub !== undefined ? sub : (isArtist ? plural(it.plays, 'play') : it.artist)}</div>
  </a>`;
}
function listenRow(l) {
  return html`<div class="lrow" data-row="${l.id}">
    <a href="${uHref(l.album_id ? `/album/${l.album_id}` : `/track/${l.track_id}`)}"><img src="${img.listen(l)}" loading="lazy" alt=""></a>
    <div style="min-width:0"><div class="t"><a href="${uHref(`/track/${l.track_id}`)}">${l.track}</a></div><div class="a">${artistLinks(l)}</div></div>
    <div class="al">${l.album ? html`<a href="${uHref(`/album/${l.album_id}`)}">${l.album}</a>` : ''}</div>
    <div class="time" title="${new Date(l.listened_at * 1000).toLocaleString()}">${(Date.now() / 1000 - l.listened_at) < 86400 ? ago(l.listened_at) : timeFmt.format(new Date(l.listened_at * 1000))}</div>
    <div class="acts">${canEdit() ? html`${loveBtn(l.track_id, l.loved)}<button class="icon-btn del" data-del="${l.id}" title="Delete listen">${raw(icons.trash)}</button>` : ''}</div>
  </div>`;
}
function groupByDay(listens, prevDay) {
  let out = '', day = prevDay;
  for (const l of listens) {
    const d = new Date(l.listened_at * 1000);
    const key = isoDate(d);
    if (key !== day) {
      if (day !== prevDay || out) out += '</div>';
      out += `<div class="day-group" data-day="${key}"><div class="day-head">${esc(dayFmt.format(d))}</div>`;
      day = key;
    }
    out += listenRow(l).s;
  }
  if (out) out += '</div>';
  return { html: out, day };
}
function appendListens(box, listens) {
  if (!listens.length) return;
  let start = 0;
  const lastGroup = box.lastElementChild;
  const lastDay = lastGroup?.dataset?.day || null;
  if (lastGroup && lastDay) {
    while (start < listens.length && isoDate(new Date(listens[start].listened_at * 1000)) === lastDay) {
      lastGroup.insertAdjacentHTML('beforeend', listenRow(listens[start]).s);
      start++;
    }
  }
  if (start < listens.length) {
    box.insertAdjacentHTML('beforeend', groupByDay(listens.slice(start), null).html);
  }
}
function listensHref(params) {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') p.set(k, String(v));
  }
  const s = p.toString();
  const base = uHref('/listens');
  return s ? base + '?' + s : base;
}
function monthRange(ym) {
  const [y, m] = ym.split('-').map(Number);
  const lastDay = new Date(y, m, 0).getDate();
  return { from: `${ym}-01`, to: `${ym}-${String(lastDay).padStart(2, '0')}` };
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

function loadImg(src) {
  return new Promise((resolve) => {
    const im = new Image();
    im.onload = () => resolve(im);
    im.onerror = () => resolve(null);
    im.src = src;
  });
}

async function openCollageModal(rp, label) {
  const { el, close } = openModal(`Album collage · ${label}`, html`
    <div class="row wrap" style="gap:14px">
      <div class="seg" id="col-size">
        <button data-sz="3" class="on">3×3</button>
        <button data-sz="4">4×4</button>
        <button data-sz="5">5×5</button>
      </div>
      <label class="check"><input type="checkbox" id="col-titles" checked> Titles</label>
      <label class="check"><input type="checkbox" id="col-plays"> Plays</label>
      <span class="spacer"></span>
      <button class="primary small" id="col-dl" disabled>Download PNG</button>
    </div>
    <div class="collage-wrap"><canvas id="col-canvas" width="900" height="900"></canvas><div class="faint small" id="col-status" style="margin-top:8px">Loading album artwork…</div></div>`, { wide: true });

  let albums = [];
  try {
    const res = await dapi('/api/stats/top/albums?limit=25&' + rp);
    albums = res.items || [];
  } catch (err) {
    toast(err.message, true);
    close();
    return;
  }
  if (!albums.length) {
    $('#col-status', el).textContent = 'No albums in this period.';
    return;
  }

  let size = 3;
  const imgs = new Map();
  const canvas = $('#col-canvas', el);
  const ctx = canvas.getContext('2d');
  const status = $('#col-status', el);
  const dlBtn = $('#col-dl', el);

  const trunc = (text, maxW) => {
    if (ctx.measureText(text).width <= maxW) return text;
    let s = text;
    while (s.length > 1 && ctx.measureText(s + '…').width > maxW) s = s.slice(0, -1);
    return s + '…';
  };

  let drawSeq = 0;
  const draw = async () => {
    const seq = ++drawSeq;
    const count = size * size;
    const list = albums.slice(0, count);
    const cell = size === 3 ? 300 : size === 4 ? 250 : 200;
    const W = cell * size;
    canvas.width = W;
    canvas.height = W;
    dlBtn.disabled = true;
    status.textContent = 'Rendering…';

    await Promise.all(list.map(async (al) => {
      if (!imgs.has(al.id)) imgs.set(al.id, await loadImg(img.album(al.id)));
    }));
    if (seq !== drawSeq) return;

    ctx.fillStyle = '#0f1014';
    ctx.fillRect(0, 0, W, W);

    const showTitles = $('#col-titles', el).checked;
    const showPlays = $('#col-plays', el).checked;
    const fontSz = size === 3 ? 14 : size === 4 ? 12 : 10.5;
    const subSz = size === 3 ? 12 : size === 4 ? 10.5 : 9.5;
    const pad = Math.round(cell * 0.045);

    list.forEach((al, idx) => {
      const col = idx % size, row = Math.floor(idx / size);
      const x = col * cell, y = row * cell;
      const im = imgs.get(al.id);
      if (im && im.naturalWidth > 0) {
        const s = Math.min(im.naturalWidth, im.naturalHeight);
        const sx = (im.naturalWidth - s) / 2, sy = (im.naturalHeight - s) / 2;
        ctx.drawImage(im, sx, sy, s, s, x, y, cell, cell);
      } else {
        ctx.fillStyle = '#20232a';
        ctx.fillRect(x, y, cell, cell);
      }
      if (showTitles || showPlays) {
        const gh = Math.round(cell * 0.42);
        const grad = ctx.createLinearGradient(0, y + cell - gh, 0, y + cell);
        grad.addColorStop(0, 'rgba(0,0,0,0)');
        grad.addColorStop(1, 'rgba(0,0,0,0.84)');
        ctx.fillStyle = grad;
        ctx.fillRect(x, y + cell - gh, cell, gh);

        ctx.textBaseline = 'bottom';
        ctx.shadowColor = 'rgba(0,0,0,0.75)';
        ctx.shadowBlur = 4;
        let cy = y + cell - pad;
        const maxW = cell - pad * 2;
        if (showPlays) {
          ctx.fillStyle = 'rgba(255,255,255,0.78)';
          ctx.font = `500 ${subSz}px Inter, system-ui, sans-serif`;
          ctx.fillText(plural(al.plays, 'play'), x + pad, cy);
          cy -= subSz + 3;
        }
        if (showTitles) {
          ctx.fillStyle = 'rgba(255,255,255,0.85)';
          ctx.font = `500 ${subSz}px Inter, system-ui, sans-serif`;
          ctx.fillText(trunc(al.artist, maxW), x + pad, cy);
          cy -= subSz + 3;
          ctx.fillStyle = '#ffffff';
          ctx.font = `600 ${fontSz}px Inter, system-ui, sans-serif`;
          ctx.fillText(trunc(al.name, maxW), x + pad, cy);
        }
        ctx.shadowBlur = 0;
      }
    });

    status.textContent = `${W}×${W} PNG · ${Math.min(count, albums.length)} albums`;
    dlBtn.disabled = false;
  };

  $$('#col-size button', el).forEach((b) => b.addEventListener('click', () => {
    size = Number(b.dataset.sz);
    $$('#col-size button', el).forEach((x) => x.classList.toggle('on', x === b));
    draw();
  }));
  $('#col-titles', el).addEventListener('change', draw);
  $('#col-plays', el).addEventListener('change', draw);
  dlBtn.addEventListener('click', () => {
    const a = document.createElement('a');
    a.download = `musicdiary-collage-${size}x${size}.png`;
    a.href = canvas.toDataURL('image/png');
    a.click();
  });
  draw();
}

async function openReportCardModal(rep) {
  const r = rep.range;
  const ov = rep.overview;
  const c = ov.current;
  const hl = rep.highlights || {};
  const ins = rep.insights || {};
  const disc = rep.discoveries || {};
  const user = VIEW_USER || ME?.username || 'musicdiary';
  const kindLabel = r.period === 'year' ? 'YEARLY REPORT' : r.period === 'month' ? 'MONTHLY REPORT' : 'WEEKLY REPORT';

  const { el } = openModal(`Summary card · ${r.label}`, html`
    <div class="row wrap" style="gap:12px">
      <div class="seg" id="rc-theme">
        <button data-th="dark" class="on">Dark</button>
        <button data-th="light">Light</button>
      </div>
      <span class="spacer"></span>
      <button class="primary small" id="rc-dl" disabled>Download PNG</button>
    </div>
    <div class="rep-card-wrap"><canvas id="rc-canvas" width="1200" height="675"></canvas><div class="faint small" id="rc-status" style="margin-top:8px">Rendering…</div></div>`, { wide: true });

  const canvas = $('#rc-canvas', el);
  const ctx = canvas.getContext('2d');
  const dlBtn = $('#rc-dl', el);
  const status = $('#rc-status', el);
  let theme = document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
  $$('#rc-theme button', el).forEach((b) => b.classList.toggle('on', b.dataset.th === theme));

  const topAlbums = (rep.albums || []).slice(0, 4);
  const albumImgs = await Promise.all(topAlbums.map((a) => loadImg(img.album(a.id))));

  const trunc = (text, maxW) => {
    if (ctx.measureText(text).width <= maxW) return text;
    let s = String(text);
    while (s.length > 1 && ctx.measureText(s + '…').width > maxW) s = s.slice(0, -1);
    return s + '…';
  };
  const roundRect = (x, y, w, h, rad) => {
    ctx.beginPath();
    ctx.roundRect(x, y, w, h, rad);
  };

  const draw = () => {
    const W = 1200, H = 675;
    const isLight = theme === 'light';
    const bg = isLight ? '#f6f3ee' : '#0f1014';
    const surf = isLight ? '#ffffff' : '#191b21';
    const surf2 = isLight ? '#efebe4' : '#20232a';
    const line = isLight ? 'rgba(30,20,10,0.1)' : 'rgba(255,255,255,0.08)';
    const text = isLight ? '#1d1b18' : '#eceae6';
    const text2 = isLight ? '#5f5b55' : '#a9a8a4';
    const text3 = isLight ? '#8f8a82' : '#74746f';
    const accent = isLight ? '#e5532f' : '#ff6f4e';

    ctx.fillStyle = bg;
    ctx.fillRect(0, 0, W, H);

    // Subtle accent glow top-left
    const grad = ctx.createRadialGradient(140, 80, 20, 140, 80, 560);
    grad.addColorStop(0, isLight ? 'rgba(229,83,47,0.12)' : 'rgba(255,111,78,0.16)');
    grad.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, W, H);

    // Header
    ctx.textBaseline = 'alphabetic';
    ctx.fillStyle = accent;
    ctx.font = '700 15px Inter, system-ui, sans-serif';
    ctx.fillText(kindLabel, 54, 68);

    ctx.fillStyle = text3;
    ctx.font = '600 16px Inter, system-ui, sans-serif';
    ctx.textAlign = 'right';
    ctx.fillText(`@${user} · musicdiary`, W - 54, 68);
    ctx.textAlign = 'left';

    ctx.fillStyle = text;
    ctx.font = '700 42px Inter, system-ui, sans-serif';
    ctx.fillText(trunc(r.label, 760), 54, 118);

    // 4 stat tiles
    const stats = [
      { k: 'SCROBBLES', v: fmt(c.listens), acc: true },
      { k: 'LISTENING TIME', v: fmtDurText(c.seconds) },
      { k: 'ARTISTS', v: fmt(c.artists) },
      { k: 'DISCOVERY', v: pct(disc.discovery_rate || 0, 0) },
    ];
    const sw = 152, sg = 14;
    stats.forEach((st, i) => {
      const x = 54 + i * (sw + sg), y = 148;
      roundRect(x, y, sw, 88, 10);
      ctx.fillStyle = surf;
      ctx.fill();
      ctx.strokeStyle = line;
      ctx.lineWidth = 1;
      ctx.stroke();
      ctx.fillStyle = text3;
      ctx.font = '700 11px Inter, system-ui, sans-serif';
      ctx.fillText(st.k, x + 16, y + 30);
      ctx.fillStyle = st.acc ? accent : text;
      ctx.font = '700 28px Inter, system-ui, sans-serif';
      ctx.fillText(trunc(st.v, sw - 32), x + 16, y + 68);
    });

    // Top 5 artists list (left)
    roundRect(54, 258, 650, 326, 12);
    ctx.fillStyle = surf;
    ctx.fill();
    ctx.strokeStyle = line;
    ctx.stroke();

    ctx.fillStyle = text3;
    ctx.font = '700 12px Inter, system-ui, sans-serif';
    ctx.fillText('TOP ARTISTS', 78, 290);

    const topA = (rep.artists || []).slice(0, 5);
    const maxA = topA[0]?.plays || 1;
    topA.forEach((a, i) => {
      const ry = 314 + i * 52;
      ctx.fillStyle = text3;
      ctx.font = '700 15px Inter, system-ui, sans-serif';
      ctx.fillText(`#${i + 1}`, 78, ry + 18);

      ctx.fillStyle = text;
      ctx.font = '600 18px Inter, system-ui, sans-serif';
      ctx.fillText(trunc(a.name, 420), 116, ry + 18);

      ctx.fillStyle = text2;
      ctx.font = '600 15px Inter, system-ui, sans-serif';
      ctx.textAlign = 'right';
      ctx.fillText(plural(a.plays, 'play'), 678, ry + 18);
      ctx.textAlign = 'left';

      roundRect(116, ry + 28, 562, 6, 3);
      ctx.fillStyle = surf2;
      ctx.fill();
      roundRect(116, ry + 28, Math.max(10, Math.round(562 * a.plays / maxA)), 6, 3);
      ctx.fillStyle = accent;
      ctx.fill();
    });

    // 2x2 Album Mosaic (right)
    const mx = 736, my = 148, tileSz = 200, mg = 10;
    for (let i = 0; i < 4; i++) {
      const cx = mx + (i % 2) * (tileSz + mg);
      const cy = my + Math.floor(i / 2) * (tileSz + mg);
      ctx.save();
      roundRect(cx, cy, tileSz, tileSz, 10);
      ctx.clip();
      const im = albumImgs[i];
      if (im && im.naturalWidth > 0) {
        const s = Math.min(im.naturalWidth, im.naturalHeight);
        ctx.drawImage(im, (im.naturalWidth - s) / 2, (im.naturalHeight - s) / 2, s, s, cx, cy, tileSz, tileSz);
      } else {
        ctx.fillStyle = surf2;
        ctx.fillRect(cx, cy, tileSz, tileSz);
      }
      if (topAlbums[i]) {
        const sg2 = ctx.createLinearGradient(0, cy + tileSz - 74, 0, cy + tileSz);
        sg2.addColorStop(0, 'rgba(0,0,0,0)');
        sg2.addColorStop(1, 'rgba(0,0,0,0.82)');
        ctx.fillStyle = sg2;
        ctx.fillRect(cx, cy + tileSz - 74, tileSz, 74);
        ctx.fillStyle = '#ffffff';
        ctx.font = '600 13px Inter, system-ui, sans-serif';
        ctx.fillText(trunc(topAlbums[i].name, tileSz - 20), cx + 10, cy + tileSz - 24);
        ctx.fillStyle = 'rgba(255,255,255,0.78)';
        ctx.font = '500 11.5px Inter, system-ui, sans-serif';
        ctx.fillText(trunc(topAlbums[i].artist, tileSz - 20), cx + 10, cy + tileSz - 9);
      }
      ctx.restore();
    }

    // Footer facts
    const pills = [];
    if (ins.genres?.[0]) pills.push(`Top genre: ${ins.genres[0].name}`);
    if (hl.day_part) pills.push(`${hl.day_part} (${pct(hl.day_part_share || 0)})`);
    if (hl.explorer_style) pills.push(hl.explorer_style);
    if (ov.longest_streak) pills.push(`Longest streak: ${plural(ov.longest_streak, 'day')}`);
    ctx.fillStyle = text2;
    ctx.font = '500 15px Inter, system-ui, sans-serif';
    ctx.fillText(trunc(pills.join('   ·   '), W - 108), 54, 628);

    status.textContent = '1200×675 PNG ready';
    dlBtn.disabled = false;
  };

  $$('#rc-theme button', el).forEach((b) => b.addEventListener('click', () => {
    theme = b.dataset.th;
    $$('#rc-theme button', el).forEach((x) => x.classList.toggle('on', x === b));
    draw();
  }));
  dlBtn.addEventListener('click', () => {
    const a = document.createElement('a');
    a.download = `musicdiary-report-${r.period}-${r.anchor}.png`;
    a.href = canvas.toDataURL('image/png');
    a.click();
  });
  draw();
}

function openLogListenModal() {
  const now = new Date();
  const localISO = `${isoDate(now)}T${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}`;
  const { el, close } = openModal('Log listen', html`
    <form id="f-log" style="display:flex;flex-direction:column;gap:14px">
      <label class="field">Artist<input type="text" name="artist" required autofocus placeholder="e.g. Radiohead"></label>
      <label class="field">Track<input type="text" name="track" required placeholder="e.g. Reckoner"></label>
      <label class="field">Album <span class="hint">optional</span><input type="text" name="album" placeholder="e.g. In Rainbows"></label>
      <label class="field">Listened at<input type="datetime-local" name="at" value="${localISO}"></label>
      <div class="row"><button class="primary">Add scrobble</button><button type="button" class="ghost" data-close>Cancel</button></div>
    </form>`);
  $('#f-log', el).addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    const atVal = f.get('at');
    const ts = atVal ? Math.floor(new Date(atVal).getTime() / 1000) : Math.floor(Date.now() / 1000);
    if (!Number.isFinite(ts) || ts <= 0) { toast('Invalid date/time', true); return; }
    try {
      const r = await api('/api/listens', {
        method: 'POST',
        body: { artist: f.get('artist'), track: f.get('track'), album: f.get('album') || '', listened_at: ts },
      });
      close();
      toast(r.accepted ? 'Scrobble added' : 'Duplicate scrobble skipped');
      await refreshMe();
      render();
    } catch (err) { toast(err.message, true); }
  });
}

// global actions: love & delete
document.addEventListener('click', async (e) => {
  const lb = e.target.closest('[data-love]');
  if (lb) {
    e.preventDefault();
    const id = lb.dataset.love, on = !lb.classList.contains('on');
    try {
      await api(`/api/tracks/${id}/love`, { method: on ? 'PUT' : 'DELETE' });
      $$(`[data-love="${id}"]`).forEach((b) => { b.classList.toggle('on', on); b.title = on ? 'Unlove' : 'Love'; });
      toast(on ? 'Added to loved tracks' : 'Removed from loved tracks');
    } catch (err) { toast(err.message, true); }
    return;
  }
  const db = e.target.closest('[data-del]');
  if (db) {
    e.preventDefault();
    if (!confirm('Delete this listen?')) return;
    try {
      await api(`/api/listens/${db.dataset.del}`, { method: 'DELETE' });
      const row = db.closest('.lrow');
      const group = row && row.closest('.day-group');
      row && row.remove();
      if (group && !group.querySelector('.lrow')) group.remove();
      toast('Listen deleted');
    } catch (err) { toast(err.message, true); }
  }
});

// ---------------------------------------------------------------- pages
async function pageOverview(view, q) {
  const rp = rangeParams(q);
  const [ov, artists, albums, tracks, tl, clock, disc] = await Promise.all([
    dapi('/api/stats/overview?' + rp),
    dapi('/api/stats/top/artists?limit=10&' + rp),
    dapi('/api/stats/top/albums?limit=12&' + rp),
    dapi('/api/stats/top/tracks?limit=10&' + rp),
    dapi('/api/stats/timeline?' + rp),
    dapi('/api/stats/clock?' + rp),
    dapi('/api/stats/discoveries?limit=6&' + rp),
  ]);
  const c = ov.current, p = ov.previous || {};
  const hasPrev = !!ov.previous;
  const r = ov.range;
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const qs = '?' + pq.toString();
  const maxA = artists.items[0]?.plays || 1, maxT = tracks.items[0]?.plays || 1;
  const top1 = artists.items[0];
  const noData = c.listens === 0;
  const notice = !ME.password_set && canEdit() ? html`<div class="notice">No password is set, so anyone who can reach this server can change your data. <a href="/settings">Set a password</a></div>` : '';
  const firstRun = canEdit() && viewingCount() === 0 ? html`<div class="card" style="margin-bottom:24px"><div class="row wrap"><div><h2>No listens yet</h2><div class="muted">Import from Last.fm or ListenBrainz, or point a scrobbler at this server.</div></div><span class="spacer"></span><a class="btn" href="/settings#scrobbling">Connect a scrobbler</a><button class="primary" data-go="/import">Import history</button></div></div>` : '';

  view.innerHTML = html`
  ${notice}${firstRun}
  <div id="np-slot"></div>
  <div class="page-head">
    <div><h1 class="page-title">${r.label}</h1></div>
    ${periodControl(r, pq)}
  </div>
  <div class="stats">
    ${statCard('Scrobbles', fmt(c.listens), c.listens, hasPrev ? p.listens : undefined, '', hasPrev ? fmt(p.listens) : undefined)}
    ${statCard('Listening time', fmtDur(c.seconds), c.seconds, hasPrev ? p.seconds : undefined, '', hasPrev ? fmtDurText(p.seconds) : undefined)}
    ${statCard('Artists', fmt(c.artists), c.artists, hasPrev ? p.artists : undefined, '', hasPrev ? fmt(p.artists) : undefined)}
    ${statCard('Albums', fmt(c.albums), c.albums, hasPrev ? p.albums : undefined, '', hasPrev ? fmt(p.albums) : undefined)}
    ${statCard('Tracks', fmt(c.tracks), c.tracks, hasPrev ? p.tracks : undefined, '', hasPrev ? fmt(p.tracks) : undefined)}
    ${r.period === 'all'
      ? statCard('Active days', fmt(c.active_days), c.active_days, undefined)
      : statCard('New artists', fmt(c.new_artists), c.new_artists, hasPrev ? p.new_artists : undefined, 'new', hasPrev ? fmt(p.new_artists) : undefined)}
  </div>
  ${noData ? html`<div class="card section">${empty('No listens in this period')}</div>` : html`
  <section class="section card">
    <div class="section-head"><h2>Activity</h2><span class="faint small">${ov.per_day.toFixed(1)} per day on average${c.estimated_share > 0.05 ? ` · listening time partly estimated` : ''}</span></div>
    ${barChart(tl.buckets, { unit: tl.unit, link: (b) => b.from ? listensHref({ from: b.from, to: b.to }) : '' })}
  </section>
  <section class="section">
    <div class="section-head"><h2>Top artists</h2><a class="more" href="${uHref('/charts/artists')}${qs}">Full chart</a></div>
    <div class="podium">
      <a class="hero-tile" href="${uHref(`/artist/${top1.id}`)}"><img src="${img.artist(top1.id)}" alt=""><span class="rank-badge">#1</span><div class="cap"><div class="n">${top1.name}</div><div class="s">${plural(top1.plays, 'scrobble')} · ${fmtDurText(top1.seconds)}</div></div></a>
      <div class="rlist">${artists.items.slice(1).map((it) => topRow('artists', it, maxA, { showMove: hasPrev }))}</div>
    </div>
  </section>
  <section class="section">
    <div class="section-head"><h2>Top albums</h2><div class="row" style="gap:14px">${albums.items.length ? html`<button class="ghost small" id="btn-collage">Collage</button>` : ''}<a class="more" href="${uHref('/charts/albums')}${qs}">Full chart</a></div></div>
    <div class="tiles">${albums.items.map((it) => tile('album', it, { rank: it.rank, sub: html`${it.artist} · ${plural(it.plays, 'play')}` }))}</div>
  </section>
  <div class="grid-2 section">
    <section>
      <div class="section-head"><h2>Top tracks</h2><a class="more" href="${uHref('/charts/tracks')}${qs}">Full chart</a></div>
      <div class="rlist">${tracks.items.map((it) => topRow('tracks', it, maxT, { showMove: hasPrev }))}</div>
    </section>
    <section>
      <div class="section-head"><h2>Listening clock</h2></div>
      <div class="card">${heatmap(clock)}</div>
      <div class="facts" style="margin-top:14px">
        <div class="fact"><div class="k">Busiest day</div><div class="v">${ov.busiest_day ? html`${dateFmt.format(new Date(ov.busiest_day.date + 'T12:00'))} <span class="faint small">${plural(ov.busiest_day.listens, 'scrobble')}</span>` : '—'}</div></div>
        <div class="fact"><div class="k">Longest streak</div><div class="v">${plural(ov.longest_streak, 'day')}</div></div>
        <div class="fact"><div class="k">Favourite hour</div><div class="v">${String(ov.top_hour).padStart(2, '0')}:00</div></div>
        <div class="fact"><div class="k">Favourite weekday</div><div class="v">${ov.top_weekday}</div></div>
        <div class="fact"><div class="k">Active days</div><div class="v">${fmt(c.active_days)}</div></div>
        <div class="fact"><div class="k">Loved tracks</div><div class="v">${fmt(c.loved)}</div></div>
      </div>
    </section>
  </div>
  ${r.period !== 'all' && disc.new_artists.length ? html`<section class="section">
    <div class="section-head"><h2>New artists</h2><a class="more" href="${uHref('/discoveries')}${qs}">More</a></div>
    <div class="tiles">${disc.new_artists.map((d) => tile('artist', d, { sub: html`<span class="tag new">new</span> ${plural(d.plays, 'play')}` }))}</div>
  </section>` : ''}
  `}`.s;
  bindPeriod(view, pq);
  const colBtn = $('#btn-collage', view);
  colBtn && colBtn.addEventListener('click', () => openCollageModal(rp.toString(), r.label));
}

async function pageCharts(view, q, kind) {
  if (!['artists', 'albums', 'tracks'].includes(kind)) kind = 'artists';
  const rp = rangeParams(q);
  const limit = 50;
  const first = await dapi(`/api/stats/top/${kind}?limit=${limit}&` + rp);
  const r = first.range;
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const hasPrev = r.period !== 'all';
  const max = first.items[0]?.plays || 1;
  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">${r.label}</h1><div class="page-sub">${plural(first.total, kind.slice(0, -1))} played</div></div>${periodControl(r, pq)}</div>
    <div class="tabs" style="align-items:center">${['artists', 'albums', 'tracks'].map((k) => html`<a href="${uHref(`/charts/${k}`)}?${pq}" class="${k === kind ? 'on' : ''}">${k[0].toUpperCase() + k.slice(1)}</a>`)}
      ${kind === 'albums' && first.items.length ? html`<span class="spacer"></span><button class="btn small" id="btn-collage" style="margin-bottom:6px">Collage</button>` : ''}</div>
    <div class="rlist" id="chart-list">${first.items.length ? first.items.map((it) => topRow(kind, it, max, { showMove: hasPrev })) : empty('No listens in this period')}</div>
    ${first.total > limit ? html`<div style="text-align:center;margin-top:20px"><button class="btn" id="more">Show more</button></div>` : ''}
  `.s;
  bindPeriod(view, pq);
  const colBtn = $('#btn-collage', view);
  colBtn && colBtn.addEventListener('click', () => openCollageModal(rp.toString(), r.label));
  let offset = limit;
  const more = $('#more', view);
  more && more.addEventListener('click', async () => {
    more.disabled = true;
    const next = await dapi(`/api/stats/top/${kind}?limit=${limit}&offset=${offset}&` + rp);
    $('#chart-list', view).insertAdjacentHTML('beforeend', next.items.map((it) => topRow(kind, it, max, { showMove: hasPrev }).s).join(''));
    offset += limit;
    more.disabled = false;
    if (offset >= first.total) more.remove();
  });
}

function listenFilterBanner(res, q) {
  const clearHref = (drop) => {
    const p = new URLSearchParams(q);
    drop.forEach((k) => p.delete(k));
    const s = p.toString();
    const base = uHref('/listens');
    return s ? base + '?' + s : base;
  };
  if (res.track) {
    const t = res.track;
    const pic = t.album_id ? img.album(t.album_id) : img.artist(t.artist_id);
    return html`<div class="filter-bar">
      <a href="${uHref(`/track/${t.id}`)}"><img src="${pic}" alt=""></a>
      <div class="info"><div class="k">Track</div><div class="n"><a href="${uHref(`/track/${t.id}`)}">${t.title}</a></div><div class="sub">${artistLinks(t)}${t.album ? html` · <a href="${uHref(`/album/${t.album_id}`)}">${t.album}</a>` : ''}</div></div>
      <a class="btn small" href="${uHref(`/track/${t.id}`)}">Track page</a>
      <a class="ghost small btn" href="${clearHref(['track_id'])}">Clear</a>
    </div>`;
  }
  if (res.album) {
    const a = res.album;
    return html`<div class="filter-bar">
      <a href="${uHref(`/album/${a.id}`)}"><img src="${img.album(a.id)}" alt=""></a>
      <div class="info"><div class="k">Album</div><div class="n"><a href="${uHref(`/album/${a.id}`)}">${a.title}</a></div><div class="sub"><a href="${uHref(`/artist/${a.artist_id}`)}">${a.artist}</a></div></div>
      <a class="btn small" href="${uHref(`/album/${a.id}`)}">Album page</a>
      <a class="ghost small btn" href="${clearHref(['album_id'])}">Clear</a>
    </div>`;
  }
  if (res.artist) {
    const a = res.artist;
    return html`<div class="filter-bar artist">
      <a href="${uHref(`/artist/${a.id}`)}"><img src="${img.artist(a.id)}" alt=""></a>
      <div class="info"><div class="k">Artist</div><div class="n"><a href="${uHref(`/artist/${a.id}`)}">${a.name}</a></div></div>
      <a class="btn small" href="${uHref(`/artist/${a.id}`)}">Artist page</a>
      <a class="ghost small btn" href="${clearHref(['artist_id'])}">Clear</a>
    </div>`;
  }
  return '';
}

async function pageListens(view, q) {
  const artistId = q.get('artist_id') || '';
  const albumId = q.get('album_id') || '';
  const trackId = q.get('track_id') || '';
  const from = q.get('from') || '';
  const to = q.get('to') || '';
  const order = q.get('order') === 'asc' ? 'asc' : 'desc';
  const hasEntity = !!(artistId || albumId || trackId);
  const hasDates = !!(from || to);
  const filtered = hasEntity || hasDates;

  const apiUrl = (cursor) => {
    const p = new URLSearchParams({ limit: '100' });
    if (artistId) p.set('artist_id', artistId);
    if (albumId) p.set('album_id', albumId);
    if (trackId) p.set('track_id', trackId);
    if (from) p.set('from', from);
    if (to) p.set('to', to);
    if (order === 'asc') p.set('order', 'asc');
    if (cursor) {
      if (order === 'asc') { p.set('after', cursor.ts); p.set('after_id', cursor.id); }
      else { p.set('before', cursor.ts); p.set('before_id', cursor.id); }
    }
    return dpath('/api/listens?' + p.toString());
  };
  const link = (changes) => {
    const p = new URLSearchParams(q);
    for (const [k, v] of Object.entries(changes)) {
      if (v === null || v === '') p.delete(k); else p.set(k, v);
    }
    const s = p.toString();
    const base = uHref('/listens');
    return s ? base + '?' + s : base;
  };

  const first = await api(apiUrl(null));
  const fmtRange = () => {
    if (from && to && from === to) return dateFmt.format(new Date(from + 'T12:00'));
    if (from && to) return `${dateFmt.format(new Date(from + 'T12:00'))} – ${dateFmt.format(new Date(to + 'T12:00'))}`;
    if (from) return `from ${dateFmt.format(new Date(from + 'T12:00'))}`;
    if (to) return `until ${dateFmt.format(new Date(to + 'T12:00'))}`;
    return '';
  };
  const rangeText = fmtRange();
  const entityName = first.track?.title || first.album?.title || first.artist?.name || '';
  const title = entityName ? `Listens · ${entityName}` : 'Listens';

  const exportHref = (fmtName) => {
    const p = new URLSearchParams({ format: fmtName });
    if (artistId) p.set('artist_id', artistId);
    if (albumId) p.set('album_id', albumId);
    if (trackId) p.set('track_id', trackId);
    if (from) p.set('from', from);
    if (to) p.set('to', to);
    if (order === 'asc') p.set('order', 'asc');
    return dpath('/api/export?' + p.toString());
  };

  view.innerHTML = html`
    <div class="page-head">
      <div>
        <h1 class="page-title">${title}</h1>
        <div class="page-sub">${plural(first.total, 'scrobble')}${rangeText ? ` · ${rangeText}` : (filtered ? '' : ' in this diary')}</div>
      </div>
      <div class="listen-controls">
        ${canEdit() ? html`<button class="primary small" id="log-listen">${raw(icons.plus)} Log listen</button>` : ''}
        <div class="seg">
          <button data-go="${link({ order: null })}" class="${order === 'desc' ? 'on' : ''}">Newest</button>
          <button data-go="${link({ order: 'asc' })}" class="${order === 'asc' ? 'on' : ''}">Oldest</button>
        </div>
        <form class="row wrap date-range" id="lf-dates">
          <input type="date" name="from" value="${from}" aria-label="From date">
          <span class="faint">–</span>
          <input type="date" name="to" value="${to}" aria-label="To date">
          <button class="btn small">Apply</button>
          ${hasDates ? html`<a class="ghost small btn" href="${link({ from: null, to: null })}">Clear dates</a>` : ''}
        </form>
        ${first.total > 0 ? html`<span class="export-btns"><a class="ghost small btn" href="${exportHref('csv')}" title="Export matching listens as CSV">CSV</a><a class="ghost small btn" href="${exportHref('jsonl')}" title="Export matching listens as ListenBrainz JSONL">JSONL</a></span>` : ''}
      </div>
    </div>
    ${listenFilterBanner(first, q)}
    ${!filtered && order === 'desc' ? html`<div id="np-slot"></div>` : ''}
    <div id="listens"></div>
    <div id="sentinel" class="loading" style="min-height:120px"><div class="spinner"></div></div>`.s;

  const logBtn = $('#log-listen', view);
  logBtn && logBtn.addEventListener('click', openLogListenModal);

  $('#lf-dates', view).addEventListener('submit', (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    const fv = f.get('from') || '', tv = f.get('to') || '';
    if (fv && tv && fv > tv) { toast('Start date must be before end date', true); return; }
    navigate(link({ from: fv || null, to: tv || null }));
  });

  const box = $('#listens', view), sentinel = $('#sentinel', view);
  let cursor = null, done = false, busy = false;
  const finish = () => {
    done = true;
    if (box.children.length) {
      sentinel.innerHTML = `<span class="faint">${order === 'asc' ? 'No newer listens.' : 'No older listens.'}</span>`;
    } else if (filtered) {
      sentinel.innerHTML = empty('No listens match this filter', html`<a href="${uHref('/listens')}">Show all listens</a>`).s;
    } else {
      sentinel.innerHTML = empty('No listens yet', 'Import your history or connect a scrobbler.').s;
    }
  };
  const consume = (res) => {
    const ls = res.listens || [];
    if (ls.length) {
      appendListens(box, ls);
      const last = ls[ls.length - 1];
      cursor = { ts: last.listened_at, id: last.id };
    }
    if (!res.has_more || !ls.length) finish();
  };
  consume(first);

  const load = async () => {
    if (busy || done) return;
    busy = true;
    try {
      const res = await api(apiUrl(cursor));
      consume(res);
    } catch (err) {
      toast(err.message, true);
      done = true;
      sentinel.innerHTML = '';
    } finally {
      busy = false;
    }
    if (!done && sentinel.isConnected && sentinel.getBoundingClientRect().top < window.innerHeight + 400) load();
  };
  const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && load(), { rootMargin: '600px' });
  currentCleanup = () => io.disconnect();
  view._afterAttach = () => {
    if (!done) {
      io.observe(sentinel);
      if (sentinel.getBoundingClientRect().top < window.innerHeight + 400) load();
    }
  };
}

async function pageDiscoveries(view, q) {
  const rp = rangeParams(q);
  if (!q.get('period')) rp.set('period', store.get('md-disc-period', 'month'));
  else store.set('md-disc-period', q.get('period'));
  const d = await dapi('/api/stats/discoveries?limit=60&' + rp);
  const r = d.range;
  const pq = new URLSearchParams(q);
  pq.set('period', r.period);
  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">Discoveries</h1><div class="page-sub">${r.label}</div></div>${periodControl(r, pq)}</div>
    <div class="disc-hero">
      <div class="card share">
        ${r.period === 'all' ? html`
          <div class="big">${fmt(d.count_artists)}</div>
          <div class="muted">artists discovered since ${new Date(r.from * 1000).getFullYear()}</div>
          <div class="faint small">${plural(d.total_listens, 'scrobble')} across the full diary</div>
        ` : html`
          <div class="big">${pct(d.discovery_rate)}</div>
          <div class="muted">of listens in this period were artists heard for the first time</div>
          <div class="progress"><i style="width:${(100 * Math.min(1, d.discovery_rate)).toFixed(1)}%"></i></div>
          <div class="faint small">${plural(d.new_artist_listens, 'scrobble')} of ${fmt(d.total_listens)}</div>
        `}
      </div>
      <div class="disc-stats">
        ${statCard('New artists', fmt(d.count_artists), 0, undefined, 'new')}
        ${statCard('New albums', fmt(d.count_albums), 0, undefined, 'new')}
        ${statCard('New tracks', fmt(d.count_tracks), 0, undefined, 'new')}
        ${r.to < Date.now() / 1000 ? statCard('Still listening', pct(d.stickiness), 0, undefined) : statCard('Comebacks', fmt(d.comebacks.length), 0, undefined)}
      </div>
    </div>
    <section class="section card">
      <div class="section-head"><h2>New artists over time</h2><span class="faint small">first listens per ${r.bucket === 'hour' ? 'day' : r.bucket}</span></div>
      ${barChart(d.timeline, { unit: r.bucket === 'hour' ? 'day' : r.bucket, cls: 'new', noun: 'new artist', h: 160 })}
    </section>
    <section class="section">
      <div class="section-head"><h2>Artists discovered</h2><span class="faint small">sorted by plays in this period</span></div>
      ${d.new_artists.length ? html`<div class="tiles">${d.new_artists.map((x) => html`<a class="tile artist dtile" href="${uHref(`/artist/${x.id}`)}">
        <div class="art"><img src="${img.artist(x.id)}" loading="lazy" alt=""></div>
        <div class="name">${x.name}</div>
        <div class="sub">${plural(x.plays, 'play')}${x.total_plays > x.plays ? ` · ${fmt(x.total_plays)} total` : ''}</div>
        <div class="first" style="text-align:center" title="First track heard">${x.first_track} · ${fmtDate(x.first_listen)}</div>
      </a>`)}</div>` : empty('No new artists in this period')}
    </section>
    ${d.new_albums.length ? html`<section class="section"><div class="section-head"><h2>New albums</h2></div>
      <div class="tiles">${d.new_albums.slice(0, 24).map((x) => tile('album', x, { sub: html`${x.artist} · ${plural(x.plays, 'play')}` }))}</div></section>` : ''}
    <div class="grid-2 section">
      <section><div class="section-head"><h2>Most played new tracks</h2></div>
        <div class="rlist">${d.new_tracks.slice(0, 15).map((x, i) => html`<div class="ritem compact"><div class="rk">${i + 1}</div><div class="info"><div class="t"><a href="${uHref(`/track/${x.id}`)}">${x.name}</a></div><div class="a">${x.artist} · first ${fmtDate(x.first_listen)}</div></div><div class="plays">${fmt(x.plays)}<small>plays</small></div></div>`)}</div>
        ${d.new_tracks.length ? '' : empty('No new tracks')}
      </section>
      <section><div class="section-head"><h2>Comebacks</h2><span class="faint small">back after 6+ months</span></div>
        ${d.comebacks.length ? html`<div class="rlist">${d.comebacks.slice(0, 15).map((x) => html`<div class="ritem artist"><div class="rk"></div><a href="${uHref(`/artist/${x.id}`)}"><img src="${img.artist(x.id)}" loading="lazy" alt=""></a><div class="info"><div class="t"><a href="${uHref(`/artist/${x.id}`)}">${x.name}</a></div><div class="a">after ${x.gap_days >= 365 ? (x.gap_days / 365).toFixed(1) + ' years' : Math.round(x.gap_days / 30) + ' months'}</div></div><div class="plays">${fmt(x.plays)}<small>plays</small></div></div>`)}</div>` : html`<div class="card">${empty('No comebacks in this period')}</div>`}
      </section>
    </div>`.s;
  bindPeriod(view, pq);
}

function entityRangeQuery(q) {
  const period = q.get('period') || 'all';
  const p = new URLSearchParams();
  if (period && period !== 'all') {
    p.set('period', period);
    for (const k of ['date', 'from', 'to']) if (q.get(k)) p.set(k, q.get(k));
  }
  return p;
}
function rangeDates(r, tl) {
  if (!r || r.period === 'all') return {};
  const bs = tl?.buckets;
  if (bs && bs.length && bs[0].from && bs[bs.length - 1].to) {
    return { from: bs[0].from, to: bs[bs.length - 1].to };
  }
  if (r.from && r.to) {
    return { from: isoDate(new Date(r.from * 1000)), to: isoDate(new Date((r.to - 1) * 1000)) };
  }
  return {};
}
function entityStatsBlock(e, st, kind, r, tl) {
  const isPeriod = r && r.period !== 'all';
  const rd = rangeDates(r, tl);
  const plays = isPeriod ? (st?.plays ?? 0) : e.plays;
  const firstTs = isPeriod ? st?.first_listen : e.first_listen;
  const lastTs = isPeriod ? st?.last_listen : e.last_listen;
  const allHref = kind ? listensHref({ [kind]: e.id, ...rd }) : '';
  const peakHref = kind && st?.peak_month ? listensHref({ [kind]: e.id, ...monthRange(st.peak_month) }) : '';
  const firstHref = kind && firstTs ? listensHref({ [kind]: e.id, ...rd, order: 'asc' }) : '';
  return html`<div class="card kv">
    <div>${allHref ? html`<a class="kv-link" href="${allHref}" title="View all scrobbles"><div class="k">Scrobbles</div><div class="v">${fmt(plays)}</div></a>` : html`<div class="k">Scrobbles</div><div class="v">${fmt(plays)}</div>`}</div>
    <div><div class="k">${isPeriod ? 'Period rank' : 'All-time rank'}</div><div class="v">${st?.rank ? '#' + fmt(st.rank) : '—'}</div></div>
    <div><div class="k">Share</div><div class="v">${pct(st?.share || 0, 2)}</div></div>
    ${isPeriod
      ? html`<div><div class="k">Listening time</div><div class="v">${fmtDur(st?.seconds || 0)}</div></div>`
      : html`<div><div class="k">This year</div><div class="v">${fmt(st?.this_year)}</div></div>`}
    <div>${firstHref ? html`<a class="kv-link" href="${firstHref}" title="View from first scrobble"><div class="k">First listen</div><div class="v" style="font-size:16px">${fmtDate(firstTs)}</div></a>` : html`<div class="k">First listen</div><div class="v" style="font-size:16px">${fmtDate(firstTs)}</div>`}</div>
    <div><div class="k">Last listen</div><div class="v" style="font-size:16px">${lastTs ? ago(lastTs) : '—'}</div></div>
    ${st?.peak_month ? html`<div>${peakHref ? html`<a class="kv-link" href="${peakHref}" title="View peak month scrobbles"><div class="k">Peak month</div><div class="v" style="font-size:16px">${monthFmt.format(new Date(st.peak_month + '-15'))} <span class="faint small">${fmt(st.peak_plays)}</span></div></a>` : html`<div class="k">Peak month</div><div class="v" style="font-size:16px">${monthFmt.format(new Date(st.peak_month + '-15'))} <span class="faint small">${fmt(st.peak_plays)}</span></div>`}</div>` : ''}
  </div>`;
}
function entityListensBlock(kind, id, total, list, r, tl) {
  if (!list || !list.length) return '';
  const more = total > list.length;
  const rd = rangeDates(r, tl);
  return html`<section class="section" id="entity-scrobbles">
    <div class="section-head">
      <h2>Scrobbles <span class="faint small" style="font-weight:500">${fmt(total)}</span></h2>
      <a class="more" href="${listensHref({ [kind]: id, ...rd })}">All scrobbles</a>
    </div>
    <div id="entity-listens">${raw(groupByDay(list, null).html)}</div>
    ${more ? html`<div style="text-align:center;margin-top:20px"><button class="btn" id="more-listens">Load more</button></div>` : ''}
  </section>`;
}
function bindEntityListens(view, kind, id, list, r) {
  const btn = $('#more-listens', view);
  const box = $('#entity-listens', view);
  if (!btn || !box || !list || !list.length) return;
  let last = list[list.length - 1];
  const minParam = r && r.period !== 'all' && r.from ? `&after=${r.from}` : '';
  btn.addEventListener('click', async () => {
    btn.disabled = true;
    btn.textContent = 'Loading…';
    try {
      const res = await dapi(`/api/listens?${kind}=${id}&limit=50${minParam}&before=${last.listened_at}&before_id=${last.id}`);
      const ls = res.listens || [];
      if (ls.length) {
        appendListens(box, ls);
        last = ls[ls.length - 1];
      }
      if (!res.has_more || !ls.length) {
        btn.remove();
      } else {
        btn.disabled = false;
        btn.textContent = 'Load more';
      }
    } catch (err) {
      toast(err.message, true);
      btn.disabled = false;
      btn.textContent = 'Load more';
    }
  });
}
const LINK_NAMES = { homepage: 'Website', bandcamp: 'Bandcamp', discogs: 'Discogs', spotify: 'Spotify', soundcloud: 'SoundCloud', youtube: 'YouTube', lastfm: 'Last.fm', instagram: 'Instagram', musicbrainz: 'MusicBrainz' };

async function pageArtist(view, q, id) {
  const ep = entityRangeQuery(q);
  const qs = ep.toString();
  const d = await dapi(`/api/artists/${id}${qs ? '?' + qs : ''}`);
  const a = d.artist, info = a.info || {}, r = d.range || { period: 'all', label: 'All time' };
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const isPeriod = r.period !== 'all';
  const totalPlays = isPeriod ? (d.stats?.plays ?? 0) : a.plays;
  const years = info.begin ? `${info.begin.slice(0, 4)}${info.end ? '–' + info.end.slice(0, 4) : '–present'}` : '';
  const genres = [...new Set(info.genres || [])].slice(0, 8);
  const links = Object.entries(info.links || {}).map(([k, u]) => [k, safeURL(u)]).filter(([, u]) => u);
  if (safeURL(info.deezer_url)) links.push(['deezer', safeURL(info.deezer_url)]);
  const bioURL = safeURL(info.bio_url);
  const tracksTotal = d.tracks_total ?? d.tracks.length;
  const maxT = d.tracks[0]?.plays || 1;
  const collabs = d.collaborators || [];
  const bg = d.has_background ? html`<div class="bg" style="background-image:url('${img.artist(a.id)}?v=bg')"></div>` : html`<div class="bg blur" style="background-image:url('${img.artist(a.id)}')"></div>`;
  view.innerHTML = html`
    <div class="ent-hero">${bg}
      ${canEdit() ? html`<div class="acts"><button class="icon-btn" id="refresh" title="Refresh metadata">${raw(icons.refresh)}</button></div>` : ''}
      <div class="in"><img class="pic" src="${img.artist(a.id)}" alt="">
        <div><div class="kicker">${info.type || 'Artist'}</div><h1>${a.name}</h1>
          <div class="meta">${[info.disambiguation, info.area || info.country, years, info.deezer_fans ? fmt(info.deezer_fans) + ' fans on Deezer' : ''].filter(Boolean).map((x) => html`<span>${x}</span>`)}</div>
          ${genres.length ? html`<div class="tags" style="margin-top:12px">${genres.map((g) => html`<a class="tag" href="${uHref(`/tag/${encodeURIComponent(g)}`)}">${g}</a>`)}</div>` : ''}
        </div>
      </div>
    </div>
    <div class="ent-toolbar">
      <div class="faint small">${isPeriod ? r.label : 'All-time stats'}</div>
      ${periodControl(r, pq)}
    </div>
    ${entityStatsBlock(a, d.stats, 'artist_id', r, d.timeline)}
    ${!isPeriod && (info.bio || links.length) ? html`<section class="section card">
      ${info.bio ? html`<div class="bio clamp" id="bio">${info.bio}</div><div class="row" style="margin-top:8px"><button class="ghost small" id="bio-more">Read more</button>${bioURL ? html`<a class="faint small" href="${bioURL}" target="_blank" rel="noopener">Wikipedia ↗</a>` : ''}</div>` : ''}
      ${links.length ? html`<div class="links">${links.map(([k, u]) => html`<a href="${u}" target="_blank" rel="noopener">${LINK_NAMES[k] || k[0].toUpperCase() + k.slice(1)} ↗</a>`)}</div>` : ''}
    </section>` : ''}
    ${d.timeline ? html`<section class="section card"><div class="section-head"><h2>Listening history</h2></div>${barChart(d.timeline.buckets, { unit: d.timeline.unit, h: 170, link: (b) => b.from ? listensHref({ artist_id: a.id, from: b.from, to: b.to }) : '' })}</section>` : ''}
    ${totalPlays === 0 ? html`<div class="card section">${empty('No listens in this period')}</div>` : html`
    <div class="grid-2 section">
      <section><div class="section-head"><h2>Top tracks</h2><span class="faint small">${plural(tracksTotal, 'track')}</span></div>
        <div class="rlist" id="artist-tracks">${d.tracks.slice(0, 15).map((t, i) => topRow('tracks', { ...t, name: t.title, rank: i + 1 }, maxT, { showMove: false }))}</div>
        ${tracksTotal > 15 ? html`<div style="margin-top:14px"><button class="btn small" id="more-tracks">Show more</button></div>` : ''}</section>
      <section><div class="section-head"><h2>Albums</h2></div>
        ${d.albums.length ? html`<div class="tiles" style="grid-template-columns:repeat(auto-fill,minmax(130px,1fr))">${d.albums.map((al) => tile('album', al, { sub: plural(al.plays, 'play') }))}</div>` : empty('No albums')}</section>
    </div>
    ${collabs.length ? html`<section class="section"><div class="section-head"><h2>Collaborators</h2><span class="faint small">${plural(collabs.length, 'artist')}</span></div>
      <div class="collab-strip">${collabs.map((c) => html`<a class="collab-chip" href="${uHref(`/artist/${c.id}`)}"><img src="${img.artist(c.id)}" loading="lazy" alt=""><div><div class="n">${c.name}</div><div class="s">${plural(c.plays, 'play')} · ${plural(c.tracks, 'track')}</div></div></a>`)}</div>
    </section>` : ''}
    ${entityListensBlock('artist_id', a.id, totalPlays, d.recent, r, d.timeline)}`}`.s;
  bindPeriod(view, pq, { persist: false });
  const bm = $('#bio-more', view);
  bm && bm.addEventListener('click', () => { $('#bio', view).classList.toggle('clamp'); bm.textContent = $('#bio', view).classList.contains('clamp') ? 'Read more' : 'Show less'; });
  const mt = $('#more-tracks', view);
  if (mt) {
    let loaded = d.tracks.slice();
    let shown = Math.min(15, loaded.length);
    const listEl = $('#artist-tracks', view);
    mt.addEventListener('click', async () => {
      mt.disabled = true;
      mt.textContent = 'Loading…';
      try {
        let batch;
        if (shown < loaded.length) {
          batch = loaded.slice(shown);
        } else {
          const next = await dapi(`/api/artists/${id}/tracks?limit=50&offset=${loaded.length}${qs ? '&' + qs : ''}`);
          batch = next.tracks || [];
          loaded = loaded.concat(batch);
        }
        if (batch.length) {
          listEl.insertAdjacentHTML('beforeend', batch.map((t, i) => topRow('tracks', { ...t, name: t.title, rank: shown + i + 1 }, maxT, { showMove: false }).s).join(''));
          shown += batch.length;
        }
        if (shown >= tracksTotal || !batch.length) {
          mt.remove();
        } else {
          mt.disabled = false;
          mt.textContent = 'Show more';
        }
      } catch (err) {
        toast(err.message, true);
        mt.disabled = false;
        mt.textContent = 'Show more';
      }
    });
  }
  bindEntityListens(view, 'artist_id', a.id, d.recent, r);
  bindRefresh(view, 'artists', id);
}

function bindRefresh(view, kind, id) {
  const rb = $('#refresh', view);
  rb && rb.addEventListener('click', async () => {
    await api(`/api/${kind}/${id}/refresh`, { method: 'POST' });
    toast('Refresh queued. Reload the page in a minute.');
  });
}

async function pageAlbum(view, q, id) {
  const ep = entityRangeQuery(q);
  const qs = ep.toString();
  const d = await dapi(`/api/albums/${id}${qs ? '?' + qs : ''}`);
  const a = d.album, info = a.info || {}, r = d.range || { period: 'all', label: 'All time' };
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const isPeriod = r.period !== 'all';
  const totalPlays = isPeriod ? (d.stats?.plays ?? 0) : a.plays;
  const genres = [...new Set(info.genres || [])].slice(0, 8);
  const maxT = d.tracks[0]?.plays || 1;
  view.innerHTML = html`
    <div class="ent-hero album"><div class="bg blur" style="background-image:url('${img.album(a.id)}')"></div>
      ${canEdit() ? html`<div class="acts"><button class="icon-btn" id="refresh" title="Refresh metadata">${raw(icons.refresh)}</button></div>` : ''}
      <div class="in"><img class="pic" src="${img.album(a.id)}" alt="">
        <div><div class="kicker">${[info.type || 'Album', ...(info.secondary_types || [])].join(' · ')}</div><h1>${a.title}</h1>
          <div class="meta"><a href="${uHref(`/artist/${a.artist_id}`)}"><b>${a.artist}</b></a>${info.year ? html`<span>${info.year}</span>` : ''}
            ${safeURL(info.musicbrainz_url) ? html`<a href="${safeURL(info.musicbrainz_url)}" target="_blank" rel="noopener">MusicBrainz ↗</a>` : ''}
            ${safeURL(info.deezer_url) ? html`<a href="${safeURL(info.deezer_url)}" target="_blank" rel="noopener">Deezer ↗</a>` : ''}</div>
          ${genres.length ? html`<div class="tags" style="margin-top:12px">${genres.map((g) => html`<a class="tag" href="${uHref(`/tag/${encodeURIComponent(g)}`)}">${g}</a>`)}</div>` : ''}
        </div></div>
    </div>
    <div class="ent-toolbar">
      <div class="faint small">${isPeriod ? r.label : 'All-time stats'}</div>
      ${periodControl(r, pq)}
    </div>
    ${entityStatsBlock(a, d.stats, 'album_id', r, d.timeline)}
    ${totalPlays === 0 ? html`<div class="card section">${empty('No listens in this period')}</div>` : html`
    <div class="grid-2 section">
      <section><div class="section-head"><h2>Tracks played</h2></div>
        <div class="rlist">${d.tracks.map((t, i) => topRow('tracks', { ...t, name: t.title, rank: i + 1, album_id: a.id }, maxT, { showMove: false }))}</div></section>
      <section>${d.timeline ? html`<div class="section-head"><h2>Listening history</h2></div><div class="card">${barChart(d.timeline.buckets, { unit: d.timeline.unit, h: 170, link: (b) => b.from ? listensHref({ album_id: a.id, from: b.from, to: b.to }) : '' })}</div>` : ''}</section>
    </div>
    ${entityListensBlock('album_id', a.id, totalPlays, d.recent, r, d.timeline)}`}`.s;
  bindPeriod(view, pq, { persist: false });
  bindEntityListens(view, 'album_id', a.id, d.recent, r);
  bindRefresh(view, 'albums', id);
}

async function pageTrack(view, q, id) {
  const ep = entityRangeQuery(q);
  const qs = ep.toString();
  const d = await dapi(`/api/tracks/${id}${qs ? '?' + qs : ''}`);
  const t = d.track, r = d.range || { period: 'all', label: 'All time' };
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const isPeriod = r.period !== 'all';
  const totalPlays = isPeriod ? (d.stats?.plays ?? 0) : t.plays;
  const pic = t.album_id ? img.album(t.album_id) : img.artist(t.artist_id);
  view.innerHTML = html`
    <div class="ent-hero track"><div class="bg blur" style="background-image:url('${pic}')"></div>
      <div class="in"><img class="pic" src="${pic}" alt="">
        <div style="flex:1;min-width:0"><div class="kicker">Track</div><h1>${t.title}</h1>
          <div class="meta"><b>${artistLinks(t)}</b>${t.album ? html`<a href="${uHref(`/album/${t.album_id}`)}">${t.album}</a>` : ''}
            ${t.duration_ms ? html`<span>${Math.floor(t.duration_ms / 60000)}:${String(Math.round(t.duration_ms / 1000) % 60).padStart(2, '0')}</span>` : ''}
            ${t.mbid ? html`<a href="https://musicbrainz.org/recording/${t.mbid}" target="_blank" rel="noopener">MusicBrainz ↗</a>` : ''}
            ${t.loved_at ? html`<span>loved ${fmtDate(t.loved_at)}</span>` : ''}</div>
        </div>
        ${canEdit() ? html`<div>${loveBtn(t.id, !!t.loved_at)}</div>` : ''}
      </div>
    </div>
    <div class="ent-toolbar">
      <div class="faint small">${isPeriod ? r.label : 'All-time stats'}</div>
      ${periodControl(r, pq)}
    </div>
    ${entityStatsBlock(t, d.stats, 'track_id', r, d.timeline)}
    ${d.timeline ? html`<section class="section card"><div class="section-head"><h2>Listening history</h2></div>${barChart(d.timeline.buckets, { unit: d.timeline.unit, h: 170, link: (b) => b.from ? listensHref({ track_id: t.id, from: b.from, to: b.to }) : '' })}</section>` : ''}
    ${totalPlays === 0 ? html`<div class="card section">${empty('No listens in this period')}</div>` : entityListensBlock('track_id', t.id, totalPlays, d.recent, r, d.timeline)}`.s;
  bindPeriod(view, pq, { persist: false });
  bindEntityListens(view, 'track_id', t.id, d.recent, r);
}

async function pageExplore(view, q) {
  const rp = new URLSearchParams();
  rp.set('period', q.get('period') || 'all');
  for (const k of ['date', 'from', 'to']) if (q.get(k)) rp.set(k, q.get(k));
  const [ins, ms] = await Promise.all([
    dapi('/api/stats/insights?' + rp),
    dapi('/api/stats/milestones'),
  ]);
  const r = ins.range;
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const tagQs = r.period !== 'all' ? '?' + rp.toString() : '';

  const maxG = ins.genres[0]?.plays || 1;
  const maxC = ins.countries[0]?.plays || 1;
  const decBuckets = ins.decades.map((d) => ({
    label: d.label,
    listens: d.plays,
    tip: `${d.label} (${plural(d.albums, 'album')})`,
  }));
  const yearBuckets = ins.years.map((y) => ({
    label: String(y.year),
    listens: y.plays,
    tip: `${y.year}${y.albums ? ` (${plural(y.albums, 'album')})` : ''}`,
  }));
  const eraMode = q.get('era') === 'years' ? 'years' : 'decades';
  const nextPct = ms.next ? Math.min(100, (100 * ms.total / ms.next)) : 100;

  view.innerHTML = html`
    <div class="page-head">
      <div><h1 class="page-title">Explore</h1><div class="page-sub">${r.label} · genres, release eras, origins & milestones</div></div>
      ${periodControl(r, pq)}
    </div>

    <section class="card">
      <div class="section-head"><h2>Top genres</h2><span class="faint small">${plural(ins.tagged_artists, 'enriched artist')}</span></div>
      ${ins.genres.length ? html`<div class="genre-grid">${ins.genres.slice(0, 24).map((g) => html`
        <a class="bar-row" href="${uHref(`/tag/${encodeURIComponent(g.name)}`)}${tagQs}">
          <div class="top-line"><span class="name">${g.name}</span><span class="meta">${plural(g.plays, 'play')} · ${plural(g.artists, 'artist')}</span></div>
          <div class="bar"><i style="width:${(100 * g.plays / maxG).toFixed(1)}%"></i></div>
        </a>`)}</div>` : empty('No genre data yet', 'Genres appear as artists are enriched from MusicBrainz.')}
    </section>

    <div class="grid-2 section">
      <section class="card">
        <div class="section-head">
          <h2>Release eras</h2>
          ${ins.years.length ? html`<div class="seg" id="era-mode">
            <button data-era="decades" class="${eraMode === 'decades' ? 'on' : ''}">Decades</button>
            <button data-era="years" class="${eraMode === 'years' ? 'on' : ''}">Years</button>
          </div>` : ''}
        </div>
        ${ins.decades.length ? html`
          <div id="era-chart">${barChart(eraMode === 'years' ? yearBuckets : decBuckets, { unit: 'label', h: 185 })}</div>
          <div class="facts" style="margin-top:16px">
            <div class="fact"><div class="k">Average release year</div><div class="v">${ins.average_year || '—'}</div></div>
            <div class="fact"><div class="k">Dated albums</div><div class="v">${fmt(ins.dated_albums)}</div></div>
            ${ins.oldest_album ? html`<div class="fact"><div class="k">Oldest album</div><div class="v" style="font-size:14.5px"><a href="${uHref(`/album/${ins.oldest_album.id}`)}">${ins.oldest_album.title}</a> <span class="faint small">${ins.oldest_album.year}</span></div></div>` : ''}
            ${ins.newest_album ? html`<div class="fact"><div class="k">Newest album</div><div class="v" style="font-size:14.5px"><a href="${uHref(`/album/${ins.newest_album.id}`)}">${ins.newest_album.title}</a> <span class="faint small">${ins.newest_album.year}</span></div></div>` : ''}
          </div>` : empty('No release years yet', 'Album release dates are populated during enrichment.')}
      </section>

      <section class="card">
        <div class="section-head"><h2>Artist origins</h2><span class="faint small">${plural(ins.countries.length, 'country', 'countries')}</span></div>
        ${ins.countries.length ? html`<div>${ins.countries.slice(0, 12).map((c) => html`
          <div class="bar-row alt">
            <div class="top-line"><span class="name" style="text-transform:none">${c.name}</span><span class="meta">${plural(c.plays, 'play')} · ${plural(c.artists, 'artist')}</span></div>
            <div class="bar"><i style="width:${(100 * c.plays / maxC).toFixed(1)}%"></i></div>
          </div>`)}</div>` : empty('No origin data yet', 'Artist countries appear as artists are enriched.')}
      </section>
    </div>

    <section class="section">
      <div class="section-head"><h2>Milestones</h2><span class="faint small">${fmt(ms.total)} / ${fmt(ms.next)} toward next milestone</span></div>
      ${ms.total > 0 ? html`
        <div class="card" style="margin-bottom:14px">
          <div class="row"><b>Next milestone: #${fmt(ms.next)}</b><span class="spacer"></span><span class="faint small">${plural(Math.max(0, ms.next - ms.total), 'scrobble')} to go</span></div>
          <div class="progress"><i style="width:${nextPct.toFixed(1)}%"></i></div>
        </div>
        <div class="milestones">${ms.items.map((m) => html`
          <div class="mrow">
            <div class="num">#${fmt(m.number)}</div>
            <a href="${uHref(m.listen.album_id ? `/album/${m.listen.album_id}` : `/track/${m.listen.track_id}`)}"><img src="${img.listen(m.listen)}" loading="lazy" alt=""></a>
            <div style="min-width:0"><div class="t"><a href="${uHref(`/track/${m.listen.track_id}`)}">${m.listen.track}</a></div><div class="a">${artistLinks(m.listen)}${m.listen.album ? html` · <a href="${uHref(`/album/${m.listen.album_id}`)}">${m.listen.album}</a>` : ''}</div></div>
            <div class="dt">${fmtDate(m.listen.listened_at)}</div>
          </div>`)}</div>` : html`<div class="card">${empty('No milestones yet')}</div>`}
    </section>`.s;

  bindPeriod(view, pq, { persist: false });
  $$('#era-mode button', view).forEach((b) => b.addEventListener('click', () => {
    const mode = b.dataset.era;
    $$('#era-mode button', view).forEach((x) => x.classList.toggle('on', x === b));
    const host = $('#era-chart', view);
    host.innerHTML = barChart(mode === 'years' ? yearBuckets : decBuckets, { unit: 'label', h: 185 }).s;
    hydrateCharts(host);
  }));
}

async function pageTag(view, q, rawTag) {
  let tag = rawTag;
  try { tag = decodeURIComponent(rawTag); } catch { }
  const rp = new URLSearchParams();
  rp.set('period', q.get('period') || 'all');
  for (const k of ['date', 'from', 'to']) if (q.get(k)) rp.set(k, q.get(k));
  const d = await dapi(`/api/tags/${encodeURIComponent(tag)}?limit=36&` + rp);
  const r = d.range;
  const pq = new URLSearchParams(q);
  if (!pq.get('period')) pq.set('period', r.period);
  const artists = d.artists || [];
  const albums = d.albums || [];
  const maxA = artists[0]?.plays || 1;
  view.innerHTML = html`
    <div class="page-head">
      <div>
        <div class="faint small" style="margin-bottom:4px"><a href="${uHref('/explore')}">← Explore</a></div>
        <h1 class="page-title" style="text-transform:capitalize">${d.tag}</h1>
        <div class="page-sub">${r.label}</div>
      </div>
      ${periodControl(r, pq)}
    </div>
    <div class="stats cols-4">
      ${statCard('Scrobbles', fmt(d.plays), d.plays, undefined, 'accent')}
      ${statCard('Share', pct(d.share, 1), 0, undefined)}
      ${statCard('Artists', fmt(d.artists_total), d.artists_total, undefined)}
      ${statCard('Albums', fmt(d.albums_total), d.albums_total, undefined)}
    </div>
    ${artists.length || albums.length ? html`
    <div class="grid-2 section">
      <section>
        <div class="section-head"><h2>Top artists</h2><span class="faint small">${plural(d.artists_total, 'artist')}</span></div>
        ${artists.length ? html`<div class="rlist">${artists.map((it) => topRow('artists', it, maxA, { showMove: false }))}</div>` : empty('No artists')}
      </section>
      <section>
        <div class="section-head"><h2>Top albums</h2><span class="faint small">${plural(d.albums_total, 'album')}</span></div>
        ${albums.length ? html`<div class="tiles" style="grid-template-columns:repeat(auto-fill,minmax(135px,1fr))">${albums.map((al) => tile('album', al, { sub: html`${al.artist} · ${plural(al.plays, 'play')}` }))}</div>` : empty('No albums')}
      </section>
    </div>` : html`<div class="card section">${empty('No listens with this tag in this period')}</div>`}`.s;
  bindPeriod(view, pq, { persist: false });
}

async function pageReports(view, q, pathPeriod) {
  let period = pathPeriod || q.get('period') || 'week';
  if (!['week', 'month', 'year'].includes(period)) period = 'week';
  const date = q.get('date') || '';
  const rp = new URLSearchParams({ period });
  if (date) rp.set('date', date);

  const rep = await dapi('/api/stats/report?' + rp);
  const r = rep.range;
  const ov = rep.overview;
  const c = ov.current, p = ov.previous || {};
  const hasPrev = !!ov.previous;
  const hl = rep.highlights || {};
  const disc = rep.discoveries || {};
  const ins = rep.insights || {};
  const artists = rep.artists || [];
  const albums = rep.albums || [];
  const tracks = rep.tracks || [];
  const noData = c.listens === 0;
  const kindTitle = period === 'year' ? 'Yearly report' : period === 'month' ? 'Monthly report' : 'Weekly report';
  const prevLabel = period === 'year' ? 'Last year' : period === 'month' ? 'Last month' : 'Last week';

  const heroImg = artists[0] ? img.artist(artists[0].id) : (albums[0] ? img.album(albums[0].id) : '');
  const maxA = artists[0]?.plays || 1;
  const maxT = tracks[0]?.plays || 1;
  const maxG = ins.genres?.[0]?.plays || 1;
  const repHref = (per, dt) => uHref(`/reports/${per}`) + (dt ? `?date=${encodeURIComponent(dt)}` : '');

  // Compute anchor for "Last week/month/year" quick jump
  const now = new Date();
  let lastDoneDate = '';
  if (period === 'week') {
    const d = new Date(now);
    d.setDate(d.getDate() - 7);
    lastDoneDate = isoDate(d);
  } else if (period === 'month') {
    const d = new Date(now.getFullYear(), now.getMonth() - 1, 1);
    lastDoneDate = isoDate(d);
  } else {
    lastDoneDate = `${now.getFullYear() - 1}-01-01`;
  }

  const chips = [];
  if (hl.day_part) chips.push(html`<span class="rep-chip"><b>${hl.day_part}</b> ${pct(hl.day_part_share || 0)}</span>`);
  if (hl.explorer_style) chips.push(html`<span class="rep-chip"><b>${hl.explorer_style}</b> ${pct(disc.discovery_rate || 0)} new</span>`);
  if (hl.weekend_share > 0) chips.push(html`<span class="rep-chip">Weekend <b>${pct(hl.weekend_share)}</b></span>`);
  if (hl.top_artist_share > 0 && artists[0]) chips.push(html`<span class="rep-chip">#1 share <b>${pct(hl.top_artist_share)}</b></span>`);
  if (ov.longest_streak > 0) chips.push(html`<span class="rep-chip">Streak <b>${plural(ov.longest_streak, 'day')}</b></span>`);
  if (ins.average_year) chips.push(html`<span class="rep-chip">Avg era <b>${ins.average_year}</b></span>`);

  const fourthHL = hl.repeat_day
    ? html`<a class="hl-card" href="${uHref(`/track/${hl.repeat_day.track_id}`)}">
        <img src="${hl.repeat_day.album_id ? img.album(hl.repeat_day.album_id) : img.artist(hl.repeat_day.artist_id)}" alt="">
        <div style="min-width:0"><div class="k">Biggest repeat</div><div class="n">${hl.repeat_day.title}</div><div class="s">${plural(hl.repeat_day.plays, 'play')} on ${dateFmt.format(new Date(hl.repeat_day.date + 'T12:00'))}</div></div>
      </a>`
    : (disc.new_artists?.[0]
      ? html`<a class="hl-card artist" href="${uHref(`/artist/${disc.new_artists[0].id}`)}">
          <img src="${img.artist(disc.new_artists[0].id)}" alt="">
          <div style="min-width:0"><div class="k">Top discovery</div><div class="n">${disc.new_artists[0].name}</div><div class="s"><span class="tag new">new</span> ${plural(disc.new_artists[0].plays, 'play')}</div></div>
        </a>`
      : '');

  const pq = new URLSearchParams({ period });
  if (r.anchor) pq.set('date', r.anchor);
  const qs = '?' + pq.toString();

  view.innerHTML = html`
    <div class="page-head">
      <div>
        <h1 class="page-title">Reports</h1>
        <div class="page-sub">Weekly, monthly &amp; yearly listening recaps</div>
      </div>
      <div class="period">
        <div class="seg">
          ${['week', 'month', 'year'].map((k) => html`<button class="${k === period ? 'on' : ''}" data-rep-period="${k}">${k[0].toUpperCase() + k.slice(1)}</button>`)}
        </div>
        <div class="period-nav">
          <a class="icon-btn" href="${repHref(period, r.prev)}" title="Previous ${period}">${raw(icons.left)}</a>
          <span class="period-label" style="display:inline-flex;align-items:center">${r.label}</span>
          ${r.next ? html`<a class="icon-btn" href="${repHref(period, r.next)}" title="Next ${period}">${raw(icons.right)}</a>` : html`<button class="icon-btn" disabled>${raw(icons.right)}</button>`}
        </div>
        ${!date ? html`<a class="btn small" href="${repHref(period, lastDoneDate)}">${prevLabel}</a>` : html`<a class="btn small" href="${repHref(period, '')}">Current</a>`}
      </div>
    </div>

    <div class="rep-hero">
      ${heroImg ? html`<div class="bg" style="background-image:url('${heroImg}')"></div>` : ''}
      <div class="in">
        <div class="row wrap" style="align-items:flex-start">
          <div>
            <div class="kicker">${kindTitle}</div>
            <h1>${r.label}</h1>
          </div>
          <span class="spacer"></span>
          ${!noData ? html`<div class="row wrap">
            <button class="btn small" id="rep-collage">Collage</button>
            <button class="primary small" id="rep-card">Download card</button>
          </div>` : ''}
        </div>
        ${chips.length ? html`<div class="rep-chips">${chips}</div>` : ''}
      </div>
    </div>

    <div class="stats">
      ${statCard('Scrobbles', fmt(c.listens), c.listens, hasPrev ? p.listens : undefined, 'accent', hasPrev ? fmt(p.listens) : undefined)}
      ${statCard('Listening time', fmtDur(c.seconds), c.seconds, hasPrev ? p.seconds : undefined, '', hasPrev ? fmtDurText(p.seconds) : undefined)}
      ${statCard('Artists', fmt(c.artists), c.artists, hasPrev ? p.artists : undefined, '', hasPrev ? fmt(p.artists) : undefined)}
      ${statCard('Albums', fmt(c.albums), c.albums, hasPrev ? p.albums : undefined, '', hasPrev ? fmt(p.albums) : undefined)}
      ${statCard('New artists', fmt(c.new_artists), c.new_artists, hasPrev ? p.new_artists : undefined, 'new', hasPrev ? fmt(p.new_artists) : undefined)}
      ${statCard('Active days', fmt(c.active_days), c.active_days, hasPrev ? p.active_days : undefined, '', hasPrev ? fmt(p.active_days) : undefined)}
    </div>

    ${noData ? html`<div class="card section">${empty('No listens in this period', 'Try stepping to an earlier week, month, or year.')}</div>` : html`
      <section class="section">
        <div class="hl-grid">
          ${artists[0] ? html`<a class="hl-card artist" href="${uHref(`/artist/${artists[0].id}`)}">
            <img src="${img.artist(artists[0].id)}" alt="">
            <div style="min-width:0"><div class="k">#1 Artist</div><div class="n">${artists[0].name}</div><div class="s">${plural(artists[0].plays, 'play')} · ${fmtDurText(artists[0].seconds)}</div></div>
          </a>` : ''}
          ${albums[0] ? html`<a class="hl-card" href="${uHref(`/album/${albums[0].id}`)}">
            <img src="${img.album(albums[0].id)}" alt="">
            <div style="min-width:0"><div class="k">#1 Album</div><div class="n">${albums[0].name}</div><div class="s">${albums[0].artist} · ${plural(albums[0].plays, 'play')}</div></div>
          </a>` : ''}
          ${tracks[0] ? html`<a class="hl-card" href="${uHref(`/track/${tracks[0].id}`)}">
            <img src="${tracks[0].album_id ? img.album(tracks[0].album_id) : img.artist(tracks[0].artist_id)}" alt="">
            <div style="min-width:0"><div class="k">#1 Track</div><div class="n">${tracks[0].name}</div><div class="s">${tracks[0].artist} · ${plural(tracks[0].plays, 'play')}</div></div>
          </a>` : ''}
          ${fourthHL}
        </div>
      </section>

      <div class="grid-2 section">
        <section class="card">
          <div class="section-head"><h2>Activity</h2><span class="faint small">${ov.per_day.toFixed(1)} per day avg</span></div>
          ${barChart(rep.timeline.buckets, { unit: rep.timeline.unit, h: 175, link: (b) => b.from ? listensHref({ from: b.from, to: b.to }) : '' })}
        </section>
        <section class="card">
          <div class="section-head"><h2>Listening rhythm</h2><span class="faint small">${ov.top_weekday}s · ${String(ov.top_hour).padStart(2, '0')}:00 peak</span></div>
          ${heatmap(rep.clock)}
          <div class="facts" style="margin-top:12px">
            <div class="fact"><div class="k">Busiest day</div><div class="v">${ov.busiest_day ? html`${dateFmt.format(new Date(ov.busiest_day.date + 'T12:00'))} <span class="faint small">${plural(ov.busiest_day.listens, 'play')}</span>` : '—'}</div></div>
            <div class="fact"><div class="k">Top 10 share</div><div class="v">${pct(hl.top10_share || 0)}</div></div>
          </div>
        </section>
      </div>

      ${period === 'year' && hl.monthly_top?.length ? html`
      <section class="section">
        <div class="section-head"><h2>Artist of the month</h2><span class="faint small">Click a month for its full report</span></div>
        <div class="month-grid">${hl.monthly_top.map((m) => m.artist_id
          ? html`<a class="mcard" href="${repHref('month', m.month + '-01')}">
              <img src="${img.artist(m.artist_id)}" loading="lazy" alt="">
              <div style="min-width:0"><div class="m">${m.label}</div><div class="n">${m.artist}</div><div class="s">${plural(m.artist_plays, 'play')} · ${fmt(m.plays)} total</div></div>
            </a>`
          : html`<div class="mcard"><div style="min-width:0"><div class="m">${m.label}</div><div class="s">No listens</div></div></div>`)}</div>
      </section>` : ''}

      <div class="grid-2 section">
        <section>
          <div class="section-head"><h2>Top artists</h2><a class="more" href="${uHref('/charts/artists')}${qs}">Full chart</a></div>
          <div class="rlist">${artists.map((it) => topRow('artists', it, maxA, { showMove: hasPrev }))}</div>
        </section>
        <section>
          <div class="section-head"><h2>Top tracks</h2><a class="more" href="${uHref('/charts/tracks')}${qs}">Full chart</a></div>
          <div class="rlist">${tracks.map((it) => topRow('tracks', it, maxT, { showMove: hasPrev }))}</div>
        </section>
      </div>

      ${albums.length ? html`
      <section class="section">
        <div class="section-head"><h2>Top albums</h2><a class="more" href="${uHref('/charts/albums')}${qs}">Full chart</a></div>
        <div class="tiles">${albums.slice(0, 12).map((it) => tile('album', it, { rank: it.rank, sub: html`${it.artist} · ${plural(it.plays, 'play')}` }))}</div>
      </section>` : ''}

      <div class="grid-2 section">
        <section class="card">
          <div class="section-head"><h2>Genres &amp; eras</h2><a class="more" href="${uHref('/explore')}${qs}">Explore</a></div>
          ${ins.genres?.length ? html`<div>${ins.genres.slice(0, 8).map((g) => html`
            <a class="bar-row" href="${uHref(`/tag/${encodeURIComponent(g.name)}`)}${qs}">
              <div class="top-line"><span class="name">${g.name}</span><span class="meta">${plural(g.plays, 'play')}</span></div>
              <div class="bar"><i style="width:${(100 * g.plays / maxG).toFixed(1)}%"></i></div>
            </a>`)}</div>` : empty('No genre data yet')}
          ${ins.average_year ? html`<div class="facts" style="margin-top:14px">
            <div class="fact"><div class="k">Average release year</div><div class="v">${ins.average_year}</div></div>
            ${ins.oldest_album ? html`<div class="fact"><div class="k">Oldest album</div><div class="v" style="font-size:13.5px"><a href="${uHref(`/album/${ins.oldest_album.id}`)}">${ins.oldest_album.title}</a> <span class="faint small">${ins.oldest_album.year}</span></div></div>` : ''}
            ${ins.newest_album ? html`<div class="fact"><div class="k">Newest album</div><div class="v" style="font-size:13.5px"><a href="${uHref(`/album/${ins.newest_album.id}`)}">${ins.newest_album.title}</a> <span class="faint small">${ins.newest_album.year}</span></div></div>` : ''}
          </div>` : ''}
        </section>
        <section class="card">
          <div class="section-head"><h2>Discoveries &amp; comebacks</h2><a class="more" href="${uHref('/discoveries')}${qs}">More</a></div>
          <div class="share" style="margin-bottom:14px">
            <div class="row"><span class="big">${pct(disc.discovery_rate || 0, 1)}</span><span class="muted small">of listens to newly discovered artists (${plural(disc.count_artists || 0, 'new artist')})</span></div>
            <div class="progress"><i style="width:${Math.min(100, (disc.discovery_rate || 0) * 100).toFixed(1)}%"></i></div>
          </div>
          ${disc.new_artists?.length ? html`<div class="faint small" style="margin-bottom:8px;font-weight:600">Top new artists</div>
            <div class="collab-strip" style="margin-bottom:14px">${disc.new_artists.slice(0, 6).map((a) => html`
              <a class="collab-chip" href="${uHref(`/artist/${a.id}`)}"><img src="${img.artist(a.id)}" loading="lazy" alt=""><div><div class="n">${a.name}</div><div class="s">${plural(a.plays, 'play')}</div></div></a>`)}</div>` : ''}
          ${disc.comebacks?.length ? html`<div class="faint small" style="margin-bottom:8px;font-weight:600">Biggest comebacks</div>
            <div class="collab-strip">${disc.comebacks.slice(0, 4).map((a) => html`
              <a class="collab-chip" href="${uHref(`/artist/${a.id}`)}"><img src="${img.artist(a.id)}" loading="lazy" alt=""><div><div class="n">${a.name}</div><div class="s">back after ${plural(a.gap_days, 'day')}</div></div></a>`)}</div>` : ''}
        </section>
      </div>

      ${hl.milestones?.length ? html`
      <section class="section">
        <div class="section-head"><h2>Milestones reached</h2><span class="faint small">${plural(hl.milestones.length, 'milestone')}</span></div>
        <div class="milestones">${hl.milestones.map((m) => html`
          <div class="mrow">
            <div class="num">#${fmt(m.number)}</div>
            <a href="${uHref(m.listen.album_id ? `/album/${m.listen.album_id}` : `/track/${m.listen.track_id}`)}"><img src="${img.listen(m.listen)}" loading="lazy" alt=""></a>
            <div style="min-width:0"><div class="t"><a href="${uHref(`/track/${m.listen.track_id}`)}">${m.listen.track}</a></div><div class="a">${artistLinks(m.listen)}${m.listen.album ? html` · <a href="${uHref(`/album/${m.listen.album_id}`)}">${m.listen.album}</a>` : ''}</div></div>
            <div class="dt">${fmtDate(m.listen.listened_at)}</div>
          </div>`)}</div>
      </section>` : ''}
    `}`.s;

  $$('[data-rep-period]', view).forEach((b) => b.addEventListener('click', () => {
    navigate(repHref(b.dataset.repPeriod, ''));
  }));
  const colBtn = $('#rep-collage', view);
  colBtn && colBtn.addEventListener('click', () => openCollageModal(pq.toString(), r.label));
  const cardBtn = $('#rep-card', view);
  cardBtn && cardBtn.addEventListener('click', () => openReportCardModal(rep));
}

async function pageBadges(view, q) {
  const user = VIEW_USER || ME?.username;
  const isPublic = VIEW_USER ? !!ME?.viewing?.public : !!ME?.public;
  const origin = location.origin;

  if (!user || !isPublic) {
    view.innerHTML = html`
      <div class="page-head">
        <div>
          <h1 class="page-title">Badges &amp; signatures</h1>
          <div class="page-sub">Live SVG and PNG widgets for forum signatures, GitHub READMEs, and websites</div>
        </div>
      </div>
      <div class="card">
        <h3>Public profile required</h3>
        <p class="muted" style="margin:8px 0 16px">Embeddable badges and album collages are only served for public profiles so private diaries never leak data.</p>
        ${canEdit() ? html`<div class="row wrap"><button class="primary" id="make-pub">Make my profile public</button><a class="btn" href="/settings">Open Settings</a></div>` : ''}
      </div>`.s;
    const mp = $('#make-pub', view);
    mp && mp.addEventListener('click', async () => {
      mp.disabled = true;
      try {
        await api('/api/settings', { method: 'PUT', body: { public: '1' } });
        await refreshMe();
        toast('Profile is now public');
        render();
      } catch (err) {
        toast(err.message, true);
        mp.disabled = false;
      }
    });
    return;
  }

  const state = {
    kind: q.get('kind') || 'now-playing',
    ext: q.get('ext') || 'svg',
    theme: q.get('theme') || 'dark',
    accent: q.get('accent') || '',
    border: q.get('border') !== '0',
    width: q.get('width') || '440',
    limit: q.get('limit') || '5',
    type: q.get('type') || 'artists',
    period: q.get('period') || '7d',
    mode: q.get('mode') || 'now',
    grid: q.get('grid') || '3x3',
    titles: q.get('titles') !== '0',
    plays: q.get('plays') === '1',
    checker: false,
  };
  if (!['now-playing', 'recent', 'top', 'stats', 'pill', 'collage'].includes(state.kind)) state.kind = 'now-playing';

  const kinds = [
    ['now-playing', 'Now playing'],
    ['recent', 'Recent tracks'],
    ['top', 'Top charts'],
    ['stats', 'Stats card'],
    ['pill', 'Micro pill'],
    ['collage', 'Album collage'],
  ];
  const presets = [
    ['', '#ff6f4e', 'Default'],
    ['4fd1b2', '#4fd1b2', 'Mint'],
    ['6b9eff', '#6b9eff', 'Blue'],
    ['c084fc', '#c084fc', 'Violet'],
    ['f59e0b', '#f59e0b', 'Amber'],
    ['ff4f7b', '#ff4f7b', 'Rose'],
  ];
  const periods = [
    ['7d', 'Last 7 days'],
    ['30d', 'Last 30 days'],
    ['90d', 'Last 90 days'],
    ['365d', 'Last 365 days'],
    ['week', 'This week'],
    ['month', 'This month'],
    ['year', 'This year'],
    ['all', 'All time'],
  ];

  const profileURL = `${origin}/u/${encodeURIComponent(user)}`;
  const buildPath = (st = state) => {
    const ext = st.ext === 'jpg' && st.kind !== 'collage' ? 'png' : st.ext;
    const p = new URLSearchParams();
    if (st.kind !== 'collage') {
      if (st.theme && st.theme !== 'dark') p.set('theme', st.theme);
      if (st.accent && /^[0-9a-fA-F]{6}$/.test(st.accent)) p.set('accent', st.accent.toLowerCase());
      if (!st.border && st.kind !== 'pill') p.set('border', '0');
      if (st.kind !== 'pill' && st.width && st.width !== '440') p.set('width', st.width);
    }
    if (st.kind === 'recent' && st.limit !== '5') p.set('limit', st.limit);
    if (st.kind === 'top') {
      if (st.type !== 'artists') p.set('type', st.type);
      if (st.period !== '7d') p.set('period', st.period);
      if (st.limit !== '5') p.set('limit', st.limit);
    }
    if (st.kind === 'stats' && st.period !== 'all') p.set('period', st.period);
    if (st.kind === 'pill') {
      if (st.mode !== 'now') p.set('mode', st.mode);
      if (st.mode !== 'now') {
        const defP = st.mode === 'scrobbles' ? 'all' : '7d';
        if (st.period !== defP) p.set('period', st.period);
      }
    }
    if (st.kind === 'collage') {
      if (st.grid !== '3x3') p.set('grid', st.grid);
      if (st.period !== '7d') p.set('period', st.period);
      if (!st.titles) p.set('titles', '0');
      if (st.plays) p.set('plays', '1');
    }
    const qs = p.toString();
    return `/u/${encodeURIComponent(user)}/badge/${st.kind}.${ext}${qs ? '?' + qs : ''}`;
  };

  const renderBuilder = () => {
    if (state.ext === 'jpg' && state.kind !== 'collage') state.ext = 'png';
    const relURL = buildPath();
    const fullURL = origin + relURL;
    const alt = `${user}'s musicdiary`;
    const md = `[![${alt}](${fullURL})](${profileURL})`;
    const bb = `[url=${profileURL}][img]${fullURL}[/img][/url]`;
    const htmlCode = `<a href="${profileURL}"><img src="${fullURL}" alt="${alt}"></a>`;
    const isCollage = state.kind === 'collage';
    const isPill = state.kind === 'pill';

    view.innerHTML = html`
      <div class="page-head">
        <div>
          <h1 class="page-title">Badges &amp; signatures</h1>
          <div class="page-sub">Live embeddable images for <b>@${user}</b> · SVG for GitHub &amp; web, PNG/JPEG for forums &amp; BBCode</div>
        </div>
        <a class="btn small" href="${uHref('/reports')}">Listening reports</a>
      </div>

      <div class="tabs" id="b-kinds">
        ${kinds.map(([k, label]) => html`<a href="#" data-kind="${k}" class="${k === state.kind ? 'on' : ''}">${label}</a>`)}
      </div>

      <div class="badge-layout">
        <div class="card badge-controls">
          <div>
            <div class="faint small" style="margin-bottom:6px;font-weight:600">Format</div>
            <div class="seg" id="b-ext">
              <button data-ext="svg" class="${state.ext === 'svg' ? 'on' : ''}">SVG</button>
              <button data-ext="png" class="${state.ext === 'png' ? 'on' : ''}">PNG</button>
              ${isCollage ? html`<button data-ext="jpg" class="${state.ext === 'jpg' ? 'on' : ''}">JPEG</button>` : ''}
            </div>
          </div>

          ${!isCollage ? html`
          <div>
            <div class="faint small" style="margin-bottom:6px;font-weight:600">Theme</div>
            <div class="seg" id="b-theme">
              <button data-theme="dark" class="${state.theme === 'dark' ? 'on' : ''}">Dark</button>
              <button data-theme="light" class="${state.theme === 'light' ? 'on' : ''}">Light</button>
              <button data-theme="transparent" class="${state.theme === 'transparent' ? 'on' : ''}">Transparent</button>
            </div>
          </div>
          <div>
            <div class="faint small" style="margin-bottom:6px;font-weight:600">Accent</div>
            <div class="swatches">
              ${presets.map(([hex, css, name]) => html`<button type="button" class="swatch ${state.accent.toLowerCase() === hex ? 'on' : ''}" data-acc="${hex}" style="background:${css}" title="${name}"></button>`)}
              <input type="text" id="b-acc-hex" value="${state.accent}" placeholder="hex" maxlength="6" style="width:76px;padding:4px 8px;font:12px var(--mono)">
            </div>
          </div>` : ''}

          ${state.kind === 'top' ? html`
          <label class="field">Chart
            <select id="b-type">
              ${[['artists', 'Top artists'], ['albums', 'Top albums'], ['tracks', 'Top tracks']].map(([v, l]) => html`<option value="${v}" ${state.type === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>` : ''}

          ${isPill ? html`
          <label class="field">Content
            <select id="b-mode">
              ${[['now', 'Now playing / Last played'], ['scrobbles', 'Scrobble count'], ['top-artist', 'Top artist'], ['top-album', 'Top album']].map(([v, l]) => html`<option value="${v}" ${state.mode === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>` : ''}

          ${(state.kind === 'top' || state.kind === 'stats' || isCollage || (isPill && state.mode !== 'now')) ? html`
          <label class="field">Period
            <select id="b-period">
              ${periods.map(([v, l]) => html`<option value="${v}" ${state.period === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>` : ''}

          ${(state.kind === 'recent' || state.kind === 'top') ? html`
          <label class="field">Rows
            <select id="b-limit">
              ${['3', '5', '8', '10'].map((n) => html`<option value="${n}" ${state.limit === n ? raw('selected') : ''}>${n} items</option>`)}
            </select>
          </label>` : ''}

          ${isCollage ? html`
          <label class="field">Grid
            <select id="b-grid">
              ${[['3x3', '3×3 square (9 albums)'], ['4x4', '4×4 square (16 albums)'], ['5x5', '5×5 square (25 albums)'], ['5x1', '5×1 signature banner'], ['4x2', '4×2 wide banner']].map(([v, l]) => html`<option value="${v}" ${state.grid === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>
          <label class="check"><input type="checkbox" id="b-titles" ${state.titles ? raw('checked') : ''}> Show titles &amp; artists</label>
          <label class="check"><input type="checkbox" id="b-plays" ${state.plays ? raw('checked') : ''}> Show play counts</label>` : ''}

          ${(!isCollage && !isPill) ? html`
          <label class="field">Width
            <select id="b-width">
              ${[['360', 'Compact (360px)'], ['440', 'Standard (440px)'], ['540', 'Wide (540px)']].map(([v, l]) => html`<option value="${v}" ${state.width === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>
          <label class="check"><input type="checkbox" id="b-border" ${state.border ? raw('checked') : ''}> Show border</label>` : ''}
        </div>

        <div>
          <div class="badge-stage ${state.checker || state.theme === 'transparent' ? 'checker' : ''}" id="b-stage">
            <img src="${relURL}" alt="${alt}" id="b-preview">
            <div class="row wrap">
              <a class="btn small" href="${relURL}" target="_blank" rel="noopener">Open image ↗</a>
              <a class="btn small" href="${relURL}" download="musicdiary-${state.kind}.${state.ext}">Download</a>
              <label class="check small"><input type="checkbox" id="b-checker" ${state.checker || state.theme === 'transparent' ? raw('checked') : ''}> Checkerboard</label>
            </div>
          </div>

          <div class="card" style="margin-top:16px">
            <h3>Embed codes</h3>
            <div class="snippet-list">
              ${[
                ['Markdown (GitHub README)', md],
                ['BBCode (forum signatures)', bb],
                ['HTML', htmlCode],
                ['Direct image URL', fullURL],
              ].map(([lbl, code]) => html`
                <div class="snippet">
                  <span class="faint small">${lbl}</span>
                  <div class="row"><code>${code}</code><button type="button" class="icon-btn" data-copy="${code}" title="Copy">${raw(icons.copy)}</button></div>
                </div>`)}
            </div>
          </div>
        </div>
      </div>

      <section class="section">
        <div class="section-head"><h2>Presets</h2><span class="faint small">Click any preview to customize</span></div>
        <div class="badge-gallery">
          ${[
            ['Now playing card', 'Live track or last scrobble', { kind: 'now-playing', ext: 'svg', theme: 'dark', border: true, width: '440' }],
            ['Recent tracks', 'Last 5 scrobbles', { kind: 'recent', ext: 'svg', theme: 'dark', border: true, width: '440', limit: '5' }],
            ['Top artists (7d)', 'Weekly chart bars', { kind: 'top', ext: 'svg', theme: 'dark', border: true, width: '440', type: 'artists', period: '7d', limit: '5' }],
            ['All-time stats', 'Profile summary card', { kind: 'stats', ext: 'svg', theme: 'dark', border: true, width: '440', period: 'all' }],
            ['Now playing pill', 'Compact README badge', { kind: 'pill', ext: 'svg', theme: 'dark', mode: 'now' }],
            ['5×1 signature strip', 'Forum banner collage (PNG)', { kind: 'collage', ext: 'png', grid: '5x1', period: '7d', titles: true, plays: false }],
          ].map(([t, s, cfg], idx) => html`
            <button type="button" class="bgal-item" data-preset="${idx}">
              <div><div class="t">${t}</div><div class="s">${s}</div></div>
              <img src="${buildPath(cfg)}" loading="lazy" alt="${t}">
            </button>`)}
        </div>
      </section>`.s;

    const presetConfigs = [
      { kind: 'now-playing', ext: 'svg', theme: 'dark', accent: '', border: true, width: '440' },
      { kind: 'recent', ext: 'svg', theme: 'dark', accent: '', border: true, width: '440', limit: '5' },
      { kind: 'top', ext: 'svg', theme: 'dark', accent: '', border: true, width: '440', type: 'artists', period: '7d', limit: '5' },
      { kind: 'stats', ext: 'svg', theme: 'dark', accent: '', border: true, width: '440', period: 'all' },
      { kind: 'pill', ext: 'svg', theme: 'dark', accent: '', mode: 'now' },
      { kind: 'collage', ext: 'png', grid: '5x1', period: '7d', titles: true, plays: false },
    ];

    $$('#b-kinds a', view).forEach((a) => a.addEventListener('click', (e) => {
      e.preventDefault();
      state.kind = a.dataset.kind;
      if (state.kind === 'stats' && !q.get('period')) state.period = 'all';
      if (state.kind === 'collage' && state.ext === 'svg') state.ext = 'png';
      renderBuilder();
    }));
    $$('#b-ext button', view).forEach((b) => b.addEventListener('click', () => { state.ext = b.dataset.ext; renderBuilder(); }));
    $$('#b-theme button', view).forEach((b) => b.addEventListener('click', () => { state.theme = b.dataset.theme; renderBuilder(); }));
    $$('.swatch', view).forEach((b) => b.addEventListener('click', () => { state.accent = b.dataset.acc; renderBuilder(); }));
    const accIn = $('#b-acc-hex', view);
    accIn && accIn.addEventListener('change', () => {
      const v = accIn.value.replace(/^#/, '').trim();
      state.accent = /^[0-9a-fA-F]{6}$/.test(v) ? v.toLowerCase() : '';
      renderBuilder();
    });
    const bindSel = (id, key) => { const el = $(id, view); el && el.addEventListener('change', () => { state[key] = el.value; renderBuilder(); }); };
    bindSel('#b-type', 'type');
    bindSel('#b-mode', 'mode');
    bindSel('#b-period', 'period');
    bindSel('#b-limit', 'limit');
    bindSel('#b-grid', 'grid');
    bindSel('#b-width', 'width');
    const bindChk = (id, key) => { const el = $(id, view); el && el.addEventListener('change', () => { state[key] = el.checked; renderBuilder(); }); };
    bindChk('#b-titles', 'titles');
    bindChk('#b-plays', 'plays');
    bindChk('#b-border', 'border');
    const chk = $('#b-checker', view);
    chk && chk.addEventListener('change', () => {
      state.checker = chk.checked;
      $('#b-stage', view).classList.toggle('checker', chk.checked);
    });
    $$('[data-copy]', view).forEach((b) => b.addEventListener('click', async () => {
      if (await copyText(b.dataset.copy)) toast('Copied');
      else toast('Copy failed — select and copy manually', true);
    }));
    $$('[data-preset]', view).forEach((b) => b.addEventListener('click', () => {
      Object.assign(state, presetConfigs[Number(b.dataset.preset)]);
      renderBuilder();
      window.scrollTo({ top: 0, behavior: 'smooth' });
    }));
  };

  renderBuilder();
}

async function pageLoved(view) {
  const limit = 50;
  const first = await dapi(`/api/loved?limit=${limit}`);
  const row = (t) => html`<div class="lrow">
    <a href="${uHref(`/track/${t.id}`)}"><img src="${t.album_id ? img.album(t.album_id) : img.artist(t.artist_id)}" loading="lazy" alt=""></a>
    <div style="min-width:0"><div class="t"><a href="${uHref(`/track/${t.id}`)}">${t.title}</a></div><div class="a">${artistLinks(t)}</div></div>
    <div class="al">${t.album ? html`<a href="${uHref(`/album/${t.album_id}`)}">${t.album}</a>` : ''}</div>
    <div class="time">${plural(t.plays, 'play')}<br>${fmtDate(t.loved_at)}</div>
    <div class="acts">${canEdit() ? loveBtn(t.id, true) : html`<span class="love on icon-btn">${raw(icons.heart)}</span>`}</div>
  </div>`;
  view.innerHTML = html`<div class="page-head"><div><h1 class="page-title">Loved tracks</h1><div class="page-sub">${plural(first.total, 'track')}</div></div></div>
    <div id="loved">${first.tracks.length ? first.tracks.map(row) : empty('No loved tracks', 'Use the heart button next to a track.')}</div>
    ${first.total > limit ? html`<div style="text-align:center;margin-top:20px"><button class="btn" id="more">Show more</button></div>` : ''}`.s;
  let offset = limit;
  const more = $('#more', view);
  more && more.addEventListener('click', async () => {
    const next = await dapi(`/api/loved?limit=${limit}&offset=${offset}`);
    $('#loved', view).insertAdjacentHTML('beforeend', next.tracks.map((t) => row(t).s).join(''));
    offset += limit;
    if (offset >= first.total) more.remove();
  });
}

async function pageImport(view) {
  const [settings, jobs] = await Promise.all([api('/api/settings'), api('/api/imports')]);
  const hasLfm = !!settings.lastfm_configured;
  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">Import</h1><div class="page-sub">Listens already in the diary are skipped, so running an import twice is harmless.</div></div></div>
    <div class="grid-3">
      <form class="card" id="f-lfm">
        <div class="src-head"><div class="src-logo lfm">fm</div><div><h3>Last.fm</h3><div class="faint small">Scrobbles and loved tracks</div></div></div>
        ${hasLfm ? '' : html`<div class="notice" style="margin-bottom:14px">Needs a Last.fm API key${settings.is_admin ? html`, see <a href="/settings">Settings</a>` : ' configured by an admin'}.</div>`}
        <label class="field">Last.fm username<input type="text" name="user" required value="${store.get('md-lfm-user', '')}"></label>
        <div class="row wrap" style="margin:14px 0">
          <label class="check"><input type="checkbox" name="listens" checked> Scrobbles</label>
          <label class="check"><input type="checkbox" name="loved" checked> Loved tracks</label>
          <label class="check"><input type="checkbox" name="incremental"> Only new</label>
        </div>
        <button class="primary" ${hasLfm ? '' : raw('disabled')}>Start import</button>
      </form>
      <form class="card" id="f-lb">
        <div class="src-head"><div class="src-logo lb">LB</div><div><h3>ListenBrainz</h3><div class="faint small">Listens and loved tracks</div></div></div>
        <label class="field">ListenBrainz username<input type="text" name="user" required value="${store.get('md-lb-user', '')}"></label>
        <label class="field" style="margin-top:10px">User token <span class="hint">optional, raises rate limits</span><input type="password" name="token" autocomplete="off"></label>
        <div class="row wrap" style="margin:14px 0">
          <label class="check"><input type="checkbox" name="listens" checked> Listens</label>
          <label class="check"><input type="checkbox" name="loved" checked> Loved</label>
          <label class="check"><input type="checkbox" name="incremental"> Only new</label>
        </div>
        <button class="primary">Start import</button>
      </form>
      <div class="card">
        <div class="src-head"><div class="src-logo file">file</div><div><h3>Export file</h3><div class="faint small">ZIP, JSON, JSONL, CSV, .scrobbler.log</div></div></div>
        <label class="drop" id="drop"><input type="file" id="file" hidden>
          <div><b>Drop a file here</b> or click to choose one</div>
          <div class="hint" style="margin-top:6px">ListenBrainz export ZIP, Last.fm CSV (lastfm.ghan.nl / benjaminbenben), Rockbox scrobbler log</div>
        </label>
      </div>
    </div>
    <section class="section card"><div class="section-head"><h2>Import jobs</h2></div><div id="jobs"></div></section>`.s;
  const renderJobs = (list) => {
    $('#jobs', view).innerHTML = list.length ? html`<table class="jobs"><thead><tr><th>Source</th><th>Status</th><th>Imported</th><th>Duplicates</th><th>Loved</th><th>Started</th><th></th></tr></thead><tbody>
      ${list.map((j) => {
      let p = {}; try { p = JSON.parse(j.params || '{}'); } catch { }
      return html`<tr><td><b>${j.kind}</b><div class="faint small">${p.user || p.file || ''}</div></td>
        <td><span class="status ${j.status}">${j.status}</span><div class="faint small">${j.message}</div></td>
        <td>${fmt(j.imported)}</td><td>${fmt(j.skipped)}</td><td>${fmt(j.loved)}</td><td class="faint">${ago(j.started_at)}</td>
        <td>${j.status === 'running' ? html`<button class="danger small" data-cancel="${j.id}">Cancel</button>` : ''}</td></tr>`;
    })}</tbody></table>` : empty('No imports yet').s;
    $$('[data-cancel]', view).forEach((b) => b.addEventListener('click', () => api(`/api/imports/${b.dataset.cancel}`, { method: 'DELETE' })));
  };
  renderJobs(jobs.jobs);
  let timer = null;
  const poll = async () => {
    try {
      const j = await api('/api/imports');
      renderJobs(j.jobs);
      if (j.jobs.some((x) => x.status === 'running')) timer = setTimeout(poll, 1500);
      else { timer = null; refreshMe(); }
    } catch { timer = null; }
  };
  if (jobs.jobs.some((x) => x.status === 'running')) poll();
  currentCleanup = () => timer && clearTimeout(timer);
  const submit = (form, path, key) => form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = new FormData(form);
    store.set(key, f.get('user'));
    try {
      await api(path, { method: 'POST', body: { user: f.get('user'), token: f.get('token') || '', listens: !!f.get('listens'), loved: !!f.get('loved'), incremental: !!f.get('incremental') } });
      toast('Import started');
      if (!timer) poll();
    } catch (err) { toast(err.message, true); }
  });
  submit($('#f-lfm', view), '/api/imports/lastfm', 'md-lfm-user');
  submit($('#f-lb', view), '/api/imports/listenbrainz', 'md-lb-user');
  const drop = $('#drop', view), input = $('#file', view);
  const upload = async (file) => {
    if (!file) return;
    const fd = new FormData(); fd.append('file', file);
    drop.classList.add('over');
    toast(`Uploading ${file.name}…`);
    try { await api('/api/imports/file', { method: 'POST', body: fd }); toast('Import started'); if (!timer) poll(); }
    catch (err) { toast(err.message, true); }
    drop.classList.remove('over');
  };
  input.addEventListener('change', () => upload(input.files[0]));
  drop.addEventListener('dragover', (e) => { e.preventDefault(); drop.classList.add('over'); });
  drop.addEventListener('dragleave', () => drop.classList.remove('over'));
  drop.addEventListener('drop', (e) => { e.preventDefault(); drop.classList.remove('over'); upload(e.dataTransfer.files[0]); });
}

async function pageSettings(view) {
  const reqs = [api('/api/settings'), api('/api/tokens'), api('/api/relay')];
  if (ME?.is_admin) reqs.push(api('/api/enrich'), api('/api/users'));
  const [s, tokens, rel, enr, usersRes] = await Promise.all(reqs);
  const origin = location.origin;
  let zones = [];
  try { zones = Intl.supportedValuesOf('timeZone'); } catch { }
  const c = enr?.counts;
  const pubURL = `${origin}/u/${encodeURIComponent(s.username || ME.username)}`;
  const usersList = usersRes?.users || [];

  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">Settings</h1></div></div>
    <div class="grid-2">
      <form class="card" id="f-general" style="display:flex;flex-direction:column;gap:14px">
        <h3>General</h3>
        <label class="field">Username <span class="hint">used in profile &amp; ListenBrainz API URLs</span><input type="text" name="username" value="${s.username || ME.username}"></label>
        <label class="field">Time zone <span class="hint">for days, weeks and the listening clock</span><input type="text" name="timezone" list="tz" value="${s.timezone || ME.timezone}" placeholder="Europe/Berlin"></label>
        <datalist id="tz">${zones.map((z) => html`<option value="${z}">`)}</datalist>
        <label class="check"><input type="checkbox" name="public" ${s.public === '1' ? raw('checked') : ''}> Public: anyone with your public link can view your diary without logging in</label>
        ${s.public === '1' ? html`<div class="row wrap"><span class="faint small">Public link:</span><code>${pubURL}</code><button type="button" class="icon-btn" data-copy="${pubURL}" title="Copy">${raw(icons.copy)}</button><a class="btn small" href="/badges">Badges &amp; signatures</a></div>` : ''}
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
          <thead><tr><th>User</th><th>Role</th><th>Scrobbles</th><th>Created</th><th></th></tr></thead>
          <tbody>
            ${usersList.map((u) => {
              const isSelf = u.username.toLowerCase() === (s.username || ME.username).toLowerCase();
              return html`<tr>
                <td>
                  <b>${u.username}</b>${isSelf ? html`<span class="badge">you</span>` : ''}${u.public ? html`<span class="badge pub">public</span>` : ''}
                  ${u.public ? html`<div class="faint small"><a href="/u/${encodeURIComponent(u.username)}">/u/${u.username}</a></div>` : ''}
                </td>
                <td>${u.is_admin ? html`<span class="badge admin" style="margin-left:0">admin</span>` : html`<span class="faint">user</span>`}</td>
                <td>${fmt(u.listens)}</td>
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
    <div class="grid-2 section">
      <form class="card" id="f-meta" style="display:flex;flex-direction:column;gap:14px">
        <h3>Metadata &amp; artwork <span class="badge admin">server</span></h3>
        <div class="muted small">Artist and album data comes from MusicBrainz, artwork from the Cover Art Archive, fanart.tv and Deezer, biographies from Wikipedia. Shared across all users.</div>
        <label class="field">Wikipedia language <span class="hint">for artist biographies (falls back to English)</span><input type="text" name="wiki_lang" value="${s.wiki_lang || 'en'}" maxlength="8"></label>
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
    <section class="section card" id="scrobbling">
      <div class="row"><h3>Scrobbling (ListenBrainz API)</h3><span class="spacer"></span><button class="btn small" id="new-token">New token</button></div>
      <p class="muted">Works with any client that can submit to a custom ListenBrainz server (Navidrome, Jellyfin, Pano Scrobbler, Web Scrobbler, multi-scrobbler, mpdscribble). Use this URL and one of the tokens below.</p>
      <div class="row wrap"><code id="lb-url">${origin}/</code><button class="icon-btn" data-copy="${origin}/" title="Copy">${raw(icons.copy)}</button><span class="faint small">(some clients want <code>${origin}/1/</code> or <code>${origin}</code>)</span></div>
      <div style="margin-top:16px">${tokens.tokens.map((t) => html`<div class="token-row"><div style="min-width:0;flex:1"><b>${t.name}</b><div><code>${t.token}</code></div><div class="faint small">created ${fmtDate(t.created_at)}${t.last_used ? ' · last used ' + ago(t.last_used) : ' · never used'}</div></div><button class="icon-btn" data-copy="${t.token}" title="Copy">${raw(icons.copy)}</button><button class="danger small" data-revoke="${t.token}">Revoke</button></div>`)}</div>
      <details style="margin-top:16px"><summary class="muted" style="cursor:pointer">API examples</summary>
<pre class="code" style="margin-top:12px"># submit a listen (ListenBrainz format)
curl -X POST ${origin}/1/submit-listens \\
  -H "Authorization: Token YOUR_TOKEN" -H "Content-Type: application/json" \\
  -d '{"listen_type":"single","payload":[{"listened_at":${Math.floor(Date.now() / 1000)},
       "track_metadata":{"artist_name":"Radiohead","track_name":"Reckoner","release_name":"In Rainbows"}}]}'

# or the native API
curl -X POST ${origin}/api/listens -H "Authorization: Token YOUR_TOKEN" \\
  -d '{"artist":"Radiohead","track":"Reckoner","album":"In Rainbows"}'

# stats
curl "${origin}/api/stats/top/artists?period=month&limit=10" -H "Authorization: Token YOUR_TOKEN"</pre></details>
    </section>
    <form class="section card" id="f-relay" style="display:flex;flex-direction:column;gap:14px">
      <h3>Relay to ListenBrainz</h3>
      <div class="muted small">Forwards every scrobble and now-playing update your account receives to ListenBrainz (or another ListenBrainz compatible server). Imports are not relayed. Listens that cannot be delivered are kept and retried.</div>
      <label class="check"><input type="checkbox" name="relay_enabled" ${s.relay_enabled === '1' ? raw('checked') : ''}> Relay scrobbles</label>
      <label class="field">User token <span class="hint">from <a href="https://listenbrainz.org/settings/" target="_blank" rel="noopener">your ListenBrainz settings</a></span><input type="password" name="relay_token" value="${s.relay_token}" autocomplete="off"></label>
      <label class="field">Server <span class="hint">leave empty for listenbrainz.org</span><input type="text" name="relay_url" value="${s.relay_url}" placeholder="https://api.listenbrainz.org" autocomplete="off"></label>
      <div class="faint small">${rel.enabled ? html`${fmt(rel.pending)} waiting${rel.last_sent ? html` · last delivery ${ago(rel.last_sent)}` : ''}${rel.error ? html`<br>Last error: ${rel.error}` : ''}` : (rel.pending ? html`Disabled, ${fmt(rel.pending)} listens waiting` : 'Disabled')}</div>
      <div class="row wrap"><button class="primary">Save</button><button type="button" class="btn" id="relay-test">Test token</button>${rel.pending ? html`<button type="button" class="ghost" id="relay-retry">Retry now</button><button type="button" class="danger" id="relay-clear">Discard queue</button>` : ''}</div>
    </form>
    <section class="section card">
      <h3>Export &amp; backup</h3>
      <p class="muted small" style="margin:6px 0 14px">Download your entire listening history (${plural(ME.listens, 'scrobble')}). JSONL files use ListenBrainz format and can be re-imported directly.</p>
      <div class="row wrap">
        <a class="btn" href="/api/export?format=jsonl">Download JSONL (ListenBrainz)</a>
        <a class="btn" href="/api/export?format=csv">Download CSV</a>
      </div>
    </section>`.s;
  const save = async (body) => {
    try { await api('/api/settings', { method: 'PUT', body }); toast('Saved'); await refreshMe(); return true; }
    catch (err) { toast(err.message, true); return false; }
  };
  $('#f-general', view).addEventListener('submit', async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    if (await save({ username: f.get('username'), timezone: f.get('timezone'), public: f.get('public') ? '1' : '0' })) render();
  });
  const fMeta = $('#f-meta', view);
  fMeta && fMeta.addEventListener('submit', (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    save({ wiki_lang: f.get('wiki_lang'), fanart_key: f.get('fanart_key'), lastfm_key: f.get('lastfm_key'), enrich_disabled: f.get('enrich') ? '0' : '1' });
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
    if (!confirm(`Delete user "${b.dataset.userName}" and all of their listens? This cannot be undone.`)) return;
    try {
      await api(`/api/users/${b.dataset.userDel}`, { method: 'DELETE' });
      toast(`Deleted ${b.dataset.userName}`);
      await refreshMe();
      render();
    } catch (err) { toast(err.message, true); }
  }));
  $('#f-relay', view).addEventListener('submit', async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    await save({ relay_enabled: f.get('relay_enabled') ? '1' : '0', relay_token: f.get('relay_token'), relay_url: f.get('relay_url') }); render();
  });
  $('#relay-test', view).addEventListener('click', async () => {
    const f = new FormData($('#f-relay', view));
    try { const r = await api('/api/relay/test', { method: 'POST', body: { token: f.get('relay_token'), url: f.get('relay_url') } }); toast(`Token valid for ${r.user_name}`); }
    catch (err) { toast(err.message, true); }
  });
  const rr = $('#relay-retry', view);
  rr && rr.addEventListener('click', async () => { await api('/api/relay/retry', { method: 'POST' }); toast('Retrying'); setTimeout(render, 2000); });
  const rc = $('#relay-clear', view);
  rc && rc.addEventListener('click', async () => { if (confirm('Discard all listens waiting to be relayed?')) { await api('/api/relay/queue', { method: 'DELETE' }); render(); } });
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
  $('#new-token', view).addEventListener('click', async () => {
    const name = prompt('Name for the new token (e.g. the client using it):', 'navidrome');
    if (!name) return;
    await api('/api/tokens', { method: 'POST', body: { name } });
    render();
  });
  $$('[data-revoke]', view).forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('Revoke this token? Clients using it will stop scrobbling.')) return;
    await api(`/api/tokens/${b.dataset.revoke}`, { method: 'DELETE' });
    render();
  }));
  $$('[data-copy]', view).forEach((b) => b.addEventListener('click', async () => {
    const ok = await copyText(b.dataset.copy);
    toast(ok ? 'Copied' : 'Copy failed', !ok);
  }));
}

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

// ---------------------------------------------------------------- now playing
let NP = null;
async function pollNowPlaying() {
  if (!ME || !ME.can_read) { NP = null; renderNowPlaying(); return; }
  try { NP = (await dapi('/api/now-playing')).playing; } catch { NP = null; }
  renderNowPlaying();
}
function renderNowPlaying() {
  const side = $('#side-np');
  const slot = $('#np-slot');
  if (!NP) { side.innerHTML = ''; if (slot) slot.innerHTML = ''; return; }
  const pic = img.listen(NP);
  side.innerHTML = html`<a class="side-np" href="${uHref(`/track/${NP.track_id}`)}"><img src="${pic}" alt=""><div><div class="eq" style="color:var(--accent)"><i></i><i></i><i></i></div><div class="t">${NP.track}</div><div class="faint">${NP.artist}</div></div></a>`.s;
  if (slot) slot.innerHTML = html`<div class="np"><img src="${pic}" alt="">
    <div style="min-width:0;flex:1"><div class="live"><span class="eq"><i></i><i></i><i></i></span> Now playing${NP.client ? ` · ${NP.client}` : ''}</div>
    <div class="title"><a href="${uHref(`/track/${NP.track_id}`)}">${NP.track}</a></div><div class="muted">${artistLinks(NP)}${NP.album ? html` · <a href="${uHref(`/album/${NP.album_id}`)}">${NP.album}</a>` : ''}</div></div>
    ${canEdit() ? loveBtn(NP.track_id, NP.loved) : ''}</div>`.s;
}

// ---------------------------------------------------------------- search
(function setupSearch() {
  const input = $('#search'), box = $('#search-results');
  let sel = -1, items = [];
  const close = () => { box.hidden = true; sel = -1; };
  const run = debounce(async () => {
    if (!ME?.can_read || document.body.classList.contains('no-search')) { close(); return; }
    const qv = input.value.trim();
    if (!qv) { close(); return; }
    let r;
    try { r = await dapi('/api/search?limit=6&q=' + encodeURIComponent(qv)); } catch { return; }
    if (input.value.trim() !== qv) return;
    const sec = (title, list, fn) => list.length ? `<h4>${title}</h4>` + list.map(fn).join('') : '';
    box.innerHTML = (sec('Artists', r.artists, (a) => html`<a class="sr-item artist" href="${uHref(`/artist/${a.id}`)}"><img src="${img.artist(a.id)}" alt=""><div><div>${a.name}</div><div class="meta">${plural(a.plays, 'play')}</div></div></a>`.s)
      + sec('Albums', r.albums, (a) => html`<a class="sr-item" href="${uHref(`/album/${a.id}`)}"><img src="${img.album(a.id)}" alt=""><div><div>${a.title}</div><div class="meta">${a.artist} · ${plural(a.plays, 'play')}</div></div></a>`.s)
      + sec('Tracks', r.tracks, (t) => html`<a class="sr-item" href="${uHref(`/track/${t.id}`)}"><img src="${t.album_id ? img.album(t.album_id) : img.artist(t.artist_id)}" alt=""><div><div>${t.title}</div><div class="meta">${t.artist} · ${plural(t.plays, 'play')}</div></div></a>`.s))
      || '<div class="empty">No matches</div>';
    items = $$('.sr-item', box); sel = -1;
    box.hidden = false;
  }, 160);
  input.addEventListener('input', run);
  input.addEventListener('focus', () => input.value.trim() && run());
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { close(); input.blur(); return; }
    if (box.hidden || !items.length) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
      items.forEach((it, i) => it.classList.toggle('sel', i === sel));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      (items[sel] || items[0]).click();
    }
  });
  document.addEventListener('click', (e) => { if (!e.target.closest('.search')) close(); });
  box.addEventListener('click', (e) => { if (e.target.closest('a')) { close(); input.value = ''; } });
  document.addEventListener('keydown', (e) => {
    if (e.key === '/' && ME?.can_read && !document.body.classList.contains('no-search') && !['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement.tagName)) { e.preventDefault(); input.focus(); }
  });
})();

// ---------------------------------------------------------------- router
let currentCleanup = null;
let renderSeq = 0;
const routes = [
  [/^\/$/, 'overview', (v, q) => pageOverview(v, q)],
  [/^\/listens$/, 'listens', (v, q) => pageListens(v, q)],
  [/^\/charts(?:\/(artists|albums|tracks))?$/, 'charts', (v, q, m) => pageCharts(v, q, m[1] || 'artists')],
  [/^\/discoveries$/, 'discoveries', (v, q) => pageDiscoveries(v, q)],
  [/^\/explore$/, 'explore', (v, q) => pageExplore(v, q)],
  [/^\/reports(?:\/(week|month|year))?$/, 'reports', (v, q, m) => pageReports(v, q, m[1])],
  [/^\/tag\/(.+)$/, 'explore', (v, q, m) => pageTag(v, q, m[1])],
  [/^\/loved$/, 'loved', (v) => pageLoved(v)],
  [/^\/badges$/, 'badges', (v, q) => pageBadges(v, q)],
  [/^\/artist\/(\d+)$/, '', (v, q, m) => pageArtist(v, q, m[1])],
  [/^\/album\/(\d+)$/, '', (v, q, m) => pageAlbum(v, q, m[1])],
  [/^\/track\/(\d+)$/, '', (v, q, m) => pageTrack(v, q, m[1])],
  [/^\/import$/, 'import', (v) => pageImport(v), true],
  [/^\/settings$/, 'settings', (v) => pageSettings(v), true],
  [/^\/login$/, '', (v, q) => pageLogin(v, q)],
];

function updateNavLinks() {
  const map = { overview: '/', listens: '/listens', charts: '/charts/artists', discoveries: '/discoveries', explore: '/explore', reports: '/reports', loved: '/loved', badges: '/badges' };
  const scoped = !!(VIEW_USER && ME?.can_read);
  $$('.nav a[data-nav]').forEach((a) => {
    const base = map[a.dataset.nav];
    if (base) a.setAttribute('href', scoped ? uHref(base) : base);
  });
  const brandHref = ME?.authenticated ? '/' : (scoped ? uHref('/') : '/login');
  $$('.brand').forEach((a) => a.setAttribute('href', brandHref));
}

function updateChrome(path) {
  const authed = !!ME?.authenticated;
  const canRead = !!ME?.can_read;
  const onLogin = !VIEW_USER && path === '/login';
  const minimal = (!authed && !canRead) || onLogin;
  document.body.classList.toggle('no-auth', !authed);
  document.body.classList.toggle('no-read', minimal);
  document.body.classList.toggle('no-search', !canRead || onLogin);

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
  if (url === location.pathname + location.search && !replace) { render(); return; }
  history[replace ? 'replaceState' : 'pushState'](null, '', url);
  render();
  window.scrollTo(0, 0);
}

async function render() {
  const seq = ++renderSeq;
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

  if (LAST_ME_USER !== VIEW_USER) {
    await refreshMe();
    if (seq !== renderSeq) return;
    pollNowPlaying();
  }
  updateChrome(path);
  updateNavLinks();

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
  let route = routes.find(([re]) => re.test(path));
  if (!route || (VIEW_USER && (route[3] || path === '/login'))) {
    $$('.nav a').forEach((a) => a.classList.remove('active'));
    view.innerHTML = empty('Page not found', html`<a href="${ME?.authenticated ? '/' : uHref('/')}">Back to overview</a>`).s;
    document.title = 'Page not found · musicdiary';
    return;
  }
  if (route[3] && ME && !ME.authenticated) {
    navigate('/login?next=' + encodeURIComponent(rawPath), true);
    return;
  }
  $$('.nav a').forEach((a) => a.classList.toggle('active', a.dataset.nav === route[1]));
  const m = path.match(route[0]);
  const loader = setTimeout(() => { if (seq === renderSeq) view.innerHTML = '<div class="loading"><div class="spinner"></div></div>'; }, 120);
  const target = document.createElement('div');
  try {
    // render into a detached node so stale renders never flash
    await route[2](target, q, m);
    if (seq !== renderSeq) return;
    clearTimeout(loader);
    if (VIEW_USER && ME?.viewing) {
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
    hydrateCharts(target);
    renderNowPlaying();
    if (target._afterAttach) target._afterAttach();
    const titleEl = $('.page-title, h1', target);
    const suffix = VIEW_USER && ME?.viewing ? `${ME.viewing.username} · musicdiary` : 'musicdiary';
    document.title = (titleEl ? titleEl.textContent.trim() + ' · ' : '') + suffix;
    if (location.hash) { const el = document.getElementById(location.hash.slice(1)); el && el.scrollIntoView(); }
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
  if (!href.startsWith('/') || href.startsWith('//') || href.startsWith('/img/') || href.startsWith('/api/') || href.startsWith('/1/') || /^\/u\/[^/]+\/badge\//.test(href)) return;
  e.preventDefault();
  navigate(href);
});
window.addEventListener('popstate', render);
$('#menu-btn').addEventListener('click', (e) => { e.stopPropagation(); document.body.classList.toggle('menu-open'); });
document.addEventListener('click', (e) => { if (document.body.classList.contains('menu-open') && !e.target.closest('.side')) document.body.classList.remove('menu-open'); });
$$('.theme-toggle').forEach((b) => b.addEventListener('click', () => {
  const cur = document.documentElement.dataset.theme === 'light' ? 'dark' : 'light';
  document.documentElement.dataset.theme = cur;
  try { localStorage.setItem('md-theme', cur); } catch { }
}));

async function refreshMe() {
  LAST_ME_USER = VIEW_USER;
  ME = await api(VIEW_USER ? '/api/me?user=' + encodeURIComponent(VIEW_USER) : '/api/me');
  const rawPath = location.pathname.replace(/\/+$/, '') || '/';
  const um = rawPath.match(/^\/u\/([^/]+)(\/.*)?$/);
  updateChrome(um ? (um[2] || '/') : rawPath);
}

(async function boot() {
  await render();
  setInterval(() => { if (!document.hidden && ME?.can_read) pollNowPlaying(); }, 30000);
})();
