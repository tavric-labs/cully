// Accessibility and keyboard layer. It adds behaviour to what app.js renders instead of changing how
// each view is built: focus handling for dialogs, popovers and menus, one h1 and a document title per
// view, the skip link, and alerts for error text. Built with DOM calls only. The command palette
// (palette.js) manages its own focus and is left alone here.
(function () {
  'use strict';
  const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])';
  const shown = (el) => el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden';
  const focusables = (root) => [...root.querySelectorAll(FOCUSABLE)].filter(shown);
  const typing = (t) => !!t && (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable);

  // ---------- reduced motion: scripted smooth scrolling honours it too ----------
  const calm = window.matchMedia ? window.matchMedia('(prefers-reduced-motion: reduce)') : null;
  if (calm) {
    for (const name of ['scrollTo', 'scrollBy', 'scrollIntoView']) {
      const orig = Element.prototype[name];
      Element.prototype[name] = function (a, ...rest) {
        if (calm.matches && a && typeof a === 'object' && a.behavior === 'smooth') a = Object.assign({}, a, { behavior: 'auto' });
        return orig.call(this, a, ...rest);
      };
    }
  }

  // ---------- focus history: where was focus before an overlay opened ----------
  const history = [];
  document.addEventListener('focusin', (e) => {
    history.push(new WeakRef(e.target)); // weak: a strong reference kept the last twelve focused elements, and the whole removed page around each, alive
    if (history.length > 12) history.shift();
  }, true);
  const openerFor = (root) => { for (let i = history.length - 1; i >= 0; i--) { const el = history[i].deref(); if (el && el.isConnected && !root.contains(el)) return el; } return null; };

  // ---------- dialogs: .modal-bg holds a role=dialog; popovers: role=menu and the inbox ----------
  const dialogs = []; // { root, opener }
  const pops = [];    // { root, opener }
  const isDialogRoot = (n) => n.nodeType === 1 && n.matches('.modal-bg') && !n.matches('.cmdk-bg');
  const isPopRoot = (n) => n.nodeType === 1 && n.matches('[role="menu"], .inboxpop');
  const collect = (nodes, test) => {
    const out = [];
    for (const n of nodes) {
      if (n.nodeType !== 1) continue;
      if (test(n)) out.push(n);
      else if (n.firstElementChild && n.querySelectorAll) for (const m of n.querySelectorAll('.modal-bg, [role="menu"], .inboxpop')) if (test(m)) out.push(m);
    }
    return out;
  };

  function labelDialog(root) {
    const dlg = root.matches('[role="dialog"]') ? root : root.querySelector('[role="dialog"]');
    if (!dlg) return;
    if (!dlg.hasAttribute('aria-modal')) dlg.setAttribute('aria-modal', 'true');
    if (!dlg.getAttribute('aria-label') && !dlg.getAttribute('aria-labelledby')) {
      const hd = dlg.querySelector('h1, h2, h3');
      if (hd) { if (!hd.id) hd.id = 'dlg-h-' + Math.random().toString(36).slice(2, 8); dlg.setAttribute('aria-labelledby', hd.id); }
    }
    if (!dlg.hasAttribute('tabindex')) dlg.setAttribute('tabindex', '-1');
  }
  function focusInto(root, prefer) {
    if (root.contains(document.activeElement) && document.activeElement !== root) return;
    const dlg = root.querySelector('[role="dialog"]') || root;
    const f = focusables(dlg);
    const pick = dlg.querySelector('[autofocus]') || f.find((x) => /^(INPUT|TEXTAREA|SELECT)$/.test(x.tagName) && x.type !== 'checkbox' && x.type !== 'radio') || (prefer && f.find(prefer)) || f[0];
    (pick || dlg).focus({ preventScroll: true });
  }
  // A page redraw can replace the button that opened an overlay while the overlay is open. The opener is then
  // described (tag, name, and which of its twins) so the same control in the new draw can take focus back; failing
  // that, focus goes to the page heading rather than to the body.
  const nameOf = (el) => el.getAttribute('aria-label') || el.getAttribute('title') || (el.textContent || '').trim().slice(0, 40);
  const sigOf = (el) => (el && el.isConnected ? { tag: el.tagName, name: nameOf(el), nth: [...document.querySelectorAll(el.tagName)].filter((x) => nameOf(x) === nameOf(el)).indexOf(el) } : null);
  function findBySig(sig) {
    if (!sig || !sig.name) return null;
    const same = [...document.querySelectorAll(sig.tag)].filter((x) => nameOf(x) === sig.name && shown(x));
    return same[sig.nth] || same[0] || null;
  }
  function restoreFocus(opener, sig) {
    const a = document.activeElement;
    if (a && a !== document.body && a.isConnected) return; // focus already moved somewhere real
    const landed = () => document.activeElement && document.activeElement !== document.body;
    if (opener && opener.isConnected && shown(opener)) { opener.focus({ preventScroll: true }); if (landed()) return; }
    if (opener && opener.closest && opener.closest('#statuspop')) { const sb = document.getElementById('statusbtn'); if (sb) { sb.focus({ preventScroll: true }); if (landed()) return; } } // a control inside the closed status popover: its button is the stable place
    const twin = findBySig(sig);
    if (twin) { twin.focus({ preventScroll: true }); if (landed()) return; }
    // the opener is disabled now (a Draft it button after its text was used): the field beside it is the stable place
    const near = opener && opener.isConnected && opener.parentElement ? focusables(opener.parentElement).find((x) => x !== opener) : null;
    if (near) { near.focus({ preventScroll: true }); if (landed()) return; }
    const main = viewEl && viewEl();
    const hd = main && main.querySelector('.a11y-h1, h1, [role="heading"][aria-level="1"], h2');
    if (hd) { if (!hd.hasAttribute('tabindex')) hd.setAttribute('tabindex', '-1'); hd.focus({ preventScroll: true }); }
  }

  // Choosing a tab or a section link from the keyboard redraws it. Focus stays on that control (its twin in the new draw)
  // instead of falling to the page or jumping to the heading, so the next arrow key or Enter still works from there.
  const KEEP = '[role="tab"], .seg button, .hnav a, .panels a, .actp, .pills .pill';
  let keep = null;
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' && e.key !== ' ') { return; }
    let t = e.target && e.target.closest ? e.target.closest(KEEP) : null;
    if (!t && e.target && e.target.tagName === 'BUTTON' && /^(refresh|check now)$/i.test(nameOf(e.target))) t = e.target; // a redraw in place keeps the button under the keyboard
    keep = t ? { sig: sigOf(t), at: Date.now() } : null;
  }, true);
  function keepFocus() {
    if (!keep) return;
    if (Date.now() - keep.at > 1500) { keep = null; return; }
    const a = document.activeElement;
    if (a && a !== document.body && a.isConnected) return;
    const el = findBySig(keep.sig);
    if (el) el.focus({ preventScroll: true });
  }

  function onDom(muts) {
    keepFocus();
    const removed = [], added = [];
    for (const m of muts) { for (const n of m.removedNodes) removed.push(n); for (const n of m.addedNodes) added.push(n); }

    // the permission question was answered and its card is gone: focus goes to the message box, not the top of the page
    if (removed.some((n) => n.nodeType === 1 && (n.matches('[role="alertdialog"]') || n.querySelector('[role="alertdialog"]')))) {
      setTimeout(() => {
        const a = document.activeElement;
        if (a && a !== document.body && a.isConnected) return;
        const ta = document.querySelector('#composer textarea');
        if (ta && shown(ta)) ta.focus({ preventScroll: true });
      }, 60);
    }
    // a key hint drawn inside a button (Allow once y, Queue Alt+Enter) is not part of the button's name: it becomes aria-keyshortcuts
    for (const n of added) {
      if (n.nodeType !== 1) continue;
      for (const k of (n.matches('button kbd') ? [n] : n.querySelectorAll ? n.querySelectorAll('button kbd') : [])) {
        if (k.hasAttribute('aria-hidden')) continue;
        const btn = k.closest('button'); const t = (k.textContent || '').trim();
        const named = { Esc: 'Escape', '\u2325\u21b5': 'Alt+Enter', '\u21b5': 'Enter', '\u21e7\u21b5': 'Shift+Enter' }[t] || t;
        k.setAttribute('aria-hidden', 'true');
        if (btn && named && !btn.hasAttribute('aria-keyshortcuts')) btn.setAttribute('aria-keyshortcuts', named);
        else if (btn && named) btn.setAttribute('aria-keyshortcuts', btn.getAttribute('aria-keyshortcuts') + ' ' + named);
      }
    }

    // dialogs
    const gone = dialogs.filter((d) => !d.root.isConnected);
    for (const d of gone) dialogs.splice(dialogs.indexOf(d), 1);
    const addedDialogs = collect(added, isDialogRoot);
    for (const root of addedDialogs) {
      if (dialogs.some((d) => d.root === root)) continue;
      // a re-render replaces the dialog: keep the original opener
      const inherited = gone.length ? gone[gone.length - 1].opener : null;
      { const op = inherited || openerFor(root); dialogs.push({ root, opener: op, sig: (gone.length && gone[gone.length - 1].sig) || sigOf(op) }); }
      labelDialog(root);
      focusInto(root);
    }
    if (gone.length && !addedDialogs.length) restoreFocus(gone[gone.length - 1].opener, gone[gone.length - 1].sig);

    // popovers and menus
    const gonePops = pops.filter((d) => !d.root.isConnected);
    for (const d of gonePops) pops.splice(pops.indexOf(d), 1);
    const addedPops = collect(added, isPopRoot);
    for (const root of addedPops) {
      if (pops.some((d) => d.root === root)) continue;
      { const op = (gonePops.length ? gonePops[gonePops.length - 1].opener : null) || openerFor(root); pops.push({ root, opener: op, sig: (gonePops.length && gonePops[gonePops.length - 1].sig) || sigOf(op) }); }
      const items = focusables(root);
      if (items.length && !root.contains(document.activeElement)) items[0].focus({ preventScroll: true });
    }
    if (gonePops.length && !addedPops.length) restoreFocus(gonePops[gonePops.length - 1].opener, gonePops[gonePops.length - 1].sig);

    // alerts, menu state and status dots inside pills
    for (const n of added) {
      if (n.nodeType !== 1) continue;
      for (const e of (n.matches('.err') ? [n] : []).concat(n.firstElementChild ? [...n.querySelectorAll('.err')] : [])) if (!e.hasAttribute('role')) e.setAttribute('role', 'alert');
      for (const d of (n.matches('details.menu') ? [n] : []).concat(n.firstElementChild ? [...n.querySelectorAll('details.menu')] : [])) syncMenu(d);
      for (const e of (n.matches('.pill > .dot') ? [n] : []).concat(n.firstElementChild ? [...n.querySelectorAll('.pill > .dot')] : [])) { e.setAttribute('aria-hidden', 'true'); e.removeAttribute('role'); e.removeAttribute('aria-label'); e.removeAttribute('title'); }
    }
    queueHeading();
  }

  // Tab stays inside the topmost dialog; Esc falls back to the dialog's own close controls
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Tab' || e.defaultPrevented || document.querySelector('.cmdk-bg')) return;
    const top = dialogs[dialogs.length - 1];
    if (!top || !top.root.isConnected) return;
    const dlg = top.root.querySelector('[role="dialog"]') || top.root;
    const f = focusables(dlg);
    if (!f.length) { e.preventDefault(); dlg.focus(); return; }
    const a = document.activeElement;
    if (!dlg.contains(a) || a === dlg) { e.preventDefault(); (e.shiftKey ? f[f.length - 1] : f[0]).focus(); return; }
    if (e.shiftKey && a === f[0]) { e.preventDefault(); f[f.length - 1].focus(); }
    else if (!e.shiftKey && a === f[f.length - 1]) { e.preventDefault(); f[0].focus(); }
  }, true);

  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || e.defaultPrevented || document.querySelector('.cmdk-bg')) return;
    const top = dialogs[dialogs.length - 1];
    const pop = pops[pops.length - 1];
    setTimeout(() => {
      if (pop && pop.root.isConnected) {
        const o = pop.opener; // a toggle button closes its own popover
        if (o && o.isConnected && (o.hasAttribute('aria-haspopup') || o.hasAttribute('aria-expanded'))) o.click();
        else pop.root.remove();
        return;
      }
      if (top && top.root.isConnected && !top.root.hasAttribute('data-keep')) {
        const dlg = top.root.querySelector('[role="dialog"]') || top.root;
        const close = [...dlg.querySelectorAll('button')].find((b) => /^(close|cancel|done|dismiss|not now|no)$/i.test((b.getAttribute('aria-label') || b.textContent || '').trim()));
        if (close) close.click(); else top.root.click(); // the backdrop handler closes when the target is the backdrop
      }
    }, 0);
  });

  // ---------- tablists: arrow keys, Home and End move between the tabs (Tab still reaches each one; Enter or Space picks it) ----------
  document.addEventListener('keydown', (e) => {
    const t = e.target;
    if (!t || !t.closest || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    if (t.getAttribute('role') !== 'tab') return;
    const list = t.closest('[role="tablist"]'); if (!list) return;
    const vertical = list.getAttribute('aria-orientation') === 'vertical';
    const prev = vertical ? 'ArrowUp' : 'ArrowLeft', next = vertical ? 'ArrowDown' : 'ArrowRight';
    if (![prev, next, 'Home', 'End'].includes(e.key)) return;
    const tabs = [...list.querySelectorAll('[role="tab"]')].filter((x) => shown(x) && !x.disabled && x.getAttribute('aria-disabled') !== 'true');
    const i = tabs.indexOf(t); if (i < 0 || tabs.length < 2) return;
    e.preventDefault();
    const to = e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : e.key === next ? (i + 1) % tabs.length : (i - 1 + tabs.length) % tabs.length;
    tabs[to].focus();
  });

  // ---------- details.menu: Esc closes and returns to the summary; arrows move; state is exposed ----------
  function syncMenu(d) {
    const s = d.querySelector(':scope > summary'); if (!s) return;
    s.setAttribute('aria-haspopup', 'true');
    s.setAttribute('aria-expanded', d.open ? 'true' : 'false');
  }
  document.addEventListener('toggle', (e) => { if (e.target.matches && e.target.matches('details.menu')) syncMenu(e.target); }, true);
  const menuItems = (d) => focusables(d).filter((x) => x.tagName !== 'SUMMARY' || x.parentElement !== d);
  document.addEventListener('keydown', (e) => {
    const d = e.target.closest && e.target.closest('details.menu');
    if (!d) return;
    const summary = d.querySelector(':scope > summary');
    if (e.key === 'Escape' && d.open) { e.preventDefault(); e.stopPropagation(); d.open = false; if (summary) summary.focus(); return; }
    if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && e.target === summary) {
      e.preventDefault();
      if (!d.open) d.open = true;
      setTimeout(() => { const f = menuItems(d); const t = e.key === 'ArrowDown' ? f[0] : f[f.length - 1]; if (t) t.focus(); }, 0);
      return;
    }
    if (d.open && e.target !== summary && ['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key) && !typing(e.target)) {
      const f = menuItems(d); if (!f.length) return;
      e.preventDefault();
      const i = f.indexOf(e.target);
      const n = e.key === 'Home' ? 0 : e.key === 'End' ? f.length - 1 : e.key === 'ArrowDown' ? (i + 1) % f.length : (i - 1 + f.length) % f.length;
      f[n].focus();
    }
  }, true);
  document.addEventListener('focusout', (e) => {
    const d = e.target.closest && e.target.closest('details.menu[open]');
    if (d && e.relatedTarget && !d.contains(e.relatedTarget)) {
      // A label's pointer activation can briefly focus the surrounding main before
      // forwarding focus to its checkbox. Let that default action finish first.
      setTimeout(() => { if (d.isConnected && !d.contains(document.activeElement)) d.open = false; }, 0);
    }
  });

  // ---------- role=menu popovers: arrow keys between items ----------
  document.addEventListener('keydown', (e) => {
    const m = e.target.closest && e.target.closest('[role="menu"]');
    if (!m || e.ctrlKey || e.metaKey || e.altKey || typing(e.target) || !['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
    const f = focusables(m); if (!f.length) return;
    e.preventDefault();
    const i = f.indexOf(e.target);
    f[e.key === 'Home' ? 0 : e.key === 'End' ? f.length - 1 : e.key === 'ArrowDown' ? (i + 1) % f.length : (i - 1 + f.length) % f.length].focus();
  }, true);

  // ---------- views: one h1, a title and a labelled landmark per route, focus to the heading ----------
  const NAMES = { '': 'New task', tasks: 'Tasks', task: 'Task', board: 'Board', inbox: 'Inbox', memory: 'Memory', sessions: 'Sessions', session: 'Session', live: 'Session', agents: 'Agents', teammates: 'Teammates', harness: 'Harness', improve: 'Improve Cully', setup: 'Setup', preferences: 'Preferences', dashboard: 'Dashboard' };
  const routeKey = () => (location.hash.replace(/^#\/?/, '').split('/')[0] || '');
  const viewEl = () => document.querySelector('main.view:not([hidden])');
  let lastKey = null, wantFocus = false, timer = null, focusUntil = 0, focusedOnce = false;

  function pageHeading(main) {
    const vis = (x) => x.getClientRects().length > 0;
    const own = (x) => !x.closest('.msg, .feed, .sidebody, .modal-bg') && !x.classList.contains('md-h'); // headings written by an agent are content, never the page heading
    const h1 = [...main.querySelectorAll('h1:not(.a11y-h1)')].find((x) => vis(x) && own(x));
    const h2 = h1 ? null : [...main.querySelectorAll('h2')].find((x) => vis(x) && own(x));
    const stale = main.querySelector(':scope > .a11y-h1');
    if ((h1 || h2) && stale) stale.remove();
    if (h1) return h1;
    if (h2) { h2.setAttribute('role', 'heading'); h2.setAttribute('aria-level', '1'); return h2; }
    let h = main.querySelector(':scope > .a11y-h1');
    if (!h) { h = document.createElement('h1'); h.className = 'a11y-h1 visually-hidden'; main.prepend(h); }
    h.textContent = NAMES[routeKey()] || 'Cully';
    return h;
  }
  function applyHeading() {
    timer = null;
    const main = viewEl(); if (!main) return;
    const key = location.hash;
    const heading = pageHeading(main);
    const lost = heading && !heading.classList.contains('a11y-h1') && /^page not found/i.test(heading.textContent.trim()); // a missing page keeps its own title, whichever section it was under
    let name = (lost && 'Page not found') || (/^(task|session|live)$/.test(routeKey()) && heading && !heading.classList.contains('a11y-h1') && heading.textContent.trim()) || NAMES[routeKey()] || (!(routeKey() in NAMES) && heading && heading.textContent.trim()) || 'Cully';
    { // a section with sub-pages names the sub-page too, so the tab title and landmark tell Savings from Advisor
      const k = routeKey();
      const sub = k === 'dashboard' && heading && !heading.classList.contains('a11y-h1') ? heading.textContent.trim()
        : k === 'harness' ? ((main.querySelector('.hnav [aria-current="page"]') || {}).textContent || '').replace(/\d+$/, '').trim()
        : k === 'improve' ? ((main.querySelector('[role="tab"][aria-selected="true"]') || {}).textContent || '').trim() : '';
      if (sub && sub !== name) name = name + ': ' + sub;
    }
    main.setAttribute('aria-label', name);
    if (window.cullyViewTitle !== name + ' · ') {
      window.cullyViewTitle = name + ' · '; // app.js puts this in front of "Cully" whenever it rewrites the title
      document.title = document.title.replace(/^(\(\d+\) (?:needs you|new): |● |\(\d+\)\s)?.*$/, (all, n) => (n || '') + window.cullyViewTitle + 'Cully');
    }
    if (wantFocus) {
      // the view is still rendering for a moment: put focus on the heading, and again if a re-render drops it
      const a = document.activeElement;
      const lost = !a || a === document.body || !a.isConnected || !shown(a);
      const origin = a && !main.contains(a);
      const inside = a && a !== document.body && main.contains(a) && typing(a);
      const overlay = document.querySelector('.modal-bg, .cmdk-bg');
      if (Date.now() > focusUntil || userMoved) wantFocus = false;
      else if (!inside && !overlay && (lost || (origin && !focusedOnce))) { heading.setAttribute('tabindex', '-1'); heading.focus({ preventScroll: true }); focusedOnce = true; }
    }
    lastKey = key;
  }
  function queueHeading() { if (!timer) timer = setTimeout(applyHeading, 120); }
  // Once the person has moved focus themselves after a route change (a key or click, then focus landing somewhere), the
  // page must not pull it back to the heading when its timer fires.
  let navAt = 0, lastInput = 0, userMoved = false;
  for (const ev of ['keydown', 'pointerdown']) document.addEventListener(ev, () => { lastInput = Date.now(); }, true);
  document.addEventListener('focusin', (e) => { if (wantFocus && lastInput > navAt && Date.now() - lastInput < 600 && e.target !== document.body) userMoved = true; }, true);
  window.addEventListener('hashchange', () => { wantFocus = true; focusedOnce = false; userMoved = false; navAt = Date.now(); focusUntil = Date.now() + 2500; queueHeading(); setTimeout(queueHeading, 2600); });

  // ---------- skip link ----------
  const skip = document.getElementById('skiplink');
  if (skip) skip.addEventListener('click', (e) => {
    e.preventDefault();
    const main = viewEl(); if (!main) return;
    const t = main.querySelector('.a11y-h1, h1, [role="heading"][aria-level="1"]') || main;
    if (!t.hasAttribute('tabindex')) t.setAttribute('tabindex', '-1');
    t.focus();
  });

  // html.kbd marks that the keyboard is being used: only then does a page heading show a focus ring after a route change
  document.addEventListener('keydown', (e) => { if (e.key === 'Tab' || e.key.startsWith('Arrow')) document.documentElement.classList.add('kbd'); }, true);
  document.addEventListener('pointerdown', () => document.documentElement.classList.remove('kbd'), true);

  new MutationObserver(onDom).observe(document.body, { childList: true, subtree: true });
  for (const d of document.querySelectorAll('details.menu')) syncMenu(d);
  queueHeading();
})();
