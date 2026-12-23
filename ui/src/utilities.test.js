import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { test } from 'node:test'

// Tailwind scans only components/ui/ (index.css), so a utility that a page file gives a moved component exists only if
// index.css lists it in @source inline(...). Every class in a Button's, a Tag's or a field's className, or a buttonLink's, must be there.
test('every utility a page gives a moved component is generated', () => {
  const css = readFileSync(new URL('./index.css', import.meta.url), 'utf8')
  const inline = new Set(css.match(/@source inline\("([^"]*)"\)/)[1].split(' '))
  const missing = []
  for (const f of readdirSync(new URL('.', import.meta.url), { recursive: true })) {
    if (!f.endsWith('.tsx') || f.startsWith('components/ui/')) continue
    const src = readFileSync(new URL(f, import.meta.url), 'utf8')
    const uses = [
      ...[...src.matchAll(/<(?:Button|SubmitButton|Tag|Input|Select|Textarea)\b(?![^>]*variant="bare")[^>]*?className=(\{[^>]*?\}|"[^"]*")/g)].map((m) => m[1]),
      ...[...src.matchAll(/buttonLink\(([^)]*)\)/g)].map((m) => m[1]),
    ]
    for (const u of uses)
      for (const [, quoted] of u.matchAll(/["']([^"']*)["']/g))
        for (const c of quoted.split(/\s+/).filter(Boolean)) if (!inline.has(c) && !['default', 'go', 'text', 'submit', 'banner'].includes(c)) missing.push(`${f}: ${c}`)
  }
  assert.deepEqual(missing, [])
})
