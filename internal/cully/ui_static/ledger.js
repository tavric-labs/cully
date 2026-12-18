(() => {
  'use strict';
  // The History of changes page, the "What will change" preview on proposals, and the lifecycle chips and
  // buttons (pin, archive) for agents and proposals. app.js hands over its helpers in window.CullyKit.
  const K = () => window.CullyKit;
  const KINDS = [['', 'Everything'], ['agent', 'Agents'], ['job', 'Background jobs'], ['rule', 'Workflow rules'], ['policy', 'Tool policy']];
  const sourceText = (s) => (s === 'user' ? 'You' : s === 'scheduled' ? 'A schedule' : s.startsWith('proposal:') ? 'An advisor proposal' : s.startsWith('rollback:') ? 'A rollback' : s);

  function diffRows(changes) {
    const { h } = K();
    if (!changes || !changes.length) return null;
    return h('ul', { class: 'diffrows' }, ...changes.map((c) => h('li', {},
      h('span', { class: 'df-field' }, c.field),
      c.old ? h('span', { class: 'df-old' }, c.old) : null,
      c.old && c.new ? h('span', { class: 'df-arrow', 'aria-hidden': 'true' }, 'to') : null,
      c.new ? h('span', { class: 'df-new' }, c.new) : h('span', { class: 'faint' }, 'removed'))));
  }

  // The dry run of a proposal: computed on the server from the same data the ledger records.
  function preview(pv) {
    const { h } = K();
    if (!pv) return null;
    return h('div', { class: 'preview' }, h('b', {}, 'What will change'), h('p', { class: 'faint small' }, pv.summary), diffRows(pv.changes));
  }

  async function page(kind, again) {
    const { h, api, toast, ago, confirmDialog, emptyCard } = K();
    let list = [];
    try { list = await api('/api/ledger' + (kind ? '?kind=' + encodeURIComponent(kind) : '')); } catch (e) { return h('div', { class: 'err' }, 'Could not load the history. ' + e.message); }
    const refresh = () => { if (again) again(); };
    const doRollback = async (x, force) => {
      try {
        await api('/api/ledger/' + x.id + '/rollback', { method: 'POST', body: JSON.stringify({ force }) });
        toast('Rolled back: ' + x.summary);
        refresh();
      } catch (e) {
        if (e.status === 409 && !force) {
          setTimeout(() => confirmDialog({ title: 'Roll back despite later changes?', body: [e.message], confirmLabel: 'Roll back anyway', cancelLabel: 'Keep current', onConfirm: () => doRollback(x, true) }), 0);
          return;
        }
        throw e;
      }
    };
    const ask = (x) => confirmDialog({ title: 'Roll back this change?', body: [x.summary + '. This puts back how it was before.', 'If it has been changed since, Cully asks again before going on.'], confirmLabel: 'Roll back change', cancelLabel: 'Keep change', onConfirm: () => doRollback(x, false) });
    const item = (x) => h('li', { class: 'tl-item tl-' + x.action + (x.rolledBack ? ' tl-undone' : '') },
      h('span', { class: 'tl-dot', 'aria-hidden': 'true' }),
      h('div', { class: 'tl-body' },
        h('div', { class: 'tl-head' }, h('b', {}, x.summary), x.rolledBack ? h('span', { class: 'chip' }, 'Rolled back') : null),
        h('div', { class: 'tl-meta faint small' }, h('time', { datetime: x.time, title: new Date(x.time).toLocaleString() }, ago(x.time)), h('span', {}, 'By ' + sourceText(x.source).toLowerCase()), h('span', { class: 'chip' }, (KINDS.find((k) => k[0] === x.kind) || ['', x.kind])[1])),
        diffRows(x.changes),
        h('div', { class: 'row' },
          x.canRollback ? h('button', { class: 'btn ghost small', 'aria-label': 'Roll back: ' + x.summary, onclick: () => ask(x) }, 'Roll back') : h('span', { class: 'faint small' }, x.whyNot || 'This change cannot be rolled back.'))));
    const pills = h('div', { class: 'pills', role: 'tablist', 'aria-label': 'Filter by kind' }, ...KINDS.map(([k, label]) => h('a', { class: 'pill', role: 'tab', 'aria-selected': k === (kind || '') ? 'true' : 'false', href: '#/insights/advisor/changes' + (k ? '/' + k : '') }, label)));
    // 50 entries at a time; "Show more" appends in place, so the scroll position and focus stay where they are
    const PAGE = 50; let shown = Math.min(PAGE, list.length);
    const olist = h('ol', { class: 'timeline' }, ...list.slice(0, shown).map(item));
    const moreRow = h('div', { class: 'row ledgermore' });
    const label = h('span', {}); const note = h('span', { class: 'faint small' });
    const moreBtn = h('button', { type: 'button', class: 'btn ghost', onclick: () => {
      const from = shown; shown = Math.min(list.length, shown + PAGE);
      olist.append(...list.slice(from, shown).map(item));
      drawMore();
      if (moreBtn.hidden) { const li = olist.children[from]; if (li) { li.tabIndex = -1; li.focus({ preventScroll: true }); } } // the button went away: focus the first new entry
    } }, label, note);
    moreRow.append(moreBtn);
    const drawMore = () => {
      const rest = list.length - shown;
      moreBtn.hidden = rest <= 0;
      label.textContent = 'Show ' + Math.min(PAGE, Math.max(rest, 0)) + ' more';
      note.textContent = ' (' + rest + ' not shown)';
    };
    drawMore();
    return h('div', { class: 'ledger' }, pills,
      list.length ? h('div', {}, olist, moreRow)
        : emptyCard(kind ? 'No changes of this kind yet' : 'No changes yet', 'When an agent, a background job, your workflow rules or your tool policy is created, changed or removed, it is listed here with a way to undo it.', kind ? 'Show every change' : 'Open Agents', kind ? '#/insights/advisor/changes' : '#/agents'));
  }

  const link = (kind) => { const { h } = K(); return h('a', { class: 'btn ghost small', href: '#/insights/advisor/changes' + (kind ? '/' + kind : ''), title: 'See every change, and undo one' }, 'History of changes'); };

  // Agent cards
  function agentChips(a) {
    const { h } = K();
    const out = [];
    if (a.pinned) out.push(h('span', { class: 'ac-state lc-pinned', title: 'Pinned agents never go stale' }, 'Pinned'));
    if (a.lifecycle === 'stale') out.push(h('span', { class: 'ac-state lc-stale', title: 'It has not run for 30 days' }, 'Stale'));
    if (a.lifecycle === 'archived') out.push(h('span', { class: 'ac-state lc-archived' }, 'Archived'));
    return out;
  }
  function agentButtons(a, again) {
    const { h, api, toast, toastAction } = K();
    const post = (what, on) => api('/api/identities/' + a.id + '/' + what, { method: 'POST', body: JSON.stringify({ on }) });
    const go = (what, on, msg) => async () => { try { await post(what, on); toast(msg); again(); } catch (e) { toast(e.message, true); } };
    // Archiving is reversible, so the toast carries an Undo.
    const archive = async () => {
      try {
        await post('archive', true); again();
        const undo = () => post('archive', false).then(() => { toast(a.name + ' is restored'); again(); }).catch((e) => toast(e.message, true));
        if (toastAction) toastAction(a.name + ' is archived.', 'Undo', undo); else toast(a.name + ' is archived. Find it under Archived agents.');
      } catch (e) { toast(e.message, true); }
    };
    return [
      h('button', { class: 'btn ghost small', title: a.pinned ? 'Let it go stale again' : 'Keep it from going stale', onclick: go('pin', !a.pinned, a.pinned ? a.name + ' is no longer pinned' : a.name + ' is pinned') }, a.pinned ? 'Unpin' : 'Pin'),
      h('button', { class: 'btn ghost small', title: 'Hide it and stop its schedule. Nothing is deleted', onclick: archive }, 'Archive'),
    ];
  }
  async function archivedAgents(again) {
    const { h, api, toast } = K();
    let list = [];
    try { list = await api('/api/identities?archived=1'); } catch (_) { return null; }
    if (!list.length) return null;
    return h('details', { class: 'lib-card' }, h('summary', {}, h('b', {}, 'Archived agents'), ' ', h('span', { class: 'faint small' }, String(list.length))),
      h('ul', { class: 'hrows' }, ...list.map((a) => h('li', { class: 'hrow' }, h('div', { class: 'hmain' }, h('div', { class: 'ht' }, a.name), h('p', { class: 'faint small' }, a.role)),
        h('button', { class: 'btn ghost small', title: 'Bring it back with its schedule', onclick: async () => { try { await api('/api/identities/' + a.id + '/archive', { method: 'POST', body: JSON.stringify({ on: false }) }); toast(a.name + ' is restored'); again(); } catch (e) { toast(e.message, true); } } }, 'Restore')))));
  }

  // Proposal cards: pin and archive (or restore, in the Archived filter)
  function proposalButtons(p, again, archived) {
    const { h, api, toast } = K();
    const go = (what, on) => async () => { try { await api('/api/suggestions/' + p.id + '/' + what, { method: 'POST', body: JSON.stringify({ on }) }); again(); } catch (e) { toast(e.message, true); } };
    if (archived) return [h('button', { class: 'btn ghost small', 'aria-label': 'Restore ' + (p.title || 'proposal'), onclick: go('archive', false) }, 'Restore')];
    return [
      h('button', { class: 'btn ghost small', title: p.pinned ? 'Let it archive itself when nobody acts on it' : 'Keep it here even if nobody acts on it for 14 days', onclick: go('pin', !p.pinned) }, p.pinned ? 'Unpin' : 'Pin'),
      h('button', { class: 'btn ghost small', title: 'Hide it for now. Nothing is deleted.', onclick: go('archive', true) }, 'Archive'),
    ];
  }

  // What the proposal gate learned: close matches, what a run would cost, and when to stop the agent.
  function gateNote(g) {
    const { h } = K();
    if (!g) return null;
    const kindWord = { agent: 'agent', job: 'background job', rule: 'workflow rule', skill: 'skill', proposal: 'a proposal waiting', dismissed: 'a dismissed idea' };
    const rows = [];
    for (const m of g.similar || []) rows.push(h('p', { class: 'faint small' }, h('b', {}, 'Similar to '), (kindWord[m.kind] || m.kind) + ' ' + m.name + ' (' + m.score + '%)' + (m.why ? '. ' + m.why : '')));
    if (g.ev) rows.push(h('p', { class: 'faint small' }, h('b', {}, 'Worth it? '), g.ev.line));
    if (g.kill) rows.push(h('p', { class: 'faint small' }, h('b', {}, 'When to stop it: '), g.kill));
    return rows.length ? h('div', { class: 'gate-note' }, ...rows) : null;
  }

  // The quiet Housekeeping card on the Agents page. It only suggests: each button is one click, pausing
  // and archiving can be undone from the toast, and "Not now" keeps a suggestion away for 30 days.
  function housekeeping(hl, list, again, openForm) {
    const { h, api, toast, toastAction } = K();
    if (!hl || ((hl.findings || []).length === 0 && (hl.held || []).length === 0)) return null;
    const find = (id) => list.find((a) => a.id === id);
    const setPause = (a, on) => api('/api/identities/' + a.id, { method: 'PUT', body: JSON.stringify({ name: a.name, role: a.role, instructions: a.instructions, scope: a.scope, folder: a.folder, groups: a.groups, mode: a.mode, schedule: a.schedule, enabled: on, approve: a.approved }) });
    const setArchive = (a, on) => api('/api/identities/' + a.id + '/archive', { method: 'POST', body: JSON.stringify({ on }) });
    const withUndo = (msg, undo) => { if (toastAction) toastAction(msg, 'Undo', undo); else toast(msg); };
    const pause = async (a) => {
      try {
        await setPause(a, false); again();
        withUndo(a.name + ' is paused.', () => setPause(a, true).then(() => { toast(a.name + ' will run ' + a.schedule); again(); }).catch((e) => toast(e.message, true)));
      } catch (e) { toast(e.message, true); }
    };
    const archive = async (a) => {
      try {
        await setArchive(a, true); again();
        withUndo(a.name + ' is archived.', () => setArchive(a, false).then(() => { toast(a.name + ' is restored'); again(); }).catch((e) => toast(e.message, true)));
      } catch (e) { toast(e.message, true); }
    };
    const later = async (f) => { try { await api('/api/agents/health/dismiss', { method: 'POST', body: JSON.stringify({ key: f.key }) }); again(); } catch (e) { toast(e.message, true); } };
    const row = (f) => {
      const a = find(f.agentId); const keep = f.targetId ? find(f.targetId) : null;
      if (!a) return null;
      const acts = [];
      if (f.action === 'pause') acts.push(h('button', { type: 'button', class: 'btn small', title: 'Stop its schedule. Its notes and history stay', onclick: () => pause(a) }, 'Pause'));
      if (f.action === 'merge' && keep) {
        acts.push(h('button', { type: 'button', class: 'btn small', title: 'Open ' + keep.name + ' to add what you still need from ' + a.name, onclick: () => openForm(keep) }, 'Merge into ' + keep.name));
        acts.push(h('button', { type: 'button', class: 'btn ghost small', title: 'Hide it and stop its schedule. Nothing is deleted', onclick: () => archive(a) }, 'Archive ' + a.name));
      }
      if (f.action === 'archive') acts.push(h('button', { type: 'button', class: 'btn small', title: 'Hide it and stop its schedule. Nothing is deleted', onclick: () => archive(a) }, 'Archive'));
      if (f.action === 'edit') acts.push(h('button', { type: 'button', class: 'btn small', onclick: () => openForm(a) }, 'Edit scope'));
      if (f.action !== 'edit') acts.push(h('button', { type: 'button', class: 'btn ghost small', onclick: () => openForm(a) }, 'Edit'));
      acts.push(h('button', { type: 'button', class: 'btn ghost small', title: 'Hide this suggestion for 30 days', onclick: () => later(f) }, 'Not now'));
      return h('li', { class: 'hrow' },
        h('div', { class: 'hmain' }, h('div', { class: 'ht' }, f.title, f.score ? h('span', { class: 'chip' }, f.score + '% alike') : null),
          h('p', { class: 'hdesc' }, f.detail),
          h('ul', { class: 'faint small' }, ...(f.evidence || []).map((e) => h('li', {}, e)))),
        h('div', { class: 'row hact' }, ...acts));
    };
    const rows = (hl.findings || []).map(row).filter(Boolean);
    const held = hl.held || [];
    return h('details', { class: 'lib-card housekeeping' },
      h('summary', {}, h('b', {}, 'Housekeeping'), ' ', h('span', { class: 'faint small' }, rows.length ? rows.length + (hl.more ? ' of ' + (rows.length + hl.more) : '') + ' to look at' : 'nothing to tidy')),
      h('p', { class: 'faint small' }, 'Cully checks your agents for overlap, runs that fail or say nothing, and agents nobody uses. It only suggests. Nothing changes until you press a button, and pause and archive can be undone.'),
      rows.length ? h('ul', { class: 'hrows' }, ...rows) : null,
      held.length ? h('details', { class: 'rl' }, h('summary', {}, h('span', { class: 'rq' }, 'Ideas Cully held back'), h('span', { class: 'faint small' }, String(held.length))),
        h('ul', { class: 'hrows' }, ...held.map((x) => h('li', { class: 'hrow' }, h('div', { class: 'hmain' }, h('div', { class: 'ht' }, x.name), h('p', { class: 'faint small' }, x.reason)))))) : null);
  }

  window.CullyLedger = { page, preview, link, agentChips, agentButtons, archivedAgents, proposalButtons, gateNote, housekeeping };
})();
