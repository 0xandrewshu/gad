import hljs from 'highlight.js/lib/core'
import bash from 'highlight.js/lib/languages/bash'
import css from 'highlight.js/lib/languages/css'
import diff from 'highlight.js/lib/languages/diff'
import go from 'highlight.js/lib/languages/go'
import ini from 'highlight.js/lib/languages/ini'
import javascript from 'highlight.js/lib/languages/javascript'
import json from 'highlight.js/lib/languages/json'
import markdown from 'highlight.js/lib/languages/markdown'
import python from 'highlight.js/lib/languages/python'
import shell from 'highlight.js/lib/languages/shell'
import sql from 'highlight.js/lib/languages/sql'
import typescript from 'highlight.js/lib/languages/typescript'
import xml from 'highlight.js/lib/languages/xml'
import yaml from 'highlight.js/lib/languages/yaml'

// Only the languages plans use, so the page stays small. ini covers TOML, xml covers HTML, and each
// language's own aliases (sh, zsh, ts, js, yml, md, html, …) come with it.
for (const [name, lang] of Object.entries({ bash, css, diff, go, ini, javascript, json, markdown, python, shell, sql, typescript, xml, yaml })) {
  hljs.registerLanguage(name, lang)
}

/** A longer block stays plain: highlighting runs before the page paints, and some grammars (bash) slow down
 * much faster than the text grows, so one huge block could freeze the page for seconds. */
const maxChars = 20_000

/** Highlights each code block in root that names a language gad knows, as goldmark writes it:
 * <pre><code class="language-go">. Others stay plain. It only adds classes, which the page's security
 * policy allows, where inline styles it doesn't. */
export function highlightCode(root: HTMLElement) {
  for (const code of root.querySelectorAll<HTMLElement>('pre > code[class*="language-"]')) {
    const lang = /\blanguage-(\S+)/.exec(code.className)?.[1]
    const text = code.textContent ?? ''
    if (!lang || !hljs.getLanguage(lang) || code.dataset.highlighted || text.length > maxChars) continue
    code.innerHTML = hljs.highlight(text, { language: lang, ignoreIllegals: true }).value
    code.classList.add('hljs')
    code.dataset.highlighted = 'yes'
  }
}
