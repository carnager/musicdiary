'use strict';

const musicModule = {
  id: 'music',
  label: 'Music',
  home: '/music',
  nav: [
    ['overview', '/music', 'Overview', '<path d="M4 13h6V4H4zM14 20h6v-9h-6zM4 20h6v-4H4zM14 4v4h6V4z"/>'],
    ['listens', '/listens', 'Listens', '<path d="M4 6h16M4 12h16M4 18h10"/>'],
    ['charts', '/charts/artists', 'Charts', '<path d="M5 20V10M12 20V4M19 20v-7"/>'],
    ['discoveries', '/discoveries', 'Discoveries', '<circle cx="12" cy="12" r="8.5"/><path d="m15.5 8.5-2 5-5 2 2-5z"/>'],
    ['explore', '/explore', 'Explore', '<path d="M4 7h10M4 12h16M4 17h7"/><circle cx="17.5" cy="7" r="2.5"/><circle cx="15.5" cy="17" r="2.5"/>'],
    ['reports', '/reports', 'Reports', '<rect x="4" y="3.5" width="16" height="17" rx="2"/><path d="M8 8h8M8 12h8M8 16h5"/>'],
    ['loved', '/loved', 'Loved', '<path d="M12 20s-7.5-4.6-7.5-10A4.3 4.3 0 0 1 12 7.4 4.3 4.3 0 0 1 19.5 10c0 5.4-7.5 10-7.5 10z"/>'],
    ['badges', '/badges', 'Badges', '<rect x="3" y="5" width="18" height="14" rx="2.5"/><circle cx="8.5" cy="12" r="2"/><path d="M13 10h5M13 14h3.5"/>'],
    ['import', '/import', 'Import & export', '<path d="M12 4v11m0 0-4-4m4 4 4-4M5 20h14"/>'],
    ['devices', '/devices', 'Devices', '<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8M12 17v4"/>'],
  ],
  routes: [
    [/^\/(?:music)?$/, 'overview', (v, q) => pageOverview(v, q)],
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
    [/^\/devices$/, 'devices', (v) => pageMusicDevices(v), true],
  ],
  search: 'Search artists, albums, tracks…',
  find: findMusic,
};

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
  const name = `${l.track} by ${l.artist}`;
  return html`<div class="lrow" data-entry="music:${l.id}" data-at="${l.listened_at}" ${listenData(l.artist, l.track, l.album)}>
    ${entryPick(name)}
    <a href="${uHref(l.album_id ? `/album/${l.album_id}` : `/track/${l.track_id}`)}"><img src="${img.listen(l)}" loading="lazy" alt=""></a>
    <div style="min-width:0"><div class="t"><a href="${uHref(`/track/${l.track_id}`)}">${l.track}</a></div><div class="a">${artistLinks(l)}</div></div>
    <div class="al">${l.album ? html`<a href="${uHref(`/album/${l.album_id}`)}">${l.album}</a>` : ''}</div>
    <time class="time" title="${fmtStamp(l.listened_at)} · ${ago(l.listened_at)}">${fmtClock(l.listened_at)}</time>
    <div class="acts">${canEdit() ? loveBtn(l.track_id, l.loved) : ''}${entryTools(name)}</div>
  </div>`;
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

function openReportCardModal(rep) {
  const c = rep.overview.current, hl = rep.highlights || {}, genre = rep.insights?.genres?.[0];
  return openReportCard(rep.range, {
    file: 'musicdiary-report', accent: ['#e5532f', '#ff6f4e'],
    stats: [
      ['Scrobbles', fmt(c.listens)], ['Listening time', fmtDurText(c.seconds)],
      ['Artists', fmt(c.artists)], ['Discovery', pct(rep.discoveries?.discovery_rate || 0, 0)],
    ],
    heading: 'Top artists',
    list: (rep.artists || []).map((a) => ({ name: a.name, count: a.plays, note: plural(a.plays, 'play') })),
    grid: { columns: 2, width: 200, height: 200 },
    tiles: Array.from({ length: 4 }, (_, i) => rep.albums?.[i]).map((a) => a ? { src: img.album(a.id), name: a.name, sub: a.artist } : {}),
    facts: [
      genre && `Top genre: ${genre.name}`,
      hl.day_part && `${hl.day_part} (${pct(hl.day_part_share || 0)})`,
      hl.explorer_style,
      rep.overview.longest_streak && `Longest streak: ${plural(rep.overview.longest_streak, 'day')}`,
    ],
  });
}

function openLogListenModal({ artist, track, album } = {}) {
  const { el, close } = openModal('Log a listen', html`
    <form class="log-form">
      <label class="field">Artist<input type="text" name="artist" required value="${artist}" placeholder="e.g. Radiohead"></label>
      <label class="field">Track<input type="text" name="track" required value="${track}" placeholder="e.g. Reckoner"></label>
      <label class="field">Album (optional)<input type="text" name="album" value="${album}" placeholder="e.g. In Rainbows"></label>
      <label class="field">Listened at<input type="datetime-local" name="at" step="1" required value="${toField(nowSeconds())}"></label>
      <div class="row"><button class="primary">Add listen</button><button type="button" class="ghost" data-close>Cancel</button></div>
    </form>`);
  const form = $('form', el);
  form.elements[track ? 'at' : 'artist'].focus();
  form.onsubmit = async (e) => {
    e.preventDefault();
    const f = new FormData(form);
    const listened_at = fromField(f.get('at'));
    if (!(listened_at > 0)) { toast('Invalid date/time', true); return; }
    try {
      const r = await api('/api/listens', {
        method: 'POST',
        body: { artist: f.get('artist'), track: f.get('track'), album: f.get('album'), listened_at },
      });
      close();
      toast(r.accepted ? 'Listen added' : 'Already in your diary');
      await refreshMe();
      refresh();
    } catch (err) { toast(err.message, true); }
  };
}

// Correct the names of listens. A field that differs between them stays as it
// is unless it is filled in. A single listen can change its time as well.
function editListens(rows) {
  const fields = ['artist', 'track', 'album'];
  const shared = Object.fromEntries(fields.map(k => {
    const values = new Set(rows.map(row => row.dataset[k]));
    return [k, values.size === 1 ? [...values][0] : null];
  }));
  const single = rows.length === 1 && readEntry(rows[0]);
  const input = (k, label) => html`<label class="field">${label}<input type="text" name="${k}" value="${shared[k] ?? ''}" ${shared[k] === null ? html`placeholder="Different values · leave empty to keep"` : k === 'album' ? '' : raw('required')}></label>`;
  const { el, close } = openModal(single ? 'Edit listen' : 'Edit ' + plural(rows.length, 'listen'), html`
    <form class="log-form">
      ${input('artist', 'Artist')}${input('track', 'Track')}${input('album', 'Album')}
      ${single ? html`<label class="field">Listened at<input type="datetime-local" name="at" step="1" required value="${toField(single.at)}"></label>` : ''}
      <div class="row"><button class="primary">Save</button><button type="button" class="ghost" data-close>Cancel</button>
        ${single ? html`<span class="spacer"></span><button type="button" class="danger" data-remove>Delete</button>` : ''}</div>
    </form>`);
  const form = $('form', el);
  form.elements.artist.focus();
  const remove = $('[data-remove]', form);
  if (remove) remove.onclick = () => { close(); deleteEntries([single]); };
  form.onsubmit = async e => {
    e.preventDefault();
    const change = {};
    for (const k of fields) {
      const value = form.elements[k].value.trim();
      if (value !== (shared[k] ?? '')) change[k] = value;
    }
    // An hour can repeat when clocks change. Leave an untouched time alone.
    if (single && form.elements.at.value !== toField(single.at)) change.listened_at = fromField(form.elements.at.value);
    if (!Object.keys(change).length) { close(); return; }
    const button = $('button.primary', form);
    button.disabled = true;
    try {
      const { updated } = await api('/api/listens', { method: 'PATCH', body: rows.map(row => ({ id: entryID(readEntry(row)), ...change })) });
      close();
      toast(updated ? plural(updated, 'listen') + ' changed' : 'Nothing changed. Upper and lower case count as the same name.');
      refresh();
    } catch (err) {
      toast(err.message, true);
      button.disabled = false;
    }
  };
}

// Log an album from its first to its last track.
async function openLogAlbumModal(album) {
  const { el, close } = openModal('Log album', '<div class="loading"><div class="spinner"></div></div>', { wide: true });
  let list;
  try { list = await api(`/api/albums/${album.id}/tracklist`); }
  catch (err) { close(); toast(err.message, true); return; }
  if (!el.isConnected) return;
  const known = list.tracks.map(t => t.duration_ms).filter(Boolean);
  const typical = known.length ? known.reduce((a, b) => a + b, 0) / known.length : 240000;
  const seconds = t => (t.duration_ms || typical) / 1000;
  $('.modal-body', el).innerHTML = html`<form class="log-form">
    <div class="muted small">${list.source === 'musicbrainz' ? 'Track list from MusicBrainz.' : 'No track list available. These are the tracks in your diary, most played first.'}</div>
    <div class="album-pick">${list.tracks.map((t, i) => html`<label class="check"><input type="checkbox" name="track" value="${i}" checked> <span>${t.title}${t.artist !== album.artist ? html` <small class="muted">${t.artist}</small>` : ''}</span>
      <time>${t.duration_ms ? Math.floor(t.duration_ms / 60000) + ':' + String(Math.floor(t.duration_ms / 1000) % 60).padStart(2, '0') : ''}</time></label>`)}</div>
    <label class="field">Started at<input type="datetime-local" name="at" step="1" required></label>
    <div class="muted small" role="status"></div>
    <div class="row"><button class="primary">Add listens</button><button type="button" class="ghost" data-close>Cancel</button></div>
  </form>`.s;
  const form = $('form', el), at = form.elements.at, button = $('button.primary', form);
  const chosen = () => $$('[name=track]', form).filter(b => b.checked).map(b => list.tracks[b.value]);
  let touched = false;
  function plan() {
    let time = fromField(at.value);
    return chosen().map(t => {
      const listen = { artist: t.artist, track: t.title, album: album.title, recording_mbid: t.recording_mbid, duration_ms: t.duration_ms, listened_at: Math.round(time) };
      time += seconds(t);
      return { listen, end: time };
    });
  }
  function update() {
    // Until a time is chosen, the album has just finished.
    if (!touched) at.value = toField(nowSeconds() - Math.ceil(chosen().reduce((n, t) => n + seconds(t), 0)));
    const all = plan(), last = all.at(-1);
    const error = !all.length ? 'Choose at least one track' : !(all[0].listen.listened_at > 0) ? 'Enter a date and time'
      : last.listen.listened_at > nowSeconds() + 60 ? 'The last track would be in the future' : '';
    button.disabled = !!error;
    $('[role=status]', form).textContent = error || `${plural(all.length, 'track')} · ${fmtStamp(all[0].listen.listened_at)} – ${fmtClock(last.end)}`;
  }
  at.oninput = () => { touched = true; update(); };
  $('.album-pick', form).onchange = update;
  form.onsubmit = async e => {
    e.preventDefault();
    update();
    if (button.disabled) return;
    button.disabled = true;
    try {
      const r = await api('/api/listens', { method: 'POST', body: plan().map(p => p.listen) });
      close();
      toast(r.accepted ? plural(r.accepted, 'listen') + ' added' : 'Already in your diary');
      await refreshMe();
      refresh();
    } catch (err) {
      toast(err.message, true);
      button.disabled = false;
    }
  };
  update();
}

// loved tracks, on any page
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
  const firstRun = canEdit() && viewingCount() === 0 ? html`<div class="card" style="margin-bottom:24px"><div class="row wrap"><div><h2>No listens yet</h2><div class="muted">Import from Last.fm or ListenBrainz, or point a scrobbler at this server.</div></div><span class="spacer"></span><a class="btn" href="/devices">Connect a scrobbler</a><button class="primary" data-go="/import">Import history</button></div></div>` : '';

  view.innerHTML = html`
  ${passwordNotice()}${firstRun}
  <div id="np-slot"></div>
  <div class="page-head">
    <div><h1 class="page-title">${r.label}</h1></div>
    <div class="row wrap">${periodControl(r, pq)}${canEdit() ? html`<button class="primary small" data-log>${raw(icons.plus)} Log a listen</button>` : ''}</div>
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
  $('[data-log]', view)?.addEventListener('click', () => openLogListenModal());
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
    ${first.total > limit ? html`<div style="text-align:center;margin-top:20px"><button class="btn" id="more">Load more</button></div>` : ''}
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

function pageListens(view, q) {
  const exports = params => ['csv', 'jsonl'].map(format => {
    const p = new URLSearchParams(params);
    p.set('format', format);
    return [format === 'csv' ? 'CSV' : 'JSON', dpath('/api/export?' + p)];
  });
  return historyPage(view, q, {
    title: 'Listens', search: 'listens', period: 'all',
    summary: data => plural(data.total, 'listen'),
    url: params => dpath('/api/listens?' + params),
    entries: data => data.listens || [],
    cursor(data, params) {
      const last = data.has_more && data.listens?.at(-1);
      if (!last) return false;
      const key = params.get('order') === 'asc' ? 'after' : 'before';
      params.set(key, last.listened_at);
      params.set(key + '_id', last.id);
      return true;
    },
    row: listenRow,
    logs: [['Log a listen', () => openLogListenModal()]],
    exports,
    banner: data => listenFilterBanner(data, q),
    empty: empty('No listens yet', html`<a href="/import">Import your history</a> or <a href="/devices">connect a scrobbler</a>.`),
  });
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
      <div class="row">${selectButton()}<a class="more" href="${listensHref({ [kind]: id, ...rd })}">All scrobbles</a></div>
    </div>
    <div id="entity-listens"></div>
    ${more ? html`<div style="text-align:center;margin-top:20px"><button class="btn" id="more-listens">Load more</button></div>` : ''}
  </section>`;
}
async function bindEntityListens(view, kind, id, list, r) {
  const btn = $('#more-listens', view);
  const box = $('#entity-listens', view);
  if (!box) return;
  bindSelect(view, box);
  appendDays(box, list, listenRow);
  let last = list[list.length - 1];
  const minParam = r && r.period !== 'all' && r.from ? `&after=${r.from}` : '';
  const load = async (limit) => {
    const res = await dapi(`/api/listens?${kind}=${id}&limit=${limit}${minParam}&before=${last.listened_at}&before_id=${last.id}`);
    const ls = res.listens || [];
    appendDays(box, ls, listenRow);
    last = ls[ls.length - 1] || last;
    if (!res.has_more || !ls.length) btn.remove();
  };
  if (!btn) return;
  btn.onclick = async () => {
    btn.disabled = true;
    btn.textContent = 'Loading…';
    try { await load(50); } catch (err) { toast(err.message, true); }
    btn.disabled = false;
    btn.textContent = 'Load more';
  };
  const missing = (view._keep?.rows || 0) - list.length;
  if (missing > 0) await load(Math.min(missing, 1000));
}
const LINK_NAMES = { homepage: 'Website', bandcamp: 'Bandcamp', discogs: 'Discogs', spotify: 'Spotify', soundcloud: 'SoundCloud', youtube: 'YouTube', lastfm: 'Last.fm', instagram: 'Instagram', musicbrainz: 'MusicBrainz' };

function artistBio(info) {
  const bioURL = safeURL(info.bio_url);
  return info.bio ? html`<div class="bio clamp" id="bio">${info.bio}</div><div class="row" style="margin-top:8px"><button class="ghost small" id="bio-more">Read more</button>${bioURL ? html`<a class="faint small" href="${bioURL}" target="_blank" rel="noopener">Wikipedia ↗</a>` : ''}</div>` : '';
}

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
  const loadBio = !isPeriod && ME.authenticated && ME.wikipedia_language &&
    ME.wikipedia_language !== info.bio_lang && (info.wikidata || a.mbid);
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
    ${!isPeriod && (loadBio || info.bio || links.length) ? html`<section class="section card">
      <div id="artist-bio">${loadBio ? html`<span class="muted small">Loading biography…</span>` : artistBio(info)}</div>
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
  const bio = $('#artist-bio', view);
  if (bio) {
    bio.onclick = e => {
      if (e.target.id !== 'bio-more') return;
      const clamped = $('#bio', bio).classList.toggle('clamp');
      e.target.textContent = clamped ? 'Read more' : 'Show less';
    };
    if (loadBio) view._afterAttach = () => {
      const controller = new AbortController();
      currentCleanup = () => controller.abort();
      api(`/api/artists/${id}/bio`, {signal: controller.signal}).catch(() => info).then(result => {
        if (!view.isConnected || controller.signal.aborted) return;
        bio.innerHTML = artistBio(result).s || '';
        if (!result.bio && !links.length) bio.parentElement.hidden = true;
      });
    };
  }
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
  await bindEntityListens(view, 'artist_id', a.id, d.recent, r);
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
      ${canEdit() ? html`<div class="acts"><button class="btn small" data-log-album>${raw(icons.plus)} Log album</button><button class="icon-btn" id="refresh" title="Refresh metadata">${raw(icons.refresh)}</button></div>` : ''}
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
  await bindEntityListens(view, 'album_id', a.id, d.recent, r);
  bindRefresh(view, 'albums', id);
  $('[data-log-album]', view)?.addEventListener('click', () => openLogAlbumModal(a));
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
        ${canEdit() ? html`<div class="row"><button class="btn small" data-log>${raw(icons.plus)} Log a listen</button>${loveBtn(t.id, !!t.loved_at)}</div>` : ''}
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
  $('[data-log]', view)?.addEventListener('click', () => openLogListenModal({ artist: t.artist, track: t.title, album: t.album }));
  await bindEntityListens(view, 'track_id', t.id, d.recent, r);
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

  const heroImg = artists[0] ? img.artist(artists[0].id) : (albums[0] ? img.album(albums[0].id) : '');
  const maxA = artists[0]?.plays || 1;
  const maxT = tracks[0]?.plays || 1;
  const maxG = ins.genres?.[0]?.plays || 1;
  const repHref = (per, dt) => uHref(`/reports/${per}`) + (dt ? `?date=${encodeURIComponent(dt)}` : '');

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
    ${reportHead(r, date, repHref, 'Weekly, monthly & yearly listening recaps')}

    <div class="rep-hero">
      ${heroImg ? html`<div class="bg" style="background-image:url('${heroImg}')"></div>` : ''}
      <div class="in">
        <div class="row wrap" style="align-items:flex-start">
          <div>
            <div class="kicker">${reportKinds[period]}</div>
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

  bindPeriod(view, q, { persist: false });
  const colBtn = $('#rep-collage', view);
  colBtn && colBtn.addEventListener('click', () => openCollageModal(pq.toString(), r.label));
  const cardBtn = $('#rep-card', view);
  cardBtn && cardBtn.addEventListener('click', () => openReportCardModal(rep));
}

function pageBadges(view, q) {
  const user = VIEW_USER || ME?.username;
  badgeBuilder(view, q, {
    user, path: '', name: 'musicdiary', file: 'musicdiary', items: 'albums',
    isPublic: VIEW_USER ? !!ME?.viewing?.public : !!ME?.public,
    privateText: 'Embeddable badges and album collages are only served for public profiles so private diaries never leak data.',
    publishLabel: 'Make my profile public', publish: { public: '1' },
    reports: [uHref('/reports'), 'Listening reports'],
    kinds: [
      ['now-playing', 'Now playing'],
      ['recent', 'Recent tracks'],
      ['top', 'Top charts'],
      ['stats', 'Stats card'],
      ['pill', 'Micro pill'],
      ['collage', 'Album collage'],
    ],
    types: { top: [['artists', 'Top artists'], ['albums', 'Top albums'], ['tracks', 'Top tracks']] },
    modes: [['now', 'Now playing / Last played'], ['scrobbles', 'Scrobble count'], ['top-artist', 'Top artist'], ['top-album', 'Top album']],
    // The server's choice without a period, and the one offered first.
    defaultPeriod: (st) => st.kind === 'stats' || (st.kind === 'pill' && st.mode === 'scrobbles') ? 'all' : '7d',
    period: (st) => st.kind === 'stats' ? 'all' : '7d',
    titles: true, titlesLabel: 'Show titles & artists',
    presets: [
      ['Now playing card', 'Live track or last scrobble', { kind: 'now-playing' }],
      ['Recent tracks', 'Last 5 scrobbles', { kind: 'recent' }],
      ['Top artists (7d)', 'Weekly chart bars', { kind: 'top' }],
      ['All-time stats', 'Profile summary card', { kind: 'stats' }],
      ['Now playing pill', 'Compact README badge', { kind: 'pill' }],
      ['5×1 signature strip', 'Forum banner collage (PNG)', { kind: 'collage', ext: 'png', grid: '5x1' }],
    ],
  });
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
    <div class="page-head"><div><h1 class="page-title">Import &amp; export</h1><div class="page-sub">Listens already in the diary are skipped, so running an import twice is harmless.</div></div></div>
    <div class="grid-3">
      <form class="card" id="f-lfm">
        <div class="src-head"><div class="src-logo lfm">fm</div><div><h3>Last.fm</h3><div class="faint small">Scrobbles and loved tracks</div></div></div>
        ${hasLfm ? '' : html`<div class="notice" style="margin-bottom:14px"><span>Needs a Last.fm API key${settings.is_admin ? html`, see <a href="/settings/metadata?module=music">Settings</a>` : ' configured by an admin'}.</span></div>`}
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
        ${dropZone('.zip,.json,.jsonl,.csv,.log', 'ListenBrainz export ZIP, Last.fm CSV (lastfm.ghan.nl / benjaminbenben), Rockbox scrobbler log')}
      </div>
    </div>
    <section class="section card"><div class="section-head"><h2>Import jobs</h2></div><div id="jobs"></div></section>
    ${exportCard(`Download your entire listening history (${plural(ME.listens, 'listen')}). The ZIP includes your loved tracks. ZIP and JSON files use the ListenBrainz format and can be imported again.`, [
      ['Music ZIP', '/api/export?format=zip'],
      ['Listens CSV', '/api/export?format=csv'], ['Listens JSON', '/api/export?format=jsonl']], ['Listens', '/listens'])}`.s;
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
  bindDrop(view, async (file) => {
    const fd = new FormData();
    fd.append('file', file);
    await api('/api/imports/file', { method: 'POST', body: fd });
    toast('Import started');
    if (!timer) poll();
  });
}

async function pageMusicDevices(view) {
  const { tokens } = await api('/api/tokens');
  const origin = location.origin;
  view.innerHTML = html`<div class="page-head"><div><h1 class="page-title">Devices</h1>
      <div class="page-sub">Players and scrobblers that send listens to your diary</div></div></div>
    <div class="card">
      <h2>Connect a scrobbler</h2>
      <p>Works with any client that can submit to a custom ListenBrainz server (Navidrome, Jellyfin, Pano Scrobbler, Web Scrobbler, multi-scrobbler, mpdscribble). Use this URL and one of the tokens below. For Jellyfin there is also <a href="https://github.com/carnager/mediadiary#jellyfin" target="_blank" rel="noopener">a plugin</a>.</p>
      <div class="row wrap"><code>${origin}/</code><button class="icon-btn" data-copy="${origin}/" title="Copy" aria-label="Copy server URL">${raw(icons.copy)}</button><span class="faint small">(some clients want <code>${origin}/1/</code> or <code>${origin}</code>)</span></div>
      <form class="row wrap device-form"><input name="name" type="text" aria-label="Name of the client" placeholder="Name, e.g. navidrome" required maxlength="80" autocomplete="off"><button class="primary">Create token</button></form>
    </div>
    <section class="section"><div class="section-head"><h2>Devices</h2></div>
      ${tokens.length ? tokens.map((t) => html`<div class="token-row"><div class="diary-title"><b>${t.name}</b><div><code>${t.token}</code></div>
        <div class="muted small">${t.last_used ? 'Last used ' + ago(t.last_used) : 'Never used'} · Added ${fmtDate(t.created_at)}</div></div>
        <button class="icon-btn" data-copy="${t.token}" title="Copy" aria-label="Copy token of ${t.name}">${raw(icons.copy)}</button>
        <button class="danger small" data-revoke="${t.token}">Revoke</button></div>`) : empty('No devices connected')}</section>
    <details class="section"><summary class="muted">API examples</summary>
<pre class="code"># submit a listen (ListenBrainz format)
curl -X POST ${origin}/1/submit-listens \\
  -H "Authorization: Token YOUR_TOKEN" -H "Content-Type: application/json" \\
  -d '{"listen_type":"single","payload":[{"listened_at":${nowSeconds()},
       "track_metadata":{"artist_name":"Radiohead","track_name":"Reckoner","release_name":"In Rainbows"}}]}'

# or the native API
curl -X POST ${origin}/api/listens -H "Authorization: Token YOUR_TOKEN" \\
  -d '{"artist":"Radiohead","track":"Reckoner","album":"In Rainbows"}'

# stats
curl "${origin}/api/stats/top/artists?period=month&limit=10" -H "Authorization: Token YOUR_TOKEN"</pre></details>`.s;
  $('.device-form', view).onsubmit = async (e) => {
    e.preventDefault();
    try {
      await api('/api/tokens', { method: 'POST', body: { name: e.target.elements.name.value.trim() } });
      toast('Token created');
      render();
    } catch (err) { toast(err.message, true); }
  };
  $$('[data-revoke]', view).forEach((b) => b.onclick = async () => {
    if (!confirm('Revoke this token? Clients using it will stop scrobbling.')) return;
    try {
      await api(`/api/tokens/${b.dataset.revoke}`, { method: 'DELETE' });
      render();
    } catch (err) { toast(err.message, true); }
  });
}

// ---------------------------------------------------------------- now playing
function renderMusicPlaying(NP, side, slot) {
  if (!NP || activeModule !== musicModule) { side.innerHTML = ''; if (slot) slot.innerHTML = ''; return; }
  const pic = img.listen(NP);
  side.innerHTML = html`<a class="side-np" href="${uHref(`/track/${NP.track_id}`)}"><img src="${pic}" alt=""><div><div class="eq" style="color:var(--accent)"><i></i><i></i><i></i></div><div class="t">${NP.track}</div><div class="faint">${NP.artist}</div></div></a>`.s;
  if (slot) slot.innerHTML = html`<div class="np"><img src="${pic}" alt="">
    <div style="min-width:0;flex:1"><div class="live"><span class="eq"><i></i><i></i><i></i></span> Now playing${NP.client ? ` · ${NP.client}` : ''}</div>
    <div class="title"><a href="${uHref(`/track/${NP.track_id}`)}">${NP.track}</a></div><div class="muted">${artistLinks(NP)}${NP.album ? html` · <a href="${uHref(`/album/${NP.album_id}`)}">${NP.album}</a>` : ''}</div></div>
    ${canEdit() ? loveBtn(NP.track_id, NP.loved) : ''}</div>`.s;
}

// ---------------------------------------------------------------- search
async function findMusic(term) {
  const r = await dapi('/api/search?limit=6&q=' + encodeURIComponent(term));
  const section = (title, list, row) => list.length ? html`<h4>${title}</h4>${list.map(row)}` : '';
  return html`${section('Artists', r.artists, (a) => html`<a class="sr-item artist" href="${uHref(`/artist/${a.id}`)}"><img src="${img.artist(a.id)}" alt=""><div><div>${a.name}</div><div class="meta">${plural(a.plays, 'play')}</div></div></a>`)}
    ${section('Albums', r.albums, (a) => html`<a class="sr-item" href="${uHref(`/album/${a.id}`)}"><img src="${img.album(a.id)}" alt=""><div><div>${a.title}</div><div class="meta">${a.artist} · ${plural(a.plays, 'play')}</div></div></a>`)}
    ${section('Tracks', r.tracks, (t) => html`<a class="sr-item" href="${uHref(`/track/${t.id}`)}"><img src="${t.album_id ? img.album(t.album_id) : img.artist(t.artist_id)}" alt=""><div><div>${t.title}</div><div class="meta">${t.artist} · ${plural(t.plays, 'play')}</div></div></a>`)}`;
}
