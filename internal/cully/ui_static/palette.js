// Command palette (Ctrl+K or Cmd+K) and keyboard help (?). Built with DOM calls only. It drives the
// page through location.hash and by clicking existing elements by id, and reads GET /api/agents
// for recent tasks.
(function () {
  'use strict';
  function h(tag, props, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(props || {})) {
      if (v == null || v === false) continue;
      if (k === 'class') el.className = v;
      else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
      else el.setAttribute(k, v === true ? '' : v);
    }
    for (const kid of kids.flat()) if (kid != null && kid !== false) el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
    return el;
  }
  const typing = (t) => !!t && (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable);
  let open = null; // { bg, restore }

  // WCAG 2.1.4: the shortcuts that are a single character (g then a letter, c, j, k, /, ?, y, n) can be turned off, from the
  // help dialog or the palette. The check runs on window in the capture phase, so it comes before every page handler.
  const keysOff = () => { try { return localStorage.getItem('cully-keys') === 'off'; } catch (_) { return false; } };
  const setKeys = (off) => { try { if (off) localStorage.setItem('cully-keys', 'off'); else localStorage.removeItem('cully-keys'); } catch (_) { /* storage blocked */ } };
  // the registry in prefs.js knows which keys are single-key shortcuts now (they can be rebound in Preferences)
  window.addEventListener('keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || !window.CullyPrefs.singleKeys().includes(e.key) || typing(e.target) || !keysOff()) return;
    e.stopImmediatePropagation();
  }, true);

  function close() {
    if (!open) return;
    const { bg, restore, onKey } = open;
    document.removeEventListener('keydown', onKey, true);
    bg.remove(); open = null;
    if (restore && restore !== document.body && restore.focus && document.contains(restore)) restore.focus();
    else { const back = document.getElementById('cmdkbtn'); if (back) back.focus({ preventScroll: true }); } // opened from the page itself (Ctrl+K): land on the Search button, not <body>
  }

  function setTheme(name) {
    if (name === 'cully') document.documentElement.removeAttribute('data-theme'); else document.documentElement.setAttribute('data-theme', name);
    try { if (name === 'cully') localStorage.removeItem('cully-theme'); else localStorage.setItem('cully-theme', name); } catch (_) { /* storage blocked */ }
  }
  const go = (hash) => () => { location.hash = hash; };
  const shownId = (id) => () => { const el = document.getElementById(id); return !!el && !el.hidden; }; // a command whose button is not there is not offered
  const clickId = (id) => () => { const el = document.getElementById(id); if (el) el.click(); };

  const STATE_WORD = { preparing: 'Getting ready', working: 'Working', waiting: 'Needs you', done: 'Done', failed: 'Failed', stopped: 'Stopped', queued: 'Queued' };
  async function recentTasks() {
    try {
      const r = await fetch('/api/agents', { credentials: 'same-origin' });
      if (!r.ok) return [];
      const list = await r.json();
      if (!Array.isArray(list)) return [];
      return list.filter((a) => a && a.id && a.title).slice(0, 40).map((a) => ({ group: 'Tasks', label: String(a.title), hint: STATE_WORD[a.state] || a.state || '', run: go('#/task/' + a.id) }));
    } catch (_) { return []; }
  }

  const GROUP_ICON = { 'Go to': 'external', Dashboard: 'eye', Actions: 'spark', Theme: 'palette', Tasks: 'clock', Recent: 'clock', Density: 'sliders' };
  // g then a letter goes to a page from anywhere (not while typing); the palette shows the same keys as hints
  // The table lives in prefs.js (one registry, rebindable in Preferences); this reads it each time so a change applies at once.
  const chords = () => window.CullyPrefs.chords();
  const chordOf = (hash) => { const t = chords(); const k = Object.keys(t).find((x) => t[x][0] === hash); return k ? 'g ' + k : ''; };
  const goTo = (label, hash, kw) => ({ group: 'Go to', label, kw, key: chordOf(hash), run: go(hash) });
  function setDensity(name) {
    if (name === 'compact') document.documentElement.setAttribute('data-density', 'compact'); else document.documentElement.removeAttribute('data-density');
    try { if (name === 'compact') localStorage.setItem('cully-density', 'compact'); else localStorage.removeItem('cully-density'); } catch (_) { /* storage blocked */ }
  }
  function staticItems() {
    return [
      goTo('Tasks', '#/', 'overview list'),
      goTo('New task', '#/new', 'start create compose'),
      goTo('Sessions', '#/sessions', 'terminals live'),
      goTo('Agents', '#/agents', 'scheduled'),
      goTo('Teammates', '#/team', 'team advisors reviewer discuss roles'),
      goTo('Insights', '#/insights', 'insight'),
      goTo('Setup', '#/setup', 'configure install harness permissions mcp skills improve rules'),
      { group: 'Insights', label: 'Overview', run: go('#/insights/overview') },
      { group: 'Insights', label: 'Advisor', run: go('#/insights/advisor') },
      { group: 'Sessions', label: 'Session insights', run: go('#/sessions/analysis') },
      { group: 'Sessions', label: 'Evals', run: go('#/sessions/evals') },
      { group: 'Insights', label: 'Scout', run: go('#/insights/advisor/scout') },
      { group: 'Insights', label: 'History of changes', run: go('#/insights/advisor/changes') },
      { group: 'Insights', label: 'Savings', kw: 'tokens cost', run: go('#/insights/overview/savings') },
      { group: 'Insights', label: 'Background work', kw: 'workers budget tokens cost pause analysis scout advisor daemon jobs scheduled schedule cron', run: go('#/insights/background') },
      { group: 'Actions', label: 'Pause or resume new work', show: shownId('pausebtn'), run: clickId('pausebtn') },
      { group: 'Actions', label: 'Show status', kw: 'connection server memory mcp', run: () => setTimeout(clickId('statusbtn'), 0) },
      { group: 'Actions', label: 'Notification settings', kw: 'bell sound desktop history', run: () => setTimeout(clickId('notifybtn'), 0) },
      { group: 'Actions', label: 'Quick inbox', kw: 'needs you approvals', show: shownId('inboxbtn'), run: () => setTimeout(clickId('inboxbtn'), 0) },
      { group: 'Go to', label: 'Memory', kw: 'remember captured records edit pin forget export delete capture', run: go('#/memory') },
      { group: 'Go to', label: 'Inbox', kw: 'needs you approvals finished failed snooze notifications do not disturb', run: go('#/inbox') },
      { group: 'Actions', label: 'Cully MCP sign-in', kw: 'authenticate memory', show: shownId('mcpchip'), run: clickId('mcpchip') },
      { group: 'Actions', label: keysOff() ? 'Turn single-key shortcuts on' : 'Turn single-key shortcuts off', kw: 'keyboard shortcuts accessibility g c j k y n', run: () => setKeys(!keysOff()) },
      { group: 'Actions', label: 'Reload the page', run: () => location.reload() },
      { group: 'Actions', label: 'Help: keyboard shortcuts and words', kw: 'keyboard shortcuts glossary docs getting started', key: window.CullyPrefs.keyOf('help'), run: () => setTimeout(showHelp, 0) },
      { group: 'Theme', label: 'Theme: Cully (follows system light or dark)', run: () => setTheme('cully') },
      { group: 'Theme', label: 'Theme: Harbor (cool slate, light)', run: () => setTheme('harbor') },
      { group: 'Theme', label: 'Theme: Graphite (neutral, dark)', run: () => setTheme('graphite') },
      { group: 'Density', label: 'Density: Comfortable (roomy rows and cards)', run: () => setDensity('comfortable') },
      { group: 'Density', label: 'Density: Compact (more on screen)', run: () => setDensity('compact') },
      ...window.CullyPrefs.paletteItems(),
    ];
  }

  // ranking: every word must match somewhere; a match at the start of the label beats one at a word start, which beats
  // one inside a word, then the group or keywords, then letters in order ("dsh" finds Dashboard). Lower is better, -1 is no match.
  function gaps(label, w) {
    let at = 0, gap = 0, prev = -1;
    for (const ch of w) { const i = label.indexOf(ch, at); if (i < 0) return -1; if (prev >= 0) gap += i - prev - 1; prev = i; at = i + 1; }
    return gap;
  }
  function score(it, words) {
    const label = it.label.toLowerCase();
    const hay = label + ' ' + it.group.toLowerCase() + ' ' + (it.kw || '');
    let total = 0;
    for (const w of words) {
      const i = label.indexOf(w);
      let sc;
      if (i === 0) sc = 0;
      else if (i > 0 && /[\s:/(-]/.test(label[i - 1])) sc = 1 + i / 100;
      else if (i > 0) sc = 3 + i / 100;
      else if (hay.includes(w)) sc = 4;
      else { const g = w.length >= 2 ? gaps(label, w) : -1; if (g < 0 || g > 6) return -1; sc = 6 + Math.min(g, 20) / 4; }
      total += sc;
    }
    return total + label.length / 1000;
  }
  const RECENT_KEY = 'cully-cmdk-recent';
  const recentIds = () => { try { const r = JSON.parse(localStorage.getItem(RECENT_KEY) || '[]'); return Array.isArray(r) ? r.filter((x) => typeof x === 'string') : []; } catch (_) { return []; } };
  const idOf = (it) => it.group + '|' + it.label;
  function remember(it) {
    try { localStorage.setItem(RECENT_KEY, JSON.stringify([idOf(it)].concat(recentIds().filter((x) => x !== idOf(it))).slice(0, 5))); } catch (_) { /* storage blocked */ }
  }
  // a leading > means commands only, # tasks only, / pages only
  const SCOPES = { '>': { name: 'Commands', groups: ['Actions', 'Theme', 'Density'] }, '#': { name: 'Tasks', groups: ['Tasks'] }, '/': { name: 'Pages', groups: ['Go to', 'Insights', 'Sessions'] } };

  function trapTab(bg) {
    return (e) => {
      if (e.key !== 'Tab') return;
      const f = [...bg.querySelectorAll('button, input, [tabindex="0"]')].filter((x) => !x.disabled);
      if (!f.length) { e.preventDefault(); return; }
      const first = f[0], last = f[f.length - 1];
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    };
  }

  function showPalette() {
    if (open) { close(); return; }
    let items = staticItems().filter((it) => !it.show || it.show());
    let shown = [], sel = 0;
    const input = h('input', { type: 'text', class: 'cmdk-in', placeholder: 'Search pages, tasks and actions', role: 'combobox', 'aria-expanded': 'true', 'aria-controls': 'cmdk-list', 'aria-autocomplete': 'list', 'aria-haspopup': 'listbox', 'aria-label': 'Command palette', autocomplete: 'off', spellcheck: 'false' });
    const list = h('ul', { class: 'cmdk-list', id: 'cmdk-list', role: 'listbox', 'aria-label': 'Commands' });
    const count = h('div', { class: 'visually-hidden', id: 'cmdk-count', role: 'status', 'aria-live': 'polite', 'aria-atomic': 'true' });
    const box = h('div', { class: 'cmdk', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Command palette' }, input, list, count,
      h('div', { class: 'cmdk-foot' }, h('span', {}, h('kbd', { 'aria-label': 'Up arrow' }, '\u2191'), ' ', h('kbd', { 'aria-label': 'Down arrow' }, '\u2193'), ' to move'), h('span', {}, h('kbd', { 'aria-label': 'Enter' }, '\u21B5'), ' to choose'), h('span', {}, h('kbd', {}, 'Esc'), ' to close'),
        h('span', { class: 'cmdk-scopes' }, h('kbd', {}, '>'), ' commands ', h('kbd', {}, '#'), ' tasks ', h('kbd', {}, '/'), ' pages')));
    const bg = h('div', { class: 'cmdk-bg', onclick: (e) => { if (e.target === bg) close(); } }, box);
    const choose = (it) => { close(); if (it) { if (it.group !== 'Recent') remember(it); it.run(); } };
    function draw() {
      const raw = input.value.replace(/^\s+/, '');
      const scope = SCOPES[raw[0]] || null;
      const q = (scope ? raw.slice(1) : raw).trim().toLowerCase();
      const words = q.split(/\s+/).filter(Boolean); // every word must match, in any order: "dash sav" finds Dashboard, Savings
      const pool = scope ? items.filter((it) => scope.groups.includes(it.group)) : items;
      let kids = []; let g = '';
      if (words.length) {
        shown = pool.map((it) => ({ it, s: score(it, words) })).filter((x) => x.s >= 0).sort((a, b) => a.s - b.s).map((x) => x.it).slice(0, 60);
        shown.forEach((it, i) => kids.push(row(it, i, true)));
      } else {
        // nothing typed: what you chose last first, then every group in order (tasks trimmed to the latest few)
        const byId = new Map(items.map((it) => [idOf(it), it]));
        const rec = scope ? [] : recentIds().map((id) => byId.get(id)).filter(Boolean).map((it) => Object.assign({}, it, { group: 'Recent', from: it.group }));
        const rest = pool.filter((it) => scope || it.group !== 'Tasks' || pool.filter((x) => x.group === 'Tasks').indexOf(it) < 6);
        shown = rec.concat(rest);
        shown.forEach((it, i) => { if (it.group !== g) { g = it.group; kids.push(h('li', { class: 'cmdk-grp', role: 'presentation' }, g)); } kids.push(row(it, i, false)); });
      }
      if (sel >= shown.length) sel = Math.max(0, shown.length - 1);
      if (!shown.length) kids.push(h('li', { class: 'cmdk-none', role: 'presentation' }, h('b', {}, q ? 'Nothing matches \u201C' + q + '\u201D.' : scope ? 'No ' + scope.name.toLowerCase() + ' yet.' : 'Nothing to show.'), h('span', {}, scope ? ' Delete the ' + raw[0] + ' to search everything.' : ' Try a page name such as Insights, ' + '# for tasks only, > for commands only, or clear the search.')));
      list.replaceChildren(...kids);
      input.setAttribute('aria-expanded', shown.length ? 'true' : 'false');
      count.textContent = (scope ? scope.name + ': ' : '') + (shown.length ? shown.length + (shown.length === 1 ? ' result' : ' results') : 'No results');
      mark(true);
    }
    function row(it, i, flat) {
      const tag = flat ? it.group : '';
      return h('li', { class: 'cmdk-it', id: 'cmdk-' + i, role: 'option', 'aria-selected': i === sel ? 'true' : 'false', onclick: () => choose(it), onmousemove: () => { if (sel !== i) { sel = i; mark(); } } },
        GROUP_ICON[it.from || it.group] && window.CullyKit && window.CullyKit.icon ? window.CullyKit.icon(GROUP_ICON[it.from || it.group]) : null, h('span', { title: it.label }, it.label),
        tag && !it.key ? h('span', { class: 'hint tag' }, tag) : null,
        it.key ? h('kbd', { class: 'hint', 'aria-label': 'shortcut ' + it.key }, it.key) : it.hint ? h('span', { class: 'hint' }, it.hint) : null);
    }
    function mark(scroll) {
      for (const el of list.querySelectorAll('.cmdk-it')) el.setAttribute('aria-selected', el.id === 'cmdk-' + sel ? 'true' : 'false');
      const cur = document.getElementById('cmdk-' + sel);
      if (cur) { input.setAttribute('aria-activedescendant', cur.id); if (scroll !== false && cur.scrollIntoView) cur.scrollIntoView({ block: 'nearest' }); } else input.removeAttribute('aria-activedescendant');
    }
    const tabs = trapTab(bg);
    const onKey = (e) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
      else if (e.key === 'ArrowDown') { e.preventDefault(); if (shown.length) { sel = (sel + 1) % shown.length; mark(); } }
      else if (e.key === 'ArrowUp') { e.preventDefault(); if (shown.length) { sel = (sel - 1 + shown.length) % shown.length; mark(); } }
      else if (e.key === 'Enter') { e.preventDefault(); if (shown[sel]) choose(shown[sel]); } // nothing to choose: stay open so the search can be fixed
      else tabs(e);
    };
    open = { bg, restore: document.activeElement, onKey };
    document.addEventListener('keydown', onKey, true);
    input.addEventListener('input', () => { sel = 0; draw(); });
    document.body.append(bg);
    draw(); input.focus();
    recentTasks().then((r) => { if (open && open.bg === bg) { items = items.concat(r); draw(); } });
  }

  function showHelp() {
    if (open) close();
    // the same registry the shortcuts run from (prefs.js), so a key changed in Preferences shows here
    const groups = window.CullyPrefs.helpGroups();
    // Words that cannot be avoided, in one place, so a newcomer has somewhere to look them up.
    const words = [
      ['Coding tool (harness)', 'The program that does the work: Claude Code, Codex or Cursor. Cully starts and watches it.'],
      ['Worktree', 'A second copy of your repository on its own branch, so a task never changes your files until you decide.'],
      ['Handoff', 'A short summary of where a task stands, so you or another agent can carry on from it.'],
      ['Done when', 'How you will know a task is finished, one check per line. Cully compares the work with these lines.'],
      ['Hidden checks', 'Done-when lines the agent is not shown, so it cannot just write code to satisfy them.'],
      ['Keep going until checked', 'After each turn Cully checks the agent ran tests and met your Done when lines, and sends it back if not.'],
      ['Recall and scout', 'Recall brings in what Cully remembers about similar work. Scout searches the web for current practice.'],
      ['Cully MCP', 'The memory server Cully uses to remember sessions across computers. Without it, Cully keeps memory in a local file.'],
    ];
    const dl = h('div', { class: 'kbgroups' }, ...groups.map(([title, rows]) => h('section', {}, h('h3', {}, title), h('dl', {}, ...rows.flatMap(([k, d]) => [h('dt', {}, h('kbd', {}, k)), h('dd', {}, d)])))),
      ...[h('section', {}, h('h3', {}, 'Words used in Cully'), h('dl', {}, ...words.flatMap(([k, d]) => [h('dt', {}, k), h('dd', {}, d)]))),
        h('section', {}, h('h3', {}, 'More help'), h('p', {}, h('a', { href: 'https://docs.cully.net/getting-started-ui', target: '_blank', rel: 'noopener noreferrer' }, 'Getting started with the browser page'), ' (opens the Cully docs in a new tab).'))]);
    const done = h('button', { class: 'btn ghost small', type: 'button', onclick: close }, 'Close');
    const box = h('div', { class: 'kbhelp', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'kbhelp-h' }, h('h2', { id: 'kbhelp-h' }, 'Help: keyboard shortcuts and words'), dl, h('div', { class: 'row end' }, h('label', { class: 'hint', for: 'kb-single' }, h('input', { type: 'checkbox', id: 'kb-single', checked: keysOff() ? null : true, onchange: (e) => setKeys(!e.target.checked) }), ' Single-key shortcuts (g, c, j, k, /, ?, y, n). Always off while you type in a field.'), done));
    const bg = h('div', { class: 'cmdk-bg', onclick: (e) => { if (e.target === bg) close(); } }, box);
    const tabs = trapTab(bg);
    const onKey = (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); } else tabs(e); };
    open = { bg, restore: document.activeElement, onKey };
    document.addEventListener('keydown', onKey, true);
    document.body.append(bg);
    done.focus({ preventScroll: true }); box.scrollTop = 0; // the list is long now: open at the top, not at the Close button
  }

  // g then a letter: go to a page. Off while typing, in a dialog or in the palette; a hint lists the letters while it waits.
  let armed = false, armTimer = 0, hint = null;
  function disarm() { armed = false; clearTimeout(armTimer); if (hint) hint.hidden = true; }
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Shift' || e.key === 'Control' || e.key === 'Meta' || e.key === 'Alt') return;
    if (e.isComposing || e.ctrlKey || e.metaKey || e.altKey || typing(e.target) || open || document.querySelector('.modal-bg')) { disarm(); return; }
    if (armed) {
      const c = chords()[e.key.toLowerCase()];
      disarm();
      if (c) { e.preventDefault(); e.stopPropagation(); location.hash = c[0]; }
      return;
    }
    if (e.key === 'g' && !e.shiftKey && !e.repeat) {
      armed = true;
      if (hint) hint.remove(); // rebuilt each time: a key changed in Preferences shows at once
      { const t = chords();
        hint = h('div', { class: 'chordhint', id: 'chordhint', 'aria-hidden': 'true' }, h('kbd', {}, 'g'), ' then ', ...Object.keys(t).flatMap((k) => [h('kbd', {}, k), ' ' + t[k][1] + '  ']));
        document.body.append(hint); }
      hint.hidden = false;
      armTimer = setTimeout(disarm, 1600);
    }
  }, true);

  document.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && (e.key === 'k' || e.key === 'K')) { e.preventDefault(); showPalette(); return; }
    if (e.key === window.CullyPrefs.keyOf('help') && !e.isComposing && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(e.target) && !open && !document.querySelector('.modal-bg')) { e.preventDefault(); showHelp(); return; }
    // In a task window: c goes to the message box, j and k step through the messages. Off while typing or in a dialog.
    if (!/^#\/task\//.test(location.hash) || e.isComposing || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || typing(e.target) || open || document.querySelector('.modal-bg, .inboxpop')) return; // the inbox popover owns j and k while it is open
    const kNext = window.CullyPrefs.keyOf('next'), kPrev = window.CullyPrefs.keyOf('prev');
    if (e.key === window.CullyPrefs.keyOf('composer')) {
      const ta = document.querySelector('#composer textarea'); if (ta && ta.getClientRects().length) { e.preventDefault(); ta.focus(); }
    } else if (e.key === kNext || e.key === kPrev) {
      const msgs = [...document.querySelectorAll('#feed .msg:not(.pending)')]; if (!msgs.length) return;
      const cur = msgs.findIndex((m) => m === document.activeElement || m.contains(document.activeElement));
      const next = e.key === kNext ? Math.min(msgs.length - 1, cur + 1) : Math.max(0, (cur < 0 ? msgs.length : cur) - 1);
      e.preventDefault(); const m = msgs[next]; m.tabIndex = -1; m.focus({ preventScroll: true }); m.scrollIntoView({ block: 'nearest' });
    }
  });

  // A button on a page can open the help list (the ? key does not work while a text field has focus).
  document.addEventListener('cully-help', () => { if (!open) showHelp(); });
  // A visible entry point next to the status area, so the palette is discoverable.
  const meta = document.querySelector('header.top .meta');
  if (meta && !document.getElementById('cmdkbtn')) {
    const mac = /Mac|iPhone|iPad/.test(navigator.platform || '');
    meta.prepend(h('button', { id: 'cmdkbtn', class: 'cmdk-btn', type: 'button', 'aria-label': 'Open the command palette', 'aria-keyshortcuts': mac ? 'Meta+K' : 'Control+K', title: 'Jump to a page, task or action (' + (mac ? 'Cmd+K' : 'Ctrl+K') + ')', onclick: showPalette }, h('span', {}, 'Search'), h('kbd', { 'aria-hidden': 'true' }, mac ? 'Cmd+K' : 'Ctrl+K')));
  }
})();
