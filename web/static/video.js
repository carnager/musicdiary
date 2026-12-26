'use strict';

const videoModule = {
  id: 'video',
  label: 'Movies & TV',
  home: '/video',
  private: true,
  nav: [
    ['video', '/video', 'Home', '<path d="M3 10l9-7 9 7v11h-7v-7h-4v7H3z"/>'],
    ['movies', '/video/movies', 'Movies', '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M7 3v18M17 3v18M3 9h4m10 0h4M3 15h4m10 0h4"/>'],
    ['shows', '/video/shows', 'TV shows', '<rect x="2" y="6" width="20" height="15" rx="2"/><path d="m8 2 4 4 4-4M7 11h6m-6 4h3"/>'],
    ['tracking', '/video/progress', 'TV progress', '<circle cx="12" cy="12" r="9"/><path d="M10 8l6 4-6 4z"/>'],
    ['calendar', '/video/calendar', 'Calendar', '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M7 3v4m10-4v4M3 10h18m-14 5h3m4 0h3"/>'],
    ['history', '/video/history', 'Watch history', '<path d="M3 11a9 9 0 1 1 2.5 7M3 5v6h6M12 7v5l4 2"/>'],
    ['watchlist', '/video/watchlist', 'Watchlist', '<path d="M6 4h12v17l-6-4-6 4z"/>'],
    ['collection', '/video/collection', 'Collection', '<path d="M3 4h7v7H3zM14 4h7v7h-7zM3 15h7v6H3zM14 15h7v6h-7z"/>'],
    ['ratings', '/video/ratings', 'Ratings', '<path d="m12 3 2.9 6 6.6.9-4.8 4.7 1.1 6.4-5.8-3.1L6.2 21l1.1-6.4-4.8-4.7L9 9z"/>'],
    ['stats', '/video/stats', 'Statistics', '<path d="M5 20V10M12 20V4M19 20v-7"/>'],
    ['reports', '/video/reports', 'Reports', '<rect x="4" y="3.5" width="16" height="17" rx="2"/><path d="M8 8h8M8 12h8M8 16h5"/>'],
    ['badges', '/video/badges', 'Badges', '<rect x="3" y="5" width="18" height="14" rx="2.5"/><circle cx="8.5" cy="12" r="2"/><path d="M13 10h5M13 14h3.5"/>'],
    ['import', '/video/import', 'Import & export', '<path d="M12 4v11m0 0-4-4m4 4 4-4M5 20h14"/>'],
    ['devices', '/video/devices', 'Devices', '<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8M12 17v4"/>'],
  ],
  routes: [
    [/^\/video$/, 'video', (v) => pageVideoHome(v)],
    [/^\/video\/title\/((?:history|progress|library|tracking)\/\d+)$/, '', (v, q, m) => pageVideoTitle(v, q, m[1])],
    [/^\/video\/progress$/, 'tracking', (v, q) => pageVideoProgress(v, q)],
    [/^\/video\/calendar$/, 'calendar', (v, q) => pageVideoCalendar(v, q)],
    [/^\/video\/movies$/, 'movies', (v, q) => pageVideoList(v, 'movies', q)],
    [/^\/video\/shows$/, 'shows', (v, q) => pageVideoList(v, 'shows', q)],
    [/^\/video\/history$/, 'history', (v, q) => pageEntries(v, q, true)],
    ...['watchlist', 'collection', 'ratings'].map(list =>
      [new RegExp('^/video/' + list + '$'), list, (v, q) => pageVideoList(v, list, q)]),
    [/^\/video\/stats$/, 'stats', (v, q) => pageVideoStats(v, q)],
    [/^\/video\/reports(?:\/(week|month|year))?$/, 'reports', (v, q, m) => pageVideoReports(v, q, m[1])],
    [/^\/video\/badges$/, 'badges', (v, q) => pageVideoBadges(v, q)],
    [/^\/video\/search$/, '', (v, q) => pageVideoList(v, 'search', q)],
    [/^\/video\/import$/, 'import', (v) => pageVideoImport(v)],
    [/^\/video\/devices$/, 'devices', (v) => pageDevices(v)],
  ],
  search: 'Search movies & TV…',
  results: '/video/search?q=',
  find: findVideo,
};

// Old links used query parameters on the history page.
function videoBookmark(q) {
  const list = q.get('list') || 'history';
  if (!Object.hasOwn(videoLists, list)) return '/video';
  q.delete('list');
  return '/video/' + list + (q.size ? '?' + q : '');
}

function videoFilter(q, list) {
  const hasShows = ['watchlist', 'ratings'].includes(list);
  const kinds = [['', 'All types'], ['movie', 'Movies'], ['episode', 'Episodes']];
  if (hasShows) kinds.push(['show', 'TV shows']);
  const statuses = [['', 'Any status'], ['unwatched', 'Unwatched'], ['watched', 'Watched']];
  const sorts = [['', 'Newest first'], ['oldest', 'Oldest first'], ['title', 'Title A–Z']];
  if (list === 'ratings') sorts.push(['rating', 'Highest rated']);
  const options = (pairs, key) => pairs.map(([val, label]) => html`<option value="${val}" ${q.get(key) === val ? raw('selected') : ''}>${label}</option>`);
  return html`<form class="video-filter row wrap" role="search">
    <input type="search" name="q" placeholder="Search ${videoLists[list].toLowerCase()}…" aria-label="Search titles" maxlength="160" value="${q.get('q')}">
    <select name="kind" aria-label="Media type">${options(kinds, 'kind')}</select>
    ${list !== 'history' ? html`<select name="status" aria-label="Watch status">${options(statuses, 'status')}</select>
      <select name="sort" aria-label="Sort order">${options(sorts, 'sort')}</select>` : ''}
    <button class="btn">Search</button>
    ${['kind', 'sort', 'q', 'status'].some(k => q.get(k)) ? html`<button type="reset" class="ghost">Clear</button>` : ''}
  </form>`;
}

function bindVideoFilter(view, q) {
  const form = $('.video-filter', view);
  const update = clear => {
    const params = new URLSearchParams(q);
    const fields = new FormData(form);
    for (const key of ['q', 'kind', 'sort', 'status', 'order']) {
      const term = fields.get(key)?.trim();
      if (clear || !term) params.delete(key); else params.set(key, term);
    }
    navigate(location.pathname + (params.size ? '?' + params : ''));
  };
  form.onsubmit = e => { e.preventDefault(); update(false); };
  form.onreset = e => { e.preventDefault(); update(true); };
  for (const select of $$('select', form)) select.onchange = () => update(false);
}

function listButtons(item, series, tracking) {
  const button = (list, active, on, off) => html`<button class="ghost small" data-list="${list}" aria-pressed="${String(active)}">${active ? off : on}</button>`;
  return html`<div class="row wrap title-controls" data-scope="${series ? 'series' : 'title'}">
    ${button('watchlist', item.watchlist, '+ Watchlist', '✓ On watchlist')}
    ${series ? '' : button('collection', item.collection, '+ Collection', '✓ Collected')}
    ${series ? html`<label class="row">Tracking ${trackingSelect(tracking, item.media.show.title)}</label>` : ''}
    <label class="row">Rating<select class="title-rating" aria-label="${series ? 'Series' : 'Title'} rating">
      <option value="0">Unrated</option>
      ${Array.from({ length: 10 }, (_, i) => html`<option value="${i + 1}" ${item.rating === i + 1 ? raw('selected') : ''}>${i + 1}/10</option>`)}
    </select></label>
  </div>`;
}

async function pageVideoStats(view, q) {
  const params = new URLSearchParams(q);
  if (!params.has('period')) params.set('period', 'all');
  const data = await api('/api/video/stats?' + params);
  const { range, movies, episodes } = data;
  view.innerHTML = html`
    <div class="page-head"><div><h1 class="page-title">Viewing statistics</h1>
      <div class="page-sub">${range.label}</div></div>${periodControl(range, q)}</div>
    <div class="stats diary-stats">
      ${statCard('Watch time', watchTime(data), undefined, undefined, 'accent')}${statCard('Movie plays',fmt(movies.plays))}${statCard('Episode plays',fmt(episodes.plays))}
      ${statCard('Series',fmt(data.shows.watched))}${statCard('Rewatches',fmt(data.rewatches))}
      ${statCard('Active days',fmt(data.days))}${statCard('Longest streak',plural(data.longest_streak, 'day'))}
    </div>
    ${runtimeNote(data.pending, data.untimed)}
    ${data.total_plays ? html`<section class="section card">
      <div class="section-head"><h2>Viewing activity</h2><span class="muted small">${plural(movies.watched,'distinct movie')} · ${plural(episodes.watched,'distinct episode')}</span></div>
      ${activityChart(data.buckets, range.bucket)}
    </section>
    <div class="grid-2 section">
      <section class="card"><div class="section-head"><h2>Most watched series</h2></div>
        ${data.series.length ? seriesRanks(data.series) : empty('No episodes this period')}
      </section>
      <section class="card"><div class="section-head"><h2>When you watch</h2></div>
        ${heatmap(data.clock)}<p class="muted small">Watch completions by weekday and hour · ${ME.timezone}</p></section>
    </div>` : empty('No watches in this period')}
    ${ME.tmdb_configured ? videoCredits() : ''}`.s;
  bindPeriod(view, q, {persist:false});
  bindRuntimes(view, data.pending);
}

function videoLabel(e) {
  return e.detail || ({movie: 'Movie', show: 'TV show', episode: 'Episode'})[e.kind];
}

// Give local entries a stable cover, including when artwork is unavailable.
function coverStyle(title) {
  let n = 0;
  for (const c of title) n = (Math.imul(n, 31) + c.codePointAt(0)) >>> 0;
  return raw(`style="--hue:${n % 360};--sun-x:${22 + (n >>> 8) % 57}%;--sun-y:${19 + (n >>> 16) % 30}%;--tilt:${(n % 2 ? 1 : -1) * (15 + n % 23)}deg"`);
}

function videoCard(e, list) {
  const status = e.plays ? (e.kind === 'show' ? plural(e.plays, 'episode play') : e.plays > 1 ? plural(e.plays, 'play') : 'Watched') : '';
  return html`<a href="${cardURL(e)}" ${e.series ? raw('data-series') : ''} class="video-tile" data-title-source="${e.source || 'library'}" data-title-id="${e.id}" title="${e.title} · ${videoLabel(e)}">
    <span class="cover" ${coverStyle(e.title)}>
      <span class="cover-type" aria-hidden="true">${e.detail?.split(' · ')[0] || videoLabel(e)}</span>
      <span class="cover-name" aria-hidden="true">${e.title}</span>
      ${e.rating ? html`<span class="cover-rating">★ ${e.rating}/10</span>` : ''}
      ${e.progress != null ? html`<span class="cover-percent">${Math.round(e.progress)}%</span>
        <span class="progress"><i style="width:${e.progress}%"></i></span>` : ''}
    </span>
    <span class="tile-caption"><b class="tile-title">${e.title}</b>
    <span class="tile-detail muted small">${videoLabel(e)}</span>
    ${status ? html`<span class="tile-status small">✓ ${status}</span>` : ''}
    ${list === 'recent' ? html`<span class="faint small">${ago(e.at)}</span>` : ''}</span>
    ${!e.source ? html`<span class="list-date muted small">${fmtDate(e.at)}</span>` : ''}
    ${e.rating ? html`<span class="list-rating video-rating">★ ${e.rating}/10</span>` : ''}
  </a>`;
}

function videoShelf(key, label, entries, link) {
  if (!entries.length) return '';
  return html`<section class="video-shelf section">
    <div class="section-head"><h2>${label}</h2>
      <div class="row">${link ? html`<a class="more" href="${link}">View all</a>` : ''}
        <button class="icon-btn" data-scroll="-1" aria-label="Previous titles in ${label}">${raw(icons.left)}</button>
        <button class="icon-btn" data-scroll="1" aria-label="More titles in ${label}">${raw(icons.right)}</button>
      </div>
    </div>
    <div class="shelf-items">${entries.map(e => videoCard(e, key))}</div>
  </section>`;
}

function bindShelves(view) {
  const resize = new ResizeObserver(entries => entries.forEach(({ target }) => update(target)));
  function update(row) {
    const [prev, next] = $$('[data-scroll]', row.parentElement);
    prev.hidden = next.hidden = row.scrollWidth <= row.clientWidth + 1;
    prev.disabled = row.scrollLeft < 1;
    next.disabled = row.scrollLeft + row.clientWidth >= row.scrollWidth - 1;
  }
  for (const row of $$('.shelf-items', view)) {
    resize.observe(row);
    row.onscroll = () => update(row);
    for (const b of $$('[data-scroll]', row.parentElement)) {
      b.onclick = () => row.scrollBy({ left: Number(b.dataset.scroll) * row.clientWidth, behavior: 'smooth' });
    }
  }
  return () => resize.disconnect();
}

function videoFeature(e, label) {
  if (!e) return html`<section class="video-feature welcome">
    <div class="feature-copy">
      <h2>Start your watch history</h2>
      <p>Log a movie or episode, bring over your Trakt library, or pair a player to record watches automatically.</p>
      <div class="row wrap"><a class="btn" href="/video/import">Import history</a>
        <a class="btn" href="/video/devices">Connect a device</a></div>
    </div></section>`;
  return html`<section class="video-feature" ${e.series ? raw('data-series') : ''} data-title-source="${e.source}" data-title-id="${e.id}" ${coverStyle(e.title)}>
    <div class="feature-copy">
      <div class="feature-label" data-label="${label}">${label}</div>
      <h2 class="tile-title">${e.title}</h2>
      <div class="tile-detail">${videoLabel(e)}</div>
      <p class="feature-overview"></p>
      ${e.progress != null ? html`<div class="row feature-progress"><span class="progress"><i style="width:${e.progress}%"></i></span><span class="feature-percent">${Math.round(e.progress)}%</span></div>` : ''}
      <a class="btn feature-open" href="${cardURL(e)}">View details</a>
    </div></section>`;
}

async function pageVideoHome(view) {
  const data = await api('/api/video/home');
  const sections = [
    ['progress', 'Continue watching', '/video/history#in-progress'],
    ['next', 'Up next', '/video/progress'],
    ['watchlist', 'Watchlist', '/video/watchlist'],
    ['recent', 'Recently watched', '/video/history'],
    ['collection', 'Unwatched in collection', '/video/collection?status=unwatched'],
    ['ratings', 'Recently rated', '/video/ratings'],
  ];
  const first = sections.find(([key]) => data[key].length);
  const feature = first && data[first[0]][0];
  view.innerHTML = html`
    ${passwordNotice()}
    <div class="video-home-head">
      <h1 class="page-title">Movies &amp; TV</h1>
      <button class="primary" data-log>${raw(icons.plus)} Log a watch</button>
    </div>
    <div id="np-slot"></div>
    ${videoFeature(feature, first?.[1])}
    ${sections.map(([key, label, link]) => videoShelf(key, label, data[key].filter(e => e !== feature), link))}`.s;
  $('[data-log]', view).onclick = () => openVideoForm();
  setupTMDB(view);
}

function tmdbLabel(local, d) {
  if (!d.title || (!ME.tmdb_language && !/^(IMDb|TVDB|TMDB|Trakt) /.test(local))) return local;
  return d.title + (d.year ? ' (' + d.year + ')' : '');
}

function enrichCard(el, d) {
  const title = $('.tile-title', el);
  title.textContent = tmdbLabel(title.textContent, d);
  if (ME.tmdb_language && el.hasAttribute('title')) el.title = title.textContent;
  if (d.episode) $('.tile-detail', el).textContent = d.episode;
  const hero = el.classList.contains('video-feature');
  if (hero) $('.feature-overview', el).textContent = d.overview || '';
  const src = hero && d.backdrop || d.image;
  if (!src) return;
  const img = new Image();
  img.alt = '';
  img.onload = () => {
    if (!el.isConnected) return;
    if (hero && !d.backdrop) img.className = 'feature-poster';
    (hero ? el : $('.cover', el)).prepend(img);
  };
  img.src = src;
}

const videoForms = { history: 'Log a watch', watchlist: 'Add to watchlist', ratings: 'Rate a title', collection: 'Add to collection' };

function openVideoForm(list = 'history') {
  const history = list === 'history';
  const { el, close } = openModal(videoForms[list], html`<form class="log-form">
    <div class="row wrap log-line">
      <label class="field">Type<select name="kind"><option value="movie">Movie</option>${['ratings','watchlist'].includes(list) ? html`<option value="show">TV show</option>` : ''}<option value="episode">TV episode</option></select></label>
      <label class="field">Year (optional)<input type="number" name="year" min="1" max="9999"></label>
      <label class="field" hidden>Season<input type="number" name="season" min="0" max="9999" value="1" required disabled></label>
      <label class="field" hidden>Episode<input type="number" name="number" min="1" max="9999" value="1" required disabled></label>
    </div>
    <div class="row log-title"><label class="field"><span>Movie title</span><input type="text" name="title" maxlength="160" required></label>
      ${ME.tmdb_configured ? html`<button type="button" class="btn" id="tmdb-search">Search TMDB</button>` : ''}</div>
    <div id="tmdb-results" class="row wrap" aria-live="polite"></div>
    ${history ? html`<label class="field">Watched at<input type="datetime-local" name="date" step="1" value="${toField(nowSeconds())}" required></label>` : ''}
    ${list === 'ratings' ? html`<label class="field">Rating<select name="rating" required><option value="">Select</option>${Array.from({ length: 10 }, (_, i) => html`<option value="${i+1}">${i+1}/10</option>`)}</select></label>` : ''}
    <div class="row"><button class="primary">${history ? 'Add watch' : videoForms[list]}</button><button type="button" class="ghost" data-close>Cancel</button></div>
  </form>`);
  const form = $('form', el);
  form.elements.title.focus();
  form.elements.kind.onchange = () => {
    $('.log-title span', form).textContent = form.elements.kind.value === 'movie' ? 'Movie title' : 'Show title';
    for (const field of [form.elements.season, form.elements.number]) {
      field.disabled = form.elements.kind.value !== 'episode';
      field.parentElement.hidden = field.disabled;
    }
  };
  bindVideoSearch(form);
  form.onsubmit = async (e) => {
    e.preventDefault();
    const f = new FormData(form);
    const item = { title: f.get('title').trim(), year: Number(f.get('year')) };
    if (form.dataset.tmdb) item.ids = { tmdb: Number(form.dataset.tmdb) };
    const media = f.get('kind') === 'movie' ? { movie: item } : f.get('kind') === 'show' ? { show: item } : {
      show: item, episode: { season: Number(f.get('season')), number: Number(f.get('number')) },
    };
    const btn = $('button.primary', form);
    btn.disabled = true;
    try {
      if (history) {
        const at = fromField(f.get('date'));
        if (!(at > 0)) throw new Error('Invalid date/time');
        const body = [{ ...media, watched_at: new Date(at * 1000).toISOString() }];
        const result = await api('/api/video/history', { method: 'POST', body });
        toast(result.movies + result.episodes ? 'Watch added' : 'Already in your diary');
      } else {
        await api('/api/video/library/' + list, { method: 'PUT', body: { ...media, rating: Number(f.get('rating')) } });
        toast('Saved to ' + videoLists[list]);
      }
      close();
      refresh();
    } catch (err) { toast(err.message, true); btn.disabled = false; }
  };
}

document.addEventListener('click', async e => {
  const btn = e.target.closest('[data-progress-delete]');
  if (!btn || !confirm('Discard this resume point?')) return;
  try {
    await api('/api/video/progress/' + btn.dataset.progressDelete, { method: 'DELETE' });
    refresh();
  } catch (err) { toast(err.message, true); }
});

function pageVideoImport(view) {
  view.innerHTML = html`<div class="page-head"><div><h1 class="page-title">Import &amp; export</h1>
      <div class="page-sub">Watches already in the diary are skipped, so running an import twice is harmless.</div></div></div>
    <div class="card">
      <div class="src-head"><div class="src-logo file">file</div><div><h3>Trakt export or diary backup</h3>
        <div class="faint small">History, progress, watchlist, ratings and collection from a ZIP, or watches from JSON</div></div></div>
      ${dropZone('.zip,.json,application/zip,application/json', 'ZIP or JSON, up to 32 MiB')}
      <div class="import-result" role="status"></div>
    </div>
    ${exportCard('The library ZIP holds everything: history, resume points, watchlist, ratings and collection. It can be imported again, and so can the history JSON.', [
      ['Library ZIP', '/api/video/backup'], ['Watches CSV', '/api/video/history?format=csv'], ['Watches JSON', '/api/video/history?format=json']], ['Watch history', '/video/history'])}`.s;
  const box = $('.import-result', view);
  bindDrop(view, async file => {
    if (file.size > 32 * 1024 * 1024) throw new Error('Choose a file up to 32 MiB');
    box.innerHTML = '<p class="muted">Importing…</p>';
    try {
      const r = await api('/api/video/import', { method: 'POST', body: file });
      box.innerHTML = html`<div class="notice"><div><b>Import complete</b>
        <div>${plural(r.movies,'movie')} · ${plural(r.episodes,'episode')} · ${plural(r.progress,'resume point')} · ${fmt(r.watchlist)} on watchlist · ${plural(r.ratings,'rating')} · ${fmt(r.collection)} in collection${r.tracking ? ' · ' + plural(r.tracking, 'show status', 'show statuses') : ''} · ${fmt(r.skipped)} skipped</div>
        <a href="/video/history">Open watch history</a></div></div>`.s;
      toast('Import complete');
    } catch (err) { box.replaceChildren(); throw err; }
  });
}

async function findVideo(term) {
  const q = encodeURIComponent(term);
  const groups = await Promise.all([['show', 'TV shows'], ['movie', 'Movies'], ['episode', 'Episodes']].map(async ([kind, label]) =>
    ({ label, ...await api('/api/video/titles?kind=' + kind + '&q=' + q) })));
  const total = groups.reduce((n, g) => n + g.total, 0);
  if (!total) return html``;
  return html`${groups.map(({ label, events }) => events.length ? html`<h4>${label}</h4>${events.slice(0, 4).map(e =>
    html`<a class="sr-item" href="${cardURL(e)}">${diaryIcon(e.kind)}<div><div>${e.title}</div><div class="meta">${videoLabel(e)}</div></div></a>`)}` : '')}
    <a class="sr-item" href="/video/search?q=${q}"><div class="meta">Show all results</div></a>`;
}

async function pageDevices(view) {
  const devices = await api('/api/video/devices');
  view.innerHTML = html`<div class="page-head"><div><h1 class="page-title">Devices</h1>
      <div class="page-sub">Players that log watches and sync your library</div></div></div>
    <div class="card">
      <h2>Pair a device</h2>
      <p>Set the Trakt API URL in Cinnamon to <code>${location.origin}/trakt</code><button class="icon-btn copy-inline" data-copy="${location.origin}/trakt" title="Copy" aria-label="Copy Trakt API URL">${raw(icons.copy)}</button>. Use a local client ID and a placeholder secret. Disconnect any existing Trakt account before switching servers.</p>
      <p>For Jellyfin, install <a href="https://github.com/carnager/mediadiary#jellyfin" target="_blank" rel="noopener">the plugin</a>. Its settings page shows the code to enter here.</p>
      <p class="muted">Only enter a code from a device you control. It will be able to read and change the watch history and playback progress of <b>${ME.username}</b>.</p>
      <form id="pair"><label class="check"><input name="library" type="checkbox" checked>Allow library sync, including my username, watchlist, ratings, collection and statistics</label>
      <div class="row wrap"><input name="code" type="text" aria-label="Device code" placeholder="Device code" required maxlength="10" autocomplete="off"><button class="primary">Authorize</button></div></form>
    </div>
    <section class="section"><div class="section-head"><h2>Devices</h2></div>
    ${devices.length ? devices.map(d => html`<div class="token-row"><div class="diary-title"><b>${d.client_id}</b>
      <div class="muted small">${d.library ? 'History + library' : 'History only'} · Added ${fmtDate(d.created_at)}</div></div>
      <button class="danger small" data-device="${d.id}">Revoke</button></div>`) : empty('No devices connected')}</section>`.s;
  $('#pair', view).onsubmit = async (e) => {
    e.preventDefault();
    try {
      await api('/api/video/devices', { method: 'POST', body: { user_code: e.target.elements.code.value, library: e.target.elements.library.checked } });
      toast('Device authorized');
      render();
    } catch (err) { toast(err.message, true); }
  };
  $$('[data-device]', view).forEach(btn => btn.onclick = async () => {
    if (!confirm('Revoke access for this device?')) return;
    try {
      await api('/api/video/devices/' + btn.dataset.device, { method: 'DELETE' });
      render();
    } catch (err) { toast(err.message, true); }
  });
}

const videoLists = { history: 'History', watchlist: 'Watchlist', ratings: 'Ratings', collection: 'Collection', stats: 'Statistics' };

function videoArt(source, id, kind) {
  return html`<span class="video-art" data-title-source="${source}" data-title-id="${id}">${diaryIcon(kind)}</span>`;
}

function videoCredits() {
  return html`<aside class="video-credits small muted" aria-label="Credits">
    <a href="https://www.themoviedb.org/" target="_blank" rel="noopener"><img src="/tmdb.svg" width="82" alt="TMDB"></a>
    This product uses the TMDB API but is not endorsed or certified by TMDB.
  </aside>`;
}

async function pageVideoList(view, list, q) {
  const params = new URLSearchParams(q);
  params.delete('offset');
  const search = list === 'search';
  const browse = list === 'shows' || list === 'movies';
  if (browse) params.set('kind', list === 'shows' ? 'show' : 'movie');
  const term = q.get('q')?.trim();
  const url = (search || browse ? '/api/video/titles' : '/api/video/library/' + list) + '?' + params;
  const data = search && !term ? {total:0, events:[]} : await api(url);
  const rows = entries => entries.map(e => videoCard(e, list));
  const compact = store.get('md-video-list', false);
  const filtered = search || term || q.get('kind') || q.get('status');
  view.innerHTML = html`<div class="page-head"><div><h1 class="page-title">${search ? 'Library search' : list === 'movies' ? 'Movies' : list === 'shows' ? 'TV shows' : videoLists[list]}</h1>
    <div class="page-sub">${plural(data.total, 'title')}${term ? ' matching “' + term + '”' : ''}</div></div>
    <div class="row wrap"><div class="seg" role="group" aria-label="Library layout">
      <button data-layout="grid">Posters</button><button data-layout="list">List</button>
    </div>${search || browse ? '' : html`<button class="primary small" data-log>${raw(icons.plus)} ${videoForms[list]}</button>`}</div></div>
    ${browse ? html`<form class="video-filter row wrap" role="search">
      <input type="search" name="q" value="${term}" aria-label="Search this library" placeholder="${list === 'shows' ? 'Search TV shows…' : 'Search movies…'}">
      <button class="btn">Search</button>${term ? html`<button type="reset" class="ghost">Clear</button>` : ''}
    </form>` : search ? '' : videoFilter(q, list)}
    <div id="library-list" class="poster-grid">${data.total ? rows(data.events) : empty(filtered ? 'No matching titles' : 'No entries yet', filtered ? 'Try another search or filter.' : browse ? 'Log a watch or add a title to your watchlist.' : html`Add a title or <a href="/video/import">import a Trakt ZIP</a>.`)}</div>
    <button class="ghost" id="diary-more" ${data.total > data.events.length ? '' : raw('hidden')}>Load more</button>`.s;
  const layout = compact => {
    $('#library-list', view).classList.toggle('compact', compact);
    for (const b of $$('[data-layout]', view)) {
      const current = (b.dataset.layout === 'list') === compact;
      b.classList.toggle('on', current);
      b.setAttribute('aria-pressed', String(current));
    }
  };
  layout(compact);
  for (const b of $$('[data-layout]', view)) b.onclick = () => {
    const compact = b.dataset.layout === 'list';
    store.set('md-video-list', compact);
    layout(compact);
  };
  const observe = setupTMDB(view);
  if (!search) {
    bindVideoFilter(view, q);
    if (!browse) $('[data-log]', view).onclick = () => openVideoForm(list);
  }
  let offset = data.events.length;
  const more = $('#diary-more', view);
  more.onclick = async () => {
    more.disabled = true;
    try {
      const page = await api(url + '&offset=' + offset);
      $('#library-list', view).insertAdjacentHTML('beforeend', val(rows(page.events)));
      offset += page.events.length;
      more.hidden = offset >= page.total;
      observe();
    } catch (err) { toast(err.message, true); }
    finally { more.disabled = false; }
  };
}

// Load metadata as cards enter the viewport. Keep initial navigation and
// large archive imports independent of external services.
function setupTMDB(view, onProgress) {
  view.insertAdjacentHTML('beforeend', html`${ME.tmdb_configured ? videoCredits() : ''}`.s);
  const controller = new AbortController();
  const requests = new Map();
  let stopped = false, warned = false;
  function request(url) {
    // Filtering can replace a row while its request is still in flight.
    if (!requests.has(url)) {
      requests.set(url, api(url, { signal: controller.signal }).catch(err => {
        requests.delete(url);
        throw err;
      }));
    }
    return requests.get(url);
  }
  async function load(art) {
    const row = art.parentElement;
    const url = '/api/video/tmdb/' + art.dataset.titleSource + '/' + art.dataset.titleId + (art.hasAttribute('data-series') ? '?series=1' : '');
    const d = await request(url);
    if (!d || !art.isConnected) return;
    if (!art.classList.contains('video-art')) { enrichCard(art, d); return; }
    const title = $('.title-details', row);
    title.textContent = tmdbLabel(title.textContent, d);
    const detail = $('.diary-title .muted', row);
    if (d.episode && detail) detail.textContent = d.episode;
    if (d.image) {
      const img = new Image();
      img.alt = '';
      img.onload = () => {
        if (!art.isConnected) return;
        art.innerHTML = html`<button class="video-poster" aria-label="Details for ${d.title}"></button>`.s;
        const btn = $('button', art);
        btn.append(img);
        btn.onclick = () => title.click();
      };
      img.src = d.image;
    }
  }
  // Season lookups can take much longer than artwork. Keep their queues
  // separate so a long-running series never blocks visible posters.
  function visibleQueue(limit, fetchItem) {
    const queue = new Set();
    let active = 0, failures = 0;
    function pump() {
      while (active < limit && queue.size && !stopped && failures < 3) {
        const el = queue.values().next().value;
        queue.delete(el);
        observer.unobserve(el);
        if (!el.isConnected) continue;
        active++;
        fetchItem(el).then(() => { failures = 0; }).catch(err => {
          if (controller.signal.aborted) return;
          if (err.code === 422) stopped = true;
          if (err.code === 503) failures++;
          if (!warned) { toast(err.message, true); warned = true; }
        }).finally(() => { active--; pump(); });
      }
    }
    const observer = new IntersectionObserver(entries => {
      for (const entry of entries) {
        if (entry.isIntersecting) queue.add(entry.target);
        else queue.delete(entry.target);
      }
      pump();
    }, { rootMargin: '150px' });
    return {
      observe: el => observer.observe(el),
      clear() { observer.disconnect(); queue.clear(); }
    };
  }
  const posters = visibleQueue(3, load);
  const guides = onProgress && ME.tmdb_configured && visibleQueue(2, async el => {
    el.setAttribute('aria-busy', 'true');
    try {
      const progress = await request('/api/video/guide/' + el.dataset.guideRef + '?progress=1');
      if (progress && !controller.signal.aborted) onProgress(progress);
    } finally {
      el.removeAttribute('aria-busy');
    }
  });
  function observe({reset = false} = {}) {
    if (reset) {
      posters.clear();
      if (guides) guides.clear();
    }
    if (guides) $$('[data-guide-ref]', view).forEach(guides.observe);
    $$('[data-title-source]:not([data-observed])', view).forEach(el => {
      el.dataset.observed = '1';
      if (el.classList.contains('video-art')) {
        const title = $('.diary-title b', el.parentElement);
        const url = titleURL(el.dataset.titleSource + '/' + el.dataset.titleId);
        title.innerHTML = html`<a class="title-details" href="${url}">${title.textContent}</a>`.s;
      }
      if (ME.tmdb_configured) posters.observe(el);
    });
  }
  view._afterAttach = () => {
    observe();
    const detachShelves = bindShelves(view);
    currentCleanup = () => {
      stopped = true;
      posters.clear();
      if (guides) guides.clear();
      controller.abort();
      detachShelves();
    };
  };
  return observe;
}

function bindVideoSearch(form) {
  const find = $('#tmdb-search', form), results = $('#tmdb-results', form);
  if (!find) return;
  const fields = form.elements;
  function reset() {
    delete form.dataset.tmdb;
    results.replaceChildren();
    find.textContent = 'Search TMDB';
  }
  for (const input of [fields.kind, fields.title, fields.year]) input.addEventListener('input', reset);
  find.onclick = async () => {
    reset();
    if (!fields.title.value.trim()) { fields.title.focus(); return; }
    const query = () => new URLSearchParams({ kind: fields.kind.value === 'movie' ? 'movie' : 'tv', q: fields.title.value, year: fields.year.value }).toString();
    const params = query();
    find.disabled = true;
    try {
      const matches = await api('/api/video/search?' + params);
      if (params !== query()) return;
      results.innerHTML = matches.length ? val(matches.map(d => html`<button type="button" class="btn">
        ${d.image ? html`<img src="${d.image}" alt="">` : ''}${d.title}${d.year ? ' (' + d.year + ')' : ''}</button>`)) : 'No matches. You can still add the watch manually.';
      $$('button', results).forEach((btn, i) => btn.onclick = () => {
        const d = matches[i];
        fields.title.value = d.title;
        fields.year.value = d.year || '';
        form.dataset.tmdb = d.id;
        results.replaceChildren();
        find.textContent = 'Matched · Change';
      });
    } catch (err) { toast(err.message, true); }
    finally { find.disabled = false; }
  };
}

async function fetchNowWatching() {
  const shared = activeModule === publicVideoModule;
  const url = (shared ? '/api/video/public/' + encodeURIComponent(VIEW_USER) : '/api/video') + '/now-watching';
  const item = await api(url);
  if (!item) return null;
  if (shared) {
    if (item.image) item.image = url + '/poster';
  } else if (ME.tmdb_configured) {
    // Resolve ID-only scrobbles once per title, without delaying the live indicator.
    const previous = playback?.id === item.id && playback.language === ME.tmdb_language ? playback : null;
    item.language = ME.tmdb_language;
    item.metadata = previous?.metadata || api('/api/video/tmdb/progress/' + item.id).catch(() => null);
    if (previous) Object.assign(item, {title: previous.title, detail: previous.detail, image: previous.image});
  }
  return item;
}

async function enrichNowWatching(metadata) {
  const d = await metadata;
  if (!d || playback?.metadata !== metadata) return;
  playback.title = tmdbLabel(playback.title, d);
  playback.detail = d.episode || playback.detail;
  playback.image = d.image;
  renderNowPlaying();
}

function renderNowWatching(item, side, slot) {
  const hero = $('.video-feature[data-title-source="progress"]');
  const featured = hero && String(item?.id) === hero.dataset.titleId;
  if (hero) {
    const label = $('.feature-label', hero);
    label.textContent = featured ? 'Now watching' : label.dataset.label;
    label.classList.toggle('watching-live', !!featured);
    if (featured) {
      $('.feature-progress i', hero).style.width = item.progress + '%';
      $('.feature-percent', hero).textContent = Math.round(item.progress) + '%';
    }
  }
  const card = compact => {
    if (!item) return '';
    const cls = (compact ? 'side-np' : 'np') + ' watching';
    const contents = html`${item.image ? html`<img src="${item.image}" alt="">` : diaryIcon(item.kind)}
      <div class="watching-copy"><div class="watching-live">Now watching</div>
        <div class="${compact ? 't' : 'title'}">${item.title}</div>
        <div class="muted small">${videoLabel(item)}</div>
        ${item.progress != null ? html`<div class="progress" title="${Math.round(item.progress)}% last reported"><i style="width:${item.progress}%"></i></div>` : ''}
      </div>`;
    return item.id ? html`<a class="${cls}" href="${titleURL('progress/' + item.id)}">${contents}</a>`.s
      : html`<div class="${cls}">${contents}</div>`.s;
  };
  side.innerHTML = card(true);
  if (slot) slot.innerHTML = featured ? '' : card(false);
}
