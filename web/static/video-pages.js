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

function watchEntries(data) {
  if (!data.watches.length) return '';
  return html`<section class="section card">
    <h2>${plural(data.watches.length, 'watch', 'watches')}</h2>
    <p class="muted small">Dates and times use your device’s time zone.</p>
    ${data.watches.map(w => html`<form class="row wrap watch-entry" data-watch="${w.id}">
      <input type="datetime-local" aria-label="Watch date" name="at" step="1" value="${localWatchTime(w.at)}" required>
      <button class="ghost small">Save date</button>
      <button type="button" class="icon-btn" data-remove-watch aria-label="Delete watch">${raw(icons.trash)}</button>
    </form>`)}
  </section>`;
}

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
        ${series ? '' : html`<div class="row wrap"><button class="btn" data-finish>${data.watches.length ? 'Log rewatch' : 'Mark watched'}</button>${data.progress != null ? html`<span>${Math.round(data.progress)}% complete</span>` : ''}</div>`}
      </div>
    </section>
    ${listButtons(item, series, data.tracking)}
    <div class="guide-notice muted small" role="status">${ME.tmdb_configured ? 'Loading TMDB details…' : ''}</div>
    ${series ? html`<div class="series-guide"></div>` : watchEntries(data)}
    ${ME.tmdb_configured ? videoCredits() : ''}`.s;

  const save = async (path, method, body, destination) => {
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
      else await render();
    } catch (err) { toast(err.message, true); }
    finally { view.removeAttribute('aria-busy'); }
  };
  function editList(list, remove, rating) {
    const removingSource = remove && data.list === list && (!series || data.entry.kind === 'show');
    save('library/' + list, remove ? 'DELETE' : 'PUT', { ...item.media, rating }, removingSource ? '/video/' + list : null);
  }
  for (const b of $$('[data-list]', view)) b.onclick = () => editList(b.dataset.list, item[b.dataset.list]);
  $('.title-rating', view).onchange = e => editList('ratings', e.target.value === '0', Number(e.target.value));
  const finish = $('[data-finish]', view);
  if (finish) finish.onclick = () => save('finish/' + ref + '?link=1', 'POST');
  if (series) $('[data-tracking]', view).onchange = e => {
    const state = e.target.value;
    save('tracking/' + ref, 'PUT', {state}, state === 'auto' && ref.startsWith('tracking/') ? '/video/progress' : null);
  };
  for (const form of $$('.watch-entry', view)) {
    const id = form.dataset.watch;
    form.onsubmit = e => {
      e.preventDefault();
      save('history/' + id, 'PATCH', { watched_at: new Date(form.elements.at.value).toISOString() });
    };
    $('[data-remove-watch]', form).onclick = () => {
      if (confirm('Delete this watch?')) save('history/' + id, 'DELETE', undefined, ref === 'history/' + id ? '/video/history' : null);
    };
  }
  const guide = $('.series-guide', view);
  let selectSeason;
  function draw(remote, stale, loading = false) {
    selectSeason = drawEpisodes(guide, ref, data, remote, save, stale, loading);
    selectSeason?.(q);
    if (guide.isConnected) focusGuide(guide, q);
  }
  if (series) {
    draw(null, false, ME.tmdb_configured);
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
    if (series) view._afterAttach = () => focusGuide(guide, q);
    return;
  }
  view._afterAttach = () => {
    const controller = new AbortController();
    currentCleanup = () => controller.abort();
    const notice = $('.guide-notice', view);
    const url = '/api/video/' + (episode ? 'tmdb/' : 'guide/') + ref;
    api(url, { signal: controller.signal }).then(result => {
      if (!view.isConnected || controller.signal.aborted) return;
      const d = episode ? result : result.guide;
      notice.textContent = result?.stale ? 'Showing saved dates because TMDB could not be refreshed.' : '';
      if (!d) return;
      if (series) draw(d, result.stale);
      const hero = $('.title-feature', view);
      if (d.backdrop) hero.insertAdjacentHTML('afterbegin', html`<img src="${d.backdrop}" alt="">`.s);
      if (d.image) hero.insertAdjacentHTML('beforeend', html`<img class="feature-poster" src="${d.image}" alt="">`.s);
      $('h1', hero).textContent = tmdbLabel(name, d);
      if (d.episode) $('.episode-name', hero).textContent = d.episode;
      $('.detail-meta', hero).innerHTML = html`<p>${[...(d.genres || []), d.runtime && d.runtime + ' min', !episode && d.release && releaseDay(d.release), !episode && d.status].filter(Boolean).join(' · ')}</p>
        <p>${d.overview}</p>
        <a href="https://www.themoviedb.org/${d.kind}/${d.id}" target="_blank" rel="noopener">View on TMDB ↗</a>`.s;
    }).catch(err => {
      if (!controller.signal.aborted) {
        notice.textContent = err.message + ' · Showing local records.';
        if (series) draw(null);
      }
    });
  };
}

function drawEpisodes(box, ref, data, remote, save, stale, loading) {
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
    group.episodes.set(ep.number, { aired:!remote, ...match, ...ep, name:ME.tmdb_language && match?.name || ep.name || match?.name });
  }
  const seasons = [...groups.values()].sort((a,b) => (a.n || Infinity) - (b.n || Infinity));
  if (!seasons.length) {
    box.innerHTML = empty('No episodes yet', 'Log an episode in Watch history or connect TMDB for a season guide.').s;
    return;
  }
  for (const s of seasons) s.rows = [...s.episodes.values()].sort((a,b) => a.number-b.number);
  const regular = seasons.filter(s => s.n).flatMap(s => s.rows);
  const aired = regular.filter(ep => ep.aired);
  const watched = aired.filter(ep => ep.plays).length;
  const next = aired.find(ep => !ep.plays);
  const future = regular.filter(ep => ep.date > data.today).sort((a,b) => a.date.localeCompare(b.date))[0];
  const initial = groups.get(next?.season) || groups.get(future?.season) || seasons[0];
  const link = ep => titleURL(ref, true, ep.season, ep.number);
  box.innerHTML = html`<section class="section">
    <div class="section-head"><h2>Episode progress</h2>
      <span class="muted small">${watched} of ${plural(aired.length, remote ? 'aired episode' : 'known episode')}</span></div>
    <div class="progress"><i style="width:${100 * watched / (aired.length || 1)}%"></i></div>
    <div class="row wrap episode-jumps">
      ${next ? html`<a href="${link(next)}">First unwatched · ${epLabel(next.season,next.number)} ${next.name}</a>`
        : remote && !stale && aired.length ? 'Caught up on aired episodes' : ''}
      ${future ? html`<a href="${link(future)}">Next air date · ${releaseDay(future.date)}</a>` : ''}
    </div>
    <nav class="season-tabs" aria-label="Seasons">${seasons.map(s => html`<a href="${titleURL(ref, true, s.n)}" data-season-number="${s.n}">
      ${s.image ? html`<img src="${s.image}" alt="" loading="lazy">` : html`<span class="season-number">${s.n || '★'}</span>`}
      <b>${s.name}</b><span class="small muted">${s.rows.filter(ep => ep.plays).length} / ${s.rows.length} watched</span>
    </a>`)}</nav>
    <div class="season-panel"></div>
  </section>`.s;

  const panel = $('.season-panel', box);
  const tabs = $('.season-tabs', box);
  return (q, inPlace = false) => {
    const selected = (q.has('season') && groups.get(Number(q.get('season')))) || initial;
    const pending = selected.rows.filter(ep => ep.aired && !ep.plays);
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
        ${pending.length ? html`<button class="ghost small" data-season>Mark ${plural(pending.length, 'episode')} watched</button>` : ''}</div>
      ${selected.rows.map(ep => html`<div class="guide-row ${Number(q.get('episode')) === ep.number ? 'selected' : ''}">
        <span class="muted">${epLabel(ep.season,ep.number)}</span>
        <div>${ep.ref ? html`<a href="${titleURL(ep.ref)}"><b>${ep.name || 'Episode ' + ep.number}</b></a>` : html`<b>${ep.name || 'Episode ' + ep.number}</b>`}
          <div class="muted small">${[ep.date ? releaseDay(ep.date) : ep.aired ? '' : 'Air date unknown', ep.runtime && ep.runtime + ' min'].filter(Boolean).join(' · ')}</div></div>
        ${ep.plays ? html`<a href="${titleURL(ep.ref)}" class="seen">✓ ${ep.plays > 1 ? plural(ep.plays,'play') : 'Watched'}</a>`
          : ep.aired ? html`<button class="ghost small" data-episode="${ep.number}">Mark watched</button>` : html`<span class="muted">${ep.date ? 'Upcoming' : 'Undated'}</span>`}
      </div>`)}
      `.s;
    if (inPlace && q.has('episode')) $('.selected', panel)?.scrollIntoView({block:'center'});
    // Don't offer a bulk action until upcoming episodes are identified.
    if (loading) {
      for (const b of $$('button', panel)) b.disabled = true;
      return;
    }
    function log(episodes) {
      const watched_at = new Date().toISOString();
      save('history?unwatched=1','POST',episodes.map(ep => ({...ep.media, watched_at})));
    }
    for (const b of $$('[data-episode]', panel)) b.onclick = () => log([selected.episodes.get(Number(b.dataset.episode))]);
    const all = $('[data-season]', panel);
    if (all) all.onclick = () => {
      if (confirm('Log ' + plural(pending.length,'unwatched episode') + ' from ' + selected.name + ' now?')) log(pending);
    };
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
      ${!ME.tmdb_configured ? html`<a href="/settings?module=video">Connect TMDB in Settings</a> for release dates and season guides.`
        : data.pending.length ? 'Refresh dates to look up ' + plural(data.pending.length,'title') + ' on TMDB. Saved dates stay available between refreshes.'
        : data.tracked ? 'Release dates up to date for ' + plural(data.tracked, 'title') + '.' : 'Add a movie or series to your watchlist to start tracking dates.'}
    </div>
    ${ME.tmdb_configured ? html`<a class="small" href="/settings?module=video">${prefs.auto_calendar ? 'Automatic refresh is on' : 'Set up automatic refresh'}</a>` : ''}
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
