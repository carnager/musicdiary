'use strict';

const trackingStates = { watching: 'Watching', paused: 'Paused', completed: 'Completed', dropped: 'Dropped' };

function trackingSelect(state, title) {
  return html`<select aria-label="Tracking status for ${title}" data-tracking>
    <option value="auto">Automatic</option>
    ${Object.entries(trackingStates).map(([key, label]) => html`<option value="${key}" ${key === state ? raw('selected') : ''}>${label}</option>`)}
  </select>`;
}

function catchUpTime(minutes, unknown) {
  if (!minutes && unknown) return 'Unknown';
  const hours = Math.floor(minutes / 60);
  return [hours ? fmt(hours) + 'h' : '', minutes % 60 || !hours ? minutes % 60 + 'm' : ''].filter(Boolean).join(' ') + (unknown ? '+' : '');
}

function progressRow(show) {
  const {ref, title} = show;
  const [source, id] = ref.split('/');
  // An episode can be the local reference. Look up the series poster
  // independently of the season guide when we don't already have one.
  const lookup = show.image ? '' : html`data-series data-title-source="${source}" data-title-id="${id}"`;
  const guide = !show.guide || show.stale ? html`data-guide-ref="${ref}"` : '';
  return html`<article class="show-progress" data-ref="${ref}" ${lookup} ${guide}>
    <a class="cover" href="${titleURL(ref, true)}" ${coverStyle(title)} aria-label="Open ${title}">
      <span class="cover-name">${title}</span>
      ${show.image ? html`<img loading="lazy" src="${show.image}" alt="">` : ''}
    </a>
    <div class="show-copy">${progressDetails(show)}</div>
    ${trackingSelect(show.tracking, title)}
  </article>`;
}

function progressDetails(show) {
  const {ref, title, next, upcoming, watched, aired, remaining} = show;
  const url = ep => titleURL(ref, true, ep?.season, ep?.number);
  const label = ep => epLabel(ep.season, ep.number) + (ep.name ? ' · ' + ep.name : '');
  const summary = show.guide ? aired ? fmt(watched) + ' of ' + plural(aired, 'aired episode') : 'No aired episodes listed'
    : plural(watched,'episode') + ' watched locally';
  return html`
      <div class="row wrap"><a class="show-name tile-title" href="${url()}">${title}</a>
        <span class="tag">${trackingStates[show.state] || 'Planned'}</span>
        ${show.status ? html`<span class="small muted">${show.status}</span>` : ''}
      </div>
      <div class="small muted">${summary}${show.stale && show.guide ? ' · Saved dates' : ''}
        ${remaining ? ' · ' + fmt(remaining) + ' left · ' + catchUpTime(show.minutes, show.unknown) : ''}
        ${show.caught_up ? html`<b class="caught-up">✓ Caught up</b>` : ''}
        <span class="guide-loading"> · Checking air dates…</span>
      </div>
      ${aired ? html`<progress value="${watched}" max="${aired}" aria-label="${summary}"></progress>` : ''}
      ${next ? html`<div class="row wrap"><a class="show-next" href="${url(next)}">Next to watch · ${label(next)}</a>${watchButton('Mark watched', 'data-next', true)}</div>` : ''}
      ${upcoming ? html`<a class="small muted" href="${url(upcoming)}">Airs ${releaseDay(upcoming.date)} · ${label(upcoming)}</a>` : ''}`;
}

function progressOverview(shows) {
  const watching = shows.filter(s => s.state === 'watching');
  const sum = key => watching.reduce((n, s) => n + s[key], 0);
  const unknown = sum('unknown');
  const missing = shows.filter(s => ['watching', 'planned'].includes(s.state) && (!s.guide || s.stale)).length;
  const known = watching.some(s => s.guide);
  return html`
    <div class="stats cols-4">
      ${statCard('Watching', fmt(watching.length))}
      ${statCard('Caught up', known ? fmt(watching.filter(s => s.caught_up).length) : '—')}
      ${statCard('Episodes left', known ? fmt(sum('remaining')) : '—')}
      ${statCard('Catch-up time', known ? catchUpTime(sum('minutes'), unknown) : '—')}
    </div>
    <div class="progress-note muted small">
      ${!ME.tmdb_configured ? html`<a href="/settings/video?module=video">Connect TMDB</a> for episode counts, air dates and catch-up times.`
        : missing ? html`${plural(missing,'show')} with missing or older guides. Totals use available dates. <a href="/video/calendar">Refresh dates</a>` : ''}
      ${unknown ? 'Runtime missing for ' + plural(unknown,'episode') + '.' : ''}
    </div>`;
}

async function pageVideoProgress(view, q) {
  const shows = await api('/api/video/tracking');
  const filters = {
    all: 'All shows', watching: 'Watching', behind: 'Episodes to watch', caught: 'Caught up',
    upcoming: 'Upcoming', planned: 'Planned', paused: 'Paused', completed: 'Completed', dropped: 'Dropped', ended: 'Ended'
  };
  const filter = Object.hasOwn(filters, q.get('filter')) ? q.get('filter') : 'all';
  const sort = q.get('sort') || 'active';
  const matches = s => {
    switch (filter) {
      case 'all': return true;
      case 'behind': return s.state === 'watching' && s.remaining > 0;
      case 'caught': return s.caught_up;
      case 'upcoming': return !!s.upcoming;
      case 'ended': return s.ended;
      default: return s.state === filter;
    }
  };
  const rank = s => s.state === 'watching' ? (s.next ? 0 : 1) : s.state === 'planned' ? 2 : 3;
  const rows = shows.filter(matches).sort((a,b) => {
    if (sort === 'title') return a.title.localeCompare(b.title);
    if (sort === 'date') return (a.upcoming?.date || 'z').localeCompare(b.upcoming?.date || 'z');
    if (sort === 'remaining') return b.remaining - a.remaining;
    return rank(a) - rank(b);
  });
  const options = (values, selected) => Object.entries(values).map(([k, v]) =>
    html`<option value="${k}" ${k === selected ? raw('selected') : ''}>${v}</option>`);
  view.innerHTML = html`<div class="page-head">
    <div><h1 class="page-title">TV progress</h1><div class="page-sub">Catch-up totals for shows you’re watching · Regular episodes only</div></div>
    <a class="btn" href="/video/calendar">Release calendar</a>
    </div>
    <div class="progress-overview">${progressOverview(shows)}</div>
    ${shows.length ? html`<div class="row wrap video-filter">
      <input type="search" aria-label="Search tracked shows" placeholder="Find a show" value="${q.get('q')}">
      <select aria-label="Filter shows" name="filter">${options(filters,filter)}</select>
      <select aria-label="Sort shows" name="sort">${options({active:'Watching first',title:'Title',date:'Next air date',remaining:'Most left'},sort)}</select>
    </div>
    <div class="small muted" role="status" data-count></div>
    <section class="progress-list"></section>`
      : empty('No shows tracked yet','Log an episode or add a series to your watchlist to get started.')}`.s;
  const byRef = new Map(shows.map(show => [show.ref, show]));
  const observe = setupTMDB(view, progress => {
    const show = byRef.get(progress.ref);
    // Keep the existing row order and controls while guides arrive. Clear
    // old optional links when an updated schedule no longer includes them.
    Object.assign(show, {next: null, upcoming: null}, progress);
    $('.progress-overview', view).innerHTML = progressOverview(shows).s;
    const index = rows.indexOf(show);
    if (index >= 0 && !matches(show)) {
      rows.splice(index, 1);
      draw();
      return;
    }
    const copy = $(`[data-ref="${show.ref}"] .show-copy`, view);
    if (copy) copy.innerHTML = progressDetails(show).s;
  });
  if (!shows.length) return;
  const search = $('input[type=search]', view);
  const list = $('.progress-list', view);
  list.addEventListener('error', e => {
    if (e.target.matches('.cover img')) e.target.remove();
  }, true);
  let limit = Math.max(30, Math.min(rows.length, Number(q.get('limit')) || 0));
  const remember = () => history.replaceState(null, '', '/video/progress' + (q.size ? '?' + q : ''));
  function draw() {
    const term = search.value.trim().toLowerCase();
    const results = rows.filter(s => s.title.toLowerCase().includes(term));
    $('[data-count]', view).textContent = plural(results.length, 'show');
    list.innerHTML = html`${results.length ? results.slice(0,limit).map(progressRow) : empty('No matching shows', 'Try another filter or search.')}
      ${results.length > limit ? html`<button class="btn" data-more>Load more</button>` : ''}`.s;
    if (view.isConnected) observe({reset: true});
    $('[data-more]',list)?.addEventListener('click', () => {
      limit += 30;
      q.set('limit', limit);
      remember();
      draw();
    });
  }
  // Log the next episode without opening the show.
  list.onclick = async e => {
    const button = e.target.closest('[data-next]');
    if (!button) return;
    const show = byRef.get(button.closest('[data-ref]').dataset.ref), { season, number, name } = show.next;
    const log = async at => {
      const { series } = await api('/api/video/title/' + show.ref);
      await api('/api/video/history?unwatched=1', { method: 'POST', body: [{
        show: series.media.show, episode: { season, number, title: name }, watched_at: new Date(at * 1000).toISOString(),
      }] });
      toast(`${show.title} ${epLabel(season, number)} logged`);
      if (view.isConnected) await refresh();
    };
    if (button.hasAttribute('data-dated')) {
      openDateDialog({ title: `Mark ${epLabel(season, number)} watched`, action: 'Mark watched', items: [{ release: show.next.date }], save: ([{ at }]) => log(at) });
      return;
    }
    button.disabled = true;
    try { await log(nowSeconds()); } catch (err) { toast(err.message, true); button.disabled = false; }
  };
  search.oninput = () => {
    if (search.value) q.set('q',search.value); else q.delete('q');
    remember();
    draw();
  };
  for (const select of $$('.video-filter select',view)) select.onchange = () => {
    q.set(select.name,select.value);
    q.delete('limit');
    navigate('/video/progress?' + q);
  };
  list.onchange = async e => {
    const select = e.target;
    const ref = select.closest('[data-ref]').dataset.ref;
    select.disabled = true;
    try {
      await api('/api/video/tracking/' + ref, {method:'PUT', body:{state:select.value}});
      if (view.isConnected) await render();
    } catch (err) {
      select.value = shows.find(s => s.ref === ref).tracking || 'auto';
      select.disabled = false;
      toast(err.message, true);
    }
  };
  draw();
}
