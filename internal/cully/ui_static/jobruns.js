(() => {
  'use strict';
  // The job run pages under Background work: the runs of one scheduled job, and what one run did.
  // app.js hands over its helpers in window.CullyKit. Everything is built with DOM calls, never from strings.
  const K = () => window.CullyKit;
  const base = (name) => '#/background/runs/' + encodeURIComponent(name);
  const href = (name, id) => base(name) + (id ? '/' + encodeURIComponent(id) : '');
  const when = (iso) => {
    const d = new Date(iso);
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleString([], { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  };
  const took = (n) => (!Number.isFinite(+n) ? '' : n < 90 ? n + ' s' : Math.round(n / 60) + ' min');
  const statusWord = (s) => (s === 'ok' ? 'Finished' : s === 'timeout' ? 'Timed out' : 'Failed');
  const statusChip = (s) => K().h('span', { class: 'chip run-' + (s === 'ok' ? 'pass' : 'fail') }, statusWord(s));

  // The job's reported result: a JSON object, shown as label and value pairs.
  function resultList(raw) {
    const { h } = K();
    let obj = null;
    try { obj = typeof raw === 'string' ? JSON.parse(raw) : raw; } catch (_) { obj = null; }
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return null;
    const rows = Object.entries(obj);
    if (!rows.length) return null;
    return h('dl', { class: 'jr-result' }, ...rows.flatMap(([k, v]) => [
      h('dt', {}, k.replace(/_/g, ' ')),
      h('dd', {}, typeof v === 'object' && v !== null ? JSON.stringify(v) : String(v)),
    ]));
  }

  function runRow(name, r) {
    const { h } = K();
    const res = resultList(r.result);
    return h('li', { class: 'hrow' }, h('div', { class: 'hmain' },
      h('div', { class: 'ht' }, statusChip(r.status), h('span', { class: 'faint small' }, when(r.start) + ', ' + took(r.seconds) + (r.trigger === 'manual' ? ', started by you' : ''))),
      h('p', { class: 'hdesc' }, r.summary),
      res),
    h('a', { class: 'btn small ghost', href: href(name, r.id), 'aria-label': 'What the run of ' + when(r.start) + ' did' }, 'What it did'));
  }

  async function list(name) {
    const { h, api, emptyCard } = K();
    const runs = await api('/api/jobs/' + encodeURIComponent(name) + '/runs');
    if (!runs.length) return emptyCard('No runs yet', 'This job has not run since it was added. Use Run now on its card, or wait for its schedule.', null);
    return h('div', {}, h('p', { class: 'faint small' }, (runs.length === 1 ? 'The only run' : 'The last ' + runs.length + ' runs') + ' of ' + name + (runs.length === 1 ? '' : ', newest first') + '. Cully keeps the last 20.'),
      h('ul', { class: 'hrows' }, ...runs.map((r) => runRow(name, r))));
  }

  async function detail(name, id) {
    const { h, api } = K();
    const r = await api('/api/jobs/' + encodeURIComponent(name) + '/runs/' + encodeURIComponent(id));
    const res = resultList(r.result);
    const out = r.lines.length
      ? h('pre', { class: 'jr-out', tabindex: '0', 'aria-label': 'Output of this run' }, r.lines.join('\n'))
      : h('p', { class: 'faint small' }, 'This run printed nothing.');
    return h('div', { class: 'jr' },
      h('section', { class: 'agentcard2' },
        h('div', { class: 'row' }, statusChip(r.status), h('b', {}, name), h('span', { class: 'faint small' }, when(r.start) + (r.seconds ? ', ' + took(r.seconds) : ''))),
        h('p', {}, r.summary)),
      res ? h('section', {}, h('h3', { class: 'section-h' }, 'What it reported'), res) : null,
      h('section', {},
        h('h3', { class: 'section-h' }, 'What it printed'),
        r.truncated ? h('p', { class: 'faint small' }, 'Only the end of the output is shown.') : null,
        !r.logKept && r.lines.length ? h('p', { class: 'faint small' }, 'The log no longer holds this run, so this is the short end of its output that Cully kept.') : null,
        out));
  }

  // page(name, id, again): the list of a job's runs, or one run when id is given.
  async function page(name, id) {
    const { h, emptyCard } = K();
    if (!name) return emptyCard('Pick a job', 'Open a job on the Background work page and choose its runs.', 'Background work', '#/background');
    try {
      const body = id ? await detail(name, id) : await list(name);
      return h('div', {}, id ? h('div', { class: 'row' }, h('a', { class: 'btn small ghost', href: base(name) }, 'All runs of ' + name)) : null, body);
    } catch (e) {
      return emptyCard('Could not load this run', e && e.message ? e.message : 'The job or run was not found.', 'Background work', '#/background');
    }
  }

  window.CullyJobRuns = { page, href };
})();
