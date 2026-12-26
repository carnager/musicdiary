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

// The watch history, or every diary of the account together.
function pageDiary(view, q, video) {
  const kinds = [['', 'All types'], ['movie', 'Movies'], ['episode', 'Episodes']];
  if (!video && hasModule('music')) kinds.splice(1, 0, ['track', 'Tracks']);
  const logs = [];
  if (!video && hasModule('music')) logs.push(['Log a listen', () => openLogListenModal()]);
  if (hasModule('video')) logs.push(['Log a watch', () => openVideoForm()]);
  const page = {
    title: 'Combined diary', search: 'your diary', period: 'month', kinds, logs,
    summary: ({ totals }) => [['track', 'listen'], ['movie', 'movie'], ['episode', 'episode']]
      .filter(([kind]) => kind in totals).map(([kind, name]) => plural(totals[kind], name)).join(' · '),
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
    title: 'Watch history', search: 'watches', period: 'all',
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
