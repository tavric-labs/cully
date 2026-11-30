// The app shell: the header never overflows (priority collapse), the status chips live in one popover,
// the page shows a branded skeleton until the app has drawn, and the favicon follows what needs you.
// It adds behaviour to markup that index.html and app.js already render; it holds no app state.
(function () {
  'use strict';
  const $ = (id) => document.getElementById(id);
  const top = document.querySelector('header.top');
  if (!top) return;
  const raf = window.requestAnimationFrame ? window.requestAnimationFrame.bind(window) : (f) => setTimeout(f, 16);

  const iconLink = document.querySelector('link[rel="icon"]');
  let iconNow = '';
  // ---------- status: one chip for the server, the memory sign-in and the pause switch ----------
  const sbtn = $('statusbtn'), spop = $('statuspop'), swrap = $('statuswrap');
  function statusSummary() {
    const live = $('live'), chip = $('mcpchip'), pause = $('pausebtn'), banner = $('banner');
    const down = !!live && live.classList.contains('down');
    const expired = !!banner && !banner.hidden && banner.classList.contains('expired');
    const sign = !!chip && !chip.hidden && chip.classList.contains('warn');
    const paused = !!pause && !pause.hidden && pause.classList.contains('on');
    const parts = [down ? 'The Cully server is not reachable.' : 'Connected to the Cully server.'];
    if (expired) parts.push('This page is signed out.');
    if (sign) parts.push('The Cully MCP needs sign-in.');
    if (paused) parts.push('New work is paused.');
    if (down) return { tone: 'bad', label: 'Offline', parts };
    if (expired) return { tone: 'bad', label: 'Signed out', parts };
    if (sign) return { tone: 'warn', label: 'Sign in', parts };
    if (paused) return { tone: 'warn', label: 'Paused', parts };
    return { tone: 'ok', label: 'Live', parts };
  }
  function drawStatus() {
    if (!sbtn) return;
    const s = statusSummary();
    if (sbtn.dataset.tone !== s.tone) sbtn.dataset.tone = s.tone;
    const l = sbtn.querySelector('.slbl');
    if (l && l.textContent !== s.label) l.textContent = s.label;
    const name = 'Status: ' + s.label + '. ' + s.parts.join(' ');
    if (sbtn.getAttribute('aria-label') !== name) sbtn.setAttribute('aria-label', name);
    setFavicon(s.tone === 'bad' ? 'off' : null);
  }
  function closeStatus(refocus) {
    if (!spop || spop.hidden) return;
    spop.hidden = true; sbtn.setAttribute('aria-expanded', 'false');
    document.removeEventListener('click', onOutside, true);
    if (refocus) sbtn.focus();
  }
  function onOutside(e) { if (!swrap.contains(e.target)) closeStatus(false); }
  if (sbtn && spop) {
    sbtn.addEventListener('click', () => {
      if (!spop.hidden) { closeStatus(false); return; }
      spop.hidden = false; sbtn.setAttribute('aria-expanded', 'true');
      document.addEventListener('click', onOutside, true);
      drawStatus();
    });
    swrap.addEventListener('keydown', (e) => { if (e.key === 'Escape' && !spop.hidden) { e.preventDefault(); e.stopPropagation(); closeStatus(true); } });
    swrap.addEventListener('focusout', (e) => { if (!spop.hidden && e.relatedTarget && !swrap.contains(e.relatedTarget)) closeStatus(false); });
    // the memory sign-in opens a dialog: the popover has done its job
    $('mcpchip').addEventListener('click', () => closeStatus(false));
    window.addEventListener('hashchange', () => closeStatus(false));
    const watch = new MutationObserver(drawStatus);
    for (const id of ['live', 'mcpchip', 'pausebtn', 'banner']) { const el = $(id); if (el) watch.observe(el, { attributes: true, attributeFilter: ['class', 'hidden'], childList: id === 'live', characterData: id === 'live', subtree: id === 'live' }); }
    drawStatus();
  }

  // ---------- favicon: the mark, with an amber dot when something needs you and a red one when the server is gone ----------
  function setFavicon(force) {
    if (!iconLink) return;
    const need = /^\(\d+\)/.test(document.title) ? 'attn' : '';
    const want = force || need;
    if (want === iconNow) return;
    iconNow = want;
    iconLink.setAttribute('href', want === 'off' ? '/favicon-off.svg' : want === 'attn' ? '/favicon-attn.svg' : '/favicon.svg');
  }
  const titleEl = document.querySelector('title');
  if (titleEl) new MutationObserver(() => { const s = sbtn && sbtn.dataset.tone === 'bad'; setFavicon(s ? 'off' : null); }).observe(titleEl, { childList: true, characterData: true, subtree: true });

  // ---------- header fit: when the row would overflow, lower-priority items fold away, in order ----------
  // 1 search shows its icon only, 2 the inbox shows its count only, then the Dashboard, Agents, Sessions and Board links move into More, in that order.
  const STEPS = ['c-search', 'c-inbox', 'c-dashboard', 'c-team', 'c-sessions', 'c-board'];
  let fitting = false, again = false;
  function fit() {
    if (fitting) { again = true; return; }
    fitting = true;
    top.classList.remove(...STEPS);
    for (const s of ['', ...STEPS]) {
      if (s) top.classList.add(s);
      if (top.scrollWidth <= top.clientWidth) break;
    }
    syncNav();
    fitting = false;
    if (again) { again = false; queueFit(); }
  }
  let fitQueued = false;
  function queueFit() { if (fitQueued) return; fitQueued = true; raf(() => { fitQueued = false; fit(); }); }
  // More lights up when the current page's own link has folded into it, and the folded Sessions link shows its badge
  function syncNav() {
    const more = $('navmore'); if (!more) return;
    const d = top.querySelector('.navdup.active');
    const folded = !!d && top.classList.contains('c-' + d.dataset.route);
    // the folded link's page is open: More lights up the way it does for Agents or Setup
    if (folded) { if (!more.classList.contains('active')) { more.classList.add('active'); more.dataset.fold = '1'; } }
    else if (more.dataset.fold && !more.querySelector('.navpop a.active:not(.navdup)')) { more.classList.remove('active'); delete more.dataset.fold; }
    // the folded Sessions link keeps its count: it shows in the popover and rides on More's badge
    const b = $('sbadge'), b2 = $('sbadge2'), db = $('dbadge'), db2 = $('dbadge2'), mb = $('morebadge');
    for (const [from, to] of [[b, b2], [db, db2]]) if (from && to) { if (to.hidden !== from.hidden) to.hidden = from.hidden; if (to.textContent !== from.textContent) to.textContent = from.textContent; }
    if (mb && b && db) {
      const num = (x) => (x.hidden ? 0 : parseInt(x.textContent, 10) || 0);
      const total = (top.classList.contains('c-dashboard') ? num(db) : 0) + (top.classList.contains('c-sessions') ? num(b) : 0);
      if (mb.hidden !== (total === 0)) mb.hidden = total === 0;
      if (total && mb.textContent !== String(total)) mb.textContent = String(total);
    }
  }
  if (window.ResizeObserver) new ResizeObserver(queueFit).observe(top);
  window.addEventListener('resize', queueFit);
  new MutationObserver((muts) => { if (muts.some((m) => m.target !== top)) queueFit(); }).observe(top, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ['hidden', 'class'] });
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(queueFit);
  fit();

  // ---------- boot skeleton: shown by markup and CSS alone, gone once a view has drawn ----------
  const boot = $('boot');
  if (boot) {
    const drawn = () => {
      // Signed out or offline on the very first load: nothing else will draw, so let the banner that explains it show.
      const bn = $('banner');
      if (bn && !bn.hidden && (bn.classList.contains('expired') || bn.classList.contains('offline'))) return true;
      const main = document.querySelector('main.view:not([hidden])');
      if (!main) return false;
      for (const part of main.querySelectorAll('#stage, #rail, .boardwrap, #panel')) if ([...part.children].some((c) => !c.classList.contains('a11y-h1'))) return true;
      return false;
    };
    let gone = false;
    const done = () => {
      if (gone) return; gone = true; mo.disconnect();
      boot.classList.add('leaving');
      setTimeout(() => boot.remove(), 220);
    };
    const mo = new MutationObserver(() => { if (drawn()) done(); });
    mo.observe(document.body, { childList: true, subtree: true });
    if (drawn()) done(); else setTimeout(done, 12000);
  }
})();
