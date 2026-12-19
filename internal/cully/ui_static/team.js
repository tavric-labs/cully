// Teammates: role-based advisory helpers. They advise; you carry out every decision in your foreground agent.
// The page lists the roster (pause, edit, remove), adds a teammate through a reviewed draft, and holds one chat
// box: "@name question" asks one teammate, anything else asks all of them (Discuss). Replies are untrusted model
// text: every node is built with h() and textContent, nothing is parsed as markup. Voice is optional and comes
// from window.cullyTeamVoice when team_voice.js provides it; the text is always the source of truth.
(function () {
  'use strict';
  const K = window.CullyKit;
  if (!K) return;
  const { h, api, toast, icon, confirmDialog } = K;
  const EVENTS = ['task', 'edit', 'verify', 'stop', 'release', 'error'];
  const EVENT_WORDS = { task: 'a task starts', edit: 'files are edited', verify: 'checks run', stop: 'a task stops', release: 'a release', error: 'an error' };
  const MEMORY_WORDS = { none: 'No memory', task: 'Memory for the accepted task only' };
  const NAME_RE = /^[a-z][a-z0-9_-]*$/;
  const send = (path, method, body) => api(path, { method, body: body === undefined ? undefined : JSON.stringify(body) });

  const S = { team: null, err: '', loading: false, mode: null, busy: '', talks: [], asking: false, seq: 0 };
  let heroEl = null, root = null, rosterEl = null, formEl = null, talksEl = null, chat = null;

  const voice = () => (window.cullyTeamVoice && typeof window.cullyTeamVoice.available === 'function' ? window.cullyTeamVoice : null);
  const voiceOn = () => { const v = voice(); try { return !!(v && v.available()); } catch (_) { return false; } };
  const mates = () => (S.team && Array.isArray(S.team.teammates) ? S.team.teammates : []);
  const find = (n) => mates().find((t) => t.name === n);
  // A stable accent hue slot (0-11) from the name; team.css maps each slot to a hue. Decorative only: text never relies on it.
  const hue = (n) => { let x = 7; for (let i = 0; i < n.length; i++) x = (x * 31 + n.charCodeAt(i)) % 9973; return 'hue-' + (x % 12); };
  const orb = (state) => h('span', { class: 'tm-orb ' + state, 'aria-hidden': 'true' });
  const wave = () => h('span', { class: 'tm-wave', 'aria-hidden': 'true' }, h('i'), h('i'), h('i'), h('i'), h('i'));
  const initials = (n) => { const p = String(n).split(/[^a-z0-9]+/i).filter(Boolean); return ((p[0] || '?')[0] + (p[1] ? p[1][0] : (p[0] || '').slice(1, 2))).toUpperCase(); };
  // Avatar: initials inside a glowing core with an orbital ring; the hue class on the card supplies the colour.
  const avatar = (n) => h('span', { class: 'tm-av', 'aria-hidden': 'true' }, h('i', { class: 'tm-ring' }), h('span', { class: 'tm-core' }, initials(n)));
  // Limit meter: this teammate's hourly share of the team budget, in tenths (class m-0..m-10, no inline styles).
  const meter = (t) => { const all = (S.team && S.team.overall_limit) || 0, k = all ? Math.max(1, Math.min(10, Math.round(10 * (t.hour_limit || 0) / all))) : 0; return h('span', { class: 'tm-meter m-' + k, 'aria-hidden': 'true' }, h('i')); };
  const secs = (n) => (n >= 60 ? Math.round(n / 60) + ' min' : n + ' s');

  async function load() {
    S.loading = true;
    try { S.team = await api('/api/team'); S.err = ''; } catch (e) { S.err = e.message || 'Could not load the team.'; }
    S.loading = false;
    drawRoster(); drawChatState();
  }
  function drawHero() {
    if (!heroEl) return;
    const list = mates(), on = list.filter((t) => !t.paused).length;
    heroEl.replaceChildren(
      h('span', { class: 'tm-read' }, h('b', {}, String(list.length).padStart(2, '0')), h('small', {}, 'Roster')),
      h('span', { class: 'tm-read' }, h('b', {}, String(on).padStart(2, '0')), h('small', {}, 'Active')),
      h('span', { class: 'tm-read' }, h('b', {}, String(list.length - on).padStart(2, '0')), h('small', {}, 'Paused')));
  }

  // ---------- roster ----------
  function details(t) {
    return h('dl', { class: 'tm-facts' },
      h('dt', {}, 'Goal'), h('dd', {}, t.goal || '-'),
      h('dt', {}, 'Watches'), h('dd', {}, (t.watches || []).length ? (t.watches || []).map((w) => EVENT_WORDS[w] || w).join(', ') : 'nothing; answers only when asked'),
      h('dt', {}, 'Memory'), h('dd', {}, MEMORY_WORDS[t.memory] || t.memory || 'No memory'),
      h('dt', {}, 'Limits'), h('dd', { class: 'tm-lim' }, (t.hour_limit || 0) + ' requests an hour, then a ' + secs(t.cooldown_secs || 0) + ' pause between replies', meter(t)));
  }
  function card(t) {
    const act = (label, fn, cls, ic) => h('button', { type: 'button', 'data-act': label.toLowerCase(), class: 'btn ghost small ' + (cls || ''), 'aria-label': label + ' @' + t.name, onclick: fn }, ic ? icon(ic) : null, label);
    return h('li', { class: 'tm-card ' + hue(t.name) + (t.paused ? ' paused' : ''), 'data-name': t.name },
      avatar(t.name),
      h('div', { class: 'tm-body' },
      h('div', { class: 'tm-head' },
        orb(t.paused ? 'paused' : 'idle'),
        h('b', { class: 'tm-name' }, '@' + t.name),
        h('span', { class: 'tm-role' }, t.role || ''),
        t.paused ? h('span', { class: 'chip warn' }, 'Paused') : h('span', { class: 'chip ok' }, 'Active'),
        t.built_in ? h('span', { class: 'chip' }, 'Built in') : null,
        voiceOn() && t.voice ? h('span', { class: 'chip', title: 'New replies are read aloud' }, icon('speaker'), 'Auto', wave()) : null,
        speakerBtn(t.name, 'Hello, I am ' + t.name + '. ' + (t.responsibility || ''))),
      h('p', { class: 'tm-resp' }, t.responsibility || ''),
      details(t),
      h('div', { class: 'row tm-acts' },
        act(t.paused ? 'Resume' : 'Pause', () => pause(t), '', t.paused ? 'play' : 'pause'),
        act('Edit', () => { S.mode = { edit: t.name }; drawForm(); focusForm(); }, '', 'pencil'),
        t.built_in ? null : act('Remove', () => remove(t), 'danger', 'x'))));
  }
  function drawRoster() {
    if (!rosterEl) return;
    const list = mates();
    const full = list.length >= 8;
    drawHero();
    const kids = [
      h('div', { class: 'tm-bar' },
        h('h2', { class: 'tm-h' }, 'Your team', list.length ? h('span', { class: 'n' }, String(list.length)) : null),
        h('button', { type: 'button', id: 'tm-add-btn', class: 'btn small', disabled: full || !S.team, title: full ? 'The team is full (8 teammates)' : '', onclick: () => { S.mode = { add: 'form' }; drawForm(); focusForm(); } }, icon('plus'), 'Add teammate'))];
    if (S.err) kids.push(h('div', { class: 'tm-err', role: 'alert' }, S.err, ' ', h('button', { type: 'button', class: 'btn ghost small', onclick: load }, 'Try again')));
    else if (S.loading && !S.team) kids.push(h('p', { class: 'faint', role: 'status' }, 'Loading the team…'));
    else if (!list.length) kids.push(h('p', { class: 'faint' }, 'No teammates yet. Add one with a name and what it should look after.'));
    else kids.push(h('ul', { class: 'tm-list' }, ...list.map(card)));
    if (S.team && S.team.overall_limit) kids.push(h('p', { class: 'faint small' }, 'All teammates together make at most ' + S.team.overall_limit + ' model requests an hour.'));
    rosterEl.replaceChildren(...kids);
  }
  async function pause(t) {
    try { await send('/api/team/' + encodeURIComponent(t.name) + '/pause', 'POST', { paused: !t.paused }); toast('@' + t.name + (t.paused ? ' resumed' : ' paused')); await load(); focusAct(t.name, t.paused ? 'pause' : 'resume'); } catch (e) { toast(e.message, true); }
  }
  function remove(t) {
    confirmDialog({ title: 'Remove @' + t.name + '?', body: ['@' + t.name + ' will stop watching and answering. Past discussions you saved to memory stay there.'], confirmLabel: 'Remove',
      onConfirm: async () => { await send('/api/team/' + encodeURIComponent(t.name), 'DELETE'); toast('Removed @' + t.name); await load(); } });
  }

  // ---------- add (draft, review, save) and edit ----------
  // Redraws replace the buttons, so put keyboard focus back on the control that was just used.
  function focusAct(name, act) { const b = rosterEl && rosterEl.querySelector('.tm-card[data-name="' + name + '"] [data-act="' + act + '"]'); if (b) b.focus(); }
  function focusForm() { const f = formEl && formEl.querySelector('input:not([disabled]), textarea'); if (f) { f.focus(); if (f.scrollIntoView) f.scrollIntoView({ block: 'nearest' }); } }
  function closeForm(ret) { S.mode = null; drawForm(); if (ret) ret.focus(); }
  function field(label, ctl, hint, id) {
    return h('div', { class: 'tm-field' }, h('label', { for: id }, label), ctl, hint ? h('small', { class: 'faint', id: id + '-hint' }, hint) : null);
  }
  function drawForm() {
    if (!formEl) return;
    const m = S.mode;
    if (!m) { formEl.replaceChildren(); formEl.hidden = true; return; }
    formEl.hidden = false;
    if (m.edit) { formEl.replaceChildren(editForm(find(m.edit))); return; }
    formEl.replaceChildren(m.draft ? reviewForm(m) : addForm(m));
  }
  function addForm(m) {
    const err = h('div', { class: 'tm-err', role: 'alert', hidden: true });
    const name = h('input', { type: 'text', id: 'tm-new-name', maxlength: '24', autocomplete: 'off', spellcheck: 'false', 'aria-describedby': 'tm-new-name-hint', placeholder: 'reviewer' });
    const resp = h('textarea', { id: 'tm-new-resp', rows: '3', maxlength: '500', 'aria-describedby': 'tm-new-resp-hint', placeholder: 'Review risky changes for security and data loss before I merge them.' });
    name.value = m.name || ''; resp.value = m.responsibility || '';
    const go = h('button', { type: 'submit', class: 'btn' }, 'Review draft');
    const form = h('form', { class: 'tm-form', 'aria-label': 'Add a teammate', novalidate: 'novalidate', onsubmit: async (e) => {
      e.preventDefault(); err.hidden = true;
      const n = name.value.trim().toLowerCase().replace(/^@/, ''), r = resp.value.trim();
      if (!NAME_RE.test(n) || n.length > 24) { err.textContent = 'Use a short lowercase name: letters, digits, - or _, starting with a letter.'; err.hidden = false; name.focus(); return; }
      if (find(n)) { err.textContent = '@' + n + ' is already on the team.'; err.hidden = false; name.focus(); return; }
      if (!r) { err.textContent = 'Say in a sentence or two what this teammate should look after.'; err.hidden = false; resp.focus(); return; }
      go.disabled = true; go.textContent = 'Drafting…';
      try {
        const res = await send('/api/team', 'POST', { name: n, responsibility: r, preview: true });
        S.mode = { add: 'review', name: n, responsibility: r, draft: res.draft }; drawForm(); focusForm();
      } catch (x) { err.textContent = x.message; err.hidden = false; go.disabled = false; go.textContent = 'Review draft'; }
    } },
      h('h3', { class: 'tm-h' }, 'Add a teammate'),
      h('p', { class: 'faint small' }, 'Teammates only advise. Nothing they say changes your code; you decide and carry it out in your foreground agent.'),
      field('Name', name, 'Used as @name in the chat box.', 'tm-new-name'),
      field('Responsibility', resp, 'In your own words. Cully drafts the role, goal and limits for you to review.', 'tm-new-resp'),
      err,
      h('div', { class: 'row' }, go, h('button', { type: 'button', class: 'btn ghost', onclick: () => closeForm($('tm-add-btn')) }, 'Cancel')));
    return form;
  }
  const $ = (id) => document.getElementById(id);
  function reviewForm(m) {
    const d = m.draft || {};
    const err = h('div', { class: 'tm-err', role: 'alert', hidden: true });
    const save = h('button', { type: 'button', class: 'btn', onclick: async () => {
      save.disabled = true; save.textContent = 'Saving…'; err.hidden = true;
      try { await send('/api/team', 'POST', { teammate: d }); toast('Added @' + d.name); S.mode = null; await load(); drawForm(); const nb = $('tm-add-btn'); if (nb) nb.focus(); } catch (x) { err.textContent = x.message; err.hidden = false; save.disabled = false; save.textContent = 'Save teammate'; }
    } }, 'Save teammate');
    return h('section', { class: 'tm-form', 'aria-label': 'Review the draft' },
      h('h3', { class: 'tm-h' }, 'Review the draft for @' + (d.name || m.name)),
      h('p', { class: 'faint small' }, 'Nothing is saved yet. Check what this teammate will do, then save, or go back and reword.'),
      h('div', { class: 'tm-draft' },
        h('div', { class: 'tm-head' }, h('b', { class: 'tm-name' }, '@' + (d.name || m.name)), h('span', { class: 'tm-role' }, d.role || '')),
        h('p', { class: 'tm-resp' }, d.responsibility || m.responsibility), details(d)),
      err,
      h('div', { class: 'row' }, save,
        h('button', { type: 'button', class: 'btn ghost', onclick: () => { S.mode = { add: 'form', name: m.name, responsibility: m.responsibility }; drawForm(); focusForm(); } }, 'Back'),
        h('button', { type: 'button', class: 'btn ghost', onclick: () => closeForm($('tm-add-btn')) }, 'Cancel')));
  }
  function editForm(t) {
    if (!t) { S.mode = null; return h('span'); }
    const err = h('div', { class: 'tm-err', role: 'alert', hidden: true });
    const resp = h('textarea', { id: 'tm-e-resp', rows: '3', maxlength: '500' }); resp.value = t.responsibility || '';
    const goal = h('textarea', { id: 'tm-e-goal', rows: '2' }); goal.value = t.goal || '';
    const mem = h('select', { id: 'tm-e-mem' }, ...Object.keys(MEMORY_WORDS).map((k) => h('option', { value: k }, MEMORY_WORDS[k]))); mem.value = t.memory || 'none';
    const lim = h('input', { type: 'number', id: 'tm-e-lim', min: '1', max: '60' }); lim.value = String(t.hour_limit || 4);
    const cool = h('input', { type: 'number', id: 'tm-e-cool', min: '0', max: '3600' }); cool.value = String(t.cooldown_secs != null ? t.cooldown_secs : 300);
    const checks = EVENTS.map((ev) => { const c = h('input', { type: 'checkbox', value: ev, id: 'tm-w-' + ev }); c.checked = (t.watches || []).includes(ev); return c; });
    const vbox = h('input', { type: 'checkbox', id: 'tm-e-voice' }); vbox.checked = !!t.voice;
    const v = voice();
    const voiceRow = !v ? null : voiceOn()
      ? h('div', { class: 'tm-check' }, vbox, h('label', { for: 'tm-e-voice' }, 'Allow replies to be read aloud (the text stays the record)'))
      : h('p', { class: 'faint small' }, 'Voice is not available: ' + (function () { try { return v.reason() || 'not set up'; } catch (_) { return 'not set up'; } })());
    const save = h('button', { type: 'submit', class: 'btn' }, 'Save changes');
    return h('form', { class: 'tm-form', 'aria-label': 'Edit @' + t.name, onsubmit: async (e) => {
      e.preventDefault(); err.hidden = true; save.disabled = true;
      const body = { responsibility: resp.value.trim(), goal: goal.value.trim(), memory: mem.value, hour_limit: parseInt(lim.value, 10) || t.hour_limit, cooldown_secs: Math.max(0, parseInt(cool.value, 10) || 0), watches: checks.filter((c) => c.checked).map((c) => c.value) };
      if (voiceOn()) body.voice = vbox.checked ? (t.voice || 'default') : '';
      try { await send('/api/team/' + encodeURIComponent(t.name), 'PATCH', body); toast('Saved @' + t.name); S.mode = null; await load(); drawForm(); focusAct(t.name, 'edit'); } catch (x) { err.textContent = x.message; err.hidden = false; save.disabled = false; }
    } },
      h('h3', { class: 'tm-h' }, 'Edit @' + t.name),
      field('Responsibility', resp, '', 'tm-e-resp'), field('Goal', goal, '', 'tm-e-goal'),
      h('fieldset', { class: 'tm-watch' }, h('legend', {}, 'Speaks up when'), ...EVENTS.map((ev, i) => h('span', { class: 'tm-check' }, checks[i], h('label', { for: 'tm-w-' + ev }, EVENT_WORDS[ev])))),
      field('Memory', mem, '', 'tm-e-mem'),
      h('div', { class: 'tm-two' }, field('Requests per hour', lim, '', 'tm-e-lim'), field('Pause between replies (seconds)', cool, '', 'tm-e-cool')),
      voiceRow, err,
      h('div', { class: 'row' }, save, h('button', { type: 'button', class: 'btn ghost', onclick: () => { closeForm(null); focusAct(t.name, 'edit'); } }, 'Cancel')));
  }

  // ---------- chat ----------
  const MENTION = /(^|\s)@([a-z0-9_-]*)$/;
  function target(text) { const m = /^\s*@([a-z][a-z0-9_-]*)\b/i.exec(text); return m ? m[1].toLowerCase() : ''; }
  function drawChatState() {
    if (!chat) return;
    const t = target(chat.ta.value), known = t && find(t);
    chat.btn.textContent = ''; chat.btn.append(icon('send'), document.createTextNode(S.asking ? 'Asking…' : known ? 'Ask @' + t : 'Discuss'));
    if (chat.chips) chat.chips.replaceChildren(...mates().filter((m) => !m.paused).map((m) => h('button', { type: 'button', class: 'tm-chip ' + hue(m.name), 'aria-label': 'Ask @' + m.name, onclick: () => { chat.ta.value = '@' + m.name + ' ' + chat.ta.value.replace(/^\s*@[a-z0-9_-]*\s*/i, ''); chat.ta.focus(); drawChatState(); } }, h('i', { 'aria-hidden': 'true' }), '@' + m.name)));
    chat.btn.disabled = S.asking || !chat.ta.value.trim() || !mates().length;
    chat.hint.textContent = !mates().length ? 'Add a teammate first.' : t && !known ? '@' + t + ' is not on the team. Sending asks everyone.' : known ? 'Only @' + t + ' will answer.' : 'Everyone on the team answers. Start with @name to ask just one.';
  }
  function suggest() {
    const m = MENTION.exec(chat.ta.value.slice(0, chat.ta.selectionStart || 0));
    const opts = m ? mates().filter((t) => t.name.startsWith(m[2])) : [];
    chat.opts = opts; chat.sel = Math.min(chat.sel || 0, Math.max(0, opts.length - 1));
    chat.list.replaceChildren(...opts.map((t, i) => h('li', { role: 'option', id: 'tm-opt-' + i, class: 'tm-opt', 'aria-selected': String(i === chat.sel), onmousedown: (e) => { e.preventDefault(); pick(i); } }, h('b', {}, '@' + t.name), h('span', { class: 'faint small' }, t.role || ''))));
    chat.list.hidden = !opts.length;
    chat.ta.setAttribute('aria-expanded', String(!!opts.length));
    if (opts.length) chat.ta.setAttribute('aria-activedescendant', 'tm-opt-' + chat.sel); else chat.ta.removeAttribute('aria-activedescendant');
  }
  function pick(i) {
    const t = chat.opts[i]; if (!t) return;
    const pos = chat.ta.selectionStart || 0, before = chat.ta.value.slice(0, pos).replace(/@[a-z0-9_-]*$/, '@' + t.name + ' ');
    chat.ta.value = before + chat.ta.value.slice(pos); chat.ta.setSelectionRange(before.length, before.length);
    chat.sel = 0; suggest(); drawChatState(); chat.ta.focus();
  }
  async function ask() {
    const q = chat.ta.value.trim(); if (!q || S.asking) return;
    S.asking = true; drawChatState();
    const id = ++S.seq;
    S.talks.unshift({ id, question: q, pending: true });
    drawTalks();
    try {
      const d = await send('/api/team/chat', 'POST', { question: q });
      Object.assign(S.talks.find((x) => x.id === id), { pending: false, d });
      chat.ta.value = ''; suggest();
      // Teammates with a voice read their replies aloud; the rest stay text until you click the speaker.
      for (const r of (d.replies || [])) { const tm = find(r.teammate); if (tm && (autoOn() || tm.voice) && !r.skipped && !r.error && !r.declined && r.text) speak(r.teammate, r.text); }
    } catch (e) { Object.assign(S.talks.find((x) => x.id === id), { pending: false, fail: e.message || 'The team could not answer.' }); }
    S.asking = false; drawTalks(); drawChatState();
    const live = talksEl.querySelector('.tm-talk'); if (live) { live.setAttribute('tabindex', '-1'); live.focus({ preventScroll: false }); }
  }

  // ---------- discussions ----------
  function speak(name, text) { const v = voice(); try { if (v) v.speak(name, text); } catch (_) { toast('Voice is not available right now.', true); } }
  // Talk to the team: replies are read aloud by default (switch off here), and the mic is hold-to-talk.
  const autoOn = () => { try { return localStorage.getItem('cully.team.autospeak') !== '0'; } catch (_) { return true; } };
  function talkControls() {
    const v = voice();
    const auto = h('input', { type: 'checkbox', id: 'tm-auto' }); auto.checked = autoOn();
    auto.addEventListener('change', () => { try { localStorage.setItem('cully.team.autospeak', auto.checked ? '1' : '0'); } catch (_) { /* private mode */ } if (!auto.checked && v && v.stop) v.stop(); });
    const mic = h('button', { type: 'button', class: 'btn ghost tm-mic', 'aria-label': 'Hold to talk to the team' }, icon('mic'), 'Hold to talk');
    const inOk = !!(v && v.inputAvailable && v.inputAvailable());
    if (!v || typeof v.pushToTalk !== 'function' || !inOk) {
      mic.disabled = true;
      mic.title = 'Voice input unavailable: run cully voice setup --stt, then restart cully ui.';
    } else {
      v.pushToTalk(mic, (text) => { chat.ta.value = (chat.ta.value ? chat.ta.value + ' ' : '') + text; chat.ta.dispatchEvent(new Event('input')); if (!S.asking && chat.ta.value.trim()) ask(); },
        { onState: (st) => { mic.classList.toggle('listening', st === 'listening'); mic.lastChild.textContent = st === 'listening' ? 'Listening…' : 'Hold to talk'; }, onError: (m) => toast(m, true) });
    }
    // Voice output can be installed right here: a button, then the live step, then a retry if it fails.
    const slot = h('span', { class: 'tm-ttslot' });
    const drawSlot = () => {
      const vv = voice(); const kids = [];
      if (vv && typeof vv.setupTTS === 'function' && !voiceOn()) {
        const st = vv.setupState ? vv.setupState() : { state: 'none' };
        if (st.state === 'installing') kids.push(h('span', { class: 'faint small', role: 'status' }, 'Setting up voice: ' + (st.step || 'starting') + '…'));
        else {
          kids.push(h('button', { type: 'button', class: 'btn ghost small tm-ttsetup', title: (vv.reason && vv.reason()) || '', onclick: () => vv.setupTTS() }, icon('speaker'), st.state === 'failed' ? 'Retry voice setup' : 'Set up voice'));
          if (st.state === 'failed' && st.detail) kids.push(h('span', { class: 'faint small', role: 'alert' }, st.detail));
        }
      }
      slot.replaceChildren(...kids);
    };
    drawSlot();
    if (v && typeof v.onChange === 'function') v.onChange(() => { if (slot.isConnected) drawSlot(); });
    return h('div', { class: 'tm-talkctl' }, mic, h('label', { class: 'tm-check', for: 'tm-auto' }, auto, 'Read replies aloud'), slot);
  }
  // Speaker control: always visible so voice can be found; disabled with the reason when no engine is set up.
  function speakerBtn(name, text) {
    const v = voice(); const on = voiceOn();
    const why = on ? '' : (v && typeof v.reason === 'function' && v.reason()) || 'Voice unavailable. Run cully voice setup --tts, then restart cully ui.';
    return h('button', { type: 'button', class: 'btn ghost small tm-speaker', disabled: !on, title: on ? 'Read aloud' : why, 'aria-label': on ? 'Read the reply from @' + name + ' aloud' : 'Voice unavailable: ' + why,
      onclick: () => { if (v && v.speaking && v.speaking()) v.stop(); else speak(name, text); } }, icon('speaker'), wave());
  }
  function replyCard(r) {
    const t = find(r.teammate);
    const kind = r.skipped ? 'skipped' : r.error ? 'error' : r.declined ? 'declined' : 'said';
    let body;
    if (r.skipped) body = h('p', { class: 'tm-note' }, 'Skipped: ' + r.skipped);
    else if (r.error) body = h('p', { class: 'tm-note' }, 'Could not answer (' + r.error + ').');
    else if (r.declined) body = h('p', { class: 'tm-note' }, 'Outside scope' + (r.owner ? ', ask @' + r.owner : '') + '.', r.text ? h('span', { class: 'faint' }, ' ' + r.text) : null);
    else body = h('p', { class: 'tm-text' }, r.text || '');
    const listen = kind === 'said' ? speakerBtn(r.teammate, r.text) : null;
    return h('li', { class: 'tm-reply ' + kind + ' ' + hue(r.teammate), 'data-name': r.teammate },
      h('div', { class: 'tm-head' }, orb(kind), h('b', { class: 'tm-name' }, '@' + r.teammate), t && t.role ? h('span', { class: 'tm-role' }, t.role) : null, h('span', { class: 'tm-state' }, kind === 'said' ? '' : kind), h('span', { class: 'tm-rx', 'aria-hidden': 'true' }, 'RX'), listen), body);
  }
  function conflicts(d) {
    const out = [];
    for (const c of d.disagreements || []) {
      const cols = (c.names || []).map((n) => { const r = (d.replies || []).find((x) => x.teammate === n); return r ? h('div', { class: 'tm-col ' + hue(n) }, h('b', {}, '@' + n), h('p', { class: 'tm-text' }, r.text || '')) : null; });
      out.push(h('section', { class: 'tm-conflict', 'aria-label': 'Disagreement: ' + (c.topic || '') },
        h('h4', {}, icon('alert'), 'They disagree' + (c.topic ? ': ' + c.topic : '')), h('div', { class: 'tm-cols' }, ...cols.filter(Boolean).flatMap((c, i) => (i ? [h('span', { class: 'tm-vs', 'aria-hidden': 'true' }, 'vs'), c] : [c]))),
        h('p', { class: 'faint small' }, 'Teammates only advise. Decide, then carry it out in your foreground agent.')));
    }
    return out;
  }
  function talkCard(tk) {
    const head = h('p', { class: 'tm-q' }, h('span', { class: 'faint small' }, 'You asked'), ' ', tk.question);
    if (tk.pending) return h('article', { class: 'tm-talk', 'aria-busy': 'true' }, head, h('p', { class: 'faint tm-think', role: 'status' }, 'Asking the team…'), h('span', { class: 'tm-shimmer', 'aria-hidden': 'true' }));
    if (tk.fail) return h('article', { class: 'tm-talk' }, head, h('div', { class: 'tm-err', role: 'alert' }, tk.fail));
    const d = tk.d || {}; const replies = d.replies || [];
    const save = h('button', { type: 'button', class: 'btn ghost small', disabled: !!tk.saved, onclick: async () => {
      save.disabled = true; save.textContent = 'Saving…';
      try { await send('/api/team/history', 'POST', { discussion: d }); tk.saved = true; toast('Saved the discussion summary to memory'); } catch (e) { toast(e.message, true); save.disabled = false; }
      drawTalks();
    } }, icon('check'), tk.saved ? 'Saved to memory' : 'Save to memory');
    const conf = conflicts(d);
    return h('article', { class: 'tm-talk', 'aria-label': 'Discussion: ' + tk.question },
      h('p', { class: 'tm-q' }, h('span', { class: 'faint small' }, 'You asked'), ' ', d.question || tk.question),
      replies.length ? h('ul', { class: 'tm-replies' }, ...replies.map(replyCard)) : h('p', { class: 'faint' }, 'Nobody replied.'),
      ...conf,
      h('div', { class: 'row tm-foot' }, save, h('small', { class: 'faint' }, 'Only a short summary is saved, and only when you press this.')));
  }
  function drawTalks() {
    if (!talksEl) return;
    talksEl.replaceChildren(...(S.talks.length ? S.talks.map(talkCard) : [h('p', { class: 'faint' }, 'Ask a question below. Replies show who said what, and where teammates disagree.')]));
  }

  // ---------- page ----------
  function mountChat() {
    const ta = h('textarea', { id: 'tm-q', rows: '3', role: 'combobox', 'aria-autocomplete': 'list', 'aria-expanded': 'false', 'aria-controls': 'tm-sug', 'aria-describedby': 'tm-hint', placeholder: 'Is this migration safe to run?  Or: @reviewer what did I miss?' });
    const list = h('ul', { id: 'tm-sug', class: 'tm-sug', role: 'listbox', 'aria-label': 'Teammates', hidden: true });
    const hint = h('small', { id: 'tm-hint', class: 'faint' });
    const btn = h('button', { type: 'submit', class: 'btn' });
    const chips = h('div', { class: 'tm-chips', 'aria-label': 'Mention a teammate' });
    chat = { ta, list, hint, btn, chips, opts: [], sel: 0 };
    ta.addEventListener('input', () => { chat.sel = 0; suggest(); drawChatState(); });
    ta.addEventListener('click', suggest);
    ta.addEventListener('blur', () => { list.hidden = true; ta.setAttribute('aria-expanded', 'false'); });
    ta.addEventListener('keydown', (e) => {
      const open = !list.hidden && chat.opts.length;
      if (open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) { e.preventDefault(); chat.sel = (chat.sel + (e.key === 'ArrowDown' ? 1 : -1) + chat.opts.length) % chat.opts.length; suggest(); }
      else if (open && (e.key === 'Enter' || e.key === 'Tab')) { e.preventDefault(); pick(chat.sel); }
      else if (open && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); list.hidden = true; ta.setAttribute('aria-expanded', 'false'); }
      else if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); ask(); }
    });
    return h('form', { class: 'tm-chat', 'aria-label': 'Ask your team', onsubmit: (e) => { e.preventDefault(); ask(); } },
      h('label', { for: 'tm-q', class: 'tm-h' }, h('span', { class: 'tm-eyebrow', 'aria-hidden': 'true' }, 'CH-01 //'), 'Ask your team'),
      h('div', { class: 'tm-ta' }, h('span', { class: 'tm-prompt', 'aria-hidden': 'true' }, '>_'), ta, list), chips, hint,
      h('div', { class: 'row' }, btn, h('small', { class: 'faint' }, 'Ctrl or Cmd + Enter sends.')), talkControls());
  }
  function page(el) {
    if (root && root.parentNode === el && root.isConnected) { load(); return; }
    rosterEl = h('section', { class: 'tm-roster', 'aria-label': 'Roster' });
    formEl = h('div', { class: 'tm-formwrap', hidden: true });
    talksEl = h('div', { class: 'tm-talks', 'aria-live': 'polite' });
    heroEl = h('div', { class: 'tm-readouts', role: 'group', 'aria-label': 'Roster count' });
    const chatForm = mountChat();
    root = h('div', { class: 'tm-layout' },
      h('div', { class: 'tm-col-main' },
        h('header', { class: 'tm-top' },
          h('div', { class: 'tm-hero-row' },
            h('div', {}, h('div', { class: 'tm-eyebrow' }, h('i', { class: 'tm-ping', 'aria-hidden': 'true' }), 'TEAM // COMMAND DECK'), h('h1', { class: 'tm-title' }, 'Teammates')),
            heroEl),
          h('p', { class: 'faint' }, 'Role-based helpers that advise you while you work. They read and suggest; they never run commands or edit files. You decide, and carry it out in your foreground agent.')),
        chatForm, talksEl),
      h('aside', { class: 'tm-col-side' }, rosterEl, formEl));
    el.replaceChildren(root); hookVoice(); voiceMark();
    // the Add button re-renders with the roster, so a stable id lives on the section for focus return
    rosterEl.id = 'tm-add-focus'; rosterEl.setAttribute('tabindex', '-1');
    drawHero(); drawRoster(); drawTalks(); drawChatState(); load();
  }

  // While voice is speaking, mark the page so waveforms and orbs animate (CSS only; the text is still the record).
  let hooked = false;
  function voiceMark() {
    const v = voice(); let on = false;
    try { on = !!(v && v.available() && v.speaking()); } catch (_) { /* not speaking */ }
    if (root) root.classList.toggle('speaking', on);
  }
  function hookVoice() { const v = voice(); if (!hooked && v && typeof v.onChange === 'function') { hooked = true; v.onChange(voiceMark); } }

  window.CullyTeam = { page, state: () => S };
})();
