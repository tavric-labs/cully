// Form and dialog behaviour shared by every modal. app.js builds each dialog; this layer gives them one footer
// (Cancel on the left, the main action on the right, always in view), asks before closing a form that has edits,
// lets Enter submit a single-line field, and puts a visible label on any field that only had an aria-label.
// Built with DOM calls only; it never reads what is typed beyond comparing it with the value at open.
(function () {
  'use strict';
  const FORM = '.modal-bg:not(.cmdk-bg)';
  const fieldsOf = (m) => [...m.querySelectorAll('input:not([type="hidden"]):not([type="file"]), textarea, select')];
  const valueOf = (el) => (el.type === 'checkbox' || el.type === 'radio' ? String(el.checked) : el.value);
  let seq = 0;

  // The row of action buttons at the end of the body moves into a footer that sticks to the bottom of the dialog.
  function footer(modal) {
    if (modal.querySelector(':scope > .mfoot') || modal.dataset.footer === 'off') return;
    const body = modal.querySelector(':scope > .mbody'); const head = modal.querySelector(':scope > header');
    if (!body || !head) return;
    const cancel = [...head.querySelectorAll('button')].find((b) => /^cancel$/i.test(b.textContent.trim()));
    const last = body.lastElementChild;
    if (!cancel || !last || !last.matches('.row') || !last.querySelector('.btn')) return;
    const foot = document.createElement('footer'); foot.className = 'mfoot';
    const prev = last.previousElementSibling;
    if (prev && prev.matches('.err')) foot.append(prev);
    cancel.className = 'btn ghost mf-cancel'; cancel.removeAttribute('title');
    last.prepend(cancel);
    const x = document.createElement('button'); x.type = 'button'; x.className = 'iconbtn sp mf-cancel'; x.setAttribute('aria-label', 'Close'); x.title = 'Close';
    { // the close icon is built with DOM calls, never from a string of markup
      const ns = 'http://www.w3.org/2000/svg'; const svg = document.createElementNS(ns, 'svg'); const path = document.createElementNS(ns, 'path');
      for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '16'], ['height', '16'], ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '2'], ['stroke-linecap', 'round'], ['aria-hidden', 'true']]) svg.setAttribute(k, v);
      path.setAttribute('d', 'M6 6l12 12M18 6L6 18'); svg.append(path); x.append(svg);
    }
    x.addEventListener('click', () => cancel.click()); // goes through the same Cancel, and so the same question about edits
    head.append(x);
    foot.append(last);
    modal.append(foot);
  }

  // Every text field, textarea and select gets a label people can see; a placeholder or aria-label alone is not one.
  function labels(modal) {
    for (const el of fieldsOf(modal)) {
      if (el.type === 'checkbox' || el.type === 'radio' || el.closest('label, .toolgroup, .discardbar')) continue;
      if (el.labels && el.labels.length) continue;
      const text = el.getAttribute('aria-label'); if (!text) continue;
      if (el.closest('.row') && el.closest('.mfoot')) continue;
      if (!el.id) el.id = 'fl-' + (++seq);
      const lab = document.createElement('label'); lab.className = 'opt-label flabel'; lab.htmlFor = el.id; lab.textContent = text;
      el.before(lab);
    }
  }

  // A dialog is guarded when it has a footer (a form) or a textarea (a note being written). The value of each field when it first
  // appears is what "changed" is measured against, so a dialog that swaps its content (switch harness) is covered too.
  const guarded = (modal) => !!modal.querySelector(':scope > .mfoot, textarea');
  function snap(modal) {
    if (!guarded(modal)) return;
    modal._snap = modal._snap || new Map();
    for (const el of fieldsOf(modal)) if (!modal._snap.has(el)) modal._snap.set(el, valueOf(el));
  }
  function prepare(bg) {
    const modal = bg.querySelector('.modal'); if (!modal || modal.classList.contains('gw-modal')) return;
    footer(modal); labels(modal); snap(modal);
  }

  const dirty = (modal) => !!modal._snap && fieldsOf(modal).some((el) => (modal._snap.has(el) ? modal._snap.get(el) !== valueOf(el) : false));

  // "Discard your changes?" appears inside the dialog above the footer; Keep editing returns to the field that had focus.
  function ask(modal) {
    if (modal.querySelector('.discardbar')) { modal.querySelector('.discardbar .keep').focus(); return; }
    const back = document.activeElement;
    const bar = document.createElement('div'); bar.className = 'discardbar'; bar.setAttribute('role', 'alertdialog'); bar.setAttribute('aria-label', 'Discard your changes?');
    const msg = document.createElement('span'); msg.textContent = 'Discard what you changed?';
    const keep = document.createElement('button'); keep.type = 'button'; keep.className = 'btn small keep'; keep.textContent = 'Keep editing';
    const drop = document.createElement('button'); drop.type = 'button'; drop.className = 'btn ghost small drop'; drop.textContent = 'Discard changes';
    const undo = () => { bar.remove(); if (back && back.isConnected) back.focus(); };
    keep.addEventListener('click', undo);
    drop.addEventListener('click', () => { modal._snap = null; const c = modal.querySelector('.mf-cancel'); if (c) c.click(); else modal.parentElement.click(); });
    bar.append(msg, drop, keep);
    const foot = modal.querySelector(':scope > .mfoot') || modal.querySelector(':scope > .mbody') || modal; foot.prepend(bar);
    keep.focus();
  }

  const guard = (e, modal) => { if (modal && dirty(modal)) { e.preventDefault(); e.stopImmediatePropagation(); ask(modal); return true; } return false; };
  const topModal = () => { const all = [...document.querySelectorAll(FORM + ' .modal')]; return all[all.length - 1] || null; };

  document.addEventListener('keydown', (e) => {
    if (e.isComposing) return;
    const modal = topModal(); if (!modal) return;
    if (e.key === 'Escape') {
      const bar = modal.querySelector('.discardbar');
      if (bar) { e.preventDefault(); e.stopImmediatePropagation(); bar.querySelector('.keep').click(); return; }
      if ([...document.querySelectorAll('details.menu[open] .menu-pop, [role="menu"], .cmdk-bg')].some((x) => x.getClientRects().length && !modal.contains(x))) return; // Esc closes an open menu first
      guard(e, modal);
      return;
    }
    if (e.key !== 'Enter' || e.defaultPrevented || e.altKey || e.shiftKey) return;
    const t = e.target; if (!modal.contains(t)) return;
    const single = t.tagName === 'INPUT' && /^(text|search|url|number|email)?$/.test(t.type);
    const multi = t.tagName === 'TEXTAREA' && (e.ctrlKey || e.metaKey);
    if (!single && !multi) return;
    const foot = modal.querySelector(':scope > .mfoot'); if (!foot) return;
    const go = [...foot.querySelectorAll('.btn:not(.ghost):not(.mf-cancel):not(.keep)')].pop();
    if (go && !go.disabled) { e.preventDefault(); go.click(); }
  }, true);

  // the backdrop and the Cancel button go through the same question
  document.addEventListener('click', (e) => {
    const bg = e.target.closest ? e.target.closest(FORM) : null; if (!bg) return;
    const modal = bg.querySelector('.modal');
    if (e.target === bg || (e.target.closest && e.target.closest('.mf-cancel') && modal && modal.contains(e.target))) guard(e, modal);
  }, true);

  // text typed or pasted into a single-line field loses its stray leading and trailing spaces when the field is left
  document.addEventListener('focusout', (e) => {
    const t = e.target;
    if (!t || t.tagName !== 'INPUT' || !/^(text|search|url)?$/.test(t.type) || !t.closest('.modal') || t.readOnly) return;
    const v = t.value.replace(/\s+/g, ' ').replace(/^ | $/g, '');
    if (v !== t.value) { t.value = v; t.dispatchEvent(new Event('input', { bubbles: true })); }
  });

  // A page with an unsaved-changes bar (Harness permissions, server choice) does not let a click on a link or tab throw the edits away:
  // the bar asks for Save or Discard instead.
  const pending = () => { const b = document.querySelector('main:not([hidden]) .savebar:not([hidden])'); return b && b.getClientRects().length ? b : null; };
  document.addEventListener('click', (e) => {
    const a = e.target.closest ? e.target.closest('a[href^="#/"]') : null; const bar = pending();
    if (!a || !bar || a.getAttribute('href') === location.hash || e.defaultPrevented && !a.closest('.hnav')) return;
    e.preventDefault(); e.stopImmediatePropagation();
    const msg = bar.querySelector('span'); if (msg) { msg.textContent = 'Save or discard your changes before you leave this page.'; msg.classList.add('sb-warn'); }
    bar.classList.add('attn'); setTimeout(() => bar.classList.remove('attn'), 1600);
    const save = bar.querySelector('.btn:not(.ghost)'); if (save) save.focus();
  }, true);
  window.addEventListener('beforeunload', (e) => { if (pending()) { e.preventDefault(); e.returnValue = ''; } });

  new MutationObserver((muts) => {
    for (const m of muts) for (const n of m.addedNodes) {
      if (n.nodeType !== 1) continue;
      const inner = n.closest && n.closest('.modal'); // a dialog that swaps its content (the switch-harness steps) gets labels on the new fields
      if (inner && !n.matches('.flabel')) { labels(inner); snap(inner); }
      const bgs = n.matches && n.matches(FORM) ? [n] : n.querySelectorAll ? [...n.querySelectorAll(FORM)] : [];
      for (const bg of bgs) prepare(bg);
    }
  }).observe(document.body, { childList: true, subtree: true });
  for (const bg of document.querySelectorAll(FORM)) prepare(bg);
})();
