'use strict';

// Private module pages. Shared UI helpers and routing live in app.js.
function diaryIcon(kind) {
  return html`<span class="diary-icon ${kind}"><svg viewBox="0 0 24 24" aria-hidden="true">
    ${kind === 'movie' ? html`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 4v16M17 4v16M3 9h4m10 0h4M3 15h4m10 0h4"/>`
    : html`<rect x="3" y="6" width="18" height="14" rx="2"/><path d="m8 2 4 4 4-4M7 11h6m-6 4h3"/>`}
  </svg></span>`;
}

async function pageDiary(view, q, video) {
  const params = new URLSearchParams(q);
  params.delete('before');
  params.delete('module');
  if (video) params.set('module', 'video');
  if (!params.has('period')) params.set('period', video ? 'all' : 'month');
  const load = () => api('/api/diary?' + params);
  const [data, positions] = await Promise.all([load(), video ? api('/api/video/progress') : []]);
  const { totals, range } = data;
  const labels = { track: 'Track', movie: 'Movie', episode: 'Episode' };
  const names = { track: 'Scrobbles', movie: 'Movies', episode: 'Episodes' };
  const counts = Object.keys(names).filter(k => k in totals);
  const options = ME.timezone && ME.timezone !== 'Local' ? { timeZone: ME.timezone } : {};
  const day = new Intl.DateTimeFormat(undefined, { ...options, dateStyle: 'full' });
  const clock = new Intl.DateTimeFormat(undefined, { ...options, timeStyle: 'short' });
  let lastDay;
  const rows = (items) => items.map(e => {
    const date = new Date(e.at * 1000), stamp = day.format(date);
    const group = lastDay !== stamp;
    lastDay = stamp;
    return html`${group ? html`<h3 class="diary-day">${stamp}</h3>` : ''}
      <div class="diary-row">
        <time datetime="${date.toISOString()}">${clock.format(date)}</time>
        ${e.image ? html`<img loading="lazy" src="${e.image}" alt="">` : e.kind === 'track' ? diaryIcon('track') : videoArt('history', e.id, e.kind)}
        <div class="diary-title">
          <b>${e.link ? html`<a href="${e.link}">${e.title}</a>` : e.title}</b>
          <div class="muted small">${labels[e.kind]}${e.detail ? ' · ' + e.detail : ''}</div>
        </div>
        ${video ? html`<button class="icon-btn" data-watch-delete="${e.id}" aria-label="Remove watch of ${e.title}" title="Remove watch">${raw(icons.trash)}</button>` : ''}
      </div>`;
  });
  view.innerHTML = html`
    <div class="page-head">
      <div><h1 class="page-title">${video ? 'Watch history' : 'Combined diary'}</h1><div class="page-sub">${range.label}</div></div>
      ${periodControl(range, q)}
    </div>
    ${video ? html`<div id="np-slot"></div>` : ''}
    <div class="stats diary-stats">${counts.map(k => statCard(names[k], fmt(totals[k])))}</div>
    ${video ? html`
      <div class="row wrap watch-actions">
        <a class="btn" href="/video/devices">Connect a device</a>
        <button class="ghost" id="import-button">Import ZIP or JSON</button>
        <input hidden type="file" id="watch-import" accept=".zip,.json,application/zip,application/json">
        <a class="btn" download href="/api/video/backup">Export library ZIP</a>
        <a class="btn" download href="/api/video/history">Export history JSON</a>
      </div>
      <div class="muted small watch-hint">Import Trakt history, progress, watchlist, ratings and collection from a ZIP, or watches from JSON.</div>
      ${watchForm()}` : ''}
    ${positions.length && !q.get('q') && !q.get('kind') ? html`<section class="section" id="in-progress"><div class="section-head"><h2>In progress</h2></div>
      <div class="watch-progress">${positions.map(p => html`<div class="card">
        <div class="row">${videoArt('progress', p.id, p.type)}<div class="diary-title"><b>${p.title}</b><div class="muted small">${p.detail || labels[p.type]}</div></div>
        <span>${fmt(p.progress)}%</span>
        <button class="icon-btn" data-progress-delete="${p.id}" aria-label="Discard resume point for ${p.title}" title="Discard resume point">${raw(icons.close)}</button></div><div class="progress"><i style="width:${p.progress}%"></i></div>
      </div>`)}</div></section>` : ''}
    <section class="section"><div class="section-head"><h2>${video ? 'Watch history' : 'Timeline'}</h2></div>
      ${video ? videoFilter(q, 'history') : ''}
      <div id="diary-events">${data.events.length ? rows(data.events) : video && (q.get('q') || q.get('kind')) ? empty('No matching titles', 'Try another search or date range.') : empty('No entries in this period', video ? 'Log a watch above or import your Trakt export.' : 'Your listens and watches will appear here.')}</div>
      <button class="ghost" id="diary-more" ${data.next ? '' : raw('hidden')}>Load more</button>
    </section>`.s;
  const observe = setupTMDB(view);
  bindPeriod(view, q, { persist: false });
  if (video) {
    if (pageDiary.importResult) {
      const r = pageDiary.importResult;
      delete pageDiary.importResult;
      $('.watch-actions', view).insertAdjacentHTML('beforebegin', html`<div class="notice import-result" role="status">
        <b>Import complete</b>
        <div>${plural(r.movies,'movie')} · ${plural(r.episodes,'episode')} · ${plural(r.progress,'resume point')} · ${fmt(r.watchlist)} on watchlist · ${plural(r.ratings,'rating')} · ${fmt(r.collection)} in collection${r.tracking ? ' · ' + plural(r.tracking, 'show status', 'show statuses') : ''} · ${fmt(r.skipped)} skipped</div>
      </div>`.s);
    }
    bindVideoFilter(view, q);
    bindWatches(view);
  }
  let next = data.next;
  const more = $('#diary-more', view);
  more.onclick = async () => {
    more.disabled = true;
    try {
      params.set('before', next);
      const page = await load();
      $('#diary-events', view).insertAdjacentHTML('beforeend', val(rows(page.events)));
      observe();
      next = page.next;
      more.hidden = !next;
    } catch (err) { toast(err.message, true); }
    finally { more.disabled = false; }
  };
}
