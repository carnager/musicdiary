'use strict';

// History pages, date editing and selection. Both diaries share this file, so
// listens and watches are browsed, changed and exported in the same way.

// ---------------------------------------------------------------- dates
// Entries use the time zone of the account they belong to, like the reports.
function diaryZone() {
  const zone = VIEW_USER && ME?.viewing ? ME.viewing.timezone : ME?.timezone;
  return zone && zone !== 'Local' ? zone : undefined;
}
const zoneFormats = new Map();
function zoneFormat(at, options, locale) {
  const timeZone = diaryZone();
  const key = timeZone + locale + JSON.stringify(options);
  let format = zoneFormats.get(key);
  if (!format) {
    try { format = new Intl.DateTimeFormat(locale, { ...options, timeZone }); }
    catch { format = new Intl.DateTimeFormat(locale, options); }
    zoneFormats.set(key, format);
  }
  return locale ? Object.fromEntries(format.formatToParts(at * 1000).map(p => [p.type, p.value])) : format.format(at * 1000);
}
const fmtClock = at => zoneFormat(at, { hour: '2-digit', minute: '2-digit' });
const fmtDay = at => zoneFormat(at, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
const fmtStamp = at => zoneFormat(at, { dateStyle: 'medium', timeStyle: 'short' });
const nowSeconds = () => Math.floor(Date.now() / 1000);

// Convert between timestamps and the value of a datetime-local field.
function toField(at) {
  const p = zoneFormat(at, { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }, 'en-US');
  return `${p.year.padStart(4, '0')}-${p.month}-${p.day}T${p.hour}:${p.minute}:${p.second}`;
}
const dayKey = at => toField(at).slice(0, 10);
function fromField(value) {
  const wall = Date.parse(value + 'Z') / 1000;
  if (!Number.isFinite(wall)) return NaN;
  let at = wall;
  // The second pass settles times close to a daylight saving change.
  for (let i = 0; i < 2; i++) at = wall - (Date.parse(toField(at) + 'Z') / 1000 - at);
  return Math.floor(at);
}
// Release dates have no time of day. Count them as an evening.
const releaseTime = day => Math.min(fromField(day + 'T20:00:00'), nowSeconds());

// ---------------------------------------------------------------- rows
const entryPick = name => canEdit() ? html`<input type="checkbox" class="pick" aria-label="Select ${name}">` : '';
const entryTools = name => canEdit() ? html`<button class="icon-btn tool" data-entry-edit title="Edit" aria-label="Edit ${name}">${raw(icons.pencil)}</button><button class="icon-btn tool" data-entry-delete title="Delete" aria-label="Delete ${name}">${raw(icons.trash)}</button>` : '';

// Append rows under a heading for each day, continuing the last day shown.
function appendDays(box, entries, row) {
  for (const e of entries) {
    const at = e.at ?? e.listened_at, day = dayKey(at);
    let group = box.lastElementChild;
    if (group?.dataset.day !== day) {
      box.insertAdjacentHTML('beforeend', html`<div class="day-group" data-day="${day}">
        <h3 class="day-head">${fmtDay(at)}<button class="pick-day ghost small">Select day</button></h3></div>`.s);
      group = box.lastElementChild;
    }
    group.insertAdjacentHTML('beforeend', row(e).s);
  }
}

// ---------------------------------------------------------------- date dialog
// Items have a current time (at) when they are being edited, and optionally a
// release day and a runtime in minutes. They are in the order of viewing.
// save() receives the items with their new times.
function openDateDialog({ title, action, items, editing = false, lookup, remove, save }) {
  const many = items.length > 1;
  const starts = Math.min(...items.map(i => i.at)), ends = Math.max(...items.map(i => i.at));
  const runtimes = items.map(i => i.runtime).filter(Boolean);
  const typical = runtimes.reduce((a, b) => a + b, 0) / runtimes.length;
  const length = i => (i.runtime || typical) * 60;
  const modes = many ? [
    editing && starts !== ends && ['keep', 'Move together', 'The earliest moves to this time and the rest keep their distance.'],
    ['same', 'All at the same time', ''],
    runtimes.length && ['sequence', 'One after another', 'Starting at this time, spaced by runtime.'],
    items.every(i => i.release) && ['release', 'On their release dates', ''],
  ].filter(Boolean) : [['same']];
  const initial = editing ? starts : nowSeconds();
  const { el, close } = openModal(title, html`<form class="date-form">
    ${many ? html`<div class="date-modes" role="radiogroup" aria-label="How to date ${items.length} entries">${modes.map(([key, label, hint], i) => html`
      <label class="check"><input type="radio" name="mode" value="${key}" ${i ? '' : raw('checked')}> <span>${label}${hint ? html`<small class="hint">${hint}</small>` : ''}</span></label>`)}</div>` : ''}
    <div class="date-pick">
      <label class="field"><span>Date and time</span><input type="datetime-local" name="at" step="1" value="${toField(initial)}" required></label>
      <div class="row wrap date-quick">${editing ? '' : html`<button type="button" class="btn small" data-at="now">Now</button>`}</div>
    </div>
    <div class="muted small date-summary" role="status"></div>
    <div class="row"><button class="primary">${action}</button><button type="button" class="ghost" data-close>Cancel</button>
      ${remove ? html`<span class="spacer"></span><button type="button" class="danger" data-remove>Delete</button>` : ''}</div>
  </form>`);
  const form = $('form', el), field = form.elements.at, submit = $('button.primary', form);
  const mode = () => many ? form.elements.mode.value : 'same';
  let touched = false;
  function times() {
    if (mode() === 'release') return items.map(i => releaseTime(i.release));
    // An hour can repeat when clocks change. Leave an untouched time alone.
    let at = field.value === toField(initial) ? initial : fromField(field.value);
    if (mode() === 'keep') return items.map(i => i.at + at - starts);
    if (mode() === 'sequence') return items.map(i => Math.round(at += length(i)));
    return items.map(() => at);
  }
  function update() {
    const sequence = mode() === 'sequence';
    $('.date-pick', form).hidden = field.disabled = mode() === 'release';
    $('.date-pick span', form).textContent = sequence ? 'Started watching' : mode() === 'keep' ? 'Earliest entry' : 'Date and time';
    const all = times(), from = Math.min(...all), to = Math.max(...all);
    const error = !Number.isFinite(from) ? 'Enter a date and time' : from < 1 ? 'Choose a date after 1970'
      : to > nowSeconds() + 60 ? (many ? 'The last entry would be in the future' : 'Choose a time that isn’t in the future') : '';
    submit.disabled = !!error;
    const summary = $('.date-summary', form);
    summary.classList.toggle('error', !!error);
    summary.textContent = error || (many && from !== to ? fmtStamp(from) + ' – ' + fmtStamp(to) : fmtStamp(from)) + (diaryZone() ? ' · ' + diaryZone() : '');
  }
  function quick(label, at) {
    const row = $('.date-quick', form);
    row.insertAdjacentHTML('beforeend', html`<button type="button" class="btn small" data-at="${at}">${label}</button>`.s);
  }
  const offerRelease = day => day && releaseTime(day) > 0 && quick('Release day · ' + releaseDay(day), releaseTime(day));
  if (!many) {
    offerRelease(items[0].release);
    if (!items[0].release) lookup?.().then(offerRelease).catch(() => {});
  }
  form.onclick = e => {
    const chip = e.target.closest('[data-at]');
    if (chip) {
      field.value = toField(chip.dataset.at === 'now' ? nowSeconds() : Number(chip.dataset.at));
      touched = true;
      update();
    } else if (e.target.closest('[data-remove]')) { close(); remove(); }
  };
  field.oninput = () => { touched = true; update(); };
  for (const radio of $$('[name=mode]', form)) radio.onchange = () => {
    // New watches in a row should end now rather than start now.
    if (!editing && !touched) field.value = toField(nowSeconds() - (mode() === 'sequence' ? Math.ceil(items.reduce((n, i) => n + length(i), 0)) : 0));
    update();
  };
  form.onsubmit = async e => {
    e.preventDefault();
    update();
    if (submit.disabled) return;
    const all = times();
    submit.disabled = true;
    try {
      await save(items.map((item, i) => ({ ...item, at: all[i] })));
      close();
    } catch (err) {
      toast(err.message, true);
      submit.disabled = false;
    }
  };
  update();
  field.focus();
}

// ---------------------------------------------------------------- editing
const entryAPI = {
  music: ['/api/listens', at => ({ listened_at: at })],
  video: ['/api/video/history', at => ({ watched_at: new Date(at * 1000).toISOString() })],
};
const entryID = e => Number(e.ref.split(':')[1]);
const ofModule = (entries, name) => entries.filter(e => e.ref.startsWith(name + ':'));
function entryCount(entries) {
  const listens = ofModule(entries, 'music').length;
  if (listens === entries.length) return plural(listens, 'listen');
  return listens ? plural(entries.length, 'entry', 'entries') : plural(entries.length, 'watch', 'watches');
}
async function moveEntries(entries) {
  for (const [name, [url, time]] of Object.entries(entryAPI)) {
    const body = ofModule(entries, name).map(e => ({ id: entryID(e), ...time(e.at) }));
    if (body.length) await api(url, { method: 'PATCH', body });
  }
}
// Names of a listen, for its row in any list.
const listenData = (artist, track, album) => html`data-artist="${artist}" data-track="${track}" data-album="${album || ''}"`;
const isListen = row => row.dataset.entry.startsWith('music:');
const readEntry = row => ({ ref: row.dataset.entry, at: Number(row.dataset.at) });

function editEntries(entries) {
  const single = entries.length === 1 && entries[0];
  openDateDialog({
    title: single ? 'Change date' : 'Change date of ' + entryCount(entries),
    action: 'Save', editing: true, items: entries,
    remove: single ? () => deleteEntries(entries) : null,
    lookup: single && single.ref.startsWith('video:') && ME.tmdb_configured ? async () => {
      const d = await api('/api/video/tmdb/history/' + entryID(single));
      return d && (d.kind === 'movie' ? d.release : d.aired);
    } : null,
    save: async edited => {
      await moveEntries(edited);
      toast(single ? 'Date changed' : entryCount(edited) + ' changed');
      refresh();
    },
  });
}

async function deleteEntries(entries, question) {
  if (!confirm(question || `Delete ${entries.length === 1 ? 'this ' + (entries[0].ref.startsWith('music:') ? 'listen' : 'watch') : entryCount(entries)}?`)) return;
  try {
    for (const [name, [url]] of Object.entries(entryAPI)) {
      const ids = ofModule(entries, name).map(entryID);
      if (ids.length) await api(url, { method: 'DELETE', body: { ids } });
    }
    toast(entryCount(entries) + ' deleted');
    // A title page can be addressed by one of the watches just deleted.
    const page = location.pathname.match(/^\/video\/title\/history\/(\d+)$/);
    if (page && entries.some(e => e.ref === 'video:' + page[1])) {
      const gone = new Set(entries.map(e => e.ref));
      const left = $$('#view [data-watches]').flatMap(el => el.dataset.watches.split(',')).find(id => !gone.has('video:' + id));
      navigate(left ? '/video/title/history/' + left + location.search : '/video/history', true);
      return;
    }
    refresh();
  } catch (err) { toast(err.message, true); }
}

// Reload the page after a change without losing the reader's place.
function refresh() {
  const season = $('.season-tabs [aria-current]')?.dataset.seasonNumber;
  const days = $$('#view .journal-day');
  return render({ rows: $$('#view [data-entry]').length, days: days.length, open: days.filter(d => d.classList.contains('open')).map(d => d.dataset.day), y: scrollY, season });
}

document.addEventListener('click', e => {
  const btn = e.target.closest('[data-entry-edit], [data-entry-delete]');
  if (!btn) return;
  e.preventDefault();
  const row = btn.closest('[data-entry]'), entries = [readEntry(row)];
  if (btn.hasAttribute('data-entry-delete')) deleteEntries(entries);
  else if (isListen(row)) editListens([row]);
  else editEntries(entries);
});

// ---------------------------------------------------------------- selection
let selection = null;
const entryActions = [
  ['Change date', rows => editEntries(rows.map(readEntry)), 'primary'],
  ['Edit names', rows => editListens(rows), 'btn', isListen],
  ['Delete', rows => deleteEntries(rows.map(readEntry)), 'danger'],
];

// Turn the rows in box into a list to pick from. Each action gets the chosen
// rows. The optional fourth item tells which rows it can work with.
function startSelection(box, actions = entryActions.filter(([, , , suits]) => !suits || $$('[data-entry]', box).some(suits))) {
  selection?.close();
  const events = new AbortController();
  const picks = () => $$('.pick', box);
  const chosen = () => picks().filter(p => p.checked).map(p => p.parentElement);
  let last = null;
  const bar = document.createElement('div');
  bar.className = 'select-bar';
  bar.setAttribute('role', 'toolbar');
  bar.setAttribute('aria-label', 'Selected entries');
  bar.innerHTML = html`<b aria-live="polite"></b><button class="ghost small" data-all></button><span class="spacer"></span>
    ${actions.map(([label, , cls], i) => html`<button class="${cls || 'btn'} small" data-action="${i}">${label}</button>`)}
    <button class="icon-btn" data-done title="Stop selecting" aria-label="Stop selecting">${raw(icons.close)}</button>`.s;
  function update() {
    const rows = chosen();
    $('b', bar).textContent = fmt(rows.length) + ' selected';
    $('[data-all]', bar).textContent = rows.length && rows.length === picks().length ? 'Select none' : 'Select all shown';
    actions.forEach(([, , , suits], i) => { $(`[data-action="${i}"]`, bar).disabled = !(suits ? rows.filter(suits) : rows).length; });
    for (const row of picks()) row.parentElement.classList.toggle('picked', row.checked);
  }
  const set = (list, on) => { for (const p of list) p.checked = on; update(); };
  const close = () => {
    events.abort();
    bar.remove();
    set(picks(), false);
    box.classList.remove('selecting');
    document.body.classList.remove('has-selection');
    selection = null;
  };
  bar.onclick = e => {
    const btn = e.target.closest('button');
    if (!btn) return;
    if (btn.hasAttribute('data-done')) close();
    else if (btn.hasAttribute('data-all')) set(picks(), chosen().length !== picks().length);
    else {
      const [, run, , suits] = actions[btn.dataset.action];
      run(suits ? chosen().filter(suits) : chosen());
    }
  };
  // While selecting, a click anywhere on a row picks it.
  box.addEventListener('click', e => {
    const day = e.target.closest('.pick-day');
    if (day) {
      e.stopPropagation();
      const rows = $$('.pick', day.closest('.day-group'));
      set(rows, rows.some(p => !p.checked));
      return;
    }
    const all = picks();
    const pick = all.find(p => p.parentElement.contains(e.target));
    if (!pick) return;
    if (e.target !== pick) {
      e.preventDefault();
      e.stopPropagation();
      pick.checked = !pick.checked;
    }
    const from = all.indexOf(last), to = all.indexOf(pick);
    last = pick;
    if (e.shiftKey && from >= 0) {
      getSelection().removeAllRanges();
      set(all.slice(Math.min(from, to), Math.max(from, to) + 1), pick.checked);
    } else update();
  }, { signal: events.signal, capture: true });
  document.addEventListener('keydown', e => { if (e.key === 'Escape' && !$('.modal-bg')) close(); }, { signal: events.signal });
  box.classList.add('selecting');
  document.body.classList.add('has-selection');
  document.body.append(bar);
  selection = { box, close };
  update();
}
const selectButton = () => canEdit() ? html`<button class="ghost small" data-select>Select</button>` : '';
function bindSelect(root, box, actions) {
  const button = $('[data-select]', root);
  if (button) button.onclick = () => selection?.box === box ? selection.close() : startSelection(box, actions);
}

// ---------------------------------------------------------------- history page
// page describes one diary:
//   title, search            heading, and what the search field looks for
//   summary(data)            text below the heading
//   views                    optional buttons that switch the layout
//   url(params), logs        address of the page data; [label, action] buttons
//   period                   range shown when none is in the address
//   row(entry), entries(data), cursor(data, params)
//   kinds, exports(params)   choices for the type filter; [label, link] pairs
//   banner(data), above()    optional content before the list
//   observe                  called with the view, returns a function to call for new rows
async function historyPage(view, q, page) {
  const params = new URLSearchParams(q);
  // The sidebar link carries the open module for its colours and menu only.
  params.delete('module');
  if (!params.has('period') && !params.has('from') && !params.has('to')) params.set('period', page.period);
  const exportParams = new URLSearchParams(params);
  const wanted = view._keep?.rows || 0;
  const load = () => {
    params.set('limit', Math.min(200, Math.max(100, wanted)));
    return api(page.url(params));
  };
  const [first, above] = await Promise.all([load(), page.above?.()]);
  const range = first.range;
  const asc = q.get('order') === 'asc';
  const searching = ['q', 'kind'].some(k => q.get(k));
  const option = (key, value, label) => html`<option value="${value}" ${(q.get(key) || '') === value ? raw('selected') : ''}>${label}</option>`;
  view.innerHTML = html`
    <div class="page-head">
      <div><h1 class="page-title">${page.title}</h1><div class="page-sub">${page.summary(first)} · ${range.label}</div></div>
      <div class="row wrap">${periodControl(range, q)}
        ${canEdit() ? page.logs.map(([label], i) => html`<button class="${i ? 'btn' : 'primary'} small" data-log="${i}">${raw(icons.plus)} ${label}</button>`) : ''}</div>
    </div>
    ${page.banner?.(first)}
    <div id="np-slot"></div>
    ${above}
    <div class="history-tools">
      <form class="video-filter row wrap" role="search">
        <input type="search" name="q" placeholder="Search ${page.search}…" aria-label="Search titles" maxlength="160" value="${q.get('q')}">
        ${page.kinds ? html`<select name="kind" aria-label="Type">${page.kinds.map(([value, label]) => option('kind', value, label))}</select>` : ''}
        <select name="order" aria-label="Sort order">${option('order', '', 'Newest first')}${option('order', 'asc', 'Oldest first')}</select>
        <button class="btn">Search</button>
        ${searching || asc ? html`<button type="reset" class="ghost">Clear</button>` : ''}
      </form>
      <div class="row wrap">${page.views}${selectButton()}
        ${page.exports ? html`<span class="row export-links"><span class="muted small">Export</span>${page.exports(exportParams).map(([label, href]) => html`<a class="btn ghost small" download href="${href}">${label}</a>`)}</span>` : ''}</div>
    </div>
    <div class="history-list"></div>
    <div class="loading history-end"><div class="spinner"></div></div>`.s;
  bindPeriod(view, q, { persist: false });
  bindVideoFilter(view, q);
  for (const b of $$('[data-log]', view)) b.onclick = page.logs[b.dataset.log][1];
  const box = $('.history-list', view), end = $('.history-end', view);
  bindSelect(view, box);
  const observe = page.observe?.(view);

  let next;
  function add(data) {
    const entries = page.entries(data);
    appendDays(box, entries, page.row);
    next = page.cursor(data, params);
    if (next) return;
    if (box.childElementCount) end.innerHTML = `<span class="faint">${asc ? 'No newer entries.' : 'No older entries.'}</span>`;
    else end.outerHTML = (searching || range.period !== 'all' || page.banner?.(first) ? empty('No matching entries', html`<a href="${location.pathname}?${q.get('view') ? 'view=list&' : ''}period=all">Show everything</a>`) : page.empty).s;
  }
  add(first);
  while (next && $$('[data-entry]', box).length < wanted) add(await load());

  onEnd(view, end, () => !!next, async () => { add(await load()); observe?.(); });
}

// Load more whenever the end of the list comes close to the screen.
function onEnd(view, end, pending, load) {
  let busy = false, failed = false;
  async function more() {
    if (busy || failed || !pending()) return;
    busy = true;
    try { await load(); }
    catch (err) {
      failed = true;
      toast(err.message, true);
      end.innerHTML = '<button class="btn">Try again</button>';
      $('button', end).onclick = () => refresh();
    }
    busy = false;
    if (end.isConnected && end.getBoundingClientRect().top < innerHeight + 400) more();
  }
  const attach = view._afterAttach;
  view._afterAttach = () => {
    attach?.();
    const cleanup = currentCleanup;
    const visible = new IntersectionObserver(es => es.some(e => e.isIntersecting) && more(), { rootMargin: '600px' });
    if (pending()) visible.observe(end);
    currentCleanup = () => { visible.disconnect(); cleanup?.(); };
  };
}

// ---------------------------------------------------------------- import & export
function dropZone(accept, hint) {
  return html`<label class="drop"><input type="file" accept="${accept}" hidden>
    <div><b>Drop a file here</b> or click to choose one</div><div class="hint">${hint}</div></label>`;
}
function bindDrop(view, upload) {
  const drop = $('.drop', view), input = $('input', drop);
  const take = async file => {
    if (!file || drop.hasAttribute('aria-busy')) return;
    drop.setAttribute('aria-busy', 'true');
    toast(`Uploading ${file.name}…`);
    try { await upload(file); } catch (err) { toast(err.message, true); }
    drop.removeAttribute('aria-busy');
    input.value = '';
  };
  input.onchange = () => take(input.files[0]);
  drop.ondragover = e => { e.preventDefault(); drop.classList.add('over'); };
  drop.ondragleave = () => drop.classList.remove('over');
  drop.ondrop = e => { e.preventDefault(); drop.classList.remove('over'); take(e.dataTransfer.files[0]); };
}
function exportCard(text, links, history) {
  return html`<section class="section card" id="export"><h2>Export &amp; backup</h2>
    <p class="muted small">${text} To export a selection, filter <a class="link" href="${history[1]}">${history[0]}</a> first.</p>
    <div class="row wrap">${links.map(([label, href]) => html`<a class="btn" download href="${href}">${label}</a>`)}</div></section>`;
}
