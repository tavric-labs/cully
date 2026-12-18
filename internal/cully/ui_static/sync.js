// Sync through your Cully memory (MCP mode only). Draws the Sync card, the Setup step and the Sessions
// panel. Every element is built with the page's h() helper handed over by app.js; nothing is parsed from
// a string, so remote text (titles, summaries, agent instructions) is only ever shown as text.
(function () {
  let X = null; // { h, api, toast, icon, openAgentForm, goSession }
  const S = { st: null, agents: null, startedAt: 0, base: 0, timer: 0, filter: 'all', remote: null, q: '', machine: '', err: '' };
  const post = (p, b) => X.api(p, { method: 'POST', body: JSON.stringify(b || {}) });
  const plural = (n, one, many) => n + ' ' + (n === 1 ? one : many || one + 's');

  function minutesFor(calls) { return calls <= 1 ? 'about a minute' : calls <= 5 ? 'a few minutes' : 'about ' + Math.max(2, Math.round(calls * 0.7)) + ' minutes'; }

  function summarySentence(st) {
    const m = (st.machine || {}).name || 'this machine';
    const r = st.remote || {};
    if (!r.checked) return 'This machine is "' + m + '". Cully has not looked in your memory yet: Bring them here fetches your sessions, agents and rules from other machines.';
    const others = (r.machines || []).length;
    const bits = [plural(r.sessions || 0, 'session') + ' from ' + plural(others, 'other machine')];
    if (r.agents) bits.push(plural(r.agents, 'agent'));
    return 'This machine is "' + m + '". Your Cully memory has ' + bits.join(' and ') + (r.rules ? ' and your workflow rules' : '') + '.';
  }

  function budgetNote(st) {
    const b = st.budget || {};
    if (!b.estimateCalls) return 'Nothing is waiting to be shared. Each call to your memory costs a small amount of model time.';
    return 'Waiting: about ' + plural(b.pushCalls || 0, 'call') + ' to share and ' + plural(b.pullCalls || 0, 'call') + ' to check (' + minutesFor(b.estimateCalls) + ', about ' + Math.round((b.estimateTokens || 0) / 1000) + 'k tokens). One run makes at most ' + b.capCalls + ' calls and can be repeated to continue.';
  }

  async function load(force) {
    try { S.st = await X.api('/api/sync/state'); S.err = ''; } catch (e) { S.err = e.message; }
    const run = (S.st && S.st.run) || {};
    if (run.busy && !S.timer) S.timer = setInterval(() => { redrawAll(true); }, 3000);
    if (!run.busy && S.timer) { clearInterval(S.timer); S.timer = 0; if (run.last) { X.toast(run.kind === 'local' ? run.last.error || run.last.note : run.kind === 'push' ? 'Shared: ' + plural(run.last.sent || 0, 'record') : 'Fetched: ' + plural(run.last.sent || 0, 'new session')); S.agents = null; S.remote = null; } }
    return S.st;
  }

  const roots = new Set();
  function redrawAll(reload) {
    for (const r of [...roots]) { if (!r.isConnected) { roots.delete(r); continue; } r.redraw(reload); }
    if (!roots.size && S.timer) { clearInterval(S.timer); S.timer = 0; }
  }

  function mount(kind, draw) {
    const root = X.h('div', { class: 'sy sy-' + kind });
    root.redraw = async (reload) => { if (reload !== false) await load(); root.replaceChildren(...draw()); root.dispatchEvent(new Event('sy-drawn')); };
    roots.add(root);
    root.redraw();
    return root;
  }

  async function run(kind) {
    S.err = '';
    try { await post('/api/sync/' + kind); S.base = (S.st && S.st.pending && S.st.pending.push) || 0; S.startedAt = Date.now(); } catch (e) {
      if (/paused/i.test(e.message) && confirm(e.message)) { try { await post('/api/sync/' + kind + '?anyway=1'); } catch (e2) { S.err = e2.message; } } else S.err = e.message;
    }
    redrawAll(true);
  }

  function nameEditor(st) {
    const inp = X.h('input', { type: 'text', 'aria-label': 'Machine name', autocomplete: 'off', maxlength: '40' });
    inp.value = (st.machine || {}).name || '';
    const save = X.h('button', { class: 'btn ghost small', onclick: async () => {
      try { await post('/api/sync/machine', { name: inp.value }); X.toast('Machine name saved'); redrawAll(true); } catch (e) { X.toast(e.message, true); }
    } }, 'Save name');
    return X.h('div', { class: 'sy-name' }, X.h('label', { class: 'faint small' }, 'Name of this machine'), inp, save);
  }

  function progress(st) {
    const run = st.run || {};
    if (!run.busy) {
      const l = run.last;
      if (l && run.kind === 'local') return X.h('p', { class: l.error ? 'err' : 'faint small' }, [l.note, l.error].filter(Boolean).join(' '));
      if (!l) return null;
      return X.h('p', { class: 'faint small' }, (run.kind === 'push' ? 'Last share: ' : 'Last check: ') + plural(l.calls || 0, 'call') + ', ' + (l.done ? 'finished.' : 'more is waiting, run it again to continue.') + (l.error ? ' ' + l.error : '') + (l.note ? ' ' + l.note : ''));
    }
    if (run.busy === 'local') return X.h('p', { role: 'status' }, 'Syncing local data. Each saved record is checkpointed.');
    const left = (st.pending || {}).push || 0;
    const pct = run.kind === 'push' && S.base ? Math.max(5, Math.min(95, Math.round(100 * (S.base - left) / S.base))) : 40;
    const fill = X.h('div', { class: 'sy-bar' + (run.kind === 'push' ? '' : ' sy-indet') });
    fill.style.width = pct + '%'; // the page's CSP forbids a style attribute, so the width goes through the CSSOM (it used to be ignored and the bar always looked full)
    return X.h('div', { class: 'sy-prog', role: 'progressbar', 'aria-label': 'Sync progress', 'aria-valuenow': String(pct) }, fill,
      X.h('span', { class: 'faint small' }, (run.kind === 'push' ? 'Sharing this machine\'s sessions' : 'Bringing your sessions here') + '. Each call takes up to a minute.'));
  }

  function controls(st) {
    const busy = !!(st.run || {}).busy;
    return X.h('div', { class: 'row' },
      st.localUpload ? X.h('button', { class: 'btn', disabled: busy, onclick: () => {
        if (confirm('Sync this machine’s local memory, tasks, agents and encrypted UI data to your approved MCP account? UI data can include prompts and transcript excerpts. Existing checkpoints will be reused.')) run('local');
      } }, X.icon('send'), 'Sync local data') : null,
      X.h('button', { class: 'btn', disabled: busy || !st.connected, onclick: () => run('pull') }, X.icon('down'), 'Bring them here'),
      X.h('button', { class: 'btn ghost', disabled: busy || !st.connected, onclick: () => run('push') }, X.icon('send'), 'Share this machine\'s sessions'));
  }

  function body(st) {
    if (!st) return [X.h('p', { class: 'faint' }, S.err || 'Loading')];
    if (st.mode !== 'mcp') return [X.h('p', { class: 'faint' }, 'MCP mode only. In local mode everything stays on this machine. Choose MCP mode in Setup to keep your sessions across machines.')];
    const kids = [X.h('p', {}, summarySentence(st))];
    if (st.localUpload) kids.push(X.h('p', {}, 'Sync local data uploads this machine’s memory, agents and encrypted UI history. You can resume an interrupted upload here or with ', X.h('code', {}, 'cully ui sync'), '.'));
    else kids.push(X.h('p', { class: 'faint small' }, 'To sync all local data, approve private UI storage under Change mode in Setup.'));
    if (!st.connected && !st.localUpload) kids.push(X.h('p', { class: 'err' }, 'The Cully MCP is not connected yet, so there is nothing to sync with. Sign in from the MCP chip at the top.'));
    kids.push(controls(st), progress(st), X.h('p', { class: 'faint small' }, budgetNote(st)));
    if (st.waiting) kids.push(X.h('p', { class: 'faint small' }, plural(st.waiting, 'session') + ' on this machine are not summarised yet and wait until they are.'));
    if (S.err) kids.push(X.h('div', { class: 'err' }, S.err));
    kids.push(nameEditor(st), X.h('p', { class: 'faint small' }, st.note || ''));
    return kids;
  }

  // ---- found agents and rules

  async function loadAgents() {
    if (S.agents) return S.agents;
    try { S.agents = await X.api('/api/sync/remote/agents'); } catch (_) { S.agents = { agents: [], rules: false }; }
    return S.agents;
  }

  function agentRows(data, again) {
    const rows = [];
    for (const a of data.agents || []) {
      const restored = !!a.restored;
      const where = a.match ? 'Folder: ' + a.match.name + ' (found here by ' + (a.match.how === 'remote' ? 'its repo' : 'its name') + ')' : a.folderName ? 'Folder "' + a.folderName + '" is not on this machine: you choose one' : 'No folder';
      rows.push(X.h('div', { class: 'sy-item' },
        X.h('div', {}, X.h('b', {}, a.name), a.machine ? X.h('span', { class: 'chip' }, 'from ' + a.machine) : null, restored ? X.h('span', { class: 'chip ok' }, 'Already here') : null),
        X.h('p', { class: 'faint small' }, a.role + ' ' + where + '.'),
        restored ? null : X.h('div', { class: 'row' },
          X.h('button', { class: 'btn small', onclick: async () => {
            let tools = null; try { tools = await X.api('/api/admin/tools'); } catch (e) { X.toast(e.message, true); return; }
            X.openAgentForm({ name: a.name, role: a.role, instructions: a.instructions, scope: a.scope, folder: a.match ? a.match.path : '', groups: a.groups && Object.keys(a.groups).length ? a.groups : Object.fromEntries(tools.presets.map((p) => [p.id, p.on])), mode: a.mode || 'edit', schedule: a.schedule || '', enabled: false, approved: false }, tools, () => { S.agents = null; redrawAll(true); });
          } }, 'Review'),
          X.h('button', { class: 'btn ghost small', title: 'Creates a draft. Nothing runs until you approve it.', onclick: async () => {
            try { await post('/api/sync/remote/agents/' + a.id + '/restore', { folder: a.match ? a.match.path : '' }); X.toast(a.name + ' was restored as a draft'); S.agents = null; redrawAll(true); } catch (e) { X.toast(e.message, true); }
          } }, 'Restore as draft'))));
    }
    return rows;
  }

  function rulesBlock(data) {
    if (!data.rules && !data.policy) return null;
    const out = X.h('div', { class: 'sy-item' }, X.h('b', {}, 'Your workflow rules' + (data.rulesFrom ? ' from ' + data.rulesFrom : '')), X.h('p', { class: 'faint small' }, 'Review the change first. Nothing is written until you approve it, and the change can be rolled back from the ledger.'));
    const box = X.h('div', {});
    const show = async () => {
      try {
        const v = await post('/api/sync/remote/rules/restore', { approve: false });
        const lines = (v.diff || []).filter((d) => d.op !== ' ').slice(0, 60).map((d) => X.h('div', { class: 'sy-diff ' + (d.op === '+' ? 'add' : 'del') }, d.op + ' ' + d.text));
        const plines = (v.policyDiff || []).filter((d) => d.op !== ' ').slice(0, 60).map((d) => X.h('div', { class: 'sy-diff ' + (d.op === '+' ? 'add' : 'del') }, d.op + ' ' + d.text));
        box.replaceChildren(X.h('div', { class: 'sy-diffbox' }, ...(lines.length ? lines : [X.h('p', { class: 'faint small' }, 'No difference from your current rules.')])),
          X.h('div', { class: 'row' }, X.h('button', { class: 'btn small', onclick: async () => {
            try { await post('/api/sync/remote/rules/restore', { approve: true }); X.toast('Rules installed. You can roll it back from the ledger.'); S.agents = null; redrawAll(true); } catch (e) { X.toast(e.message, true); }
          } }, 'Approve and install the rules')),
          data.policy ? X.h('div', { class: 'sy-policy' }, X.h('b', {}, 'Your tool policy'),
            X.h('p', { class: 'faint small' }, 'Only changes that make your policy stricter are imported: block rules are added and asking about risky commands is turned on. Nothing is ever loosened. This is approved on its own.'),
            X.h('div', { class: 'sy-diffbox' }, ...(plines.length ? plines : [X.h('p', { class: 'faint small' }, 'No stricter changes to import.')])),
            (v.policyNotImported || []).length ? X.h('p', { class: 'faint small' }, 'Not imported, because it would loosen the policy: ' + v.policyNotImported.join('; ') + '.') : null,
            plines.length ? X.h('div', { class: 'row' }, X.h('button', { class: 'btn small', onclick: async () => {
              try { await post('/api/sync/remote/rules/restore', { approvePolicy: true }); X.toast('Stricter policy applied. You can roll it back from the ledger.'); redrawAll(true); } catch (e) { X.toast(e.message, true); }
            } }, 'Apply the stricter policy')) : null) : null);
      } catch (e) { box.replaceChildren(X.h('div', { class: 'err' }, e.message)); }
    };
    out.append(X.h('div', { class: 'row' }, X.h('button', { class: 'btn ghost small', onclick: show }, 'Review the change')), box);
    return out;
  }

  function found(st) {
    const holder = X.h('div', { class: 'sy-found' });
    if (!st || st.mode !== 'mcp' || !st.remote || (!st.remote.agents && !st.remote.rules)) return holder;
    loadAgents().then((data) => {
      const rows = agentRows(data);
      const nA = (data.agents || []).filter((a) => !a.restored).length;
      const rb = rulesBlock(data);
      if (!nA && !rb) return;
      holder.replaceChildren(X.h('h3', {}, 'Found ' + (nA ? plural(nA, 'agent') : '') + (nA && data.rules ? ' and ' : '') + (data.rules ? 'your workflow rules' : '') + ' from your Cully memory'), ...rows, rb);
    });
    return holder;
  }

  // ---- sessions from other machines

  const FILTERS = [['all', 'All'], ['here', 'This machine'], ['others', 'Other machines']];

  async function loadRemote() {
    try { S.remote = await X.api('/api/sync/remote/sessions?limit=100' + (S.machine ? '&machine=' + encodeURIComponent(S.machine) : '') + (S.q ? '&q=' + encodeURIComponent(S.q) : '')); } catch (_) { S.remote = { sessions: [], total: 0, failed: true }; }
  }

  function continueDialog(r, done) {
    const inp = X.h('input', { type: 'text', 'aria-label': 'Folder on this machine', placeholder: 'Full path of a folder on this machine', autocomplete: 'off' });
    inp.value = r.match ? r.match.path : '';
    const err = X.h('div', { class: 'err', hidden: true });
    const go = X.h('button', { class: 'btn' }, 'Continue here');
    const holder = X.h('div', {});
    go.addEventListener('click', async () => {
      go.disabled = true; err.hidden = true;
      try {
        // the message is shown first: it is built from text another machine wrote, so you read it before it starts
        const pv = await post('/api/sync/remote/sessions/' + r.ref + '/continue', { folder: inp.value, preview: true });
        const start = X.h('button', { class: 'btn' }, 'Start the task');
        start.addEventListener('click', async () => {
          start.disabled = true;
          try { const a = await post('/api/sync/remote/sessions/' + r.ref + '/continue', { folder: inp.value }); done(a); } catch (e) { err.textContent = e.message; err.hidden = false; start.disabled = false; }
        });
        holder.replaceChildren(X.h('p', { class: 'faint small' }, 'This is the first message the task will get. The part inside untrusted_notes was written on another machine.'), X.h('pre', { class: 'sy-preview' }, pv.prompt || ''),
          X.h('div', { class: 'row' }, start, X.h('button', { class: 'btn ghost', onclick: () => { holder.replaceChildren(); go.disabled = false; } }, 'Cancel')));
      } catch (e) { err.textContent = e.message; err.hidden = false; go.disabled = false; }
    });
    return X.h('div', { class: 'sy-cont' }, X.h('p', { class: 'faint small' }, r.match ? 'Found a matching folder here (by ' + (r.match.how === 'remote' ? 'its repo' : 'its name') + '). Change it if you like.' : 'No matching folder was found here. Choose where to continue.'), inp, err, go, holder);
  }

  function remoteRow(r) {
    const when = new Date(r.updated).toLocaleDateString();
    const box = X.h('div', {});
    const open = X.h('button', { class: 'btn ghost small', onclick: () => box.replaceChildren(continueDialog(r, (a) => { X.toast('Started a task from the summary'); if (X.goTask) X.goTask(a); })) }, 'Continue here');
    return X.h('div', { class: 'sy-item sy-rs' },
      X.h('div', {}, X.h('span', { class: 'chip sy-from' }, 'from ' + r.machine), X.h('span', { class: 'chip' }, (r.agent || 'claude')), r.kind === 'task' ? X.h('span', { class: 'chip' }, 'Task') : null, X.h('b', {}, ' ' + (r.title || 'Not named'))),
      r.summary ? X.h('p', { class: 'faint small' }, r.summary) : null,
      X.h('p', { class: 'faint small' }, [r.folder, r.remote, r.branch, when].filter(Boolean).join(', ')),
      X.h('div', { class: 'row' }, open), box);
  }

  function sessionsPanel() {
    const root = X.h('div', { class: 'sy sy-sessions' });
    roots.add(root);
    const draw = async () => {
      await load(false);
      const st = S.st;
      if (!st || st.mode !== 'mcp' || !st.remote || !st.remote.sessions) { root.replaceChildren(); return; }
      if (!S.remote) await loadRemote();
      const sel = X.h('div', { class: 'sy-filter', role: 'group', 'aria-label': 'Which sessions' }, ...FILTERS.map(([id, label]) => X.h('button', { class: 'chip' + (S.filter === id ? ' on' : ''), 'aria-pressed': S.filter === id ? 'true' : 'false', onclick: () => { S.filter = id; draw(); showHistory(); } }, label)));
      const kids = [X.h('div', { class: 'row' }, X.h('b', {}, 'Sessions on other machines'), sel)];
      if (S.filter !== 'here') {
        const machines = (st.remote.machines || []);
        const msel = X.h('select', { 'aria-label': 'Machine' }, X.h('option', { value: '' }, 'All other machines'), ...machines.map((m) => X.h('option', Object.assign({ value: m.name }, S.machine === m.name ? { selected: true } : {}), m.name + ' (' + m.count + ')')));
        msel.addEventListener('change', async () => { S.machine = msel.value; S.remote = null; draw(); });
        const q = X.h('input', { type: 'search', 'aria-label': 'Search other machines', placeholder: 'Search sessions from other machines', autocomplete: 'off' });
        q.value = S.q;
        q.addEventListener('change', async () => { S.q = q.value; S.remote = null; draw(); });
        kids.push(X.h('div', { class: 'row' }, msel, q), X.h('p', { class: 'faint small' }, 'These are records only: the session files stayed on the machines that made them. Continue here starts a new task from the stored summary. They are read only.'));
        const list = (S.remote && S.remote.sessions) || [];
        kids.push(...list.map(remoteRow));
        if (S.remote && S.remote.total > list.length) kids.push(X.h('p', { class: 'faint small' }, 'Showing ' + list.length + ' of ' + S.remote.total + '. Search to narrow them.'));
        if (S.remote && S.remote.failed) kids.push(X.h('p', { class: 'err', role: 'alert' }, 'Could not load the sessions from other machines. ', X.h('button', { type: 'button', class: 'btn ghost small', onclick: () => { S.remote = null; draw(); } }, 'Try again')));
        else if (!list.length) kids.push(X.h('p', { class: 'faint' }, 'Nothing matches.'));
      }
      root.replaceChildren(...kids);
      showHistory(); // a redrawn page list must not come back while only other machines are chosen
    };
    root.redraw = () => draw();
    draw();
    return root;
  }

  // Hides the page's own list of this machine's sessions when only other machines are chosen.
  function showHistory() { const el = document.getElementById('history'); if (el) el.hidden = S.filter === 'others'; }

  window.CullySync = {
    init(ctx) { X = ctx; },
    card() { return mount('card', () => [X.h('h3', {}, 'Sync from your Cully memory'), ...body(S.st), found(S.st)]); },
    step() { return mount('step', () => [X.h('h2', {}, 'Sync from your Cully memory'), X.h('p', { class: 'faint' }, 'Share sessions sends summaries. Bring them here fetches summaries from your other machines. You can use a summary to start a new task.'), ...body(S.st), found(S.st)]); },
    sessionsPanel,
    synced() { return !!(S.st && (S.st.lastPull || S.st.lastPush)); },
    // sync is in use (or failed to say): a page shows its sync box only then, not just to say it is for MCP mode only
    active() { return !!(S.st ? S.st.mode === 'mcp' : S.err); },
    summarySentence, budgetNote, minutesFor,
  };
})();
