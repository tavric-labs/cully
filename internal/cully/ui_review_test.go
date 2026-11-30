package cully

import (
	"os/exec"
	"strings"
	"testing"
)

// The review helpers (tokenizer, changed words, line model, risks, messages, editor link) are plain
// JavaScript with no DOM; run them with node when node is installed.
func TestReviewCoreInNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	js, err := uiStaticFS.ReadFile("ui_static/reviewcore.js")
	if err != nil {
		t.Fatal(err)
	}
	script := string(js) + `
const R = module.exports;
const assert = require('assert');
// languages by file name
assert.strictEqual(R.langOf('internal/x/load.go'), 'go');
assert.strictEqual(R.langOf('web/app.tsx'), 'js');
assert.strictEqual(R.langOf('Dockerfile'), 'sh');
assert.strictEqual(R.langOf('notes.xyz'), '');
// tokens: keywords, calls, numbers, strings, comments; text is never lost
const toks = R.tokenize('go', 'func Load() error { return retry(3) } // x');
assert.deepStrictEqual(toks.filter((t) => t[0]).map((t) => t[0] + ':' + t[1]), ['kw:func', 'fn:Load', 'kw:return', 'fn:retry', 'num:3', 'com:// x']);
for (const [lang, s] of [['js', "const a = ` + "`x ${y}`" + ` + 'it\'s' /* c */ + 1.5;"], ['py', "x = 'a#b'  # c"], ['css', '.a { color: #333; margin: 0 auto }'], ['json', '{"a": [1, true, null]}'], ['yaml', 'key: "v" # c'], ['md', '## Title ` + "`code`" + `'], ['sh', 'echo "$HOME" # hi']]) {
  assert.strictEqual(R.tokenize(lang, s).map((t) => t[1]).join(''), s, lang);
}
assert.deepStrictEqual(R.tokenize('json', '"a": "b"').filter((t) => t[0]).map((t) => t[0]), ['fn', 'str']);
assert.deepStrictEqual(R.tokenize('py', "x = 'a#b'").filter((t) => t[0]).map((t) => t[0]), ['str']);
assert.deepStrictEqual(R.tokenize('', 'plain text'), [['', 'plain text']]);
assert.strictEqual(R.tokenize('go', 'x'.repeat(5000)).length, 1);
// changed words
assert.deepStrictEqual(R.wordRange('retries := 1', 'retries := 3'), { a: [11, 12], b: [11, 12] });
assert.strictEqual(R.wordRange('same', 'same'), null);
assert.strictEqual(R.wordRange('completely one thing', 'x'), null);
// line model: git's numbers, hunks, paired changed lines
const m = R.model(['index 1..2', '--- a/x', '+++ b/x', '@@ -10,3 +10,4 @@ func f()', ' keep', '-old value 1', '+new value 1', '+extra', ' tail', '@@ -40 +41 @@', '-a', '+b', '\\ No newline at end of file']);
assert.deepStrictEqual(m.hunks, [0, 6]);
assert.deepStrictEqual(m.rows.filter((r) => r.k === 'ctx').map((r) => [r.o, r.n]), [[10, 10], [12, 13]]);
assert.strictEqual(m.rows.find((r) => r.k === 'del').o, 11);
assert.strictEqual(m.rows.filter((r) => r.k === 'add').map((r) => r.n).join(), '11,12,41');
assert.ok(m.rows.find((r) => r.k === 'add').wd, 'paired lines get a changed-word range');
assert.ok(!m.rows.filter((r) => r.k === 'add')[1].wd, 'an extra added line has none');
assert.strictEqual(m.rows[m.rows.length - 1].k, 'note');
// split pairing keeps every line
const u = R.units(m.rows, true);
assert.ok(u.some((x) => x.l && x.r && x.l.k === 'del' && x.r.k === 'add'));
assert.ok(u.some((x) => x.l === null && x.r && x.r.k === 'add'));
assert.strictEqual(R.units(m.rows, false).length, m.rows.length);
// risks say why, in plain words
const f = (name, extra) => Object.assign({ name, add: 1, del: 0, lines: [], status: '', binary: false }, extra);
const risks = R.risksOf([f('go.sum'), f('.github/workflows/ci.yml'), f('deploy/secrets.env.example'), f('src/a.go'), f('logo.png', { binary: true }), f('big.go', { add: 700 }), f('db/migrations/001.sql'), f('Dockerfile')]);
assert.deepStrictEqual(risks.map((r) => r.kind), ['lockfile', 'ci', 'secrets', 'binary', 'large', 'database', 'build']);
assert.ok(risks.every((r) => r.why.length > 20));
assert.ok(R.isTest('internal/x_test.go') && R.isTest('web/a.spec.ts') && R.isTest('tests/a.py') && !R.isTest('src/latest.go'));
const s = R.summaryOf({ files: [f('a.go'), f('a_test.go'), f('go.sum', { status: 'new' })], listedOnly: ['n.txt'] });
assert.strictEqual(s.files, 4); assert.strictEqual(s.tests.length, 1); assert.strictEqual(s.kinds.new, 1);
// the message to the agent names file, line and code
const msg = R.commentMessage([{ file: 'a/b.go', side: 'new', from: 3, to: 5, snippet: 'x := 1', text: ' why? ' }, { file: 'c.go', side: 'old', from: 7, to: 7, snippet: 'y', text: 'keep it' }]);
assert.ok(msg.includes('a/b.go:3-5') && msg.includes('x := 1') && msg.includes('why?') && msg.includes('c.go:7 (a line that was removed)'));
const pr = R.prText('Fix the loader.', 'cully/x', { files: [f('a.go')] }, R.summaryOf({ files: [f('a.go')], listedOnly: [] }));
assert.strictEqual(pr.title, 'Fix the loader'); assert.ok(pr.body.includes('No test files were changed'));
// the editor link: only a plain path inside the task folder
assert.strictEqual(R.editorUrl('vscode', '/w/t 1', 'a/b.go', 4), 'vscode://file/w/t%201/a/b.go:4');
assert.strictEqual(R.editorUrl('cursor', '/w', 'a.go'), 'cursor://file/w/a.go');
for (const bad of [['vscode', '/w', '../x'], ['vscode', '/w', '/etc/passwd'], ['vscode', '/w', 'a/../../b'], ['vscode', 'rel', 'a'], ['javascript', '/w', 'a'], ['vscode', '/w', 'a\nb'], ['vscode', undefined, 'a']]) assert.strictEqual(R.editorUrl(...bad), '', bad.join('|'));
console.log('ok');
`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("%v\n%s", err, out)
	}
}
