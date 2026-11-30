// A small set of empty-state illustrations. One style: a 96 by 72 canvas, 1.5px rounded strokes, two neutral tones and one accent
// stroke, all coloured by classes in ui-prefs.css (tokens only), so they follow every theme and accent. Built with createElementNS only.
// window.CullyArt.svg(name) returns the figure; window.CullyArt.empty({ art, title, body, action }) returns a whole empty state.
(function () {
  'use strict';
  const NS = 'http://www.w3.org/2000/svg';
  // each shape: [tag, class, attributes]. a = outline, b = soft fill with outline, c = accent line, d = accent fill
  const ART = {
    tasks: [['rect', 'b', { x: 14, y: 10, width: 68, height: 52, rx: 8 }], ['rect', 'a', { x: 24, y: 22, width: 12, height: 12, rx: 3 }], ['path', 'c', { d: 'M27 28l3 3 5-6' }],
      ['path', 'a', { d: 'M44 25h28M44 31h20' }], ['rect', 'a', { x: 24, y: 42, width: 12, height: 12, rx: 3 }], ['path', 'a', { d: 'M44 45h24M44 51h14' }]],
    board: [['rect', 'b', { x: 10, y: 12, width: 22, height: 48, rx: 6 }], ['rect', 'b', { x: 37, y: 12, width: 22, height: 48, rx: 6 }], ['rect', 'b', { x: 64, y: 12, width: 22, height: 48, rx: 6 }],
      ['rect', 'a', { x: 14, y: 18, width: 14, height: 9, rx: 3 }], ['rect', 'a', { x: 14, y: 31, width: 14, height: 9, rx: 3 }], ['rect', 'c', { x: 41, y: 18, width: 14, height: 9, rx: 3 }], ['path', 'a', { d: 'M68 18h14M68 24h9' }]],
    sessions: [['rect', 'b', { x: 10, y: 12, width: 76, height: 48, rx: 8 }], ['path', 'a', { d: 'M10 24h76' }], ['circle', 'a', { cx: 18, cy: 18, r: 1.6 }], ['circle', 'a', { cx: 25, cy: 18, r: 1.6 }],
      ['path', 'c', { d: 'M22 34l8 6-8 6' }], ['path', 'a', { d: 'M36 46h22' }]],
    dashboard: [['rect', 'b', { x: 10, y: 10, width: 76, height: 52, rx: 8 }], ['path', 'a', { d: 'M20 50V40M32 50V32M44 50V38M56 50V26' }], ['path', 'c', { d: 'M20 34l12-8 12 5 14-12 10 6' }], ['path', 'a', { d: 'M18 52h60' }]],
    agents: [['circle', 'b', { cx: 48, cy: 22, r: 10 }], ['path', 'b', { d: 'M28 58c0-11 9-18 20-18s20 7 20 18z' }], ['circle', 'a', { cx: 22, cy: 30, r: 6 }], ['circle', 'a', { cx: 74, cy: 30, r: 6 }],
      ['path', 'c', { d: 'M44 22l3 3 5-6' }], ['path', 'a', { d: 'M12 52c0-6 4-10 10-10M84 52c0-6-4-10-10-10' }]],
    inbox: [['path', 'b', { d: 'M12 40l10-22h52l10 22v16a4 4 0 0 1-4 4H16a4 4 0 0 1-4-4z' }], ['path', 'a', { d: 'M12 40h22l4 8h20l4-8h22' }], ['path', 'c', { d: 'M40 30l6 6 11-12' }]],
    search: [['circle', 'b', { cx: 42, cy: 32, r: 16 }], ['path', 'c', { d: 'M54 44l16 16' }], ['path', 'a', { d: 'M34 32h16' }]],
  };
  function svg(name) {
    const spec = ART[name] || ART.tasks;
    const el = document.createElementNS(NS, 'svg');
    for (const [k, v] of Object.entries({ viewBox: '0 0 96 72', width: '96', height: '72', class: 'ill ill-' + name, 'aria-hidden': 'true', focusable: 'false' })) el.setAttribute(k, v);
    for (const [tag, cls, attrs] of spec) {
      const n = document.createElementNS(NS, tag);
      n.setAttribute('class', cls);
      for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, String(v));
      el.append(n);
    }
    return el;
  }
  // action: { label, href } or { label, onclick }
  function empty(o) {
    const d = document.createElement('div');
    d.className = 'empty-art';
    const t = document.createElement('h3'); t.textContent = o.title;
    const p = document.createElement('p'); p.textContent = o.body;
    d.append(svg(o.art), t, p);
    if (o.action) {
      const a = document.createElement(o.action.href ? 'a' : 'button');
      a.className = 'btn small'; a.textContent = o.action.label;
      if (o.action.href) a.href = o.action.href; else { a.type = 'button'; a.addEventListener('click', o.action.onclick); }
      d.append(a);
    }
    return d;
  }
  // the figure that fits an empty card by its title, or nothing when no figure fits (an error card, for one)
  function forTitle(title) {
    const t = String(title || '');
    if (/could not|error|went wrong|not found|no page|not available/i.test(t)) return null;
    if (/agent/i.test(t)) return svg('agents');
    if (/session/i.test(t)) return svg('sessions');
    if (/task|queue/i.test(t)) return svg('tasks');
    if (/needs you|inbox|approval/i.test(t)) return svg('inbox');
    if (/eval|scout|activity|nothing|advice|suggestion|job|period|archived/i.test(t)) return svg('dashboard');
    return null;
  }
  window.CullyArt = { svg, empty, forTitle, names: Object.keys(ART) };
})();
