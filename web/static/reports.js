'use strict';

// Report and badge pages shared by the diary modules.

const reportKinds = { week: 'Weekly report', month: 'Monthly report', year: 'Yearly report' };

function reportHead(r, date, href, sub) {
  const { period } = r;
  return html`<div class="page-head">
    <div>
      <h1 class="page-title">Reports</h1>
      <div class="page-sub">${sub}</div>
    </div>
    <div class="period">
      <div class="seg">
        ${['week', 'month', 'year'].map((k) => html`<button class="${k === period ? 'on' : ''}" data-rep-period="${k}" data-go="${href(k, '')}">${k[0].toUpperCase() + k.slice(1)}</button>`)}
      </div>
      <div class="period-nav">
        <a class="icon-btn" href="${href(period, r.prev)}" title="Previous ${period}">${raw(icons.left)}</a>
        <span class="period-label" style="display:inline-flex;align-items:center">${r.label}</span>
        ${r.next ? html`<a class="icon-btn" href="${href(period, r.next)}" title="Next ${period}">${raw(icons.right)}</a>` : html`<button class="icon-btn" disabled>${raw(icons.right)}</button>`}
      </div>
      ${date ? html`<a class="btn small" href="${href(period, '')}">Current</a>` : html`<a class="btn small" href="${href(period, r.prev)}">Last ${period}</a>`}
    </div>
  </div>`;
}

function loadImg(src) {
  return new Promise((resolve) => {
    const im = new Image();
    im.onload = () => resolve(im);
    im.onerror = () => resolve(null);
    im.src = src;
  });
}

// A downloadable summary. card has stats [label, value], a ranked list of
// { name, count, note } and tiles { src, name, sub } in columns of a given size.
async function openReportCard(r, card) {
  const user = VIEW_USER || ME?.username || 'musicdiary';
  const kindLabel = reportKinds[r.period].toUpperCase();

  const { el } = openModal(`Summary card · ${r.label}`, html`
    <div class="row wrap" style="gap:12px">
      <div class="seg" id="rc-theme">
        <button data-th="dark" class="on">Dark</button>
        <button data-th="light">Light</button>
      </div>
      <span class="spacer"></span>
      <button class="primary small" id="rc-dl" disabled>Download PNG</button>
    </div>
    <div class="rep-card-wrap"><canvas id="rc-canvas" width="1200" height="675"></canvas><div class="faint small" id="rc-status" style="margin-top:8px">Rendering…</div></div>`, { wide: true });

  const canvas = $('#rc-canvas', el);
  const ctx = canvas.getContext('2d');
  const dlBtn = $('#rc-dl', el);
  const status = $('#rc-status', el);
  let theme = document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
  $$('#rc-theme button', el).forEach((b) => b.classList.toggle('on', b.dataset.th === theme));

  const tiles = card.tiles;
  const images = await Promise.all(tiles.map((t) => t.src && loadImg(t.src)));

  const trunc = (text, maxW) => {
    if (ctx.measureText(text).width <= maxW) return text;
    let s = String(text);
    while (s.length > 1 && ctx.measureText(s + '…').width > maxW) s = s.slice(0, -1);
    return s + '…';
  };
  const roundRect = (x, y, w, h, rad) => {
    ctx.beginPath();
    ctx.roundRect(x, y, w, h, rad);
  };

  const draw = () => {
    const W = 1200, H = 675;
    const isLight = theme === 'light';
    const bg = isLight ? '#f6f3ee' : '#0f1014';
    const surf = isLight ? '#ffffff' : '#191b21';
    const surf2 = isLight ? '#efebe4' : '#20232a';
    const line = isLight ? 'rgba(30,20,10,0.1)' : 'rgba(255,255,255,0.08)';
    const text = isLight ? '#1d1b18' : '#eceae6';
    const text2 = isLight ? '#5f5b55' : '#a9a8a4';
    const text3 = isLight ? '#8f8a82' : '#74746f';
    const accent = isLight ? card.accent[0] : card.accent[1];

    ctx.fillStyle = bg;
    ctx.fillRect(0, 0, W, H);

    // Subtle accent glow top-left
    const grad = ctx.createRadialGradient(140, 80, 20, 140, 80, 560);
    grad.addColorStop(0, accent + (isLight ? '1f' : '29'));
    grad.addColorStop(1, accent + '00');
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, W, H);

    // Header
    ctx.textBaseline = 'alphabetic';
    ctx.fillStyle = accent;
    ctx.font = '700 15px Inter, system-ui, sans-serif';
    ctx.fillText(kindLabel, 54, 68);

    ctx.fillStyle = text3;
    ctx.font = '600 16px Inter, system-ui, sans-serif';
    ctx.textAlign = 'right';
    ctx.fillText(`@${user} · musicdiary`, W - 54, 68);
    ctx.textAlign = 'left';

    ctx.fillStyle = text;
    ctx.font = '700 42px Inter, system-ui, sans-serif';
    ctx.fillText(trunc(r.label, 760), 54, 118);

    // 4 stat tiles
    const sw = 152, sg = 14;
    card.stats.forEach(([label, value], i) => {
      const x = 54 + i * (sw + sg), y = 148;
      roundRect(x, y, sw, 88, 10);
      ctx.fillStyle = surf;
      ctx.fill();
      ctx.strokeStyle = line;
      ctx.lineWidth = 1;
      ctx.stroke();
      ctx.fillStyle = text3;
      ctx.font = '700 11px Inter, system-ui, sans-serif';
      ctx.fillText(label.toUpperCase(), x + 16, y + 30);
      ctx.fillStyle = i ? text : accent;
      ctx.font = '700 28px Inter, system-ui, sans-serif';
      ctx.fillText(trunc(value, sw - 32), x + 16, y + 68);
    });

    // Ranked list (left)
    roundRect(54, 258, 650, 326, 12);
    ctx.fillStyle = surf;
    ctx.fill();
    ctx.strokeStyle = line;
    ctx.stroke();

    ctx.fillStyle = text3;
    ctx.font = '700 12px Inter, system-ui, sans-serif';
    ctx.fillText(card.heading.toUpperCase(), 78, 290);

    const list = card.list.slice(0, 5);
    const most = list[0]?.count || 1;
    list.forEach((a, i) => {
      const ry = 314 + i * 52;
      ctx.fillStyle = text3;
      ctx.font = '700 15px Inter, system-ui, sans-serif';
      ctx.fillText(`#${i + 1}`, 78, ry + 18);

      ctx.fillStyle = text;
      ctx.font = '600 18px Inter, system-ui, sans-serif';
      ctx.fillText(trunc(a.name, 420), 116, ry + 18);

      ctx.fillStyle = text2;
      ctx.font = '600 15px Inter, system-ui, sans-serif';
      ctx.textAlign = 'right';
      ctx.fillText(a.note, 678, ry + 18);
      ctx.textAlign = 'left';

      roundRect(116, ry + 28, 562, 6, 3);
      ctx.fillStyle = surf2;
      ctx.fill();
      roundRect(116, ry + 28, Math.max(10, Math.round(562 * a.count / most)), 6, 3);
      ctx.fillStyle = accent;
      ctx.fill();
    });

    // Artwork (right)
    const { columns, width: tw, height: th } = card.grid;
    tiles.forEach((tile, i) => {
      const cx = 736 + (i % columns) * (tw + 10);
      const cy = 148 + Math.floor(i / columns) * (th + 10);
      ctx.save();
      roundRect(cx, cy, tw, th, 10);
      ctx.clip();
      const im = images[i];
      if (im && im.naturalWidth > 0) {
        const s = Math.min(im.naturalWidth / tw, im.naturalHeight / th);
        ctx.drawImage(im, (im.naturalWidth - tw * s) / 2, (im.naturalHeight - th * s) / 2, tw * s, th * s, cx, cy, tw, th);
      } else {
        ctx.fillStyle = surf2;
        ctx.fillRect(cx, cy, tw, th);
      }
      if (tile.name) {
        const shade = ctx.createLinearGradient(0, cy + th - 74, 0, cy + th);
        shade.addColorStop(0, 'rgba(0,0,0,0)');
        shade.addColorStop(1, 'rgba(0,0,0,0.82)');
        ctx.fillStyle = shade;
        ctx.fillRect(cx, cy + th - 74, tw, 74);
        ctx.fillStyle = '#ffffff';
        ctx.font = '600 13px Inter, system-ui, sans-serif';
        ctx.fillText(trunc(tile.name, tw - 20), cx + 10, cy + th - (tile.sub ? 24 : 12));
        ctx.fillStyle = 'rgba(255,255,255,0.78)';
        ctx.font = '500 11.5px Inter, system-ui, sans-serif';
        ctx.fillText(trunc(tile.sub || '', tw - 20), cx + 10, cy + th - 9);
      }
      ctx.restore();
    });

    // Footer facts
    ctx.fillStyle = text2;
    ctx.font = '500 15px Inter, system-ui, sans-serif';
    ctx.fillText(trunc(card.facts.filter(Boolean).join('   ·   '), W - 108), 54, 628);

    status.textContent = '1200×675 PNG ready';
    dlBtn.disabled = false;
  };

  $$('#rc-theme button', el).forEach((b) => b.addEventListener('click', () => {
    theme = b.dataset.th;
    $$('#rc-theme button', el).forEach((x) => x.classList.toggle('on', x === b));
    draw();
  }));
  dlBtn.addEventListener('click', () => {
    const a = document.createElement('a');
    a.download = `${card.file}-${r.period}-${r.anchor}.png`;
    a.href = canvas.toDataURL('image/png');
    a.click();
  });
  draw();
}

// Build an embeddable badge. Each module describes its kinds and options.
function badgeBuilder(view, q, cfg) {
  const { user, kinds } = cfg;
  const origin = location.origin;

  if (!user || !cfg.isPublic) {
    view.innerHTML = html`
      <div class="page-head">
        <div>
          <h1 class="page-title">Badges &amp; signatures</h1>
          <div class="page-sub">Live SVG and PNG widgets for forum signatures, GitHub READMEs, and websites</div>
        </div>
      </div>
      <div class="card">
        <h3>Public profile required</h3>
        <p class="muted" style="margin:8px 0 16px">${cfg.privateText}</p>
        ${canEdit() ? html`<div class="row wrap"><button class="primary" id="make-pub">${cfg.publishLabel}</button><a class="btn" href="${settingsURL('sharing')}">Open Settings</a></div>` : ''}
      </div>`.s;
    const mp = $('#make-pub', view);
    mp && mp.addEventListener('click', async () => {
      mp.disabled = true;
      try {
        await api('/api/settings', { method: 'PUT', body: cfg.publish });
        await refreshMe();
        toast('Profile is now public');
        render();
      } catch (err) {
        toast(err.message, true);
        mp.disabled = false;
      }
    });
    return;
  }

  const state = {
    kind: q.get('kind'),
    ext: q.get('ext') || 'svg',
    theme: q.get('theme') || 'dark',
    accent: q.get('accent') || '',
    border: q.get('border') !== '0',
    width: q.get('width') || '440',
    limit: q.get('limit') || '5',
    type: q.get('type') || '',
    period: q.get('period') || '',
    mode: q.get('mode') || 'now',
    grid: q.get('grid') || '3x3',
    titles: q.has('titles') ? q.get('titles') !== '0' : cfg.titles,
    plays: q.get('plays') === '1',
    checker: false,
  };
  if (!kinds.some(([k]) => k === state.kind)) state.kind = kinds[0][0];
  state.period ||= cfg.period(state);

  const accents = [
    ['', cfg.accent || '#ff6f4e', 'Default'],
    ['4fd1b2', '#4fd1b2', 'Mint'],
    ['6b9eff', '#6b9eff', 'Blue'],
    ['c084fc', '#c084fc', 'Violet'],
    ['f59e0b', '#f59e0b', 'Amber'],
    ['ff4f7b', '#ff4f7b', 'Rose'],
  ];
  const periods = [
    ['7d', 'Last 7 days'],
    ['30d', 'Last 30 days'],
    ['90d', 'Last 90 days'],
    ['365d', 'Last 365 days'],
    ['week', 'This week'],
    ['month', 'This month'],
    ['year', 'This year'],
    ['all', 'All time'],
  ];

  const base = `/u/${encodeURIComponent(user)}` + cfg.path;
  const profileURL = origin + base;
  const live = (st) => st.kind === 'pill' && st.mode === 'now';
  const hasPeriod = (st) => ['top', 'stats', 'collage'].includes(st.kind) || (st.kind === 'pill' && !live(st));
  const types = (st) => cfg.types[st.kind] || [];
  const buildPath = (st = state) => {
    const ext = st.ext === 'jpg' && st.kind !== 'collage' ? 'png' : st.ext;
    const p = new URLSearchParams();
    if (st.kind !== 'collage') {
      if (st.theme && st.theme !== 'dark') p.set('theme', st.theme);
      if (st.accent && /^[0-9a-fA-F]{6}$/.test(st.accent)) p.set('accent', st.accent.toLowerCase());
      if (!st.border && st.kind !== 'pill') p.set('border', '0');
      if (st.kind !== 'pill' && st.width && st.width !== '440') p.set('width', st.width);
    }
    if (['recent', 'top'].includes(st.kind) && st.limit !== '5') p.set('limit', st.limit);
    if (types(st).slice(1).some(([v]) => v === st.type)) p.set('type', st.type);
    if (st.kind === 'pill' && !live(st)) p.set('mode', st.mode);
    if (hasPeriod(st) && st.period !== cfg.defaultPeriod(st)) p.set('period', st.period);
    if (st.kind === 'collage') {
      if (st.grid !== '3x3') p.set('grid', st.grid);
      if (st.titles !== cfg.titles) p.set('titles', st.titles ? '1' : '0');
      if (st.plays) p.set('plays', '1');
    }
    const qs = p.toString();
    return `${base}/badge/${st.kind}.${ext}${qs ? '?' + qs : ''}`;
  };

  const preset = (options) => {
    const st = { ext: 'svg', theme: 'dark', accent: '', border: true, width: '440', limit: '5', type: '', mode: 'now', grid: '3x3', titles: cfg.titles, plays: false, ...options };
    st.period ||= cfg.period(st);
    return st;
  };

  const renderBuilder = () => {
    if (state.ext === 'jpg' && state.kind !== 'collage') state.ext = 'png';
    const relURL = buildPath();
    const fullURL = origin + relURL;
    const alt = `${user}'s ${cfg.name}`;
    const md = `[![${alt}](${fullURL})](${profileURL})`;
    const bb = `[url=${profileURL}][img]${fullURL}[/img][/url]`;
    const htmlCode = `<a href="${profileURL}"><img src="${fullURL}" alt="${alt}"></a>`;
    const isCollage = state.kind === 'collage';
    const isPill = state.kind === 'pill';

    view.innerHTML = html`
      <div class="page-head">
        <div>
          <h1 class="page-title">Badges &amp; signatures</h1>
          <div class="page-sub">Live embeddable images for <b>@${user}</b> · SVG for GitHub &amp; web, PNG/JPEG for forums &amp; BBCode</div>
        </div>
        <a class="btn small" href="${cfg.reports[0]}">${cfg.reports[1]}</a>
      </div>

      <div class="tabs" id="b-kinds">
        ${kinds.map(([k, label]) => html`<a href="#" data-kind="${k}" class="${k === state.kind ? 'on' : ''}">${label}</a>`)}
      </div>

      <div class="badge-layout">
        <div class="card badge-controls">
          <div>
            <div class="faint small" style="margin-bottom:6px;font-weight:600">Format</div>
            <div class="seg" id="b-ext">
              <button data-ext="svg" class="${state.ext === 'svg' ? 'on' : ''}">SVG</button>
              <button data-ext="png" class="${state.ext === 'png' ? 'on' : ''}">PNG</button>
              ${isCollage ? html`<button data-ext="jpg" class="${state.ext === 'jpg' ? 'on' : ''}">JPEG</button>` : ''}
            </div>
          </div>

          ${!isCollage ? html`
          <div>
            <div class="faint small" style="margin-bottom:6px;font-weight:600">Theme</div>
            <div class="seg" id="b-theme">
              <button data-theme="dark" class="${state.theme === 'dark' ? 'on' : ''}">Dark</button>
              <button data-theme="light" class="${state.theme === 'light' ? 'on' : ''}">Light</button>
              <button data-theme="transparent" class="${state.theme === 'transparent' ? 'on' : ''}">Transparent</button>
            </div>
          </div>
          <div>
            <div class="faint small" style="margin-bottom:6px;font-weight:600">Accent</div>
            <div class="swatches">
              ${accents.map(([hex, css, name]) => html`<button type="button" class="swatch ${state.accent.toLowerCase() === hex ? 'on' : ''}" data-acc="${hex}" style="background:${css}" title="${name}"></button>`)}
              <input type="text" id="b-acc-hex" value="${state.accent}" placeholder="hex" maxlength="6" style="width:76px;padding:4px 8px;font:12px var(--mono)">
            </div>
          </div>` : ''}

          ${types(state).length ? html`
          <label class="field">Chart
            <select id="b-type">
              ${types(state).map(([v, l]) => html`<option value="${v}" ${state.type === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>` : ''}

          ${isPill ? html`
          <label class="field">Content
            <select id="b-mode">
              ${cfg.modes.map(([v, l]) => html`<option value="${v}" ${state.mode === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>` : ''}

          ${hasPeriod(state) ? html`
          <label class="field">Period
            <select id="b-period">
              ${periods.map(([v, l]) => html`<option value="${v}" ${state.period === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>` : ''}

          ${(state.kind === 'recent' || state.kind === 'top') ? html`
          <label class="field">Rows
            <select id="b-limit">
              ${['3', '5', '8', '10'].map((n) => html`<option value="${n}" ${state.limit === n ? raw('selected') : ''}>${n} items</option>`)}
            </select>
          </label>` : ''}

          ${isCollage ? html`
          <label class="field">Grid
            <select id="b-grid">
              ${[['3x3', `3×3 (9 ${cfg.items})`], ['4x4', `4×4 (16 ${cfg.items})`], ['5x5', `5×5 (25 ${cfg.items})`], ['5x1', '5×1 signature banner'], ['4x2', '4×2 wide banner']].map(([v, l]) => html`<option value="${v}" ${state.grid === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>
          <label class="check"><input type="checkbox" id="b-titles" ${state.titles ? raw('checked') : ''}> ${cfg.titlesLabel}</label>
          <label class="check"><input type="checkbox" id="b-plays" ${state.plays ? raw('checked') : ''}> Show play counts</label>` : ''}

          ${(!isCollage && !isPill) ? html`
          <label class="field">Width
            <select id="b-width">
              ${[['360', 'Compact (360px)'], ['440', 'Standard (440px)'], ['540', 'Wide (540px)']].map(([v, l]) => html`<option value="${v}" ${state.width === v ? raw('selected') : ''}>${l}</option>`)}
            </select>
          </label>
          <label class="check"><input type="checkbox" id="b-border" ${state.border ? raw('checked') : ''}> Show border</label>` : ''}
        </div>

        <div>
          <div class="badge-stage ${state.checker || state.theme === 'transparent' ? 'checker' : ''}" id="b-stage">
            <img src="${relURL}" alt="${alt}" id="b-preview">
            <div class="row wrap">
              <a class="btn small" href="${relURL}" target="_blank" rel="noopener">Open image ↗</a>
              <a class="btn small" href="${relURL}" download="${cfg.file}-${state.kind}.${state.ext}">Download</a>
              <label class="check small"><input type="checkbox" id="b-checker" ${state.checker || state.theme === 'transparent' ? raw('checked') : ''}> Checkerboard</label>
            </div>
          </div>

          <div class="card" style="margin-top:16px">
            <h3>Embed codes</h3>
            <div class="snippet-list">
              ${[
                ['Markdown (GitHub README)', md],
                ['BBCode (forum signatures)', bb],
                ['HTML', htmlCode],
                ['Direct image URL', fullURL],
              ].map(([lbl, code]) => html`
                <div class="snippet">
                  <span class="faint small">${lbl}</span>
                  <div class="row"><code>${code}</code><button type="button" class="icon-btn" data-copy="${code}" title="Copy">${raw(icons.copy)}</button></div>
                </div>`)}
            </div>
          </div>
        </div>
      </div>

      <section class="section">
        <div class="section-head"><h2>Presets</h2><span class="faint small">Click any preview to customize</span></div>
        <div class="badge-gallery">
          ${cfg.presets.map(([t, s, options], idx) => html`
            <button type="button" class="bgal-item" data-preset="${idx}">
              <div><div class="t">${t}</div><div class="s">${s}</div></div>
              <img src="${buildPath(preset(options))}" loading="lazy" alt="${t}">
            </button>`)}
        </div>
      </section>`.s;

    $$('#b-kinds a', view).forEach((a) => a.addEventListener('click', (e) => {
      e.preventDefault();
      state.kind = a.dataset.kind;
      state.period = q.get('period') || cfg.period(state);
      if (state.kind === 'collage' && state.ext === 'svg') state.ext = 'png';
      renderBuilder();
    }));
    $$('#b-ext button', view).forEach((b) => b.addEventListener('click', () => { state.ext = b.dataset.ext; renderBuilder(); }));
    $$('#b-theme button', view).forEach((b) => b.addEventListener('click', () => { state.theme = b.dataset.theme; renderBuilder(); }));
    $$('.swatch', view).forEach((b) => b.addEventListener('click', () => { state.accent = b.dataset.acc; renderBuilder(); }));
    const accIn = $('#b-acc-hex', view);
    accIn && accIn.addEventListener('change', () => {
      const v = accIn.value.replace(/^#/, '').trim();
      state.accent = /^[0-9a-fA-F]{6}$/.test(v) ? v.toLowerCase() : '';
      renderBuilder();
    });
    const bindSel = (id, key) => { const el = $(id, view); el && el.addEventListener('change', () => { state[key] = el.value; renderBuilder(); }); };
    bindSel('#b-type', 'type');
    bindSel('#b-mode', 'mode');
    bindSel('#b-period', 'period');
    bindSel('#b-limit', 'limit');
    bindSel('#b-grid', 'grid');
    bindSel('#b-width', 'width');
    const bindChk = (id, key) => { const el = $(id, view); el && el.addEventListener('change', () => { state[key] = el.checked; renderBuilder(); }); };
    bindChk('#b-titles', 'titles');
    bindChk('#b-plays', 'plays');
    bindChk('#b-border', 'border');
    const chk = $('#b-checker', view);
    chk && chk.addEventListener('change', () => {
      state.checker = chk.checked;
      $('#b-stage', view).classList.toggle('checker', chk.checked);
    });
    $$('[data-copy]', view).forEach((b) => b.addEventListener('click', async () => {
      if (await copyText(b.dataset.copy)) toast('Copied');
      else toast('Copy failed — select and copy manually', true);
    }));
    $$('[data-preset]', view).forEach((b) => b.addEventListener('click', () => {
      Object.assign(state, preset(cfg.presets[Number(b.dataset.preset)][2]));
      renderBuilder();
      window.scrollTo({ top: 0, behavior: 'smooth' });
    }));
  };

  renderBuilder();
}
