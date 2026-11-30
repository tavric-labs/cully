// Runs before the page paints so the chosen theme, density and Preferences never flash.
// The stored Preferences are one JSON value under cully:prefs:v1 ({ v: 1, ...values }). Theme, density and the single-key switch keep
// their older keys (cully-theme, cully-density, cully-keys) so the theme menu and the palette stay in step. A value that is not
// valid (hand-edited, from a newer version, corrupt JSON) is ignored and the default applies.
(function () {
  var root = document.documentElement;
  var PREFS_KEY = 'cully:prefs:v1';
  // pref id -> [html attribute, allowed values]; the default value sets no attribute at all
  var ATTRS = {
    accent: ['data-accent', ['green', 'teal', 'blue', 'violet', 'rose', 'amber']],
    textSize: ['data-text', ['90', '110', '125']],
    motion: ['data-motion', ['reduce']],
    lineHeight: ['data-lh', ['tight', 'relaxed']],
    chatWidth: ['data-chat', ['narrow', 'wide']],
    codeSize: ['data-code', ['12', '14', '16']],
    stamps: ['data-stamps', ['always']],
    railWidth: ['data-rail', ['narrow', 'wide']]
  };
  function read() {
    try {
      var p = JSON.parse(localStorage.getItem(PREFS_KEY) || 'null');
      return p && typeof p === 'object' && !Array.isArray(p) && p.v === 1 ? p : {};
    } catch (e) { return {}; }
  }
  function apply(p) {
    for (var id in ATTRS) {
      var a = ATTRS[id], v = p[id];
      if (typeof v === 'string' && a[1].indexOf(v) >= 0) root.setAttribute(a[0], v); else root.removeAttribute(a[0]);
    }
  }
  window.CullyEarly = { key: PREFS_KEY, attrs: ATTRS, read: read, apply: apply };
  try {
    var t = localStorage.getItem('cully-theme');
    if (t === 'harbor' || t === 'graphite') root.setAttribute('data-theme', t);
    if (localStorage.getItem('cully-density') === 'compact') root.setAttribute('data-density', 'compact');
    apply(read());
  } catch (e) { /* storage blocked: the default theme and density apply */ }
})();
