// Keep the source out of Vue expressions and HTML; percent encoding also preserves Unicode.
export function installMermaidFence(md) {
  const fallback = md.renderer.rules.fence
  md.renderer.rules.fence = (tokens, index, ...args) => {
    if (tokens[index].info.trim() === 'mermaid') {
      return `<MermaidDiagram source="${encodeURIComponent(tokens[index].content)}" />\n`
    }
    return fallback(tokens, index, ...args)
  }
}
