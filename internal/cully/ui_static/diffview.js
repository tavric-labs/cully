(() => {
  'use strict';
  // The Changes tab: a review of what the agent changed. A summary of what to look at first, a file list or tree with
  // Viewed boxes, a unified or split diff with syntax colours and changed-word marks, line comments that go to the agent
  // and show as pending until it answers, and a keyboard flow. It stays light at any size: one closed row per file, a
  // file's lines are built when it is opened and in pages. app.js parses the diff text and passes helpers in window.CullyKit;
  // reviewcore.js holds the parts that need no DOM.
  const PAGE = 300;
  const BADGE = { new: 1, deleted: 1, renamed: 1, binary: 1 };
  const LETTER = { new: 'A', deleted: 'D', renamed: 'R', binary: 'B', '': 'M' };
  const WORD = { new: 'added', deleted: 'deleted', renamed: 'renamed', binary: 'binary', '': 'modified' };
  const COMMIT_ASK = 'Commit your work with a clear message. Do not push.';

  const store = {
    get(k, d) { try { const v = localStorage.getItem(k); return v == null ? d : JSON.parse(v); } catch (_) { return d; } },
    set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (_) { /* storage blocked */ } },
  };
  const hash = (s) => { let x = 5381; for (let i = 0; i < s.length; i++) x = ((x << 5) + x + s.charCodeAt(i)) | 0; return (x >>> 0).toString(36); };
  const keysOff = () => { try { return localStorage.getItem('cully-keys') === 'off'; } catch (_) { return false; } };
  const typing = (t) => !!t && ((/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) && t.type !== 'checkbox') || t.isContentEditable);
  async function copyText(text, what, toast) {
    try { await navigator.clipboard.writeText(text); toast('Copied ' + what); } catch (_) {
      const ta = document.createElement('textarea'); ta.value = text; ta.setAttribute('readonly', ''); ta.className = 'rv-offscreen';
      document.body.append(ta); ta.select();
      let ok = false; try { ok = document.execCommand('copy'); } catch (_) { /* blocked */ }
      ta.remove(); toast(ok ? 'Copied ' + what : 'Copy is blocked here; select and copy manually', !ok);
    }
  }

  function nodes(d, notes, drawBar, ctx) {
    const { h, toast, api, icon } = window.CullyKit;
    const R = window.CullyReview;
    ctx = ctx || {};
    const agent = ctx.agent || {};
    const tid = agent.id || '';
    const busy = () => (ctx.busy ? !!ctx.busy() : false);
    const out = [];
    const add = d.files.reduce((n, x) => n + x.add, 0);
    const del = d.files.reduce((n, x) => n + x.del, 0);
    const rows = []; // one details element per file, same order as d.files
    const large = new Map();
    for (const n of d.notes) { const m = /^(.+): (\d+) bytes, too large to show$/.exec(n); if (m) large.set(m[1], Number(m[2])); }
    const kb = (b) => (b >= 1048576 ? (b / 1048576).toFixed(1) + ' MB' : Math.round(b / 1024) + ' KB');
    const sum = R.summaryOf(d);
    const risk = new Map(sum.risks.map((r) => [r.name, r]));
    const plural = (n, w) => n + ' ' + w + (n === 1 ? '' : 's');
    let ready = false;
    // what is open, the filter and the scroll position survive the panel being redrawn when the agent does something
    const memAll = (window.CullyDiff && window.CullyDiff.mem) || {};
    const mem = memAll[tid] || (memAll[tid] = { open: {}, q: '' });
    const sb = document.getElementById('sidebody'); const keepTop = sb ? sb.scrollTop : 0;

    // ---- remembered choices and per-task state ----
    let split = store.get('cully-diff-mode', 'unified') === 'split';
    const viewKey = 'cully-viewed:' + tid; const sentKey = 'cully-rsent:' + tid;
    const sigOf = (f) => f.add + '/' + f.del + '/' + hash(f.lines.join('\n')); // a file that changes again is no longer viewed
    const viewedMap = store.get(viewKey, {}) || {};
    d.files.forEach((f) => { f.sig = sigOf(f); f.models = null; });
    const isViewed = (f) => viewedMap[f.name] === f.sig;
    let sent = (store.get(sentKey, []) || []).filter((c) => Date.now() - c.at < 6 * 3600e3).slice(-30);
    for (const c of sent) { if (!c.done) { if (busy()) c.seen = true; else if (c.seen || Date.now() - c.at > 90e3) c.done = true; } }
    store.set(sentKey, sent);
    const modelOf = (f) => f.models || (f.models = R.model(f.lines));

    // ---- line comments: drafts (in notes) and sent ones sit under the line they are about ----
    const root = h('div', { class: 'rv', role: 'region', 'aria-label': 'Review of the changes' });
    const rkOf = (file, side, ln) => file + '\n' + side + ':' + ln;
    const commentNode = (c, kind) => {
      const where = c.file.split('/').pop() + ':' + (c.from === c.to ? c.from : c.from + '-' + c.to);
      const state = kind === 'draft' ? 'Not sent yet. It goes to the agent when you send your review.' : c.done ? 'The agent has finished a turn since this was sent. Its reply is in the chat.' : 'Sent. Waiting for the agent to reply.';
      const tag = kind === 'draft' ? 'Draft' : c.done ? 'Answered' : 'Pending';
      return h('div', { class: 'rcomment ' + (kind === 'draft' ? 'draft' : c.done ? 'answered' : 'pending'), role: 'group', 'aria-label': tag + ' comment on ' + where },
        h('div', { class: 'rc-head' }, h('span', { class: 'rc-tag' }, tag), h('span', { class: 'mono-s' }, where), h('span', { class: 'faint small' }, state),
          h('button', { type: 'button', class: 'btn ghost small', 'aria-label': (kind === 'draft' ? 'Remove' : 'Dismiss') + ' the comment on ' + where, onclick: () => { if (kind === 'draft') notes.splice(notes.indexOf(c), 1); else { sent = sent.filter((x) => x !== c); store.set(sentKey, sent); } place(); barDraw(); } }, kind === 'draft' ? 'Remove' : 'Dismiss')),
        h('p', { class: 'rc-text' }, c.text));
    };
    // comments whose line is not on screen (the file is closed, or the file changed since) are listed at the top of the panel
    const lostBox = h('div', { class: 'rv-lost', hidden: true });
    function place() {
      if (!ready) return;
      for (const n of root.querySelectorAll('.rcomment.inline')) n.remove();
      const where = new Map();
      for (const el of root.querySelectorAll('[data-rk]')) where.set(el.dataset.rk, el);
      const lost = [];
      const put = (c, kind) => {
        const el = where.get(rkOf(c.file, c.side, c.to));
        if (!el) { lost.push(commentNode(c, kind)); return; }
        const n = commentNode(c, kind); n.classList.add('inline');
        (el.closest('.dl, .sp') || el).after(n);
      };
      for (const c of notes) put(c, 'draft');
      for (const c of sent) put(c, 'sent');
      lostBox.hidden = !lost.length;
      lostBox.replaceChildren(...lost);
    }

    const send = async (text) => {
      const body = { text };
      if (busy()) body.mode = 'followup'; // never steer in the middle of an edit with a review: it waits for the turn to end
      try { await api('/api/agents/' + tid + '/message', { method: 'POST', body: JSON.stringify(body) }); return true; } catch (x) { toast(x.message, true); return false; }
    };
    async function sendReview(items) {
      if (!items.length) return;
      const wasBusy = busy();
      if (!(await send(R.commentMessage(items)))) return;
      const at = Date.now();
      for (const c of items) { sent.push({ file: c.file, side: c.side, from: c.from, to: c.to, text: c.text, at, seen: wasBusy, done: false }); const i = notes.indexOf(c); if (i >= 0) notes.splice(i, 1); }
      sent = sent.slice(-30); store.set(sentKey, sent);
      toast(plural(items.length, 'comment') + ' sent to ' + (agent.title || 'the task') + (wasBusy ? '. It reads them after its current turn.' : ''));
      place(); barDraw();
    }

    let anchor = null; // the last gutter click: { f, side, ln }
    const clearSel = () => { for (const e of root.querySelectorAll('.rsel')) e.classList.remove('rsel'); };
    const openComposer = (f, side, from, to, lastEl) => {
      for (const c of root.querySelectorAll('.rcomposer')) c.remove();
      const lnOf = (r) => (side === 'new' ? r.n : r.o);
      const snippet = modelOf(f).rows.filter((r) => lnOf(r) != null && lnOf(r) >= from && lnOf(r) <= to && (side === 'new' ? r.k !== 'del' : r.k !== 'add')).map((r) => r.t).join('\n');
      const ta = h('textarea', { 'aria-label': 'Comment for the agent', placeholder: 'What should change here, or what do you want to know?', rows: 3 });
      const where = f.name + ':' + (from === to ? from : from + '-' + to);
      const item = () => ({ file: f.name, side, from, to, snippet, text: ta.value.trim() });
      const close = () => { box.remove(); clearSel(); if (lastEl && lastEl.isConnected) lastEl.focus({ preventScroll: true }); };
      const now = h('button', { type: 'button', class: 'btn small', onclick: async () => { if (!ta.value.trim()) { ta.focus(); return; } const it = item(); box.remove(); clearSel(); const back = () => { if (lastEl && lastEl.isConnected) lastEl.focus({ preventScroll: true }); }; back(); await sendReview([it]); back(); } }, busy() ? 'Ask after this turn' : 'Ask the agent');
      const batch = h('button', { type: 'button', class: 'btn ghost small', onclick: () => { if (!ta.value.trim()) { ta.focus(); return; } notes.push(item()); box.remove(); clearSel(); place(); barDraw(); if (lastEl && lastEl.isConnected) lastEl.focus({ preventScroll: true }); } }, 'Add to my review');
      const box = h('div', { class: 'rcomposer inline', role: 'group', 'aria-label': 'Comment on ' + where },
        h('div', { class: 'rc-head' }, h('b', {}, 'Ask the agent about ' + where), h('span', { class: 'faint small' }, busy() ? 'The agent is working: this is sent as a follow-up after its turn.' : 'The agent is idle: sending starts a new turn.')),
        h('pre', { class: 'rc-snip' }, snippet.length > 240 ? snippet.slice(0, 240) + '\n...' : snippet || '(no code on these lines)'), ta,
        h('div', { class: 'row' }, now, batch, h('button', { type: 'button', class: 'btn ghost small', onclick: close }, 'Cancel'), h('span', { class: 'faint small' }, 'Ctrl+Enter sends. Esc cancels.')));
      ta.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); now.click(); } });
      (lastEl.closest('.dl, .sp') || lastEl).after(box); ta.focus();
    };
    const gutter = (f, side, ln, el) => h('button', {
      type: 'button', class: 'gt', tabindex: '-1', 'aria-label': 'Comment on ' + (side === 'old' ? 'removed ' : '') + 'line ' + ln + ' of ' + f.name, title: 'Ask the agent about this line (Shift+click to extend to a range)',
      onclick: (e) => {
        let from = ln; let to = ln;
        if (e.shiftKey && anchor && anchor.f === f && anchor.side === side) { from = Math.min(anchor.ln, ln); to = Math.max(anchor.ln, ln); } else anchor = { f, side, ln };
        clearSel();
        for (const x of root.querySelectorAll('[data-rk]')) { const m = /^(.*)\n(old|new):(\d+)$/.exec(x.dataset.rk); if (m && m[1] === f.name && m[2] === side && +m[3] >= from && +m[3] <= to) x.classList.add('rsel'); }
        openComposer(f, side, from, to, el());
      },
    }, '+');

    // ---- the code of one line: syntax colours and the changed words ----
    const codeNode = (lang, text, wd) => {
      const span = h('span', { class: 'code' });
      let pos = 0;
      for (const [c, t] of R.tokenize(lang, text)) {
        const end = pos + t.length;
        const lo = wd ? Math.max(pos, wd[0]) : 0; const hi = wd ? Math.min(end, wd[1]) : 0;
        const pieces = hi > lo ? [[t.slice(0, lo - pos), 0], [t.slice(lo - pos, hi - pos), 1], [t.slice(hi - pos), 0]] : [[t, 0]];
        for (const [tt, w] of pieces) if (tt) span.append(c || w ? h('span', { class: ((c ? 'tk ' + c : '') + (w ? ' wd' : '')).trim() }, tt) : document.createTextNode(tt));
        pos = end;
      }
      if (!text) span.append(' ');
      return span;
    };
    const sign = (r) => h('span', { class: 'sg' }, r.k === 'add' ? '+' : r.k === 'del' ? '-' : ' ');
    const unifiedRow = (f, lang, r) => {
      if (r.k === 'hunk') return h('div', { class: 'dl hunk', tabindex: '-1' }, r.t);
      if (r.k === 'note') return h('div', { class: 'dl dnote' }, r.t);
      const side = r.k === 'del' ? 'old' : 'new'; const ln = side === 'old' ? r.o : r.n;
      const row = h('div', { class: 'dl ' + r.k, tabindex: '-1', 'data-rk': rkOf(f.name, side, ln) },
        h('span', { class: 'ln', 'aria-hidden': 'true' }, r.o == null ? '' : r.o), h('span', { class: 'ln', 'aria-hidden': 'true' }, r.n == null ? '' : r.n),
        gutter(f, side, ln, () => row.querySelector('.gt')), sign(r), codeNode(lang, r.t, r.wd));
      return row;
    };
    const splitRow = (f, lang, u) => {
      if (u.u) return unifiedRow(f, lang, u.u);
      const half = (r, left) => {
        if (!r) return h('div', { class: 'half blank' });
        const side = r.k === 'del' ? 'old' : 'new'; const ln = side === 'old' ? r.o : r.n;
        const ctxLeft = r.k === 'ctx' && left; // an unchanged line is commented on from its right half only
        const el = h('div', { class: 'half ' + r.k, 'data-rk': ctxLeft ? null : rkOf(f.name, side, ln) },
          h('span', { class: 'ln', 'aria-hidden': 'true' }, left ? r.o : r.n), ctxLeft ? h('span', { class: 'gt-pad' }) : gutter(f, side, ln, () => el.querySelector('.gt')),
          sign(r), codeNode(lang, r.t, r.wd));
        return el;
      };
      return h('div', { class: 'sp', tabindex: '-1' }, half(u.l, true), half(u.r, false));
    };
    const fileDiff = (f) => 'diff --git a/' + (f.from || f.name) + ' b/' + f.name + '\n' + f.lines.join('\n') + '\n';

    // ---- one file's body, built when it is opened and in pages ----
    const fill = (f, box) => {
      if (box.dataset.built) return;
      box.dataset.built = '1';
      const lang = R.langOf(f.name);
      const body = h('div', { class: 'rows' + (split ? ' split' : '') });
      const link = (scheme, label) => { const u = f.status === 'deleted' ? '' : R.editorUrl(scheme, agent.worktree, f.name, 0); if (!u) return null; const a = h('a', { class: 'btn ghost small', rel: 'noopener', 'aria-label': 'Open in ' + label, title: 'Open this file in ' + label + ' (the task folder)' }, label); a.setAttribute('href', u); return a; };
      box.append(h('div', { class: 'fhead' },
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => copyText(f.name, 'the path', toast) }, 'Copy path'),
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => copyText(fileDiff(f), 'this file\'s diff', toast) }, 'Copy diff'),
        link('vscode', 'VS Code'), link('cursor', 'Cursor')));
      if (f.from) box.append(h('div', { class: 'dl binnote' }, 'Renamed from ' + f.from + (f.sim ? ' (' + f.sim + ' similar)' : '')));
      if (f.binary) box.append(h('div', { class: 'dl binnote' }, 'Binary file: its contents are not shown.'));
      const m = f.binary ? { rows: [], hunks: [] } : modelOf(f);
      if (!f.binary && !m.rows.length && !(f.status === 'renamed' && !f.add && !f.del)) box.append(h('div', { class: 'dl binnote' }, 'No line changes.'));
      const us = R.units(m.rows, split);
      let at = 0;
      const more = h('button', { type: 'button', class: 'btn ghost small diffmore' });
      const page = () => {
        const next = us.slice(at, at + PAGE);
        at += next.length;
        body.append(...next.map((u) => (split ? splitRow(f, lang, u) : unifiedRow(f, lang, u.u))));
        const left = us.length - at;
        more.hidden = left <= 0;
        more.textContent = 'Show ' + Math.min(PAGE, left) + ' more lines (' + left + ' left)';
        place();
      };
      box.append(body, more);
      page();
      more.addEventListener('click', page);
      box._more = more; box._page = page;
    };
    const rebuild = (i) => { const det = rows[i]; const box = det.querySelector('.filebody'); box.replaceChildren(); delete box.dataset.built; if (det.open) fill(d.files[i], box); };

    // ---- the file rows ----
    const tree = h('div', { class: 'rtree', role: 'tree', 'aria-label': 'Changed files' });
    const treeItems = [];
    const bar = h('div', { class: 'diffbar' });
    const progress = h('progress', { class: 'rprog', max: String(d.files.length || 1), value: '0', 'aria-label': 'Files viewed' });
    const progressTxt = h('span', { class: 'rprogtxt', role: 'status', 'aria-live': 'polite' });
    const syncViewed = () => {
      const n = d.files.filter(isViewed).length;
      progress.value = n; progressTxt.textContent = n + ' of ' + d.files.length + ' viewed';
      progressTxt.classList.toggle('all', n === d.files.length && n > 0);
    };
    const markViewed = (i, on) => {
      const f = d.files[i]; const det = rows[i];
      if (on) viewedMap[f.name] = f.sig; else delete viewedMap[f.name];
      store.set(viewKey, viewedMap);
      det.classList.toggle('viewed', on);
      const chk = det.querySelector('.vchk input'); if (chk) chk.checked = on;
      if (treeItems[i]) treeItems[i].classList.toggle('viewed', on);
      if (on && det.open) det.open = false; // collapse on viewed
      syncViewed();
    };
    const big = d.files.length > 12 || add + del > 1500;
    d.files.forEach((f, i) => {
      const base = f.name.split('/').pop(); const dir = f.name.slice(0, f.name.length - base.length);
      const rk = risk.get(f.name);
      const chk = h('input', { type: 'checkbox', checked: isViewed(f) ? true : null, 'aria-label': 'Viewed: ' + f.name });
      const label = h('label', { class: 'vchk', title: 'Mark as viewed: the file folds away, and opens again if it changes' }, chk, h('span', {}, 'Viewed'));
      label.addEventListener('click', (e) => e.stopPropagation());
      chk.addEventListener('change', () => markViewed(i, chk.checked));
      const sumEl = h('summary', {}, label,
        h('span', { class: 'nm', title: f.from ? f.from + ' to ' + f.name : f.name }, dir ? h('span', { class: 'dir' }, dir) : null, base),
        rk ? h('span', { class: 'rbadge', title: rk.why }, 'Check') : null,
        BADGE[f.status] ? h('span', { class: 'fbadge ' + f.status }, f.status) : null,
        f.binary ? null : h('span', { class: 'plus' }, '+' + f.add),
        f.binary ? null : h('span', { class: 'minus' }, '−' + f.del));
      const box = h('div', { class: 'filebody' });
      const det = h('details', { class: 'file' + (isViewed(f) ? ' viewed' : ''), 'data-name': f.name.toLowerCase(), 'data-fi': String(i) }, sumEl, box);
      det.addEventListener('toggle', () => { mem.open[f.name] = det.open; if (det.open) fill(f, box); place(); });
      const startOpen = mem.open[f.name] != null ? mem.open[f.name] : (!big && i < 4) || (big && i === 0 && f.add + f.del < 300);
      if (!isViewed(f) && startOpen) { det.open = true; fill(f, box); }
      rows.push(det);
    });

    // ---- the tree (or flat list) of files ----
    const showTree = () => store.get('cully-diff-tree', d.files.length >= 5);
    const buildTree = () => {
      const rootNode = { dirs: new Map(), files: [] };
      d.files.forEach((f, i) => { const parts = f.name.split('/'); let n = rootNode; for (const p of parts.slice(0, -1)) { if (!n.dirs.has(p)) n.dirs.set(p, { dirs: new Map(), files: [] }); n = n.dirs.get(p); } n.files.push(i); });
      const fileBtn = (i) => {
        const f = d.files[i];
        const b = h('button', { type: 'button', class: 'tfile st-' + (f.status || 'mod') + (isViewed(f) ? ' viewed' : ''), role: 'treeitem', 'data-fi': String(i), title: f.name, onclick: () => goFile(i, true) },
          h('span', { class: 'tl', title: WORD[f.status || ''] }, LETTER[f.status || '']), h('span', { class: 'tn' }, f.name.split('/').pop()),
          risk.has(f.name) ? h('span', { class: 'rbadge', title: risk.get(f.name).why }, 'Check') : null,
          f.binary ? null : h('span', { class: 'plus' }, '+' + f.add), f.binary ? null : h('span', { class: 'minus' }, '−' + f.del),
          h('span', { class: 'tv' }, '✓'));
        treeItems[i] = b; return b;
      };
      const walk = (n, parent, name) => {
        let label = name; let cur = n; // a folder holding only one folder folds into one line: a/b/c
        while (name != null && cur.files.length === 0 && cur.dirs.size === 1) { const [k, v] = [...cur.dirs][0]; label += '/' + k; cur = v; }
        const holder = name == null ? parent : h('details', { class: 'tdir', open: true }, h('summary', {}, h('span', { class: 'dn' }, label)));
        if (name != null) parent.append(holder);
        for (const [k, v] of [...cur.dirs].sort((a, b) => a[0].localeCompare(b[0]))) walk(v, holder, k);
        for (const i of cur.files) holder.append(fileBtn(i));
      };
      walk(rootNode, tree, null);
    };
    buildTree();

    // ---- moving around ----
    const q = h('input', { type: 'search', class: 'difffilter', placeholder: 'Filter files', 'aria-label': 'Filter files', autocomplete: 'off' });
    q.hidden = d.files.length < 6;
    let cur = -1;
    const setCurrent = (i) => { cur = i; rows.forEach((r, x) => r.classList.toggle('cur', x === i)); treeItems.forEach((t, x) => { if (t) t.classList.toggle('cur', x === i); }); };
    const visible = () => rows.map((r, i) => i).filter((i) => !rows[i].hidden);
    function goFile(i, open) {
      const det = rows[i]; if (!det) return;
      if (det.hidden) { q.value = ''; applyFilter(); }
      if (open && !det.open) { det.open = true; fill(d.files[i], det.querySelector('.filebody')); }
      det.scrollIntoView({ block: 'start' });
      det.querySelector('summary').focus({ preventScroll: true });
      setCurrent(i);
    }
    const fileOfFocus = () => { const a = document.activeElement; const det = a && a.closest ? a.closest('details.file') : null; return det && root.contains(det) ? Number(det.dataset.fi) : -1; };
    const step = (dir, pick) => {
      const vis = visible(); if (!vis.length) return;
      const at = fileOfFocus(); const from = at >= 0 ? at : cur;
      const cand = dir > 0 ? vis.filter((i) => i > from) : vis.filter((i) => i < from).reverse();
      const hit = pick ? cand.find((i) => !isViewed(d.files[i])) : cand[0];
      if (hit == null) { toast(dir > 0 ? (pick ? 'No later file left to view' : 'That is the last file') : (pick ? 'No earlier file left to view' : 'That is the first file')); return; }
      goFile(hit, false);
    };
    let hunkAt = { i: -1, h: -1 };
    const hunkCount = (i) => (d.files[i].binary ? 0 : modelOf(d.files[i]).hunks.length);
    const hunkStep = (dir) => {
      const vis = visible(); if (!vis.length) return;
      const at = fileOfFocus(); let fi = at >= 0 ? at : hunkAt.i >= 0 ? hunkAt.i : vis[0];
      let hi = hunkAt.i === fi ? hunkAt.h + dir : dir > 0 ? 0 : hunkCount(fi) - 1;
      if (at >= 0 && hunkAt.i !== at && dir > 0) hi = 0;
      for (let guard = 0; guard < d.files.length + 2; guard++) {
        if (hi >= 0 && hi < hunkCount(fi)) break;
        const nxt = vis[vis.indexOf(fi) + dir];
        if (nxt == null) { toast(dir > 0 ? 'That is the last change' : 'That is the first change'); return; }
        fi = nxt; hi = dir > 0 ? 0 : hunkCount(fi) - 1;
      }
      if (!(hi >= 0 && hi < hunkCount(fi))) return;
      const det = rows[fi]; const box = det.querySelector('.filebody');
      if (!det.open) det.open = true;
      fill(d.files[fi], box); // built now, not on the toggle event that follows
      let el = box.querySelectorAll('.dl.hunk')[hi];
      while (!el && box._more && !box._more.hidden) { box._page(); el = box.querySelectorAll('.dl.hunk')[hi]; }
      if (!el) return;
      hunkAt = { i: fi, h: hi }; setCurrent(fi);
      for (const x of root.querySelectorAll('.hunk.cur')) x.classList.remove('cur');
      el.classList.add('cur'); el.focus({ preventScroll: true }); el.scrollIntoView({ block: 'center' });
    };
    const keyTable = [['j / k', 'Next or previous file'], ['n / p', 'Next or previous change in a file'], ['] / [', 'Next or previous file you have not viewed'], ['v', 'Mark the file viewed and go to the next one'], ['o', 'Open or close the file'], ['Up / Down', 'Move between lines (after n or p)'], ['c or Enter', 'Comment on the focused line'], ['Shift+click on +', 'Comment on a range of lines'], ['?', 'Show or hide this list'], ['Esc', 'Close this list']];
    const keysPop = h('div', { class: 'rkeys', role: 'group', 'aria-label': 'Review keys', hidden: true },
      h('b', {}, 'Review keys'), h('dl', {}, ...keyTable.flatMap(([k, t]) => [h('dt', {}, h('kbd', {}, k)), h('dd', {}, t)])),
      h('p', { class: 'faint small' }, 'They work while focus is inside the Changes panel (click a file name first). Turn single-key shortcuts off in Help.'));
    const toggleKeys = (on) => { keysPop.hidden = on == null ? !keysPop.hidden : !on; };
    root.addEventListener('keydown', (e) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return;
      if (e.key === 'Escape' && !keysPop.hidden) { e.stopPropagation(); toggleKeys(false); return; }
      const lineEl = e.target.closest && e.target.closest('.rows .dl:not(.hunk):not(.dnote), .rows .sp');
      if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !typing(e.target) && e.target.closest && e.target.closest('.rows .dl, .rows .sp') && !e.shiftKey) { // after n or p: step through the lines
        const all = [...e.target.closest('.rows').querySelectorAll('.dl:not(.dnote), .sp')]; const at = all.indexOf(e.target.closest('.rows .dl, .rows .sp'));
        const nx = all[at + (e.key === 'ArrowDown' ? 1 : -1)]; if (nx) { e.preventDefault(); nx.focus({ preventScroll: true }); nx.scrollIntoView({ block: 'nearest' }); }
        return;
      }
      if (e.key === 'Enter' && lineEl && e.target === lineEl) { e.preventDefault(); const g = [...lineEl.querySelectorAll('.gt')].pop(); if (g) g.click(); return; }
      if (e.key.length !== 1 || !'jknpvoc[]?'.includes(e.key) || typing(e.target) || keysOff()) return;
      if (e.key === 'c') { if (!lineEl) return; e.preventDefault(); e.stopPropagation(); const g = [...lineEl.querySelectorAll('.gt')].pop(); if (g) g.click(); return; }
      e.preventDefault(); e.stopPropagation();
      if (e.key === 'j') step(1); else if (e.key === 'k') step(-1);
      else if (e.key === ']') step(1, true); else if (e.key === '[') step(-1, true);
      else if (e.key === 'n') hunkStep(1); else if (e.key === 'p') hunkStep(-1);
      else if (e.key === '?') toggleKeys();
      else {
        const i = fileOfFocus() >= 0 ? fileOfFocus() : cur; if (i < 0) { step(1); return; }
        if (e.key === 'o') rows[i].open = !rows[i].open;
        else if (e.key === 'v') { const on = !isViewed(d.files[i]); markViewed(i, on); if (on) { const nx = visible().find((x) => x > i); if (nx != null) goFile(nx, false); else rows[i].querySelector('summary').focus({ preventScroll: true }); } }
      }
    });
    root.addEventListener('focusin', () => { const i = fileOfFocus(); if (i >= 0 && i !== cur) setCurrent(i); });

    // ---- summary strip ----
    const chip = (tone, ...kids) => h('span', { class: 'rchip ' + tone }, ...kids);
    const kinds = [sum.kinds.new ? sum.kinds.new + ' new' : '', sum.kinds.deleted ? sum.kinds.deleted + ' deleted' : '', sum.kinds.renamed ? sum.kinds.renamed + ' renamed' : ''].filter(Boolean).join(', ');
    const jump = (name) => { const i = d.files.findIndex((f) => f.name === name); if (i >= 0) goFile(i, true); };
    const riskNode = sum.risks.length ? h('details', { class: 'rrisks', open: sum.risks.length <= 3 ? true : null }, h('summary', {}, 'Look closely at ' + plural(sum.risks.length, 'file')),
      ...sum.risks.slice(0, 6).map((r) => h('div', { class: 'rrisk' }, h('button', { type: 'button', class: 'linkbtn mono-s', onclick: () => jump(r.name) }, r.name), h('span', { class: 'faint small' }, r.why))),
      sum.risks.length > 6 ? h('span', { class: 'faint small' }, 'and ' + (sum.risks.length - 6) + ' more flagged files') : null) : null;
    const summary = d.files.length ? h('section', { class: 'rsum', 'aria-label': 'Review summary' },
      h('div', { class: 'rsum-row' }, h('b', {}, 'Review summary'),
        chip('', plural(sum.files, 'file')), chip('', h('span', { class: 'plus' }, '+' + sum.add), ' ', h('span', { class: 'minus' }, '−' + sum.del)), kinds ? chip('', kinds) : null,
        sum.tests.length ? chip('ok', 'Tests changed: ' + plural(sum.tests.length, 'file')) : chip(sum.srcOnly ? 'warn' : '', 'No test files changed'),
        sum.risks.length ? chip('warn', plural(sum.risks.length, 'file') + ' to check') : chip('', 'Nothing risky spotted')),
      riskNode) : null;

    // ---- the toolbar ----
    const total = d.files.length + d.listedOnly.length;
    const status = h('span', { class: 'faint small', role: 'status', 'aria-live': 'polite' });
    function applyFilter() {
      const v = q.value.trim().toLowerCase(); let n = 0;
      rows.forEach((r, i) => { const hit = !v || r.dataset.name.includes(v); r.hidden = !hit; if (treeItems[i]) treeItems[i].hidden = !hit; if (hit) n++; });
      for (const dd of tree.querySelectorAll('details.tdir')) dd.hidden = !dd.querySelector('.tfile:not([hidden])');
      status.textContent = v ? n + ' of ' + rows.length + ' match' : '';
      syncAll();
    }
    q.addEventListener('input', () => { mem.q = q.value; applyFilter(); });
    const toggleAll = h('button', { type: 'button', class: 'btn ghost small rm-item' });
    function syncAll() {
      const anyOpen = rows.some((r) => !r.hidden && r.open);
      toggleAll.textContent = anyOpen ? 'Collapse all' : 'Expand all';
      toggleAll.hidden = rows.length < 2 || (!anyOpen && rows.length > 40);
    }
    toggleAll.addEventListener('click', () => { const open = toggleAll.textContent === 'Expand all'; for (const r of rows) if (!r.hidden && r.open !== open) r.open = open; syncAll(); });
    for (const r of rows) r.addEventListener('toggle', syncAll);
    const seg = (label, on, fn) => h('button', { type: 'button', class: 'seg' + (on ? ' on' : ''), 'aria-pressed': on ? 'true' : 'false', onclick: fn }, label);
    const modeBtns = h('div', { class: 'segs', role: 'group', 'aria-label': 'Diff layout' });
    const drawMode = () => modeBtns.replaceChildren(seg('Unified', !split, () => setMode(false)), seg('Split', split, () => setMode(true)));
    function setMode(s) {
      if (s === split) return;
      split = s; store.set('cully-diff-mode', s ? 'split' : 'unified'); drawMode();
      if (s) { // side by side wants a wide panel
        const grid = document.getElementById('agrid'); const side = document.getElementById('sidebody');
        if (grid && side && side.clientWidth < 640) grid.style.setProperty('--side-w', Math.min(Math.max(side.clientWidth, grid.clientWidth - 420), 760) + 'px');
      }
      rows.forEach((r, i) => { if (r.querySelector('.filebody').dataset.built) rebuild(i); });
    }
    drawMode();
    const treeBox = h('div', { class: 'rtree-box', id: 'rtree-box' }, tree);
    const treeBtn = h('button', { type: 'button', class: 'btn ghost small rm-item', 'aria-controls': 'rtree-box', onclick: () => { store.set('cully-diff-tree', !showTree()); drawTree(); } });
    function drawTree() { const on = showTree() && d.files.length > 1; treeBox.hidden = !on; treeBtn.setAttribute('aria-expanded', on ? 'true' : 'false'); treeBtn.textContent = on ? 'Hide file list' : 'Show file list'; treeBtn.hidden = d.files.length < 2; }
    drawTree();

    // hand off: commit, branch and PR text
    const pr = d.files.length ? R.prText(agent.title || 'Changes from the agent', agent.branch || '', d, sum) : null;
    const handoff = pr ? h('details', { class: 'menu rhand' }, h('summary', {}, 'Hand off'),
      h('div', { class: 'menu-pop rhand-pop' },
        h('p', { class: 'faint small' }, 'Ask the agent to commit, or copy text for a branch and a pull request. Nothing is pushed.'),
        h('button', { type: 'button', class: 'btn small', onclick: async (e) => { e.target.closest('details').open = false; if (await send(COMMIT_ASK)) toast('Asked ' + (agent.title || 'the task') + ' to commit' + (busy() ? ' after its current turn' : '')); } }, 'Commit your work'),
        h('label', { class: 'faint small', for: 'rv-prtext' }, 'Pull request text'),
        h('textarea', { id: 'rv-prtext', class: 'rv-pr', readonly: true, rows: 5 }, pr.body),
        h('div', { class: 'row rh-copy' },
          h('button', { type: 'button', class: 'btn ghost small', onclick: () => copyText(pr.title, 'the title', toast) }, 'Copy title'),
          h('button', { type: 'button', class: 'btn ghost small', onclick: () => copyText(pr.body, 'the description', toast) }, 'Copy description'),
          pr.branch ? h('button', { type: 'button', class: 'btn ghost small', onclick: () => copyText(pr.branch, 'the branch name', toast) }, 'Copy branch') : null,
          h('button', { type: 'button', class: 'btn ghost small', onclick: () => copyText(d.files.map(fileDiff).join('\n'), 'the whole diff', toast) }, 'Copy whole diff')))) : null;

    // your draft review: comments written but not sent
    const reviewBar = h('div', { class: 'rbar', hidden: true, role: 'status' });
    const pendingTxt = h('span', { class: 'faint small' });
    function barDraw() {
      reviewBar.hidden = !notes.length;
      reviewBar.replaceChildren(h('span', {}, plural(notes.length, 'comment') + ' in your review, not sent yet'),
        h('button', { type: 'button', class: 'btn small', onclick: () => sendReview(notes.slice()) }, icon('send'), busy() ? 'Send after this turn' : 'Send to the agent'),
        h('button', { type: 'button', class: 'btn ghost small', onclick: () => { notes.length = 0; place(); barDraw(); } }, 'Discard'));
      const k = sent.filter((c) => !c.done).length;
      pendingTxt.textContent = k ? plural(k, 'comment') + ' waiting for the agent' : '';
    }

    if (d.files.length) {
      const stats = h('span', { class: 'dstats' }, h('b', {}, plural(total, 'file')), h('span', { class: 'plus' }, '+' + add), h('span', { class: 'minus' }, '−' + del), d.listedOnly.length ? h('span', { class: 'faint small' }, 'in the ' + d.files.length + ' shown') : null);
      // one slim toolbar: the counts and progress on the first line; layout, filter, Hand off and a More menu on the second
      const keysBtn = h('button', { type: 'button', class: 'btn ghost small rm-item', 'aria-label': 'Show the review keyboard shortcuts', 'aria-keyshortcuts': '?', onclick: () => toggleKeys() }, 'Review keys');
      const more = h('details', { class: 'menu rmore' }, h('summary', { title: 'File list, collapse all, review keys' }, 'More'),
        h('div', { class: 'menu-pop rmore-pop' }, treeBtn, toggleAll, keysBtn));
      more.addEventListener('click', (e) => { if (e.target.closest && e.target.closest('button.rm-item')) more.open = false; });
      bar.append(stats, h('span', { class: 'sp' }), progressTxt, progress, h('span', { class: 'dbreak' }), modeBtns, q, h('span', { class: 'sp' }), handoff, more, status, pendingTxt);
      syncAll(); syncViewed();
    }
    barDraw();

    root.append(...[summary, bar.childElementCount ? bar : null, keysPop, reviewBar, lostBox, treeBox, ...rows].filter(Boolean));
    ready = true; place();
    if (mem.q) { q.value = mem.q; q.hidden = false; applyFilter(); }
    if (sb && keepTop) requestAnimationFrame(() => { if (root.isConnected) sb.scrollTop = keepTop; });
    out.push(root);

    if (d.listedOnly.length) {
      const cap = 300;
      out.push(h('details', { class: 'file listed' },
        h('summary', {}, h('span', { class: 'nm' }, d.listedOnly.length + ' more new ' + (d.listedOnly.length === 1 ? 'file' : 'files') + ', contents not shown')),
        h('ul', { class: 'files mono' }, ...d.listedOnly.slice(0, cap).map((n) => h('li', {}, n, large.has(n) ? h('span', { class: 'faint' }, ' too large to show (' + kb(large.get(n)) + ')') : null)), d.listedOnly.length > cap ? h('li', { class: 'faint' }, 'and ' + (d.listedOnly.length - cap) + ' more') : null)));
    }
    const other = d.notes.filter((n) => !/more untracked files not shown|too large to show$/.test(n));
    if (other.length) out.push(h('div', { class: 'diffnotes faint small' }, ...other.slice(0, 5).map((n) => h('div', {}, n)), other.length > 5 ? h('div', {}, 'and ' + (other.length - 5) + ' more notes') : null));
    return out;
  }

  window.CullyDiff = { nodes, mem: {} };
})();
