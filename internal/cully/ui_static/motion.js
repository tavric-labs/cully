// Motion polish, all of it optional and all of it off when motion is reduced (system setting or Preferences):
//  - page transitions: a short cross-fade through the View Transitions API when you follow an in-app link (no API, no fade);
//  - list enter, move and exit for the task rail and the board cards: FLIP, transform and opacity only, 140ms;
//  - a drawn check on success toasts (saved, started, copied);
//  - dashboard numbers count up once when a tile first shows, and again only when its value changes.
// It watches the page and adds to it; it holds no app state. Built with DOM calls only.
(function () {
  'use strict';
  const reduced = () => (window.CullyPrefs ? window.CullyPrefs.reduced() : !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches));
  const raf = window.requestAnimationFrame.bind(window);
  const DUR = 140; // under the 160ms menu duration token
  const EASE = 'cubic-bezier(.2, 0, 0, 1)';

  // ---------- page transitions ----------
  if (document.startViewTransition) document.documentElement.classList.add('has-vt');
  let vt = false;
  document.addEventListener('click', (e) => {
    if (vt || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || reduced() || !document.startViewTransition) return;
    const a = e.target.closest && e.target.closest('a[href^="#/"]');
    if (!a || a.target || a.hasAttribute('download') || a.getAttribute('href') === location.hash) return;
    vt = true;
    try {
      // The listener is added now, not inside the callback: the link's hashchange can fire before the callback runs, and the page then sat frozen for the whole 700ms fallback.
      const drawn = new Promise((res) => {
        // the app draws the new page inside its own hashchange handler, added earlier, so it has run by now. No rAF here: frames are held back until this promise settles, so waiting on one only ever hit the fallback.
        window.addEventListener('hashchange', () => res(), { once: true });
        setTimeout(res, 400); // never hold the old picture: a link that does not change the hash resolves anyway
      });
      const t = document.startViewTransition(() => drawn);
      const clear = () => { vt = false; };
      t.finished.then(clear, clear);
      t.ready.catch(() => { /* skipped: the page is already updated */ });
    } catch (_) { vt = false; }
  }, true);

  // ---------- FLIP for the rail and the board ----------
  const lists = [
    { root: () => document.getElementById('rail'), sel: 'a.item', key: (el) => el.getAttribute('href') },
    { root: () => document.getElementById('board'), sel: '.bcard', key: (el) => { const l = el.querySelector('.bcard-link'); return l ? l.getAttribute('href') : ''; } },
  ];
  const ghosts = document.createElement('div'); ghosts.className = 'flip-ghosts'; ghosts.setAttribute('aria-hidden', 'true');
  function track(def) {
    const root = def.root(); if (!root) { setTimeout(() => track(def), 500); return; }
    let seen = new Map(); let primed = false; let queued = false;
    const snap = () => {
      const m = new Map();
      for (const el of root.querySelectorAll(def.sel)) { const k = def.key(el); if (k && el.getClientRects().length) { const r = el.getBoundingClientRect(); m.set(k, { top: r.top, left: r.left, height: r.height, width: r.width }); } }
      return m;
    };
    const run = () => {
      queued = false;
      const now = snap();
      if (primed && !reduced() && !document.hidden && now.size < 80) {
        let moved = 0, born = 0;
        for (const el of root.querySelectorAll(def.sel)) {
          const k = def.key(el); const was = seen.get(k); const at = now.get(k); if (!at) continue;
          if (was) {
            const dy = was.top - at.top, dx = was.left - at.left;
            if ((Math.abs(dy) > 1 || Math.abs(dx) > 1) && moved++ < 40 && el.animate) el.animate([{ transform: 'translate(' + dx + 'px,' + dy + 'px)' }, { transform: 'none' }], { duration: DUR, easing: EASE });
          } else if (born++ < 6 && el.animate) el.animate([{ opacity: 0, transform: 'translateY(6px)' }, { opacity: 1, transform: 'none' }], { duration: DUR, easing: EASE });
        }
        // a card that left fades out where it was (a clone, so the real list is never held up)
        let gone = 0;
        for (const [k, r] of seen) {
          if (now.has(k) || gone >= 3 || r.top > window.innerHeight || r.top + r.height < 0) continue;
          const g = document.createElement('div'); g.className = 'flip-ghost';
          g.style.setProperty('--gt', r.top + 'px'); g.style.setProperty('--gl', r.left + 'px'); g.style.setProperty('--gw', r.width + 'px'); g.style.setProperty('--gh', r.height + 'px');
          if (!ghosts.isConnected) document.body.append(ghosts);
          ghosts.append(g); gone++;
          if (g.animate) g.animate([{ opacity: .7 }, { opacity: 0, transform: 'scale(.97)' }], { duration: DUR, easing: EASE }).finished.then(() => g.remove(), () => g.remove()); else g.remove();
        }
      }
      seen = now; primed = primed || now.size > 0;
    };
    // Measure before the next paint after a change, but the "first" positions are the ones measured after the previous change.
    new MutationObserver(() => { if (!queued) { queued = true; raf(run); } }).observe(root, { childList: true, subtree: true });
    window.addEventListener('resize', () => { seen = snap(); });
    const first = () => { seen = snap(); primed = seen.size > 0; };
    setTimeout(first, 600);
  }
  // the page's views swap with the route, so a list is also re-measured when its view is shown
  for (const d of lists) track(d);

  // ---------- a drawn check on success toasts ----------
  const NS = 'http://www.w3.org/2000/svg';
  const toasts = document.getElementById('toasts');
  if (toasts) new MutationObserver((muts) => {
    for (const m of muts) for (const n of m.addedNodes) {
      if (n.nodeType !== 1 || !n.classList.contains('toast') || n.classList.contains('bad') || n.classList.contains('urgent') || n.querySelector('.toast-check')) continue;
      const svg = document.createElementNS(NS, 'svg');
      svg.setAttribute('viewBox', '0 0 24 24'); svg.setAttribute('class', 'toast-check'); svg.setAttribute('aria-hidden', 'true');
      const p = document.createElementNS(NS, 'path'); p.setAttribute('d', 'M5 12.5l4.5 4.5L19 7.5'); p.setAttribute('pathLength', '1');
      svg.append(p); n.prepend(svg);
    }
  }).observe(toasts, { childList: true });

  // ---------- numbers count up ----------
  const known = new Map(); // tile label -> last value shown
  const NUM = /^([^\d-]*)(\d[\d,]*(?:\.\d+)?)([^\d]*)$/;
  function count(b, label) {
    const m = NUM.exec(b.textContent.trim()); if (!m) return;
    const to = parseFloat(m[2].replace(/,/g, '')); const decimals = (m[2].split('.')[1] || '').length; const commas = m[2].includes(',');
    const prev = known.has(label) ? known.get(label) : 0;
    known.set(label, to);
    if (prev === to || reduced() || !isFinite(to) || Math.abs(to - prev) < 1) return;
    const fmt = (v) => { const s = v.toFixed(decimals); return m[1] + (commas ? Number(s).toLocaleString('en-US', { minimumFractionDigits: decimals, maximumFractionDigits: decimals }) : s) + m[3]; };
    const final = b.textContent; const t0 = performance.now(); const ms = 420;
    const step = (t) => {
      const k = Math.min(1, (t - t0) / ms); const e = 1 - Math.pow(1 - k, 3);
      b.textContent = k >= 1 ? final : fmt(prev + (to - prev) * e);
      if (k < 1 && b.isConnected) raf(step); else b.textContent = final;
    };
    raf(step);
  }
  const dash = document.getElementById('view-dashboard');
  if (dash) new MutationObserver((muts) => {
    for (const m of muts) for (const n of m.addedNodes) {
      if (n.nodeType !== 1) continue;
      const tiles = n.matches('.kpi') ? [n] : [...n.querySelectorAll('.kpi')];
      for (const t of tiles) { const b = t.querySelector('.kpi-v > b'); const l = t.querySelector(':scope > span'); if (b && l) count(b, l.textContent); }
    }
  }).observe(dash, { childList: true, subtree: true });
})();
