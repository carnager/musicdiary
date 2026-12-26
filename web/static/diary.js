'use strict';

// Private module pages. Shared UI helpers and routing live in app.js.
function diaryIcon(kind) {
  return html`<span class="diary-icon ${kind}"><svg viewBox="0 0 24 24" aria-hidden="true">
    ${kind === 'movie' ? html`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 4v16M17 4v16M3 9h4m10 0h4M3 15h4m10 0h4"/>`
    : html`<rect x="3" y="6" width="18" height="14" rx="2"/><path d="m8 2 4 4 4-4M7 11h6m-6 4h3"/>`}
  </svg></span>`;
}

const diaryKinds = { track: 'Track', movie: 'Movie', episode: 'Episode' };

function diaryRow(e) {
  return html`<div class="diary-row" data-entry="${e.module}:${e.id}" data-at="${e.at}" ${e.kind === 'track' ? listenData(e.detail, e.title, e.album) : ''}>
    ${entryPick(e.title)}
    ${e.image ? html`<img loading="lazy" src="${e.image}" alt="">` : e.kind === 'track' ? diaryIcon('track') : videoArt('history', e.id, e.kind)}
    <div class="diary-title">
      <b>${e.link ? html`<a href="${e.link}">${e.title}</a>` : e.title}</b>
      <div class="muted small">${diaryKinds[e.kind]}${e.detail ? ' · ' + e.detail : ''}</div>
    </div>
    <time title="${fmtStamp(e.at)} · ${ago(e.at)}">${fmtClock(e.at)}</time>
    <div class="acts">${entryTools(e.title)}</div>
  </div>`;
}

// Both diaries together, one block for each day or every entry on its own row.
// Searching needs the entries, so it always leads to the rows.
function pageDiary(view, q) {
  return q.get('view') === 'list' || q.get('q') || q.get('kind') ? pageEntries(view, q, false) : pageJournal(view, q);
}

function journalViews(q, list) {
  const link = changes => {
    const params = new URLSearchParams(q);
    for (const key of ['view', 'q', 'kind']) params.delete(key);
    if (changes) params.set('view', changes);
    return '/diary' + (params.size ? '?' + params : '');
  };
  return html`<div class="seg" role="group" aria-label="Layout">
    <button data-go="${link('')}" class="${list ? '' : 'on'}" aria-pressed="${String(!list)}">Days</button>
    <button data-go="${link('list')}" class="${list ? 'on' : ''}" aria-pressed="${String(list)}">All entries</button></div>`;
}

const diaryLogs = music => [
  music && hasModule('music') && ['Log a listen', () => openLogListenModal()],
  hasModule('video') && ['Log a watch', () => openVideoForm()],
].filter(Boolean);
const diaryTotals = ({ totals }) => [['track', 'listen'], ['movie', 'movie'], ['episode', 'episode']]
  .filter(([kind]) => kind in totals).map(([kind, name]) => plural(totals[kind], name)).join(' · ');

// Several episodes of one show share a poster.
function journalWatches(watches) {
  const groups = new Map();
  for (const w of watches) {
    const key = w.kind === 'episode' ? 'show ' + w.title : 'watch ' + w.id;
    if (groups.has(key)) groups.get(key).push(w); else groups.set(key, [w]);
  }
  const shown = [...groups.values()].slice(0, 8), hidden = [...groups.values()].slice(8).flat().length;
  return html`<div class="journal-watches">${shown.map(list => {
    const [first] = list, last = list.at(-1);
    const codes = [first, last].map(w => w.detail?.match(/^S\d+E\d+/)?.[0]);
    return html`<div class="journal-watch">${videoArt('history', first.id, first.kind)}
      <div class="diary-title"><b>${first.title}</b>
        ${list.length > 1 ? html`<div class="small">${plural(list.length, 'episode')}${codes[0] && codes[1] && codes[0] !== codes[1] ? ` · ${codes[0]} – ${codes[1]}` : ''}</div><div class="faint small" title="${list.map(w => w.detail).join('\n')}">${fmtClock(first.at)} – ${fmtClock(last.at)}</div>`
          : html`<div class="muted small">${first.detail || 'Movie'}</div><div class="faint small">${fmtClock(first.at)}</div>`}</div></div>`;
  })}${hidden ? html`<button class="ghost small journal-rest" data-day-open>+ ${fmt(hidden)} more</button>` : ''}</div>`;
}

function journalMusic(m) {
  const artists = m.artists.slice(0, 3), others = m.artist_count - artists.length;
  const names = artists.map(a => html`<a href="/artist/${a.id}">${a.name}</a>`);
  if (others) names.push(plural(others, 'other'));
  return html`<div class="journal-music">
    ${m.albums.length ? html`<div class="journal-covers">${m.albums.map(a => html`<a href="/album/${a.id}" title="${a.name} · ${plural(a.listens, 'listen')}"><img loading="lazy" src="/img/album/${a.id}" alt="${a.name}"></a>`)}</div>` : ''}
    <div><b>${plural(m.listens, 'listen')}</b> <span class="muted">${names.map((n, i) => html`${i ? i === names.length - 1 ? ' and ' : ', ' : ''}${n}`)}</span></div></div>`;
}

function journalDay(d) {
  // Noon exists in every time zone on every date.
  const noon = fromField(d.date + 'T12:00:00');
  const count = (d.music?.listens || 0) + d.watches.length;
  return html`<section class="journal-day" data-day="${d.date}">
    <h3 title="${fmtDay(noon)}"><b>${zoneFormat(noon, { day: 'numeric' })}</b><span>${zoneFormat(noon, { weekday: 'short' })}</span></h3>
    <div class="journal-body">
      ${d.watches.length ? journalWatches(d.watches) : ''}
      ${d.music ? journalMusic(d.music) : ''}
      <div class="journal-entries" hidden></div>
    </div>
    <button class="icon-btn" data-day-toggle aria-expanded="false" title="Show ${plural(count, 'entry', 'entries')}" aria-label="Show entries of ${fmtDay(noon)}">${raw(icons.down)}</button>
  </section>`;
}

async function pageJournal(view, q) {
  const params = new URLSearchParams(q);
  for (const key of ['module', 'view']) params.delete(key);
  if (!params.has('period') && !params.has('from') && !params.has('to')) params.set('period', 'all');
  const load = () => api('/api/diary/days?' + params);
  const first = await load();
  const logs = diaryLogs(true);
  view.innerHTML = html`
    <div class="page-head">
      <div><h1 class="page-title">Journal</h1><div class="page-sub">${diaryTotals(first)} · ${first.range.label}</div></div>
      <div class="row wrap">${periodControl(first.range, q)}
        ${logs.map(([label], i) => html`<button class="${i ? 'btn' : 'primary'} small" data-log="${i}">${raw(icons.plus)} ${label}</button>`)}</div>
    </div>
    <div class="history-tools">
      <form class="video-filter row" role="search">
        <input type="search" name="q" placeholder="Search your diary…" aria-label="Search titles" maxlength="160">
        <button class="btn">Search</button>
      </form>
      ${journalViews(q, false)}
    </div>
    <div class="journal"></div>
    <div class="loading history-end"><div class="spinner"></div></div>`.s;
  bindPeriod(view, q, { persist: false });
  bindVideoFilter(view, q);
  for (const b of $$('[data-log]', view)) b.onclick = logs[b.dataset.log][1];
  const box = $('.journal', view), end = $('.history-end', view);
  const observe = setupTMDB(view);

  const open = async (day, show) => {
    const entries = $('.journal-entries', day), toggle = $('[data-day-toggle]', day);
    toggle.setAttribute('aria-expanded', String(show));
    day.classList.toggle('open', show);
    entries.hidden = !show;
    if (!show || entries.childElementCount) return;
    const dayParams = new URLSearchParams({ period: 'day', date: day.dataset.day, order: 'asc', limit: 200 });
    const rows = [];
    try {
      do {
        const data = await api('/api/diary?' + dayParams);
        rows.push(...data.events);
        dayParams.set('before', data.next);
      } while (dayParams.get('before'));
      entries.innerHTML = val(rows.map(diaryRow));
    } catch (err) {
      open(day, false);
      toast(err.message, true);
    }
  };
  box.onclick = async e => {
    const button = e.target.closest('[data-day-toggle], [data-day-open]');
    if (!button) return;
    const day = button.closest('.journal-day');
    await open(day, !day.classList.contains('open'));
    observe();
  };

  let next;
  function add(data) {
    for (const d of data.days) {
      const month = d.date.slice(0, 7);
      if (box.lastElementChild?.dataset.month !== month) {
        box.insertAdjacentHTML('beforeend', html`<div class="journal-month" data-month="${month}"><h2 class="day-head">${zoneFormat(fromField(d.date + 'T12:00:00'), { month: 'long', year: 'numeric' })}</h2></div>`.s);
      }
      box.lastElementChild.insertAdjacentHTML('beforeend', journalDay(d).s);
    }
    next = data.next;
    if (next) params.set('before', next);
    else if (box.childElementCount) end.innerHTML = '<span class="faint">No older entries.</span>';
    else end.outerHTML = (first.range.period === 'all' ? empty('No entries yet', 'Your listens and watches will appear here.')
      : empty('No entries in this period', html`<a href="/diary">Show everything</a>`)).s;
  }
  add(first);
  // After an edit, go back to the same days.
  const keep = view._keep;
  while (next && $$('.journal-day', box).length < keep?.days) add(await load());
  if (keep?.open) await Promise.all($$('.journal-day', box).filter(d => keep.open.includes(d.dataset.day)).map(d => open(d, true)));
  onEnd(view, end, () => !!next, async () => { add(await load()); observe(); });
}

// The watch history, or the entries of both diaries.
function pageEntries(view, q, video) {
  const kinds = [['', 'All types'], ['movie', 'Movies'], ['episode', 'Episodes']];
  if (!video && hasModule('music')) kinds.splice(1, 0, ['track', 'Tracks']);
  const page = {
    title: 'Journal', search: 'your diary', period: 'all', kinds, logs: diaryLogs(!video),
    views: video ? '' : journalViews(q, true),
    summary: diaryTotals,
    url: params => '/api/diary?' + params,
    entries: data => data.events,
    cursor(data, params) {
      if (data.next) params.set('before', data.next);
      return !!data.next;
    },
    row: diaryRow,
    observe: setupTMDB,
    empty: empty('No entries yet', 'Your listens and watches will appear here.'),
  };
  if (video) Object.assign(page, {
    title: 'Watch history', search: 'watches',
    url: params => '/api/diary?module=video&' + params,
    above: () => ['q', 'kind', 'period', 'from', 'to'].some(k => q.get(k)) ? '' : inProgress(),
    exports: params => ['csv', 'json'].map(format => [format.toUpperCase(), '/api/video/history?format=' + format + '&' + params]),
    empty: empty('No watches yet', html`<a href="/video/import">Import your history</a> or <a href="/video/devices">connect a device</a>.`),
  });
  return historyPage(view, q, page);
}

async function inProgress() {
  const positions = await api('/api/video/progress');
  if (!positions.length) return '';
  return html`<section class="section" id="in-progress"><div class="section-head"><h2>In progress</h2></div>
    <div class="watch-progress">${positions.map(p => html`<div class="card">
      <div class="row">${videoArt('progress', p.id, p.type)}<div class="diary-title"><b>${p.title}</b><div class="muted small">${p.detail || diaryKinds[p.type]}</div></div>
      <span>${fmt(p.progress)}%</span>
      <button class="icon-btn" data-progress-delete="${p.id}" aria-label="Discard resume point for ${p.title}" title="Discard resume point">${raw(icons.close)}</button></div><div class="progress"><i style="width:${p.progress}%"></i></div>
    </div>`)}</div></section>`;
}
