'use strict';

// The settings pages. Personal settings come first, then those of the server.

// ---------------------------------------------------------------- pickers
function settingsPicker(name, label, value, hint) {
  return html`<div class="settings-picker">
    <label class="field" for="${name}-input">${label}</label>
    <div class="picker-control">
      <input type="hidden" name="${name}" value="${value}">
      <input type="text" id="${name}-input" role="combobox" aria-expanded="false" aria-autocomplete="list"
        aria-controls="${name}-options" aria-describedby="${name}-hint" autocomplete="off" spellcheck="false">
      <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m4 6 4 4 4-4"/></svg>
      <div id="${name}-options" class="picker-menu" role="listbox" aria-label="${label}" hidden></div>
    </div>
    <span class="hint" id="${name}-hint">${hint}</span>
  </div>`;
}

function pickerChoices(name, value, wikiDefault) {
  if (name === 'timezone') {
    let zones = [];
    try { zones = Intl.supportedValuesOf('timeZone'); } catch { }
    return [...new Set([...zones, 'UTC', value].filter(Boolean))].sort().map(zone => [zone, zone]);
  }
  const tmdb = name === 'tmdb_language';
  const locales = ['en-US','en-GB','de-DE','es-ES','es-MX','fr-FR','it-IT','nl-NL','pl-PL','pt-BR','pt-PT','sv-SE','da-DK','fi-FI','no-NO','cs-CZ','tr-TR','uk-UA','ru-RU','ar-SA','he-IL','ja-JP','zh-CN','zh-TW','ko-KR','hi-IN'];
  const codes = new Set(locales.map(code => tmdb ? code : code.split('-')[0]));
  if (value) codes.add(value);
  const names = new Intl.DisplayNames(['en'], {type: 'language'});
  const display = code => {
    try { return names.of(code) || code; } catch { return code; }
  };
  const choices = [...codes].map(code => [code, display(code)]).sort((a,b) => a[1].localeCompare(b[1], 'en'));
  if (name === 'wikipedia_language') choices.unshift(['', 'Server default · ' + display(wikiDefault || 'en')]);
  if (tmdb) choices.unshift(['', 'Default · English (US)']);
  return choices;
}

// The visible field searches labels and codes. Submit only the provider code,
// including codes entered by hand for languages outside the suggested list.
function bindSettingsPicker(root, wikiDefault) {
  const field = $('input[type=hidden]', root);
  const input = $('[role=combobox]', root);
  const menu = $('[role=listbox]', root);
  const choices = pickerChoices(field.name, field.value, wikiDefault);
  const labels = new Map(choices);
  const norm = s => s.trim().toLowerCase().replaceAll('_', ' ');
  let matches, active, original = field.value;
  const showValue = () => { input.value = labels.get(field.value) ?? field.value; };
  showValue();

  function highlight(index) {
    menu.children[active]?.classList.remove('active');
    active = index;
    const option = menu.children[active];
    if (!option) { input.removeAttribute('aria-activedescendant'); return; }
    option.classList.add('active');
    input.setAttribute('aria-activedescendant', option.id);
    if (option.offsetTop < menu.scrollTop) menu.scrollTop = option.offsetTop - 4;
    if (option.offsetTop + option.offsetHeight > menu.scrollTop + menu.clientHeight)
      menu.scrollTop = option.offsetTop + option.offsetHeight - menu.clientHeight + 4;
  }
  function open(filter = '') {
    matches = choices.filter(([code, label]) => norm(label).includes(filter) || norm(code).includes(filter));
    const rect = input.getBoundingClientRect();
    const above = rect.top - $('.top').getBoundingClientRect().bottom;
    const below = (window.visualViewport?.height || innerHeight) - rect.bottom;
    const up = below < 225 && above > below;
    menu.classList.toggle('above', up);
    menu.style.maxHeight = Math.min(224, Math.max(90, (up ? above : below) - 12)) + 'px';
    menu.innerHTML = matches.length ? val(matches.map(([code, label], i) => html`<div role="option" id="${menu.id}-${i}" data-code="${code}"
      aria-selected="${String(code === field.value)}"><span>${label}</span>${code && code !== label ? html`<small>${code}</small>` : ''}</div>`)) :
      html`<div class="picker-note">${field.name === 'timezone' ? 'Use the entered time zone' : 'Use the entered language code'} · ${input.value}</div>`.s;
    menu.hidden = false;
    input.setAttribute('aria-expanded', 'true');
    menu.scrollTop = 0;
    highlight(matches.findIndex(([code]) => code === field.value));
  }
  function close(code = field.value) {
    field.value = original = code;
    field.dispatchEvent(new Event('change', { bubbles: true }));
    showValue();
    menu.hidden = true;
    input.setAttribute('aria-expanded', 'false');
    input.removeAttribute('aria-activedescendant');
  }
  input.onfocus = () => input.select();
  input.onclick = () => {
    if (menu.hidden) {
      input.placeholder = field.name === 'timezone' ? 'Find a time zone…' : 'Language or code…';
      input.value = '';
      open();
    } else close();
  };
  input.oninput = () => {
    const term = norm(input.value);
    const exact = choices.find(([code, label]) => norm(code) === term || norm(label) === term);
    field.value = exact ? exact[0] : input.value.trim();
    open(term);
  };
  input.onblur = () => close();
  input.onkeydown = e => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (menu.hidden) open();
      else if (matches.length) {
        const next = e.key === 'ArrowDown' ? active + 1 : active - 1;
        highlight(Math.max(0, Math.min(next, matches.length - 1)));
      }
    } else if (!menu.hidden && ['Enter', 'Escape'].includes(e.key)) {
      e.preventDefault();
      close(e.key === 'Escape' ? original : matches[active]?.[0] ?? field.value);
      input.select();
    }
  };
  menu.onmousedown = e => e.preventDefault();
  menu.onclick = e => {
    const option = e.target.closest('[role=option]');
    if (option) {
      close(option.dataset.code);
      input.select();
    }
  };
}

// ---------------------------------------------------------------- pages
// Each page has its own address and loads only what it shows. A page returns
// its cards and an optional function that connects them once they are in place.
const settingsPages = [
  { id: '', label: 'General', page: settingsGeneral },
  { id: 'sharing', label: 'Sharing', page: settingsSharing },
  { id: 'music', label: 'Music', module: 'music', page: settingsMusic },
  { id: 'video', label: 'Movies & TV', module: 'video', page: settingsVideo },
  { id: 'metadata', label: 'Metadata', admin: true, page: settingsMetadata },
  { id: 'users', label: 'Users', admin: true, page: settingsUsers },
  { id: 'backups', label: 'Backups', admin: true, page: settingsBackups },
];
const settingsURL = id => {
  const context = new URLSearchParams(location.search).get('module') || (availableModules().length > 1 && activeModule?.id);
  return '/settings' + (id ? '/' + id : '') + (context ? '?module=' + context : '');
};

async function pageSettings(view, id = '') {
  const pages = settingsPages.filter(p => (!p.module || hasModule(p.module)) && (!p.admin || ME.is_admin));
  const current = pages.find(p => p.id === id);
  if (!current) {
    view.innerHTML = empty('Page not found', html`<a href="${settingsURL('')}">Open Settings</a>`).s;
    return;
  }
  const s = await api('/api/settings');
  const { content, bind } = await current.page(s);
  const links = admin => pages.filter(p => !p.admin === !admin).map(p => html`<a href="${settingsURL(p.id)}" ${p === current ? raw('aria-current="page"') : ''}>${p.label}</a>`);
  view.innerHTML = html`
    <div class="page-head"><h1 class="page-title">Settings</h1></div>
    <div class="settings">
      <nav class="settings-nav" aria-label="Settings">
        <span>Your account</span>${links(false)}
        ${ME.is_admin ? html`<span title="Applies to every account">Server</span>${links(true)}` : ''}
      </nav>
      <div class="settings-page">${content}</div>
    </div>`.s;
  for (const root of $$('.settings-picker', view)) bindSettingsPicker(root, s.wikipedia_default);
  bind?.(view);
  for (const form of $$('.settings-page form', view)) trackChanges(form);
  $('.settings-nav', view).onclick = e => {
    if (e.target.closest('a') && $('form.changed', view) && !confirm('Leave without saving your changes?')) e.preventDefault();
  };
  view._afterAttach = () => {
    // On a phone the menu is one line that can be wider than the screen.
    const nav = $('.settings-nav', view), link = $('[aria-current]', nav);
    nav.scrollLeft = link.offsetLeft - (nav.clientWidth - link.offsetWidth) / 2;
  };
}

// Save is available once there is something to save.
function trackChanges(form) {
  const button = $('button.primary', form);
  const values = () => new URLSearchParams(new FormData(form)).toString();
  const saved = values();
  const update = () => {
    const changed = values() !== saved;
    form.classList.toggle('changed', changed);
    button.disabled = !changed;
  };
  form.addEventListener('input', update);
  form.addEventListener('change', update);
  update();
}

// Send the values a form returns, then show the page as the server has it now.
function bindSettings(form, values, send = body => api('/api/settings', { method: 'PUT', body })) {
  form?.addEventListener('submit', async e => {
    e.preventDefault();
    try {
      await send(values(form.elements));
      toast('Saved');
      await refreshMe();
      if (form.isConnected) refresh();
    } catch (err) { toast(err.message, true); }
  });
}
// Run the action of a button, with the same reporting.
function bindAction(button, run, done) {
  button?.addEventListener('click', async () => {
    button.disabled = true;
    try {
      const result = await run();
      if (result === false) return;
      toast(done);
      await refreshMe();
      if (button.isConnected) refresh();
    } catch (err) { toast(err.message, true); }
    finally { button.disabled = false; }
  });
}
const flag = field => field.checked ? '1' : '0';
const settingsCard = (id, title, about, fields, extra) => html`<form class="card settings-card" id="${id}">
  <div><h2>${title}</h2>${about ? html`<p class="muted small">${about}</p>` : ''}</div>
  ${fields}
  <div class="row wrap"><button class="primary">Save</button>${extra}</div>
</form>`;
const settingsCheck = (name, on, label, about) => html`<label class="check settings-check">
  <input type="checkbox" name="${name}" ${on ? raw('checked') : ''}><span>${label}${about ? html`<small class="hint">${about}</small>` : ''}</span></label>`;
const settingsLinks = (importing, devices) => html`<div class="card settings-links">
  <a href="${importing}">Import &amp; export</a><a href="${devices}">Devices &amp; tokens</a></div>`;

async function settingsGeneral(s) {
  const modules = availableModules();
  return {
    content: html`
      ${settingsCard('f-general', 'Account', '', html`
        <label class="field">Username<input type="text" name="username" value="${s.username || ME.username}" autocomplete="username" required></label>
        ${settingsPicker('timezone', 'Time zone', s.timezone || ME.timezone, 'Used for diary dates and reports')}
        ${modules.length > 1 ? html`<label class="field">Default diary
          <select name="home_module">${modules.map(m => html`<option value="${m.id}" ${m.id === s.home_module ? raw('selected') : ''}>${m.label}</option>`)}</select>
          <span class="hint">Opens when you sign in</span></label>` : ''}`)}
      ${settingsCard('f-pw', 'Password', s.password_set ? 'Protects your account on the web interface and the API.' : 'No password is set. Anyone who can reach this server has full access.', html`
        ${s.password_set ? html`<label class="field">Current password<input type="password" name="current_password" autocomplete="current-password" required></label>` : ''}
        <label class="field">New password<input type="password" name="password" autocomplete="new-password" minlength="6" required><span class="hint">At least 6 characters</span></label>`,
        s.password_set && !s.multi_user ? html`<button type="button" class="danger" id="pw-remove">Remove password</button>` : '')}`,
    bind(view) {
      bindSettings($('#f-general', view), f => ({
        username: f.username.value, timezone: f.timezone.value,
        ...(f.home_module && { home_module: f.home_module.value }),
      }));
      const form = $('#f-pw', view);
      bindSettings(form, f => ({ password: f.password.value, ...(s.password_set && { current_password: f.current_password.value }) }));
      bindAction($('#pw-remove', view), () => {
        const current_password = form.elements.current_password.value;
        if (!current_password) throw new Error('Enter your current password first');
        return confirm('Remove the password? The interface will be open to everyone.') &&
          api('/api/settings', { method: 'PUT', body: { current_password, password: '' } });
      }, 'Password removed');
    },
  };
}

async function settingsSharing(s) {
  const profile = `${location.origin}/u/${encodeURIComponent(s.username || ME.username)}`;
  const link = (url, title, badges) => html`<div class="row wrap profile-link">
    <a class="small link" href="${url}" target="_blank" rel="noopener">${url}</a>
    <button type="button" class="icon-btn" data-copy="${url}" title="Copy ${title} link" aria-label="Copy ${title} link">${raw(icons.copy)}</button>
    <a class="btn small" href="${badges}">Badges &amp; signatures</a></div>`;
  return {
    content: html`
      ${!s.password_set && !s.multi_user ? html`<div class="notice">Anyone who can reach this server has full access to your account. <a href="${settingsURL('')}">Set a password first</a></div>` : ''}
      ${settingsCard('f-sharing', 'Public profiles', 'A public profile can be opened by anyone with the link, without an account.', html`
        ${hasModule('music') ? html`<div>
          ${settingsCheck('public', s.public === '1', 'Share my music history', 'Anyone can see your listens, charts and reports.')}
          ${s.public === '1' ? link(profile, 'music', '/badges') : ''}</div>` : ''}
        ${hasModule('video') ? html`<div>
          ${settingsCheck('video_public', s.video_public === '1', 'Share my Movies & TV history', 'Anyone can see watched titles, dates and totals. Lists, ratings and resume points stay private.')}
          <div class="share-live" ${s.video_public === '1' ? '' : raw('hidden')}>${settingsCheck('video_public_live', s.video_public_live === '1', 'Also show what I’m watching now')}</div>
          ${s.video_public === '1' ? link(profile + '/video', 'Movies & TV', '/video/badges') : ''}</div>` : ''}`)}`,
    bind(view) {
      const form = $('#f-sharing', view), video = form.elements.video_public;
      video?.addEventListener('change', () => {
        $('.share-live', form).hidden = !video.checked;
        if (!video.checked) form.elements.video_public_live.checked = false;
      });
      bindSettings(form, f => ({
        ...(f.public && { public: flag(f.public) }),
        ...(video && { video_public: flag(video), video_public_live: flag(f.video_public_live) }),
      }));
    },
  };
}

async function settingsMusic(s) {
  const relay = await api('/api/relay');
  const state = relay.enabled ? [plural(relay.pending, 'change') + ' waiting', relay.last_sent && 'last delivery ' + ago(relay.last_sent)].filter(Boolean).join(' · ')
    : relay.pending ? `Off, ${plural(relay.pending, 'change')} waiting` : '';
  return {
    content: html`
      ${settingsCard('f-music', 'Artist pages', '', settingsPicker('wikipedia_language', 'Wikipedia language', s.wikipedia_language, 'For artist biographies'))}
      ${settingsCard('f-relay', 'Relay to ListenBrainz', 'Forwards new listens to ListenBrainz or a compatible server. Imports are not relayed. What cannot be delivered is kept and tried again.', html`
        ${settingsCheck('relay_enabled', s.relay_enabled === '1', 'Relay new listens')}
        ${settingsCheck('relay_edits', s.relay_edits === '1', 'Also change and delete listens there', 'When you edit or delete a listen here, its copy there changes too. ListenBrainz applies deletions once an hour. Listens without a copy there are not added.')}
        <label class="field">User token<input type="password" name="relay_token" value="${s.relay_token}" autocomplete="off">
          <span class="hint">From <a class="link" href="https://listenbrainz.org/settings/" target="_blank" rel="noopener">your ListenBrainz settings</a></span></label>
        <label class="field">Server<input type="text" name="relay_url" value="${s.relay_url}" placeholder="https://api.listenbrainz.org" autocomplete="off">
          <span class="hint">Leave empty for listenbrainz.org</span></label>
        ${state || relay.error ? html`<div class="small muted">${state}${relay.error ? html`<div class="error">Last error: ${relay.error}</div>` : ''}</div>` : ''}`, html`
        <button type="button" class="btn" id="relay-test">Test token</button>
        ${relay.pending ? html`<button type="button" class="ghost" id="relay-retry">Retry now</button><button type="button" class="danger" id="relay-clear">Discard waiting</button>` : ''}`)}
      ${settingsLinks('/import', '/devices')}`,
    bind(view) {
      bindSettings($('#f-music', view), f => ({ wikipedia_language: f.wikipedia_language.value.trim() }));
      const form = $('#f-relay', view);
      bindSettings(form, f => ({ relay_enabled: flag(f.relay_enabled), relay_edits: flag(f.relay_edits), relay_token: f.relay_token.value, relay_url: f.relay_url.value }));
      $('#relay-test', view).onclick = async () => {
        const f = form.elements;
        try {
          const r = await api('/api/relay/test', { method: 'POST', body: { token: f.relay_token.value, url: f.relay_url.value } });
          toast(`Token valid for ${r.user_name}`);
        } catch (err) { toast(err.message, true); }
      };
      bindAction($('#relay-retry', view), async () => {
        await api('/api/relay/retry', { method: 'POST' });
        await new Promise(r => setTimeout(r, 2000));
      }, 'Tried again');
      bindAction($('#relay-clear', view), () => confirm('Discard all listens and changes waiting to be relayed?') && api('/api/relay/queue', { method: 'DELETE' }), 'Discarded');
    },
  };
}

async function settingsVideo(s) {
  const prefs = await api('/api/video/preferences');
  return {
    content: html`
      ${ME.tmdb_configured ? '' : html`<div class="notice">TMDB is not connected, so there are no posters, episode guides or release dates.
        ${ME.is_admin ? html`<a href="${settingsURL('metadata')}">Connect TMDB</a>` : 'An administrator can connect it.'}</div>`}
      ${settingsCard('f-video-prefs', 'Viewing', '', html`
        ${settingsPicker('tmdb_language', 'TMDB language', s.tmdb_language, 'For titles, descriptions and artwork')}
        ${settingsCheck('calendar', prefs.auto_calendar, 'Refresh my release calendar automatically', 'Sends the titles or IDs of active shows and watchlisted movies to TMDB in the background once a day.')}
        ${settingsCheck('watchlist', prefs.auto_watchlist, 'Remove movies from my watchlist when watched', 'Applies to new watches logged here or by paired devices, not to imports.')}`)}
      ${settingsLinks('/video/import', '/video/devices')}
      ${videoCredits()}`,
    bind(view) {
      bindSettings($('#f-video-prefs', view), f => f, async f => {
        await api('/api/settings', { method: 'PUT', body: { tmdb_language: f.tmdb_language.value.trim() } });
        await api('/api/video/preferences', { method: 'PUT', body: { auto_calendar: f.calendar.checked, auto_watchlist: f.watchlist.checked } });
      });
    },
  };
}

async function settingsMetadata(s) {
  const music = hasModule('music'), video = hasModule('video');
  const enrich = music && await api('/api/enrich'), c = enrich?.counts;
  const progress = (label, done, total, images, what) => html`<div><div class="k">${label}</div><div class="v">${fmt(done)} <span class="faint small">/ ${fmt(total)}</span></div>
    <div class="progress"><i style="width:${total ? 100 * done / total : 0}%"></i></div><div class="faint small">${fmt(images)} with ${what}</div></div>`;
  return {
    content: html`
      ${video ? html`${settingsCard('f-tmdb', html`TMDB <span class="badge ${s.tmdb_configured ? 'pub' : ''}">${s.tmdb_configured ? 'connected' : 'not connected'}</span>`,
        'Posters, episode guides, release dates and running times for movies and shows. The server sends title searches and IDs to TMDB as people browse, and in the background for watches without a name and for posters on public badges. It keeps a local copy.', html`
        <label class="field">API read access token or API key
          <input type="password" name="tmdb_token" autocomplete="off" maxlength="4096" required placeholder="${s.tmdb_configured ? 'Saved. Enter another to replace it.' : ''}">
          <span class="hint"><a class="link" href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener">Get one from TMDB</a></span></label>`,
        s.tmdb_configured ? html`<button type="button" class="danger" id="tmdb-clear">Disconnect</button>` : '')}` : ''}
      ${music ? html`${settingsCard('f-meta', 'Artists and albums', 'Details come from MusicBrainz, artwork from the Cover Art Archive, fanart.tv and Deezer, and biographies from Wikipedia.', html`
        ${settingsCheck('enrich', s.enrich_disabled !== '1', 'Fetch details and artwork in the background')}
        ${settingsPicker('wiki_lang', 'Default Wikipedia language', s.wiki_lang || 'en', 'For public profiles and users without a preference')}
        <label class="field">fanart.tv API key<input type="text" name="fanart_key" value="${s.fanart_key || ''}" autocomplete="off">
          <span class="hint">Optional, for artist photos and backgrounds. <a class="link" href="https://fanart.tv/get-an-api-key/" target="_blank" rel="noopener">Get one</a></span></label>
        <label class="field">Last.fm API key<input type="text" name="lastfm_key" value="${s.lastfm_key || ''}" autocomplete="off">
          <span class="hint">Needed for Last.fm imports. <a class="link" href="https://www.last.fm/api/account/create" target="_blank" rel="noopener">Create one</a></span></label>`)}
      <div class="card settings-card" id="enrich">
        <div class="row wrap"><h2>Progress</h2><span class="spacer"></span><button type="button" class="btn small" id="retry">Retry missing artwork</button></div>
        <div class="kv">${progress('Artists', c.artists_enriched, c.artists_total, c.artists_with_image, 'image')}${progress('Albums', c.albums_enriched, c.albums_total, c.albums_with_image, 'cover')}</div>
        <div class="faint small">${enrich.worker.current ? html`Working on <b>${enrich.worker.current}</b>` : enrich.worker.enabled ? 'Nothing to do' : 'Background fetching is off'}${enrich.worker.error ? html`<br>Last error: ${enrich.worker.error}` : ''}</div>
      </div>` : ''}
      ${video ? videoCredits() : ''}`,
    bind(view) {
      bindSettings($('#f-tmdb', view), f => ({ tmdb_token: f.tmdb_token.value.trim() }));
      bindAction($('#tmdb-clear', view), () => confirm('Disconnect TMDB for every account?') && api('/api/settings', { method: 'PUT', body: { tmdb_token: '' } }), 'TMDB disconnected');
      bindSettings($('#f-meta', view), f => ({
        wiki_lang: f.wiki_lang.value, fanart_key: f.fanart_key.value, lastfm_key: f.lastfm_key.value, enrich_disabled: f.enrich.checked ? '0' : '1',
      }));
      bindAction($('#retry', view), () => api('/api/enrich/retry', { method: 'POST' }), 'Queued');
    },
  };
}

async function settingsUsers(s) {
  const { users } = await api('/api/users');
  const self = u => u.username.toLowerCase() === (s.username || ME.username).toLowerCase();
  return {
    content: html`<section class="card settings-card" id="users">
      <div class="row wrap"><h2>Users</h2><span class="spacer"></span>${s.password_set ? html`<button type="button" class="primary small" id="user-add">${raw(icons.plus)} Add user</button>` : ''}</div>
      ${s.password_set ? '' : html`<div class="notice">Set a password for your own account before adding more users. <a href="${settingsURL('')}">Set a password</a></div>`}
      <div>${users.map((u, i) => {
        const profiles = [hasModule('music') && u.public && ['music', ''], u.video_public && ['Movies & TV', '/video']].filter(Boolean);
        return html`<div class="user-row"><div>
          <div><b>${u.username}</b>${self(u) ? html`<span class="badge">you</span>` : ''}${u.is_admin ? html`<span class="badge admin">admin</span>` : ''}</div>
          <div class="muted small">${hasModule('music') ? plural(u.listens, 'listen') + ' · ' : ''}since ${fmtDate(u.created_at)}${profiles.map(([label, path], i) => html`${i ? ', ' : ' · public '}<a class="link" href="/u/${encodeURIComponent(u.username)}${path}">${label}</a>`)}</div></div>
          <button type="button" class="btn small" data-user="${i}" aria-label="Edit ${u.username}">Edit</button></div>`;
      })}</div></section>`,
    bind(view) {
      const changed = async text => { toast(text); await refreshMe(); if (view.isConnected) refresh(); };
      $('#user-add', view)?.addEventListener('click', () => {
        const { el, close } = openModal('Add user', html`<form class="settings-card">
          <label class="field">Username<input type="text" name="username" required autocomplete="off"></label>
          <label class="field">Password<input type="password" name="password" required minlength="6" autocomplete="new-password"><span class="hint">At least 6 characters</span></label>
          ${settingsCheck('is_admin', false, 'Administrator', 'Can change server settings, manage users and download backups.')}
          <div class="row"><button class="primary">Add user</button><button type="button" class="ghost" data-close>Cancel</button></div></form>`);
        const form = $('form', el), f = form.elements;
        f.username.focus();
        form.onsubmit = async e => {
          e.preventDefault();
          try {
            await api('/api/users', { method: 'POST', body: { username: f.username.value, password: f.password.value, is_admin: f.is_admin.checked } });
            close();
            changed(f.username.value + ' added');
          } catch (err) { toast(err.message, true); }
        };
      });
      for (const button of $$('[data-user]', view)) button.onclick = () => {
        const u = users[button.dataset.user];
        const { el, close } = openModal(u.username, html`<form class="settings-card">
          <label class="field">New password<input type="password" name="password" minlength="6" autocomplete="new-password"><span class="hint">Leave empty to keep the current one</span></label>
          ${self(u) ? '' : settingsCheck('is_admin', u.is_admin, 'Administrator', 'Can change server settings, manage users and download backups.')}
          <div class="row"><button class="primary">Save</button><button type="button" class="ghost" data-close>Cancel</button>
            ${self(u) ? '' : html`<span class="spacer"></span><button type="button" class="danger" data-remove>Delete user</button>`}</div></form>`);
        const form = $('form', el), f = form.elements;
        trackChanges(form);
        form.onsubmit = async e => {
          e.preventDefault();
          const body = {};
          if (f.password.value) body.password = f.password.value;
          if (f.is_admin && f.is_admin.checked !== u.is_admin) body.is_admin = f.is_admin.checked;
          try {
            await api('/api/users/' + u.id, { method: 'PUT', body });
            close();
            changed('Saved');
          } catch (err) { toast(err.message, true); }
        };
        const remove = $('[data-remove]', el);
        if (remove) remove.onclick = async () => {
          if (!confirm(`Delete user "${u.username}" and all of their diary entries? This cannot be undone.`)) return;
          try {
            await api('/api/users/' + u.id, { method: 'DELETE' });
            close();
            changed(`Deleted ${u.username}`);
          } catch (err) { toast(err.message, true); }
        };
      };
    },
  };
}

async function settingsBackups() {
  const b = await api('/api/backups');
  const intervals = [[0, 'Off'], [1, 'Every day'], [7, 'Every week'], [30, 'Every 30 days']];
  if (!intervals.some(([days]) => days === b.days)) intervals.push([b.days, `Every ${b.days} days`]);
  return {
    content: html`
      ${settingsCard('f-backup', 'Automatic backups', 'Complete copies of the database with every account, history and setting. They contain access tokens, so keep them private. Artwork is not included and is fetched again after a restore.', html`
        <div class="form-grid">
          <label class="field">Back up<select name="days">${intervals.map(([days, label]) => html`<option value="${days}" ${days === b.days ? raw('selected') : ''}>${label}</option>`)}</select></label>
          <label class="field">Backups to keep<input type="number" name="keep" min="1" max="1000" required value="${b.keep}"></label>
        </div>
        <div class="hint">Saved in <span class="path">${b.dir}</span>. When there are more, the oldest are deleted.</div>
        ${b.error ? html`<div class="small error">Last backup failed: ${b.error}</div>` : ''}`)}
      <section class="card settings-card" id="backups">
        <div class="row wrap"><h2>Backups</h2><span class="spacer"></span><button type="button" class="btn small" id="backup-now">Back up now</button></div>
        ${b.backups.length ? html`<table class="jobs"><tbody>
          ${b.backups.slice(0, 10).map(f => html`<tr><td>${fmtStamp(f.created_at)}</td><td class="faint">${fmt(Math.max(1, Math.round(f.size / 1024)))} kB</td><td><a class="ghost btn small" download href="/api/backups/${f.name}">Download</a></td></tr>`)}</tbody></table>
          ${b.backups.length > 10 ? html`<div class="faint small">${plural(b.backups.length - 10, 'older one is', 'older ones are')} in the folder.</div>` : ''}` : html`<div class="muted small">No backups yet.</div>`}
      </section>`,
    bind(view) {
      bindSettings($('#f-backup', view), f => ({ backup_days: f.days.value, backup_keep: f.keep.value }));
      bindAction($('#backup-now', view), () => api('/api/backups', { method: 'POST' }), 'Backup written');
    },
  };
}
