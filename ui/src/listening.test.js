import assert from 'node:assert/strict'
import { test } from 'node:test'
import { summarize } from './listening.ts'

const at = (s) => new Date(Date.parse('2026-12-19T10:00:00Z') - s * 1000).toISOString()
const l = (...ages) => ({ now: '2026-12-19T10:00:00Z', fresh_seconds: 45, listeners: ages.map((a, i) => ({ session: 's' + i, title: '~/code/shop', repo: 'acme/shop', directory: '', agent: '', seen_at: at(a) })) })

test('listening, quiet and none', () => {
  assert.equal(summarize(l(4)).state, 'on')
  assert.equal(summarize(l(4, 100)).text, '1 agent listening')
  assert.equal(summarize(l(180)).text, 'Listener quiet 3 min')
  assert.equal(summarize(l()).state, 'none')
})
