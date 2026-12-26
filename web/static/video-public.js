'use strict';

// Only these routes and navigation items are available on a shared profile.
const publicVideoModule = {
  id: 'video',
  label: videoModule.label,
  home: '/video',
  nav: videoModule.nav.filter(([id]) => ['video', 'movies', 'shows'].includes(id))
    .map(item => item[0] === 'video' ? ['video', '/video', 'Watch history', item[3]] : item),
  routes: [
    [/^\/video$/, 'video', (v, q) => pagePublicVideo(v, q, 'history')],
    [/^\/video\/movies$/, 'movies', (v, q) => pagePublicVideo(v, q, 'movies')],
    [/^\/video\/shows$/, 'shows', (v, q) => pagePublicVideo(v, q, 'shows')],
  ],
};

async function pagePublicVideo(view, q, tab) {
  const name = ME.viewing.username;
  const base = '/api/video/public/' + encodeURIComponent(name);
  const history = tab === 'history';
  const params = new URLSearchParams(q);
  params.set('tab', tab);
  const data = await api(base + '?' + params);
  const offset = Number(q.get('offset')) || 0;
  const pageLink = start => {
    const next = new URLSearchParams(q);
    if (start) next.set('offset', start); else next.delete('offset');
    return location.pathname + (next.size ? '?' + next : '');
  };
  const heading = history ? 'Watch history' : tab === 'movies' ? 'Movies' : 'TV shows';
  const caption = e => history ? videoLabel(e) : plural(e.plays, e.kind === 'show' ? 'episode play' : 'play');
  const cover = e => html`<span class="cover" ${coverStyle(e.title)} aria-hidden="true">
    <span class="cover-name">${e.title}</span>
    ${e.poster ? html`<img src="${base}/poster/${e.poster}" loading="lazy" alt="">` : ''}
  </span>`;
  const tile = e => html`<a href="${uHref('/video?watch=' + e.watch)}" class="video-tile" title="${e.title} · ${caption(e)}">
    ${cover(e)}
    <span class="tile-caption"><b class="tile-title">${e.title}</b>
      <span class="tile-detail small muted">${caption(e)}</span>
      ${history ? '' : html`<span class="small faint">${releaseDay(e.date)}</span>`}
    </span>
    ${history ? html`<time class="list-date small muted" datetime="${e.date}">${releaseDay(e.date)}</time>` : ''}
  </a>`;
  const filters = history ? videoFilter(q, 'history') : html`<form class="video-filter row wrap" role="search">
    <input type="search" name="q" placeholder="Search ${heading.toLowerCase()}…" aria-label="Search titles" maxlength="160" value="${q.get('q')}">
    <button class="btn">Search</button>
    ${q.get('q') ? html`<button type="reset" class="ghost">Clear</button>` : ''}
  </form>`;
  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">${name}’s Movies &amp; TV</h1>
      <div class="page-sub">Public viewing diary</div></div>
      ${ME.authenticated ? html`<a href="/" class="btn small">Back to my diary</a>` : ''}
    </div>
    <div id="np-slot"></div>
    <div class="stats cols-4">
      ${statCard('Movies', fmt(data.movies))}${statCard('TV shows', fmt(data.shows))}
      ${statCard('Episodes', fmt(data.episodes))}${statCard('Total plays', fmt(data.watches))}
    </div>
    <section class="section">
      ${data.title ? html`<a class="small" href="${uHref('/video')}">← All watches</a>
        <div class="public-title">${data.entries.length ? cover(data.entries[0]) : ''}
          <div><h2>${data.title}</h2><span class="muted small">${plural(data.total, 'play')}</span></div>
        </div>` : html`<div class="section-head"><h2>${heading}</h2><span class="muted small">Most recent first</span></div>${filters}`}
      ${!data.entries.length ? empty(data.watches ? 'No matching watches' : 'No watches yet') :
        data.title ? data.entries.map(e => html`<div class="public-watch"><span>${videoLabel(e)}</span>
          <time class="muted small" datetime="${e.date}">${releaseDay(e.date)}</time></div>`) :
        html`<div class="poster-grid ${history ? 'compact' : ''}">${data.entries.map(tile)}</div>`}
      ${offset || data.total > data.limit ? html`<nav class="row wrap" aria-label="Pages">
        ${offset ? html`<a class="btn small" href="${pageLink(Math.max(0, offset - data.limit))}">Previous</a>` : ''}
        <span class="muted small">Page ${fmt(Math.floor(offset / data.limit) + 1)} of ${fmt(Math.ceil(data.total / data.limit))}</span>
        ${offset + data.limit < data.total ? html`<a class="btn small" href="${pageLink(offset + data.limit)}">Next</a>` : ''}
      </nav>` : ''}
    </section>
    ${data.entries.some(e => e.poster) ? videoCredits() : ''}`.s;
  if (!data.title) {
    const search = new URLSearchParams(q);
    search.delete('offset');
    bindVideoFilter(view, search);
  }
  for (const img of $$('.cover img', view)) img.onerror = () => img.remove();
}
