(function (root) {
  'use strict';
  // The parts of code review that need no DOM, so node can test them: a small tokenizer for syntax colours, the
  // changed-word range inside a changed line, the line model of one file's diff (old and new line numbers, hunks),
  // what is risky in a change and why, the review message sent to the agent, and the pull request text.
  // Built to be small, not complete: one line at a time, no multi-line strings or comments, no parsing. A wrong
  // colour is a cosmetic miss; the diff text itself is never changed.

  const set = (s) => new Set(s.split(/\s+/).filter(Boolean));
  const C_LIKE = 'if else for while do switch case break continue return static const void int char long short unsigned signed struct enum typedef class public private protected new null true false this try catch throw finally import package extends implements interface final abstract namespace using template typename virtual override';
  const LANGS = {
    go: { kw: set('break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false iota'), lc: ['//'], bc: true, q: '"`\'' },
    js: { kw: set('async await break case catch class const continue debugger default delete do else enum export extends finally for from function if implements import in instanceof interface let new of private protected public readonly return static super switch this throw try type typeof var void while with yield null undefined true false'), lc: ['//'], bc: true, q: '"\'`' },
    py: { kw: set('and as assert async await break class continue def del elif else except finally for from global if import in is lambda None nonlocal not or pass raise return try while with yield True False self'), lc: ['#'], q: '"\'' },
    sh: { kw: set('if then else elif fi for while do done case esac function in return export local exit set unset source'), lc: ['#'], q: '"\'' },
    rs: { kw: set('as async await break const continue crate else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while'), lc: ['//'], bc: true, q: '"' },
    c: { kw: set(C_LIKE), lc: ['//'], bc: true, q: '"\'' },
    css: { kw: set(''), lc: [], bc: true, q: '"\'', css: true },
    json: { kw: set('true false null'), lc: [], q: '"', json: true },
    yaml: { kw: set('true false null yes no'), lc: ['#'], q: '"\'', yaml: true },
    md: { kw: set(''), lc: [], q: '`', md: true },
  };
  const EXT = {
    go: 'go', js: 'js', mjs: 'js', cjs: 'js', jsx: 'js', ts: 'js', tsx: 'js', py: 'py', sh: 'sh', bash: 'sh', zsh: 'sh', rs: 'rs',
    c: 'c', h: 'c', cc: 'c', cpp: 'c', hpp: 'c', java: 'c', kt: 'c', cs: 'c', swift: 'c', css: 'css', scss: 'css', json: 'json',
    yml: 'yaml', yaml: 'yaml', toml: 'yaml', md: 'md', markdown: 'md',
  };
  function langOf(name) {
    const base = String(name).split('/').pop();
    if (/^(Dockerfile|Makefile)/.test(base)) return 'sh';
    const m = /\.([A-Za-z0-9]+)$/.exec(base);
    return m && EXT[m[1].toLowerCase()] ? EXT[m[1].toLowerCase()] : '';
  }

  // text to [[class, text]] where class is kw, str, com, num, fn or '' (plain). Neighbouring plain pieces are merged.
  function tokenize(lang, s) {
    const L = LANGS[lang];
    if (!L || s.length > 1200) return [['', s]];
    const out = [];
    const push = (c, t) => { if (!t) return; const last = out[out.length - 1]; if (last && last[0] === c) last[1] += t; else out.push([c, t]); };
    if (L.md) {
      const h = /^(\s*#{1,6}\s.*)$/.exec(s);
      if (h) return [['kw', s]];
      let i = 0; const re = /`[^`]*`?/g; let m;
      while ((m = re.exec(s))) { push('', s.slice(i, m.index)); push('str', m[0]); i = m.index + m[0].length; }
      push('', s.slice(i));
      return out.length ? out : [['', s]];
    }
    let i = 0; const n = s.length;
    while (i < n) {
      const ch = s[i]; const two = s.substr(i, 2);
      if (L.bc && two === '/*') { const e = s.indexOf('*/', i + 2); const j = e < 0 ? n : e + 2; push('com', s.slice(i, j)); i = j; continue; }
      if (L.lc.some((p) => s.startsWith(p, i)) && !(L.yaml && i > 0 && !/\s/.test(s[i - 1]))) { push('com', s.slice(i)); i = n; continue; }
      if (L.q.includes(ch)) {
        let j = i + 1;
        while (j < n && s[j] !== ch) j += s[j] === '\\' ? 2 : 1;
        j = Math.min(n, j + 1);
        let c = 'str';
        if (L.json || L.yaml) { const rest = s.slice(j); if (/^\s*:/.test(rest)) c = 'fn'; }
        push(c, s.slice(i, j)); i = j; continue;
      }
      if (L.css && ch === '@') { const m = /^@[\w-]+/.exec(s.slice(i)); if (m) { push('kw', m[0]); i += m[0].length; continue; } }
      if (L.css && ch === '#') { const m = /^#[0-9a-fA-F]{3,8}\b/.exec(s.slice(i)); if (m) { push('num', m[0]); i += m[0].length; continue; } }
      if (/[0-9]/.test(ch) && (i === 0 || !/[\w$]/.test(s[i - 1]))) { const m = /^[0-9][\w.]*%?/.exec(s.slice(i)); push('num', m[0]); i += m[0].length; continue; }
      if (/[A-Za-z_$]/.test(ch) || (L.css && ch === '-' && /[A-Za-z-]/.test(s[i + 1] || ''))) {
        const m = /^[A-Za-z_$-][\w$-]*/.exec(s.slice(i)); let w = m[0];
        if (!L.css && !L.yaml && !L.sh && w.endsWith('-')) w = w.slice(0, -1) || m[0];
        const after = s.slice(i + w.length);
        let c = '';
        if (L.kw.has(w)) c = 'kw';
        else if (L.yaml && /^\s*:(\s|$)/.test(after)) c = 'fn';
        else if (L.css && /^\s*:/.test(after) && /^[a-z-]+$/.test(w)) c = 'fn';
        else if (!L.css && /^\s*\(/.test(after)) c = 'fn';
        push(c, w); i += w.length; continue;
      }
      push('', ch); i++;
    }
    return out.length ? out : [['', s]];
  }

  // The part of two changed lines that differs: [from, to) in each, after trimming the words they share at the start and
  // the end. null when little is shared (the whole line changed; marking most of it is noise) or the lines are very long.
  function wordRange(a, b) {
    if (a === b || a.length > 800 || b.length > 800) return null;
    const ta = a.match(/\w+|\s+|[^\w\s]/g) || []; const tb = b.match(/\w+|\s+|[^\w\s]/g) || [];
    let p = 0; while (p < ta.length && p < tb.length && ta[p] === tb[p]) p++;
    let q = 0; while (q < ta.length - p && q < tb.length - p && ta[ta.length - 1 - q] === tb[tb.length - 1 - q]) q++;
    const len = (arr, from, to) => arr.slice(from, to).reduce((x, t) => x + t.length, 0);
    const pre = len(ta, 0, p); const sufA = len(ta, ta.length - q, ta.length); const sufB = len(tb, tb.length - q, tb.length);
    const shared = pre + sufA;
    if (shared < 0.35 * Math.max(a.length, b.length)) return null;
    return { a: [pre, a.length - sufA], b: [pre, b.length - sufB] };
  }

  // One file's diff lines to rows: { k: hunk|add|del|ctx|note, o, n, t } with git's line numbers, plus where each hunk starts.
  function model(lines) {
    const rows = []; const hunks = [];
    let o = 0; let n = 0; let inH = false;
    for (const l of lines) {
      if (l.startsWith('@@')) {
        const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(l);
        if (m) { o = Number(m[1]); n = Number(m[2]); inH = true; hunks.push(rows.length); rows.push({ k: 'hunk', t: l, hi: hunks.length - 1 }); }
        continue;
      }
      if (!inH) continue;
      const c = l[0];
      if (c === '+') rows.push({ k: 'add', n: n++, t: l.slice(1) });
      else if (c === '-') rows.push({ k: 'del', o: o++, t: l.slice(1) });
      else if (c === '\\') rows.push({ k: 'note', t: l });
      else rows.push({ k: 'ctx', o: o++, n: n++, t: l.slice(1) });
    }
    // pair the i-th removed line with the i-th added line of the same block and mark the words that changed
    for (let i = 0; i < rows.length;) {
      if (rows[i].k !== 'del') { i++; continue; }
      let j = i; while (j < rows.length && rows[j].k === 'del') j++;
      let k = j; while (k < rows.length && rows[k].k === 'add') k++;
      for (let x = 0; x < Math.min(j - i, k - j); x++) {
        const r = wordRange(rows[i + x].t, rows[j + x].t);
        if (r) { rows[i + x].wd = r.a; rows[j + x].wd = r.b; }
      }
      i = k;
    }
    return { rows, hunks };
  }

  // Split view: each unit is one screen row, a full-width row, a context line on both sides, or a removed and an added line side by side.
  function units(rows, split) {
    if (!split) return rows.map((r) => ({ u: r }));
    const out = [];
    for (let i = 0; i < rows.length;) {
      const r = rows[i];
      if (r.k === 'hunk' || r.k === 'note') { out.push({ u: r }); i++; } else if (r.k === 'ctx') { out.push({ l: r, r }); i++; } else {
        let j = i; const dels = []; const adds = [];
        while (j < rows.length && rows[j].k === 'del') dels.push(rows[j++]);
        while (j < rows.length && rows[j].k === 'add') adds.push(rows[j++]);
        for (let x = 0; x < Math.max(dels.length, adds.length); x++) out.push({ l: dels[x] || null, r: adds[x] || null });
        i = j;
      }
    }
    return out;
  }

  // ---- what to look at first ----
  const TEST = /(^|\/)(tests?|__tests__|specs?|e2e)\/|_test\.[a-z]+$|\.(test|spec)\.[a-z]+$|(^|\/)test_[^/]+$/i;
  const isTest = (name) => TEST.test(name);
  const RISKS = [
    [/(^|\/)(package-lock\.json|yarn\.lock|pnpm-lock\.yaml|Cargo\.lock|poetry\.lock|Gemfile\.lock|go\.sum|composer\.lock|uv\.lock)$/, 'lockfile', 'Lockfile: it pins the exact versions that get installed, so a change here changes what ships.'],
    [/(^|\/)(go\.mod|package\.json|Cargo\.toml|pyproject\.toml|requirements[^/]*\.txt|Gemfile)$/, 'dependencies', 'Dependency list: it decides which outside code the project runs.'],
    [/(^|\/)\.github\/workflows\/|(^|\/)(\.gitlab-ci\.yml|Jenkinsfile|\.circleci\/)/, 'ci', 'CI pipeline: it controls what runs on every push, often with access to secrets.'],
    [/(^|\/)\.env(\.|$)|(^|[/._-])(secrets?|credentials?|passwords?|passwd|id_rsa|id_ed25519|private[-_]?key)([/._-]|$)|\.(pem|key|p12|pfx|keystore)$/i, 'secrets', 'The name looks like it holds secrets: check that no real values were added.'],
    [/(^|\/)(Dockerfile[^/]*|docker-compose[^/]*\.ya?ml|Makefile|[^/]+\.tf|[^/]+\.tfvars)$|(^|\/)(k8s|helm|deploy|infra)\//, 'build', 'Build or deploy setup: a mistake here shows up when you ship, not when you test.'],
    [/(^|\/)(migrations?|db\/migrate)\/|\.sql$/i, 'database', 'Database change: usually hard to undo once it has run.'],
  ];
  function risksOf(files) {
    const out = [];
    for (const f of files) {
      const hit = RISKS.find(([re]) => re.test(f.name));
      if (hit) out.push({ name: f.name, kind: hit[1], why: hit[2] });
      else if (f.binary) out.push({ name: f.name, kind: 'binary', why: 'Binary file: it cannot be read line by line, so check it another way.' });
      else if (f.add + f.del > 600) out.push({ name: f.name, kind: 'large', why: 'A very large change to one file: easy to skim past a mistake.' });
    }
    return out;
  }
  function summaryOf(d) {
    const files = d.files;
    const tests = files.filter((f) => isTest(f.name));
    return {
      files: files.length + (d.listedOnly ? d.listedOnly.length : 0),
      add: files.reduce((n, f) => n + f.add, 0), del: files.reduce((n, f) => n + f.del, 0),
      tests: tests.map((f) => f.name), srcOnly: files.filter((f) => !isTest(f.name) && !/\.(md|txt|json|ya?ml|toml|lock|sum)$/i.test(f.name)).length,
      risks: risksOf(files),
      kinds: { new: files.filter((f) => f.status === 'new').length, deleted: files.filter((f) => f.status === 'deleted').length, renamed: files.filter((f) => f.status === 'renamed').length },
    };
  }

  // ---- text sent to the agent, and the pull request text ----
  const SNIP = 400;
  function commentMessage(items) {
    const parts = items.map((c, i) => {
      const where = c.file + ':' + (c.from === c.to ? c.from : c.from + '-' + c.to) + (c.side === 'old' ? ' (a line that was removed)' : '');
      const snip = c.snippet.length > SNIP ? c.snippet.slice(0, SNIP) + '\n...' : c.snippet;
      return (i + 1) + '. ' + where + '\n```\n' + snip + '\n```\n' + c.text.trim();
    });
    return 'Review comments on your changes (' + items.length + '). Each one names the file and line and quotes the code. Please answer each briefly and change the code where needed.\n\n' + parts.join('\n\n');
  }
  function prText(title, branch, d, s) {
    const head = title.replace(/\s+/g, ' ').trim().replace(/[.:]+$/, '');
    const lines = ['# ' + head, '', '## What changed', ''];
    for (const f of d.files.slice(0, 30)) lines.push('- ' + f.name + (f.status ? ' (' + f.status + ')' : '') + (f.binary ? '' : ', +' + f.add + ' -' + f.del));
    if (d.files.length > 30) lines.push('- and ' + (d.files.length - 30) + ' more files');
    lines.push('', '## Size', '', s.files + (s.files === 1 ? ' file' : ' files') + ', ' + s.add + ' added, ' + s.del + ' removed.', '', '## Tests', '',
      s.tests.length ? 'Test files changed: ' + s.tests.join(', ') + '.' : 'No test files were changed. Say here how this was checked.');
    if (s.risks.length) { lines.push('', '## Look closely at', ''); for (const r of s.risks) lines.push('- ' + r.name + ': ' + r.why); }
    return { title: head, branch: branch || '', body: lines.join('\n') };
  }

  // The link that opens a file in an editor, only for a normal path inside the task's folder. Anything else gets no link.
  function editorUrl(scheme, dir, name, line) {
    if (!/^(vscode|cursor)$/.test(scheme) || typeof dir !== 'string' || !dir.startsWith('/') || /[\0\n\r]/.test(dir + name)) return '';
    if (name.startsWith('/') || name.split('/').some((p) => p === '..' || p === '.' || p === '')) return '';
    return scheme + '://file' + dir.split('/').map(encodeURIComponent).join('/') + '/' + name.split('/').map(encodeURIComponent).join('/') + (line ? ':' + line : '');
  }

  const api = { langOf, tokenize, wordRange, model, units, isTest, risksOf, summaryOf, commentMessage, prText, editorUrl };
  if (typeof module !== 'undefined' && module.exports) module.exports = api; else root.CullyReview = api;
})(typeof window !== 'undefined' ? window : globalThis);
