// The Inbox: what your agents need from you and what they did, without watching them.
// It reads the task list app.js already polls (window.CullyKit.agents) and keeps its own small state in this
// browser only: what you read, dismissed, snoozed and muted. Nothing here is sent anywhere.
// It also owns the notification policy: quiet hours, per-task mute, desktop alerts only while the tab is hidden,
// a soft optional chime, the tab title, and the "while you were away" card.
(function () {
  'use strict';
  const K = window.CullyKit;
  if (!K) return;
  const { h, api, toast, toastAction, icon } = K;
  const $ = (id) => document.getElementById(id);
  const MIN = 60000;
  const ASK_AGE_MIN = 3; // an approval waiting longer than this gets an age badge
  const AWAY_MS = 5 * MIN;

  // ---------- state kept in this browser ----------
  const KEY = 'cully-inbox', PKEY = 'cully-inbox-prefs', NKEY = 'cully-notify';
  const blank = () => ({ base: Date.now(), read: {}, gone: {}, snooze: {}, mute: {}, dnd: 0, seen: {} });
  let st = load();
  function load() {
    try { const v = JSON.parse(localStorage.getItem(KEY) || 'null'); if (v && typeof v === 'object') { const b = blank(); for (const k of Object.keys(b)) if (v[k] != null) b[k] = v[k]; return b; } } catch (_) { /* fresh */ }
    const b = blank(); try { localStorage.setItem(KEY, JSON.stringify(b)); } catch (_) { /* storage blocked */ } return b;
  }
  function save() {
    const cut = Date.now() - 7 * 86400000;
    for (const m of ['read', 'gone', 'seen']) for (const k of Object.keys(st[m])) if (st[m][k] < cut) delete st[m][k];
    try { localStorage.setItem(KEY, JSON.stringify(st)); } catch (_) { /* storage blocked */ }
  }
  const prefs = () => { try { return Object.assign({ needs: true, failed: true, finished: true, volume: 4 }, JSON.parse(localStorage.getItem(PKEY) || '{}')); } catch (_) { return { needs: true, failed: true, finished: true, volume: 4 }; } };
  const setPrefs = (p) => { try { localStorage.setItem(PKEY, JSON.stringify(p)); } catch (_) { /* storage blocked */ } };
  const nprefs = () => { try { return Object.assign({ desktop: false, sound: true, flash: true, approvals: true, chimeFinished: true, chimeProblems: true, chimeProposals: true }, JSON.parse(localStorage.getItem(NKEY) || '{}')); } catch (_) { return { desktop: false, sound: false, flash: true, approvals: true, chimeFinished: true, chimeProblems: true, chimeProposals: true }; } };
  const setN = (k, v) => { try { localStorage.setItem(NKEY, JSON.stringify({ ...nprefs(), [k]: v })); } catch (_) { /* storage blocked */ } };
  const keysOff = () => { try { return localStorage.getItem('cully-keys') === 'off'; } catch (_) { return false; } };
  window.addEventListener('storage', (e) => { if (e.key === KEY) { st = load(); changed(); } });

  // ---------- small helpers ----------
  const agents = () => K.agents();
  const clip = (s, n) => { s = String(s || '').replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n - 1) + '\u2026' : s; };
  const tms = (x) => { const t = new Date(x).getTime(); return t > 1e11 ? t : 0; };
  const mmss = (ms) => { const s = Math.max(0, Math.round(ms / 1000)); return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0'); };
  const waitWord = (ms) => { const m = Math.max(1, Math.floor(ms / MIN)); return m < 60 ? m + ' min' : Math.floor(m / 60) + ' h ' + (m % 60) + ' min'; };
  const tomorrow = () => { const d = new Date(); d.setDate(d.getDate() + 1); d.setHours(8, 0, 0, 0); return d.getTime(); };
  const clockOf = (t) => new Date(t).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  const HARNESS = { claude: 'Claude Code', codex: 'Codex', cursor: 'Cursor' };
  const RISK = { low: 'Low risk', medium: 'Medium risk', high: 'High risk' };
  const LIMIT_TEXT = /usage[ _-]?limit|rate[ _-]?limit|\bquota\b|out of (credits|tokens|usage)|(insufficient|no) (credits|quota)|limit (has been )?reached|reached (your|the|its) [a-z0-9 -]{0,20}limit|hit (your|its|the) [a-z0-9 -]{0,20}limit|too many requests|resource[_ ]exhausted|\b429\b/i;
  function svg(d) {
    const NS = 'http://www.w3.org/2000/svg'; const s = document.createElementNS(NS, 'svg');
    for (const [k, v] of Object.entries({ viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': '2.2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', class: 'i', 'aria-hidden': 'true' })) s.setAttribute(k, v);
    const p = document.createElementNS(NS, 'path'); p.setAttribute('d', d); s.append(p); return s;
  }
  const TRAY = 'M3 13l3-8h12l3 8v6H3zM3 13h5l1 3h6l1-3h5';
  const BELLOFF = 'M6 8a6 6 0 0 1 9-5.2M18 8c0 4 1 6 2 7.5M3 17s3-2 3-9M10.3 21a1.94 1.94 0 0 0 3.4 0M3 3l18 18';

  // ---------- the items ----------
  // Kinds: approval and question need you; failed, stuck and limit need a look; finished is news.
  const TIER = { approval: 0, question: 1, failed: 2, stuck: 2, limit: 3, finished: 4 };
  const NEEDS = (k) => k === 'approval' || k === 'question';
  function limitOf(a) {
    if (a.stopReason === 'cost_limit') return 'Stopped at the cost limit' + (a.maxCost ? ' ($' + a.maxCost + ')' : '') + '.';
    if (a.stopReason === 'turn_limit') return 'Stopped at the turn limit' + (a.maxTurns ? ' (' + a.maxTurns + ')' : '') + '.';
    const now = Date.now() / 1000;
    if (a.state === 'failed' && a.limits) for (const w of [a.limits.fiveHour, a.limits.sevenDay]) if (w && w.known && w.used >= 100 && (!w.resetsAt || w.resetsAt > now)) return 'Your ' + (w === a.limits.fiveHour ? 'five-hour' : 'seven-day') + ' usage window is at 100%.';
    if (['failed', 'stopped'].includes(a.state) && a.last && LIMIT_TEXT.test(String(a.last))) return 'Out of tokens or rate limited.';
    return '';
  }
  function build() {
    const out = [];
    for (const a of agents()) {
      const base = { a, id: a.id, at: tms(a.updated) || tms(a.created) };
      const asks = a.permissions || [];
      for (const p of asks) out.push({ ...base, key: 'ask:' + p.id, kind: 'approval', p, at: tms(p.at) || base.at });
      if (a.state === 'waiting' && !asks.length) out.push({ ...base, key: 'wait:' + a.id + ':' + a.events, kind: 'question' });
      else if (a.state === 'done') out.push({ ...base, key: 'done:' + a.id + ':' + a.events, kind: 'finished' });
      else if (a.state === 'failed' || a.state === 'stopped') {
        const lim = limitOf(a);
        if (lim) out.push({ ...base, key: 'limit:' + a.id + ':' + a.events, kind: 'limit', why: lim });
        else if (a.state === 'failed') out.push({ ...base, key: 'fail:' + a.id + ':' + a.events, kind: 'failed' });
      }
      if (a.stuck && (a.state === 'working' || a.state === 'waiting')) out.push({ ...base, key: 'stuck:' + a.id + ':' + (a.stuck.since || a.stuck.kind), kind: 'stuck', at: (a.stuck.since || 0) * 1000 || base.at });
    }
    return out;
  }
  let all = [];
  const snoozed = (it) => (st.snooze[it.key] || 0) > Date.now();
  const gone = (it) => !!st.gone[it.key];
  const unread = (it) => !NEEDS(it.kind) && !st.read[it.key] && it.at >= st.base;
  function visible() { return all.filter((it) => !gone(it) && !snoozed(it)).sort((x, y) => TIER[x.kind] - TIER[y.kind] || (NEEDS(x.kind) ? x.at - y.at : y.at - x.at)); }
  const counts = () => { const v = visible(); return { needs: v.filter((i) => NEEDS(i.kind)).length, asks: v.filter((i) => i.kind === 'approval').length, fresh: v.filter(unread).length, total: v.length }; };
  const muted = (id) => !!st.mute[id];
  const dndOn = () => st.dnd > Date.now();

  // ---------- changes ----------
  const views = new Set();
  let lastSig = '';
  function changed() { save(); sync(true); try { K.renderRail(); } catch (_) { /* before the first draw */ } }
  function sync(force) {
    for (const k of Object.keys(st.snooze)) if (st.snooze[k] <= Date.now()) { delete st.seen[k]; delete st.snooze[k]; } // a woken item is news again
    all = build();
    for (const it of all) if (it.at && it.at < st.base && !NEEDS(it.kind) && !st.read[it.key]) st.read[it.key] = Date.now(); // what was there before you first used the Inbox starts read
    for (const it of all) {
      if (st.seen[it.key]) continue;
      st.seen[it.key] = Date.now();
      if (ready && !NEEDS(it.kind) && !gone(it) && !snoozed(it)) alertOutcome(it); // approvals and questions are announced by app.js
    }
    const c = counts();
    drawButton(c);
    const sig = visible().map((i) => i.key + ':' + (unread(i) ? 'u' : 'r') + (muted(i.id) ? 'm' : '') + (i.p ? i.p.hash : '')).join('|') + '#' + Object.keys(st.snooze).length + (dndOn() ? 'd' : '');
    if (force || sig !== lastSig) { lastSig = sig; redraw(); }
  }
  let ready = false; setTimeout(() => { ready = true; }, 4000);

  // ---------- the header button ----------
  let pop = null;
  function drawButton(c) {
    const btn = $('inboxbtn'); if (!btn) return;
    c = c || counts();
    const n = c.needs + c.fresh;
    const sig = n + '|' + c.asks + '|' + (dndOn() ? 'd' : '') + '|' + (pop ? 'o' : '');
    if (btn.sigOfState === sig && btn.firstChild) return;
    btn.sigOfState = sig; btn.hidden = false;
    btn.className = 'inboxbtn' + (c.asks ? ' ask' : n ? ' has' : '') + (dndOn() ? ' dnd' : '');
    btn.replaceChildren(dndOn() ? svg(BELLOFF) : svg(TRAY), h('span', { class: 'lbl' }, 'Inbox'), n ? h('span', { class: 'n' }, String(n)) : null);
    btn.setAttribute('aria-label', 'Inbox, ' + (c.needs ? c.needs + (c.needs === 1 ? ' needs you' : ' need you') : 'nothing needs you') + (c.fresh ? ', ' + c.fresh + ' new' : '') + (dndOn() ? ', do not disturb is on' : ''));
  }
  function popEsc(e) { if (e.key === 'Escape' && !e.defaultPrevented) { closePop(); const b = $('inboxbtn'); if (b) b.focus(); } } // removed on close: a one-shot listener fired on the next key of any kind, and later stole focus on an unrelated Escape
  function closePop() { if (pop) { document.removeEventListener('keydown', popEsc); views.delete(pop.view); pop.el.remove(); pop = null; const b = $('inboxbtn'); if (b) { b.setAttribute('aria-expanded', 'false'); b.sigOfState = ''; drawButton(); } document.removeEventListener('click', outside, true); } }
  function outside(e) { if (pop && !pop.el.contains(e.target) && !$('inboxbtn').contains(e.target)) closePop(); }
  function mountButton() {
    const btn = $('inboxbtn'); if (!btn || btn.dataset.ready) return; btn.dataset.ready = '1';
    btn.addEventListener('click', () => {
      if (pop) { closePop(); return; }
      const el = h('div', { class: 'inboxpop ibpop', role: 'dialog', 'aria-label': 'Inbox' });
      pop = { el, view: { el, mode: 'quick', sig: '' } }; views.add(pop.view);
      document.body.append(el); btn.setAttribute('aria-expanded', 'true');
      document.addEventListener('click', outside, true);
      document.addEventListener('keydown', popEsc);
      redraw(true);
      const first = el.querySelector('.ib-item'); if (first) select(first.dataset.key, el);
    });
    window.addEventListener('hashchange', closePop);
  }

  // ---------- one card ----------
  const ui = { open: new Set(), draft: new Map(), armed: null, shown: new Map(), sel: '', filter: '', expand: new Set(), busy: new Set() };
  async function decide(it, decision) {
    const { a, p } = it;
    if (ui.busy.has(it.key)) return; ui.busy.add(it.key);
    try { await api('/api/agents/' + a.id + '/permissions/' + p.id, { method: 'POST', body: JSON.stringify({ decision, hash: p.hash }) }); await K.refresh(); }
    catch (e) { toast(e.message, true); } finally { ui.busy.delete(it.key); redraw(true); }
  }
  async function send(it, ta) {
    const text = ta.value.trim(); if (!text || ui.busy.has(it.key)) return; ui.busy.add(it.key); redraw(true);
    try {
      await api('/api/agents/' + it.a.id + '/message', { method: 'POST', body: JSON.stringify({ text }) });
      ui.open.delete(it.key); ui.draft.delete(it.key); st.read[it.key] = Date.now(); toast('Sent to ' + it.a.title); await K.refresh();
    } catch (e) { toast(e.message, true); } finally { ui.busy.delete(it.key); changed(); }
  }
  function dismiss(it) {
    if (it.kind === 'approval') { toast('An approval cannot be dismissed. Allow it, deny it, or it denies itself when the countdown ends.'); return; }
    st.gone[it.key] = Date.now(); changed();
    toastAction('Dismissed: ' + clip(it.a.title, 40), 'Undo', () => { delete st.gone[it.key]; changed(); });
  }
  function snooze(it, until) {
    if (it.kind === 'approval') { toast('An approval cannot be snoozed: it denies itself after ten minutes.'); return; }
    st.snooze[it.key] = until; changed();
    toastAction('Snoozed until ' + clockOf(until), 'Undo', () => { delete st.snooze[it.key]; changed(); });
  }
  const markRead = (it) => { if (st.read[it.key]) delete st.read[it.key]; else st.read[it.key] = Date.now(); changed(); };
  const kbd = (k) => (keysOff() ? null : h('kbd', { class: 'ib-k' }, k));
  const KIND_WORD = { approval: 'Approval', question: 'Question', finished: 'Finished', failed: 'Failed', stuck: 'Stuck', limit: 'Limit reached' };
  const KIND_ICON = { approval: 'lock', question: 'send', finished: 'check', failed: 'alert', stuck: 'alert', limit: 'clock' };

  function composer(it) {
    const ta = h('textarea', { class: 'ib-ta', rows: '2', 'aria-label': 'Reply to ' + it.a.title, placeholder: it.kind === 'question' ? 'Your answer. Ctrl+Enter sends.' : 'A follow-up for the task. Ctrl+Enter sends.', 'data-key': it.key });
    ta.value = ui.draft.get(it.key) || '';
    ta.addEventListener('input', () => ui.draft.set(it.key, ta.value));
    ta.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); send(it, ta); }
      else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); ui.open.delete(it.key); redraw(true); focusItem(it.key); }
    });
    const busy = ui.busy.has(it.key);
    return h('form', { class: 'ib-reply', onsubmit: (e) => { e.preventDefault(); send(it, ta); } }, ta,
      h('div', { class: 'row' }, h('button', { type: 'submit', class: 'btn small', disabled: busy || undefined }, icon('send'), busy ? 'Sending' : 'Send'),
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => { ui.open.delete(it.key); redraw(true); focusItem(it.key); } }, 'Cancel')));
  }
  function approvalBody(it, quick) {
    const { p, a } = it; const high = p.risk === 'high';
    const raw = String(p.input || '').replace(/\\u0026/g, '&').replace(/\\u003c/g, '<').replace(/\\u003e/g, '>');
    const armed = ui.armed && ui.armed.key === it.key && Date.now() - ui.armed.at < 6000;
    const allow = h('button', { type: 'button', class: 'btn small' + (armed ? ' danger-solid' : ''), disabled: ui.busy.has(it.key) || undefined, 'data-act': 'allow',
      onclick: () => { if (high && !armed) { ui.armed = { key: it.key, at: Date.now() }; redraw(true); focusAct(it.key, 'allow'); setTimeout(() => { if (ui.armed && ui.armed.key === it.key) { ui.armed = null; redraw(true); } }, 6100); return; } ui.armed = null; decide(it, 'allow'); } },
      icon('check'), high ? (armed ? 'Confirm: allow this exact command' : 'Allow once (high risk)') : 'Allow once', high ? null : kbd('a'));
    return [
      h('p', { class: 'ib-why' }, 'Asks to use ' + p.tool + (p.riskWhy ? ', which ' + p.riskWhy : '') + '.'),
      p.summary ? h('pre', { class: 'permcmd ib-cmd' + (high ? ' full' : '') }, p.summary) : null,
      // high risk: everything it sent is open, so the whole call is read before it is allowed
      h('details', { class: 'perm-raw', ...(high || !p.summary ? { open: true } : {}) }, h('summary', {}, 'Show everything it sent'),
        h('p', { class: 'faint small' }, 'What you allow is exactly this' + (p.hash ? ' (input hash ' + p.hash.slice(0, 8) + ')' : '') + ':'), h('pre', { class: 'permcmd ib-cmd full' }, raw)),
      h('div', { class: 'ib-acts' }, allow,
        high ? null : h('button', { type: 'button', class: 'btn ghost small', title: 'Allow this exact call again without asking, for the rest of this task', onclick: () => decide(it, 'allow_always') }, 'Allow for this task'),
        h('button', { type: 'button', class: 'btn ghost small', 'data-act': 'deny', onclick: () => decide(it, 'deny') }, 'Deny', kbd('d')),
        h('a', { class: 'btn ghost small', href: '#/task/' + a.id, onclick: () => closePop() }, 'Open task'),
        h('span', { class: 'sp' }), countdown(p)),
      high ? h('p', { class: 'faint small ib-note' }, 'High risk: it is allowed one call at a time, only after you have read the command above. The a key does not allow it.') : null,
    ];
  }
  function outcomeText(it) {
    const { a } = it;
    if (it.kind === 'limit') return it.why;
    if (it.kind === 'stuck') return (a.stuck.label || 'Going in circles') + (a.stuck.detail ? ': ' + clip(a.stuck.detail, 160) : '');
    const last = /^turn done$/i.test(String(a.last || '').trim()) ? '' : clip(a.last, 240);
    return last || (it.kind === 'question' ? 'It finished a turn and is waiting for your reply.' : it.kind === 'finished' ? 'Finished. Open it to read what it did.' : 'It stopped with an error.');
  }
  function card(it, quick) {
    const { a } = it; const sel = ui.sel === it.key; const fresh = unread(it);
    if (!ui.shown.has(it.key)) ui.shown.set(it.key, Date.now());
    const acts = [];
    if (it.kind !== 'approval') {
      acts.push(h('button', { type: 'button', class: 'btn small' + (it.kind === 'question' ? '' : ' ghost'), 'data-act': 'reply', onclick: () => { ui.open.add(it.key); redraw(true); focusTa(it.key); } }, icon('send'), it.kind === 'question' ? 'Reply' : 'Follow up', kbd('r')),
        h('a', { class: 'btn ghost small', href: '#/task/' + a.id, onclick: () => closePop() }, 'Open'));
      if (!NEEDS(it.kind) || it.kind === 'question') {
        if (it.kind !== 'finished' || fresh) acts.push(h('button', { type: 'button', class: 'btn ghost small', title: 'Hide this until later today', onclick: () => snooze(it, Date.now() + 3600000) }, 'Snooze 1 h'));
        acts.push(h('button', { type: 'button', class: 'btn ghost small', onclick: () => snooze(it, tomorrow()) }, 'Until tomorrow'));
      }
      if (it.kind === 'finished') acts.push(h('button', { type: 'button', class: 'btn ghost small', onclick: () => markRead(it) }, fresh ? 'Mark read' : 'Mark unread'));
      acts.push(h('button', { type: 'button', class: 'btn ghost small', 'data-act': 'dismiss', onclick: () => dismiss(it) }, 'Dismiss', kbd('e')));
    }
    const files = a.files || [];
    const body = it.kind === 'approval' ? approvalBody(it, quick) : [
      h('p', { class: 'ib-sum' }, outcomeText(it)),
      it.kind === 'finished' || it.kind === 'failed' ? h('div', { class: 'ib-meta' },
        files.length ? h('button', { type: 'button', class: 'chip ib-files', 'aria-expanded': String(ui.expand.has(it.key)), onclick: () => { if (ui.expand.has(it.key)) ui.expand.delete(it.key); else ui.expand.add(it.key); redraw(true); } }, files.length + (files.length === 1 ? ' file changed' : ' files changed')) : h('span', { class: 'chip' }, 'no files changed'),
        a.cost ? h('span', { class: 'chip' }, '$' + a.cost.toFixed(2)) : null) : null,
      ui.expand.has(it.key) && files.length ? h('ul', { class: 'ib-filelist' }, ...files.slice(0, 12).map((f) => h('li', {}, h('code', {}, f))), files.length > 12 ? h('li', { class: 'faint' }, '+' + (files.length - 12) + ' more, on the task page') : null) : null,
      h('div', { class: 'ib-acts' }, ...acts),
      ui.open.has(it.key) ? composer(it) : null,
    ];
    return h('li', { class: 'ib-item k-' + it.kind + (sel ? ' sel' : '') + (fresh ? ' is-unread' : '') + (muted(a.id) ? ' muted' : ''), 'data-key': it.key, tabindex: '-1', 'aria-label': KIND_WORD[it.kind] + ': ' + a.title, onfocusin: (e) => { if (ui.sel !== it.key) { ui.sel = it.key; for (const x of document.querySelectorAll('.ib-item.sel')) x.classList.remove('sel'); e.currentTarget.classList.add('sel'); } } },
      h('div', { class: 'ib-head' }, h('span', { class: 'ib-kind' }, icon(KIND_ICON[it.kind]), KIND_WORD[it.kind]),
        it.p ? h('span', { class: 'chip risk-' + it.p.risk, title: 'Worked out from the call by fixed rules, not by a model' }, RISK[it.p.risk] || it.p.risk) : null,
        h('b', { class: 'ib-title', title: a.title }, a.title),
        h('span', { class: 'chip harness h-' + (a.agent || 'claude') }, HARNESS[a.agent || 'claude'] || a.agent),
        muted(a.id) ? h('span', { class: 'chip', title: 'Muted: no desktop alerts or sound for this task' }, svg(BELLOFF), 'Muted') : null,
        h('span', { class: 'sp' }),
        it.kind === 'approval' || it.kind === 'question' ? h('span', { class: 'ib-age', 'data-since': String(it.at), 'data-pre': 'waiting ' }, 'waiting ' + waitWord(Date.now() - it.at)) : h('time', { class: 'ib-age', datetime: new Date(it.at).toISOString(), title: new Date(it.at).toLocaleString() }, K.ago(new Date(it.at).toISOString())),
        fresh ? h('span', { class: 'ib-dot', role: 'img', 'aria-label': 'Unread' }) : null),
      ...body);
  }

  // ---------- drawing the views ----------
  const FILTERS = [['all', 'All'], ['needs', 'Needs you'], ['failed', 'Failed or stuck'], ['limit', 'Limit reached'], ['finished', 'Finished'], ['snoozed', 'Snoozed']];
  const inFilter = (it, f) => f === 'all' || (f === 'needs' && NEEDS(it.kind)) || (f === 'failed' && (it.kind === 'failed' || it.kind === 'stuck')) || (f === 'limit' && it.kind === 'limit') || (f === 'finished' && it.kind === 'finished');
  function legend() {
    if (keysOff()) return h('p', { class: 'ib-legend faint small' }, 'Single-key shortcuts are off. Turn them on from the help dialog (the ? key) to triage from the keyboard.');
    return h('p', { class: 'ib-legend faint small', 'aria-label': 'Keyboard shortcuts' }, kbd('j'), kbd('k'), ' move ', kbd('e'), ' dismiss ', kbd('r'), ' reply ', kbd('a'), ' allow once ', kbd('d'), ' deny ', kbd('o'), ' open ', kbd('s'), ' snooze 1 h');
  }
  function quickBody(v) {
    const list = v.slice(0, 6);
    return [
      h('div', { class: 'ib-qhead' }, h('b', {}, 'Inbox'), h('span', { class: 'sp' }),
        h('button', { type: 'button', class: 'btn ghost small', onclick: markAllRead }, 'Mark all read'),
        h('a', { class: 'btn small', href: '#/inbox', onclick: () => closePop() }, 'Open inbox')),
      dndOn() ? h('p', { class: 'ib-dnd small' }, svg(BELLOFF), 'Do not disturb until ' + clockOf(st.dnd) + '. Items still arrive here.') : null,
      list.length ? h('ul', { class: 'ib-list' }, ...list.map((it) => card(it, true))) : h('p', { class: 'ib-empty' }, 'Nothing needs you right now.'),
      v.length > 6 ? h('p', { class: 'faint small' }, v.length - 6 + ' more in the full inbox.') : null,
      legend()];
  }
  function pageBody() {
    const v = visible(); const f = ui.filter || 'all'; const snz = all.filter((it) => !gone(it) && snoozed(it));
    const shown = f === 'snoozed' ? snz : v.filter((it) => inFilter(it, f));
    const count = (k) => (k === 'snoozed' ? snz.length : v.filter((it) => inFilter(it, k)).length);
    const chips = h('div', { class: 'ib-filters', role: 'group', 'aria-label': 'Show' }, ...FILTERS.map(([k, label]) => h('button', { type: 'button', class: 'ib-chip' + (f === k ? ' on' : ''), 'aria-pressed': String(f === k), onclick: () => { ui.filter = k; redraw(true); } }, label, h('span', { class: 'n' }, String(count(k))))));
    const sections = [];
    if (f === 'snoozed' && shown.length) {
      sections.push(h('ul', { class: 'ib-list' }, ...shown.map((it) => h('li', { class: 'ib-item snoozed', 'data-key': it.key, tabindex: '-1' }, h('div', { class: 'ib-head' }, h('span', { class: 'ib-kind' }, icon(KIND_ICON[it.kind]), KIND_WORD[it.kind]), h('b', { class: 'ib-title' }, it.a.title), h('span', { class: 'sp' }), h('span', { class: 'faint small' }, 'back at ' + clockOf(st.snooze[it.key])),
        h('a', { class: 'btn ghost small', href: '#/task/' + it.a.id }, 'Open'),
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => { delete st.snooze[it.key]; delete st.seen[it.key]; changed(); } }, 'Bring back'))))));
    } else {
      for (const [head, kinds, why] of [['Needs you', ['approval', 'question'], 'Oldest first: the one that has waited longest is on top.'], ['Failed or stuck', ['failed', 'stuck'], ''], ['Limit reached', ['limit'], ''], ['Finished', ['finished'], '']]) {
        const part = shown.filter((it) => kinds.includes(it.kind)); if (!part.length) continue;
        sections.push(h('section', { class: 'ib-sec' }, h('h3', { class: 'ib-h' }, head, h('span', { class: 'n' }, String(part.length)), why ? h('span', { class: 'faint small ib-why-h' }, why) : null), h('ul', { class: 'ib-list' }, ...part.map((it) => card(it, false)))));
      }
    }
    return h('div', { class: 'ib-main' }, K.toolbar('Inbox', 'What your agents need from you, and what they did while you were away.', h('button', { type: 'button', class: 'btn ghost small', onclick: markAllRead }, icon('check'), 'Mark all read')),
      chips, legend(), sections.length ? sections : h('div', { class: 'emptycard ib-empty' }, h('h3', {}, f === 'all' ? 'Nothing needs you right now' : f === 'snoozed' ? 'Nothing is snoozed' : 'Nothing here'), h('p', {}, f === 'snoozed' ? 'Items you snooze are hidden here until they come back, and show up again as new.' : f === 'all' ? 'Agents are working, or none are running. Anything that needs you, finishes, fails or hits a limit shows up here, and in the tab title.' : 'Pick another filter above.')),
      cursorNote());
  }
  const cursorNote = () => (agents().some((a) => a.agent === 'cursor') ? h('p', { class: 'ib-cursor faint small' }, 'Cursor tasks never ask for approval: Cursor runs its edits without permission cards, so there is nothing to allow or deny for them. Claude Code and Codex tasks do ask, and those requests appear here.') : null);
  function markAllRead() { const t = Date.now(); for (const it of visible()) if (unread(it)) st.read[it.key] = t; changed(); }
  function pageView() { return h('div', { class: 'ib-layout' }, pageBody(), settings()); }

  let pageEl = null;
  function page(el, tab) {
    pageEl = el; ui.filter = ui.filter || 'all'; if (tab === 'settings' && 'Notification' in window && Notification.permission === 'default') ui.explain = true;
    for (const v of [...views]) if (v.mode === 'page') views.delete(v);
    views.add({ el, mode: 'page', sig: '' }); sync(true);
    if (tab === 'settings') { const s = el.querySelector('.ib-settings'); if (s && s.scrollIntoView) s.scrollIntoView({ block: 'start' }); }
  }
  function redraw(force) {
    {
      for (const v of views) {
        if (!v.el.isConnected) { if (v.mode === 'quick') views.delete(v); continue; }
        if (v.mode === 'page' && v.el.closest('[hidden]')) continue;
        const ae = document.activeElement; let keep = null;
        if (ae && v.el.contains(ae)) { const it = ae.closest && ae.closest('.ib-item'); keep = { key: it ? it.dataset.key : '', ta: ae.classList.contains('ib-ta'), act: ae.dataset ? ae.dataset.act : '', s: ae.selectionStart, e: ae.selectionEnd, id: ae.id, st: ae.closest && ae.closest('.ib-settings') ? [...v.el.querySelectorAll('.ib-settings button, .ib-settings input')].indexOf(ae) : -1 }; }
        const sc = v.el.querySelector('.ib-main'); const top = sc ? sc.scrollTop : 0; const wrapTop = v.el.scrollTop;
        const quick = v.mode === 'quick';
        if (quick) v.el.replaceChildren(...quickBody(visible())); else v.el.replaceChildren(pageView());
        if (sc) { const n = v.el.querySelector('.ib-main'); if (n) n.scrollTop = top; } v.el.scrollTop = wrapTop;
        if (keep) {
          let t = null;
          if (keep.st >= 0) t = [...v.el.querySelectorAll('.ib-settings button, .ib-settings input')][keep.st];
          else if (keep.key) { const item = v.el.querySelector('.ib-item[data-key="' + cssq(keep.key) + '"]'); t = item && (keep.ta ? item.querySelector('.ib-ta') : keep.act ? item.querySelector('[data-act="' + keep.act + '"]') : null) || item; }
          if (t) { t.focus({ preventScroll: true }); if (keep.ta && keep.s != null && t.setSelectionRange) t.setSelectionRange(keep.s, keep.e); }
        }
      }
    }
  }
  const cssq = (s) => String(s).replace(/["\\]/g, '\\$&');
  const itemEl = (key, root) => (root || document).querySelector('.ib-item[data-key="' + cssq(key) + '"]');
  function focusItem(key) { setTimeout(() => { const el = itemEl(key); if (el) el.focus({ preventScroll: true }); }, 0); }
  function focusTa(key) { setTimeout(() => { const el = itemEl(key); const ta = el && el.querySelector('.ib-ta'); if (ta) ta.focus(); }, 0); }
  function focusAct(key, act) { setTimeout(() => { const el = itemEl(key); const b = el && el.querySelector('[data-act="' + act + '"]'); if (b) b.focus(); }, 0); }
  function select(key, root) {
    ui.sel = key;
    for (const el of document.querySelectorAll('.ib-item.sel')) el.classList.remove('sel');
    const el = itemEl(key, root); if (el) { el.classList.add('sel'); el.focus({ preventScroll: false }); if (el.scrollIntoView) el.scrollIntoView({ block: 'nearest' }); }
  }

  // ---------- keyboard triage ----------
  document.addEventListener('keydown', (e) => {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || e.isComposing || e.repeat) return;
    const root = pop ? pop.el : (pageEl && pageEl.isConnected && !pageEl.closest('[hidden]') ? pageEl : null); if (!root) return;
    const t = e.target; if (t && (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable)) return;
    if (keysOff() || document.querySelector('.modal-bg, .cmdk-bg')) return;
    const keys = [...root.querySelectorAll('.ib-item[data-key]')].map((x) => x.dataset.key);
    if (!keys.length) return;
    const cur = keys.indexOf(ui.sel);
    if (e.key === 'j' || e.key === 'k') { e.preventDefault(); const n = e.key === 'j' ? Math.min(keys.length - 1, cur + 1) : Math.max(0, cur < 0 ? 0 : cur - 1); select(keys[n], root); return; }
    const it = cur >= 0 ? all.find((x) => x.key === keys[cur]) : null; if (!it) return;
    switch (e.key) {
      case 'e': e.preventDefault(); dismiss(it); break;
      case 'r': if (it.kind === 'approval') return; e.preventDefault(); ui.open.add(it.key); redraw(true); focusTa(it.key); break;
      case 'o': e.preventDefault(); closePop(); location.hash = '#/task/' + it.a.id; break;
      case 's': e.preventDefault(); snooze(it, Date.now() + 3600000); break;
      case 'a': case 'd':
        if (it.kind !== 'approval') return;
        e.preventDefault();
        if (Date.now() - (ui.shown.get(it.key) || Date.now()) < 800) return; // a request that has just appeared answers nothing
        if (e.key === 'a' && it.p.risk === 'high') { toast('High risk: read the command, then use the Allow button. The a key never allows it.'); focusAct(it.key, 'allow'); return; }
        decide(it, e.key === 'a' ? 'allow' : 'deny'); break;
      default:
    }
  });

  // ---------- notifications: quiet hours, mute, desktop, sound ----------
  const idOf = (href) => { const m = /^#\/task\/([^/?]+)/.exec(href || ''); return m ? m[1] : ''; };
  const quiet = (href) => dndOn() || (idOf(href) && muted(idOf(href)));
  function desktopProblem() {
    if (!('Notification' in window)) return 'This browser does not support desktop notifications.';
    if (!window.isSecureContext) return 'Desktop notifications need HTTPS or localhost. Open the UI through an SSH tunnel to localhost, or start it with --tls-cert and --tls-key.';
    return '';
  }
  // The text never holds a prompt, a command or a file: a clipped task title and a fixed phrase.
  const PHRASE = { approval: 'Approval needed', question: 'Needs your reply', finished: 'Finished', failed: 'Failed', stuck: 'Going in circles', limit: 'Limit reached', other: '' };
  function desktop(kind, a, force, custom) {
    const p = prefs(); const n = nprefs();
    if (!force) {
      if (!document.hidden || !n.desktop || desktopProblem() || Notification.permission !== 'granted') return false;
      if (NEEDS(kind) ? !p.needs : kind === 'finished' ? !p.finished : !p.failed) return false;
    } else if (desktopProblem() || Notification.permission !== 'granted') return false;
    const title = custom || (PHRASE[kind] ? PHRASE[kind] + ': ' : '') + clip(a ? a.title : 'Cully', 60);
    const body = kind === 'finished' && a && a.files && a.files.length ? a.files.length + (a.files.length === 1 ? ' file changed' : ' files changed') : kind === 'approval' ? 'Open Cully to allow or deny. It denies itself if unanswered.' : '';
    const tag = 'cully-' + (a ? a.id : custom ? 'general' : 'test');
    try {
      const x = new Notification(title, { body, tag, renotify: true, requireInteraction: kind === 'approval', silent: true });
      x.onclick = () => { window.focus(); if (a) location.hash = '#/task/' + a.id; x.close(); };
    } catch (_) { return false; }
    return true;
  }
  // app.js announces approvals, questions, advice and sign-in; this decides whether a desktop alert goes with it
  function notifyDesktop(title, href) {
    const a = agents().find((x) => x.id === idOf(href));
    if (a) desktop((a.permissions || []).length ? 'approval' : a.state === 'waiting' ? 'question' : 'other', a, false);
    else desktop('other', null, false, clip(title, 80));
  }
  // ---------- sound ----------
  // Soft notes made with WebAudio, quiet and on by default; the Sound setting turns them all off, and three
  // switches choose which kinds play. Each kind is a short phrase; "soft" ones are quieter.
  //   finished        a task finished while the tab is hidden        two rising notes
  //   finished-soft   a task finished while you are looking          the same, quieter
  //   failed/limit/stuck/error/ask   something needs you             two falling notes (ask rises, it is a question)
  //   propose         a new agent or job proposal                    three rising notes, quiet
  //   dialog          a confirm dialog opens                         two notes, quiet
  //   tick            a toast with a button                          one short note, quiet
  const PHRASE_NOTES = {
    finished: { notes: [660, 880], gain: 1 }, 'finished-soft': { notes: [660, 880], gain: 0.6 },
    failed: { notes: [440, 330], gain: 1 }, limit: { notes: [440, 330], gain: 1 }, stuck: { notes: [440, 330], gain: 1 }, error: { notes: [440, 330], gain: 0.8 },
    ask: { notes: [660, 880], gain: 1 }, propose: { notes: [523, 659, 784], gain: 0.55 }, dialog: { notes: [587, 784], gain: 0.5 }, tick: { notes: [880], gain: 0.45 },
  };
  const CHIME_RANK = { failed: 4, limit: 4, stuck: 4, ask: 4, error: 3, finished: 2, 'finished-soft': 2, propose: 1, dialog: 1, tick: 0 };
  const CHIME_CAT = { finished: 'chimeFinished', 'finished-soft': 'chimeFinished', failed: 'chimeProblems', limit: 'chimeProblems', stuck: 'chimeProblems', error: 'chimeProblems', ask: 'chimeProblems', propose: 'chimeProposals', dialog: 'chimeProposals', tick: 'chimeProposals' };
  // Kinds that come from what is on the page, not from a task: held back while the page is still loading, so
  // what was already there never chimes.
  const CHIME_PAGE = new Set(['error', 'tick', 'dialog', 'propose']);
  const CHIME_GAP = 1200; const CHIME_WINDOW = 200;
  let audio = null, lastPlay = 0, pending = null;
  function audioCtx() {
    try { const C = window.AudioContext || window.webkitAudioContext; if (!C) return null; return audio || (audio = new C()); } catch (_) { return null; }
  }
  // Browsers keep a new AudioContext suspended until the page has had a click or a key press. Make it on the first one.
  const audioLocked = () => !!(window.AudioContext || window.webkitAudioContext) && (!audio || audio.state !== 'running');
  function paintSoundHint() {
    const el = $('ib-sound-hint'); if (el) el.hidden = !audioLocked();
  }
  function unlockAudio() {
    const c = audioCtx(); if (!c) return;
    const done = () => { paintSoundHint(); if (!audioLocked()) for (const ev of ['pointerdown', 'keydown']) window.removeEventListener(ev, unlockAudio, true); };
    if (c.state === 'suspended') { try { Promise.resolve(c.resume()).then(done, done); } catch (_) { done(); } } else done();
  }
  for (const ev of ['pointerdown', 'keydown']) window.addEventListener(ev, unlockAudio, { capture: true, passive: true });
  function playNow(kind, force) {
    try {
      const ctx = audioCtx(); if (!ctx) return;
      if (ctx.state === 'suspended') { try { ctx.resume(); } catch (_) { /* waits for a click */ } }
      const spec = PHRASE_NOTES[kind] || PHRASE_NOTES.finished;
      const vol = Math.min(10, Math.max(1, Number(prefs().volume) || 4)) * 0.012 * spec.gain; // peak gain 0.012 to 0.12 at full strength
      spec.notes.forEach((f, i) => {
        const o = ctx.createOscillator(), g = ctx.createGain(), t0 = ctx.currentTime + i * 0.16;
        o.type = 'sine'; o.frequency.value = f; g.gain.setValueAtTime(0.0001, t0); g.gain.linearRampToValueAtTime(vol, t0 + 0.03); g.gain.exponentialRampToValueAtTime(0.0001, t0 + (spec.notes.length === 1 ? 0.2 : 0.28));
        o.connect(g); g.connect(ctx.destination); o.start(t0); o.stop(t0 + 0.3);
      });
    } catch (_) { /* no audio available */ }
  }
  // At most one chime every 1.2 seconds. Requests made within 0.2 seconds of each other are one: the strongest
  // plays, so a failed task and a toast at the same moment give the failure's sound, not both. force (the test
  // button, a switch just turned on) plays at once and never waits for the others.
  function chime(kind, force) {
    kind = PHRASE_NOTES[kind] ? kind : 'finished';
    if (force) { playNow(kind, true); lastPlay = Date.now(); return; }
    const n = nprefs();
    if (!n.sound || !n[CHIME_CAT[kind]] || dndOn()) return;
    if (!ready && CHIME_PAGE.has(kind)) return;
    if (Date.now() - lastPlay < CHIME_GAP && !pending) return;
    if (pending) { if (CHIME_RANK[kind] > CHIME_RANK[pending.kind]) pending.kind = kind; return; }
    pending = { kind };
    setTimeout(() => { const k = pending.kind; pending = null; lastPlay = Date.now(); playNow(k, false); }, CHIME_WINDOW);
  }
  // New agent and job proposals: noticed from any page. The first look only records what is already waiting.
  const seenProposals = new Set(); let proposalsSeeded = false;
  async function watchProposals() {
    try {
      const lists = await Promise.all(['/api/agent-suggestions', '/api/job-suggestions'].map((u) => api(u).catch(() => null)));
      let fresh = 0;
      for (const [i, list] of lists.entries()) {
        if (!Array.isArray(list)) continue;
        for (const x of list) {
          if (!x || !x.id || (x.state && x.state !== 'new')) continue;
          const key = i + ':' + x.id;
          if (!seenProposals.has(key)) { seenProposals.add(key); fresh++; }
        }
      }
      if (proposalsSeeded && fresh) chime('propose');
      if (lists.some(Array.isArray)) proposalsSeeded = true;
    } catch (_) { /* the next look tries again */ }
  }
  setTimeout(() => { watchProposals(); setInterval(watchProposals, 45000); }, 1500);
  function alertOutcome(it) {
    if (dndOn() || muted(it.id)) return;
    const p = prefs();
    if (it.kind === 'finished' ? !p.finished : !p.failed) return;
    desktop(it.kind, it.a, false);
    chime(it.kind === 'finished' && !document.hidden ? 'finished-soft' : it.kind);
  }
  function setDnd(ms) { st.dnd = ms ? Date.now() + ms : 0; changed(); toast(ms ? 'Do not disturb until ' + clockOf(st.dnd) + '. Items still arrive in the Inbox.' : 'Do not disturb is off.'); }
  const dndOptions = [['30 min', 30 * MIN], ['1 hour', 60 * MIN], ['Until tomorrow', () => tomorrow() - Date.now()]];

  // ---------- the settings panel ----------
  const sw = (label, checked, onchange, hint, id) => h('label', { class: 'ib-sw' }, h('input', { type: 'checkbox', ...(id ? { id } : {}), ...(checked ? { checked: true } : {}), onchange: (e) => onchange(e.target.checked) }), h('span', {}, h('b', {}, label), hint ? h('small', {}, hint) : null));
  function permissionBlock() {
    const n = nprefs(); const bad = desktopProblem();
    if (bad) return h('p', { class: 'ib-state warn' }, bad);
    const perm = Notification.permission;
    if (perm === 'denied') return h('div', { class: 'ib-state warn', role: 'status' }, h('b', {}, 'Blocked in your browser'), h('p', {}, 'Cully cannot ask again once a site is blocked. To turn it on: click the icon at the left of the address bar (a lock or sliders), set Notifications to Allow, then reload this page.'));
    if (perm === 'default' || !n.desktop && ui.explain) {
      if (perm === 'granted') return null;
      if (!ui.explain) return h('button', { type: 'button', class: 'btn small', 'data-act': 'explain', onclick: () => { ui.explain = true; redraw(true); } }, icon('eye'), 'Set up desktop notifications');
      return h('div', { class: 'ib-state', role: 'group', 'aria-label': 'Before your browser asks' },
        h('b', {}, 'Why Cully asks'), h('p', {}, 'When this tab is in the background, a small notification tells you a task needs you, failed or finished, so you do not have to keep checking. It shows only the task title and a short phrase, never a prompt, a command or file contents. You can turn it off at any time.'),
        h('div', { class: 'row' }, h('button', { type: 'button', class: 'btn small', 'data-act': 'ask', onclick: async () => { const r = await Notification.requestPermission(); ui.explain = false; if (r === 'granted') { setN('desktop', true); toast('Desktop notifications are on'); } else toast('Desktop notifications were not allowed', true); redraw(true); } }, 'Ask my browser'), h('button', { type: 'button', class: 'btn ghost small', onclick: () => { ui.explain = false; redraw(true); } }, 'Not now')));
    }
    return sw('Desktop notifications', n.desktop, (v) => { setN('desktop', v); redraw(true); }, 'Only while this tab is in the background', 'ib-desktop');
  }
  function settings() {
    const p = prefs(); const n = nprefs(); const mutedList = agents().filter((a) => muted(a.id));
    const kinds = Notification_ok() ? [
      sw('When a task needs you', p.needs, (v) => { setPrefs({ ...prefs(), needs: v }); redraw(true); }, 'Approvals and questions'),
      sw('When a task fails or hits a limit', p.failed, (v) => { setPrefs({ ...prefs(), failed: v }); redraw(true); }),
      sw('When a task finishes', p.finished, (v) => { setPrefs({ ...prefs(), finished: v }); redraw(true); })] : [];
    const status = h('p', { class: 'ib-test-out small faint', role: 'status', id: 'ib-test-out' }, ui.testOut || '');
    return h('aside', { class: 'ib-settings', 'aria-label': 'Notification settings' },
      h('h3', { class: 'ib-h' }, 'Notifications'),
      h('div', { class: 'ib-block' }, h('b', {}, 'Do not disturb'),
        dndOn() ? h('p', { class: 'small' }, 'On until ' + clockOf(st.dnd) + '. No sound or desktop alerts. Items still arrive here.') : h('p', { class: 'small faint' }, 'Silences sound and desktop alerts. Items still arrive here.'),
        h('div', { class: 'row ib-dnd-btns' }, ...dndOptions.map(([l, ms]) => h('button', { type: 'button', class: 'btn ghost small', onclick: () => setDnd(typeof ms === 'function' ? ms() : ms) }, l)), dndOn() ? h('button', { type: 'button', class: 'btn small', onclick: () => setDnd(0) }, 'Turn off') : null)),
      h('div', { class: 'ib-block' }, h('b', {}, 'Desktop'), permissionBlock(), ...kinds),
      h('div', { class: 'ib-block' }, h('b', {}, 'Sound'),
        sw('Play soft sounds', n.sound, (v) => { setN('sound', v); if (v) chime('finished', true); redraw(true); }, 'On by default. A few quiet notes made in the browser, no sound files.'),
        h('p', { class: 'small faint ib-sound-hint', id: 'ib-sound-hint', role: 'status', hidden: !audioLocked() }, 'Click anywhere on the page once to turn sound on. Browsers keep sound off until you do.'),
        n.sound ? h('div', { class: 'ib-sub' },
          sw('Finished tasks', n.chimeFinished, (v) => { setN('chimeFinished', v); redraw(true); }, 'Quieter while you are looking at the task'),
          sw('Problems and approvals', n.chimeProblems, (v) => { setN('chimeProblems', v); redraw(true); }, 'Failed, stuck, limit reached, approval requests and error messages'),
          sw('Proposals and dialogs', n.chimeProposals, (v) => { setN('chimeProposals', v); redraw(true); }, 'New agent or job proposals, confirm dialogs and messages with a button')) : null,
        h('label', { class: 'ib-vol' }, h('span', {}, 'Volume'), h('input', { type: 'range', min: '1', max: '10', step: '1', value: String(p.volume), 'aria-label': 'Chime volume', onchange: (e) => { setPrefs({ ...prefs(), volume: Number(e.target.value) }); chime('finished', true); } })),
        h('div', { class: 'row' }, h('button', { type: 'button', class: 'btn ghost small', id: 'ib-sound-test', onclick: () => { unlockAudio(); chime('finished', true); paintSoundHint(); } }, 'Test sound'))),
      h('div', { class: 'ib-block' }, h('b', {}, 'Other'),
        sw('Alert for approval requests', n.approvals, (v) => { setN('approvals', v); redraw(true); }, 'A message that stays until you answer, even with this tab open'),
        sw('Flash the tab title', n.flash, (v) => { setN('flash', v); redraw(true); }, 'The count in the tab title and icon always shows')),
      h('div', { class: 'ib-block' }, h('button', { type: 'button', class: 'btn small', id: 'ib-test', onclick: sendTest }, icon('send'), 'Send test notification'), status),
      mutedList.length ? h('div', { class: 'ib-block' }, h('b', {}, 'Muted tasks'), ...mutedList.map((a) => h('div', { class: 'row ib-mrow' }, h('span', { class: 'ib-mt' }, a.title), h('button', { type: 'button', class: 'btn ghost small', onclick: () => { delete st.mute[a.id]; changed(); } }, 'Watch')))) : null,
      h('p', { class: 'faint small' }, 'Approvals exist for Claude Code and Codex. Cursor runs edits without permission cards, so Cursor tasks never ask. An approval nobody answers is denied after ten minutes, even for a muted task.'));
  }
  const Notification_ok = () => !desktopProblem();
  function sendTest() {
    toast('Test notification: this is how a toast looks.');
    const n = nprefs(); let out;
    if (desktopProblem()) out = 'Desktop notifications are not available here, so only this message and the sound (if on) were tested.';
    else if (Notification.permission !== 'granted') out = 'Your browser has not allowed desktop notifications yet. Set them up above.';
    else if (!n.desktop) out = 'Desktop notifications are switched off above, so no desktop alert was sent.';
    else out = desktop('finished', { id: 'test', title: 'Test notification', files: [] }, true) ? 'Sent a desktop notification. Real ones appear only while this tab is in the background.' : 'The browser refused to show it.';
    if (n.sound) chime('finished', true);
    ui.testOut = out; const o = $('ib-test-out'); if (o) o.textContent = out;
  }

  // ---------- per-task watch or mute ----------
  function taskTools(a) {
    const m = muted(a.id);
    const kids = [h('button', { type: 'button', class: 'btn ghost small ib-watch', 'aria-pressed': String(m), title: m ? 'Muted: no sound or desktop alerts for this task. It still appears in the Inbox. Click to watch it again.' : 'Watching: alerts for this task follow your notification settings. Click to mute it.', onclick: () => {
      if (m) delete st.mute[a.id]; else st.mute[a.id] = Date.now();
      changed(); toast(m ? 'Watching ' + a.title : 'Muted ' + a.title + '. No sound or desktop alerts; it still shows in the Inbox.'); const cur = agents().find((x) => x.id === a.id); if (cur) K.drawAgentChrome(cur);
    } }, m ? svg(BELLOFF) : icon('eye'), m ? 'Muted' : 'Watching')];
    if (a.agent === 'cursor') kids.push(h('span', { class: 'chip ib-noask', title: 'Cursor runs its edits without permission cards, so this task never asks you to allow anything. Claude Code and Codex tasks do ask.' }, 'No approvals'));
    return kids;
  }
  function menuExtras(done) {
    return [h('div', { class: 'menu-note menu-sep', role: 'presentation' }, 'Do not disturb'),
      h('div', { class: 'ib-menu-dnd' }, dndOn() ? h('span', { class: 'small' }, 'On until ' + clockOf(st.dnd)) : null,
        ...dndOptions.map(([l, ms]) => h('button', { type: 'button', class: 'btn ghost small', onclick: () => { setDnd(typeof ms === 'function' ? ms() : ms); done(); } }, l)), dndOn() ? h('button', { type: 'button', class: 'btn small', onclick: () => { setDnd(0); done(); } }, 'Turn off') : null),
      h('a', { class: 'menu-note ib-menu-link', href: '#/inbox/settings', onclick: done }, 'All notification settings, and a test button')];
  }

  // ---------- age and countdown ----------
  function countdown(p) {
    const end = tms(p.expires); if (!end) return null;
    const left = end - Date.now();
    return h('span', { class: 'ib-count' + (left < 60000 ? ' soon' : ''), role: 'timer', 'data-expires': String(end), title: 'An approval nobody answers is denied by itself, and the task is told it was not allowed.' }, left > 0 ? 'Denies itself in ' + mmss(left) : 'Denying now');
  }
  function ageChip(a) {
    const asks = a.permissions || []; const now = Date.now();
    if (asks.length) { const t = Math.min(...asks.map((p) => tms(p.at) || now)); return now - t >= ASK_AGE_MIN * MIN ? h('span', { class: 'chip warn ib-agechip', title: 'This approval has waited a while. It denies itself after ten minutes.' }, 'waiting ' + waitWord(now - t)) : null; }
    if (a.state === 'waiting') { const t = tms(a.updated); return t && now - t >= 10 * MIN ? h('span', { class: 'chip ib-agechip' }, 'waiting ' + waitWord(now - t)) : null; }
    return null;
  }
  // approvals first (the one that has waited longest on top), then tasks waiting for a reply, then the rest in their own order
  function urgency(x, y) {
    const r = (a) => ((a.permissions || []).length ? 0 : a.state === 'waiting' ? 1 : 2);
    const t = (a) => ((a.permissions || []).length ? Math.min(...a.permissions.map((p) => tms(p.at) || Infinity)) : tms(a.updated) || Infinity);
    const rx = r(x), ry = r(y);
    return rx !== ry ? rx - ry : rx < 2 ? t(x) - t(y) : 0;
  }
  setInterval(() => {
    if (document.hidden) return;
    const now = Date.now();
    for (const el of document.querySelectorAll('[data-expires]')) { const left = Number(el.dataset.expires) - now; const t = left > 0 ? 'Denies itself in ' + mmss(left) : 'Denying now'; if (el.textContent !== t) el.textContent = t; el.classList.toggle('soon', left < 60000); }
    for (const el of document.querySelectorAll('.ib-age[data-since]')) { const t = el.dataset.pre + waitWord(now - Number(el.dataset.since)); if (el.textContent !== t) el.textContent = t; }
    if (Object.keys(st.snooze).some((k) => st.snooze[k] <= now)) sync(true);
  }, 1000);

  // ---------- the tab title ----------
  function titlePrefix() {
    const c = counts();
    return c.needs ? '(' + c.needs + ') needs you: ' : c.fresh ? '(' + c.fresh + ') new: ' : '';
  }

  // ---------- while you were away ----------
  let snap = null, hiddenAt = 0, downAt = 0;
  const takeSnap = () => { const by = {}; for (const a of agents()) by[a.id] = { state: a.state, cost: a.cost || 0, files: (a.files || []).length, events: a.events }; return { at: Date.now(), by }; };
  function away(since, why) {
    const s = since || snap; if (!s) return;
    const r = { fin: [], fail: [], wait: [], cost: 0, files: 0 };
    for (const a of agents()) {
      const was = s.by[a.id];
      if (a.state === 'done' && (!was || was.state !== 'done')) r.fin.push(a);
      else if (a.state === 'failed' && (!was || was.state !== 'failed')) r.fail.push(a);
      if (((a.permissions || []).length || a.state === 'waiting') && (!was || (was.state !== 'waiting' || was.events !== a.events))) r.wait.push(a);
      r.cost += Math.max(0, (a.cost || 0) - (was ? was.cost : 0)); r.files += Math.max(0, (a.files || []).length - (was ? was.files : 0));
    }
    if (!r.fin.length && !r.fail.length && !r.wait.length && r.cost < 0.005 && !r.files) return;
    drawAway(r, Date.now() - s.at, why);
  }
  function drawAway(r, ms, why) {
    let box = $('catchup');
    if (!box) { box = h('section', { id: 'catchup', class: 'catchup', 'aria-label': 'While you were away' }); const b = $('banner'); (b && b.parentNode ? b.parentNode : document.body).insertBefore(box, b ? b.nextSibling : null); }
    const chip = (n, one, many, cls) => (n ? h('span', { class: 'chip ' + cls }, n + ' ' + (n === 1 ? one : many)) : null);
    const first = r.wait[0] || r.fail[0] || r.fin[0];
    box.hidden = false;
    box.replaceChildren(h('div', { class: 'cu-main' }, h('b', {}, why === 'reconnect' ? 'Back online' : 'While you were away'), h('span', { class: 'faint small' }, why === 'reconnect' ? 'changes while the server was out of reach' : waitWord(ms) + ' in the background'),
      h('div', { class: 'cu-chips' }, chip(r.wait.length, 'task waiting for you', 'tasks waiting for you', 'warn'), chip(r.fail.length, 'failed', 'failed', 'bad'), chip(r.fin.length, 'finished', 'finished', 'ok'),
        r.cost >= 0.005 ? h('span', { class: 'chip' }, '$' + r.cost.toFixed(2) + ' spent') : null, r.files ? h('span', { class: 'chip' }, r.files + (r.files === 1 ? ' file changed' : ' files changed')) : null)),
      h('div', { class: 'row cu-acts' }, first ? h('a', { class: 'btn small', href: '#/task/' + first.id, onclick: () => { box.hidden = true; } }, r.wait.length ? 'Jump to the first that needs you' : 'Jump to ' + clip(first.title, 24)) : null,
        h('a', { class: 'btn ghost small', href: '#/inbox', onclick: () => { box.hidden = true; } }, 'Open inbox'),
        h('button', { type: 'button', class: 'iconbtn', 'aria-label': 'Dismiss', title: 'Dismiss', onclick: () => { box.hidden = true; } }, icon('x'))));
  }
  document.addEventListener('visibilitychange', async () => {
    if (document.hidden) { hiddenAt = Date.now(); snap = takeSnap(); return; }
    const was = hiddenAt; hiddenAt = 0; if (!was || Date.now() - was < AWAY_MS) return;
    const s = snap; try { await Promise.race([K.refresh(), new Promise((r) => setTimeout(r, 4000))]); } catch (_) { /* show what we have */ }
    away(s, 'hidden');
  });
  const liveEl = $('live');
  if (liveEl) new MutationObserver(() => {
    const down = liveEl.classList.contains('down');
    if (down && !downAt) { downAt = Date.now(); snap = takeSnap(); }
    else if (!down && downAt) { const t = downAt; downAt = 0; setTimeout(async () => { try { await K.refresh(); } catch (_) { /* later */ } if (!document.hidden) away(snap && snap.at <= t ? snap : null, 'reconnect'); }, 400); }
  }).observe(liveEl, { attributes: true, attributeFilter: ['class'] });
  setInterval(() => { if (!document.hidden && !downAt && agents().length) snap = takeSnap(); }, 5000); // the last picture of things while you were looking

  window.CullyInbox = { sync, mountButton, page, quiet, notifyDesktop, chime, taskTools, menuExtras, ageChip, countdown, urgency, titlePrefix, counts, state: () => st };
  setInterval(() => sync(false), 3000);
  sync(true);
})();
