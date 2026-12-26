'use strict';

function titleURL(ref, series = false, season, episode) {
  const q = new URLSearchParams();
  if (series) q.set('series', '1');
  if (season != null) q.set('season', season);
  if (episode) q.set('episode', episode);
  return '/video/title/' + ref + (q.size ? '?' + q : '');
}

function cardURL(e) {
  return titleURL((e.source || 'library') + '/' + e.id, e.series, e.season, e.number);
}

const epLabel = (s, n) => 'S' + String(s).padStart(2, '0') + 'E' + String(n).padStart(2, '0');
// Provider release dates are calendar days, not instants in UTC.
const releaseDay = day => day && dateFmt.format(new Date(day + 'T12:00:00'));

function watchButton(label, attribute, small) {
  const size = small ? 'ghost small' : 'btn';
  return html`<span class="split"><button class="${size}" ${raw(attribute)}>${label}</button><button class="${size}" ${raw(attribute)} data-dated title="Choose the date…" aria-label="${label} on another date">${raw(icons.calendar)}</button></span>`;
}

function watchEntries(data) {
  if (!data.watches.length) return '';
  return html`<section class="section" data-watches="${data.watches.map(w => w.id).join()}">
    <div class="section-head"><h2>${plural(data.watches.length, 'watch', 'watches')}</h2>${data.watches.length > 1 ? selectButton() : ''}</div>
    <div class="title-watches">${data.watches.map(w => html`<div class="diary-row" data-entry="video:${w.id}" data-at="${w.at}">
      ${entryPick('watch on ' + fmtStamp(w.at))}
      <div class="diary-title"><b>${fmtDay(w.at)}</b>${nowSeconds() - w.at < 7 * 86400 ? html`<div class="muted small">${ago(w.at)}</div>` : ''}</div>
      <time>${fmtClock(w.at)}</time>
      <div class="acts">${entryTools('watch on ' + fmtStamp(w.at))}</div>
    </div>`)}</div>
  </section>`;
}

// The guide shown last. Edits reload the page without fetching it again.
let shownGuide = null;

async function pageVideoTitle(view, q, ref) {
  const data = await api('/api/video/title/' + ref);
  const series = data.entry.kind === 'show' || (q.get('series') === '1' && !!data.series);
  const item = series ? data.series : data;
  const name = series ? data.series_title : data.entry.title;
  const episode = !series && data.entry.kind === 'episode';
  const kind = series ? 'TV show' : episode ? 'Episode' : 'Movie';
  const parent = episode && data.series ? titleURL(ref, true, data.media.episode.season || 0, data.media.episode.number)
    : series ? '/video/shows' : episode ? '/video/history' : '/video/movies';
  view.innerHTML = html`
    <nav class="row title-path"><a href="/video">Movies &amp; TV</a><span>›</span>
      <a href="${parent}">${episode && data.series ? 'Series & seasons' : series ? 'TV shows' : episode ? 'Watch history' : 'Movies'}</a>
    </nav>
    <section class="video-feature title-feature" ${coverStyle(name)}>
      <div class="feature-copy">
        <div class="feature-label">${kind}</div>
        <h1 class="page-title">${name}</h1>
        <div class="episode-name">${series ? '' : data.entry.detail}</div>
        <div class="detail-meta"></div>
        ${series ? '' : html`<div class="row wrap">${watchButton(data.watches.length ? 'Log rewatch' : 'Mark watched', 'data-finish')}${data.progress != null ? html`<span>${Math.round(data.progress)}% complete</span>` : ''}</div>`}
      </div>
    </section>
    ${listButtons(item, series, data.tracking)}
    <div class="guide-notice muted small" role="status">${ME.tmdb_configured ? 'Loading TMDB details…' : ''}</div>
    ${series ? html`<div class="series-guide"></div>` : watchEntries(data)}
    ${ME.tmdb_configured ? videoCredits() : ''}`.s;

  // send() reports a failure to its caller, such as a dialog that stays open.
  const send = async (path, method, body, destination) => {
    if (view.hasAttribute('aria-busy')) return;
    view.setAttribute('aria-busy', 'true');
    try {
      const result = await api('/api/video/' + path, { method, body });
      if (!view.isConnected) return;
      toast(result?.episodes != null ? plural(result.episodes, 'episode') + ' logged' : 'Saved');
      if (path.startsWith('finish/') && result?.history_id) destination = titleURL('history/' + result.history_id);
      if (series && ref.startsWith('progress/') && result?.history_id) {
        destination = titleURL('history/' + result.history_id, true, q.get('season'), q.get('episode'));
      }
      if (destination) navigate(destination, true);
      else await refresh();
    } finally { view.removeAttribute('aria-busy'); }
  };
  const save = (...request) => send(...request).catch(err => toast(err.message, true));
  function editList(list, remove, rating) {
    const removingSource = remove && data.list === list && (!series || data.entry.kind === 'show');
    save('library/' + list, remove ? 'DELETE' : 'PUT', { ...item.media, rating }, removingSource ? '/video/' + list : null);
  }
  for (const b of $$('[data-list]', view)) b.onclick = () => editList(b.dataset.list, item[b.dataset.list]);
  $('.title-rating', view).onchange = e => editList('ratings', e.target.value === '0', Number(e.target.value));
  // The date dialog can open before TMDB has answered.
  let foundRelease;
  const released = new Promise(resolve => { foundRelease = resolve; });
  for (const b of $$('[data-finish]', view)) b.onclick = () => {
    const path = 'finish/' + ref + '?link=1';
    if (!b.hasAttribute('data-dated')) return save(path, 'POST');
    openDateDialog({
      title: data.watches.length ? 'Log rewatch' : 'Mark watched', action: 'Add watch', items: [{}], lookup: () => released,
      save: ([{ at }]) => send(path, 'POST', { watched_at: new Date(at * 1000).toISOString() }),
    });
  };
  if (series) $('[data-tracking]', view).onchange = e => {
    const state = e.target.value;
    save('tracking/' + ref, 'PUT', {state}, state === 'auto' && ref.startsWith('tracking/') ? '/video/progress' : null);
  };
  bindSelect(view, $('.title-watches', view));
  const guide = $('.series-guide', view);
  let selectSeason;
  function draw(remote, stale, loading = false) {
    selectSeason = drawEpisodes(guide, ref, data, remote, send, stale, loading, view._keep?.season);
    selectSeason?.(q);
    if (guide.isConnected && !view._keep) focusGuide(guide, q);
  }
  const url = '/api/video/' + (episode ? 'tmdb/' : 'guide/') + ref;
  const known = view._keep && shownGuide?.url === url ? shownGuide.result : null;
  if (series) {
    draw(null, false, ME.tmdb_configured && !known);
    // Season links are real history entries. Reuse this show's guide for
    // clicks and Back/Forward, including while its TMDB request is pending.
    view._onLocationChange = () => {
      if (location.pathname !== '/video/title/' + ref) return false;
      const params = new URLSearchParams(location.search);
      if (data.entry.kind !== 'show' && params.get('series') !== '1') return false;
      q = params;
      selectSeason?.(q, true);
      return true;
    };
  }
  if (!ME.tmdb_configured) {
    if (series && !view._keep) view._afterAttach = () => focusGuide(guide, q);
    return;
  }
  const notice = $('.guide-notice', view);
  function show(result) {
    const d = episode ? result : result?.guide;
    notice.textContent = result?.stale ? 'Showing saved dates because TMDB could not be refreshed.' : '';
    if (!d) return;
    shownGuide = { url, result };
    const release = episode ? d.aired : d.release;
    foundRelease(release);
    if (series) draw(d, result.stale);
    const hero = $('.title-feature', view);
    if (d.backdrop) hero.insertAdjacentHTML('afterbegin', html`<img src="${d.backdrop}" alt="">`.s);
    if (d.image) hero.insertAdjacentHTML('beforeend', html`<img class="feature-poster" src="${d.image}" alt="">`.s);
    $('h1', hero).textContent = tmdbLabel(name, d);
    if (d.episode) $('.episode-name', hero).textContent = d.episode;
    $('.detail-meta', hero).innerHTML = html`<p>${[...(d.genres || []), d.runtime && d.runtime + ' min', release && releaseDay(release), !episode && d.status].filter(Boolean).join(' · ')}</p>
      <p>${d.overview}</p>
      <a href="https://www.themoviedb.org/${d.kind}/${d.id}" target="_blank" rel="noopener">View on TMDB ↗</a>`.s;
  }
  if (known) { show(known); return; }
  view._afterAttach = () => {
    const controller = new AbortController();
    currentCleanup = () => controller.abort();
    api(url, { signal: controller.signal }).then(result => {
      if (view.isConnected && !controller.signal.aborted) show(result);
    }).catch(err => {
      if (!controller.signal.aborted) {
        notice.textContent = err.message + ' · Showing local records.';
        if (series) draw(null);
      }
    });
  };
}

function drawEpisodes(box, ref, data, remote, send, stale, loading, shown) {
  const groups = new Map();
  const season = n => {
    if (!groups.has(n)) groups.set(n, { n, name: n ? 'Season ' + n : 'Specials', episodes: new Map() });
    return groups.get(n);
  };
  for (const s of remote?.seasons || []) {
    const group = season(s.number);
    group.image = s.image;
    if (s.name) group.name = s.name;
    for (const ep of s.episodes || []) {
      group.episodes.set(ep.episode_number, {
        name: ep.name, number: ep.episode_number, season: s.number, date: ep.air_date, runtime: ep.runtime,
        aired: !!ep.air_date && ep.air_date <= data.today,
        media: {show: data.series.media.show, episode: {season:s.number, number:ep.episode_number, title:ep.name, ids:{tmdb:ep.id}}},
      });
    }
  }
  for (const ep of data.episodes) {
    const group = season(ep.season);
    const match = group.episodes.get(ep.number);
    group.episodes.set(ep.number, { aired:!remote, ...match, ...ep, runtime: match?.runtime, name:ME.tmdb_language && match?.name || ep.name || match?.name });
  }
  const seasons = [...groups.values()].sort((a,b) => (a.n || Infinity) - (b.n || Infinity));
  if (!seasons.length) {
    box.innerHTML = empty('No episodes yet', 'Log an episode or connect TMDB for a season guide.').s;
    return;
  }
  for (const s of seasons) s.rows = [...s.episodes.values()].sort((a,b) => a.number-b.number);
  const regular = seasons.filter(s => s.n).flatMap(s => s.rows);
  const aired = regular.filter(ep => ep.aired);
  const watched = aired.filter(ep => ep.plays).length;
  const next = aired.find(ep => !ep.plays);
  const future = regular.filter(ep => ep.date > data.today).sort((a,b) => a.date.localeCompare(b.date))[0];
  const initial = groups.get(Number(shown ?? NaN)) || groups.get(next?.season) || groups.get(future?.season) || seasons[0];
  const link = ep => titleURL(ref, true, ep.season, ep.number);
  const unseen = aired.filter(ep => !ep.plays), seen = seasons.flatMap(s => s.rows).filter(ep => ep.plays);
  const dates = episodes => episodes.map(ep => ({ ep, ref: ep.plays && 'video:' + ep.watches[0].id, at: ep.watches?.[0]?.at, release: ep.date, runtime: ep.runtime }));
  const log = items => send('history?unwatched=1', 'POST', items.map(({ ep, at }) => ({ ...ep.media, watched_at: new Date(at * 1000).toISOString() })));
  const mark = episodes => openDateDialog({
    title: 'Mark ' + plural(episodes.length, 'episode') + ' watched', action: 'Mark watched', items: dates(episodes), save: log,
  });
  // Rewatches keep their dates. Only the latest watch of each episode moves.
  const redate = episodes => openDateDialog({
    title: 'Change date of ' + plural(episodes.length, 'episode'), action: 'Save', editing: true, items: dates(episodes),
    save: async items => { await moveEntries(items); toast(plural(items.length, 'episode') + ' changed'); refresh(); },
  });
  const unwatch = episodes => {
    const watches = episodes.flatMap(ep => ep.watches.map(w => ({ ref: 'video:' + w.id, at: w.at })));
    deleteEntries(watches, `Mark ${plural(episodes.length, 'episode')} as unwatched? This deletes ${plural(watches.length, 'watch', 'watches')}.`);
  };
  box.innerHTML = html`<section class="section" data-watches="${seen.flatMap(ep => ep.watches.map(w => w.id)).join()}">
    <div class="section-head"><h2>Episode progress</h2>
      <span class="muted small">${watched} of ${plural(aired.length, remote ? 'aired episode' : 'known episode')}</span></div>
    <div class="progress"><i style="width:${100 * watched / (aired.length || 1)}%"></i></div>
    <div class="row wrap episode-jumps">
      ${next ? html`<a href="${link(next)}">First unwatched · ${epLabel(next.season,next.number)} ${next.name}</a>`
        : remote && !stale && aired.length ? 'Caught up on aired episodes' : ''}
      ${future ? html`<a href="${link(future)}">Next air date · ${releaseDay(future.date)}</a>` : ''}
    </div>
    ${loading ? '' : html`<div class="row wrap show-actions">
      ${unseen.length ? html`<button class="btn small" data-show="mark">Mark ${plural(unseen.length, 'episode')} watched…</button>` : ''}
      ${seen.length > 1 ? html`<button class="btn small" data-show="redate">Change watch dates…</button>` : ''}
    </div>`}
    <nav class="season-tabs" aria-label="Seasons">${seasons.map(s => html`<a href="${titleURL(ref, true, s.n)}" data-season-number="${s.n}">
      ${s.image ? html`<img src="${s.image}" alt="" loading="lazy">` : html`<span class="season-number">${s.n || '★'}</span>`}
      <b>${s.name}</b><span class="small muted">${s.rows.filter(ep => ep.plays).length} / ${s.rows.length} watched</span>
    </a>`)}</nav>
    <div class="season-panel"></div>
  </section>`.s;

  for (const b of $$('[data-show]', box)) b.onclick = () => b.dataset.show === 'mark' ? mark(unseen) : redate(seen);
  const panel = $('.season-panel', box);
  const tabs = $('.season-tabs', box);
  return (q, inPlace = false) => {
    const selected = (q.has('season') && groups.get(Number(q.get('season')))) || initial;
    selection?.close();
    const pending = selected.rows.filter(ep => ep.aired && !ep.plays);
    const done = selected.rows.filter(ep => ep.plays);
    const tab = $(`[data-season-number="${selected.n}"]`, tabs);
    $('[aria-current]', tabs)?.removeAttribute('aria-current');
    tab.setAttribute('aria-current', 'page');
    if (inPlace) {
      // A shorter season can otherwise pull the whole page up when the
      // browser clamps the scroll position to the new document height.
      const below = document.documentElement.scrollHeight - scrollY - innerHeight;
      panel.style.minHeight = Math.max(0, panel.offsetHeight - below) + 'px';
      if (tab.offsetLeft < tabs.scrollLeft) tabs.scrollLeft = tab.offsetLeft;
      else if (tab.offsetLeft + tab.offsetWidth > tabs.scrollLeft + tabs.clientWidth)
        tabs.scrollLeft = tab.offsetLeft + tab.offsetWidth - tabs.clientWidth;
    }
    panel.innerHTML = html`
      <div class="row wrap season-heading"><h2>${selected.name}</h2><span class="spacer"></span>
        ${pending.length ? html`<button class="ghost small" data-season="mark">Mark ${plural(pending.length, 'episode')} watched…</button>` : ''}
        ${done.length ? html`<button class="ghost small" data-season="redate">Change dates…</button>` : ''}
        ${pending.length + done.length > 1 ? selectButton() : ''}</div>
      ${selected.rows.map(ep => html`<div class="guide-row ${Number(q.get('episode')) === ep.number ? 'selected' : ''}" data-number="${ep.number}">
        ${ep.plays || ep.aired ? entryPick(epLabel(ep.season, ep.number)) : ''}
        <span class="muted">${epLabel(ep.season,ep.number)}</span>
        <div>${ep.ref ? html`<a href="${titleURL(ep.ref)}"><b>${ep.name || 'Episode ' + ep.number}</b></a>` : html`<b>${ep.name || 'Episode ' + ep.number}</b>`}
          <div class="muted small">${[ep.date ? releaseDay(ep.date) : ep.aired ? '' : 'Air date unknown', ep.runtime && ep.runtime + ' min'].filter(Boolean).join(' · ')}</div></div>
        ${ep.plays ? html`<span class="row seen-on"><a href="${titleURL(ep.ref)}" class="seen">✓ ${ep.plays > 1 ? plural(ep.plays,'play') : 'Watched'}<small title="${fmtStamp(ep.watches[0].at)}">${fmtDate(ep.watches[0].at)}</small></a>
            <button class="icon-btn" data-redate title="Change date" aria-label="Change date of ${epLabel(ep.season, ep.number)}">${raw(icons.pencil)}</button></span>`
          : ep.aired ? watchButton('Mark watched', 'data-episode', true) : html`<span class="muted">${ep.date ? 'Upcoming' : 'Undated'}</span>`}
      </div>`)}
      `.s;
    if (inPlace && q.has('episode')) $('.selected', panel)?.scrollIntoView({block:'center'});
    // Don't offer a bulk action until upcoming episodes are identified.
    if (loading) {
      for (const b of $$('button', panel)) b.disabled = true;
      return;
    }
    const episodeOf = el => selected.episodes.get(Number(el.closest('.guide-row').dataset.number));
    for (const b of $$('[data-episode]', panel)) b.onclick = () => {
      const ep = episodeOf(b);
      if (b.hasAttribute('data-dated')) mark([ep]); else log([{ ep, at: nowSeconds() }]).catch(err => toast(err.message, true));
    };
    for (const b of $$('[data-redate]', panel)) b.onclick = () => redate([episodeOf(b)]);
    for (const b of $$('[data-season]', panel)) b.onclick = () => b.dataset.season === 'mark' ? mark(pending) : redate(done);
    const seenRow = row => episodeOf(row).plays;
    bindSelect(panel, panel, [
      ['Mark watched', rows => mark(rows.map(episodeOf)), 'primary', row => !seenRow(row)],
      ['Change date', rows => redate(rows.map(episodeOf)), 'btn', seenRow],
      ['Mark unwatched', rows => unwatch(rows.map(episodeOf)), 'danger', seenRow],
    ]);
  };
}

function focusGuide(box, q) {
  const tab = $('[aria-current]', box);
  if (!tab) return;
  tab.parentElement.scrollLeft = tab.offsetLeft - tab.parentElement.offsetLeft;
  if (q.has('episode')) $('.selected', box)?.scrollIntoView({block:'center'});
  else if (q.has('season')) tab.scrollIntoView({block:'center'});
}

async function pageVideoCalendar(view, q) {
  const month = q.get('month');
  const [data, prefs] = await Promise.all([
    api('/api/video/calendar' + (month ? '?month=' + encodeURIComponent(month) : '')),
    api('/api/video/preferences')
  ]);
  const [year, index] = data.month.split('-').map(Number);
  const pivot = delta => new Date(year, index - 1 + delta, 1, 12);
  const url = delta => '/video/calendar?month=' + isoDate(pivot(delta)).slice(0,7);
  const events = new Map();
  for (const e of data.events) {
    if (!events.has(e.date)) events.set(e.date, []);
    events.get(e.date).push(e);
  }
  const days = new Date(year, index, 0).getDate();
  const start = (pivot(0).getDay() + 6) % 7;
  const eventURL = e => titleURL(e.ref, e.kind === 'show', e.season, e.number);
  view.innerHTML = html`<div class="page-head">
    <div><h1 class="page-title">Release calendar</h1><div class="page-sub">Watchlisted movies and shows you’ve saved or started</div></div>
    ${ME.tmdb_configured && data.pending.length ? html`<button class="primary" data-sync>Refresh dates</button>` : ''}
    </div>
    <div class="calendar-notice muted small" role="status">
      ${!ME.tmdb_configured ? html`<a href="/settings/video?module=video">Connect TMDB in Settings</a> for release dates and season guides.`
        : data.pending.length ? 'Refresh dates to look up ' + plural(data.pending.length,'title') + ' on TMDB. Saved dates stay available between refreshes.'
        : data.tracked ? 'Release dates up to date for ' + plural(data.tracked, 'title') + '.' : 'Add a movie or series to your watchlist to start tracking dates.'}
    </div>
    ${ME.tmdb_configured ? html`<a class="small" href="/settings/video?module=video">${prefs.auto_calendar ? 'Automatic refresh is on' : 'Set up automatic refresh'}</a>` : ''}
    <div class="row wrap calendar-nav"><h2>${monthFmt.format(pivot(0))}</h2><span class="muted small">${plural(data.events.length,'release')}</span><span class="spacer"></span>
      <a class="btn small" href="/video/calendar">Today</a>
      <a class="icon-btn" href="${url(-1)}" aria-label="Previous month">${raw(icons.left)}</a>
      <a class="icon-btn" href="${url(1)}" aria-label="Next month">${raw(icons.right)}</a>
    </div>
    <div class="release-grid">
      ${WD.map(d => html`<b class="weekday">${d}</b>`)}
      ${Array.from({ length:days }, (_,i) => {
        const date = data.month + '-' + String(i+1).padStart(2,'0');
        const entries = events.get(date) || [];
        return html`<section class="release-day ${entries.length ? 'has-releases' : ''} ${date === data.today ? 'today' : ''}" ${!i ? raw('style="grid-column-start:' + (start+1) + '"') : ''}>
          <time datetime="${date}"><span>${i+1}</span> ${WD[(start+i)%7]}</time>
          ${entries.map(e => html`<a class="release-event ${e.kind}" href="${eventURL(e)}">
            ${e.image ? html`<img loading="lazy" src="${e.image}" alt="">` : ''}
            <div><small>${e.kind === 'show' ? epLabel(e.season,e.number) : 'Movie'}${e.watched ? ' ✓' : ''}</small>
              <b>${e.title}</b><span>${e.name}</span></div></a>`)}
        </section>`;
      })}
    </div>
    ${data.events.length ? '' : empty('No saved releases for this month')}
    ${ME.tmdb_configured ? videoCredits() : ''}`.s;
  const button = $('[data-sync]', view);
  if (!button) return;
  const notice = $('.calendar-notice', view);
  const controller = new AbortController();
  let leaving = false;
  view._afterAttach = () => { currentCleanup = () => { leaving = true; controller.abort(); }; };
  button.onclick = async () => {
    button.textContent = 'Stop refresh';
    button.onclick = () => controller.abort();
    const queue = [...data.pending];
    let done = 0, failed = 0, problem = '';
    const progress = () => { notice.textContent = 'Checking TMDB · ' + done + ' of ' + data.pending.length; };
    progress();
    const worker = async () => {
      while (queue.length && !controller.signal.aborted && !problem) {
        try {
          const result = await api('/api/video/guide/' + queue.shift() + '?sync=1', {signal:controller.signal});
          if (!result.fresh) failed++;
        } catch (err) {
          if (controller.signal.aborted) return;
          if (err.code !== 404) problem = err.message;
          failed++;
        }
        done++;
        progress();
      }
    };
    await Promise.all([worker(), worker()]);
    if (leaving || !view.isConnected) return;
    if (failed || controller.signal.aborted) toast(problem || (done - failed) + ' titles updated · ' + (data.pending.length - done + failed) + ' remaining', !!failed);
    else toast('Release dates updated');
    render();
  };
}
