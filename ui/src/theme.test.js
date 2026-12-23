import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

// index.css's @theme gives Tailwind gad's type, corners and families, and main.css's :root keeps the same tokens for
// its own rules: the two must say the same.
const tokens = (css) => new Map([...css.matchAll(/^\s*(--(?:font|text|radius)-[a-z0-9-]+):\s*([^;]+);/gm)].map((m) => [m[1], m[2].trim()]))

test("Tailwind's theme has main.css's type, corners and families", () => {
  const css = readFileSync(new URL('./main.css', import.meta.url), 'utf8')
  const root = css.slice(css.indexOf('\n:root {'), css.indexOf('\n}\n', css.indexOf('\n:root {')))
  const main = tokens(root)
  const theme = tokens(readFileSync(new URL('./index.css', import.meta.url), 'utf8'))
  const shared = [...main.keys()].filter((k) => /^--(font-(text|code)|text-(xs|sm|md|lg|xl|2xl)|radius-(sm|md|lg))$/.test(k))
  assert.equal(shared.length, 11)
  for (const k of shared) assert.equal(theme.get(k), main.get(k), k)
})
