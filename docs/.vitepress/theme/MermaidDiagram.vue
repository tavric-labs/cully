<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import mermaidConfig from '../mermaid-config'

const props = defineProps<{ source: string }>()
const code = computed(() => decodeURIComponent(props.source))
const svg = ref('')
const failed = ref(false)
const target = ref<HTMLElement>()
let revision = 0

async function render() {
  const current = ++revision
  failed.value = false
  svg.value = ''
  // Use a detached staging element so errors cannot leave Mermaid's temporary SVG
  // in the page. Render only after mount; server rendering shows the source.
  const stage = document.createElement('div')
  stage.style.cssText = 'position:absolute;left:-10000px;visibility:hidden'
  document.body.appendChild(stage)
  try {
    const { default: mermaid } = await import('mermaid')
    mermaid.initialize({ ...mermaidConfig, startOnLoad: false, suppressErrorRendering: true })
    const id = `cully-mermaid-${crypto.randomUUID()}`
    const result = await mermaid.render(id, code.value, stage)
    if (current === revision && target.value?.isConnected) svg.value = result.svg
  } catch {
    if (current === revision) failed.value = true
  } finally {
    stage.remove()
  }
}

onMounted(() => {
  render()
  watch(code, render)
})
</script>

<template>
  <figure ref="target" class="mermaid-diagram">
    <div v-if="svg" v-html="svg" />
    <template v-else>
      <p v-if="failed" role="alert">Could not draw this diagram. Its source is shown below.</p>
      <pre><code>{{ code }}</code></pre>
    </template>
  </figure>
</template>

<style scoped>
.mermaid-diagram { margin: 24px 0; overflow-x: auto; }
.mermaid-diagram :deep(svg) { max-width: 100%; height: auto; }
</style>
