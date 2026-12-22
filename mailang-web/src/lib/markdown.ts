import MarkdownIt from 'markdown-it'
import type { HighlighterCore } from 'shiki/core'

const ESCAPE_MAP: Record<string, string> = {
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;',
}

export function escapeHtml(text: string): string {
  return text.replace(/[&<>"']/g, (ch) => ESCAPE_MAP[ch] ?? ch)
}

const LIGHT_THEME = 'github-light'
const DARK_THEME = 'github-dark'

const LANGS = [
  'go',
  'typescript',
  'javascript',
  'json',
  'bash',
  'shell',
  'vue',
  'python',
  'sql',
  'html',
  'css',
  'yaml',
  'markdown',
  'diff',
]

const md = new MarkdownIt({
  html: false,
  linkify: true,
  breaks: true,
  typographer: false,
})

// Code fences render a chrome (language label + copy button) with the raw code
// escaped; Shiki upgrades it in place once the async highlighter is ready.
md.renderer.rules.fence = (tokens, idx) => {
  const token = tokens[idx]
  const lang = (token.info || '').trim().split(/\s+/)[0] || 'text'
  const code = token.content
  return (
    `<div class="ml-code-block" data-lang="${escapeHtml(lang)}">` +
    `<div class="ml-code-head"><span>${escapeHtml(lang)}</span>` +
    `<button class="ml-code-copy" type="button" data-copy="1">复制</button></div>` +
    `<pre><code>${escapeHtml(code)}</code></pre>` +
    `</div>`
  )
}

const defaultLinkOpen =
  md.renderer.rules.link_open ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  tokens[idx].attrSet('target', '_blank')
  tokens[idx].attrSet('rel', 'noopener noreferrer')
  return defaultLinkOpen(tokens, idx, options, env, self)
}

// Tables need explicit enablement in markdown-it's default preset.
md.enable(['table', 'strikethrough'])

export function renderMarkdown(source: string): string {
  return md.render(source ?? '')
}

let highlighterPromise: Promise<HighlighterCore> | null = null

/**
 * Shiki is loaded on demand and only with the languages we actually render.
 * Importing the full `shiki` entry would pull in every grammar as a chunk.
 */
function getHighlighter(): Promise<HighlighterCore> {
  if (!highlighterPromise) {
    highlighterPromise = (async () => {
      const [{ createHighlighterCore }, { createOnigurumaEngine }, go, ts, js, json, bash, shell, vue, py, sql, html, css, yaml, md, diff, light, dark] =
        await Promise.all([
          import('shiki/core'),
          import('shiki/engine/oniguruma'),
          import('@shikijs/langs/go'),
          import('@shikijs/langs/typescript'),
          import('@shikijs/langs/javascript'),
          import('@shikijs/langs/json'),
          import('@shikijs/langs/bash'),
          import('@shikijs/langs/shellscript'),
          import('@shikijs/langs/vue'),
          import('@shikijs/langs/python'),
          import('@shikijs/langs/sql'),
          import('@shikijs/langs/html'),
          import('@shikijs/langs/css'),
          import('@shikijs/langs/yaml'),
          import('@shikijs/langs/markdown'),
          import('@shikijs/langs/diff'),
          import('@shikijs/themes/github-light'),
          import('@shikijs/themes/github-dark'),
        ])

      return createHighlighterCore({
        themes: [light.default, dark.default],
        langs: [
          go.default,
          ts.default,
          js.default,
          json.default,
          bash.default,
          shell.default,
          vue.default,
          py.default,
          sql.default,
          html.default,
          css.default,
          yaml.default,
          md.default,
          diff.default,
        ],
        engine: createOnigurumaEngine(import('shiki/wasm')),
      })
    })()
  }
  return highlighterPromise
}

/**
 * Upgrade every unhighlighted code block under `root`. Safe to call on every
 * render: blocks remember the source they were highlighted from.
 */
export async function highlightCodeBlocks(root: HTMLElement, dark: boolean, force = false): Promise<void> {
  const blocks = Array.from(root.querySelectorAll<HTMLElement>('.ml-code-block[data-lang]'))
  if (!blocks.length) return

  const pending = blocks.filter((block) => {
    const lang = (block.dataset.lang || 'text').toLowerCase()
    if (!LANGS.includes(lang)) return false
    if (force) return true
    const source = block.querySelector('code')?.textContent ?? ''
    return block.dataset.hlSource !== `${dark ? 'd' : 'l'}:${source.length}:${source.slice(0, 24)}`
  })
  if (!pending.length) return

  let highlighter: HighlighterCore
  try {
    highlighter = await getHighlighter()
  } catch {
    return
  }

  for (const block of pending) {
    const lang = (block.dataset.lang || 'text').toLowerCase()
    const pre = block.querySelector('pre')
    const codeEl = block.querySelector('code')
    if (!pre || !codeEl) continue
    const source = codeEl.textContent ?? ''
    try {
      const html = highlighter.codeToHtml(source, {
        lang,
        theme: dark ? DARK_THEME : LIGHT_THEME,
      })
      const parsed = new DOMParser().parseFromString(html, 'text/html').querySelector('pre')
      if (!parsed) continue
      pre.className = 'shiki'
      pre.innerHTML = parsed.innerHTML
      block.dataset.hlSource = `${dark ? 'd' : 'l'}:${source.length}:${source.slice(0, 24)}`
    } catch {
      /* unsupported language: keep the escaped fallback */
    }
  }
}
