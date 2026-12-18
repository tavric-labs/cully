// Memory backfill and copy-memory. Two self-contained cards, built with the page's h() helper that app.js hands
// over in init(); nothing is parsed from a string, so text from sessions is only ever shown as text.
//
//   window.CullyBackfill.panel()      Capture memory from past analysed sessions: preview first (a dry run that writes
//                                     nothing), then a run with a token cap, live progress and a Stop button.
//   window.CullyBackfill.copyPanel()  Copy memory between Local and MCP mode, after an explicit confirmation.
//
// Where they hook in: Setup, Your mode shows both under Memory capture (suModeDetail in app.js). The Memory page
// attaches panel() with one line, where it lists its sections:  kids.push(window.CullyBackfill.panel());
(function () {
  let X = null; // { h, api, toast, confirmDialog }
  const post = (p, b) => X.api(p, { method: 'POST', body: JSON.stringify(b || {}) });
  const plural = (n, one, many) => n + ' ' + (n === 1 ? one : many || one + 's');
  const kTok = (n) => (n >= 1000000 ? (n / 1000000).toFixed(1) + 'M' : n >= 1000 ? Math.round(n / 1000) + 'k' : String(n));
  const when = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleDateString(); };

  function init(helpers) { X = helpers; }

  // A card that redraws itself from its own state and polls while a job runs. It stops polling once it leaves the page.
  function card(kind, draw, poll) {
    const root = X.h('div', { class: 'su-capture bf bf-' + kind });
    let timer = 0;
    const tick = async () => {
      if (!root.isConnected) { clearInterval(timer); timer = 0; return; }
      const running = await poll();
      redraw();
      if (!running) { clearInterval(timer); timer = 0; }
    };
    const redraw = () => root.replaceChildren(...draw(() => { if (!timer) timer = setInterval(tick, 1500); }));
    root.addEventListener('bf-refresh', () => { redraw(); });
    poll().then((running) => { redraw(); if (running && !timer) timer = setInterval(tick, 1500); });
    return root;
  }

  // ---- backfill

  const B = { st: null, defaultCap: 0, paused: false, hosted: false, plan: null, cap: '', err: '', busy: false };

  async function loadBackfill() {
    try {
      const r = await X.api('/api/memory-backfill');
      if (B.paused !== r.paused) B.plan = null;
      B.st = r.state; B.defaultCap = r.defaultCap; B.paused = r.paused; B.hosted = r.hosted; B.err = '';
    } catch (e) { B.err = e.message; }
    return !!(B.st && B.st.status === 'running');
  }

  const capNumber = () => { const n = parseInt(B.cap, 10); return Number.isFinite(n) && n > 0 ? n : 0; }; // empty means no limit

  function planSummary(p) {
    const lines = [
      plural(p.sessions, 'analysed session') + ' found.',
      'Would create ' + p.create + ', update ' + p.update + '; ' + p.unchanged + ' already up to date; ' + p.skipped + ' left out.',
      'About ' + kTok(p.tokens) + ' estimated tokens in all; ' + plural(p.inCap, 'record') + ' (about ' + kTok(p.tokensCap) + ')' + (p.cap ? ' fit the ' + kTok(p.cap) + ' cap' : ' would be written, with no token limit') + (p.left ? ', and ' + p.left + ' would wait for another run.' : '.'),
    ];
    return lines;
  }

  function planList(p) {
    const items = (p.items || []).filter((i) => i.action !== 'unchanged').slice(0, 12);
    if (!items.length) return null;
    return X.h('ul', { class: 'su-list' }, ...items.map((i) => X.h('li', { class: 'su-file' },
      X.h('div', { class: 'row' }, X.h('b', {}, i.title), X.h('span', { class: 'pill ' + (i.action === 'skip' ? 'warn' : '') }, i.action === 'skip' ? 'Left out' : i.action === 'create' ? 'Would create' : 'Would update'), X.h('span', { class: 'sp' }), X.h('span', { class: 'faint small' }, when(i.updated))),
      X.h('p', { class: 'faint small' }, i.folder + (i.reason ? ', ' + i.reason : '')))));
  }

  async function preview() {
    B.busy = true; B.err = ''; B.plan = null; refreshBackfill();
    try { B.plan = await post('/api/memory-backfill/dry-run', { cap: capNumber() }); } catch (e) { B.err = e.message; }
    B.busy = false; refreshBackfill();
  }

  function run() {
    const p = B.plan; if (!p) return;
    X.confirmDialog({ title: 'Write memory from ' + plural(p.inCap, 'past session') + '?',
      body: ['Cully will save a short summary of each analysed session, newest first, using the analysis it already has. It will not analyse anything new.',
        'Up to about ' + kTok(p.tokensCap) + ' estimated tokens' + (p.hosted ? ' (each record is one short model call to your server)' : ' (the text written; no model call)') + '. You can stop at any time, and running it again continues.'],
      confirmLabel: 'Write memory', danger: false,
      onConfirm: async () => {
        try { B.st = await post('/api/memory-backfill/run', { cap: capNumber(), confirm: true }); B.err = ''; B.plan = null; } catch (e) { B.err = e.message; }
        refreshBackfill(true);
      } });
  }

  async function stop() { try { B.st = await post('/api/memory-backfill/stop'); } catch (e) { B.err = e.message; } refreshBackfill(); }

  let bfRoot = null;
  function refreshBackfill(poll) {
    if (!bfRoot) return;
    if (poll) loadBackfill().then(() => bfRoot.dispatchEvent(new Event('bf-refresh')));
    else bfRoot.dispatchEvent(new Event('bf-refresh'));
  }

  function progressView(st) {
    const total = Math.max(st.total, 1);
    return X.h('div', { class: 'bf-prog', role: 'status' },
      X.h('progress', { max: String(total), value: String(Math.min(st.done, total)), 'aria-label': 'Backfill progress' }),
      X.h('p', {}, st.done + ' of ' + st.total + ' records, about ' + kTok(st.tokens) + (st.cap ? ' of the ' + kTok(st.cap) + ' token cap. ' : ' estimated tokens so far. ') + (st.current ? 'Now: ' + st.current : '')),
      X.h('div', { class: 'row' }, X.h('button', { class: 'btn ghost small', onclick: stop }, 'Stop')));
  }

  function drawBackfill(start) {
    const st = B.st || { status: 'idle' };
    const running = st.status === 'running';
    if (running) start();
    const cap = X.h('input', { type: 'number', min: '5000', step: '1000', 'aria-label': 'Optional token cap for one run', placeholder: 'No limit', autocomplete: 'off' });
    cap.value = B.cap;
    cap.addEventListener('input', () => {
      B.cap = cap.value; B.plan = null;
      // A preview describes one cap. Hide its action as soon as that cap changes.
      if (bfRoot) { const plan = bfRoot.querySelector('.bf-plan'); if (plan) plan.remove(); }
    });
    const kids = [X.h('h3', {}, 'Backfill memory from past sessions'),
      X.h('p', { class: 'faint small' }, 'Add summaries from sessions Cully already analysed. Preview the records and estimated cost before saving. Existing capture exclusions apply; conversations are never imported.')];
    if (B.paused) kids.push(X.h('p', { class: 'faint small', role: 'status' }, 'Capture is paused. Resume capture to import past sessions.'));
    kids.push(X.h('div', { class: 'row bf-controls' }, X.h('label', { class: 'mem-lab' }, 'Token cap (optional)', cap),
      X.h('button', { class: 'btn ghost small', disabled: running || B.busy, onclick: preview }, B.busy ? 'Previewing…' : 'Preview (dry run)')));
    if (running) kids.push(progressView(st));
    else {
      if (st.status !== 'idle' && st.message) {
        kids.push(X.h('p', { class: st.status === 'failed' ? 'err' : 'faint small' }, st.message + ' Created ' + st.created + ', updated ' + st.updated + ', unchanged ' + st.unchanged + ', left out ' + st.skipped + (st.left ? ', ' + st.left + ' still waiting' : '') + '.'));
      }
      if (B.plan) {
        kids.push(X.h('div', { class: 'bf-plan' }, ...planSummary(B.plan).map((l) => X.h('p', {}, l)), planList(B.plan), B.plan.note ? X.h('p', { class: 'faint small' }, B.plan.note) : null,
          X.h('div', { class: 'row' }, X.h('button', { class: 'btn small', disabled: B.plan.paused || !B.plan.inCap, onclick: run }, B.plan.inCap ? 'Write ' + plural(B.plan.inCap, 'record') : 'Nothing to write'))));
      }
    }
    if (B.err) kids.push(X.h('div', { class: 'err' }, B.err));
    return kids;
  }

  function panel() {
    bfRoot = card('run', drawBackfill, loadBackfill);
    return bfRoot;
  }

  // ---- copy memory between modes

  const C = { st: null, hosted: false, defaultCap: 0, err: '', confirm: false };
  const DIR = { 'to-mcp': 'this computer into your server', 'to-local': 'your server onto this computer' };

  async function loadCopy() {
    try { const r = await X.api('/api/memory-copy'); C.st = r.state; C.hosted = r.hosted; C.defaultCap = r.defaultCap; C.err = ''; } catch (e) { C.err = e.message; }
    return !!(C.st && C.st.status === 'running');
  }

  let cpRoot = null;
  const refreshCopy = (poll) => { if (!cpRoot) return; if (poll) loadCopy().then(() => cpRoot.dispatchEvent(new Event('bf-refresh'))); else cpRoot.dispatchEvent(new Event('bf-refresh')); };

  async function startCopy(direction, dryRun) {
    try { C.st = await post('/api/memory-copy', { direction, dryRun, cap: C.defaultCap, confirm: !dryRun }); C.err = ''; } catch (e) { C.err = e.message; }
    refreshCopy(true);
  }

  function confirmCopy(direction) {
    X.confirmDialog({ title: 'Copy memory from ' + DIR[direction] + '?',
      body: ['Every record is copied by its key, so copying again never makes a second copy. Records without a key get a key made from their text. A record that is locked or edited by hand on the other side is left alone.',
        'Nothing is deleted on either side. ' + (direction === 'to-mcp' ? 'Each record is one short model call to your server.' : 'Reading your server costs a few short model calls.')],
      confirmLabel: 'Copy memory', danger: false, onConfirm: () => startCopy(direction, false) });
  }

  function resultText(r) {
    const bits = [plural(r.found, 'record') + ' read'];
    if (r.dryRun) bits.push(plural(r.sent, 'record') + ' would be copied');
    else { if (r.created) bits.push(r.created + ' new'); if (r.updated) bits.push(r.updated + ' updated'); if (r.unchanged) bits.push(r.unchanged + ' already there'); if (r.locked) bits.push(r.locked + ' left alone because they are locked'); if (r.sent) bits.push(r.sent + ' sent'); }
    if (r.legacy) bits.push(r.legacy + ' without a key got one made from their text');
    if (r.unsupp) bits.push(r.unsupp + ' task records are not copied');
    if (r.blocked) bits.push(r.blocked + ' held back by the secret check');
    return bits.join('; ') + '.';
  }

  function drawCopy(start) {
    const st = C.st || { status: 'idle', result: {} };
    const running = st.status === 'running';
    if (running) start();
    const kids = [X.h('h3', {}, 'Copy memory between modes'),
      X.h('p', { class: 'faint small' }, 'Copy records between this computer and your server. Preview first; existing protected records are kept and nothing is deleted.')];
    if (!C.hosted) {
      kids.push(X.h('p', { class: 'faint small' }, 'To copy, switch to MCP mode, then start Cully against your server (cully ui --mcp-url URL) and open this page again. From there you can copy in either direction.'));
    } else {
      for (const d of ['to-mcp', 'to-local']) {
        kids.push(X.h('div', { class: 'row' }, X.h('b', {}, 'Copy ' + DIR[d]),
          X.h('span', { class: 'sp' }),
          X.h('button', { class: 'btn ghost small', disabled: running, onclick: () => startCopy(d, true) }, 'Preview'),
          X.h('button', { class: 'btn small', disabled: running, onclick: () => confirmCopy(d) }, 'Copy')));
      }
    }
    if (running) kids.push(X.h('div', { class: 'bf-prog', role: 'status' }, X.h('p', {}, (st.result.dryRun ? 'Previewing' : 'Copying') + ' ' + DIR[st.result.direction] + '. ' + resultText(st.result)),
      X.h('div', { class: 'row' }, X.h('button', { class: 'btn ghost small', onclick: async () => { try { C.st = await post('/api/memory-copy/stop'); } catch (e) { C.err = e.message; } refreshCopy(); } }, 'Stop'))));
    else if (st.status !== 'idle') kids.push(X.h('p', { class: st.status === 'failed' ? 'err' : 'faint small' }, (st.result.dryRun ? 'Preview: ' : 'Copy: ') + (st.message || '') + ' ' + resultText(st.result)));
    if (C.err) kids.push(X.h('div', { class: 'err' }, C.err));
    return kids;
  }

  function copyPanel() {
    cpRoot = card('copy', drawCopy, loadCopy);
    return cpRoot;
  }

  // Capture settings can change while this cached card remains mounted. Refresh
  // from the server rather than leaving an obsolete paused warning or preview.
  async function refresh() {
    await loadBackfill();
    refreshBackfill();
  }

  window.CullyBackfill = { init, panel, copyPanel, refresh };
})();
