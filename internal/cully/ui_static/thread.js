// Reading, finding and sharing a long conversation in the task window. It adds to what app.js renders instead of
// changing how the feed is built: it watches the feed, numbers the messages, groups them into turns from what is
// on the page, and layers a turn outline, a timeline strip, tool filters, in-chat find, message links, an export
// dialog, a "Summary so far" card and small reading aids on top. Built with DOM calls only (no HTML strings).
// Claude, Codex and Cursor go through the same code. A figure the feed does not hold (Cursor keeps no times and no
// results) is shown as "not recorded", never estimated.
(function () {
  'use strict';
  const K = window.CullyKit;
  if (!K) return;
  const { h, api, toast, icon } = K;

  const EDIT = new Set(['Edit', 'Write', 'MultiEdit', 'NotebookEdit', 'apply_patch', 'StrReplace', 'ApplyPatch']);
  const READ = new Set(['Read', 'Glob', 'Grep', 'LS', 'NotebookRead', 'Search', 'ReadFile']);
  const CMD = new Set(['Bash', 'BashOutput', 'KillShell', 'exec_command', 'shell', 'Shell']);
  const kindOf = (name) => (EDIT.has(name) ? 'edit' : READ.has(name) ? 'read' : CMD.has(name) ? 'cmd' : 'other');
  const LONG = 30; // messages before the summary card appears
  const clip = (s, n) => { s = String(s || '').replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n - 1) + '…' : s; };
  const plural = (n, w) => n + ' ' + w + (n === 1 ? '' : 's');
  const dur = (ms) => (ms < 90e3 ? Math.max(1, Math.round(ms / 1000)) + ' s' : ms < 90 * 60e3 ? Math.round(ms / 60e3) + ' min' : (ms / 3600e3).toFixed(1) + ' h');
  const reduced = () => document.documentElement.dataset.motion === 'reduce' || !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);

  const T = { feed: null, bar: null, strip: null, findBar: null, turns: [], msgs: [], filter: 'all', hide: false, sig: '', timer: 0, mo: null, io: null, taskId: '', link: 0, linkTimer: 0, find: null, sum: null, sumAt: 0, sumBusy: false, curTurn: 0, pop: null };

  async function clipboard(text) {
    if (navigator.clipboard && window.isSecureContext) { await navigator.clipboard.writeText(text); return; }
    const ta = h('textarea', { class: 'thread-clip', 'aria-hidden': 'true', tabindex: '-1', readonly: 'true' });
    ta.value = text; document.body.append(ta); ta.select();
    try { document.execCommand('copy'); } finally { ta.remove(); }
  }
  const say = (msg) => { if (T.live) T.live.textContent = msg; };

  // ---------- reading the page: messages, turns, tool groups ----------
  function scan() {
    T.timer = 0;
    const f = T.feed; if (!f || !f.isConnected) return;
    const turns = []; const msgs = []; let cur = null; let n = 0;
    const open = (el, ask) => { cur = { n: turns.length + 1, el, ask: ask || '', reply: '', tools: 0, fails: 0, files: new Set(), times: [], end: '', msgs: 0 }; turns.push(cur); };
    for (const el of f.children) {
      if (el.classList.contains('msg') && !el.classList.contains('pending')) {
        n += 1; msgs.push(el);
        if (el.dataset.n !== String(n)) { el.id = 'msg-' + n; el.dataset.n = String(n); el.tabIndex = -1; }
        const you = el.classList.contains('you');
        if (you) open(el, (el.querySelector('.you-t') || {}).textContent); else if (!cur) open(el, '');
        el.dataset.turn = String(cur.n); cur.msgs += 1;
        const tm = el.querySelector('time.msg-t[datetime]'); const ms = tm ? Date.parse(tm.getAttribute('datetime')) : NaN; if (!isNaN(ms)) cur.times.push(ms);
        if (el.classList.contains('bot')) { const first = el.querySelector('.md-p, li, .md-h'); if (first) cur.reply = clip(first.textContent, 140); }
        enhance(el, n);
      } else if (el.matches('details.tools')) {
        if (!cur) open(el, '');
        el.dataset.turn = String(cur.n);
        const kinds = new Set();
        for (const row of el.querySelectorAll('.trow2')) {
          const b = row.querySelector('b'); const name = b ? b.textContent : ''; const k = kindOf(name); kinds.add(k);
          cur.tools += 1; if (row.classList.contains('bad')) cur.fails += 1;
          if (k === 'edit') { const s = row.querySelector('.tsum'); if (s) for (const p of s.textContent.split(',')) if (p.trim()) cur.files.add(p.trim()); }
        }
        el.dataset.kinds = [...kinds].join(' ');
      } else if (el.classList.contains('rule') && el.classList.contains('turnend') && cur) {
        cur.end = el.classList.contains('bad') ? 'failed' : el.classList.contains('stopped') ? 'stopped' : 'done'; el.dataset.turn = String(cur.n);
      }
    }
    const live = !!f.querySelector('.typing');
    for (const t of turns) {
      t.state = t.end || (t === turns[turns.length - 1] && live ? 'working' : 'unknown');
      t.ms = t.times.length > 1 ? Math.max(...t.times) - Math.min(...t.times) : 0;
    }
    T.turns = turns; T.msgs = msgs;
    const sig = turns.map((t) => [t.n, t.tools, t.fails, t.state, t.files.size, t.reply.length, t.msgs].join(',')).join('|') + '#' + msgs.length;
    const changed = sig !== T.sig; T.sig = sig;
    if (changed) { paintBar(); paintStrip(); if (T.pop) paintPop(); watch(); }
    applyFilter();
    summaryCard();
    if (T.find && T.find.open && changed) { clearTimeout(T.find.t); T.find.t = setTimeout(() => runFind(true), 400); }
    checkLink();
    if (T.mo) T.mo.takeRecords();
  }
  function later() { if (!T.timer) T.timer = setTimeout(scan, 120); }

  // ---------- which turn is on screen ----------
  function watch() {
    if (!window.IntersectionObserver) return;
    if (T.io) T.io.disconnect();
    T.vis = new Set();
    T.io = new IntersectionObserver((entries) => {
      for (const e of entries) { if (e.isIntersecting) T.vis.add(e.target); else T.vis.delete(e.target); }
      const seen = [...T.vis].filter((x) => x.dataset.turn);
      if (!seen.length) return;
      seen.sort((a, b) => (a.compareDocumentPosition(b) & 4 ? -1 : 1));
      // the reading line sits a little under the top edge: the last message that has crossed it is the one being read
      const line = T.feed.getBoundingClientRect().top + 140; let pick = seen[0];
      for (const x of seen) if (x.getBoundingClientRect().top <= line) pick = x;
      setCurrent(+pick.dataset.turn);
    }, { root: T.feed, rootMargin: '0px 0px -45% 0px', threshold: 0 });
    for (const el of T.feed.children) if (el.dataset && el.dataset.turn && el.classList.contains('msg')) T.io.observe(el);
  }
  function setCurrent(n) {
    if (n === T.curTurn) return; T.curTurn = n;
    if (T.bar && T.turnsBtn) T.turnsBtn.firstChild.textContent = 'Turn ' + n + ' of ' + T.turns.length;
    if (T.strip) for (const b of T.strip.children) b.classList.toggle('cur', b.dataset.n === String(n));
    if (T.pop) for (const b of T.pop.querySelectorAll('.tk-item')) { const on = b.dataset.n === String(n); b.classList.toggle('cur', on); if (on) b.setAttribute('aria-current', 'true'); else b.removeAttribute('aria-current'); }
  }

  // ---------- jumping and flashing ----------
  function flash(el) {
    el.classList.remove('thread-flash'); void el.offsetWidth; el.classList.add('thread-flash');
    setTimeout(() => el.classList.remove('thread-flash'), 1800);
  }
  function jump(el, block, focus, instant) {
    if (!el) return;
    el.scrollIntoView({ block: block || 'start', behavior: instant || reduced() ? 'instant' : 'smooth' });
    if (focus) { el.tabIndex = -1; el.focus({ preventScroll: true }); }
    flash(el);
  }
  function jumpTurn(t, focus) { setCurrent(t.n); jump(t.el, 'start', focus); }
  function linkFor(n) { return location.origin + location.pathname + '#/task/' + T.taskId + '/m/' + n; }

  // A message address (#/task/<id>/m/<n>) is opened once the history has loaded.
  function checkLink() {
    if (!T.link) return;
    clearTimeout(T.linkTimer);
    const want = T.link;
    T.linkTimer = setTimeout(() => {
      if (!T.feed || !T.feed.isConnected) return;
      const el = T.msgs[want - 1];
      T.link = 0;
      if (el) { jump(el, 'center', true, true); if (el.dataset.turn) setCurrent(+el.dataset.turn); say('Message ' + want); }
      else toast('Message ' + want + ' is not in this conversation. It may have been removed, or has not loaded yet.', true);
    }, T.msgs.length >= want ? 700 : 4000);
  }

  // ---------- per-message and per-block aids ----------
  function enhance(el, n) {
    if (el.dataset.thr) return;
    el.dataset.thr = '1';
    const acts = el.querySelector('.msg-acts');
    if (acts) acts.append(h('button', { type: 'button', class: 'macts', title: 'Copy a link to this message', 'aria-label': 'Copy link to message ' + n, onclick: async () => { try { await clipboard(linkFor(el.dataset.n)); toast('Link to message ' + el.dataset.n + ' copied.'); } catch (_) { toast('Could not copy the link.', true); } } }, icon('external'), h('span', {}, 'Link')));
    for (const cb of el.querySelectorAll('.codeblock')) codeTools(cb);
    for (const tb of el.querySelectorAll('.md-tablewrap')) tableTools(tb);
    const heads = el.querySelectorAll('.md-h');
    if (el.classList.contains('bot') && heads.length > 6) sectionBar(el, [...heads]);
  }
  function codeTools(cb) {
    const head = cb.querySelector('.cb-head'); const pre = cb.querySelector('pre');
    if (!head || !pre || cb.closest('.diagram')) return;
    const wrap = h('button', { type: 'button', class: 'cb-tool', 'aria-pressed': 'false', title: 'Wrap long lines', onclick: () => { const on = pre.classList.toggle('cb-wrapped'); wrap.setAttribute('aria-pressed', on ? 'true' : 'false'); wrap.textContent = on ? 'Unwrap' : 'Wrap'; } }, 'Wrap');
    const fold = h('button', { type: 'button', class: 'cb-tool', 'aria-expanded': 'true', title: 'Collapse this code block', onclick: () => { const off = cb.classList.toggle('cb-folded'); fold.setAttribute('aria-expanded', off ? 'false' : 'true'); fold.textContent = off ? 'Expand' : 'Collapse'; } }, 'Collapse');
    const copy = head.querySelector('.cb-copy');
    head.insertBefore(h('span', { class: 'cb-tools' }, wrap, fold), copy);
    if (copy) { copy.setAttribute('aria-live', 'polite'); copy.title = 'Copy this code'; }
  }
  const csvCell = (s) => { s = String(s).replace(/\s+/g, ' ').trim(); if (/^[=+@]|^-(?![\d.])/.test(s)) s = "'" + s; return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s; };
  function tableTools(wrapEl) {
    const t = wrapEl.querySelector('table'); if (!t) return;
    const btn = h('button', { type: 'button', class: 'cb-tool', title: 'Copy this table as CSV', onclick: async () => {
      const rows = [...t.querySelectorAll('tr')].map((r) => [...r.children].map((c) => csvCell(c.textContent)).join(','));
      try { await clipboard(rows.join('\n') + '\n'); btn.textContent = 'Copied CSV'; toast('Table copied as CSV (' + plural(rows.length - 1, 'row') + ').'); } catch (_) { btn.textContent = 'Could not copy'; }
      setTimeout(() => { btn.textContent = 'Copy CSV'; }, 1600);
    } }, 'Copy CSV');
    wrapEl.before(h('div', { class: 'tbl-tools' }, btn));
  }
  // A reply with many headings gets a small sticky bar: its sections, and one button to the next section.
  function sectionBar(msg, heads) {
    const feed = () => T.feed;
    const list = h('ol', { class: 'toc-list' }, ...heads.map((hd) => h('li', {}, h('button', { type: 'button', class: 'toc-go', onclick: () => { hd.scrollIntoView({ block: 'start', behavior: reduced() ? 'auto' : 'smooth' }); flash(hd); } }, clip(hd.textContent, 70)))));
    const next = h('button', { type: 'button', class: 'toc-next', title: 'Jump to the next section of this reply', onclick: () => {
      const top = feed().getBoundingClientRect().top + 56;
      const to = heads.find((x) => x.getBoundingClientRect().top > top);
      if (!to) { toast('That was the last section of this reply.'); return; }
      to.scrollIntoView({ block: 'start', behavior: reduced() ? 'auto' : 'smooth' }); flash(to);
    } }, 'Next section', icon('down'));
    msg.prepend(h('div', { class: 'msg-toc' }, h('details', { class: 'toc' }, h('summary', {}, 'Sections (' + heads.length + ')'), list), next));
  }

  // ---------- tool overview: filter, expand, collapse ----------
  const FILTERS = [['all', 'All'], ['edit', 'Edits'], ['cmd', 'Commands'], ['read', 'Reads'], ['failed', 'Failed']];
  function matches(g, flt) { return flt === 'all' || (flt === 'failed' ? g.classList.contains('bad') : (g.dataset.kinds || '').split(' ').includes(flt)); }
  function applyFilter() {
    const f = T.feed; if (!f) return;
    const counts = { all: 0, edit: 0, cmd: 0, read: 0, failed: 0 };
    for (const g of f.querySelectorAll(':scope > details.tools')) {
      counts.all += 1; for (const k of ['edit', 'cmd', 'read', 'failed']) if (matches(g, k)) counts[k] += 1;
      g.classList.toggle('tf-off', !matches(g, T.filter));
    }
    f.classList.toggle('tf-active', T.filter !== 'all'); f.classList.toggle('tf-hide', T.filter !== 'all' && T.hide);
    if (T.chips) for (const [k, b] of T.chips) { b.setAttribute('aria-pressed', T.filter === k ? 'true' : 'false'); b.lastChild.textContent = counts[k]; }
    if (T.hideBtn) { T.hideBtn.hidden = T.filter === 'all'; T.hideBtn.setAttribute('aria-pressed', T.hide ? 'true' : 'false'); T.hideBtn.textContent = T.hide ? 'Show dimmed' : 'Hide others'; }
    T.counts = counts;
    if (T.fBtn) {
      const bd = T.fBtn.querySelector('.tb-badge'); const on = T.filter !== 'all';
      bd.hidden = !on; if (on) bd.textContent = FILTERS.find((x) => x[0] === T.filter)[1];
      T.fBtn.classList.toggle('on', on);
      T.fBtn.title = on ? 'Filtering tool groups: ' + bd.textContent + ' (' + (counts[T.filter] || 0) + ' of ' + counts.all + ')' : 'Filter tool groups: edits, commands, reads, failed';
    }
  }
  function setAll(open) {
    const gs = [...T.feed.querySelectorAll(':scope > details.tools:not(.running)')].filter((g) => !g.classList.contains('tf-off') || !T.hide);
    for (const g of gs) g.open = open;
    say((open ? 'Expanded ' : 'Collapsed ') + plural(gs.length, 'tool group'));
    toast((open ? 'Expanded ' : 'Collapsed ') + plural(gs.length, 'tool group') + '.');
  }

  // ---------- the bar above the conversation ----------
  function build(f) {
    T.live = h('span', { class: 'sr', role: 'status', 'aria-live': 'polite' });
    T.turnsBtn = h('button', { type: 'button', class: 'btn small ghost tk-turns', 'aria-haspopup': 'true', 'aria-expanded': 'false', title: 'List every turn and jump to it', onclick: () => togglePop() }, h('span', {}, 'Turns'), icon('down'));
    T.chips = FILTERS.map(([k, label]) => [k, h('button', { type: 'button', class: 'tchip', 'aria-pressed': k === 'all' ? 'true' : 'false', title: k === 'all' ? 'Show every tool group at full strength' : 'Dim tool groups that are not ' + label.toLowerCase(), onclick: () => { T.filter = k; if (k === 'all') T.hide = false; applyFilter(); say(k === 'all' ? 'Showing all tool groups' : (T.counts[k] || 0) + ' ' + label.toLowerCase() + ' groups'); } }, label, h('i', {}, '0'))]);
    T.hideBtn = h('button', { type: 'button', class: 'tchip plain', hidden: true, 'aria-pressed': 'false', onclick: () => { T.hide = !T.hide; applyFilter(); } }, 'Hide others');
    const findBtn = h('button', { type: 'button', class: 'btn small ghost', title: 'Find in this conversation (Ctrl+F or Cmd+F)', onclick: () => openFind() }, icon('search'), h('span', { class: 'tb-lab' }, 'Find'));
    const item = (label, hint, fn, ic) => h('button', { type: 'button', class: 'tm-item', role: 'menuitem', title: hint, onclick: () => { closePanels(true); fn(); } }, ic ? icon(ic) : h('span', { class: 'tm-gap' }), label);
    T.fBtn = h('button', { type: 'button', class: 'btn small ghost tb-filter', 'aria-haspopup': 'true', 'aria-expanded': 'false', title: 'Filter tool groups: edits, commands, reads, failed', onclick: () => togglePanel('f') }, icon('sliders'), h('span', { class: 'tb-lab' }, 'Filter'), h('b', { class: 'tb-badge', hidden: true }), icon('down'));
    T.mBtn = h('button', { type: 'button', class: 'btn small ghost tb-more', 'aria-haspopup': 'menu', 'aria-expanded': 'false', title: 'Expand or fold tool groups, export, copy a link', onclick: () => togglePanel('m') }, h('span', { class: 'tb-lab' }, 'Export'), icon('down'));
    T.fPop = h('div', { class: 'thread-menu tm-filter', id: 'thread-filter', role: 'group', 'aria-label': 'Filter tool groups', hidden: true },
      h('div', { class: 'tp-head' }, h('b', {}, 'Tool groups'), h('span', { class: 'faint small' }, 'Dim the ones that do not match')),
      h('div', { class: 'tchips', role: 'group', 'aria-label': 'Filter tool groups' }, ...T.chips.map((c) => c[1]), T.hideBtn));
    T.mPop = h('div', { class: 'thread-menu tm-more', id: 'thread-more', role: 'menu', 'aria-label': 'More conversation tools', hidden: true },
      item('Expand all tool groups', 'Open every tool group in this conversation', () => setAll(true), 'down'),
      item('Fold all tool groups', 'Fold every tool group in this conversation', () => setAll(false), 'pause'),
      item('Export', 'Export this conversation: Markdown or an HTML report', () => openExport(T.mBtn), 'copy'),
      item('Copy link to this turn', 'Copy an address that opens this conversation at the turn you are reading', async () => {
        const t = T.turns[(T.curTurn || T.turns.length) - 1]; const first = t && (t.el.dataset.n ? t.el : T.msgs.find((m) => m.dataset.turn === String(t.n)));
        if (!first) { toast('Nothing to link to yet.', true); return; }
        try { await clipboard(linkFor(first.dataset.n)); toast('Link to turn ' + t.n + ' copied.'); } catch (_) { toast('Could not copy the link.', true); }
      }, 'external'));
    T.bar = h('div', { class: 'thread-bar', role: 'toolbar', 'aria-label': 'Conversation tools' },
      h('div', { class: 'tb-row' }, T.turnsBtn, findBtn, h('span', { class: 'sp' }), T.fBtn, T.mBtn, T.live), T.fPop, T.mPop);
    T.strip = h('div', { class: 'thread-strip', title: 'One segment per turn. Hover for what it did, click to jump to it.', role: 'group', 'aria-label': 'Timeline of turns', hidden: true });
    T.findBar = h('div', { class: 'thread-find', role: 'search', hidden: true });
    f.before(T.bar, T.strip, T.findBar);
  }
  function paintBar() {
    const n = T.turns.length;
    T.turnsBtn.disabled = !n;
    T.turnsBtn.firstChild.textContent = n ? 'Turn ' + (T.curTurn || n) + ' of ' + n : 'Turns';
  }
  const STATE_WORD = { done: 'done', failed: 'ended with an error', stopped: 'stopped', working: 'working now', unknown: 'result not recorded' };
  const when = (t) => (t.ms ? dur(t.ms) + ', first to last message' : 'time not recorded');
  function facts(t) {
    return plural(t.tools, 'tool call') + (t.fails ? ', ' + t.fails + ' failed' : '') + ', ' + (t.files.size ? plural(t.files.size, 'file') + ' edited' : 'no files edited') + ', ' + when(t);
  }
  function paintStrip() {
    const s = T.strip; if (!s) return;
    s.hidden = T.turns.length < 2;
    s.replaceChildren(...T.turns.map((t) => {
      const w = Math.min(8, 1 + Math.floor(Math.log2(1 + t.tools)));
      const tip = 'Turn ' + t.n + ': ' + clip(t.ask || 'opening prompt', 60) + '. ' + facts(t) + '. ' + STATE_WORD[t.state];
      return h('button', { type: 'button', class: 'tseg s-' + t.state + ' w' + w + (t.n === T.curTurn ? ' cur' : ''), 'data-n': t.n, 'data-tip': tip, 'aria-label': tip, onclick: () => jumpTurn(t, true) });
    }));
  }

  // ---------- the Filter popover and the More menu (one row, never wraps) ----------
  function panelOf(k) { return k === 'f' ? [T.fPop, T.fBtn] : [T.mPop, T.mBtn]; }
  function closePanels(back) {
    for (const k of ['f', 'm']) { const [p, b] = panelOf(k); if (p && !p.hidden) { p.hidden = true; b.setAttribute('aria-expanded', 'false'); b.removeAttribute('aria-controls'); if (back) b.focus(); } }
  }
  function togglePanel(k) {
    const [p, b] = panelOf(k); const was = !p.hidden;
    closePanels(); if (T.pop) togglePop(false);
    if (was) return;
    p.hidden = false; b.setAttribute('aria-expanded', 'true'); b.setAttribute('aria-controls', p.id);
    const first = p.querySelector('.tm-item, .tchip:not([hidden])'); if (first) first.focus({ preventScroll: true });
  }
  function panelKeys(e) {
    const open = [T.fPop, T.mPop].find((p) => p && !p.hidden); if (!open) return false;
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closePanels(true); return true; }
    const items = [...open.querySelectorAll('.tm-item, .tchip:not([hidden])')]; const i = items.indexOf(document.activeElement);
    if (e.key === 'Tab' && i >= 0 && !e.shiftKey && i === items.length - 1) { closePanels(); return true; }
    let to = -1;
    if (e.key === 'ArrowDown' || e.key === 'ArrowRight') to = Math.min(items.length - 1, i + 1); else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') to = Math.max(0, i - 1);
    else if (e.key === 'Home') to = 0; else if (e.key === 'End') to = items.length - 1;
    if (to >= 0 && items[to]) { e.preventDefault(); items[to].focus(); return true; }
    return false;
  }

  // ---------- the outline popover ----------
  function togglePop(force) {
    const on = force != null ? force : !T.pop;
    if (!on) { if (T.pop) { T.pop.remove(); T.pop = null; T.turnsBtn.setAttribute('aria-expanded', 'false'); } return; }
    if (T.pop) return;
    closePanels();
    T.pop = h('div', { class: 'thread-pop', role: 'region', 'aria-label': 'Turns in this conversation', id: 'thread-pop' });
    T.bar.append(T.pop); T.turnsBtn.setAttribute('aria-expanded', 'true'); T.turnsBtn.setAttribute('aria-controls', 'thread-pop');
    paintPop();
    const cur = T.pop.querySelector('.tk-item.cur') || T.pop.querySelector('.tk-item');
    if (cur) { cur.focus({ preventScroll: true }); cur.scrollIntoView({ block: 'nearest' }); }
  }
  function paintPop() {
    const p = T.pop; if (!p) return;
    p.replaceChildren(h('div', { class: 'tp-head' }, h('b', {}, plural(T.turns.length, 'turn')), h('span', { class: 'faint small' }, 'Enter jumps, arrows move, Esc closes')),
      h('div', { class: 'tp-list' }, ...T.turns.map((t) => h('button', { type: 'button', class: 'tk-item' + (t.n === T.curTurn ? ' cur' : ''), 'data-n': t.n, ...(t.n === T.curTurn ? { 'aria-current': 'true' } : {}), onclick: () => { togglePop(false); jumpTurn(t, true); } },
        h('span', { class: 'tk-dot s-' + t.state, title: STATE_WORD[t.state] }), h('span', { class: 'tk-n' }, t.n),
        h('span', { class: 'tk-body' },
          h('b', { class: 'tk-ask' }, clip(t.ask, 90) || 'Opening prompt'),
          h('span', { class: 'tk-reply' }, t.reply ? clip(t.reply, 110) : 'No reply recorded in this turn'),
          h('span', { class: 'tk-meta' }, facts(t) + '. ' + STATE_WORD[t.state][0].toUpperCase() + STATE_WORD[t.state].slice(1))))))); 
  }
  function popKeys(e) {
    if (panelKeys(e)) return;
    if (!T.pop) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); togglePop(false); T.turnsBtn.focus(); return; }
    const items = [...T.pop.querySelectorAll('.tk-item')]; const i = items.indexOf(document.activeElement); if (i < 0 && !items.length) return;
    let to = -1;
    if (e.key === 'ArrowDown') to = Math.min(items.length - 1, i + 1); else if (e.key === 'ArrowUp') to = Math.max(0, i - 1);
    else if (e.key === 'Home') to = 0; else if (e.key === 'End') to = items.length - 1;
    if (to >= 0 && items[to]) { e.preventDefault(); items[to].focus(); }
  }

  // ---------- find in the conversation ----------
  function openFind() {
    const F = T.find || (T.find = { open: false, i: -1, marks: [], opener: null, t: 0 });
    if (!F.input) {
      F.input = h('input', { type: 'search', class: 'tf-input', placeholder: 'Find in conversation', 'aria-label': 'Find in conversation', autocomplete: 'off', spellcheck: 'false' });
      F.count = h('span', { class: 'tf-count', role: 'status', 'aria-live': 'polite' }, '');
      F.cs = h('button', { type: 'button', class: 'tchip plain', 'aria-pressed': 'false', title: 'Match case', onclick: () => { F.caseOn = !F.caseOn; F.cs.setAttribute('aria-pressed', F.caseOn ? 'true' : 'false'); runFind(); } }, 'Aa');
      F.rx = h('button', { type: 'button', class: 'tchip plain', 'aria-pressed': 'false', title: 'Regular expression', onclick: () => { F.reOn = !F.reOn; F.rx.setAttribute('aria-pressed', F.reOn ? 'true' : 'false'); runFind(); } }, '.*');
      F.input.addEventListener('input', () => { clearTimeout(F.t); F.t = setTimeout(() => runFind(), 120); });
      F.input.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') { e.preventDefault(); stepFind(e.shiftKey ? -1 : 1); }
        else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeFind(); }
      });
      T.findBar.replaceChildren(icon('search'), F.input, F.cs, F.rx, F.count,
        h('button', { type: 'button', class: 'btn small ghost tf-step', 'aria-label': 'Previous match', title: 'Previous match (Shift+Enter)', onclick: () => stepFind(-1) }, h('span', { class: 'flip' }, icon('down'))),
        h('button', { type: 'button', class: 'btn small ghost tf-step', 'aria-label': 'Next match', title: 'Next match (Enter)', onclick: () => stepFind(1) }, icon('down')),
        h('button', { type: 'button', class: 'btn small ghost', 'aria-label': 'Close find', title: 'Close (Esc)', onclick: () => closeFind() }, icon('x')));
    }
    if (!F.open) { F.opener = document.activeElement; F.open = true; T.findBar.hidden = false; }
    F.input.focus(); F.input.select();
    if (F.input.value) runFind();
  }
  function closeFind() {
    const F = T.find; if (!F || !F.open) return;
    clearMarks(); F.open = false; F.marks = []; F.i = -1; T.findBar.hidden = true; F.count.textContent = '';
    const o = F.opener; F.opener = null;
    const target = o && o.isConnected && o !== document.body ? o : T.feed;
    if (target && target.focus) target.focus({ preventScroll: true });
  }
  function clearMarks() {
    if (!T.feed) return;
    for (const m of T.feed.querySelectorAll('mark.find-hit')) {
      const p = m.parentNode; if (!p) continue;
      while (m.firstChild) p.insertBefore(m.firstChild, m);
      p.removeChild(m); p.normalize();
    }
    if (T.mo) T.mo.takeRecords();
  }
  function runFind(keep) {
    const F = T.find; if (!F || !F.open || !T.feed) return;
    const prev = keep ? F.i : -1;
    clearMarks(); F.marks = []; F.i = -1;
    const q = F.input.value;
    if (!q) { F.count.textContent = ''; return; }
    let re;
    try { re = new RegExp(F.reOn ? q : q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'g' + (F.caseOn ? '' : 'i')); } catch (_) { F.count.textContent = 'Invalid pattern'; return; }
    const walker = document.createTreeWalker(T.feed, NodeFilter.SHOW_TEXT, { acceptNode: (n) => {
      if (!n.nodeValue || !n.nodeValue.trim()) return NodeFilter.FILTER_REJECT;
      const p = n.parentElement; if (!p) return NodeFilter.FILTER_REJECT;
      if (p.closest('.msg-acts, .msg-toc, .thread-sum, .typing, .tbl-tools, .cb-head, time, script, style')) return NodeFilter.FILTER_REJECT;
      return NodeFilter.FILTER_ACCEPT;
    } });
    const nodes = []; while (walker.nextNode()) nodes.push(walker.currentNode);
    const hits = []; let total = 0;
    for (const node of nodes) {
      const text = node.nodeValue; const spans = []; re.lastIndex = 0; let m;
      while ((m = re.exec(text)) && total < 2000) { if (m[0] === '') { re.lastIndex += 1; continue; } spans.push([m.index, m.index + m[0].length]); total += 1; }
      if (spans.length) hits.push([node, spans]);
    }
    const marks = [];
    for (const [node, spans] of hits) {
      const local = [];
      for (let k = spans.length - 1; k >= 0; k--) {
        const r = document.createRange(); r.setStart(node, spans[k][0]); r.setEnd(node, spans[k][1]);
        const mk = h('mark', { class: 'find-hit' }); r.surroundContents(mk); local.unshift(mk);
      }
      marks.push(...local);
    }
    F.marks = marks;
    if (T.mo) T.mo.takeRecords();
    if (!marks.length) { F.count.textContent = 'No matches'; return; }
    gotoMatch(prev >= 0 && prev < marks.length ? prev : 0, !keep);
  }
  function reveal(mk) {
    for (let p = mk.parentElement; p && p !== T.feed; p = p.parentElement) {
      if (p.tagName === 'DETAILS' && !p.open) p.open = true;
      if (p.classList.contains('clamped')) { const b = p.querySelector('.showall'); if (b) b.click(); else p.classList.remove('clamped'); }
      if (p.classList.contains('cb-folded')) p.classList.remove('cb-folded');
    }
    if (mk.closest('.tf-off') && T.hide) { T.hide = false; applyFilter(); }
  }
  function gotoMatch(i, scroll) {
    const F = T.find; if (!F.marks.length) return;
    const n = F.marks.length; i = ((i % n) + n) % n;
    if (F.marks[F.i]) F.marks[F.i].classList.remove('find-cur');
    F.i = i; const mk = F.marks[i]; mk.classList.add('find-cur'); reveal(mk);
    F.count.textContent = (i + 1) + ' of ' + n + (n >= 2000 ? '+' : '');
    if (scroll !== false) mk.scrollIntoView({ block: 'center', behavior: 'auto' });
  }
  function stepFind(d) { const F = T.find; if (!F || !F.marks.length) { if (F && F.input.value) runFind(); return; } gotoMatch(F.i + d, true); }

  // ---------- Summary so far ----------
  async function loadSummary() {
    if (T.sumBusy || !T.taskId) return; T.sumBusy = true; T.sumAt = T.msgs.length;
    try { T.sum = await api('/api/agents/' + T.taskId + '/summary'); } catch (_) { T.sum = null; }
    T.sumBusy = false;
    if (T.feed && T.feed.isConnected) { T.sumKey = ''; summaryCard(); }
  }
  function summaryCard() {
    const f = T.feed; if (!f) return;
    if (T.msgs.length <= LONG) { if (T.sumEl) { T.sumEl.remove(); T.sumEl = null; T.sumKey = ''; } return; }
    if (!T.sum && !T.sumBusy && !T.sumAt) { loadSummary(); return; }
    if (T.sum && !T.sumBusy && T.msgs.length - T.sumAt >= 12) loadSummary();
    const s = T.sum; if (!s) return;
    const lastBot = [...T.msgs].reverse().find((m) => m.classList.contains('bot'));
    let asks = '';
    if (lastBot && T.turns.length && T.msgs[T.msgs.length - 1] === lastBot) {
      const ps = [...lastBot.querySelectorAll('.md-p')]; const lp = ps.length ? ps[ps.length - 1].textContent.trim() : '';
      if (/\?\s*$/.test(lp)) asks = clip(lp, 300);
    }
    const tools = T.turns.reduce((a, t) => a + t.tools, 0); const fails = T.turns.reduce((a, t) => a + t.fails, 0);
    const key = JSON.stringify([s.task, s.lastReply, s.fileCount, s.checks, s.editsSinceCheck, asks, T.turns.length, tools, fails]);
    if (T.sumEl && T.sumEl.isConnected && T.sumKey === key) return;
    T.sumKey = key;
    const rows = [];
    if (s.task) rows.push(h('div', { class: 'ts-row' }, h('b', {}, 'What was asked'), h('p', { dir: 'auto' }, s.task)));
    if (s.lastReply) rows.push(h('div', { class: 'ts-row' }, h('b', {}, 'Where it stands'), h('div', { class: 'ts-quote', dir: 'auto' }, window.CullyMD ? window.CullyMD.render(s.lastReply) : s.lastReply)));
    if (s.fileCount) rows.push(h('div', { class: 'ts-row' }, h('b', {}, 'Files changed'), h('p', {}, plural(s.fileCount, 'file') + (s.added || s.removed ? ', +' + s.added + ' −' + s.removed : '') + (s.files && s.files.length ? ': ' + s.files.slice(0, 5).join(', ') + (s.fileCount > 5 ? ' and ' + (s.fileCount - 5) + ' more' : '') : ''))));
    if (s.checks && (s.checks.last === 'passed' || s.checks.last === 'failed')) rows.push(h('div', { class: 'ts-row' }, h('b', {}, 'Checks'), h('p', {}, 'The last check ' + s.checks.last + (s.editsSinceCheck ? ', then ' + plural(s.editsSinceCheck, 'edit') + ' without a check' : '') + '.')));
    if (asks) rows.push(h('div', { class: 'ts-row ask' }, h('b', {}, 'Waiting on you'), h('p', { dir: 'auto' }, asks)));
    if (!rows.length) { if (T.sumEl) { T.sumEl.remove(); T.sumEl = null; } return; }
    const open = localStorage.getItem('cully.thread.sum') !== 'closed';
    const card = h('details', { class: 'thread-sum', ...(open ? { open: true } : {}) },
      h('summary', {}, h('b', {}, 'Summary so far'), h('span', { class: 'faint small' }, plural(T.msgs.length, 'message') + ', ' + plural(T.turns.length, 'turn') + ', ' + plural(tools, 'tool call') + (fails ? ', ' + fails + ' failed' : ''))),
      ...rows);
    card.addEventListener('toggle', () => { try { localStorage.setItem('cully.thread.sum', card.open ? 'open' : 'closed'); } catch (_) { /* storage off */ } });
    // A card that lands above what you are reading must not push it down: keep the reader's place.
    const h0 = f.scrollHeight; const t0 = f.scrollTop; const sb = f.style.scrollBehavior;
    if (T.sumEl) T.sumEl.remove();
    T.sumEl = card; f.prepend(card);
    if (t0 > 0) { f.style.scrollBehavior = 'auto'; f.scrollTop = Math.max(0, t0 + (f.scrollHeight - h0)); f.style.scrollBehavior = sb; }
  }

  // ---------- export ----------
  function download(name, mime, text) {
    const url = URL.createObjectURL(new Blob([text], { type: mime }));
    const a = document.createElement('a'); a.setAttribute('href', url); a.setAttribute('download', name); document.body.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 4000);
  }
  async function openExport(opener) {
    const root = document.getElementById('modal-root'); if (!root || !T.taskId) return;
    let data;
    try { data = await api('/api/agents/' + T.taskId + '/transcript'); } catch (e) { toast(e.message || 'Could not build the export.', true); return; }
    const close = () => { bg.remove(); if (opener && opener.isConnected) opener.focus(); };
    const body = h('div', { class: 'mbody tx' });
    const foot = h('footer', { class: 'mfoot' });
    const name = (data.name || 'conversation');
    const step1 = () => {
      const n = data.redacted || 0;
      body.replaceChildren(
        h('p', { class: 'tx-head' + (n ? ' warn' : '') }, n ? plural(n, 'item') + ' redacted, review' : 'Nothing was redacted, review before you share'),
        n ? h('ul', { class: 'tx-rules' }, ...data.redactions.map((r) => h('li', {}, h('b', {}, r.count), ' ' + r.label))) : h('p', { class: 'faint small' }, 'No token, key or secret-looking string matched. Still read the text below: the rules only catch common shapes.'),
        h('details', { class: 'tx-all' }, h('summary', {}, 'What gets redacted'), h('ul', {}, ...(data.rules || []).map((r) => h('li', {}, r)), h('li', {}, 'Your folder paths are shortened to project-relative paths.'))),
        h('label', { class: 'tx-lbl', for: 'tx-prev' }, 'Preview of the Markdown (' + plural(data.turns, 'turn') + ')'),
        h('textarea', { id: 'tx-prev', class: 'tx-prev', readonly: 'true', rows: '12', spellcheck: 'false' }, data.markdown));
      foot.replaceChildren(h('div', { class: 'row' }, h('button', { type: 'button', class: 'btn ghost mf-cancel', onclick: close }, 'Cancel'), h('button', { type: 'button', class: 'btn', onclick: step2 }, 'Reviewed, continue')));
    };
    const step2 = () => {
      const act = (label, hint, fn) => h('button', { type: 'button', class: 'tx-act', onclick: async (e) => { const b = e.currentTarget; b.disabled = true; try { await fn(); } catch (x) { toast(x.message || 'That did not work.', true); } b.disabled = false; } }, h('b', {}, label), h('span', { class: 'faint small' }, hint));
      body.replaceChildren(
        h('p', { class: 'tx-head' }, 'Reviewed. Choose how to share it'),
        h('div', { class: 'tx-acts' },
          act('Download Markdown', name + '.md, turns, tool summaries, files and the final result', async () => { download(name + '-conversation.md', 'text/markdown', data.markdown); toast('Markdown downloaded.'); }),
          act('Copy Markdown', 'to the clipboard', async () => { await clipboard(data.markdown); toast('Markdown copied.'); }),
          act('Download HTML report', 'one self-contained page with the same redactions', async () => {
            const a = document.createElement('a'); a.setAttribute('href', '/api/agents/' + encodeURIComponent(T.taskId) + '/report?transcript=1&download=1'); a.setAttribute('download', ''); document.body.append(a); a.click(); a.remove(); toast('HTML report downloading.');
          }),
          act('Copy as prompt for another agent', 'the task handoff, redacted, to paste into another session', async () => {
            const p = await api('/api/agents/' + T.taskId + '/transcript?prompt=1');
            await clipboard(p.text || ''); toast('Handoff copied' + (p.redacted ? ' (' + plural(p.redacted, 'item') + ' redacted)' : '') + '. Paste it into the other agent.');
          })));
      foot.replaceChildren(h('div', { class: 'row' }, h('button', { type: 'button', class: 'btn ghost', onclick: step1 }, 'Back'), h('button', { type: 'button', class: 'btn ghost mf-cancel', onclick: close }, 'Done')));
    };
    const modal = h('div', { class: 'modal thread-export', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Export conversation' },
      h('header', {}, h('h2', {}, 'Export conversation'), h('button', { type: 'button', class: 'iconbtn sp mf-cancel', 'aria-label': 'Close', title: 'Close', onclick: close }, icon('x'))), body, foot);
    const bg = h('div', { class: 'modal-bg', onclick: (e) => { if (e.target === bg) close(); } }, modal);
    root.replaceChildren(bg); step1();
  }

  // ---------- wiring ----------
  function attach(f) {
    detach();
    T.feed = f; T.sig = ''; T.turns = []; T.msgs = []; T.sum = null; T.sumAt = 0; T.sumEl = null; T.sumKey = ''; T.curTurn = 0; T.find = null; T.pop = null; T.filter = 'all'; T.hide = false;
    const m = /^#\/(?:task|agent)\/([^/]+)(?:\/m\/(\d+))?/.exec(location.hash) || [];
    T.taskId = m[1] ? decodeURIComponent(m[1]) : ''; T.link = m[2] ? Math.min(+m[2], 1e6) : 0;
    build(f);
    T.mo = new MutationObserver((recs) => { for (const r of recs) { if (r.target.closest && r.target.closest('mark.find-hit, .thread-bar, .thread-sum')) continue; later(); break; } });
    T.mo.observe(f, { childList: true, subtree: true });
    T.bar.addEventListener('keydown', popKeys);
    later();
  }
  function detach() {
    if (T.mo) T.mo.disconnect(); if (T.io) T.io.disconnect();
    clearTimeout(T.timer); clearTimeout(T.linkTimer); T.timer = 0; T.mo = null; T.io = null; T.feed = null; T.find = null; T.pop = null;
  }
  const stage = document.getElementById('stage');
  if (stage) {
    new MutationObserver(() => {
      const f = document.getElementById('feed');
      if (f && f !== T.feed) attach(f); else if (!f && T.feed) detach();
    }).observe(stage, { childList: true });
    const f0 = document.getElementById('feed'); if (f0) attach(f0);
  }

  document.addEventListener('pointerdown', (e) => {
    if (T.pop && !T.pop.contains(e.target) && !T.turnsBtn.contains(e.target)) togglePop(false);
    if (T.bar && ![T.fPop, T.mPop, T.fBtn, T.mBtn].some((x) => x && x.contains(e.target))) closePanels();
  }, true);
  // Ctrl+F or Cmd+F opens the in-app find only when focus is in the chat of a task; anywhere else the browser's find stays.
  document.addEventListener('keydown', (e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || (e.key || '').toLowerCase() !== 'f') return;
    const f = T.feed; if (!f || !f.isConnected || f.offsetParent === null) return;
    const a = document.activeElement; const col = f.parentElement;
    if (!a || !col || !col.contains(a) || a.closest('.modal-bg')) return;
    e.preventDefault(); openFind();
  }, true);
})();
