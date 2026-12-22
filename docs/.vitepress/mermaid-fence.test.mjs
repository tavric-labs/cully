import assert from 'node:assert/strict'
import { test } from 'node:test'
import { installMermaidFence } from './mermaid-fence.mjs'

test('Mermaid source survives Vue markup, quotes and Unicode without becoming HTML', () => {
  const source = 'flowchart LR\n A["雪 <script>alert(1)</script> {{ value }} & \'quoted\'"] --> B\n'
  const md = { renderer: { rules: { fence: () => 'ordinary fence' } } }
  installMermaidFence(md)
  const html = md.renderer.rules.fence([{ info: 'mermaid', content: source }], 0)
  assert.equal(html, `<MermaidDiagram source="${encodeURIComponent(source)}" />\n`)
  assert.equal(decodeURIComponent(html.match(/source="([^"]*)"/)[1]), source)
  assert.equal(md.renderer.rules.fence([{ info: 'go', content: source }], 0), 'ordinary fence')
})
