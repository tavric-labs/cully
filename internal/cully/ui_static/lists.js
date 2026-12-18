// Power tools for the three lists: the Board, the Tasks overview and Sessions.
// app.js asks this file four things while it draws a list: text() (the words of the search, with operators such as
// state:failed taken out), keep() (does this item pass the filters), order() (sort and group order) and bar() (the
// views, chips, group and sort controls). Everything else is added to the drawn page afterwards (checkboxes, the eye
// for a quick look, group headers, the bulk bar, the peek drawer) so the list code in app.js stays small.
// One query string holds every filter, so a saved view, a link and the search box all say the same thing.
// Built with DOM calls only; it never parses text as markup.
(function () {
  'use strict';
  const K = () => window.CullyKit;
  const h = (...a) => K().h(...a);
  const icon = (n) => K().icon(n);
  const SURFACES = { board: 'tasks', tasks: 'tasks', sessions: 'sessions' };
  const NOUN = { board: ['task', 'tasks'], tasks: ['task', 'tasks'], sessions: ['session', 'sessions'] };
  const HARNESS = { claude: 'Claude', codex: 'Codex', cursor: 'Cursor' };
  const store = {
    get(k, d) { try { return JSON.parse(localStorage.getItem(k)) || d; } catch (_) { return d; } },
    set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (_) { /* storage blocked: choices last for this visit only */ } },
  };
  const prefs = store.get('cully-lists', {});
  const views = store.get('cully-views', {});
  const DEF = { board: { g: 'state', s: 'default' }, tasks: { g: 'state', s: 'default' }, sessions: { g: 'day', s: 'auto' } };
  const P = (s) => { if (!prefs[s]) prefs[s] = { ...DEF[s], compact: false, collapsed: {}, last: '', view: '' }; return prefs[s]; };
  const savePrefs = () => store.set('cully-lists', prefs);
  const V = (s) => views[s] || (views[s] = []);
  const saveViews = () => store.set('cully-views', views);
  const plural = (s, n) => (n === 1 ? NOUN[s][0] : NOUN[s][1]);

  // ---------- items: one shape for an agent, a task and a session ----------
  const base = (p) => String(p || '').split('/').filter(Boolean).pop() || '';
  const ms = (iso) => { const t = new Date(iso).getTime(); return t > 1e11 ? t : 0; };
  const cache = new WeakMap();
  function adapt(s, r) {
    let it = cache.get(r);
    if (it && it.src === r.updated + '|' + r.state + '|' + r.status + '|' + r.cost + '|' + (r.last || '').length + '|' + ((r.library && r.library.files) || 0)) return it;
    if (s === 'board') {
      const live = ['preparing', 'working', 'waiting'].includes(r.state);
      const needs = r.state === 'waiting' || (r.permissions || []).length > 0;
      const states = [r.state];
      if (r.state === 'done') states.push('finished');
      if (live) states.push('running');
      if (needs) states.push('needs-you');
      if (r.stuck) states.push('stuck');
      it = { id: r.id, title: r.title || r.id, states, harness: [r.agent || 'claude'], folder: base(r.repo), recipe: r.recipe || '', files: (r.files || []).length, needs, live, stuck: !!r.stuck, closed: false,
        updated: ms(r.updated) || ms(r.created), created: ms(r.created), cost: r.cost || 0, worked: 0, branch: r.branch || '', text: r.last || '', raw: r };
    } else if (s === 'tasks') {
      const ss = r.sessions || [];
      const needs = r.status === 'attention';
      const states = [r.phase || r.state, r.state, r.status].filter(Boolean);
      if (r.closed) states.push('closed');
      if (needs) states.push('needs-you');
      if (r.status === 'running') states.push('running', 'working');
      if (r.status === 'finished' || r.phase === 'done') states.push('finished', 'done');
      it = { id: r.id, title: r.title || r.id, states, harness: [...new Set(ss.map((x) => x.agent).filter(Boolean))], folder: base(r.repo), recipe: r.recipe || '', files: +r.files || 0, needs, live: !!r.live, stuck: false, closed: !!r.closed,
        updated: ms(r.updated), created: ms(r.created) || Math.min(...ss.map((x) => ms(x.at)).filter(Boolean), Infinity) || 0, cost: ss.reduce((n, x) => n + (x.cost || 0), 0), worked: 0, branch: '', text: r.summary || r.last || r.why || '', raw: r };
      if (!isFinite(it.created)) it.created = 0;
    } else {
      const c = (r.library && r.library.completed) || r.completed;
      const states = c === 'yes' ? ['finished', 'done'] : c === 'partly' ? ['partly'] : c === 'no' ? ['unfinished'] : ['unknown'];
      if (r.open) states.push('open');
      it = { id: r.id, title: r.title || r.name || r.id, states, harness: [r.agent || ''], folder: base(r.cwd), recipe: '', files: (r.library && +r.library.files) || 0, needs: false, live: !!r.open, stuck: false, closed: false,
        updated: ms(r.updated), created: ms(r.updated), cost: 0, worked: r.activeSec || 0, branch: r.branch && r.branch !== 'HEAD' ? r.branch : '', text: r.description || '', raw: r };
    }
    it.src = r.updated + '|' + r.state + '|' + r.status + '|' + r.cost + '|' + (r.last || '').length + '|' + ((r.library && r.library.files) || 0);
    cache.set(r, it);
    return it;
  }

  // ---------- the query: words plus operators ----------
  const KEYS = ['state', 'harness', 'folder', 'recipe', 'is', 'has', 'age'];
  const TOKEN = /-?[a-z]+:(?:"[^"]*"|[^\s"]*)|"[^"]*"|\S+/gi;
  function parse(q) {
    const ops = []; const words = [];
    for (const tok of String(q || '').match(TOKEN) || []) {
      const m = /^(-?)([a-z]+):(.*)$/i.exec(tok);
      if (m && KEYS.includes(m[2].toLowerCase()) && m[3].replace(/"/g, '')) ops.push({ neg: !!m[1], key: m[2].toLowerCase(), vals: m[3].replace(/"/g, '').split(',').filter(Boolean).map((v) => v.toLowerCase()), raw: tok });
      else words.push(tok);
    }
    return { ops, text: words.join(' '), raw: String(q || '') };
  }
  const UNIT = { m: 60e3, h: 36e5, d: 864e5, w: 6048e5 };
  function ageOk(v, t) {
    const m = /^([<>]?)(\d+)([mhdw])$/.exec(v);
    if (!m || !t) return false;
    const age = Date.now() - t; const lim = +m[2] * UNIT[m[3]];
    return m[1] === '>' ? age > lim : age <= lim;
  }
  function opMatch(op, it) {
    const any = (f) => op.vals.some(f);
    let ok = false;
    if (op.key === 'state') ok = any((v) => it.states.includes(v));
    else if (op.key === 'harness') ok = any((v) => it.harness.includes(v));
    else if (op.key === 'folder') ok = any((v) => it.folder.toLowerCase().includes(v));
    else if (op.key === 'recipe') ok = any((v) => (v === 'none' ? !it.recipe : it.recipe.toLowerCase() === v));
    else if (op.key === 'is') ok = any((v) => (v === 'needs-you' ? it.needs : v === 'live' ? it.live : v === 'closed' ? it.closed : v === 'stuck' ? it.stuck : false));
    else if (op.key === 'has') ok = any((v) => (v === 'changes' ? it.files > 0 : v === 'cost' ? it.cost > 0 : v === 'branch' ? !!it.branch : false));
    else if (op.key === 'age') ok = any((v) => ageOk(v, it.updated));
    return op.neg ? !ok : ok;
  }
  const cur = { board: parse(''), tasks: parse(''), sessions: parse('') }; // the query each list was last drawn with
  const reg = { board: new Map(), tasks: new Map(), sessions: new Map() }; // every item of the last draw, by id
  const dayStart = () => { const d = new Date(); d.setHours(0, 0, 0, 0); return d.getTime(); };
  function dayLabel(t) {
    if (!t) return 'No date';
    const d0 = dayStart(); const days = Math.floor((d0 - t) / 864e5) + 1;
    if (t >= d0) return 'Today';
    if (days <= 1) return 'Yesterday';
    if (days <= 7) return 'This week';
    if (days <= 14) return 'Last week';
    return new Date(t).toLocaleDateString([], { month: 'long', year: 'numeric' });
  }
  function dayRank(t) {
    if (!t) return 999;
    const d0 = dayStart(); const days = Math.floor((d0 - t) / 864e5) + 1;
    if (t >= d0) return 0; if (days <= 1) return 1; if (days <= 7) return 2; if (days <= 14) return 3;
    const n = new Date(); return 4 + (n.getFullYear() * 12 + n.getMonth() - (new Date(t).getFullYear() * 12 + new Date(t).getMonth()));
  }
  const groupLabel = (s, g, it) => (g === 'folder' ? it.folder || 'No folder' : g === 'harness' ? HARNESS[it.harness[0]] || it.harness[0] || 'Unknown' : g === 'day' ? dayLabel(it.updated)
    : g === 'state' ? (it.states[0] === 'done' || it.states[0] === 'finished' ? 'Finished' : it.states[0] === 'unknown' ? 'Not summarised' : (it.states[0] || '').replace(/^./, (c) => c.toUpperCase())) : '');
  const grouped = (s) => { const g = P(s).g; return g === 'folder' || g === 'harness' || g === 'day' || (s === 'sessions' && g === 'state'); };
  const CMP = {
    updated: (a, b) => b.updated - a.updated, created: (a, b) => b.created - a.created, cost: (a, b) => b.cost - a.cost, files: (a, b) => b.files - a.files,
    worked: (a, b) => b.worked - a.worked, folder: (a, b) => a.folder.localeCompare(b.folder),
  };
  function order(s, list, words) {
    const p = P(s); const sort = p.s === 'auto' ? (words ? 'default' : 'updated') : p.s;
    if (sort === 'default' && !grouped(s)) return list;
    const cmp = CMP[sort] || (() => 0);
    const gk = (it) => (p.g === 'day' ? dayRank(it.updated) : groupLabel(s, p.g, it));
    const withIt = list.map((r) => [r, adapt(s, r)]);
    withIt.sort((a, b) => (grouped(s) ? (gk(a[1]) < gk(b[1]) ? -1 : gk(a[1]) > gk(b[1]) ? 1 : 0) : 0) || cmp(a[1], b[1]));
    return withIt.map((x) => x[0]);
  }

  // ---------- hash parameters: #/board?q=state:failed&g=folder&s=cost ----------
  const route = () => { const p = location.hash.replace(/^#\/?/, '').split('?')[0].split('/'); return p[0] === '' ? (localStorage.getItem('cully-tasks-view') === 'board' ? 'board' : 'tasks') : p[0] === 'sessions' && !p[1] ? 'sessions' : ''; };
  const readUrl = () => { const q = location.hash.split('?')[1]; return q ? new URLSearchParams(q) : null; };
  function syncUrl(s) {
    if (route() !== s) return;
    const p = P(s); const u = new URLSearchParams();
    if (p.last) u.set('q', p.last);
    if (p.g !== DEF[s].g) u.set('g', p.g);
    if (p.s !== DEF[s].s) u.set('s', p.s);
    if (p.view) u.set('v', p.view);
    const want = '#/' + (s === 'sessions' ? 'sessions' : '') + (u.toString() ? '?' + u.toString().replace(/%3A/gi, ':').replace(/\+/g, '%20').replace(/%2C/gi, ',') : '');
    if (location.hash !== want) history.replaceState(null, '', want);
  }
  const nativeInput = (s) => document.querySelector(s === 'board' ? '#board .bsearch' : s === 'tasks' ? '.tasks-page .bsearch' : '#session-search');
  function poke(s) { const i = nativeInput(s); if (i) i.dispatchEvent(new Event('input', { bubbles: true })); }
  function setQuery(s, q) {
    const p = P(s); p.last = q.trim(); if (p.view && !current(s, p.view)) { /* edited: keep the name, show it as changed */ }
    savePrefs(); syncUrl(s);
    cur[s] = parse(q);
    const i = nativeInput(s);
    if (i) { i.value = q; poke(s); }
    paint(s);
  }
  const queryNow = (s) => cur[s].raw;
  const tokenQ = (s, ops, text) => [...ops.map((o) => o.raw), text].filter(Boolean).join(' ');
  function toggleToken(s, tok) {
    const { ops, text } = parse(queryNow(s));
    const i = ops.findIndex((o) => o.raw.toLowerCase() === tok.toLowerCase());
    if (i >= 0) ops.splice(i, 1); else ops.push(parse(tok).ops[0]);
    setQuery(s, tokenQ(s, ops, text));
  }

  // ---------- saved views ----------
  const viewByName = (s, n) => V(s).find((v) => v.name === n);
  function current(s, name) { const v = viewByName(s, name); const p = P(s); return !!v && v.q.trim() === (queryNow(s) || '').trim() && v.g === p.g && v.s === p.s; }
  function applyView(s, v) {
    const p = P(s); p.g = v ? v.g : DEF[s].g; p.s = v ? v.s : DEF[s].s; p.view = v ? v.name : ''; savePrefs();
    setQuery(s, v ? v.q : '');
  }
  const ui = { board: {}, tasks: {}, sessions: {} }; // inline form state per list: { mode: 'save' | 'rename' }
  function saveView(s, name) {
    name = name.trim().slice(0, 40);
    if (!name) return false;
    const p = P(s);
    const dup = V(s).find((v) => v.name.toLowerCase() === name.toLowerCase() && v.name !== (ui[s].mode === 'rename' ? p.view : ''));
    if (dup) { K().toast('A view called "' + dup.name + '" already exists. Pick another name.', true); return false; }
    if (ui[s].mode === 'rename') { const v = viewByName(s, p.view); if (v) v.name = name; p.view = name; }
    else { const v = { name, q: (queryNow(s) || '').trim(), g: p.g, s: p.s }; V(s).push(v); p.view = name; }
    saveViews(); savePrefs(); syncUrl(s);
    return true;
  }
  function updateView(s) { const p = P(s); const v = viewByName(s, p.view); if (!v) return; v.q = (queryNow(s) || '').trim(); v.g = p.g; v.s = p.s; saveViews(); K().toast('View "' + v.name + '" updated.'); paint(s); }
  function deleteView(s) {
    const p = P(s); const i = V(s).findIndex((v) => v.name === p.view); if (i < 0) return;
    const gone = V(s).splice(i, 1)[0]; p.view = ''; saveViews(); savePrefs(); syncUrl(s); paint(s);
    K().toastAction('Deleted the view "' + gone.name + '".', 'Undo', () => { V(s).splice(Math.min(i, V(s).length), 0, gone); p.view = gone.name; saveViews(); savePrefs(); syncUrl(s); paint(s); });
  }

  // ---------- the bar ----------
  const bars = {}; const data = { board: [], tasks: [], sessions: [] };
  const FACETS = {
    state: { label: 'State', values: (s) => (s === 'sessions' ? ['finished', 'partly', 'unfinished', 'unknown', 'open'] : s === 'tasks' ? ['needs-you', 'running', 'finished', 'failed', 'closed'] : ['working', 'waiting', 'done', 'failed', 'stopped']) },
    harness: { label: 'Harness', values: () => ['claude', 'codex', 'cursor'] },
    folder: { label: 'Folder', values: (s) => [...new Set([...reg[s].values()].map((i) => i.folder).filter(Boolean))].sort().slice(0, 12) },
    recipe: { label: 'Recipe', only: ['board', 'tasks'], values: (s) => [...new Set([...reg[s].values()].map((i) => i.recipe).filter(Boolean))].sort().slice(0, 12) },
    is: { label: 'Needs you', only: ['board', 'tasks'], values: () => ['needs-you'] },
    has: { label: 'Has changes', only: ['board', 'tasks'], values: () => ['changes'] },
    age: { label: 'Age', values: () => ['<1d', '<7d', '>7d', '>30d'] },
  };
  const valueText = (key, v) => (key === 'harness' ? HARNESS[v] || v : key === 'age' ? (v[0] === '>' ? 'older than ' + v.slice(1) : 'within ' + v.replace(/^</, '')) : v === 'needs-you' ? 'needs you' : v === 'changes' ? 'has changes' : v);
  const chipText = (o) => (o.neg ? 'not ' : '') + (o.key === 'is' || o.key === 'has' ? '' : o.key + ': ') + o.vals.map((v) => valueText(o.key, v)).join(' or ');
  const matching = (s, q) => { const { ops } = parse(q); let n = 0; for (const it of reg[s].values()) if (ops.every((o) => opMatch(o, it))) n++; return n; };

  // the harness identity mark (diamond, square, triangle): the colour language says a circle always means a state
  const hmark = (v) => (HARNESS[v] ? h('span', { class: 'hmk h-' + v, 'aria-hidden': 'true' }) : null);
  let popFor = null;
  function closePop() { if (popFor) { popFor.pop.remove(); popFor.btn.setAttribute('aria-expanded', 'false'); popFor = null; document.removeEventListener('click', outside, true); } }
  function outside(e) { if (popFor && !popFor.pop.contains(e.target) && !popFor.btn.contains(e.target)) closePop(); }
  function openPop(btn, pop, onClose) {
    closePop();
    document.body.append(pop);
    const r = btn.getBoundingClientRect();
    pop.style.left = Math.max(8, Math.min(r.left, window.innerWidth - pop.offsetWidth - 8)) + 'px';
    pop.style.top = (r.bottom + 4 + pop.offsetHeight > window.innerHeight - 8 ? Math.max(8, r.top - pop.offsetHeight - 4) : r.bottom + 4) + 'px';
    btn.setAttribute('aria-expanded', 'true');
    popFor = { pop, btn, onClose };
    document.addEventListener('click', outside, true);
  }

  function filterMenu(s) {
    const btn = h('button', { type: 'button', class: 'btn ghost small lfilterbtn', 'aria-haspopup': 'menu', 'aria-expanded': 'false', 'aria-label': 'Add a filter' }, icon('plus'), 'Filter');
    btn.addEventListener('click', (e) => {
      e.preventDefault();
      if (popFor && popFor.btn === btn) { closePop(); return; }
      const { ops } = parse(queryNow(s));
      const kids = [];
      for (const [key, f] of Object.entries(FACETS)) {
        if (f.only && !f.only.includes(s)) continue;
        const vals = f.values(s); if (!vals.length) continue;
        kids.push(h('div', { class: 'lpop-h', role: 'presentation' }, f.label));
        for (const v of vals) {
          const tok = key + ':' + (/\s/.test(v) ? '"' + v + '"' : v);
          const on = ops.some((o) => o.raw.toLowerCase() === tok.toLowerCase());
          const n = [...reg[s].values()].filter((it) => opMatch({ neg: false, key, vals: [v] }, it)).length;
          kids.push(h('button', { type: 'button', role: 'menuitemcheckbox', 'aria-checked': String(on), class: 'lpop-i' + (on ? ' on' : ''), onclick: () => { closePop(); toggleToken(s, tok); btn.focus(); } },
            h('span', { class: 'lpop-t' }, key === 'harness' ? hmark(v) : null, valueText(key, v)), h('small', { class: 'faint' }, String(n))));
        }
      }
      const pop = h('div', { class: 'lpop', role: 'menu', 'aria-label': 'Add a filter' }, ...kids);
      pop.addEventListener('keydown', (ev) => {
        if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); closePop(); btn.focus(); }
        else if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
          const its = [...pop.querySelectorAll('.lpop-i')]; const i = its.indexOf(document.activeElement);
          ev.preventDefault(); ev.stopPropagation(); its[(i + (ev.key === 'ArrowDown' ? 1 : -1) + its.length) % its.length].focus();
        } else if (ev.key === 'Tab') closePop();
      });
      openPop(btn, pop);
      const first = pop.querySelector('.lpop-i'); if (first) first.focus();
    });
    return btn;
  }

  function select(label, value, options, onChange) {
    const id = 'lsel-' + label.toLowerCase().replace(/\W/g, '') + '-' + Math.random().toString(36).slice(2, 6);
    const sel = h('select', { id, class: 'lselect' }, ...options.map(([v, t]) => h('option', { value: v, selected: v === value }, t)));
    sel.addEventListener('change', () => onChange(sel.value));
    return h('span', { class: 'lpick' }, h('label', { for: id }, label), sel);
  }
  const GROUPS = { board: [['state', 'Column'], ['folder', 'Folder'], ['harness', 'Harness'], ['day', 'Day']], tasks: [['state', 'Status'], ['folder', 'Folder'], ['harness', 'Harness'], ['day', 'Day']],
    sessions: [['day', 'Day'], ['folder', 'Folder'], ['harness', 'Harness'], ['state', 'Outcome'], ['none', 'None']] };
  const SORTS = { board: [['default', 'Default'], ['updated', 'Updated'], ['created', 'Created'], ['cost', 'Cost'], ['files', 'Files changed']],
    tasks: [['default', 'Default'], ['updated', 'Updated'], ['created', 'Created'], ['cost', 'Cost'], ['files', 'Files changed']],
    sessions: [['auto', 'Best match or newest'], ['updated', 'Updated'], ['worked', 'Time worked'], ['folder', 'Folder']] };

  function bar(s, list) {
    data[s] = list || [];
    reg[s] = new Map(data[s].map((r) => { const it = adapt(s, r); return [it.id, it]; }));
    const node = h('div', { class: 'lbar', 'data-surface': s, role: 'group', 'aria-label': 'Views and filters' });
    bars[s] = node;
    paint(s);
    queue();
    return node;
  }
  function paint(s) {
    const node = bars[s]; if (!node) return;
    const p = P(s); const { ops, text } = parse(queryNow(s));
    const items = [...reg[s].values()];
    const kept = items.filter((it) => ops.every((o) => opMatch(o, it)));
    const frm = ui[s];
    const tab = (name, q, count, on, edited) => h('button', { type: 'button', role: 'tab', class: 'ltab' + (on ? ' on' : ''), 'aria-selected': String(on), tabindex: on ? '0' : '-1', onclick: () => { const v = viewByName(s, name); if (v) applyView(s, v); else applyView(s, null); } },
      h('span', { class: 'ltab-n' }, name), edited ? h('span', { class: 'ltab-e', title: 'Changed since it was saved' }, 'edited') : null, h('span', { class: 'lcnt' }, String(count)));
    const tabs = h('div', { class: 'ltabs', role: 'tablist', 'aria-label': 'Saved views' },
      tab('All ' + NOUN[s][1], '', items.length, !p.view && !ops.length && !text),
      ...V(s).map((v) => tab(v.name, v.q, matching(s, v.q), p.view === v.name, p.view === v.name && !current(s, v.name))));
    tabs.addEventListener('keydown', (e) => {
      const keys = { ArrowRight: 1, ArrowLeft: -1, Home: 'first', End: 'last' }; if (!(e.key in keys)) return;
      const all = [...tabs.querySelectorAll('[role="tab"]')]; const at = all.indexOf(document.activeElement); if (at < 0) return;
      e.preventDefault();
      const to = keys[e.key] === 'first' ? 0 : keys[e.key] === 'last' ? all.length - 1 : (at + keys[e.key] + all.length) % all.length;
      all[to].click();
      const cur = node.querySelector('.ltabs [role="tab"][aria-selected="true"]'); if (cur) cur.focus();
    });
    const rowTabs = V(s).length || p.view || ui[s].mode ? [tabs] : [];
    if (frm.mode) {
      const inp = h('input', { type: 'text', class: 'lname', 'aria-label': frm.mode === 'rename' ? 'New name for this view' : 'Name for this view', placeholder: 'Name this view', maxlength: '40', autocomplete: 'off', value: frm.mode === 'rename' ? p.view : '' });
      const done = () => { if (saveView(s, inp.value)) { ui[s] = {}; paint(s); } else inp.focus(); };
      const cancel = () => { ui[s] = {}; paint(s); };
      inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); done(); } else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); cancel(); } });
      rowTabs.push(h('span', { class: 'lform' }, inp, h('button', { type: 'button', class: 'btn small', onclick: done }, frm.mode === 'rename' ? 'Rename' : 'Save view'), h('button', { type: 'button', class: 'btn ghost small', onclick: cancel }, 'Cancel')));
      setTimeout(() => inp.focus(), 0);
    } else {
      const dirty = ops.length || text || p.g !== DEF[s].g || p.s !== DEF[s].s;
      if (p.view) {
        rowTabs.push(
          !current(s, p.view) ? h('button', { type: 'button', class: 'btn ghost small', onclick: () => updateView(s) }, 'Update view') : null,
          h('button', { type: 'button', class: 'iconbtn lbtn', title: 'Rename this view', 'aria-label': 'Rename the view ' + p.view, onclick: () => { ui[s] = { mode: 'rename' }; paint(s); } }, icon('pencil')),
          h('button', { type: 'button', class: 'iconbtn lbtn', title: 'Delete this view', 'aria-label': 'Delete the view ' + p.view, onclick: () => deleteView(s) }, icon('x')));
      } else if (dirty) rowTabs.push(h('button', { type: 'button', class: 'btn ghost small lsave', onclick: () => { ui[s] = { mode: 'save' }; paint(s); } }, icon('plus'), 'Save as a view'));
    }
    const chips = ops.map((o) => h('span', { class: 'lchip' }, o.key === 'harness' && !o.neg ? hmark(o.vals[0]) : null, h('span', {}, chipText(o)),
      h('button', { type: 'button', class: 'lchip-x', 'aria-label': 'Remove the filter ' + chipText(o), title: 'Remove', onclick: () => { const rest = parse(queryNow(s)); rest.ops = rest.ops.filter((x) => x !== o && x.raw !== o.raw); setQuery(s, tokenQ(s, rest.ops, rest.text)); } }, icon('x'))));
    const clear = ops.length || text ? h('button', { type: 'button', class: 'lchip lclear', onclick: () => { P(s).view = ''; savePrefs(); setQuery(s, ''); const i = nativeInput(s); if (i) i.focus(); } }, icon('x'), 'Clear filters') : null;
    const controls = h('div', { class: 'lctl' },
      select('Group', p.g, GROUPS[s], (v) => { p.g = v; savePrefs(); syncUrl(s); poke(s); paint(s); }),
      select('Sort', p.s, SORTS[s], (v) => { p.s = v; savePrefs(); syncUrl(s); poke(s); paint(s); }),
      s === 'sessions' ? h('button', { type: 'button', class: 'btn ghost small ltoggle' + (p.compact ? ' on' : ''), 'aria-pressed': String(!!p.compact), title: 'One line per session', onclick: () => { p.compact = !p.compact; savePrefs(); paint(s); decorate(); } }, 'Compact') : null);
    const count = h('span', { class: 'lcount faint small', role: 'status' }, kept.length === items.length ? items.length + ' ' + plural(s, items.length) : kept.length + ' of ' + items.length);
    const note = '';
    const zero = items.length && !kept.length ? h('div', { class: 'lzero card', role: 'status' },
      h('b', {}, 'Nothing matches ' + ops.map(chipText).join(', ')),
      h('p', { class: 'faint small' }, 'The filters leave no ' + NOUN[s][0] + ' out of ' + items.length + '. Remove one to see more.'),
      h('div', { class: 'row' }, ...ops.slice(0, 4).map((o) => h('button', { type: 'button', class: 'btn small', onclick: () => { const rest = parse(queryNow(s)); setQuery(s, tokenQ(s, rest.ops.filter((x) => x.raw !== o.raw), rest.text)); } }, 'Remove ' + chipText(o))),
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => { P(s).view = ''; savePrefs(); setQuery(s, ''); } }, 'Clear filters'))) : null;
    const hint = h('p', { class: 'lhint faint small', id: 'lhint-' + s, hidden: !hintText(s, queryNow(s)) }, hintText(s, queryNow(s)));
    node.replaceChildren(...(rowTabs.length ? [h('div', { class: 'lrow lrow-tabs' }, ...rowTabs)] : []), h('div', { class: 'lrow lrow-chips' }, filterMenu(s), ...chips, clear, h('span', { class: 'sp' }), count, controls),
      hint, note ? h('p', { class: 'faint small lnote' }, note) : null, zero);
    node.dataset.painted = '1';
  }

  // operator hints while typing: the word being typed is completed with Tab
  function suggestFor(s, val) {
    const last = (val.match(/\S+$/) || [''])[0].replace(/^-/, '');
    if (!last) return null;
    const m = /^([a-z]*):(.*)$/i.exec(last);
    const keys = Object.keys(FACETS).filter((k) => !FACETS[k].only || FACETS[k].only.includes(s));
    if (!m) { const k = keys.find((x) => x.startsWith(last.toLowerCase()) && x !== last.toLowerCase()); return k ? { replace: last, with: k + ':', show: k + ':' } : null; }
    const f = FACETS[m[1].toLowerCase()]; if (!f || (f.only && !f.only.includes(s))) return null;
    const part = m[2].split(',').pop().toLowerCase();
    const v = f.values(s).find((x) => x.toLowerCase().startsWith(part) && x.toLowerCase() !== part);
    return v ? { replace: part, with: v, show: m[1] + ':' + v, tail: true } : null;
  }
  function hintText(s, val) {
    const sg = suggestFor(s, val || '');
    if (sg) return 'Press Tab to complete ' + sg.show;
    return '';
  }
  function attachInput(s) {
    const i = nativeInput(s); if (!i || i.dataset.lq) return;
    i.dataset.lq = '1';
    i.addEventListener('input', () => {
      const p = P(s); p.last = i.value.trim(); cur[s] = parse(i.value); savePrefs(); syncUrl(s);
      const hnt = document.getElementById('lhint-' + s); if (hnt) { hnt.textContent = hintText(s, i.value); hnt.hidden = !hnt.textContent; }
      clearTimeout(i._lt); i._lt = setTimeout(() => paint(s), 150);
    });
    i.addEventListener('keydown', (e) => {
      if (e.key !== 'Tab' || e.shiftKey) return;
      const sg = suggestFor(s, i.value); if (!sg) return;
      e.preventDefault();
      i.value = i.value.slice(0, i.value.length - sg.replace.length) + sg.with;
      i.dispatchEvent(new Event('input', { bubbles: true }));
    });
    const ph = i.getAttribute('placeholder') || '';
    if (!/state:/.test(ph)) i.setAttribute('placeholder', ph + ' or state:failed');
  }

  // ---------- selection ----------
  const sel = { board: new Set(), tasks: new Set(), sessions: new Set() };
  const qsel = new Set(); // the ids of selected Up next cards; they are not tasks yet, so they live outside reg and only offer Start now and Remove
  let anchor = null;
  const itemEls = (s) => [...document.querySelectorAll(s === 'board' ? '#board .bcard[data-lid]' : s === 'tasks' ? '.tasks-page .tcard[data-lid]' : '#history .sx-row[data-lid]')];
  const idOfEl = (el) => el.dataset.lid;
  const itemOf = (el) => el && el.closest ? el.closest('[data-lid]') : null;
  function visibleIds(s) { return [...reg[s].keys()].filter((id) => matchesNow(s, reg[s].get(id))); }
  function matchesNow(s, it) { return parse(queryNow(s)).ops.every((o) => opMatch(o, it)); }
  function setSel(s, id, on) { if (on) { sel[s].add(id); if (s === 'board') qsel.clear(); } else sel[s].delete(id); }
  function syncSel() {
    const s = route(); if (!s) return;
    for (const el of itemEls(s)) {
      const on = sel[s].has(idOfEl(el));
      el.classList.toggle('lsel', on);
      const c = el.querySelector('.lchk input'); if (c && c.checked !== on) c.checked = on;
    }
    if (s === 'board') {
      const here = new Set(queuedEls().map((el) => el.dataset.qid)); for (const id of [...qsel]) if (!here.has(id)) qsel.delete(id);
      for (const el of queuedEls()) { const on = qsel.has(el.dataset.qid); el.classList.toggle('lsel', on); const c = el.querySelector('.lchk input'); if (c && c.checked !== on) c.checked = on; }
    }
    drawBulk();
  }
  function toggleEl(el, range) {
    const s = route(); const id = idOfEl(el);
    if (range && anchor && anchor.s === s) {
      const els = itemEls(s); const a = els.findIndex((x) => idOfEl(x) === anchor.id); const b = els.indexOf(el);
      if (a >= 0 && b >= 0) { const on = sel[s].has(anchor.id); for (const x of els.slice(Math.min(a, b), Math.max(a, b) + 1)) setSel(s, idOfEl(x), on); syncSel(); return; }
    }
    setSel(s, id, !sel[s].has(id)); anchor = { s, id }; syncSel();
  }

  // ---------- Up next cards: select them to start or remove several at once ----------
  const queuedEls = () => [...document.querySelectorAll('#board .bcard.queued[data-qid]')];
  function toggleQueued(id) {
    if (qsel.has(id)) qsel.delete(id); else { qsel.add(id); sel.board.clear(); }
    anchor = null; syncSel();
  }
  function decorateQueued(el) {
    if (el.querySelector('.lchk')) return;
    const title = ((el.querySelector('.t') || {}).textContent || 'queued task').slice(0, 60);
    const chk = h('label', { class: 'lchk', title: 'Select (x)' }, h('input', { type: 'checkbox', 'aria-label': 'Select ' + title }), h('span', { class: 'lchk-box', 'aria-hidden': 'true' }));
    const input = chk.querySelector('input');
    chk.addEventListener('click', (e) => e.stopPropagation());
    input.checked = qsel.has(el.dataset.qid);
    input.addEventListener('click', (e) => { e.stopPropagation(); e.preventDefault(); toggleQueued(el.dataset.qid); });
    input.addEventListener('keydown', (e) => { if (e.key === ' ') { e.preventDefault(); toggleQueued(el.dataset.qid); } });
    const r1 = el.querySelector('.r1'); if (r1) r1.prepend(chk);
  }
  async function bulkQueue(verb, ids) {
    const ok = []; const bad = [];
    for (const id of ids) {
      const el = queuedEls().find((x) => x.dataset.qid === id); const name = el && el.querySelector('.t') ? el.querySelector('.t').textContent : id;
      try { if (verb === 'start') await K().api('/api/queue/' + id + '/start', { method: 'POST' }); else await K().api('/api/queue/' + id, { method: 'DELETE' }); ok.push(id); } catch (e) { bad.push([name, e.message || String(e)]); }
    }
    report(verb === 'start' ? 'started' : 'removed', { ok, bad });
    for (const id of ok) qsel.delete(id);
    try { await K().refresh(); } catch (_) { /* the poll catches up */ }
    window.dispatchEvent(new Event('hashchange')); syncSel();
  }
  function queueStart(ids) { bulkQueue('start', ids); }
  function queueRemove(ids) {
    K().confirmDialog({ title: 'Remove ' + ids.length + ' queued ' + (ids.length === 1 ? 'task' : 'tasks') + '?', body: ['They leave the queue and will not run. Nothing has started yet, so no work is lost.'], confirmLabel: 'Remove ' + ids.length, cancelLabel: 'Keep them', danger: true,
      onConfirm: () => bulkQueue('remove', ids) });
  }

  // ---------- actions on items ----------
  const liveId = (s, it) => (s === 'tasks' ? it.raw.live : it.id);
  const OPS = {
    async stop(s, it) { const id = liveId(s, it); if (!it.live || !id) throw new Error('it is not running'); await K().api('/api/agents/' + id + '/stop', { method: 'POST' }); },
    async close(s, it) { if (s !== 'tasks') throw new Error('only tasks can be closed'); if (it.closed) throw new Error('already closed'); await K().api('/api/tasks/' + it.id + '/close', { method: 'POST', body: JSON.stringify({ closed: true }) }); },
    async reopen(s, it) { await K().api('/api/tasks/' + it.id + '/close', { method: 'POST', body: JSON.stringify({ closed: false }) }); },
    async handoff(s, it) {
      if (s === 'sessions') { if (!it.raw.resume) throw new Error('no resume command was recorded'); return it.raw.resume; }
      const id = liveId(s, it); if (!id) throw new Error('no run of this task is open, so there is no handoff to copy yet');
      const t = await K().api('/api/agents/' + id + '/handoff'); return typeof t === 'string' ? t : JSON.stringify(t);
    },
  };
  async function runBulk(s, ids, verb, fn) {
    const ok = []; const bad = [];
    for (const id of ids) {
      const it = reg[s].get(id); if (!it) { bad.push([id, 'it is no longer in the list']); continue; }
      try { await fn(s, it); ok.push(id); } catch (e) { bad.push([it.title, e.message || String(e)]); }
    }
    return { ok, bad };
  }
  function report(verb, r, undo) {
    let msg = r.ok.length + ' ' + verb;
    if (r.bad.length) msg += ', ' + r.bad.length + ' failed: ' + r.bad.slice(0, 2).map((b) => '"' + String(b[0]).slice(0, 30) + '" ' + b[1]).join('; ') + (r.bad.length > 2 ? '; and ' + (r.bad.length - 2) + ' more' : '');
    if (undo && r.ok.length) K().toastAction(msg + '.', 'Undo', undo); else K().toast(msg + '.', !!r.bad.length);
  }
  async function afterChange(s) { try { await K().refresh(); } catch (_) { /* the poll catches up */ } if (s === 'tasks') window.dispatchEvent(new Event('hashchange')); }
  const names = (s, n) => n + ' ' + plural(s, n);
  function bulkStop(s, ids) {
    const live = ids.filter((id) => (reg[s].get(id) || {}).live);
    if (!live.length) { K().toast('None of the ' + names(s, ids.length) + ' selected is running, so there is nothing to stop.', true); return; }
    K().confirmDialog({ title: 'Stop ' + names(s, live.length) + '?', body: ['Each one stops where it is. Its work so far stays on its branch.', ids.length > live.length ? (ids.length - live.length) + ' selected ' + plural(s, ids.length - live.length) + ' not running and will be skipped.' : 'A stopped run cannot be undone, but its work is kept.'].filter(Boolean),
      confirmLabel: 'Stop ' + names(s, live.length), cancelLabel: 'Keep them running',
      onConfirm: async () => { const r = await runBulk(s, live, 'stopped', OPS.stop); report('stopped', r); for (const id of r.ok) sel[s].delete(id); await afterChange(s); syncSel(); } });
  }
  function bulkClose(s, ids) {
    const open = ids.filter((id) => !(reg[s].get(id) || {}).closed);
    if (!open.length) { K().toast('Those tasks are already closed.', true); return; }
    K().confirmDialog({ title: 'Close ' + names(s, open.length) + '?', body: ['Closing stops any run and moves each task to Finished. Nothing is deleted, and Undo in the message that follows reopens them.'], confirmLabel: 'Close ' + names(s, open.length), cancelLabel: 'Cancel', danger: false,
      onConfirm: async () => {
        const r = await runBulk(s, open, 'closed', OPS.close);
        report('closed', r, async () => { const back = await runBulk(s, r.ok, 'reopened', OPS.reopen); K().toast(back.ok.length + ' reopened.'); await afterChange(s); });
        for (const id of r.ok) sel[s].delete(id); await afterChange(s); syncSel();
      } });
  }
  async function bulkCopy(s, ids) {
    const parts = []; const bad = [];
    for (const id of ids) {
      const it = reg[s].get(id); if (!it) continue;
      try { parts.push('## ' + it.title + '\n\n' + await OPS.handoff(s, it)); } catch (e) { bad.push([it.title, e.message]); }
    }
    if (parts.length) { try { await K().writeClip(parts.join('\n\n---\n\n')); } catch (e) { K().toast('Copy is blocked here: ' + e.message, true); return; } }
    report(s === 'sessions' ? 'resume commands copied' : 'handoffs copied', { ok: parts, bad });
  }
  function bulkExport(s, ids) {
    const rows = ids.map((id) => reg[s].get(id)).filter(Boolean).map((it) => ({ id: it.id, title: it.title, state: it.states[0], harness: it.harness, folder: it.folder, branch: it.branch, recipe: it.recipe || undefined, filesChanged: s === 'sessions' ? undefined : it.files, costUSD: s === 'sessions' ? undefined : +it.cost.toFixed(4), updated: it.updated ? new Date(it.updated).toISOString() : '' }));
    const url = URL.createObjectURL(new Blob([JSON.stringify(rows, null, 2) + '\n'], { type: 'application/json' }));
    const a = document.createElement('a'); a.href = url; a.download = 'cully-' + s + '-export.json'; document.body.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 4000);
    K().toast('Exported ' + names(s, rows.length) + ' to ' + a.download + '.');
  }
  function bulkMove(s, ids, btn) {
    const cols = s === 'board' ? [['working', 'Working'], ['waiting', 'Needs you'], ['finished', 'Finished']] : [['running', 'Running'], ['attention', 'Needs attention'], ['finished', 'Finished']];
    const pop = h('div', { class: 'lpop', role: 'menu', 'aria-label': 'Move to' }, ...cols.map(([k, label]) => h('button', { type: 'button', role: 'menuitem', class: 'lpop-i', onclick: () => {
      closePop();
      if (k === 'finished') { if (s === 'tasks') bulkClose(s, ids); else bulkStop(s, ids); return; }
      const r = { ok: [], bad: ids.map((id) => [(reg[s].get(id) || {}).title || id, k === 'working' || k === 'running' ? 'a task cannot be started again from here; use Continue on it' : 'Cully puts a task there itself when it asks for you']) };
      report('moved', r);
    } }, h('span', {}, label), h('small', { class: 'faint' }, k === 'finished' ? (s === 'tasks' ? 'Closes them' : 'Stops them') : 'Not from here'))));
    pop.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closePop(); btn.focus(); } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { const its = [...pop.querySelectorAll('button')]; const i = its.indexOf(document.activeElement); e.preventDefault(); e.stopPropagation(); its[(i + (e.key === 'ArrowDown' ? 1 : -1) + its.length) % its.length].focus(); } });
    openPop(btn, pop); pop.querySelector('button').focus();
  }
  function compare(s, ids) {
    const [a, b] = ids.map((id) => reg[s].get(id)); if (!a || !b) return;
    const fields = [['Title', (i) => i.title], ['Harness', (i) => HARNESS[i.harness[0]] || i.harness.join(', ') || 'Unknown'], ['State', (i) => i.states[0]], ['Folder', (i) => i.folder || 'None'], ['Branch', (i) => i.branch || 'None'],
      ['Updated', (i) => (i.updated ? new Date(i.updated).toLocaleString() : 'Unknown')], s === 'sessions' ? ['Time worked', (i) => (i.worked ? Math.round(i.worked / 60) + ' min' : 'Not recorded')] : ['Files changed', (i) => String(i.files)], s === 'sessions' ? null : ['Cost', (i) => '$' + i.cost.toFixed(2)],
      ['Summary', (i) => i.text || 'None']].filter(Boolean);
    const close = () => { bg.remove(); document.removeEventListener('keydown', esc, true); if (opener) opener.focus(); };
    const esc = (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); } };
    const opener = document.activeElement;
    const x = h('button', { type: 'button', class: 'btn ghost small sp', onclick: close }, 'Close');
    const modal = h('div', { class: 'modal wide lcompare', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Compare two ' + NOUN[s][1] }, h('header', {}, h('h2', {}, 'Compare two ' + NOUN[s][1]), x),
      h('div', { class: 'mbody' }, h('table', { class: 'lcmp' }, h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, 'Field'), h('th', { scope: 'col' }, 'First'), h('th', { scope: 'col' }, 'Second'))),
        h('tbody', {}, ...fields.map(([n, f]) => { const va = f(a), vb = f(b); return h('tr', { class: va !== vb ? 'differs' : '' }, h('th', { scope: 'row' }, n, va !== vb ? h('span', { class: 'lcmp-d' }, ' differs') : null), h('td', {}, va), h('td', {}, vb)); })))));
    const bg = h('div', { class: 'modal-bg', onclick: (e) => { if (e.target === bg) close(); } }, modal);
    document.getElementById('modal-root').append(bg);
    document.addEventListener('keydown', esc, true);
    x.focus();
  }

  // ---------- the floating bulk bar ----------
  let bulk = null;
  function drawBulk() {
    const s = route(); const n = s ? sel[s].size : 0;
    if ((!n && !(s === 'board' && qsel.size)) || !s) { if (bulk) { bulk.remove(); bulk = null; } return; }
    if (s === 'board' && qsel.size && !n) {
      const qids = [...qsel]; const qtotal = queuedEls().length; const qsig = 'queued|' + qids.join(',') + '|' + qtotal;
      if (bulk && bulk.dataset.sig === qsig) return;
      const qel = h('div', { class: 'lbulk', role: 'toolbar', 'aria-label': 'Bulk actions for the selected Up next tasks', 'data-sig': qsig },
        h('b', { class: 'lbulk-n', role: 'status' }, qids.length + ' queued selected'), h('kbd', { class: 'lbulk-k', title: 'Press B to jump to these actions' }, 'B'),
        qtotal > qids.length ? h('button', { type: 'button', class: 'linkbtn', onclick: () => { for (const x of queuedEls()) qsel.add(x.dataset.qid); syncSel(); } }, 'Select all ' + qtotal) : null,
        h('button', { type: 'button', class: 'btn small', onclick: () => queueStart(qids) }, icon('send'), 'Start now'),
        h('button', { type: 'button', class: 'btn small ghost', onclick: () => queueRemove(qids) }, icon('x'), 'Remove'),
        h('button', { type: 'button', class: 'iconbtn lbulk-x', 'aria-label': 'Clear the selection', title: 'Clear (Esc)', onclick: () => { qsel.clear(); syncSel(); } }, icon('x')));
      if (bulk) bulk.replaceWith(qel); else document.body.append(qel);
      bulk = qel; return;
    }
    const ids = [...sel[s]].filter((id) => reg[s].has(id)); const total = visibleIds(s).length;
    const sig = s + '|' + ids.length + '|' + total;
    if (bulk && bulk.dataset.sig === sig) return;
    const btn = (label, ic, fn, cls) => h('button', { type: 'button', class: 'btn small ' + (cls || 'ghost'), onclick: (e) => fn(e.currentTarget) }, ic ? icon(ic) : null, label);
    const acts = s === 'sessions'
      ? [btn('Copy resume commands', 'copy', () => bulkCopy(s, ids)), btn('Export', 'down', () => bulkExport(s, ids)), ids.length === 2 ? btn('Compare', 'eye', () => compare(s, ids)) : null]
      : [btn('Stop', 'stop', () => bulkStop(s, ids)), s === 'tasks' ? btn('Close', 'check', () => bulkClose(s, ids)) : null, btn('Move to...', 'send', (b) => bulkMove(s, ids, b)), btn('Copy handoffs', 'copy', () => bulkCopy(s, ids)), btn('Export', 'down', () => bulkExport(s, ids)), ids.length === 2 ? btn('Compare', 'eye', () => compare(s, ids)) : null];
    const el = h('div', { class: 'lbulk', role: 'toolbar', 'aria-label': 'Bulk actions for the selected ' + NOUN[s][1], 'data-sig': sig },
      h('b', { class: 'lbulk-n', role: 'status' }, ids.length + ' selected'), h('kbd', { class: 'lbulk-k', title: 'Press B to jump to these actions' }, 'B'),
      total > ids.length ? h('button', { type: 'button', class: 'linkbtn', onclick: () => { for (const id of visibleIds(s)) sel[s].add(id); syncSel(); } }, 'Select all ' + total) : null,
      ...acts, h('button', { type: 'button', class: 'iconbtn lbulk-x', 'aria-label': 'Clear the selection', title: 'Clear (Esc)', onclick: () => { sel[s].clear(); syncSel(); } }, icon('x')));
    if (bulk) bulk.replaceWith(el); else document.body.append(el);
    bulk = el;
  }

  // ---------- the peek drawer ----------
  let peek = null; // { s, id }
  let peekEl = null;
  const money = (n) => (n ? '$' + n.toFixed(2) : 'None recorded');
  function peekBody(s, it) {
    const r = it.raw; const files = s === 'board' ? r.files || [] : [];
    const dl = (k, v) => (v == null || v === '' ? null : h('div', { class: 'lp-row' }, h('dt', {}, k), h('dd', {}, v)));
    const state = s === 'board' ? K().h('span', { class: 'chip' }, r.phaseLabel || r.state) : h('span', { class: 'chip' }, it.states[0]);
    const clip = (t) => { t = String(t || '').trim(); return t.length > 600 ? t.slice(0, 600) + '...' : t; };
    return [
      h('div', { class: 'lp-top' }, h('h2', { class: 'lp-title', id: 'lpeek-t' }, it.title)),
      h('div', { class: 'row' }, state, ...it.harness.filter(Boolean).map((x) => h('span', { class: 'chip harness h-' + x }, HARNESS[x] || x)), it.needs ? h('span', { class: 'chip warn' }, 'Needs you') : null, it.closed ? h('span', { class: 'chip' }, 'Closed') : null),
      h('h3', { class: 'lp-h' }, s === 'sessions' ? 'Summary' : 'Latest reply'),
      h('p', { class: 'lp-last' }, clip(it.text) || (s === 'sessions' ? 'Not summarised yet. Open it and use Generate summary.' : 'No activity yet.')),
      h('dl', { class: 'lp-dl' },
        dl('Updated', it.updated ? K().ago(new Date(it.updated).toISOString()) : ''),
        dl('Folder', it.folder), dl('Branch', it.branch ? h('code', {}, it.branch.replace(/^cully\//, '')) : ''),
        s === 'sessions' ? dl('Time worked', it.worked ? Math.round(it.worked / 60) + ' min' : 'Not recorded') : dl('Cost', money(it.cost)),
        s === 'sessions' ? dl('Changes and cost', 'The ' + (HARNESS[it.harness[0]] || 'harness') + ' session log does not record them.') : dl('Files changed', it.files ? it.files + (it.files === 1 ? ' file' : ' files') : 'None'),
        dl('Recipe', it.recipe ? r.recipeLabel || it.recipe : s === 'sessions' ? '' : 'None')),
      files.length ? h('ul', { class: 'lp-files' }, ...files.slice(0, 8).map((f) => h('li', {}, h('code', {}, f))), files.length > 8 ? h('li', { class: 'faint' }, '+ ' + (files.length - 8) + ' more') : null) : null,
    ];
  }
  function peekActions(s, it) {
    const r = it.raw; const kids = [];
    const href = s === 'board' ? '#/task/' + it.id : s === 'tasks' ? (r.live ? '#/task/' + r.live : '') : '#/sessions/' + encodeURIComponent(it.id);
    if (href) kids.push(h('a', { class: 'btn small', href }, 'Open'));
    const own = (sel2, re) => { const el = [...document.querySelectorAll(sel2)].find((b) => re.test(b.textContent)); return el; };
    const continueBtn = () => (s === 'tasks' ? own('.tcard[data-lid="' + CSS.escape(it.id) + '"] button.btn', /^\s*(Reopen and )?continue/i) : s === 'sessions' ? own('.sx-row[data-lid="' + CSS.escape(it.id) + '"] .sx-act > .btn', /Resume|Continue/) : null);
    if (s === 'board') kids.push(h('a', { class: 'btn ghost small', href: '#/task/' + it.id }, icon('send'), it.states[0] === 'waiting' ? 'Reply' : 'Continue'));
    else kids.push(h('button', { type: 'button', class: 'btn ghost small', onclick: () => { const b = continueBtn(); if (b && !b.disabled) { closePeek(); b.click(); } else K().toast('Open it to continue; this one has no open run or the session is gone.', true); } }, icon('send'),
      s === 'sessions' ? (it.harness[0] === 'claude' ? 'Resume in Claude' : 'Continue in ' + (HARNESS[it.harness[0]] || 'its harness')) : 'Continue'));
    if (s !== 'sessions' && it.live) kids.push(h('button', { type: 'button', class: 'btn ghost small', onclick: () => bulkStop(s, [it.id]) }, icon('stop'), 'Stop'));
    if (s !== 'sessions') kids.push(h('button', { type: 'button', class: 'btn ghost small', 'aria-haspopup': 'menu', 'aria-expanded': 'false', onclick: (e) => bulkMove(s, [it.id], e.currentTarget) }, 'Move to...'));
    return h('div', { class: 'row lp-act' }, ...kids);
  }
  function drawPeek() {
    if (!peek) { if (peekEl) { peekEl.remove(); peekEl = null; } document.body.classList.remove('lpeek-open'); return; }
    const s = peek.s; const it = reg[s] && reg[s].get(peek.id);
    if (!it || route() !== s) { peek = null; drawPeek(); return; }
    const els = itemEls(s); const i = els.findIndex((el) => idOfEl(el) === peek.id);
    const sig = JSON.stringify([peek.id, it.src, it.files, it.cost, it.text, it.updated, i, els.length]);
    if (peekEl && peekEl.dataset.sig === sig) return;
    const top = document.querySelector('header.top'); const banner = document.getElementById('banner');
    const nav = h('div', { class: 'lp-nav row' },
      h('button', { type: 'button', class: 'iconbtn', 'aria-label': 'Previous ' + NOUN[s][0], title: 'Previous (Up arrow)', disabled: i <= 0, onclick: () => stepPeek(-1) }, icon('down')),
      h('button', { type: 'button', class: 'iconbtn', 'aria-label': 'Next ' + NOUN[s][0], title: 'Next (Down arrow)', disabled: i < 0 || i >= els.length - 1, onclick: () => stepPeek(1) }, icon('down')),
      h('span', { class: 'faint small' }, i >= 0 ? (i + 1) + ' of ' + els.length : ''),
      h('span', { class: 'sp' }),
      h('button', { type: 'button', class: 'iconbtn lp-x', 'aria-label': 'Close the peek', title: 'Close (Esc)', onclick: closePeek }, icon('x')));
    const el = h('aside', { class: 'lpeek', role: 'complementary', 'aria-labelledby': 'lpeek-t', 'data-sig': sig }, nav, ...peekBody(s, it), peekActions(s, it));
    const scrollTop = peekEl ? peekEl.scrollTop : 0;
    el.style.setProperty('--lpeek-top', Math.max(0, Math.round((banner && !banner.hidden ? banner : top).getBoundingClientRect().bottom)) + 'px');
    if (peekEl) peekEl.replaceWith(el); else document.body.append(el);
    peekEl = el; el.scrollTop = scrollTop;
    document.body.classList.add('lpeek-open');
  }
  const focusAt = (el) => el.querySelector('a.bcard-link, a.session-link') || el.querySelector('.lpeekbtn');
  function openPeek(s, id, focusEl) {
    peek = { s, id }; drawPeek();
    for (const el of itemEls(s)) el.classList.toggle('lpeeked', idOfEl(el) === id);
    if (focusEl) focusEl.focus({ preventScroll: true });
  }
  function closePeek() {
    const s = peek && peek.s; const id = peek && peek.id; peek = null; drawPeek();
    for (const el of document.querySelectorAll('.lpeeked')) el.classList.remove('lpeeked');
    const el = s && itemEls(s).find((x) => idOfEl(x) === id); const f = el && focusAt(el);
    if (f && !(document.activeElement && el.contains(document.activeElement))) f.focus({ preventScroll: true });
  }
  function stepPeek(d) {
    if (!peek) return;
    const els = itemEls(peek.s); const i = els.findIndex((el) => idOfEl(el) === peek.id); const el = els[i + d]; if (!el) return;
    el.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    openPeek(peek.s, idOfEl(el));
    const f = focusAt(el); if (f) f.focus({ preventScroll: true });
  }

  // ---------- decoration of the drawn page ----------
  function mark(el, terms) {
    if (!el || el.dataset.lh === terms.join('|')) return;
    el.dataset.lh = terms.join('|');
    if (!terms.length || el.querySelector('mark')) return;
    const re = new RegExp('(' + terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|') + ')', 'ig');
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT); const nodes = [];
    for (let n = walker.nextNode(); n; n = walker.nextNode()) if (re.test(n.nodeValue)) { nodes.push(n); re.lastIndex = 0; }
    for (const n of nodes) { const parts = n.nodeValue.split(re); n.replaceWith(...parts.map((p, i) => (i % 2 ? h('mark', {}, p) : p))); }
  }
  const textTerms = (s) => (cur[s].text.match(/"[^"]+"|\S+/g) || []).map((w) => w.replace(/^"|"$/g, '').toLowerCase()).filter(Boolean);
  function decorateItem(s, el, id) {
    const it = reg[s].get(id); if (!it) return;
    if (!el.dataset.lid) el.dataset.lid = id;
    if (el.querySelector('.lchk')) return;
    const title = it.title.slice(0, 60);
    const chk = h('label', { class: 'lchk', title: 'Select (x)' }, h('input', { type: 'checkbox', 'aria-label': 'Select ' + title }), h('span', { class: 'lchk-box', 'aria-hidden': 'true' }));
    const input = chk.querySelector('input');
    chk.addEventListener('click', (e) => e.stopPropagation()); // a row or card that opens on click must not open from its box
    input.checked = sel[s].has(id);
    input.addEventListener('click', (e) => { e.stopPropagation(); toggleEl(el, e.shiftKey); e.preventDefault(); input.checked = sel[s].has(id); });
    input.addEventListener('keydown', (e) => { if (e.key === ' ') { e.preventDefault(); toggleEl(el, false); } });
    const eye = h('button', { type: 'button', class: 'iconbtn lpeekbtn', 'aria-label': 'Peek at ' + title, title: 'Quick look (Space)', 'aria-pressed': 'false', onclick: (e) => { e.preventDefault(); e.stopPropagation(); if (peek && peek.s === s && peek.id === id) closePeek(); else openPeek(s, id, e.currentTarget); } }, icon('eye'));
    const r1 = s === 'board' ? el.querySelector('.r1') : s === 'tasks' ? el.querySelector(':scope > .row') : el.querySelector('.sx-top');
    if (r1) { r1.prepend(chk); r1.append(eye); }
    if (peek && peek.s === s && peek.id === id) el.classList.add('lpeeked');
  }
  // A group header says how many items the group holds, not how many cards are drawn: the list code in app.js puts the ids of
  // everything the list holds (before it cuts the list to 24 or 40 cards) in data-all on the lane or list, and when some are
  // not drawn the header says "showing 40 of 63".
  function groupHeaders(s, containers) {
    const g = P(s).g; if (!grouped(s) || (s !== 'sessions' && g === 'state')) return;
    for (const box of containers) {
      for (const old of box.querySelectorAll(':scope > .lgh')) old.remove();
      const holder = box.closest('[data-all]'); const totals = new Map();
      if (holder) for (const id of holder.dataset.all.split(' ')) { const it = reg[s].get(id); if (it) { const k = groupLabel(s, g, it); totals.set(k, (totals.get(k) || 0) + 1); } }
      let last = null; let head = null; let n = 0;
      const fin = () => {
        if (!head) return;
        const tot = Math.max(n, totals.get(last) || 0);
        head.querySelector('.lcnt').textContent = String(tot);
        if (tot > n) head.querySelector('.lcnt').after(h('span', { class: 'lshow faint' }, 'showing ' + n + ' of ' + tot));
      };
      for (const el of [...box.children]) {
        if (!el.dataset || !el.dataset.lid) continue;
        const it = reg[s].get(el.dataset.lid); if (!it) continue;
        const k = groupLabel(s, g, it);
        if (k !== last) { fin(); head = h('div', { class: 'lgh', role: 'presentation' }, h('span', {}, k), h('span', { class: 'lcnt' }, '1')); el.before(head); last = k; n = 0; }
        n++;
      }
      fin();
    }
  }
  let maxAgents = 0; let maxAt = 0;
  function wip() {
    const lane = document.querySelector('#board .bcol.working'); if (!lane) return;
    const n = [...reg.board.values()].filter((it) => it.states.includes('working') || it.states.includes('preparing')).length;
    let note = lane.querySelector('.lwip');
    if (maxAgents && n > maxAgents) {
      const txt = 'Over the limit: ' + n + ' working, and Cully is set to run ' + maxAgents + ' at once (the max-agents setting). Tasks that need a free slot wait in Up next, and starting another is refused until one finishes or you stop one.';
      if (!note) { note = h('p', { class: 'lwip', role: 'status' }, icon('alert'), h('span', {})); lane.querySelector('.bcol-h').after(note); }
      if (note.lastChild.textContent !== txt) note.lastChild.textContent = txt;
    } else if (note) note.remove();
    if (!maxAgents && Date.now() - maxAt > 30000) { maxAt = Date.now(); K().api('/api/info').then((i) => { if (i && i.maxAgents) { maxAgents = i.maxAgents; decorate(); } }).catch(() => {}); }
  }
  function collapse() {
    const cols = document.querySelector('#board > .cols'); if (!cols) return;
    const p = P('board');
    const lanes = [...cols.querySelectorAll(':scope > .bcol')];
    for (const lane of lanes) {
      const key = ['queued', 'working', 'waiting', 'finished'].find((k) => lane.classList.contains(k));
      const head = lane.querySelector('.bcol-h'); if (!head || !key) continue;
      const shut = !!p.collapsed[key];
      lane.classList.toggle('lcollapsed', shut);
      let b = head.querySelector('.lfold');
      const name = head.querySelector('h3').textContent;
      if (!b) { b = h('button', { type: 'button', class: 'iconbtn lfold', onclick: () => { p.collapsed[key] = !p.collapsed[key]; savePrefs(); decorate(); } }, h('span', { class: 'lfold-i', 'aria-hidden': 'true' })); head.prepend(b); }
      b.setAttribute('aria-expanded', String(!shut)); b.setAttribute('aria-label', (shut ? 'Expand the ' : 'Collapse the ') + name + ' column'); b.title = shut ? 'Expand' : 'Collapse';
    }
    cols.style.setProperty('--lc-cols', lanes.map((l) => (l.classList.contains('lcollapsed') ? 'minmax(150px, 190px)' : 'minmax(232px, 1fr)')).join(' '));
    cols.dataset.lc = lanes.some((l) => l.classList.contains('lcollapsed')) ? '1' : '';
  }
  let deco = false;
  function decorate() {
    deco = false;
    const s = route(); if (!s) { drawBulk(); drawPeek(); return; }
    mo.disconnect();
    try {
      attachInput(s);
      const terms = textTerms(s);
      if (s === 'board') {
        for (const el of document.querySelectorAll('#board .bcard:not(.queued)')) { const a = el.querySelector('a.bcard-link'); const id = a ? decodeURIComponent((a.getAttribute('href') || '').replace('#/task/', '')) : ''; if (id) { decorateItem(s, el, id); mark(el.querySelector('.t a'), terms); mark(el.querySelector('.last'), terms); } }
        for (const el of queuedEls()) decorateQueued(el);
        groupHeaders(s, document.querySelectorAll('#board .bcol-body'));
        collapse(); wip();
      } else if (s === 'tasks') {
        for (const el of document.querySelectorAll('.tasks-page .tcard[data-lid]')) { decorateItem(s, el, el.dataset.lid); mark(el.querySelector('.ttitle'), terms); mark(el.querySelector('.fprev'), terms); }
        groupHeaders(s, document.querySelectorAll('.tasks-page .tgrid'));
      } else {
        for (const el of document.querySelectorAll('#history .sx-row[data-lid]')) decorateItem(s, el, el.dataset.lid);
        const list = document.querySelector('#history .sx-rows');
        if (list) { list.classList.toggle('lcompact', !!P(s).compact); groupHeaders(s, [list]); }
      }
      syncSel(); drawPeek();
    } finally { mo.observe(document.body, { childList: true, subtree: true }); }
  }
  function queue() { if (deco) return; deco = true; (window.requestAnimationFrame || setTimeout)(decorate); }
  const mo = new MutationObserver((muts) => { if (muts.some((m) => [...m.addedNodes].some((n) => n.nodeType === 1 && !n.classList.contains('lgh') && !n.classList.contains('lchk')))) queue(); });
  mo.observe(document.body, { childList: true, subtree: true });

  // ---------- restore from the address or the last visit ----------
  const restored = {};
  function restore() {
    const s = route(); if (!s || restored[s]) return;
    const i = nativeInput(s); if (!i) return;
    restored[s] = true;
    const u = readUrl(); const p = P(s);
    let q = p.last;
    if (u) { q = u.get('q') || ''; p.g = u.get('g') || DEF[s].g; p.s = u.get('s') || DEF[s].s; p.view = u.get('v') && viewByName(s, u.get('v')) ? u.get('v') : ''; savePrefs(); }
    if (q !== i.value) { i.value = q; poke(s); }
    syncUrl(s);
  }
  window.addEventListener('hashchange', () => { const s = route(); for (const k of Object.keys(restored)) if (k !== s || readUrl()) restored[k] = false; if (route() !== (peek && peek.s)) { peek = null; } for (const k of Object.keys(sel)) if (k !== s) sel[k].clear(); closePop(); queue(); });
  setInterval(() => { if (route()) { restore(); wip(); } }, 400);

  // ---------- keys ----------
  const typing = (t) => t && t.matches && t.matches('input:not([type="checkbox"]), textarea, select, [contenteditable]');
  document.addEventListener('keydown', (e) => {
    if (e.isComposing || document.querySelector('.modal-bg')) return;
    const t = e.target; const s = route();
    if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(t)) {
      const i = (s && nativeInput(s)) || document.querySelector('main.view:not([hidden]) input[type="search"]');
      if (i) { e.preventDefault(); i.focus(); i.select(); return; }
      const pal = document.getElementById('cmdkbtn'); // no search box on this page: the command palette is the search
      if (pal) { e.preventDefault(); pal.click(); }
      return;
    }
    if (!s) return;
    if (e.key === 'Escape') {
      if (popFor) return; // the menu has its own Escape
      if (typing(t)) return;
      if (peek) { e.preventDefault(); closePeek(); } else if (sel[s].size || (s === 'board' && qsel.size)) { e.preventDefault(); sel[s].clear(); qsel.clear(); syncSel(); }
      return;
    }
    if (typing(t) || (t.closest && t.closest('[role="menu"], .pickpop, .movemenu'))) return;
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'a') { e.preventDefault(); for (const id of visibleIds(s)) sel[s].add(id); syncSel(); return; }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const el = itemOf(t) || (peek && peekEl && peekEl.contains(t) ? itemEls(s).find((x) => idOfEl(x) === peek.id) : null);
    if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && peek) { e.preventDefault(); stepPeek(e.key === 'ArrowDown' ? 1 : -1); return; }
    if (e.key === 'b' && !e.shiftKey && (sel[s].size || (s === 'board' && qsel.size)) && bulk) { e.preventDefault(); const f = bulk.querySelector('button.btn'); if (f) f.focus(); return; }
    const qcard = s === 'board' && t.closest ? t.closest('.bcard.queued[data-qid]') : null;
    if (qcard && e.key === 'x' && !e.shiftKey) { e.preventDefault(); toggleQueued(qcard.dataset.qid); return; }
    if (!el) return;
    const plainTarget = !t.matches('button, summary, select, input, textarea');
    if (e.key === 'x' && !e.shiftKey) { e.preventDefault(); toggleEl(el, false); }
    else if (e.key === ' ' && plainTarget) { e.preventDefault(); const id = idOfEl(el); if (peek && peek.id === id) closePeek(); else openPeek(s, id); }
  });

  // ---------- what app.js calls ----------
  window.CullyLists = {
    text(s, raw) { cur[s] = parse(raw); return cur[s].text; },
    keep(s, r) { const ops = cur[s].ops; if (!ops.length) return true; const it = adapt(s, r); return ops.every((o) => opMatch(o, it)); },
    active(s) { return cur[s].ops.length > 0; },
    sig(s) { const p = P(s); return [p.g, p.s, p.view, cur[s].ops.map((o) => o.raw).join(' ')].join('|'); },
    order, bar,
    refresh() { decorate(); }, // a redraw calls this at once, so the checkboxes, notes and headers are back before the next paint
  };
})();
