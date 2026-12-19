// The Memory page: review what Cully remembers, edit it, pin it, delete one record or everything from one
// session or folder, export it, and set what is captured on its own.
// Both local and configured hosted stores expose the same review actions.
(function () {
  'use strict';
  const K = window.CullyKit;
  if (!K) return;
  const { h, api, toast, icon, confirmDialog } = K;
  const FIELDS = [['summary', 'Summary'], ['approach', 'Approach'], ['outcome', 'Outcome'], ['issue', 'Issue'], ['learning', 'Learning'], ['next_steps', 'Next steps']];
  const SOURCE_WORD = { session: 'Captured from a session', code: 'From code', user: 'Edited by you', agent: 'Saved by an agent' };
  const BLANK = () => ({ q: '', kind: '', area: '', project: '', status: '', source: '', pinned: '' });
  const M = { info: null, f: BLANK(), list: null, offset: 0, sel: '', rec: null, recErr: '', editing: false, err: '', infoErr: '', loading: false, root: null, timer: 0, seq: 0, capture: null, filtersOpen: false, toolsOpen: false, storageOpen: false, drafts: {} };
  const clip = (s, n) => { s = String(s || '').replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n - 1) + '…' : s; };
  const when = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }); };
  const size = (n) => n > 1048576 ? (n / 1048576).toFixed(1) + ' MB' : n > 1024 ? Math.round(n / 1024) + ' KB' : (n || 0) + ' bytes';

  function page(root, id) {
    if (M.root !== root) M.bf = null; // a new page gets a new backfill card; redraws on the same page keep it
    M.root = root;
    if (id !== M.sel) { M.sel = id || ''; M.rec = null; M.recErr = ''; M.editing = !!M.drafts[M.sel]; }
    draw();
    loadInfo().then(() => { if (!M.info || !M.info.browsable) return; loadList(); if (M.sel) loadRecord(M.sel); });
  }
  const here = () => M.root && document.body.contains(M.root) && /^#\/insights\/memory/.test(location.hash);

  async function loadInfo() {
    try { M.info = await api('/api/memory'); M.capture = M.info.capture; M.infoErr = ''; } catch (e) { M.infoErr = e.message; }
    if (here()) draw();
  }
  async function loadList(keepOffset) {
    if (!keepOffset) M.offset = 0;
    const seq = ++M.seq;
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(M.f)) if (v) p.set(k, v);
    p.set('offset', String(M.offset));
    M.loading = true;
    try { const r = await api('/api/memory/records?' + p); if (seq === M.seq) { M.list = r; M.err = ''; } } catch (e) { if (seq === M.seq) M.err = e.message; }
    if (seq === M.seq) {
      M.loading = false;
      if (here() && /^#\/insights\/memory\/?$/.test(location.hash) && !M.sel && !Object.keys(M.drafts).length && !Object.values(M.f).some(Boolean) && M.list && M.list.entries.length) {
        M.sel = M.list.entries[0].id;
        M.rec = null;
        M.recErr = '';
        M.editing = false;
        window.history.replaceState(null, '', '#/insights/memory/' + M.sel);
        loadRecord(M.sel);
      }
    }
    if (here()) draw();
  }
  async function loadRecord(id) {
    try { const r = await api('/api/memory/records/' + encodeURIComponent(id)); if (M.sel === id) { M.rec = r; M.recErr = ''; } }
    catch (e) { if (M.sel === id) { M.rec = null; M.recErr = e.status === 404 ? 'That record no longer exists. It may have been deleted.' : e.message; } }
    if (here()) draw();
  }
  const refreshAll = async () => { await loadInfo(); await loadList(true); if (M.sel) await loadRecord(M.sel); };

  // ---------- the page ----------
  function draw() {
    if (!M.root) return;
    const keep = M.root.querySelector('.mem-search');
    const focusSearch = keep && document.activeElement === keep;
    const pos = keep ? [keep.selectionStart, keep.selectionEnd] : null;
    const activeEditor = M.root.querySelector('.mem-edit textarea:focus');
    const editFocus = activeEditor ? { label: activeEditor.getAttribute('aria-label'), start: activeEditor.selectionStart, end: activeEditor.selectionEnd } : null;
    const main = [head(), modeCard()];
    if (M.infoErr && !M.info) main.push(h('div', { class: 'err', role: 'alert' }, 'Could not load memory: ' + M.infoErr + ' ', h('button', { type: 'button', class: 'btn ghost small', onclick: () => loadInfo() }, 'Try again')));
    else if (M.info && M.info.browsable) main.push(browser());
    else if (M.info) main.push(h('section', { class: 'mem-card mem-unavail', role: 'note' }, h('h2', {}, 'Not available in MCP mode'), h('p', {}, M.info.notice || 'This memory store cannot be browsed from here.')));
    else main.push(h('p', { class: 'faint', role: 'status' }, 'Loading memory…'));
    const tools = h('details', { class: 'mem-tools mem-settings', open: M.toolsOpen, ontoggle: (ev) => { M.toolsOpen = ev.currentTarget.open; if (M.toolsOpen && window.CullyBackfill && window.CullyBackfill.refresh) window.CullyBackfill.refresh(); } },
      h('summary', { class: 'mem-settings-summary' }, h('span', {}, 'Capture & import settings'), h('span', { class: 'faint small' }, M.capture && M.capture.settings && M.capture.settings.mode === 'paused' ? 'Capture paused' : 'Manage what gets remembered')),
      h('div', { class: 'mem-settings-body' }, captureCard(), window.CullyBackfill ? h('section', { class: 'mem-card mem-backfill', 'aria-label': 'Backfill memory' }, M.bf || (M.bf = window.CullyBackfill.panel())) : null));
    main.push(tools);
    M.root.replaceChildren(h('div', { class: 'mem-page' }, ...main));
    if (editFocus) { const field = M.root.querySelector('.mem-edit textarea[aria-label="' + editFocus.label + '"]'); if (field) { field.focus(); field.setSelectionRange(editFocus.start, editFocus.end); } }
    if (focusSearch) { const s = M.root.querySelector('.mem-search'); if (s) { s.focus(); if (pos) s.setSelectionRange(pos[0], pos[1]); } }
  }
  function head() {
    const local = M.info && M.info.browsable;
    return h('header', { class: 'mem-head' },
      h('div', { class: 'mem-title' }, h('h1', {}, 'Memory'), h('p', { class: 'faint' }, 'Search, review, and keep useful notes from your work.')),
      h('div', { class: 'row' },
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => refreshAll(), 'aria-label': 'Reload memory' }, icon('refresh'), 'Reload'),
        local ? h('button', { type: 'button', class: 'btn ghost small', onclick: exportAll }, icon('down'), 'Export JSON') : null));
  }
  // The whole memory, with each record's history, as one JSON file made in the browser from the same endpoint.
  async function exportAll() {
    try {
      const data = await api('/api/memory/export');
      const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }));
      const a = h('a', { href: url, download: 'cully-memory-' + new Date().toISOString().slice(0, 10) + '.json' });
      document.body.append(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10000);
      toast('Exported ' + data.records.length + (data.records.length === 1 ? ' record' : ' records'));
    } catch (e) { toast('Could not export: ' + e.message, true); }
  }
  function modeCard() {
    const i = M.info;
    if (!i) return null;
    const local = i.mode === 'local';
    const details = h('details', { class: 'mem-storage-details', open: M.storageOpen, ontoggle: (ev) => { M.storageOpen = ev.currentTarget.open; } },
      h('summary', {}, 'Storage details'),
      h('div', { class: 'mem-storage-paths' },
        local ? h('p', {}, 'Memory file ', h('code', { class: 'mem-path' }, i.file), i.bytes != null ? ' — ' + size(i.bytes) : '') : h('p', {}, 'Server ', h('code', { class: 'mem-path' }, i.server || 'Not configured')),
        h('p', {}, 'Settings ', h('code', { class: 'mem-path' }, i.configFile))));
    return h('section', { class: 'mem-mode', 'aria-label': 'Where your memory is' },
      h('div', { class: 'mem-storage-summary' }, h('span', { class: 'pill' }, local ? 'On this computer' : 'Hosted memory'),
        h('span', { class: 'faint small' }, local ? 'Private local storage' : 'Your signed-in account'),
        h('span', { class: 'faint small' }, i.capabilities && i.capabilities.semantic === 'vector' ? 'Keyword + semantic search' : 'Keyword search')),
      details);
  }

  // ---------- list and record ----------
  function select(name, label, values) {
    const sel = h('select', { 'aria-label': label, onchange: () => { M.f[name] = sel.value; loadList(); } }, h('option', { value: '' }, label), ...values.map((v) => h('option', { value: v }, v)));
    sel.value = M.f[name]; return sel;
  }
  function browser() {
    const L = M.list, fc = (L && L.facets) || { kinds: [], areas: [], projects: [], statuses: [], sources: [] };
    const sc = (M.info && M.info.schema) || {};
    const uniq = (a, b) => [...new Set([...(a || []), ...(b || [])])].sort();
    const q = h('input', { type: 'search', class: 'mem-search', 'aria-label': 'Search memory', placeholder: 'Search your memory…', autocomplete: 'off', spellcheck: 'false', oninput: () => { M.f.q = q.value; clearTimeout(M.timer); M.timer = setTimeout(() => loadList(), 250); } });
    q.value = M.f.q;
    const pin = h('select', { 'aria-label': 'Pinned', onchange: () => { M.f.pinned = pin.value; loadList(); } }, h('option', { value: '' }, 'Pinned or not'), h('option', { value: 'yes' }, 'Pinned'), h('option', { value: 'no' }, 'Not pinned'));
    pin.value = M.f.pinned;
    const filtered = Object.values(M.f).some(Boolean);
    const activeFilters = Object.entries(M.f).filter(([k, v]) => k !== 'q' && v).length;
    const filterOptions = h('div', { class: 'mem-filter-options', hidden: !M.filtersOpen },
      select('kind', 'Kind', uniq(sc.kinds, fc.kinds)), select('area', 'Area', fc.areas), select('project', 'Project', fc.projects), select('status', 'Status', uniq(sc.statuses, fc.statuses)), select('source', 'Source', uniq(sc.sources, fc.sources)), pin);
    const filterButton = h('button', { type: 'button', class: 'btn ghost small', 'aria-expanded': String(M.filtersOpen), onclick: () => { M.filtersOpen = !M.filtersOpen; draw(); } }, 'Filters' + (activeFilters ? ' (' + activeFilters + ')' : ''));
    const bar = h('div', { class: 'mem-filters', role: 'search' },
      h('div', { class: 'mem-toolbar' }, q, filterButton,
        filtered ? h('button', { type: 'button', class: 'btn ghost small', onclick: () => { clearTimeout(M.timer); M.f = BLANK(); loadList(); } }, 'Clear filters') : null), filterOptions);
    let rows;
    if (!L) rows = h('p', { class: 'faint', role: 'status' }, 'Loading records…');
    else if (!L.entries.length) rows = h('div', { class: 'mem-empty' },
      h('span', { class: 'mem-empty-icon', 'aria-hidden': 'true' }, icon('search')),
      h('h3', {}, L.all ? 'No matching memories' : 'A place for what you learn'),
      h('p', { class: 'faint' }, L.all ? 'Try a different search or clear your filters.' : 'Notes from finished tasks and analysed sessions will appear here, ready to search and revisit.'),
      L.all ? h('button', { type: 'button', class: 'btn ghost small', onclick: () => { M.f = BLANK(); loadList(); } }, 'Clear filters') : h('button', { type: 'button', class: 'btn ghost small', onclick: () => { M.toolsOpen = true; draw(); M.root.querySelector('.mem-tools').scrollIntoView({ behavior: 'smooth', block: 'nearest' }); } }, 'Capture & import settings'));
    else rows = h('ul', { class: 'mem-rows' }, ...L.entries.map(row));
    const total = L ? L.total : 0;
    const more = L && M.offset + L.entries.length < total;
    const pager = L && total > 0 ? h('div', { class: 'row mem-pager' },
      h('span', { class: 'faint small', role: 'status' }, (M.offset + 1) + ' to ' + (M.offset + L.entries.length) + ' of ' + total + (filtered ? ' matching' : '') + (filtered ? ' (' + L.all + ' in all)' : '')),
      h('span', { class: 'sp' }),
      h('button', { type: 'button', class: 'btn ghost small', disabled: M.offset === 0, onclick: () => { M.offset = Math.max(0, M.offset - 50); loadList(true); } }, 'Newer'),
      h('button', { type: 'button', class: 'btn ghost small', disabled: !more, onclick: () => { M.offset += 50; loadList(true); } }, 'Older')) : null;
    return h('div', { class: 'mem-browser' }, bar, h('div', { class: 'mem-layout' },
      h('section', { class: 'mem-list', 'aria-label': 'Records', 'aria-busy': String(M.loading) }, h('div', { class: 'mem-list-head' }, h('h2', {}, 'Memories'), h('span', { class: 'faint small', role: 'status' }, L ? total + (total === 1 ? ' record' : ' records') : 'Loading…')), M.err ? h('div', { class: 'err', role: 'alert' }, M.err) : null, rows, pager),
      h('section', { class: 'mem-detail', 'aria-label': 'Record' }, M.sel ? record() : h('div', { class: 'mem-empty mem-detail-empty' }, h('span', { class: 'mem-empty-icon', 'aria-hidden': 'true' }, icon('pencil')), h('h2', {}, 'Select a memory'), h('p', { class: 'faint' }, 'Select a memory to read the full story, refine its text, or pin it for later.')))));
  }
  function chips(e) {
    const c = [];
    if (e.locked) c.push(h('span', { class: 'chip mem-pinned' }, icon('lock'), 'Pinned'));
    if (e.source === 'user') c.push(h('span', { class: 'chip ok' }, 'Edited by you'));
    c.push(h('span', { class: 'chip' }, e.kind || 'note'));
    if (e.status && e.status !== 'active') c.push(h('span', { class: 'chip warn' }, e.status));
    if (e.project) c.push(h('span', { class: 'chip' }, e.project));
    if (e.area) c.push(h('span', { class: 'chip' }, e.area));
    return c;
  }
  function row(e) {
    return h('li', {}, h('a', { class: 'mem-row' + (e.id === M.sel ? ' sel' : ''), href: '#/insights/memory/' + e.id, ...(e.id === M.sel ? { 'aria-current': 'true' } : {}) },
      h('span', { class: 'mem-sum' }, clip(e.summary, 160)),
      h('span', { class: 'mem-chips' }, ...chips(e), h('span', { class: 'faint small' }, when(e.updated_at)))));
  }
  function record() {
    const R = M.rec;
    if (!R) return M.recErr ? h('div', { class: 'err', role: 'alert' }, M.recErr) : h('p', { class: 'faint', role: 'status' }, 'Loading record…');
    const e = R.entry;
    return M.editing ? editor(e) : h('article', { class: 'mem-rec' },
      h('header', { class: 'mem-rec-head' }, h('div', { class: 'mem-chips' }, ...chips(e)), h('h2', { class: 'mem-record-title' }, e.summary)),
      ...FIELDS.filter(([k]) => k !== 'summary' && e[k]).map(([k, label]) => h('div', { class: 'mem-field' }, h('h3', {}, label), h('p', { class: 'mem-text' }, e[k]))),
      h('details', { class: 'mem-record-meta' }, h('summary', {}, 'Record details'), meta(e)),
      h('div', { class: 'row mem-actions' },
        h('button', { type: 'button', class: 'btn small', onclick: () => { M.editing = true; draw(); } }, icon('pencil'), 'Edit text'),
        h('button', { type: 'button', class: 'btn ghost small', 'aria-pressed': String(!!e.locked), onclick: () => pinToggle(e) }, icon('lock'), e.locked ? 'Unpin' : 'Pin'),
        h('span', { class: 'sp' }),
        h('button', { type: 'button', class: 'btn danger small', onclick: () => delOne(e) }, 'Delete this record')),
      forgetRow(e),
      history(R.revisions || [], e));
  }
  function meta(e) {
    const kv = [['Source', SOURCE_WORD[e.source] || e.source || 'Saved by an agent'], ['Assistant', e.assistant], ['Revision', e.rev], ['Created', when(e.created_at)], ['Changed', when(e.updated_at)], ['Key', e.key], ['Session', e.session_ref || e.agent_session_id]].filter(([, v]) => v);
    return h('dl', { class: 'mem-meta' }, ...kv.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, String(v))]),
      e.refs && e.refs.length ? [h('dt', {}, 'Refs'), h('dd', {}, e.refs.join(', '))] : null,
      e.superseded_by ? [h('dt', {}, 'Superseded by'), h('dd', {}, h('a', { href: '#/insights/memory/' + e.superseded_by }, 'a newer record'))] : null);
  }
  function editor(e) {
    const areas = {};
    const form = h('form', { class: 'mem-edit', onsubmit: (ev) => { ev.preventDefault(); save(e, areas, form); } },
      h('p', { class: 'faint small' }, 'Saving marks this record as yours: automatic capture will not overwrite it again. The earlier text stays in the history. An empty optional field is cleared.'),
      ...FIELDS.map(([k, label]) => {
        const ta = h('textarea', { rows: k === 'summary' ? 3 : 2, 'aria-label': label, maxlength: '4000' }); ta.value = M.drafts[e.id] && M.drafts[e.id][k] !== undefined ? M.drafts[e.id][k] : e[k] || ''; areas[k] = ta;
        ta.addEventListener('input', () => {
          const draft = {}; for (const [key] of FIELDS) if (areas[key] && areas[key].value !== (e[key] || '')) draft[key] = areas[key].value;
          if (Object.keys(draft).length) M.drafts[e.id] = draft; else delete M.drafts[e.id];
        });
        return h('label', { class: 'mem-lab' }, h('span', {}, label), ta);
      }),
      h('div', { class: 'err', role: 'alert', hidden: true }),
      h('div', { class: 'row' }, h('button', { type: 'submit', class: 'btn small' }, 'Save changes'), h('button', { type: 'button', class: 'btn ghost small', onclick: () => { delete M.drafts[e.id]; M.editing = false; draw(); } }, 'Cancel')));
    return form;
  }
  async function save(e, areas, form) {
    const body = {};
    for (const [k] of FIELDS) if (areas[k].value !== (e[k] || '')) body[k] = areas[k].value;
    const err = form.querySelector('.err');
    if (!Object.keys(body).length) { delete M.drafts[e.id]; M.editing = false; draw(); return; }
    if (body.summary !== undefined && !body.summary.trim()) { err.textContent = 'The summary cannot be empty.'; err.hidden = false; return; }
    try { await api('/api/memory/records/' + e.id, { method: 'POST', body: JSON.stringify(body) }); delete M.drafts[e.id]; M.editing = false; toast('Saved. Capture will leave this record alone.'); await loadRecord(e.id); loadList(true); }
    catch (x) { err.textContent = x.message; err.hidden = false; }
  }
  async function pinToggle(e) {
    try { await api('/api/memory/records/' + e.id + '/pin', { method: 'POST', body: JSON.stringify({ pinned: !e.locked }) }); toast(e.locked ? 'Unpinned' : 'Pinned: capture will not overwrite it'); await loadRecord(e.id); loadList(true); }
    catch (x) { toast(x.message, true); }
  }
  function delOne(e) {
    confirmDialog({ title: 'Delete this record?', body: ['"' + clip(e.summary, 120) + '" and its history will be removed from your memory file. This cannot be undone.', 'Capture will not bring it back until the thing it came from changes.'], confirmLabel: 'Delete record',
      onConfirm: async () => { await api('/api/memory/records/' + e.id, { method: 'DELETE' }); M.rec = null; M.sel = ''; toast('Record deleted'); location.hash = '#/insights/memory'; await loadInfo(); loadList(true); } });
  }
  function forgetRow(e) {
    const targets = [];
    const sess = e.session_ref ? { session_ref: e.session_ref } : e.agent_session_id ? { agent_session_id: e.agent_session_id } : null;
    if (sess) targets.push(['Forget this session', 'every record from this session', sess]);
    if (e.project) targets.push(['Forget folder ' + e.project, 'every record of the folder "' + e.project + '"', { project: e.project }]);
    if (!targets.length) return null;
    return h('div', { class: 'row mem-forget' }, h('span', { class: 'faint small' }, 'Delete in bulk:'),
      ...targets.map(([label, what, body]) => h('button', { type: 'button', class: 'btn danger small', onclick: () => forget(label, what, body) }, label)));
  }
  function forget(label, what, body) {
    confirmDialog({ title: label + '?', body: ['This deletes ' + what + ', pinned or not, with their history. This cannot be undone.', 'It does not stop capture: opt the folder out below if it should not be captured again.'], confirmLabel: 'Delete all of them',
      onConfirm: async () => { const r = await api('/api/memory/forget', { method: 'POST', body: JSON.stringify(body) }); toast(r.deleted + (r.deleted === 1 ? ' record' : ' records') + ' deleted'); M.rec = null; M.sel = ''; location.hash = '#/insights/memory'; await loadInfo(); loadList(); } });
  }
  function history(revs, cur) {
    if (!revs.length) return h('section', { class: 'mem-hist' }, h('h3', {}, 'History'), h('p', { class: 'faint small' }, 'No saved versions.'));
    return h('details', { class: 'mem-hist mem-history' }, h('summary', {}, 'History — ' + revs.length + (revs.length === 1 ? ' version' : ' versions')), h('p', { class: 'faint small' }, 'Each save of the text is kept, newest first.'),
      h('ol', { class: 'mem-revs' }, ...revs.map((r) => h('li', {}, h('details', {},
        h('summary', {}, 'Revision ' + r.rev + (r.rev === cur.rev ? ' (current)' : '') + ', ' + (SOURCE_WORD[r.source] || r.source || 'saved') + ', ' + when(r.created_at)),
        ...FIELDS.filter(([k]) => r[k]).map(([k, label]) => h('div', { class: 'mem-field' }, h('h4', {}, label), h('p', { class: 'mem-text' }, r[k]))))))));
  }

  // ---------- capture settings ----------
  async function capSave(next) {
    try { M.capture = await api('/api/memory-capture', { method: 'POST', body: JSON.stringify(next) }); M.capErr = ''; if (window.CullyBackfill && window.CullyBackfill.refresh) window.CullyBackfill.refresh(); } catch (e) { M.capErr = e.message; }
    draw();
  }
  function captureCard() {
    const c = M.capture;
    if (!c) return null;
    const cur = c.settings || { mode: 'on', optOut: [] }, paused = cur.mode === 'paused';
    const folder = h('input', { type: 'text', 'aria-label': 'Folder to leave out of capture', placeholder: '/path/to/a/private/folder', autocomplete: 'off', spellcheck: 'false' });
    const add = () => { const f = folder.value.trim(); if (f) capSave({ mode: cur.mode, optOut: cur.optOut.concat([f]) }); };
    folder.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } });
    return h('section', { class: 'mem-card mem-capture', 'aria-label': 'Capture settings' }, h('h2', {}, 'Capture'),
      h('p', { class: 'faint' }, 'Save summaries from analysed sessions, finished tasks and approved agents. Conversations stay out; keys and tokens are removed before capture.'),
      h('div', { class: 'row' }, h('span', { class: 'pill ' + (paused ? 'warn' : 'done') }, paused ? 'Capture is paused' : 'Capture is on'),
        h('span', { class: 'faint small' }, c.captured + ' captured here so far'), h('span', { class: 'sp' }),
        h('button', { type: 'button', class: 'btn ghost small', 'aria-pressed': String(paused), onclick: () => capSave({ mode: paused ? 'on' : 'paused', optOut: cur.optOut }) }, paused ? 'Resume capture' : 'Pause capture')),
      h('h3', {}, 'Folders left out'),
      cur.optOut.length ? h('ul', { class: 'mem-optout' }, ...cur.optOut.map((f) => h('li', { class: 'row' }, h('code', { class: 'mem-path' }, f), h('span', { class: 'sp' }),
        h('button', { type: 'button', class: 'btn ghost small', 'aria-label': 'Capture ' + f + ' again', onclick: () => capSave({ mode: cur.mode, optOut: cur.optOut.filter((x) => x !== f) }) }, 'Remove'))))
        : h('p', { class: 'faint small' }, 'No folders are left out. Anything inside a folder you add here, and its subfolders, is never captured.'),
      h('div', { class: 'row' }, folder, h('button', { type: 'button', class: 'btn small', onclick: add }, 'Leave folder out')),
      M.capErr ? h('div', { class: 'err', role: 'alert' }, M.capErr) : null);
  }

  window.addEventListener('beforeunload', (event) => { if (Object.keys(M.drafts).length) { event.preventDefault(); event.returnValue = ''; } });
  window.CullyMemory = { page };
  if (/^#\/insights\/memory/.test(location.hash)) window.dispatchEvent(new Event('hashchange')); // this file loads after app.js drew the first route
})();
