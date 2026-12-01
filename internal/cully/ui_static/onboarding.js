// First-run help, never in the way:
//  - a checklist card on Home (collapsible, dismissible, remembers both) whose items tick from what is really true on this machine:
//    a coding tool is installed, a task exists, a recipe was used, a changes list was opened, the Cully MCP is connected;
//  - "Show me around": a five-step spotlight tour that starts only when you click it (or choose it in the palette or About dialog).
// Research basis: NN/g finds tours and deck-of-cards tutorials do not improve task performance, so nothing here is automatic and the
// tour is short, skippable and optional; a checklist shows progress from real state and does not teach by interrupting.
// Built with DOM calls only.
(function () {
  'use strict';
  const NS = 'http://www.w3.org/2000/svg';
  const K = { dismissed: 'cully:ob:dismissed', collapsed: 'cully:ob:collapsed', reviewed: 'cully:ob:reviewed', toured: 'cully:ob:toured' };
  const get = (k) => { try { return localStorage.getItem(k); } catch (_) { return null; } };
  const put = (k, v) => { try { if (v == null) localStorage.removeItem(k); else localStorage.setItem(k, v); } catch (_) { /* storage blocked */ } };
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
  function svg(d, cls) {
    const s = document.createElementNS(NS, 'svg'); s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('aria-hidden', 'true'); s.setAttribute('class', cls || 'ob-i');
    const p = document.createElementNS(NS, 'path'); p.setAttribute('d', d); s.append(p); return s;
  }
  const kit = () => window.CullyKit || {};

  // ---------- real state ----------
  let state = null, fetching = false;
  const list = (x, key) => (Array.isArray(x) ? x : x && Array.isArray(x[key]) ? x[key] : []);
  async function load() {
    if (fetching || !kit().api) return state;
    fetching = true;
    const api = kit().api;
    try {
      const [hs, ag, tk, mcp] = await Promise.all([api('/api/harness/available').catch(() => null), api('/api/agents').catch(() => null), api('/api/tasks').catch(() => null), api('/api/mcp').catch(() => null)]);
      const agents = list(ag, 'agents'), tasks = list(tk, 'tasks');
      const installed = list(hs, 'harnesses').filter((x) => x && x.installed);
      const withFiles = agents.filter((a) => a.files && a.files.length).sort((a, b) => new Date(b.updated || b.created) - new Date(a.updated || a.created))[0];
      state = {
        tool: installed.length ? { done: true, note: installed.map((x) => x.name).join(', ') + (installed.length === 1 ? ' is installed.' : ' are installed.') } : { done: false },
        task: { done: agents.length > 0 || tasks.length > 0 },
        recipe: { done: agents.some((a) => a.recipe) || tasks.some((t) => t && t.recipe) },
        review: { done: get(K.reviewed) === '1', target: withFiles ? '#/task/' + withFiles.id : '' },
        memory: { done: list(mcp, 'agents').some((m) => m && m.state === 'connected') },
      };
    } finally { fetching = false; }
    return state;
  }
  // "Review changes" ticks when a list of changed files has really been opened in a task
  function watchReview() {
    const main = document.getElementById('view-agents'); if (!main) return;
    new MutationObserver(() => {
      if (get(K.reviewed) === '1' || !/^#\/task\//.test(location.hash)) return;
      if (document.querySelector('#sidebody details.file')) { put(K.reviewed, '1'); if (state) state.review.done = true; draw(); }
    }).observe(main, { childList: true, subtree: true });
  }

  // ---------- the checklist card ----------
  const ITEMS = [
    { id: 'tool', title: 'Connect a tool', hint: 'Cully runs tasks with Claude Code, Codex or Cursor. Make sure one is installed.', action: () => h('a', { class: 'btn ghost small', href: '#/setup' }, 'Open Setup') },
    { id: 'task', title: 'Run your first task', hint: 'Describe a change in the box above and press Start. It works on its own branch.', action: () => h('button', { type: 'button', class: 'btn ghost small', onclick: () => { const t = document.getElementById('prompt'); if (t) { t.scrollIntoView({ block: 'center' }); t.focus(); } } }, 'Describe a task') },
    { id: 'recipe', title: 'Try a recipe', hint: 'Recipes such as Test-first or Debug shape how the agent works. Pick one under How should it work.', action: () => h('button', { type: 'button', class: 'btn ghost small', onclick: () => { const b = document.querySelector('.howseg button, .howseg [role="radio"], .howseg [role="combobox"]'); if (b) { b.scrollIntoView({ block: 'center' }); b.focus(); } } }, 'Show the options') },
    { id: 'review', title: 'Review changes', hint: 'Open a task that changed files and read its Changes tab before you merge anything.', action: (s) => (s.review.target ? h('a', { class: 'btn ghost small', href: s.review.target }, 'Open a task with changes') : h('span', { class: 'faint small' }, 'Shows once a task changes files')) },
    { id: 'memory', title: 'Set up Cully memory', optional: true, hint: 'Optional. Lets Cully remember your sessions across computers.', action: () => h('a', { class: 'btn ghost small', href: '#/setup' }, 'Open Setup') },
  ];
  let card = null;
  function draw() {
    if (!card || !card.isConnected || !state) return;
    const done = ITEMS.filter((i) => state[i.id].done).length; const need = ITEMS.filter((i) => !i.optional); const needDone = need.filter((i) => state[i.id].done).length;
    const collapsed = get(K.collapsed) === '1';
    const body = h('div', { class: 'ob-body', id: 'ob-body', hidden: collapsed },
      h('ol', { class: 'ob-list' }, ...ITEMS.map((i) => {
        const ok = state[i.id].done;
        return h('li', { class: 'ob-item' + (ok ? ' done' : ''), 'data-item': i.id },
          h('span', { class: 'ob-tick', 'aria-hidden': 'true' }, ok ? svg('M5 12.5l4.5 4.5L19 7.5', 'ob-i ob-check') : null),
          h('div', { class: 'ob-text' }, h('b', {}, i.title, i.optional ? h('span', { class: 'ob-opt' }, ' (optional)') : null, h('span', { class: 'visually-hidden' }, ok ? ', done' : ', not done')), h('p', {}, ok && state[i.id].note ? state[i.id].note : i.hint)),
          ok ? null : h('div', { class: 'ob-act' }, i.action(state)));
      })),
      h('div', { class: 'ob-foot' }, h('button', { type: 'button', class: 'linkbtn', onclick: () => tour() }, 'Show me around'), h('span', { class: 'faint small' }, needDone === need.length ? 'The essentials are done. Hide this whenever you like.' : 'Each item ticks itself when it is true.')));
    const head = h('div', { class: 'ob-head' },
      h('h2', { id: 'ob-h' }, needDone === need.length ? 'You are set up' : 'Get started'),
      h('span', { class: 'ob-prog', role: 'img', 'aria-label': done + ' of ' + ITEMS.length + ' done' }, h('span', { class: 'ob-segs', 'aria-hidden': 'true' }, ...ITEMS.map((i) => h('i', { class: state[i.id].done ? 'on' : '' }))), h('span', { 'aria-hidden': 'true' }, done + ' of ' + ITEMS.length)),
      h('span', { class: 'sp' }),
      h('button', { type: 'button', class: 'iconbtn', 'aria-expanded': String(!collapsed), 'aria-controls': 'ob-body', 'aria-label': collapsed ? 'Expand the checklist' : 'Collapse the checklist', title: collapsed ? 'Expand' : 'Collapse', onclick: () => { put(K.collapsed, collapsed ? null : '1'); draw(); const b = card.querySelector('.ob-head .iconbtn'); if (b) b.focus(); } },
        svg(collapsed ? 'M6 9l6 6 6-6' : 'M6 15l6-6 6 6')),
      h('button', { type: 'button', class: 'iconbtn', 'aria-label': 'Hide the checklist', title: 'Hide the checklist (the palette brings it back)', onclick: () => { put(K.dismissed, '1'); card.remove(); card = null; const t = document.getElementById('prompt'); if (t) t.focus(); } }, svg('M6 6l12 12M18 6L6 18')));
    card.replaceChildren(head, body);
  }
  function mount() {
    if (get(K.dismissed) === '1') return;
    const home = document.querySelector('#stage .home');
    if (!home || home.querySelector('.ob-card') || !location.hash.match(/^#?\/?$/)) return;
    // under the composer, so the box you came to use stays the first thing on the page
    const before = home.querySelector(':scope > #fleet');
    if (!before) return;
    card = h('section', { class: 'ob-card', 'aria-labelledby': 'ob-h' });
    before.before(card);
    if (state) draw();
    load().then(draw);
  }
  function show() { put(K.dismissed, null); put(K.collapsed, null); if (card) { card.remove(); card = null; } if (!/^#?\/new$/.test(location.hash)) location.hash = '#/new'; setTimeout(() => { mount(); if (card) card.scrollIntoView({ block: 'nearest' }); }, 60); }

  // ---------- the tour ----------
  const STEPS = [
    { sel: '#nav', title: 'Sections', text: 'Tasks and Sessions are your daily pages. Agents are your saved helpers, Insights shows what happened and what it cost, and Setup holds connections and preferences.' },
    { sel: '.hero-composer', title: 'Describe a task', text: 'Say what you want changed. Cully gives the agent context and starts it on its own branch, so your files stay untouched until you review.', home: true },
    { sel: '#view-agents .rail', title: 'Your tasks', text: 'Every task you start is listed here with its state. Pick one to read the conversation, answer a request or stop it.', home: true },
    { sel: '#statusbtn', title: 'Status', text: 'The connection, the Cully memory sign-in and the switch that pauses new work are all in this one button.' },
    { sel: '#cmdkbtn', title: 'Find anything', text: 'Press Ctrl+K (Cmd+K on a Mac) to jump to a page, task or action. Press ? for every shortcut. Preferences are in the theme menu.' },
  ];
  let T = null;
  function place() {
    if (!T) return;
    const step = STEPS[T.i]; const target = document.querySelector(step.sel);
    const ok = target && target.getClientRects().length;
    const r = ok ? target.getBoundingClientRect() : null;
    const pad = 6;
    T.hole.hidden = !ok;
    if (ok) {
      for (const [k, v] of [['--hx', r.left - pad], ['--hy', r.top - pad], ['--hw', r.width + pad * 2], ['--hh', r.height + pad * 2]]) T.bg.style.setProperty(k, v + 'px');
    }
    const cw = Math.min(360, window.innerWidth - 24), ch = T.card.offsetHeight || 190;
    let x = ok ? Math.min(Math.max(12, r.left), window.innerWidth - cw - 12) : (window.innerWidth - cw) / 2;
    let y = ok ? (r.bottom + pad + 14 + ch < window.innerHeight ? r.bottom + pad + 14 : Math.max(12, r.top - pad - 14 - ch)) : Math.max(12, (window.innerHeight - ch) / 3);
    if (ok && r.height > window.innerHeight * 0.6) { x = Math.min(r.right + 16, window.innerWidth - cw - 12); y = Math.max(12, r.top + 24); }
    T.bg.style.setProperty('--cx', x + 'px'); T.bg.style.setProperty('--cy', y + 'px'); T.bg.style.setProperty('--cw', cw + 'px');
  }
  function stepTo(i) {
    if (!T) return;
    T.i = i; const s = STEPS[i];
    if (s.home && !/^#?\/new$/.test(location.hash)) { location.hash = '#/new'; setTimeout(() => stepTo(i), 250); return; }
    const target = document.querySelector(s.sel);
    if (target && target.scrollIntoView) target.scrollIntoView({ block: 'nearest' });
    const last = i === STEPS.length - 1;
    T.card.replaceChildren(
      h('p', { class: 'tour-step' }, 'Step ' + (i + 1) + ' of ' + STEPS.length),
      h('h2', { id: 'tour-h', tabindex: '-1' }, s.title), h('p', { class: 'tour-text', id: 'tour-d' }, s.text),
      h('div', { class: 'tour-btns' }, h('button', { type: 'button', class: 'btn ghost small', onclick: () => end(true) }, 'Skip tour'), h('span', { class: 'sp' }),
        i > 0 ? h('button', { type: 'button', class: 'btn ghost small', onclick: () => stepTo(i - 1) }, 'Back') : null,
        h('button', { type: 'button', class: 'btn small', id: 'tour-next', onclick: () => (last ? end(true) : stepTo(i + 1)) }, last ? 'Done' : 'Next')));
    place();
    T.card.querySelector('#tour-h').focus({ preventScroll: true });
  }
  function tour() {
    if (T) return;
    const opener = document.activeElement;
    const hole = h('div', { class: 'tour-hole' });
    const card = h('div', { class: 'tour-card', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'tour-h', 'aria-describedby': 'tour-d' });
    const bg = h('div', { class: 'tour-bg' }, hole, card);
    const inertEls = [...document.querySelectorAll('header.top, main.view, #where, #banner, .skip-link')];
    for (const el of inertEls) el.setAttribute('inert', '');
    const onKey = (e) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); end(true); return; }
      if (e.key === 'Tab') {
        const f = [...card.querySelectorAll('button, [tabindex="-1"]')].filter((x) => !x.disabled);
        const cur = f.indexOf(document.activeElement);
        if (!f.length) return;
        e.preventDefault();
        const next = e.shiftKey ? (cur <= 0 ? f.length - 1 : cur - 1) : (cur === f.length - 1 ? 0 : cur + 1);
        f[next].focus();
      } else if (e.key === 'ArrowRight' && T.i < STEPS.length - 1 && !(document.activeElement && /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName))) { e.preventDefault(); stepTo(T.i + 1); }
      else if (e.key === 'ArrowLeft' && T.i > 0) { e.preventDefault(); stepTo(T.i - 1); }
    };
    const onSize = () => place();
    T = { bg, hole, card, i: 0, opener, inertEls, onKey, onSize };
    document.addEventListener('keydown', onKey, true); window.addEventListener('resize', onSize);
    document.body.append(bg);
    stepTo(0);
  }
  function end(done) {
    if (!T) return;
    const { bg, opener, inertEls, onKey, onSize } = T; T = null;
    document.removeEventListener('keydown', onKey, true); window.removeEventListener('resize', onSize);
    for (const el of inertEls) el.removeAttribute('inert');
    bg.remove();
    if (done) put(K.toured, '1');
    if (opener && opener.focus && document.contains(opener)) opener.focus(); else { const t = document.getElementById('prompt'); if (t) t.focus(); }
  }

  // ---------- wire up ----------
  document.addEventListener('cully-tour', () => tour());
  document.addEventListener('cully-checklist-show', show);
  const stage = document.getElementById('stage');
  if (stage) { new MutationObserver(() => { if (!card || !card.isConnected) mount(); }).observe(stage, { childList: true }); mount(); }
  window.addEventListener('hashchange', () => { if (card && !card.isConnected) card = null; });
  // the checklist follows real state: ask again while Home is open
  setInterval(() => { if (card && card.isConnected && !document.hidden) load().then(draw); }, 8000);
  watchReview();
  window.CullyOnboarding = { tour, show, end, state: () => state, steps: STEPS };
})();
