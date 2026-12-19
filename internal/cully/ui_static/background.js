(() => {
  'use strict';
  // The Background work page: every worker Cully runs on its own, what it costs, and the controls.
  // app.js hands over its helpers in window.CullyKit. Everything is built with DOM calls, never from strings,
  // and the meters are sized through the CSSOM (the page's content security policy forbids inline styles).
  const K = () => window.CullyKit;
  const STATUS = { idle: 'Idle', running: 'Running', paused: 'Paused', failed: 'Failed', 'skipped-budget': 'Budget reached' };
  const CLASS = { free: ['Free', 'No model, no tokens'], cheap: ['Cheap', 'A short model call now and then'], paid: ['Paid', 'Model calls on a short schedule, or whole agent sessions'] };
  const RESULT = { ok: 'Worked', failed: 'Failed', paused: 'Paused', budget: 'Budget reached', backoff: 'Waiting to retry', dead: 'Stopped', busy: 'Busy', 'nothing-due': 'Nothing due' };
  const GROUPS = [
    ['paid', 'Spends tokens', 'These call a model on a short schedule or start whole agent sessions. They carry a daily budget.'],
    ['cheap', 'Spends a little', 'A short model call at most every few hours, and only when something new has happened.'],
    ['free', 'Free', 'These read files and count. They never call a model.'],
  ];
  const BUDGETS = [200000, 400000, 600000, 1000000, 2000000, -1];

  const tok = (n) => {
    if (n == null || !Number.isFinite(+n)) return '0';
    n = Math.abs(+n);
    return n >= 1e6 ? (n / 1e6).toFixed(1).replace(/\.0$/, '') + 'M' : n >= 1e3 ? (n / 1e3).toFixed(n >= 1e4 ? 0 : 1).replace(/\.0$/, '') + 'k' : String(Math.round(n));
  };
  const limitText = (n) => (n < 0 ? 'no limit' : '~' + tok(n));
  const when = (iso) => {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    const t = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    return d.toDateString() === new Date().toDateString() ? 'today at ' + t : d.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ' at ' + t;
  };
  const kb = (n) => (n >= 1024 ? (n / 1024).toFixed(1).replace(/\.0$/, '') + ' KB' : n + ' B');

  // A small meter: a track and a fill, the width set through the CSSOM.
  function meter(label, used, limit) {
    const { h } = K();
    const pct = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0;
    const fill = h('i', {});
    fill.style.width = pct + '%';
    const tone = limit > 0 && used >= limit ? 'full' : pct >= 80 ? 'warm' : '';
    return h('div', { class: 'bgw-meter' + (tone ? ' ' + tone : ''), role: 'progressbar', 'aria-label': label, 'aria-valuemin': '0', 'aria-valuemax': String(Math.max(limit, 0)), 'aria-valuenow': String(Math.min(used, Math.max(limit, 0))) }, fill);
  }

  function insideCounts(b) {
    const parts = [];
    const add = (n, one, many) => { if (n) parts.push(n + ' ' + (n === 1 ? one : many)); };
    add(b.subagents, 'subagent', 'subagents'); add(b.workflows, 'workflow', 'workflows'); add(b.background, 'background job', 'background jobs'); add(b.calls, 'tool call running', 'tool calls running');
    return parts.join(', ');
  }
  function page(live) {
    const { h, api, toast, ago, confirmDialog, icon } = K();
    const root = h('div', { class: 'bgw' });
    const memo = { open: new Set(), preview: {}, busy: {}, sig: '', at: 0, timer: 0 };
    let data = null;
    let audit = null;
    let failed = false; // the last load failed and the error is on screen

    const call = async (fn, ok) => {
      try { await fn(); if (ok) toast(ok); } catch (e) { toast(e.message, true); }
      await load(true);
    };

    const statusChip = (w) => {
      const word = w.deadLetter ? 'Stopped' : STATUS[w.status] || w.status;
      return h('span', { class: 'bgw-st bgw-st-' + w.status.replace('skipped-', ''), title: w.statusNote || w.pauseNote || '' }, h('i', { class: 'bgw-dot', 'aria-hidden': 'true' }), word);
    };
    const classChip = (w) => { const c = CLASS[w.class] || [w.class, '']; return h('span', { class: 'chip bgw-cls bgw-cls-' + w.class, title: c[1] }, c[0]); };

    const lastLine = (w) => {
      if (w.lastRun) {
        const res = w.lastResult === 'failed' ? 'failed' : w.lastResult === 'not running' ? 'the daemon is not running' : w.lastDetail || 'worked';
        return 'Last run ' + ago(w.lastRun) + (res ? ': ' + res : '');
      }
      if (w.lastResult && w.lastResult !== 'ok') return w.lastDetail || w.lastResult;
      if (w.lastCheck) return 'Never run. Last checked ' + ago(w.lastCheck) + ', nothing was due.';
      return 'Not run yet';
    };
    const nextLine = (w) => {
      if (w.status === 'paused') return 'Next run: when resumed';
      if (w.nextRun) return 'Next run: ' + when(w.nextRun);
      return w.nextNote ? 'Next run: ' + w.nextNote.charAt(0).toLowerCase() + w.nextNote.slice(1) : '';
    };

    const previewBox = (w) => {
      const p = memo.preview[w.id];
      if (!p) return null;
      return h('div', { class: 'bgw-prev', role: 'status' },
        h('b', {}, 'Dry run: what it would do now'),
        h('p', {}, p.would),
        h('p', { class: 'faint small' }, p.estTokens ? 'About ' + tok(p.estTokens) + ' tokens (an estimate)' + (p.inBytes ? ', sending around ' + kb(p.inBytes) : '') + '.' : 'Nothing would be sent to a model. This preview cost nothing.'),
        p.blocked ? h('p', { class: 'bgw-blocked' }, 'It would not run: ' + p.blocked + '.') : null);
    };

    const runDetails = (w) => {
      if (!w.recent || !w.recent.length) return null;
      return h('ul', { class: 'bgw-runs' }, ...w.recent.map((r) => h('li', {},
        h('span', { class: 'bgw-rt', title: new Date(r.start).toLocaleString() }, ago(r.start)),
        h('span', { class: 'chip bgw-res bgw-res-' + r.result }, RESULT[r.result] || r.result),
        h('span', { class: 'faint small' }, [r.calls ? r.calls + (r.calls === 1 ? ' call' : ' calls') : '', r.cacheHits ? r.cacheHits + ' reused' : '', r.inBytes ? 'sent ' + kb(r.inBytes) : '', r.tokens ? '~' + tok(r.tokens) + ' tokens' : '', r.durMs >= 1000 ? Math.round(r.durMs / 1000) + ' s' : '', r.detail || ''].filter(Boolean).join(', ')))));
    };

    const inventory = (w) => {
      const i = w.inventory || {};
      const rows = [['Why', w.why], ['Schedule', w.schedule], ['Starts', i.trigger], ['Reads', i.reads], ['Sends to a model', i.sends], ['Writes', i.writes], ['If it fails', i.fails], ['How to pause it', i.pause], ['Agents it covers', w.harnesses]].filter((r) => r[1]);
      const d = h('details', { class: 'bgw-more', ontoggle: (e) => { if (e.currentTarget.open) memo.open.add(w.id); else memo.open.delete(w.id); } },
        h('summary', {}, 'Details'),
        h('dl', { class: 'bgw-dl' }, ...rows.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v)])),
        w.recent && w.recent.length ? h('div', {}, h('b', { class: 'small' }, 'Recent runs'), runDetails(w)) : null);
      if (memo.open.has(w.id)) d.open = true;
      return d;
    };

    const card = (w) => {
      const metered = w.metered;
      const over = metered && w.budget > 0 && w.tokensToday >= w.budget;
      const busy = !!memo.busy[w.id];
      const actions = [
        w.canPreview ? h('button', { type: 'button', class: 'btn ghost small', disabled: busy, title: 'See what a run would do right now. It costs nothing.', onclick: async (e) => {
          const b = e.currentTarget; b.disabled = true;
          try { memo.preview[w.id] = await api('/api/workers/' + encodeURIComponent(w.id) + '/preview'); } catch (er) { toast(er.message, true); }
          memo.sig = ''; draw(); }, 'aria-label': 'Dry run ' + w.label }, 'Dry run') : null,
        w.canRun ? h('button', { type: 'button', class: 'btn small', disabled: busy || w.status === 'running' || over, title: over ? 'Budget reached, resumes tomorrow' : 'Run it once now, ignoring its schedule', onclick: () => {
          confirmDialog({ title: 'Run ' + w.label + ' now?', body: [w.does, 'This is a real run' + (w.class === 'free' ? '.' : ' and it spends tokens from today\'s budget. Use Dry run first to see what it would do.')], confirmLabel: 'Run now', cancelLabel: 'Not now',
            onConfirm: async () => { memo.busy[w.id] = true; try { await api('/api/workers/' + encodeURIComponent(w.id) + '/run', { method: 'POST' }); toast(w.label + ' started'); } finally { memo.busy[w.id] = false; setTimeout(() => load(true), 800); } } });
        } }, icon('send'), w.status === 'running' ? 'Running' : 'Run now') : null,
        w.pausable ? h('button', { type: 'button', class: 'btn ghost small', disabled: busy, title: w.ownPaused ? 'Let it run on its schedule again' : 'Stop it from starting by itself. A run already going is not touched.', onclick: () => call(() => api('/api/workers/' + encodeURIComponent(w.id) + '/' + (w.ownPaused ? 'resume' : 'pause'), { method: 'POST' }), null), 'aria-label': (w.ownPaused ? 'Resume ' : 'Pause ') + w.label }, w.ownPaused ? 'Resume' : 'Pause') : null,
        w.deadLetter ? h('button', { type: 'button', class: 'btn small', onclick: () => call(() => api('/api/workers/' + encodeURIComponent(w.id) + '/resume', { method: 'POST' }), 'Resumed ' + w.label) }, 'Try again') : null,
        w.id === 'session-analysis' ? h('a', { class: 'btn ghost small', href: '#/sessions/analysis', title: 'Open Session insights to see what it is analysing right now, how fast, and what it finished' }, 'Watch live') : null,
        w.id === 'daemon-jobs' ? h('a', { class: 'btn ghost small', href: '#/insights/background' + '' , onclick: (e) => { const j = document.querySelector('.bg-jobs'); if (j) { e.preventDefault(); j.scrollIntoView({ block: 'start' }); } } }, 'Jump to the jobs') : null,
      ].filter(Boolean);
      return h('li', { class: 'bgw-card bgw-s-' + w.status.replace('skipped-', ''), 'data-worker': w.id },
        h('div', { class: 'bgw-h' }, h('b', { class: 'bgw-name' }, w.label), classChip(w), statusChip(w), w.process === 'daemon' ? h('span', { class: 'chip', title: 'Runs in the Cully daemon, a separate process, so it keeps going with the page closed' }, 'Daemon') : null),
        h('p', { class: 'bgw-does' }, w.does),
        h('div', { class: 'bgw-facts small' }, h('span', {}, lastLine(w)), h('span', {}, nextLine(w))),
        w.deadLetter ? h('p', { class: 'bgw-blocked', role: 'note' }, w.deadLetter) : w.statusNote && w.status !== 'idle' ? h('p', { class: 'bgw-note small' }, w.statusNote) : null,
        metered ? h('div', { class: 'bgw-use' },
          h('div', { class: 'small' }, h('b', {}, 'Today '), '~' + tok(w.tokensToday) + ' of ' + limitText(w.budget) + ' tokens', h('span', { class: 'faint' }, '  This week ~' + tok(w.tokensWeek)), w.cacheHits ? h('span', { class: 'faint' }, '  ' + w.cacheHits + ' reused') : null),
          w.budget > 0 ? meter(w.label + ' tokens used today', w.tokensToday, w.budget) : null,
          w.budgetNote ? h('div', { class: 'faint small' }, w.budgetNote) : null)
          : h('div', { class: 'faint small' }, w.class === 'free' ? 'No tokens used.' : 'Whole agent sessions: tokens are not metered here, see Savings.'),
        previewBox(w),
        h('div', { class: 'row bgw-act' }, ...actions),
        inventory(w));
    };

    const budgetCard = () => {
      const b = data.budget;
      const sel = h('select', { 'aria-label': 'Daily token budget for everything together', onchange: (e) => call(() => api('/api/workers/budget', { method: 'PUT', body: JSON.stringify({ tokens: Number(e.target.value) }) }), 'The daily budget is saved') },
        ...[...new Set([...BUDGETS, b.globalDaily])].sort((x, y) => (x < 0 ? 1 : y < 0 ? -1 : x - y)).map((v) => h('option', Object.assign({ value: String(v) }, v === b.globalDaily ? { selected: true } : {}), v < 0 ? 'No limit' : '~' + tok(v) + ' tokens a day' + (v === 600000 ? ' (default)' : ''))));
      const bgPaused = data.backgroundPaused;
      return h('section', { class: 'lib-card bgw-top' },
        h('div', { class: 'bgw-budget' },
          h('div', {}, h('b', {}, b.reached ? 'Budget reached, resumes tomorrow' : 'Spent today'), h('span', { class: 'bgw-big' }, ' ~' + tok(b.usedToday)), ' of ' + limitText(b.globalDaily) + ' tokens',
            h('span', { class: 'faint small' }, '  This week ~' + tok(b.usedWeek))),
          b.globalDaily > 0 ? meter('Tokens used today, all workers', b.usedToday, b.globalDaily) : null,
          h('p', { class: 'faint small', hidden: !(b.reached || b.savedToday > 0) }, b.reached ? 'Everything that spends tokens on its own has stopped until ' + when(b.resetsAt) + '. Free workers keep going, and anything you start by hand still works.' : 'The ceiling for every worker together. Each worker below also has its own. When one is reached it stops by itself and starts again at midnight.',
            b.savedToday > 0 ? ' Identical questions were answered from memory ' + b.cacheHitsToday + (b.cacheHitsToday === 1 ? ' time' : ' times') + ' today, saving about ' + tok(b.savedToday) + ' tokens.' : ''),
          h('label', { class: 'bgw-sel small' }, 'Daily budget ', sel)),
        h('div', { class: 'bgw-pause' },
          data.paused ? h('div', { class: 'bgw-banner', role: 'status' }, h('b', {}, 'New work is paused. '), 'The header switch has stopped everything Cully starts on its own: queued tasks, scheduled agents and jobs, and all of the workers below. Running tasks carry on. ',
            h('button', { type: 'button', class: 'btn small', onclick: () => call(() => api('/api/pause', { method: 'POST', body: JSON.stringify({ paused: false }) }), 'New work resumed') }, 'Resume new work')) : null,
          h('div', { class: 'row' },
            h('button', { type: 'button', title: 'Stops only the analysis below. Tasks, the queue and your scheduled jobs keep working.', class: 'btn' + (bgPaused ? '' : ' ghost'), 'aria-pressed': String(bgPaused), onclick: () => call(() => api('/api/workers/pause', { method: 'POST', body: JSON.stringify({ paused: !bgPaused }) }), bgPaused ? 'Background analysis resumed' : 'Background analysis paused') }, icon(bgPaused ? 'play' : 'pause'), bgPaused ? 'Resume background analysis' : 'Pause background analysis'),
            null)));
    };

    const auditCard = () => {
      if (!audit || (!audit.overlaps.length && !audit.rules.length)) return null;
      return h('section', { class: 'lib-card bgw-audit' },
        h('h3', {}, 'Possible repeats'),
        h('p', { class: 'faint small' }, 'Found by comparing words, with no model. A remark from the coach that an agent, job or rules suggestion already makes is folded into that one, so you see it once.'),
        audit.overlaps.length ? h('ul', { class: 'bgw-list2' }, ...audit.overlaps.map((o) => h('li', {}, h('b', {}, o.a), ' (' + o.aKind + ') says nearly the same as ', h('b', {}, o.b), ' (' + o.bKind + ')'))) : null,
        audit.rules.length ? h('div', {}, h('b', { class: 'small' }, 'In your workflow rules'), h('ul', { class: 'bgw-list2' }, ...audit.rules.map((r) => h('li', {}, r.kind === 'conflict' ? 'May contradict: ' : 'Repeats: ', h('i', {}, r.rule), ' and ', h('i', {}, r.other)))), h('a', { class: 'btn ghost small', href: '#/improve/rules' }, 'Open Rules')) : null);
    };

    const logCard = () => {
      if (!data.runs.length) return h('p', { class: 'faint small' }, 'No runs recorded yet. A run is written here only when a worker did something or failed; checks that found nothing due are not.');
      return h('details', { class: 'lib-card bgw-log', ontoggle: (e) => { if (e.currentTarget.open) memo.open.add('_log'); else memo.open.delete('_log'); }, open: memo.open.has('_log') ? true : null },
        h('summary', {}, h('b', {}, 'Run log'), h('span', { class: 'faint small' }, '  the last ' + data.runs.length + ' runs, newest first. The log keeps at most 300.')),
        h('ul', { class: 'bgw-runs bgw-runlog' }, ...data.runs.map((r) => {
          const w = data.workers.find((x) => x.id === r.worker);
          return h('li', {}, h('span', { class: 'bgw-rt', title: new Date(r.start).toLocaleString() }, ago(r.start)), h('span', { class: 'bgw-rw' }, w ? w.label : r.worker), h('span', { class: 'chip bgw-res bgw-res-' + r.result }, RESULT[r.result] || r.result),
            h('span', { class: 'faint small' }, [r.calls ? r.calls + (r.calls === 1 ? ' call' : ' calls') : '', r.cacheHits ? r.cacheHits + ' reused' : '', r.inBytes ? 'sent ' + kb(r.inBytes) + ', received ' + kb(r.outBytes) : '', r.tokens ? '~' + tok(r.tokens) + ' tokens' : '', r.forced ? 'started by you' : '', r.detail || ''].filter(Boolean).join(', ')));
        })));
    };

    function draw() {
      if (!data) return;
      const sections = GROUPS.map(([cls, title, blurb]) => {
        const list = data.workers.filter((w) => w.class === cls);
        if (!list.length) return null;
        const gk = 'g-' + title, shut = memo.open.has(gk + ':shut') || (title === 'Free' && !memo.open.has(gk + ':open'));
        return h('details', { class: 'bgw-group', open: shut ? null : true, ontoggle: (e) => { const d = e.currentTarget.open; memo.open.delete(gk + ':shut'); memo.open.delete(gk + ':open'); memo.open.add(gk + (d ? ':open' : ':shut')); } },
          h('summary', { class: 'section-h' }, h('b', {}, title), h('span', { class: 'chip' }, String(list.length)), h('span', { class: 'faint small bgw-blurb' }, blurb)), h('ul', { class: 'bgw-list' }, ...list.map(card)));
      });
      // the whole list is rebuilt on every change: keep keyboard focus on the same control (Pause, Dry run, the budget menu) instead of dropping it to the page
      const ae = document.activeElement; const fp = []; if (ae && ae !== document.body && root.contains(ae)) for (let n = ae; n !== root; n = n.parentNode) fp.unshift([...n.parentNode.children].indexOf(n));
      const insideNode = (data.inside || []).length ? h('section', { class: 'bgw-inside' }, h('div', { class: 'section-h' }, h('b', {}, 'Working inside tasks'), h('span', { class: 'chip' }, String(data.inside.length)), h('span', { class: 'faint small bgw-blurb' }, 'Subagents, workflows and background jobs that tasks started. Open a task to see each one.')),
        h('ul', { class: 'bgw-list' }, ...data.inside.map((x) => h('li', { class: 'bgw-row' }, h('span', { class: 'chip harness h-' + x.harness }, x.label), h('a', { href: '#/task/' + x.taskId }, x.title), h('span', { class: 'faint small' }, insideCounts(x.brief)), x.brief.latest ? h('span', { class: 'faint small' }, x.brief.latest) : null)))) : null;
      root.replaceChildren(...(insideNode ? [insideNode] : []), h('p', { class: 'faint small' }, 'Background AI default: ' + ({ claude: 'Claude Code', codex: 'Codex', cursor: 'Cursor' }[data.defaultHarness] || data.defaultHarness || 'Auto') + '. ', h('a', { href: '#/preferences/behaviour' }, 'Change default harness')), budgetCard(), ...sections, auditCard(), logCard());
      if (fp.length && document.activeElement === document.body) { let n = root; for (const i of fp) n = n && n.children[i]; if (n && n.focus) n.focus({ preventScroll: true }); }
    }

    async function load(force) {
      if (!root.isConnected && !force && memo.at) return;
      try {
        const next = await api('/api/workers');
        try { const r = await api('/api/running'); next.inside = (r && r.inside) || []; } catch (_) { next.inside = []; } // tasks with work going on inside them
        try { audit = await api('/api/workers/audit'); if (audit) { audit.overlaps = audit.overlaps || []; audit.rules = audit.rules || []; } } catch (_) { /* optional */ }
        next.runs = next.runs || []; next.workers = next.workers || []; // an empty list arrives as null
        const sig = JSON.stringify(next);
        if (failed || sig !== memo.sig || Date.now() - memo.at > 60000) { failed = false; data = next; memo.sig = sig; memo.at = Date.now(); draw(); }
      } catch (e) {
        failed = true;
        root.replaceChildren(h('div', { class: 'err', role: 'alert' }, 'Could not load the background work list. ' + e.message + ' ', h('button', { type: 'button', class: 'btn small', onclick: () => load(true) }, 'Try again')));
      }
    }

    const tick = () => {
      clearTimeout(memo.timer);
      if (!live()) return;
      if (!document.hidden) load(false);
      const running = data && data.workers.some((w) => w.status === 'running');
      memo.timer = setTimeout(tick, running ? 3000 : 15000);
    };
    root.append(h('p', { class: 'faint' }, 'Loading...'));
    load(true).then(() => { memo.timer = setTimeout(tick, 5000); });
    return root;
  }

  window.CullyBackground = { page };
})();
