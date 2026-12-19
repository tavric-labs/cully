// Preferences: one registry of settings (stored under cully:prefs:v1, versioned, corrupt values fall back to the default),
// the #/preferences page (searchable, grouped, applied the moment you change it, a Reset on every setting), the keyboard shortcut
// registry that the palette and the help dialog read, and the About dialog with its redacted diagnostics.
// Loaded before app.js; the page itself is drawn on demand with window.CullyKit. Built with DOM calls only.
(function () {
  'use strict';
  const root = document.documentElement;
  const early = window.CullyEarly || { key: 'cully:prefs:v1', attrs: {}, read: () => ({}), apply: () => {} };
  const KEY = early.key;
  function h(tag, props, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(props || {})) {
      if (v == null || v === false) continue;
      if (k === 'class') el.className = v;
      else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
      else el.setAttribute(k, v === true ? '' : v);
    }
    for (const kid of kids.flat()) if (kid != null && kid !== false) el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
    return el;
  }
  const kit = () => window.CullyKit || {};
  const icon = (n) => (kit().icon ? kit().icon(n) : null);
  const lsGet = (k) => { try { return localStorage.getItem(k); } catch (_) { return null; } };
  const lsSet = (k, v) => { try { localStorage.setItem(k, v); return true; } catch (_) { return false; } };
  const lsDel = (k) => { try { localStorage.removeItem(k); } catch (_) { /* storage blocked */ } };

  // ---------------------------------------------------------------- the settings
  // type: choice (value must be one of options), bool, str (pattern). legacy: kept under an older key so the theme menu and the palette agree.
  const YN = [[true, 'On'], [false, 'Off']];
  const SETTINGS = [
    { id: 'theme', group: 'Appearance', label: 'Theme', type: 'choice', def: 'cully', legacy: 'theme', kw: 'dark light system follow harbor graphite colour',
      desc: 'Cully follows your system light or dark setting. Harbor is a cool light theme, Graphite a neutral dark one.',
      options: [['cully', 'Follow system'], ['harbor', 'Harbor'], ['graphite', 'Graphite']] },
    { id: 'density', group: 'Appearance', label: 'Density', type: 'choice', def: 'comfortable', legacy: 'density', kw: 'compact comfortable spacing rows',
      desc: 'Compact fits more rows and cards on screen.', options: [['comfortable', 'Comfortable'], ['compact', 'Compact']] },
    { id: 'accent', group: 'Appearance', label: 'Accent colour', type: 'choice', def: '', kw: 'hue colour green teal blue violet rose amber',
      desc: 'The colour of buttons, links and the focus ring. Every choice keeps text readable in all four themes.',
      options: [['', 'Theme default'], ['green', 'Green'], ['teal', 'Teal'], ['blue', 'Blue'], ['violet', 'Violet'], ['rose', 'Rose'], ['amber', 'Amber']], swatches: true },
    { id: 'textSize', group: 'Appearance', label: 'Text size', type: 'choice', def: '100', kw: 'font zoom bigger smaller',
      desc: 'Scales the text in the page. Your browser zoom still works on top of it.', options: [['90', '90%'], ['100', '100%'], ['110', '110%'], ['125', '125%']] },
    { id: 'motion', group: 'Appearance', label: 'Reduce motion', type: 'choice', def: 'follow', kw: 'animation transitions',
      desc: 'Follow your system setting, or always turn off movement and transitions here.', options: [['follow', 'Follow system'], ['reduce', 'Always reduce']] },
    { id: 'lineHeight', group: 'Appearance', label: 'Chat line height', type: 'choice', def: 'normal', kw: 'spacing leading',
      desc: 'Space between lines of text in the conversation.', options: [['tight', 'Tight'], ['normal', 'Normal'], ['relaxed', 'Relaxed']] },
    { id: 'chatWidth', group: 'Appearance', label: 'Chat width', type: 'choice', def: 'comfortable', kw: 'column measure',
      desc: 'How wide the conversation column is. Narrow suits reading, wide suits tables and code.', options: [['narrow', 'Narrow'], ['comfortable', 'Comfortable'], ['wide', 'Wide']] },
    { id: 'codeSize', group: 'Appearance', label: 'Code font size', type: 'choice', def: '13', kw: 'monospace pre',
      desc: 'Size of code in the conversation and in file changes.', options: [['12', '12'], ['13', '13'], ['14', '14'], ['16', '16']] },
    { id: 'stamps', group: 'Appearance', label: 'Message times', type: 'choice', def: 'hover', kw: 'timestamps clock',
      desc: 'Show the time beside every message, or only when you point at one.', options: [['hover', 'On hover'], ['always', 'Always']] },
    { id: 'railWidth', group: 'Appearance', label: 'Task list width', type: 'choice', def: 'default', kw: 'sidebar rail',
      desc: 'Width of the list of tasks on the left.', options: [['narrow', 'Narrow'], ['default', 'Default'], ['wide', 'Wide']] },

    { id: 'singleKeys', group: 'Behaviour', label: 'Single-key shortcuts', type: 'bool', def: true, legacy: 'keys', kw: 'keyboard accessibility',
      desc: 'Turn the one-letter shortcuts (g then a letter, c, j, k, y, n, /, ?) off if they get in the way. They are always off while you type.' },
    { id: 'confirmStop', group: 'Behaviour', label: 'Confirm before stopping a task', type: 'bool', def: true, kw: 'stop cancel',
      desc: 'Stop asks you to press it a second time. Turn this off to stop on the first press.' },
    { id: 'autoScroll', group: 'Behaviour', label: 'Follow new messages', type: 'bool', def: true, kw: 'auto scroll chat',
      desc: 'Keep the conversation scrolled to the newest message while you are at the bottom.' },
    { id: 'defaultMode', group: 'Behaviour', label: 'Default recipe', type: 'str', def: '', pattern: /^[a-z0-9_-]{1,40}$/, kw: 'mode plan edit factory',
      desc: 'How a new task works until you pick otherwise: Edit, Plan only or one of your recipes.', dynamic: 'recipes' },
    { id: 'defaultFolder', group: 'Behaviour', label: 'Default folder', type: 'str', def: '', pattern: /^[^\n\r]{1,500}$/, kw: 'repository repo project',
      desc: 'The folder a new task starts in. It must be one of the folders Cully knows.', dynamic: 'folders' },
  ];
  const BYID = Object.fromEntries(SETTINGS.map((s) => [s.id, s]));
  const GROUPS = [['Appearance', 'How Cully looks'], ['Behaviour', 'How tasks and keys behave'], ['Shortcuts', 'Keyboard'], ['Notifications', 'Alerts'], ['Data', 'What is stored on this device']];

  // ---------------------------------------------------------------- the store
  let cache = null;
  const stored = () => { if (!cache) cache = early.read(); return cache; };
  window.addEventListener('storage', (e) => { if (e.key === KEY || e.key === 'cully-theme' || e.key === 'cully-density') { cache = null; applyAll(); } });
  function valid(s, v) {
    if (s.type === 'bool') return typeof v === 'boolean';
    if (s.type === 'choice') return s.options.some(([o]) => o === v);
    if (s.type === 'str') return typeof v === 'string' && (v === '' || s.pattern.test(v));
    return false;
  }
  function readLegacy(s) {
    if (s.legacy === 'theme') { const t = lsGet('cully-theme'); return t === 'harbor' || t === 'graphite' ? t : 'cully'; }
    if (s.legacy === 'density') return lsGet('cully-density') === 'compact' ? 'compact' : 'comfortable';
    if (s.legacy === 'keys') return lsGet('cully-keys') !== 'off';
    return s.def;
  }
  function get(id) {
    const s = BYID[id]; if (!s) return undefined;
    if (s.legacy) return readLegacy(s);
    const v = stored()[id];
    return v !== undefined && valid(s, v) ? v : s.def;
  }
  const isDefault = (id) => get(id) === BYID[id].def;
  function write(obj) {
    obj.v = 1; cache = obj;
    if (Object.keys(obj).length === 1) lsDel(KEY); else lsSet(KEY, JSON.stringify(obj));
  }
  function applyAll() {
    early.apply(stored());
    const t = get('theme'); if (t === 'cully') root.removeAttribute('data-theme'); else root.setAttribute('data-theme', t);
    if (get('density') === 'compact') root.setAttribute('data-density', 'compact'); else root.removeAttribute('data-density');
  }
  // the default value removes the attribute, so the stylesheet default is what "default" means
  const ATTR_VALUE = { textSize: (v) => (v === '100' ? '' : v), motion: (v) => (v === 'follow' ? '' : v), lineHeight: (v) => (v === 'normal' ? '' : v), chatWidth: (v) => (v === 'comfortable' ? '' : v), codeSize: (v) => (v === '13' ? '' : v), stamps: (v) => (v === 'hover' ? '' : v), railWidth: (v) => (v === 'default' ? '' : v) };
  function setLegacy(s, v) {
    if (s.legacy === 'theme') { if (v === 'cully') lsDel('cully-theme'); else lsSet('cully-theme', v); }
    else if (s.legacy === 'density') { if (v === 'compact') lsSet('cully-density', 'compact'); else lsDel('cully-density'); }
    else if (s.legacy === 'keys') { if (v) lsDel('cully-keys'); else lsSet('cully-keys', 'off'); }
  }
  function set(id, v) {
    const s = BYID[id]; if (!s || !valid(s, v)) return false;
    if (s.legacy) setLegacy(s, v);
    else {
      const o = Object.assign({}, stored());
      // "textSize: 100" and its siblings are the defaults: they are removed rather than stored
      if (v === s.def) delete o[id]; else o[id] = v;
      write(o);
    }
    applyAll();
    document.dispatchEvent(new CustomEvent('cully-prefs', { detail: { id, value: v } }));
    return true;
  }
  const reset = (id) => set(id, BYID[id].def);
  function resetAll() {
    for (const s of SETTINGS) if (s.legacy) setLegacy(s, s.def);
    lsDel(KEY); cache = null; applyAll();
    document.dispatchEvent(new CustomEvent('cully-prefs', { detail: { id: '*' } }));
  }
  void ATTR_VALUE;

  // ---------------------------------------------------------------- keyboard shortcuts: one registry
  // kind chord: g then the key, goes to a page. single: one key, off while typing. fixed: shown but not rebindable (the permission keys
  // stay y and n on purpose: they decide whether an agent may act, so they must never move under your fingers).
  const SHORTCUTS = [
    { id: 'palette', name: 'Command palette', group: 'Go anywhere', kind: 'fixed', show: 'Ctrl+K or Cmd+K', label: 'Open the command palette. Type > for commands only, # for tasks, / for pages' },
    { id: 'go-tasks', group: 'Go anywhere', kind: 'chord', key: 't', hash: '#/', label: 'Tasks' },
    { id: 'go-new', group: 'Go anywhere', kind: 'chord', key: 'n', hash: '#/new', label: 'New task' },
    { id: 'go-sessions', group: 'Go anywhere', kind: 'chord', key: 's', hash: '#/sessions', label: 'Sessions' },
    { id: 'go-dashboard', group: 'Go anywhere', kind: 'chord', key: 'd', hash: '#/insights', label: 'Insights' },
    { id: 'go-agents', group: 'Go anywhere', kind: 'chord', key: 'a', hash: '#/agents', label: 'Agents' },
    { id: 'go-harness', group: 'Go anywhere', kind: 'chord', key: 'h', hash: '#/harness', label: 'Harness' },
    { id: 'go-improve', group: 'Go anywhere', kind: 'chord', key: 'i', hash: '#/improve', label: 'Improve Cully' },
    { id: 'go-setup', group: 'Go anywhere', kind: 'chord', key: 'c', hash: '#/setup', label: 'Setup' },
    { id: 'go-prefs', group: 'Go anywhere', kind: 'chord', key: 'p', hash: '#/preferences', label: 'Preferences' },
    { id: 'help', name: 'Keyboard help', group: 'Go anywhere', kind: 'single', key: '?', label: 'Show this list' },
    { id: 'enter', name: 'Send a message', group: 'In a task window', kind: 'fixed', show: 'Enter', label: 'Send a message (Shift+Enter adds a line)' },
    { id: 'start', name: 'Start the task', group: 'In a task window', kind: 'fixed', show: 'Ctrl+Enter or Cmd+Enter', label: 'Start the task you are describing' },
    { id: 'hold', name: 'Hold a message', group: 'In a task window', kind: 'fixed', show: 'Alt+Enter', label: 'Hold a message and send it when the current turn ends' },
    { id: 'allow', name: 'Answer a permission request', group: 'In a task window', kind: 'fixed', show: 'y, n or Esc', label: 'Allow once (y) or deny (n or Esc) the first request a task is waiting on. Enter never allows' },
    { id: 'composer', name: 'Message box', group: 'In a task window', kind: 'single', key: 'c', label: 'Go to the message box' },
    { id: 'next', name: 'Next message', group: 'In a task window', kind: 'single', key: 'j', label: 'Next message' },
    { id: 'prev', name: 'Previous message', group: 'In a task window', kind: 'single', key: 'k', label: 'Previous message' },
    { id: 'ends', name: 'Top or bottom of the feed', group: 'In a task window', kind: 'fixed', show: 'Home or End', label: 'Jump to the top or bottom of the feed' },
    { id: 'tab', name: 'Move between controls', group: 'Menus, dialogs and focus', kind: 'fixed', show: 'Tab or Shift+Tab', label: 'Next or previous control; the first Tab on a page offers Skip to content' },
    { id: 'arrows', name: 'Move through a list', group: 'Menus, dialogs and focus', kind: 'fixed', show: 'Up or Down', label: 'Move through palette results and menu items (Enter chooses)' },
    { id: 'esc', name: 'Close a dialog or menu', group: 'Menus, dialogs and focus', kind: 'fixed', show: 'Esc', label: 'Close a dialog, menu or the palette and return to where you were' },
  ];
  const RESERVED_SINGLE = ['g', 'y', 'n', '/'];  // g starts a chord, y and n answer a permission request, / searches a list
  const keysOv = () => { const o = stored().keys; return o && typeof o === 'object' && !Array.isArray(o) ? o : {}; };
  function validKey(sc, k) {
    if (typeof k !== 'string') return false;
    if (sc.kind === 'chord') return /^[a-z0-9]$/.test(k);
    if (sc.kind === 'single') return /^[a-z0-9]$/.test(k) || (sc.id === 'help' && k === '?');
    return false;
  }
  function keyOf(id) {
    const sc = SHORTCUTS.find((x) => x.id === id); if (!sc) return '';
    const k = keysOv()[id];
    return k !== undefined && validKey(sc, k) && !conflictOf(id, k, true) ? k : sc.key;
  }
  // the shortcut that already uses this key in the same namespace (chords share the second key, singles share one key)
  function conflictOf(id, k, silent) {
    const sc = SHORTCUTS.find((x) => x.id === id);
    if (sc.kind === 'single' && RESERVED_SINGLE.includes(k) && !silent) return { label: k === 'g' ? 'the g then ... shortcuts' : k === '/' ? 'search in lists' : 'the permission answer' };
    for (const o of SHORTCUTS) {
      if (o.id === id || o.kind !== sc.kind) continue;
      const ok = silent ? (keysOv()[o.id] !== undefined && validKey(o, keysOv()[o.id]) ? keysOv()[o.id] : o.key) : keyOf(o.id);
      if (ok === k) return o;
    }
    return null;
  }
  // true when the key is taken: { ok: false, with: label }
  function setKey(id, k) {
    const sc = SHORTCUTS.find((x) => x.id === id);
    if (!sc || !validKey(sc, k)) return { ok: false, why: sc && sc.kind === 'chord' ? 'Use one letter or digit.' : 'Use one letter or digit (the help list also takes ?).' };
    const c = conflictOf(id, k);
    if (c) return { ok: false, with: c.label, why: (sc.kind === 'chord' ? 'g then ' : '') + k + ' is already used by ' + c.label + '. Change that one first, or reset it.' };
    const o = Object.assign({}, stored()), ks = Object.assign({}, keysOv());
    if (k === sc.key) delete ks[id]; else ks[id] = k;
    if (Object.keys(ks).length) o.keys = ks; else delete o.keys;
    write(o);
    document.dispatchEvent(new CustomEvent('cully-prefs', { detail: { id: 'keys' } }));
    return { ok: true };
  }
  function resetKey(id) { const sc = SHORTCUTS.find((x) => x.id === id); return sc && sc.key ? setKey(id, sc.key) : { ok: true }; }
  function resetKeys() { const o = Object.assign({}, stored()); delete o.keys; write(o); document.dispatchEvent(new CustomEvent('cully-prefs', { detail: { id: 'keys' } })); }
  const keyChanged = (id) => { const sc = SHORTCUTS.find((x) => x.id === id); return !!sc && sc.key !== undefined && keyOf(id) !== sc.key; };
  // for the palette: { t: ['#/', 'Tasks'], ... }
  function chords() { const out = {}; for (const sc of SHORTCUTS) if (sc.kind === 'chord') out[keyOf(sc.id)] = [sc.hash, sc.label]; return out; }
  const singleKeys = () => ['g', 'y', 'n', '/'].concat(SHORTCUTS.filter((x) => x.kind === 'single').map((x) => keyOf(x.id)));
  const keyText = (sc) => (sc.kind === 'fixed' ? sc.show : sc.kind === 'chord' ? 'g then ' + keyOf(sc.id) : keyOf(sc.id));
  // for the help dialog: [[group title, [[keys, description]]]]
  function helpGroups() {
    const order = []; const by = {};
    for (const sc of SHORTCUTS) { if (!by[sc.group]) { by[sc.group] = []; order.push(sc.group); } by[sc.group].push([keyText(sc), sc.kind === 'chord' ? sc.label : sc.label]); }
    return order.map((g) => [g, by[g]]);
  }

  // ---------------------------------------------------------------- options that come from the server
  let dyn = { recipes: null, folders: null };
  function loadDynamic() {
    const api = kit().api; if (!api) return Promise.resolve();
    const tasks = [];
    if (!dyn.recipes) tasks.push(api('/api/recipes').then((l) => { dyn.recipes = (Array.isArray(l) ? l : []).filter((r) => r && r.id).map((r) => [r.id, r.label || r.id]); }).catch(() => { dyn.recipes = []; }));
    if (!dyn.folders) tasks.push(api('/api/info').then((i) => { dyn.folders = ((i && i.repos) || []).filter((p) => typeof p === 'string'); }).catch(() => { dyn.folders = []; }));
    return Promise.all(tasks);
  }
  const home = (p) => String(p || '').replace(/^\/(?:home|Users|tarana\/homes)\/[^/]+/, '~').replace(/^[A-Za-z]:\\Users\\[^\\]+/, '~');
  const optionsOf = (s) => {
    if (s.dynamic === 'recipes') return [['', 'Edit (the usual choice)'], ['plan', 'Plan only']].concat((dyn.recipes || []).map(([id, l]) => [id, l]));
    if (s.dynamic === 'folders') return [['', 'First folder in the list']].concat((dyn.folders || []).map((p) => [p, home(p)]));
    return s.options;
  };

  // ---------------------------------------------------------------- the page
  const ui = { q: '', changed: false, openSection: '' };
  let pageBox = null;
  const rows = []; // { el, s|sc, text }
  let justSaved = '';

  function control(s) {
    const cur = get(s.id);
    const lab = 'pf-l-' + s.id;
    const done = (v) => { set(s.id, v); justSaved = s.id; refreshRows(); setTimeout(() => { if (justSaved === s.id) { justSaved = ''; const r = pageBox && pageBox.querySelector('.pf-saved'); if (r) r.remove(); } }, 1400); };
    if (s.type === 'bool') {
      const cb = h('input', { type: 'checkbox', role: 'switch', id: 'pf-c-' + s.id, class: 'pf-sw-in', checked: cur ? true : null, 'aria-labelledby': lab, onchange: (e) => done(e.target.checked) });
      return h('label', { class: 'pf-toggle', for: 'pf-c-' + s.id }, cb, h('span', { class: 'pf-track', 'aria-hidden': 'true' }, h('i')), h('span', { class: 'pf-state' }, cur ? 'On' : 'Off'));
    }
    const opts = optionsOf(s);
    if (s.dynamic || (opts.length > 6 && !s.swatches)) {
      const sel = h('select', { id: 'pf-c-' + s.id, class: 'pf-select', 'aria-labelledby': lab, onchange: (e) => done(e.target.value) }, ...opts.map(([v, t]) => h('option', { value: v, selected: v === cur ? true : null }, t)));
      if (cur && !opts.some(([v]) => v === cur)) sel.append(h('option', { value: cur, selected: true }, home(cur) + ' (not in the list now)'));
      return sel;
    }
    return h('div', { class: 'pf-seg' + (s.swatches ? ' pf-swatches' : ''), role: 'radiogroup', 'aria-labelledby': lab },
      ...opts.map(([v, t]) => h('label', { class: 'pf-opt' + (s.swatches ? ' pf-sw pf-hue-' + (v || 'default') : '') },
        h('input', { type: 'radio', name: 'pf-' + s.id, value: v, checked: v === cur ? true : null, onchange: () => done(v) }),
        s.swatches ? h('i', { 'aria-hidden': 'true' }) : null, h('span', {}, t))));
  }

  function settingRow(s) {
    const el = h('div', { class: 'pf-row', 'data-id': s.id });
    const draw = () => {
      const mod = !isDefault(s.id);
      el.classList.toggle('modified', mod);
      const keep = document.activeElement && el.contains(document.activeElement) ? document.activeElement.id || document.activeElement.name : '';
      const rb = h('button', { type: 'button', class: 'btn ghost small pf-reset', 'aria-label': 'Reset ' + s.label + ' to its default', title: 'Reset to the default', hidden: !mod, onclick: () => { reset(s.id); refreshRows(); const c = el.querySelector('input, select'); if (c) c.focus(); } }, icon('refresh'), 'Reset');
      el.replaceChildren(h('div', { class: 'pf-text' }, h('div', { class: 'pf-name', id: 'pf-l-' + s.id }, s.label, h('span', { class: 'pf-mod', 'aria-hidden': 'true', title: 'Changed from the default' }), justSaved === s.id ? h('span', { class: 'pf-saved', role: 'status' }, icon('check'), 'Saved') : null), h('p', { class: 'pf-desc' }, s.desc)),
        h('div', { class: 'pf-ctl' }, control(s)), rb);
      if (keep) { const n = el.querySelector('#' + keep.replace(/[^\w-]/g, '')) || el.querySelector('input[name="' + keep + '"]:checked'); if (n && n.focus) n.focus({ preventScroll: true }); }
    };
    draw();
    el.redraw = draw;
    return el;
  }

  function shortcutRow(sc) {
    const el = h('div', { class: 'pf-row pf-keyrow', 'data-id': 'key-' + sc.id });
    let msg = '', capturing = false;
    const draw = () => {
      const fixed = sc.kind === 'fixed';
      const mod = keyChanged(sc.id);
      el.classList.toggle('modified', mod);
      const lab = 'pf-l-key-' + sc.id;
      const err = h('p', { class: 'pf-err', role: 'alert', hidden: !msg }, msg);
      let ctl;
      if (fixed) ctl = h('kbd', { class: 'pf-fixed' }, sc.show);
      else {
        ctl = h('button', { type: 'button', class: 'btn ghost small pf-keybtn' + (capturing ? ' capturing' : ''), id: 'pf-k-' + sc.id, 'aria-labelledby': lab + ' pf-k-' + sc.id,
          title: 'Change this shortcut: choose, then press the new key (Esc cancels)',
          onclick: (e) => {
            if (capturing) return;
            capturing = true; msg = ''; draw(); const b = el.querySelector('.pf-keybtn'); b.focus();
            // moving focus or clicking elsewhere cancels the capture, so the next key you type is not swallowed and rebound by accident
            const stop = () => { document.removeEventListener('keydown', onKey, true); document.removeEventListener('focusin', away, true); document.removeEventListener('mousedown', away, true); };
            const away = (ev) => { if (capturing && !(ev.target.closest && ev.target.closest('.pf-keybtn.capturing'))) { capturing = false; stop(); draw(); } };
            const onKey = (ev) => {
              if (ev.key === 'Shift' || ev.key === 'Control' || ev.key === 'Alt' || ev.key === 'Meta' || ev.key === 'Tab') return;
              ev.preventDefault(); ev.stopImmediatePropagation();
              capturing = false; stop();
              if (ev.key !== 'Escape') {
                const k = ev.key.length === 1 && /[A-Za-z]/.test(ev.key) ? ev.key.toLowerCase() : ev.key;
                const r = setKey(sc.id, k);
                msg = r.ok ? '' : r.why;
              }
              draw(); const nb = el.querySelector('.pf-keybtn'); if (nb) nb.focus();
            };
            document.addEventListener('keydown', onKey, true);
            document.addEventListener('focusin', away, true);
            document.addEventListener('mousedown', away, true);
            void e;
          } },
        capturing ? 'Press a key' : (sc.kind === 'chord' ? 'g then ' + keyOf(sc.id) : keyOf(sc.id)));
      }
      const rb = h('button', { type: 'button', class: 'btn ghost small pf-reset', 'aria-label': 'Reset the shortcut for ' + sc.label, hidden: !mod, onclick: () => { resetKey(sc.id); msg = ''; draw(); refreshRows(); } }, icon('refresh'), 'Reset');
      el.replaceChildren(h('div', { class: 'pf-text' }, h('div', { class: 'pf-name', id: lab }, sc.kind === 'chord' ? 'Go to ' + sc.label : sc.name, h('span', { class: 'pf-mod', 'aria-hidden': 'true' })),
        sc.kind === 'single' || fixed ? h('p', { class: 'pf-desc' }, sc.label) : h('p', { class: 'pf-desc' }, 'Press g, then the key.'), err), h('div', { class: 'pf-ctl' }, ctl), rb);
    };
    draw();
    el.redraw = draw;
    return el;
  }

  function refreshRows() {
    for (const r of rows) if (r.el.redraw) r.el.redraw();
    applyFilter();
  }

  function applyFilter() {
    if (!pageBox) return;
    const words = ui.q.toLowerCase().split(/\s+/).filter(Boolean);
    let n = 0;
    for (const r of rows) {
      const hay = r.text;
      const hit = words.every((w) => hay.includes(w)) && (!ui.changed || r.el.classList.contains('modified'));
      r.el.hidden = !hit; if (hit) n++;
    }
    for (const sec of pageBox.querySelectorAll('.pf-sec')) {
      const any = [...sec.querySelectorAll('.pf-row')].some((x) => !x.hidden);
      sec.hidden = !any;
      const nav = pageBox.querySelector('.pf-nav a[href$="/' + sec.dataset.sec + '"]'); if (nav) nav.classList.toggle('dim', sec.hidden);
    }
    const none = pageBox.querySelector('.pf-none'); if (none) none.hidden = n > 0 || !(words.length || ui.changed);
    const nm = pageBox.querySelector('.pf-none-msg');
    if (nm) nm.textContent = !words.length ? 'Nothing has been changed from its default yet. Untick Changed only to see every setting.' : ui.changed ? 'No changed setting matches. Untick Changed only, or try a shorter word.' : 'No setting matches. Try a shorter word, or clear the search.';
    const st = pageBox.querySelector('.pf-count'); if (st) st.textContent = words.length || ui.changed ? (n ? n + (n === 1 ? ' setting matches' : ' settings match') : 'No settings match') : '';
  }

  const nowKB = (n) => (n < 1024 ? n + ' bytes' : (n / 1024).toFixed(1) + ' KB');
  const STORE_NAMES = [
    [/^cully:prefs:v1$/, 'Preferences', 'prefs'], [/^cully-theme$|^cully-density$|^cully-keys$/, 'Theme, density and the single-key switch', 'prefs'],
    [/^cully-draft-/, 'Unsent task drafts', 'drafts'], [/^cully-prompt-history:/, 'Prompt history', 'history'], [/^cully-cmdk-recent$/, 'Recent palette choices', 'history'],
    [/^cully-templates$/, 'Task templates', 'templates'], [/^cully-notes/, 'Task notes', 'notes'], [/^cully-board$/, 'Board view choices', 'view'],
    [/^cully-notify/, 'Notification settings', 'view'], [/^cully-(tp-|rail-)/, 'Panel layout', 'view'], [/^cully:ob:/, 'Getting started checklist', 'view'], [/^cully-(welcome|setup-banner|help)/, 'Dismissed hints', 'view'],
  ];
  function storageList() {
    const out = [];
    try { for (let i = 0; i < localStorage.length; i++) { const k = localStorage.key(i); if (/^cully[-:]/.test(k)) out.push({ k, bytes: (k.length + (localStorage.getItem(k) || '').length) * 2 }); } } catch (_) { /* blocked */ }
    return out;
  }
  function clearKind(kind) {
    for (const e of storageList()) { const m = STORE_NAMES.find(([re]) => re.test(e.k)); if (m && m[2] === kind) lsDel(e.k); }
  }

  function exportJSON() {
    const prefs = {}; for (const s of SETTINGS) if (!isDefault(s.id)) prefs[s.id] = get(s.id);
    const keys = keysOv();
    return JSON.stringify({ kind: 'cully-preferences', v: 1, prefs, keys }, null, 2);
  }
  function importJSON(text) {
    let o; try { o = JSON.parse(text); } catch (_) { return { ok: false, why: 'That file is not valid JSON.' }; }
    if (!o || o.kind !== 'cully-preferences' || o.v !== 1 || typeof o.prefs !== 'object' || !o.prefs) return { ok: false, why: 'That file is not a Cully preferences export (or is from a newer version).' };
    let n = 0, skipped = 0;
    for (const [id, v] of Object.entries(o.prefs)) { if (BYID[id] && set(id, v)) n++; else skipped++; }
    if (o.keys && typeof o.keys === 'object') for (const [id, k] of Object.entries(o.keys)) { const r = SHORTCUTS.some((x) => x.id === id) ? setKey(id, k) : { ok: false }; if (r.ok) n++; else skipped++; }
    return { ok: true, n, skipped };
  }

  function dataSection() {
    const toast = (m, bad) => (kit().toast ? kit().toast(m, bad) : null);
    const list = h('div', { class: 'pf-store' });
    const drawList = () => {
      const es = storageList().sort((a, b) => b.bytes - a.bytes); const total = es.reduce((n, e) => n + e.bytes, 0);
      list.replaceChildren(h('p', { class: 'pf-desc', role: 'status' }, es.length ? es.length + (es.length === 1 ? ' item' : ' items') + ', about ' + nowKB(total) + ' in this browser. Nothing here is sent anywhere; tasks and memory live on the Cully server.' : 'Nothing is stored in this browser yet.'),
        es.length ? h('table', { class: 'pf-table' }, h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, 'What'), h('th', { scope: 'col' }, 'Key'), h('th', { scope: 'col', class: 'num' }, 'Size'))),
          h('tbody', {}, ...es.map((e) => { const m = STORE_NAMES.find(([re]) => re.test(e.k)); return h('tr', {}, h('td', {}, m ? m[1] : 'Other'), h('td', {}, h('code', {}, e.k.replace(/^(cully-draft-|cully-prompt-history:).*/, '$1...'))), h('td', { class: 'num' }, nowKB(e.bytes))); }))) : null);
    };
    drawList();
    const clearBtn = (kind, label, what) => h('button', { type: 'button', class: 'btn ghost small', onclick: () => {
      const n = storageList().filter((e) => { const m = STORE_NAMES.find(([re]) => re.test(e.k)); return m && m[2] === kind; }).length;
      if (!n) { toast('There are no ' + what + ' stored in this browser.'); return; }
      if (kit().confirmDialog) kit().confirmDialog({ title: 'Clear ' + what + '?', body: ['This removes ' + n + (n === 1 ? ' item' : ' items') + ' of ' + what + ' from this browser. It cannot be undone, and your tasks are not touched.'], confirmLabel: 'Clear ' + what, onConfirm: async () => { clearKind(kind); drawList(); toast('Cleared ' + what + '.'); } });
    } }, icon('x'), label);
    const file = h('input', { type: 'file', accept: 'application/json,.json', class: 'visually-hidden', id: 'pf-import', 'aria-label': 'Import preferences from a JSON file', onchange: async (e) => {
      const f = e.target.files && e.target.files[0]; e.target.value = ''; if (!f) return;
      if (f.size > 100000) { toast('That file is too large to be a preferences export.', true); return; }
      const r = importJSON(await f.text());
      if (!r.ok) { toast(r.why, true); return; }
      toast('Imported ' + r.n + (r.n === 1 ? ' setting' : ' settings') + (r.skipped ? ', skipped ' + r.skipped + ' that did not fit' : '') + '.'); refreshRows(); drawList();
    } });
    return h('div', { class: 'pf-static' },
      h('div', { class: 'pf-row pf-block' }, h('div', { class: 'pf-text' }, h('div', { class: 'pf-name' }, 'Export and import'), h('p', { class: 'pf-desc' }, 'Save your preferences and shortcuts as a JSON file, or load one from another computer. Tasks, drafts and memory are not included.')),
        h('div', { class: 'pf-ctl pf-btns' }, h('button', { type: 'button', class: 'btn ghost small', onclick: () => {
          const a = h('a', { href: URL.createObjectURL(new Blob([exportJSON()], { type: 'application/json' })), download: 'cully-preferences.json' }); document.body.append(a); a.click(); setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 0); toast('Preferences exported.');
        } }, icon('copy'), 'Export'), h('button', { type: 'button', class: 'btn ghost small', onclick: () => file.click() }, icon('plus'), 'Import'), file)),
      h('div', { class: 'pf-row pf-block' }, h('div', { class: 'pf-text' }, h('div', { class: 'pf-name' }, 'Clear local data'), h('p', { class: 'pf-desc' }, 'Remove what this browser keeps for convenience. Each asks first.')),
        h('div', { class: 'pf-ctl pf-btns' }, clearBtn('drafts', 'Drafts', 'task drafts'), clearBtn('history', 'History', 'prompt history'), clearBtn('templates', 'Templates', 'task templates'))),
      h('div', { class: 'pf-row pf-block' }, h('div', { class: 'pf-text' }, h('div', { class: 'pf-name' }, 'Reset everything'), h('p', { class: 'pf-desc' }, 'Put every preference and shortcut back to its default.')),
        h('div', { class: 'pf-ctl pf-btns' }, h('button', { type: 'button', class: 'btn ghost small', onclick: () => {
          if (kit().confirmDialog) kit().confirmDialog({ title: 'Reset all preferences?', body: ['Every setting on this page and every shortcut returns to its default.'], confirmLabel: 'Reset all', danger: false, onConfirm: async () => { resetAll(); refreshRows(); drawList(); toast('All preferences reset.'); } });
        } }, icon('refresh'), 'Reset all'))),
      h('div', { class: 'pf-stored' }, h('div', { class: 'pf-name' }, 'Stored on this device'), list));
  }

  function notifySection() {
    const present = !!document.getElementById('notifybtn');
    return h('div', { class: 'pf-static' }, h('div', { class: 'pf-row pf-block' }, h('div', { class: 'pf-text' }, h('div', { class: 'pf-name' }, 'Notification settings'),
      h('p', { class: 'pf-desc' }, window.CullyInbox ? 'Desktop alerts, the soft sound, Do Not Disturb and a test button are on the inbox settings page. The bell menu at the top right has the recent history.' : present ? 'Sounds, desktop alerts and history live in the bell menu at the top right.' : 'Notification settings will appear here.')),
      h('div', { class: 'pf-ctl pf-btns' }, present ? h('button', { type: 'button', class: 'btn ghost small', onclick: () => { const b = document.getElementById('notifybtn'); if (b) { b.scrollIntoView({ block: 'nearest' }); b.click(); } } }, icon('eye'), 'Open the bell menu') : null,
        window.CullyInbox ? h('a', { class: 'btn small', href: '#/inbox/settings' }, icon('bell'), 'Notification settings') : null,
        window.CullyInbox ? h('a', { class: 'btn ghost small', href: '#/inbox' }, 'Open the inbox') : null)));
  }

  function harnessSetting() {
    const { api, toast } = kit();
    const select = h('select', { class: 'pf-select', 'aria-label': 'Default harness', disabled: true });
    const status = h('p', { class: 'pf-desc', role: 'status' }, 'Loading the current harness…');
    const el = h('div', { class: 'pf-row', 'data-id': 'serverHarness' },
      h('div', { class: 'pf-text' }, h('div', { class: 'pf-name' }, 'Default harness'),
        h('p', { class: 'pf-desc' }, 'Used for new tasks, background agents, advisors, research and self-improvement. A task can choose its own harness. Running work keeps its harness; eval judges keep their separate setting.'), status), select);
    let current = '';
    const show = (cfg) => {
      current = cfg.harness || ''; select.value = current;
      el.classList.toggle('modified', !!current);
      const names = { claude: 'Claude Code', codex: 'Codex', cursor: 'Cursor' };
      status.textContent = 'Currently using ' + (names[cfg.effective] || cfg.effective) + (current ? ' as the global default.' : ' (automatic selection).');
    };
    const load = async () => {
      try {
        const [cfg, list] = await Promise.all([api('/api/harness/default'), api('/api/harness/available')]);
        select.replaceChildren(h('option', { value: '' }, 'Auto'), ...list.map((x) => h('option', { value: x.id, disabled: !x.installed }, x.name + (x.installed ? ' — installed' : ' — not installed'))));
        show(cfg); select.disabled = false;
      } catch (e) { status.textContent = 'Could not read the default harness: ' + e.message; }
    };
    select.onchange = async () => {
      select.disabled = true;
      try {
        const cfg = await api('/api/harness/default', { method: 'POST', body: JSON.stringify({ harness: select.value }) });
        show(cfg); if (toast) toast('Default harness saved for new tasks and background work.');
        document.dispatchEvent(new CustomEvent('cully-harness-default', { detail: cfg }));
      } catch (e) { select.value = current; status.textContent = e.message; if (toast) toast(e.message, true); }
      finally { select.disabled = false; }
    };
    load(); return el;
  }

  const SLUG = { Appearance: 'appearance', Behaviour: 'behaviour', Shortcuts: 'shortcuts', Notifications: 'notifications', Data: 'data' };

  function render(box) {
    pageBox = box; rows.length = 0; box.classList.add('pf-root');
    const search = h('input', { type: 'search', class: 'pf-search', id: 'pf-search', placeholder: 'Search settings', 'aria-label': 'Search settings', autocomplete: 'off', spellcheck: 'false', value: ui.q,
      oninput: (e) => { ui.q = e.target.value; applyFilter(); } });
    const changedCb = h('input', { type: 'checkbox', id: 'pf-changed', checked: ui.changed ? true : null, onchange: (e) => { ui.changed = e.target.checked; applyFilter(); } });
    const secs = GROUPS.map(([g, sub]) => {
      const body = [];
      if (g === 'Appearance' || g === 'Behaviour') for (const s of SETTINGS.filter((x) => x.group === g)) { const el = settingRow(s); rows.push({ el, text: (s.label + ' ' + s.desc + ' ' + g + ' ' + (s.kw || '')).toLowerCase() }); body.push(el); }
      if (g === 'Behaviour') { const el = harnessSetting(); rows.push({ el, text: 'default harness coding tool claude codex cursor background ai agents tasks server' }); body.unshift(el); }
      if (g === 'Shortcuts') {
        body.push(h('p', { class: 'pf-desc pf-intro' }, 'Choose a key, then press the new one. Two shortcuts cannot share a key; the permission answers (y and n) and Ctrl+K stay fixed.'));
        for (const sc of SHORTCUTS) { const el = shortcutRow(sc); rows.push({ el, text: ('shortcut keyboard ' + sc.label + ' ' + sc.group + ' ' + (sc.show || sc.key || '')).toLowerCase() }); body.push(el); }
        body.push(h('div', { class: 'pf-foot' }, h('button', { type: 'button', class: 'btn ghost small', onclick: () => { resetKeys(); refreshRows(); } }, icon('refresh'), 'Reset all shortcuts')));
      }
      if (g === 'Notifications') body.push(notifySection());
      if (g === 'Data') body.push(dataSection());
      if (g === 'Notifications' || g === 'Data') for (const el of body.flatMap((b) => [...b.querySelectorAll('.pf-block, .pf-stored')])) rows.push({ el, text: (g + ' ' + el.textContent).toLowerCase() });
      return h('section', { class: 'pf-sec', id: 'pf-sec-' + SLUG[g], 'data-sec': SLUG[g], 'aria-labelledby': 'pf-h-' + SLUG[g] }, h('h3', { id: 'pf-h-' + SLUG[g], tabindex: '-1' }, g, h('small', {}, sub)), ...body);
    });
    const nav = h('nav', { class: 'pf-nav', 'aria-label': 'Preferences sections' }, ...GROUPS.map(([g]) => h('a', { href: '#/preferences/' + SLUG[g], onclick: (e) => { e.preventDefault(); jump(SLUG[g]); } }, g)),
      h('a', { href: '#/preferences', class: 'pf-about', onclick: (e) => { e.preventDefault(); showAbout(); } }, icon('spark'), 'About Cully'));
    box.replaceChildren(h('p', { class: 'faint small' }, 'Appearance and shortcuts are saved in this browser. The default harness is saved on the Cully server.'),
      h('div', { class: 'pf-wrap' }, nav, h('div', { class: 'pf-main' },
        h('div', { class: 'pf-bar' }, h('label', { class: 'visually-hidden', for: 'pf-search' }, 'Search settings'), search, h('label', { class: 'pf-chk', for: 'pf-changed' }, changedCb, ' Changed only'), h('span', { class: 'visually-hidden pf-count', role: 'status', 'aria-live': 'polite' })),
        ...secs,
        h('div', { class: 'pf-none', hidden: true }, window.CullyArt ? window.CullyArt.svg('search') : null, h('p', { class: 'pf-none-msg' }, 'No setting matches. Try a shorter word, or clear the search.')))));
    loadDynamic().then(() => { if (pageBox === box) for (const r of rows) if (r.el.redraw) r.el.redraw(); });
    applyFilter();
    const target = (location.hash.split('/')[2] || '');
    if (SLUG_VALUES.includes(target)) setTimeout(() => jump(target, true), 0);
  }
  const SLUG_VALUES = Object.values(SLUG);
  function jump(slug, quiet) {
    const hd = document.getElementById('pf-h-' + slug); if (!hd) return;
    hd.scrollIntoView({ block: 'start', behavior: 'auto' });
    if (!quiet) hd.focus({ preventScroll: true });
  }

  // ---------------------------------------------------------------- About Cully and diagnostics
  function shorten(text, user) {
    let t = String(text == null ? '' : text);
    t = t.replace(/\/(?:home|Users|tarana\/homes)\/[^/\s"']+/g, '~').replace(/[A-Za-z]:\\Users\\[^\\\s"']+/g, '~');
    if (user && user.length > 2) t = t.split(user).join('<user>');
    return t;
  }
  async function diagnostics() {
    const api = kit().api; let info = {}, hs = [];
    try { info = await api('/api/info'); } catch (_) { /* server away */ }
    try { hs = await api('/api/harness/available'); } catch (_) { /* older server */ }
    const b = info.build || {};
    const nav = window.navigator;
    const prefs = {}; for (const s of SETTINGS) if (!isDefault(s.id)) prefs[s.id] = s.id === 'defaultFolder' ? '[set]' : get(s.id);
    const lines = [
      'Cully diagnostics (redacted: no tokens, prompts or user names)',
      'Cully: ' + (b.version || 'unknown') + (b.commit ? ' (' + b.commit + ')' : ''),
      'Built with: ' + (b.go || 'unknown') + ' for ' + (b.os || '?') + '/' + (b.arch || '?'),
      'Sign-in mode: ' + ((info.auth && info.auth.mode) || 'unknown'),
      'Memory server override: ' + (info.memoryOverride ? 'yes' : 'no'),
      'Folders known: ' + ((info.repos || []).length),
      'Coding tools: ' + (hs.length ? hs.map((x) => x.name + (x.installed ? ' ' + (x.version || 'installed') : ' not installed')).join('; ') : 'unknown'),
      'Browser: ' + shorten(nav.userAgent, info.user),
      'Platform: ' + (nav.platform || 'unknown') + ', language ' + (nav.language || '?'),
      'Window: ' + window.innerWidth + 'x' + window.innerHeight + ' at ' + (window.devicePixelRatio || 1) + 'x',
      'System: ' + (window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light') + ', ' + (window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches ? 'reduced motion' : 'motion allowed'),
      'Preferences changed from default: ' + (Object.keys(prefs).length ? JSON.stringify(prefs) : 'none'),
      'Shortcuts changed: ' + (SHORTCUTS.filter((x) => keyChanged(x.id)).map((x) => x.id + '=' + keyOf(x.id)).join(', ') || 'none'),
      'Page: ' + location.pathname + location.hash.replace(/\?.*$/, ''),
    ];
    return shorten(lines.join('\n'), info.user);
  }
  let aboutOpen = null;
  async function showAbout() {
    const api = kit().api, toast = kit().toast || (() => {});
    if (aboutOpen) { aboutOpen.remove(); aboutOpen = null; }
    const opener = document.activeElement;
    let info = {}; try { info = await api('/api/info'); } catch (_) { /* server away */ }
    const b = info.build || {};
    const close = () => { if (aboutOpen) { aboutOpen.remove(); aboutOpen = null; document.removeEventListener('keydown', onKey, true); if (opener && opener.focus && document.contains(opener)) opener.focus(); } };
    const onKey = (e) => { if (e.key === 'Escape' && !document.querySelector('.cmdk-bg')) { e.preventDefault(); e.stopPropagation(); close(); } }; // the palette opened over this dialog takes its own Escape first
    const dl = h('dl', { class: 'pf-about-dl' }, h('dt', {}, 'Version'), h('dd', {}, b.version || 'unknown'),
      b.commit ? [h('dt', {}, 'Commit'), h('dd', {}, h('code', {}, b.commit))] : null, b.built ? [h('dt', {}, 'Built'), h('dd', {}, String(b.built).slice(0, 10))] : null,
      h('dt', {}, 'Platform'), h('dd', {}, (b.os || '?') + ' ' + (b.arch || '') + (b.go ? ', ' + b.go : '')));
    const copy = h('button', { type: 'button', class: 'btn', onclick: async () => {
      const text = await diagnostics();
      try { await navigator.clipboard.writeText(text); copy.replaceChildren(icon('check'), 'Copied'); toast('Diagnostics copied. Tokens, prompts and user names are left out.'); }
      catch (_) { const ta = h('textarea', { class: 'pf-diag', readonly: true, 'aria-label': 'Diagnostics' }, text); copy.after(ta); ta.select(); toast('Copy is blocked here: select the text and copy it by hand.', true); }
    } }, icon('copy'), 'Copy diagnostics');
    const modal = h('div', { class: 'modal pf-about-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'pf-about-h' },
      h('header', {}, h('h2', { id: 'pf-about-h' }, 'About Cully'), h('button', { type: 'button', class: 'iconbtn sp', 'aria-label': 'Close', title: 'Close', onclick: close }, icon('x'))),
      h('div', { class: 'mbody' }, dl,
        h('p', { class: 'pf-desc' }, 'Cully remembers your coding sessions and runs coding agents on your own machine. This page talks only to the Cully server you opened it from.'),
        h('ul', { class: 'pf-links' }, h('li', {}, 'Getting started: ', h('code', {}, 'docs/getting-started-ui.md'), ' in the Cully repository'),
          h('li', {}, h('button', { type: 'button', class: 'linkbtn', onclick: () => { close(); document.dispatchEvent(new Event('cully-help')); } }, 'Keyboard shortcuts and words used here')),
          h('li', {}, h('button', { type: 'button', class: 'linkbtn', onclick: () => { close(); document.dispatchEvent(new Event('cully-tour')); } }, 'Show me around (a short tour)'))),
        h('p', { class: 'pf-desc' }, 'Copy diagnostics makes a short text block for a bug report: versions, coding tools found, system and browser, and the settings you changed. It never includes tokens or prompts, and home folders are shortened to ~.'),
        h('div', { class: 'row' }, copy, h('button', { type: 'button', class: 'btn ghost', onclick: close }, 'Close'))));
    const bg = h('div', { class: 'modal-bg', onclick: (e) => { if (e.target === bg) close(); } }, modal);
    aboutOpen = bg; document.addEventListener('keydown', onKey, true);
    const mr = document.getElementById('modal-root') || document.body; mr.append(bg); copy.focus();
  }

  // ---------------------------------------------------------------- hooks for the rest of the page
  let seeded = false;
  // the first visit to Home in a page load: the browser defaults for a new task (recipe and folder). After that your own choice stands.
  function seedOpts(S) {
    if (seeded || !S || !S.opts) return; seeded = true;
    const m = get('defaultMode'), f = get('defaultFolder');
    if (m === 'plan') S.opts.mode = 'plan'; else if (m && m !== 'edit') { S.opts.mode = 'edit'; S.opts.recipe = m; }
    if (f && S.info && (S.info.repos || []).includes(f)) S.opts.repo = f;
  }
  const go = (hash) => () => { location.hash = hash; };
  function paletteItems() {
    return [
      { group: 'Go to', label: 'Preferences', kw: 'settings appearance accent text size motion behaviour', key: 'g ' + keyOf('go-prefs'), run: go('#/preferences') },
      { group: 'Go to', label: 'Preferences: Keyboard shortcuts', kw: 'rebind keys customise', run: go('#/preferences/shortcuts') },
      { group: 'Go to', label: 'Preferences: Data stored on this device', kw: 'export import clear drafts history templates', run: go('#/preferences/data') },
      { group: 'Actions', label: 'About Cully', kw: 'version build diagnostics', run: () => setTimeout(showAbout, 0) },
      { group: 'Actions', label: 'Copy diagnostics', kw: 'bug report redacted', run: async () => { try { await navigator.clipboard.writeText(await diagnostics()); if (kit().toast) kit().toast('Diagnostics copied. Tokens, prompts and user names are left out.'); } catch (_) { if (kit().toast) kit().toast('Copy is blocked here. Open About Cully instead.', true); } } },
      { group: 'Actions', label: 'Show the getting started checklist', kw: 'onboarding first run help', run: () => setTimeout(() => document.dispatchEvent(new Event('cully-checklist-show')), 0) },
      { group: 'Actions', label: 'Show me around', kw: 'tour onboarding guide', run: () => setTimeout(() => document.dispatchEvent(new Event('cully-tour')), 0) },
    ];
  }
  const reduced = () => root.getAttribute('data-motion') === 'reduce' || (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);

  window.CullyPrefs = { get, set, reset, resetAll, isDefault, settings: SETTINGS, render, chords, keyOf, setKey, singleKeys, helpGroups, shortcuts: SHORTCUTS, seedOpts, paletteItems, showAbout, diagnostics, reduced, shorten, home, exportJSON, importJSON, storageList };
})();
