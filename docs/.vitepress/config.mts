import { defineConfig } from 'vitepress'
import { withMermaid } from 'vitepress-plugin-mermaid'

export default withMermaid(defineConfig({
  title: 'Cully',
  description: 'Cully is a solo meta-harness for tasks across coding agents and sessions. Team mode is conditional on adoption and community need.',
  lang: 'en-US',
  appearance: false,
  cleanUrls: true,
  outDir: '../dist/docs',
  mermaid: {
    theme: 'base',
    securityLevel: 'strict',
    themeVariables: {
      background: '#ffffff',
      primaryColor: '#ffffff',
      primaryTextColor: '#1f2937',
      primaryBorderColor: '#7eaf88',
      secondaryColor: '#f7f7f7',
      secondaryTextColor: '#1f2937',
      tertiaryColor: '#ffffff',
      tertiaryTextColor: '#1f2937',
      lineColor: '#527b5d',
      fontFamily: 'system-ui, sans-serif'
    }
  },
  head: [
    ['link', { rel: 'icon', href: '/favicon.svg', type: 'image/svg+xml' }],
    ['meta', { name: 'theme-color', content: '#ffffff' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:site_name', content: 'Cully Docs' }]
  ],
  themeConfig: {
    logo: '/favicon.svg',
    siteTitle: 'Cully Docs',
    nav: [
      { text: 'Start', link: '/quickstart' },
      { text: 'Solo', link: '/solo' },
      { text: 'Product direction', link: '/product-direction' },
      { text: 'How it works', link: '/how-cully-works' },
      { text: 'Browser UI', link: '/ui' },
      { text: 'Advisor', link: '/advisor' },
      { text: 'Self-host', link: '/hosting' },
      { text: 'Website', link: 'https://cully.net' }
    ],
    sidebar: [
      { text: 'Quickstart', link: '/quickstart' },
      { text: 'One machine or many?', link: '/choose-a-mode' },
      { text: 'Set up Cully', link: '/setup' },
      { text: 'The browser page: a tour', link: '/getting-started-ui' },
      { text: 'The browser UI reference', link: '/ui' },
      { text: 'Run the UI with Docker', link: '/ui-docker' },
      { text: 'Solo mode', link: '/solo' },
      { text: 'Tasks across sessions', link: '/tasks' },
      {
        text: 'Core concepts',
        items: [
          { text: 'How Cully works', link: '/how-cully-works' },
          { text: 'Session intelligence', link: '/session-intelligence' },
          { text: 'Advisor', link: '/advisor' },
          { text: 'Teammates', link: '/teammates' },
          { text: 'Task and token guardrails', link: '/guardrails' },
          { text: 'Project memory', link: '/memory' },
          { text: 'Memory store: self and hosted', link: '/memory-store' },
          { text: 'Connect an agent', link: '/agents' },
          { text: 'Install as a plugin', link: '/plugins' },
          { text: 'Use Cully in T3 Code', link: '/t3code' }
        ]
      },
      {
        text: 'Use Cully',
        items: [
          { text: 'Keep sessions focused', link: '/session-optimization' },
          { text: 'Audit your harness', link: '/harness' },
          { text: 'Measure token impact', link: '/token-impact' },
          { text: 'Evaluate Cully', link: '/evals' },
          { text: 'Let Cully improve itself', link: '/self-improvement' },
          { text: 'Scheduled jobs', link: '/scheduled-jobs' },
          { text: 'Background work', link: '/background-work' },
          { text: 'Use cases', link: '/use-cases' },
          { text: 'Research behind the recipes', link: '/research' },
          { text: 'Mobile Self preview', link: '/mobile' },
          { text: 'Privacy', link: '/privacy' },
          { text: 'Team foundations (experimental)', link: '/team-workflows' }
        ]
      },
      {
        text: 'Run Cully',
        items: [
          { text: 'Self-hosting', link: '/hosting' },
          { text: 'Hosted memory deployment', link: '/team-deployment' },
          { text: 'OAuth sign-in', link: '/oauth' }
        ]
      },
      {
        text: 'Reference',
        collapsed: true,
        items: [
          { text: 'The Cully terminal (advanced)', link: '/terminal' },
          { text: 'Installer and PATH', link: '/installation' },
          { text: 'Configuration', link: '/configuration' },
          { text: 'Directory layout', link: '/directory-layout' },
          { text: 'Mem0 recall', link: '/mem0' },
          { text: 'Architecture', link: '/architecture' },
          { text: 'Development', link: '/development' },
          { text: 'Current capabilities', link: '/capabilities' },
          { text: 'Product vision', link: '/product-direction' },
          { text: 'Roadmap', link: '/roadmap' },
          { text: 'Changelog ↗', link: 'https://github.com/tavric-labs/cully/blob/main/CHANGELOG.md' }
        ]
      },
    ],
    search: { provider: 'local' },
    socialLinks: [{ icon: 'github', link: 'https://github.com/tavric-labs/cully' }],
    editLink: {
      pattern: 'https://github.com/tavric-labs/cully/edit/main/docs/:path',
      text: 'Improve this page'
    },
    footer: {
      message: 'Built in the open. Apache 2.0 licensed.',
      copyright: 'Cully'
    }
  }
}))
