'use strict';

// Running times come from saved TMDB guides. The pages that need them look up
// missing ones, each title once until the next reload.
const lookedUp = new Set();
const autoLookups = 40;
const lookupKey = ref => ME.tmdb_language + ' ' + ref;
const missingRuntimes = refs => refs.filter(ref => !lookedUp.has(lookupKey(ref)));

// A total without some running times is a lower bound.
const partial = t => t.untimed ? '+' : '';
const watchTime = t => !t.seconds && t.untimed ? '—' : html`${fmtDur(t.seconds)}${partial(t)}`;
const watchTimeText = t => !t.seconds && t.untimed ? '—' : fmtDurText(t.seconds) + partial(t);

function runtimeNote(refs, untimed) {
  const count = missingRuntimes(refs).length;
  return html`<div class="runtime-note muted small" role="status">
    ${!ME.tmdb_configured ? html`<a href="/settings/video?module=video">Connect TMDB</a> for watch time, genres and posters.`
      : count > autoLookups ? html`Running times are missing for ${plural(count, 'title')}. <button class="ghost small" data-lookup>Look them up</button>`
      : count ? 'Looking up running times…'
      : untimed ? `Watch time leaves out ${plural(untimed, 'play')} with an unknown running time.` : ''}
  </div>`;
}

function bindRuntimes(view, refs) {
  const queue = missingRuntimes(refs);
  if (!queue.length) return;
  const note = $('.runtime-note', view), total = queue.length;
  const controller = new AbortController();
  let done = 0, found = 0, problem = '';
  const progress = () => { note.textContent = `Looking up running times · ${done} of ${total}`; };
  async function worker() {
    while (queue.length && !controller.signal.aborted && !problem) {
      const ref = queue.shift();
      try {
        await api('/api/video/guide/' + ref + '?sync=1', { signal: controller.signal });
        lookedUp.add(lookupKey(ref));
        found++;
      } catch (err) {
        if (controller.signal.aborted) return;
        if (err.code === 404) lookedUp.add(lookupKey(ref));
        else problem = err.message;
      }
      done++;
      progress();
    }
  }
  async function start() {
    progress();
    await Promise.all([worker(), worker()]);
    if (controller.signal.aborted) return;
    if (found || !problem) refresh();
    else note.innerHTML = html`${problem} <button class="ghost small" data-retry>Try again</button>`.s;
    const retry = $('[data-retry]', note);
    if (retry) retry.onclick = () => refresh();
  }
  const button = $('[data-lookup]', note);
  if (button) button.onclick = start;
  view._afterAttach = () => {
    currentCleanup = () => controller.abort();
    if (!button) start();
  };
}

const rankURL = r => titleURL(r.ref, r.kind === 'show');
const rankPlays = r => plural(r.count, r.kind === 'show' ? 'episode' : 'play');
const rankCover = r => html`<span class="cover" ${coverStyle(r.name)} aria-hidden="true">
  <span class="cover-name">${r.name}</span>
  ${r.rating ? html`<span class="cover-rating">★ ${r.rating}/10</span>` : ''}
  ${r.image ? html`<img src="${r.image}" loading="lazy" alt="">` : ''}
</span>`;

function rankTile(r, detail) {
  return html`<a href="${rankURL(r)}" class="video-tile" title="${r.name}">${rankCover(r)}
    <span class="tile-caption"><b class="tile-title">${r.name}</b><span class="tile-detail small muted">${detail}</span></span></a>`;
}

function rankCard(label, r, detail) {
  return html`<a class="hl-card" href="${rankURL(r)}">${rankCover(r)}
    <div style="min-width:0"><div class="k">${label}</div><div class="n">${r.name}</div><div class="s">${detail}</div></div></a>`;
}

function seriesRanks(series) {
  const most = Math.max(...series.map(s => s.count), 1);
  return series.map((s, i) => html`<a class="series-rank" href="${rankURL(s)}">
    <span class="muted">${i + 1}</span>
    <div>${s.name}<div class="progress"><i style="width:${100 * s.count / most}%"></i></div></div>
    <span class="rank-total"><b>${fmt(s.count)}</b>${s.seconds ? html`<small class="muted">${fmtDurText(s.seconds)}</small>` : ''}</span></a>`);
}

const activityChart = (buckets, unit, h) => barChart(
  buckets.map(b => ({ ...b, tip: b.label + ' · ' + plural(b.movies, 'movie') + ' · ' + plural(b.episodes, 'episode') })),
  { unit: 'label', noun: 'play', h, link: b => '/video/history?period=' + unit + '&date=' + b.date });

async function pageVideoReports(view, q, path) {
  const period = path || q.get('period') || 'week';
  const date = q.get('date') || '';
  const params = new URLSearchParams({ period: Object.hasOwn(reportKinds, period) ? period : 'week' });
  if (date) params.set('date', date);
  const rep = await api('/api/video/report?' + params);
  const { range: r, current: c, previous: p, series, movies, genres, release, habits, busiest, binge, months } = rep;
  const href = (per, day) => '/video/reports/' + per + (day ? '?date=' + encodeURIComponent(day) : '');
  const day = d => dateFmt.format(new Date(d + 'T12:00'));
  const compare = (label, key, cls) => statCard(label, fmt(c[key]), c[key], p[key], cls, fmt(p[key]));
  // Mostly unknown running times would make the comparison meaningless.
  const timed = [c, p].every(t => t.untimed <= t.plays / 10);
  const newest = rep.new_titles.filter(t => t.count > 0);
  const favourite = [...series, ...movies].filter(t => t.new).sort((a, b) => b.count - a.count || (b.rating || 0) - (a.rating || 0))[0];
  const banner = [...series, ...movies].find(t => t.image);
  const mostGenre = genres[0]?.plays || 1;
  const chips = c.plays ? [
    html`<b>${habits.day_part}</b> ${pct(habits.day_part_share)}`,
    habits.weekend_share > 0 && html`Weekend <b>${pct(habits.weekend_share)}</b>`,
    c.rewatches > 0 && html`Rewatches <b>${fmt(c.rewatches)}</b>`,
    html`Streak <b>${plural(rep.longest_streak, 'day')}</b>`,
    genres[0] && html`<b>${genres[0].name}</b> ${pct(genres[0].plays / c.plays)}`,
    release && html`Avg release year <b>${release.average}</b>`,
  ].filter(Boolean) : [];

  view.innerHTML = html`<div class="video-report">
    ${reportHead(r, date, href, 'Weekly, monthly & yearly viewing recaps')}
    <div class="rep-hero">
      ${banner ? html`<div class="bg" style="background-image:url('${banner.image}')"></div>` : ''}
      <div class="in">
        <div class="row wrap" style="align-items:flex-start">
          <div><div class="kicker">${reportKinds[r.period]}</div><h1>${r.label}</h1></div>
          <span class="spacer"></span>
          ${c.plays ? html`<button class="primary small" id="rep-card">Download card</button>` : ''}
        </div>
        ${chips.length ? html`<div class="rep-chips">${chips.map(chip => html`<span class="rep-chip">${chip}</span>`)}</div>` : ''}
      </div>
    </div>
    <div class="stats">
      ${statCard('Watch time', watchTime(c), c.seconds, timed ? p.seconds : undefined, 'accent', watchTimeText(p))}
      ${compare('Movies', 'movies')}${compare('Episodes', 'episodes')}${compare('Series', 'series')}
      ${compare('New titles', 'new', 'new')}${compare('Active days', 'days')}
    </div>
    ${runtimeNote(rep.pending, c.untimed)}
    ${!c.plays ? html`<div class="card section">${empty('No watches in this period', 'Try stepping to an earlier week, month, or year.')}</div>` : html`
      <section class="section"><div class="hl-grid">
        ${series[0] ? rankCard('#1 Series', series[0], rankPlays(series[0]) + (series[0].seconds ? ' · ' + fmtDurText(series[0].seconds) : '')) : ''}
        ${movies[0] ? rankCard(movies[0].count > 1 ? '#1 Movie' : movies[0].rating ? 'Top rated movie' : 'Latest movie', movies[0], movies[0].count > 1 || !movies[0].rating ? rankPlays(movies[0]) : `★ ${movies[0].rating}/10`) : ''}
        ${binge ? rankCard('Biggest binge', binge.top, `${plural(binge.plays, 'episode')} on ${new Date(binge.date + 'T12:00').toLocaleDateString(undefined, { day: 'numeric', month: 'short' })}`) : ''}
        ${favourite ? rankCard('Top discovery', favourite, html`<span class="tag new">new</span> ${rankPlays(favourite)}`) : ''}
      </div></section>

      <div class="grid-2 section">
        <section class="card">
          <div class="section-head"><h2>Activity</h2><span class="faint small">${rep.per_day.toFixed(1)} per day avg</span></div>
          ${activityChart(rep.buckets, r.bucket, 175)}
        </section>
        <section class="card">
          <div class="section-head"><h2>Viewing rhythm</h2><span class="faint small">Completions · ${ME.timezone}</span></div>
          ${heatmap(rep.clock)}
          <div class="facts" style="margin-top:12px">
            <div class="fact"><div class="k">Busiest day</div><div class="v">${day(busiest.date)} <span class="faint small">${plural(busiest.plays, 'play')}</span></div></div>
            <div class="fact"><div class="k">Per active day</div><div class="v">${c.seconds ? fmtDurText(c.seconds / c.days) + partial(c) : plural(Math.round(c.plays / c.days), 'play')}</div></div>
          </div>
        </section>
      </div>

      ${months ? html`<section class="section">
        <div class="section-head"><h2>Title of the month</h2><span class="faint small">Click a month for its full report</span></div>
        <div class="month-grid">${months.map(m => m.top ? html`<a class="mcard" href="${href('month', m.month + '-01')}">${rankCover(m.top)}
            <div style="min-width:0"><div class="m">${m.label}</div><div class="n">${m.top.name}</div><div class="s">${rankPlays(m.top)} · ${m.seconds ? fmtDurText(m.seconds) : plural(m.plays, 'play')} total</div></div></a>`
          : html`<div class="mcard"><div><div class="m">${m.label}</div><div class="s">No watches</div></div></div>`)}</div>
      </section>` : ''}

      <div class="grid-2 section">
        <section class="card"><div class="section-head"><h2>Most watched series</h2></div>
          ${series.length ? seriesRanks(series) : empty('No episodes this period')}</section>
        <section class="card"><div class="section-head"><h2>Genres &amp; eras</h2></div>
          ${genres.length ? genres.map(g => html`<div class="bar-row"><div class="top-line"><span class="name">${g.name}</span><span class="meta">${plural(g.plays, 'play')}${g.seconds ? ' · ' + fmtDurText(g.seconds) : ''}</span></div>
            <div class="bar"><i style="width:${(100 * g.plays / mostGenre).toFixed(1)}%"></i></div></div>`) : empty('No genre data yet')}
          ${release ? html`<div class="facts" style="margin-top:14px">
            ${[['Oldest title', release.oldest], ['Newest title', release.newest]].map(([label, t]) => html`<div class="fact"><div class="k">${label}</div>
              <div class="v" style="font-size:13.5px"><a href="${rankURL(t)}">${t.name}</a></div></div>`)}</div>` : ''}
        </section>
      </div>

      ${movies.length ? html`<section class="section">
        <div class="section-head"><h2>Movies</h2><a class="more" href="/video/history?kind=movie&period=${r.period}&date=${r.anchor}">All ${fmt(c.movies)}</a></div>
        <div class="poster-grid">${movies.map(m => rankTile(m, rankPlays(m) + (m.new ? '' : ' · seen before')))}</div></section>` : ''}
      ${newest.length ? html`<section class="section">
        <div class="section-head"><h2>New this ${r.period}</h2><span class="faint small">${plural(c.new, 'title')} started</span></div>
        <div class="poster-grid">${newest.map(t => rankTile(t, rankPlays(t)))}</div></section>` : ''}
      ${rep.milestones.length ? html`<section class="section">
        <div class="section-head"><h2>Milestones reached</h2></div>
        ${rep.milestones.map(m => html`<a class="series-rank" href="${titleURL(m.ref)}"><b class="milestone">#${fmt(m.number)}</b>
          <div>${m.title}${m.detail ? html`<div class="muted small">${m.detail}</div>` : ''}</div><span class="muted small">${fmtDate(m.at)}</span></a>`)}
      </section>` : ''}`}
    ${ME.tmdb_configured ? videoCredits() : ''}</div>`.s;
  bindPeriod(view, q, { persist: false });
  for (const image of $$('.cover img', view)) image.onerror = () => image.remove();
  const card = $('#rep-card', view);
  if (card) card.onclick = () => openVideoReportCard(rep);
  bindRuntimes(view, rep.pending);
}

function openVideoReportCard(rep) {
  const { current: c, series, movies, habits, genres } = rep;
  const listed = series.length ? series : movies;
  // Alternate series and movies, titles with artwork first.
  const mixed = Array.from({ length: 12 }, (_, i) => [series[i], movies[i]]).flat().filter(Boolean);
  const tiles = [...mixed.filter(t => t.image), ...mixed.filter(t => !t.image)].slice(0, 6);
  return openReportCard(rep.range, {
    file: 'musicdiary-video-report', accent: ['#087c70', '#44c7b1'],
    stats: [['Watch time', watchTimeText(c)], ['Movies', fmt(c.movies)], ['Episodes', fmt(c.episodes)], ['Active days', fmt(c.days)]],
    heading: series.length ? 'Top series' : 'Top movies',
    list: listed.map(t => ({ name: t.name, count: t.count, note: rankPlays(t) })),
    grid: { columns: 3, width: 130, height: 213 },
    tiles: Array.from({ length: 6 }, (_, i) => tiles[i] ? { src: tiles[i].image, name: tiles[i].image ? '' : tiles[i].name } : {}),
    facts: [
      genres[0] && 'Top genre: ' + genres[0].name,
      habits.day_part + ' (' + pct(habits.day_part_share) + ')',
      rep.binge && 'Biggest binge: ' + plural(rep.binge.plays, 'episode'),
      'Longest streak: ' + plural(rep.longest_streak, 'day'),
    ],
  });
}

async function pageVideoBadges(view, q) {
  const { video_public } = await api('/api/settings');
  badgeBuilder(view, q, {
    user: ME.username, path: '/video', name: 'Movies & TV diary', file: 'musicdiary-video', items: 'posters',
    isPublic: video_public === '1', accent: '#44c7b1',
    privateText: 'Badges use your public Movies & TV profile. It shows watched titles, dates and totals. Lists, ratings and resume points stay private.',
    publishLabel: 'Share my Movies & TV history', publish: { video_public: '1' },
    reports: ['/video/reports', 'Viewing reports'],
    kinds: [
      ['now-watching', 'Now watching'],
      ['recent', 'Recently watched'],
      ['top', 'Top charts'],
      ['stats', 'Stats card'],
      ['pill', 'Micro pill'],
      ['collage', 'Poster collage'],
    ],
    types: {
      top: [['shows', 'Top series'], ['movies', 'Top movies']],
      collage: [['all', 'Series & movies'], ['shows', 'Series'], ['movies', 'Movies']],
    },
    modes: [['now', 'Now watching / Last watched'], ['time', 'Watch time'], ['movies', 'Movies watched'], ['episodes', 'Episodes watched'], ['top-series', 'Top series']],
    defaultPeriod: () => 'all',
    period: st => ['top', 'collage'].includes(st.kind) ? '30d' : 'all',
    titles: false, titlesLabel: 'Show titles',
    presets: [
      ['Now watching card', 'Live title or last watch', { kind: 'now-watching' }],
      ['Recently watched', 'Last 5 watches', { kind: 'recent' }],
      ['Top series (year)', 'Chart bars for this year', { kind: 'top', period: 'year' }],
      ['All-time stats', 'Profile summary card', { kind: 'stats' }],
      ['Watch time pill', 'Compact README badge', { kind: 'pill', mode: 'time' }],
      ['5×1 poster strip', 'Forum banner (PNG)', { kind: 'collage', ext: 'png', grid: '5x1', period: 'all' }],
    ],
  });
}
