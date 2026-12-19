// Composer superpowers for the new-task box and the in-task message box: @ file mentions, a / command menu,
// prompt history, saved templates, pasted-text chips, a rough size hint and undo for queued tasks.
// app.js calls window.CullyComposer.attach(textarea, options); everything here is built with DOM calls and
// ends up as plain text in the textarea (@path, fenced blocks), so Claude, Codex and Cursor see the same prompt.
(function () {
  'use strict';
  const NS = 'http://www.w3.org/2000/svg';
  const kit = () => window.CullyKit;
  const h = (...a) => kit().h(...a);
  const HIST_MAX = 50; const PASTE_CHARS = 2000; const PASTE_LINES = 40; const LONG_CHARS = 4000;
  const KEY_TPL = 'cully-templates'; const KEY_HIST = 'cully-prompt-history:';

  const BUILTIN = [
    { id: 'b-tests', name: 'Fix failing tests', text: 'Run the tests, find the ones that fail, work out why, and fix the code (not the tests) until they pass. Show me what you changed.' },
    { id: 'b-explain', name: 'Explain this code', text: 'Explain how @{{file}} works: what it is for, how it is structured and what to watch out for when changing it. Do not change any files.' },
    { id: 'b-write', name: 'Write tests for @file', text: 'Write tests for @{{file}} that cover the normal cases, the edge cases and the error paths. Follow the style of the existing tests and run them.' },
    { id: 'b-review', name: 'Review my changes', text: 'Review my uncommitted changes. Point out bugs, missing tests, risky edits and anything unclear, most important first. Do not change any files.' },
    { id: 'b-root', name: 'Find the root cause of this error', text: 'Find the root cause of this error, not just the symptom, and explain it before you change anything:\n\n{{error}}' },
  ];
  const HELP_KEYS = [['@', 'mention a file or folder'], ['/', 'commands'], ['Up / Down', 'earlier prompts, in an empty box'], ['Esc', 'close a menu']];
  const SEND_KEYS = { home: ['Ctrl+Enter', 'start the task'], task: ['Enter', 'send the message (Shift+Enter for a new line)'] };

  // ---------- small helpers ----------
  const store = {
    get(k, d) { try { const v = localStorage.getItem(k); return v ? JSON.parse(v) : d; } catch (_) { return d; } },
    set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (_) { /* storage may be off */ } },
  };
  const templates = () => { const u = store.get(KEY_TPL, []); return Array.isArray(u) ? u.filter((t) => t && typeof t.name === 'string' && typeof t.text === 'string') : []; };
  const uid = () => 't' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
  const lineCount = (s) => s.split('\n').length;
  const vars = (text) => [...new Set([...text.matchAll(/\{\{\s*([A-Za-z_][\w-]*)\s*\}\}/g)].map((m) => m[1]))];
  const fence = (s) => { let n = 3; for (const m of s.matchAll(/`{3,}/g)) n = Math.max(n, m[0].length + 1); return '`'.repeat(n); };
  const svg = (d, cls) => { const s = document.createElementNS(NS, 'svg'); for (const [k, v] of Object.entries({ viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true', class: cls || 'cx-ico' })) s.setAttribute(k, v); const p = document.createElementNS(NS, 'path'); p.setAttribute('d', d); s.append(p); return s; };
  const fileIcon = (dir) => (dir ? kit().icon('folder') : svg('M7 3h7l5 5v13H7zM14 3v5h5'));
  const tokOf = (p) => (/\s/.test(p) ? '@"' + p + '"' : '@' + p); // a path with a space is quoted so it stays one token
  const fire = (ta) => ta.dispatchEvent(new Event('input', { bubbles: true }));
  let seq = 0;

  // fuzzy subsequence, used to rank commands and templates (the file list is ranked by the server)
  function fuzzy(text, q) {
    if (!q) return 1; const t = text.toLowerCase(); const w = q.toLowerCase(); let i = 0; let sc = 0;
    for (const ch of t) { if (ch === w[i]) { sc += 2; i++; if (i === w.length) break; } }
    return i === w.length ? sc + (t.startsWith(w) ? 20 : 0) : 0;
  }

  // ---------- commands ----------
  function commandList(c) {
    const home = c.kind === 'home';
    const out = [];
    if (home) {
      out.push({ id: 'plan', hint: 'Plan only: read the code and propose a plan, change no files', run: () => c.mode('plan') });
      out.push({ id: 'edit', hint: 'Edit: the agent changes files and runs commands', run: () => c.mode('edit') });
      for (const [id, hint] of [['tdd', 'Test-first: write a failing test, then make it pass'], ['debug', 'Debug: find the cause with evidence before fixing'], ['fix', 'Fix: a small, focused fix with a check'], ['factory', 'Factory: spec, build and verify against scenarios you write'], ['bestofn', 'Best of N: run 2 to 4 options and compare them']]) out.push({ id, hint, run: () => c.mode(id) });
      out.push({ id: 'queue', hint: 'Hold this task and start it when a slot is free', run: () => c.arm('queue', 'Will queue for later') });
    } else {
      out.push({ id: 'queue', hint: 'Send this message after the current turn ends', run: () => c.arm('followup', 'Will send after this turn') });
      out.push({ id: 'steer', hint: 'Send this message now, to redirect the task mid-turn', run: () => c.arm('steer', 'Will steer the task now') });
    }
    out.push({ id: 'clear-draft', hint: 'Empty the box (you can undo)', run: () => c.clear() });
    out.push({ id: 'help', hint: 'Show what @, / and the keys do', run: () => c.panel('help') });
    return out;
  }

  // ---------- attach ----------
  function attach(ta, opts) {
    if (!kit() || ta.dataset.cx) return;
    ta.dataset.cx = '1';
    const host = ta.parentNode; host.classList.add('cx-host');
    const id = ++seq;
    const c = { kind: opts.kind || 'home', ta, mentions: [], pastes: [], armed: null, last: '', hist: -1, stash: '', menu: null, panelKind: '' };
    c.repoKey = () => { try { return opts.repo ? (opts.repo() || '') : ''; } catch (_) { return ''; } };

    const chips = h('div', { class: 'cx-chips', hidden: true, role: 'list', 'aria-label': 'Attached to this prompt' });
    const status = h('span', { class: 'visually-hidden', role: 'status', 'aria-live': 'polite', id: 'cx-st-' + id });
    const hint = h('span', { class: 'cx-hint', id: 'cx-hint-' + id });
    const est = h('span', { class: 'cx-est', hidden: true });
    const armChip = h('span', { class: 'cx-arm', hidden: true });
    const btnTpl = h('button', { type: 'button', class: 'cx-btn', 'aria-haspopup': 'dialog', 'aria-expanded': 'false', title: 'Saved prompts with fill-in fields', onclick: () => c.panel('templates') }, kit().icon('pencil'), 'Templates');
    const btnRec = h('button', { type: 'button', class: 'cx-btn', 'aria-haspopup': 'dialog', 'aria-expanded': 'false', title: 'Your recent prompts for this project', onclick: () => c.panel('recent') }, kit().icon('clock'), 'Recent');
    const tools = h('div', { class: 'cx-tools' }, btnTpl, btnRec, armChip, h('span', { class: 'sp' }), est, hint, status);
    ta.before(chips); ta.after(tools);

    // the task box clips its children (rounded corners and the busy sweep), so its menu lives one level up
    const popHost = c.kind === 'home' ? host : (host.parentNode || host); popHost.classList.add('cx-host');
    const pop = h('div', { class: 'cx-pop ' + (c.kind === 'home' ? 'down' : 'up'), hidden: true });
    popHost.append(pop);
    ta.setAttribute('role', 'combobox'); ta.setAttribute('aria-autocomplete', 'list'); ta.setAttribute('aria-expanded', 'false'); ta.setAttribute('aria-haspopup', 'listbox');

    const say = (m) => { status.textContent = m; };
    const histKey = () => KEY_HIST + c.repoKey();
    const history = () => { const l = store.get(histKey(), []); return Array.isArray(l) ? l.filter((x) => typeof x === 'string') : []; };
    const remember = (text) => { const t = text.trim(); if (!t) return; const l = history().filter((x) => x !== t); l.unshift(t); store.set(histKey(), l.slice(0, HIST_MAX)); };
    const setValue = (v) => { ta.value = v; c.quiet = true; try { fire(ta); } finally { c.quiet = false; } };
    const total = () => ta.value.length + c.pastes.reduce((n, p) => n + p.text.length, 0);

    // ----- chips: mentions follow the text, pasted blocks sit beside it -----
    const drawChips = () => {
      const kids = [];
      for (const m of c.mentions) {
        kids.push(h('span', { class: 'cx-chip', role: 'listitem' }, fileIcon(m.dir), h('span', { class: 'cx-chip-t', title: m.path }, m.path),
          h('button', { type: 'button', class: 'cx-x', 'aria-label': 'Remove mention ' + m.path, title: 'Remove', onclick: () => { removeMention(m); ta.focus(); } }, kit().icon('x'))));
      }
      c.pastes.forEach((p, i) => {
        const body = p.open ? h('pre', { class: 'cx-paste-pre', tabindex: '0', 'aria-label': 'Pasted text' }, p.text) : null;
        kids.push(h('span', { class: 'cx-chip paste' + (p.open ? ' open' : ''), role: 'listitem' }, svg('M8 4h8v3H8zM6 6h12v15H6z'),
          h('span', { class: 'cx-chip-t' }, 'Pasted text, ' + p.lines + (p.lines === 1 ? ' line' : ' lines')),
          h('button', { type: 'button', class: 'cx-link', 'aria-expanded': String(!!p.open), onclick: () => { p.open = !p.open; drawChips(); } }, p.open ? 'Collapse' : 'Expand'),
          h('button', { type: 'button', class: 'cx-x', 'aria-label': 'Remove pasted text, ' + p.lines + ' lines', title: 'Remove', onclick: () => { c.pastes.splice(i, 1); drawChips(); paint(); ta.focus(); } }, kit().icon('x')), body));
      });
      chips.replaceChildren(...kids); chips.hidden = !kids.length;
    };
    const syncMentions = () => { const keep = c.mentions.filter((m) => ta.value.includes(tokOf(m.path))); if (keep.length !== c.mentions.length) { c.mentions = keep; drawChips(); } };
    const removeMention = (m) => {
      c.mentions = c.mentions.filter((x) => x !== m);
      const tok = tokOf(m.path); const i = ta.value.indexOf(tok);
      if (i >= 0) { const after = ta.value.slice(i + tok.length).replace(/^ /, ''); setValue(ta.value.slice(0, i) + after); }
      drawChips();
    };

    // ----- hint line, size estimate, and why Start is off -----
    const sendBtn = () => opts.sendBtn || null;
    const paint = () => {
      const empty = !ta.value.trim() && !c.pastes.length;
      hint.textContent = c.kind === 'home' ? (empty ? 'Describe the task first' : 'Ctrl+Enter to start') : (empty ? 'Write a message first' : '');
      hint.classList.toggle('need', empty);
      const b = sendBtn(); c.empty = empty;
      if (b) { const why = c.kind === 'home' ? 'Describe the task first' : 'Write a message first'; if (empty) { b.setAttribute('aria-describedby', hint.id); if (b.getAttribute('title') !== why) b.setAttribute('title', why); } else { b.removeAttribute('aria-describedby'); if (b.getAttribute('title') === why) b.setAttribute('title', b.dataset.cxTitle || ''); } if (c.kind === 'home') b.setAttribute('aria-disabled', String(empty)); b.classList.toggle('cx-off', empty && c.kind === 'home'); }
      const n = total(); est.hidden = n < LONG_CHARS;
      if (!est.hidden) est.textContent = 'About ' + (n / 4 >= 1000 ? (n / 4000).toFixed(1) + 'k' : Math.round(n / 4)) + ' tokens (rough guess)';
      armChip.hidden = !c.armed;
      if (c.armed) armChip.replaceChildren(c.armed.label, h('button', { type: 'button', class: 'cx-x', 'aria-label': 'Cancel: ' + c.armed.label, title: 'Cancel', onclick: () => { c.armed = null; paint(); ta.focus(); } }, kit().icon('x')));
    };
    if (opts.sendBtn) {
      // app.js rewrites the Send button's title as the task changes; keep the reason while the box is empty and remember its own text for later
      const b = opts.sendBtn; const why = c.kind === 'home' ? 'Describe the task first' : 'Write a message first';
      b.dataset.cxTitle = b.getAttribute('title') || '';
      new MutationObserver(() => { const t = b.getAttribute('title'); if (t === why) return; b.dataset.cxTitle = t || ''; if (c.empty) b.setAttribute('title', why); }).observe(b, { attributes: true, attributeFilter: ['title'] });
    }

    // ----- the menu: one listbox for @ and /, driven from the textarea (aria-activedescendant) -----
    const place = () => {
      const w = Math.min(560, popHost.clientWidth - 16);
      const dx = host === popHost ? 0 : host.offsetLeft; const dy = host === popHost ? 0 : host.offsetTop;
      pop.style.setProperty('--cx-w', w + 'px'); pop.style.setProperty('--cx-l', Math.max(0, dx + ta.offsetLeft) + 'px');
      if (c.kind === 'home') pop.style.setProperty('--cx-t', (tools.offsetTop + tools.offsetHeight + 6) + 'px');
      else pop.style.setProperty('--cx-b', (popHost.clientHeight - dy - ta.offsetTop + 6) + 'px');
      // keep the menu inside the window: below the box it may not run past the bottom edge, above the follow-up box it may not run past the top
      pop.style.maxHeight = '';
      const pr = pop.getBoundingClientRect();
      const room = c.kind === 'home' ? window.innerHeight - pr.top - 12 : pr.bottom - 12;
      if (pr.height > room) pop.style.maxHeight = Math.max(140, room) + 'px';
    };
    const closeMenu = (keepText) => {
      if (c.menu) { c.menu = null; if (!keepText) c.dismissed = ta.value; }
      if (c.panelKind) return;
      pop.hidden = true; pop.replaceChildren(); ta.setAttribute('aria-expanded', 'false'); ta.removeAttribute('aria-controls'); ta.removeAttribute('aria-activedescendant');
    };
    const drawMenu = () => {
      const m = c.menu; if (!m) return;
      const list = h('div', { class: 'cx-list', role: 'listbox', id: 'cx-lb-' + id, 'aria-label': m.type === 'file' ? 'Files and folders' : 'Commands' });
      m.items.forEach((it, i) => {
        const on = i === m.i;
        const row = it.agent
          ? h('div', { class: 'cx-opt' + (on ? ' on' : ''), role: 'option', id: 'cx-o-' + id + '-' + i, 'aria-selected': String(on) }, kit().agentBadge(it.name), h('span', { class: 'cx-cmd' }, '@' + it.name), h('span', { class: 'cx-opt-p' }, 'Ask this agent. ' + (it.role || '')))
          : m.type === 'file'
          ? h('div', { class: 'cx-opt' + (on ? ' on' : ''), role: 'option', id: 'cx-o-' + id + '-' + i, 'aria-selected': String(on) }, fileIcon(it.dir), h('span', { class: 'cx-opt-n' }, it.path.replace(/\/$/, '').split('/').pop() + (it.dir ? '/' : '')), h('span', { class: 'cx-opt-p' }, it.path.includes('/') ? it.path.replace(/[^/]*\/?$/, '') : ''))
          : h('div', { class: 'cx-opt' + (on ? ' on' : ''), role: 'option', id: 'cx-o-' + id + '-' + i, 'aria-selected': String(on) }, h('span', { class: 'cx-cmd' }, it.ext ? it.name : '/' + it.id), h('span', { class: 'cx-opt-p' }, it.hint));
        row.addEventListener('mousedown', (e) => { e.preventDefault(); m.i = i; accept(); });
        list.append(row);
      });
      const foot = h('div', { class: 'cx-foot' }, h('kbd', {}, 'Up'), h('kbd', {}, 'Down'), ' move ', h('kbd', {}, 'Enter'), ' or ', h('kbd', {}, 'Tab'), ' choose ', h('kbd', {}, 'Esc'), ' close');
      // what the agent cannot do with these commands (for example terminal-only built-ins), said in the menu instead of left to a silent no-op
      const e = m.type === 'cmd' ? extCache.get(harnessId() + '|' + c.repoKey()) : null;
      const note = e && e.note ? h('div', { class: 'cx-note' }, e.note) : null;
      pop.replaceChildren(m.items.length ? list : h('div', { class: 'cx-empty' }, m.msg || 'Nothing matches'), ...(note ? [note] : []), foot);
      pop.hidden = false; place();
      ta.setAttribute('aria-expanded', String(!!m.items.length)); ta.setAttribute('aria-controls', list.id);
      if (m.items.length) { ta.setAttribute('aria-activedescendant', 'cx-o-' + id + '-' + m.i); const cur = list.children[m.i]; if (cur && cur.scrollIntoView) cur.scrollIntoView({ block: 'nearest' }); } else ta.removeAttribute('aria-activedescendant');
    };
    // Your agents, offered first when the message starts with @ in a task: "@reviewer is this safe?" asks that agent, in this task's chat.
    const agentItems = async (q) => {
      try { const list = await kit().api('/api/identities'); const lq = q.toLowerCase();
        return list.filter((x) => x.approved !== false && !x.archived && x.name.toLowerCase().includes(lq)).slice(0, 6).map((x) => ({ agent: true, name: x.name, role: x.role })); } catch (_) { return []; }
    };
    // The agent's own slash commands and skills (yours and the project's), fetched once per agent and folder.
    const extCache = new Map();
    const harnessId = () => { try { return opts.harness ? (opts.harness() || '') : ''; } catch (_) { return ''; } };
    const extItems = () => {
      const agent = harnessId(); if (!agent) return [];
      const key = agent + '|' + c.repoKey(); let e = extCache.get(key);
      if (!e) {
        e = { items: [], note: '', done: false };
        extCache.set(key, e);
        kit().api('/api/harness/commands?agent=' + encodeURIComponent(agent) + '&repo=' + encodeURIComponent(c.repoKey())).then((r) => {
          e.items = (r.items || []).map((x) => ({ ext: true, id: x.name.replace(/^\//, ''), name: x.name, insert: x.insert, kind: x.kind, scope: x.scope, hint: x.description || (x.kind === 'mcp' ? 'MCP prompt' : x.kind === 'skill' ? 'Skill' : 'Command') + (x.scope === 'project' ? ' in this project' : '') }));
          e.note = r.note || ''; e.done = true;
          if (c.menu && c.menu.type === 'cmd') detect(true);
        }).catch(() => { extCache.delete(key); /* try again next time the menu opens */ });
      }
      return e.items;
    };
    let fetchTimer = 0; let fetchCtl = null;
    const loadFiles = (q, from, to) => {
      clearTimeout(fetchTimer);
      fetchTimer = setTimeout(async () => {
        if (fetchCtl) fetchCtl.abort(); fetchCtl = new AbortController();
        const repo = c.repoKey();
        try {
          const r = await kit().api('/api/files?repo=' + encodeURIComponent(repo) + '&q=' + encodeURIComponent(q), { signal: fetchCtl.signal });
          if (!c.menu || c.menu.type !== 'file' || c.menu.q !== q) return;
          c.menu.items = (from === 0 && c.kind === 'task' ? await agentItems(q) : []).concat(r.files || []); c.menu.i = 0; c.menu.loading = false; c.menu.msg = q ? 'No file or folder matches "' + q + '"' : 'This project has no files yet';
          drawMenu(); say(c.menu.items.length ? c.menu.items.length + ' matches. Use the arrow keys.' : 'No matches');
        } catch (e) { if (e && e.name === 'AbortError') return; if (c.menu) { c.menu.items = []; c.menu.loading = false; c.menu.msg = 'Could not list files: ' + (e.message || 'error'); drawMenu(); } }
      }, 70);
    };
    const detect = (force) => { force = force === true;
      if (c.panelKind) return;
      if (!force && c.dismissed !== undefined && c.dismissed === ta.value) return;
      c.dismissed = undefined;
      const caret = ta.selectionStart; const before = ta.value.slice(0, caret);
      const sl = /^\/([\w-]*)$/.exec(before);
      if (sl) {
        const q = sl[1]; const own = commandList(c); const mine = new Set(own.map((x) => x.id));
        // a name both Cully and the agent offer is listed twice and each row says whose it is, so /debug is never ambiguous
        const ext = extItems().map((x) => (mine.has(x.id) ? { ...x, hint: 'Agent command, inserted as text. ' + x.hint } : x));
        const items = own.map((x) => (ext.some((y) => y.id === x.id) ? { ...x, hint: 'Cully: ' + x.hint } : x)).concat(ext).map((x) => ({ x, s: fuzzy(x.id, q) })).filter((e) => e.s).sort((a, b) => b.s - a.s).map((e) => e.x);
        if (!items.length) { closeMenu(true); return; }
        c.menu = { type: 'cmd', items, i: 0, q, from: 0, to: caret }; drawMenu(); return;
      }
      const mm = /(^|\s)@([^\s@]*)$/.exec(before);
      if (mm) {
        const q = mm[2]; const from = caret - q.length - 1;
        const same = c.menu && c.menu.type === 'file';
        c.menu = { type: 'file', items: same ? c.menu.items : [], i: 0, q, from, to: caret, msg: 'Looking for files', loading: true };
        drawMenu(); loadFiles(q, from, caret); return;
      }
      if (c.menu) closeMenu(true);
    };
    const accept = () => {
      const m = c.menu; if (!m || !m.items.length) return false;
      const it = m.items[m.i];
      if (it.agent) {
        const tok = '@' + it.name + ' ';
        ta.value = ta.value.slice(0, m.from) + tok + ta.value.slice(m.to); const pos = m.from + tok.length; ta.setSelectionRange(pos, pos);
        c.menu = null; closeMenu(true); fire(ta); say('Asking ' + it.name);
      } else if (m.type === 'file') {
        const path = it.path; const v = ta.value;
        const tok = tokOf(path) + ' ';
        ta.value = v.slice(0, m.from) + tok + v.slice(m.to);
        const pos = m.from + tok.length; ta.setSelectionRange(pos, pos);
        if (!c.mentions.some((x) => x.path === path)) c.mentions.push({ path, dir: !!it.dir });
        c.menu = null; closeMenu(true); drawChips(); fire(ta); say('Mentioned ' + path);
      } else if (it.ext) {
        const tok = it.insert.endsWith(' ') ? it.insert : it.insert + ' ';
        ta.value = tok + ta.value.slice(m.to).replace(/^[ \t]+/, ''); const pos = tok.length; ta.setSelectionRange(pos, pos);
        c.menu = null; closeMenu(true); fire(ta); say('Inserted ' + it.name);
      } else {
        const rest = ta.value.slice(m.to).replace(/^[ \t]+/, '');
        c.menu = null; closeMenu(true);
        ta.value = rest; ta.setSelectionRange(0, 0); fire(ta);
        it.run();
      }
      return true;
    };

    // ----- panels: recent prompts, templates, help (focus moves inside; Esc returns to the button) -----
    let panelOpener = null;
    const closePanel = (back) => {
      if (!c.panelKind) return;
      c.panelKind = ''; pop.hidden = true; pop.replaceChildren(); pop.removeAttribute('role'); pop.removeAttribute('aria-label');
      btnTpl.setAttribute('aria-expanded', 'false'); btnRec.setAttribute('aria-expanded', 'false');
      if (back !== false) (panelOpener && document.contains(panelOpener) ? panelOpener : ta).focus();
    };
    const insertText = (text) => { const v = ta.value; setValue(v.trim() ? v.replace(/\s*$/, '') + '\n' + text : text); ta.focus(); const e = ta.value.length; ta.setSelectionRange(e, e); };
    const panelHead = (title) => h('div', { class: 'cx-ph' }, h('b', {}, title), h('button', { type: 'button', class: 'cx-x', 'aria-label': 'Close', title: 'Close (Esc)', onclick: () => closePanel() }, kit().icon('x')));
    const useTemplate = (t) => {
      const vs = vars(t.text);
      const apply = (map) => { const out = t.text.replace(/\{\{\s*([A-Za-z_][\w-]*)\s*\}\}/g, (_, k) => map[k] || ''); closePanel(false); insertText(out); say('Inserted template ' + t.name); };
      if (!vs.length) { apply({}); return; }
      const inputs = {};
      const dl = h('datalist', { id: 'cx-dl-' + id });
      const rows = vs.map((k) => {
        const inp = h('input', { type: 'text', class: 'cx-in', id: 'cx-v-' + id + '-' + k, autocomplete: 'off', placeholder: k === 'file' ? 'path, for example src/main.go' : '' });
        if (k === 'file') { inp.setAttribute('list', dl.id); let tm = 0; inp.addEventListener('input', () => { clearTimeout(tm); tm = setTimeout(async () => { try { const r = await kit().api('/api/files?repo=' + encodeURIComponent(c.repoKey()) + '&q=' + encodeURIComponent(inp.value)); dl.replaceChildren(...(r.files || []).filter((f) => !f.dir).slice(0, 12).map((f) => h('option', { value: f.path }))); } catch (_) { /* optional */ } }, 120); }); }
        inputs[k] = inp;
        return h('label', { class: 'cx-field', for: inp.id }, h('span', {}, k), inp);
      });
      const go = () => apply(Object.fromEntries(Object.entries(inputs).map(([k, i]) => [k, i.value.trim()])));
      const form = h('form', { class: 'cx-vars' }, h('p', { class: 'faint small' }, 'Fill in the blanks for "' + t.name + '"'), ...rows, dl,
        h('div', { class: 'cx-row' }, h('button', { type: 'submit', class: 'btn small' }, 'Insert'), h('button', { type: 'button', class: 'btn ghost small', onclick: () => c.panel('templates') }, 'Back')));
      form.addEventListener('submit', (e) => { e.preventDefault(); go(); });
      pop.replaceChildren(panelHead('Fill in ' + t.name), form); place(); const first = form.querySelector('input'); if (first) first.focus();
    };
    const drawTemplates = () => {
      const user = templates(); const all = [...BUILTIN.map((t) => ({ ...t, builtin: true })), ...user];
      const items = all.map((t) => {
        const use = h('button', { type: 'button', class: 'cx-use', onclick: () => useTemplate(t), title: t.text }, h('b', {}, t.name), h('span', { class: 'cx-opt-p' }, t.text.replace(/\s+/g, ' ').slice(0, 90)));
        if (t.builtin) return h('li', { class: 'cx-li' }, use, h('span', { class: 'cx-tag' }, 'Built in'));
        return h('li', { class: 'cx-li' }, use,
          h('button', { type: 'button', class: 'cx-link', 'aria-label': 'Rename ' + t.name, onclick: () => rename(t) }, 'Rename'),
          h('button', { type: 'button', class: 'cx-link danger', 'aria-label': 'Delete ' + t.name, onclick: () => { const before = templates(); store.set(KEY_TPL, before.filter((x) => x.id !== t.id)); drawTemplates(); say('Deleted ' + t.name); kit().toastAction('Deleted template "' + t.name + '".', 'Undo', () => { store.set(KEY_TPL, before); if (c.panelKind === 'templates') drawTemplates(); }); } }, 'Delete'));
      });
      const canSave = !!ta.value.trim();
      pop.replaceChildren(panelHead('Templates'), h('ul', { class: 'cx-ul' }, ...items),
        h('div', { class: 'cx-row' }, h('button', { type: 'button', class: 'btn ghost small', disabled: !canSave, title: canSave ? 'Keep the text in the box as a template' : 'Write a prompt first', onclick: () => saveAs(drawTemplates) }, 'Save this prompt as a template'),
          h('span', { class: 'faint small' }, 'Use {{name}} in a template to ask for a value.')));
      place();
    };
    const rename = (t) => {
      const inp = h('input', { type: 'text', class: 'cx-in', value: t.name, 'aria-label': 'New name for ' + t.name });
      const done = () => { const v = inp.value.trim(); if (v) store.set(KEY_TPL, templates().map((x) => (x.id === t.id ? { ...x, name: v.slice(0, 60) } : x))); drawTemplates(); };
      const f = h('form', { class: 'cx-vars' }, h('label', { class: 'cx-field' }, h('span', {}, 'Name'), inp), h('div', { class: 'cx-row' }, h('button', { type: 'submit', class: 'btn small' }, 'Rename'), h('button', { type: 'button', class: 'btn ghost small', onclick: drawTemplates }, 'Cancel')));
      f.addEventListener('submit', (e) => { e.preventDefault(); done(); });
      pop.replaceChildren(panelHead('Rename template'), f); inp.focus(); inp.select();
    };
    const saveAs = (back, text) => {
      const body = text || ta.value.trim(); if (!body) return;
      const inp = h('input', { type: 'text', class: 'cx-in', maxlength: '60', 'aria-label': 'Template name', value: body.split('\n')[0].slice(0, 40) });
      const f = h('form', { class: 'cx-vars' }, h('label', { class: 'cx-field' }, h('span', {}, 'Name'), inp), h('p', { class: 'faint small' }, 'Stored in this browser only. Write {{name}} where a value should be asked for.'),
        h('div', { class: 'cx-row' }, h('button', { type: 'submit', class: 'btn small' }, 'Save template'), h('button', { type: 'button', class: 'btn ghost small', onclick: back }, 'Cancel')));
      f.addEventListener('submit', (e) => { e.preventDefault(); const n = inp.value.trim(); if (!n) { inp.focus(); return; } store.set(KEY_TPL, [...templates(), { id: uid(), name: n, text: body }].slice(-40)); kit().toast('Saved template "' + n + '"'); back(); });
      pop.replaceChildren(panelHead('Save as template'), f); place(); inp.focus(); inp.select();
    };
    const drawRecent = () => {
      const l = history();
      const rows = l.map((t) => h('li', { class: 'cx-li' }, h('button', { type: 'button', class: 'cx-use', title: t, onclick: () => { closePanel(false); insertText(t); } }, h('span', { class: 'cx-recent' }, t.replace(/\s+/g, ' ').slice(0, 140)), h('span', { class: 'cx-opt-p' }, lineCount(t) > 1 ? lineCount(t) + ' lines' : ''))));
      pop.replaceChildren(panelHead('Recent prompts'), l.length ? h('ul', { class: 'cx-ul' }, ...rows) : h('p', { class: 'cx-empty' }, 'Nothing yet. Prompts you send for this project are kept here, in this browser.'),
        h('div', { class: 'cx-row' }, h('button', { type: 'button', class: 'btn ghost small', disabled: !l.length, onclick: () => saveAs(drawRecent, l[0]) }, 'Save the latest as a template'),
          h('button', { type: 'button', class: 'btn ghost small', disabled: !l.length, onclick: () => { const before = history(); store.set(histKey(), []); drawRecent(); kit().toastAction('Cleared recent prompts.', 'Undo', () => { store.set(histKey(), before); if (c.panelKind === 'recent') drawRecent(); }); } }, 'Clear history')));
      place();
    };
    const drawHelp = () => {
      pop.replaceChildren(panelHead('Composer help'), h('ul', { class: 'cx-ul' }, ...[...HELP_KEYS.slice(0, 3), SEND_KEYS[c.kind] || SEND_KEYS.home, HELP_KEYS[3]].map(([k, v]) => h('li', { class: 'cx-li' }, h('kbd', {}, k), h('span', {}, v)))),
        h('p', { class: 'cx-empty' }, 'Type / for commands: ' + commandList(c).map((x) => '/' + x.id).join(', ') + '.'), h('p', { class: 'cx-empty' }, 'Mentions are written into the prompt as plain @path text, so every agent reads them the same way.'));
      place();
    };
    c.panel = (kind) => {
      closeMenu(true); c.menu = null;
      if (c.panelKind === kind && !pop.querySelector('.cx-vars')) { closePanel(); return; }
      if (!c.panelKind) panelOpener = document.activeElement;
      c.panelKind = kind; pop.hidden = false;
      pop.setAttribute('role', 'dialog'); pop.setAttribute('aria-label', { recent: 'Recent prompts', templates: 'Templates', help: 'Composer help' }[kind]);
      btnTpl.setAttribute('aria-expanded', String(kind === 'templates')); btnRec.setAttribute('aria-expanded', String(kind === 'recent'));
      ({ recent: drawRecent, templates: drawTemplates, help: drawHelp })[kind]();
      const first = pop.querySelector('.cx-use, button:not(.cx-x)'); if (first && !pop.querySelector('input')) first.focus(); else { const x = pop.querySelector('input'); if (x) x.focus(); }
    };
    // Esc closes an open panel wherever focus is (a button that was just used may be gone from the page)
    // These document listeners go when the composer leaves the page (a new composer is built on every route change, so they piled up, each keeping its whole detached composer alive).
    let seen = false; const born = Date.now();
    const gone = () => { if (ta.isConnected) { seen = true; return false; } if (!seen && Date.now() - born < 3000) return false; document.removeEventListener('keydown', onEsc, true); document.removeEventListener('mousedown', onDown); window.removeEventListener('hashchange', onHash); return true; };
    const onHash = () => { setTimeout(gone, 300); };
    const onEsc = (e) => { if (gone()) return; if (e.key === 'Escape' && c.panelKind) { e.preventDefault(); e.stopPropagation(); closePanel(); } };
    const onDown = (e) => { if (gone()) return; if (c.panelKind && !pop.contains(e.target) && !tools.contains(e.target)) closePanel(false); if (c.menu && !pop.contains(e.target) && e.target !== ta) closeMenu(false); };
    document.addEventListener('keydown', onEsc, true); document.addEventListener('mousedown', onDown); window.addEventListener('hashchange', onHash);

    // ----- command effects -----
    c.mode = (v) => { if (opts.setMode && opts.setMode(v)) kit().toast('Mode: ' + v); else kit().toast('That mode is not available here', true); };
    c.arm = (mode, label) => { c.armed = { mode, label }; paint(); say(label); };
    c.clear = () => {
      const was = { text: ta.value, mentions: c.mentions.slice(), pastes: c.pastes.slice() };
      c.mentions = []; c.pastes = []; setValue(''); drawChips(); paint();
      kit().toastAction('Draft cleared.', 'Undo', () => { c.mentions = was.mentions; c.pastes = was.pastes; setValue(was.text); drawChips(); paint(); ta.focus(); });
    };

    // ----- keys: a capture listener on the host runs before the app's own Enter handling -----
    host.addEventListener('keydown', (e) => {
      if (e.target !== ta || e.isComposing || e.keyCode === 229) return;
      const m = c.menu;
      if (m && m.items.length) {
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); e.stopPropagation(); m.i = (m.i + (e.key === 'ArrowDown' ? 1 : m.items.length - 1)) % m.items.length; drawMenu(); return; }
        if (e.key === 'Enter' || e.key === 'Tab') { if (e.shiftKey || e.ctrlKey || e.metaKey) return; e.preventDefault(); e.stopPropagation(); accept(); return; }
      }
      // while the file list is still loading, Enter must not send a half-typed @mention
      if (m && m.loading && !m.items.length && (e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey && !e.ctrlKey && !e.metaKey) { e.preventDefault(); e.stopPropagation(); say('Still looking for files'); return; }
      if (m && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeMenu(false); return; }
      if (e.key === 'Escape' && c.panelKind) { closePanel(); return; }
      if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
      // Up and Down walk through earlier prompts while the box is empty (or still shows the one you recalled)
      if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        const l = history(); const showing = c.hist >= 0 && ta.value === l[c.hist];
        if (!l.length || !(ta.value === '' || showing)) return;
        if (e.key === 'ArrowUp') { if (c.hist + 1 >= l.length) { e.preventDefault(); return; } c.hist++; }
        else { if (c.hist < 0) return; c.hist--; }
        e.preventDefault(); e.stopPropagation();
        setValue(c.hist >= 0 ? l[c.hist] : ''); const end = ta.value.length; ta.setSelectionRange(end, end);
        say(c.hist >= 0 ? 'Earlier prompt ' + (c.hist + 1) + ' of ' + l.length : 'Empty box');
      }
    }, true);
    ta.addEventListener('input', () => { if (!c.quiet) c.hist = -1; syncMentions(); paint(); detect(); });
    ta.addEventListener('click', () => detect());
    ta.addEventListener('keyup', (e) => { if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'Home' || e.key === 'End') detect(); });
    ta.addEventListener('blur', () => { setTimeout(() => { if (c.menu && document.activeElement !== ta) closeMenu(true); }, 120); });

    // ----- pasted text becomes a chip and is sent as a fenced block -----
    ta.addEventListener('paste', (e) => {
      const cd = e.clipboardData; if (!cd) return;
      const t = cd.getData('text'); if (!t) return;
      const lines = lineCount(t.replace(/\n$/, ''));
      if (t.length <= PASTE_CHARS && lines <= PASTE_LINES) return;
      e.preventDefault(); e.stopImmediatePropagation();
      c.pastes.push({ text: t.replace(/\n$/, ''), lines, open: false }); drawChips(); paint(); say('Pasted text kept as an attachment, ' + lines + ' lines');
    });

    c.merge = () => {
      if (!c.pastes.length) return;
      const blocks = c.pastes.map((p) => { const f = fence(p.text); return 'Pasted text (' + p.lines + ' lines):\n' + f + '\n' + p.text + '\n' + f; });
      ta.value = (ta.value.trim() ? ta.value.replace(/\s*$/, '') + '\n\n' : '') + blocks.join('\n\n') + '\n';
      c.pastes = []; drawChips();
    };
    c.take = (mode) => {
      c.merge(); c.last = ta.value;
      if (!ta.value.trim()) return mode;
      remember(ta.value); c.hist = -1;
      const a = c.armed; c.armed = null; c.mentions = []; drawChips(); setTimeout(paint, 0);
      return a && a.mode && opts.busy && opts.busy() && c.kind === 'task' ? a.mode : mode;
    };
    c.ctl = { take: c.take, last: () => c.last };
    ta.__cx = c;

    if (c.kind === 'home') {
      const form = ta.form || host;
      // a queued start: /queue turns Start into Queue for later, and pasted text joins the prompt first
      form.addEventListener('submit', (e) => {
        c.merge(); c.last = ta.value;
        if (ta.value.trim()) remember(ta.value);
        if (c.armed && c.armed.mode === 'queue' && opts.queue) { e.preventDefault(); e.stopImmediatePropagation(); c.armed = null; paint(); opts.queue(); }
      }, true);
      if (opts.queueBtn) opts.queueBtn.addEventListener('click', () => { c.merge(); c.last = ta.value; if (ta.value.trim()) remember(ta.value); }, true);
    }
    drawChips(); paint();
  }

  // ---------- undo for a task put in the queue (a started task has no clean undo: it already owns a branch and a worktree) ----------
  async function queued(res) {
    const k = kit(); const ta = document.getElementById('prompt'); const c = ta && ta.__cx;
    const text = c ? c.last : '';
    const msg = 'Queued. It starts when a slot is free.';
    if (!res || !res.id) { k.toast(msg); return; }
    let still = false;
    try { const q = await k.api('/api/queue'); still = (q || []).some((x) => x.id === res.id); } catch (_) { /* no undo then */ }
    if (!still) { k.toast('Started right away: a free slot took it. Stop it from its task page if you did not mean to.'); return; }
    k.toastAction(msg, 'Undo', async () => {
      try { await k.api('/api/queue/' + encodeURIComponent(res.id), { method: 'DELETE' }); } catch (e) { k.toast('Too late to undo: ' + e.message, true); return; }
      k.toast('Queue entry removed. Your prompt is back in the box.');
      location.hash = '#/new';
      let tries = 0;
      const put = () => { const t = document.getElementById('prompt'); if (t && !t.value) { t.value = text; fire(t); t.focus(); } else if (!t && tries++ < 20) setTimeout(put, 100); };
      setTimeout(put, 150);
    });
  }

  window.CullyComposer = {
    attach,
    queued,
    take(ta, mode) { return ta.__cx ? ta.__cx.take(mode) : mode; },
  };
})();
