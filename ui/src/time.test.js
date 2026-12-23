import assert from 'node:assert/strict'
import test from 'node:test'
import { brief, FRESH_STEPS, freshness, isoMinute, took, when } from './time.ts'

test('times', () => {
  const now = new Date(2026, 11, 3, 15, 0)
  const at = (...d) => when(new Date(...d).toISOString(), now)
  assert.equal(at(2026, 11, 3, 13, 10), '1:10 PM')
  assert.equal(at(2026, 11, 2, 9, 5), 'Dec 2, 9:05 AM')
  assert.equal(at(2025, 11, 3, 13, 10), 'Dec 3, 2025, 1:10 PM')
  assert.equal(when('', now), '')
  const short = (...d) => brief(new Date(...d).toISOString(), now)
  assert.deepEqual([short(2026, 11, 3, 13, 10), short(2026, 11, 2, 9, 5), short(2025, 11, 3, 13, 10), brief('', now)], ['1:10 PM', 'Dec 2', 'Dec 3, 2025', ''])
  assert.equal(took('2026-12-03T10:00:00.9Z', '2026-12-03T10:00:29Z'), '0:28')
  assert.equal(took('2026-12-03T10:00:00Z', '2026-12-03T10:12:05Z'), '12:05')
})

test('isoMinute: local time, to the minute', () => {
  const at = new Date(2026, 11, 7, 21, 58, 30)
  assert.equal(isoMinute(at.toISOString()), '2026-12-07 21:58')
})

test('freshness: six steps from 15 minutes to 5 days, none after', () => {
  const now = Date.parse('2026-12-10T12:00:00Z')
  const ago = (minutes) => freshness(new Date(now - minutes * 60_000).toISOString(), now)
  assert.equal(ago(-5), 1)
  assert.equal(ago(14), 1)
  assert.equal(ago(15), 2)
  assert.equal(ago(59), 2)
  assert.equal(ago(60), 3)
  assert.equal(ago(240), 4)
  assert.equal(ago(1440), 5)
  assert.equal(ago(2880), 6)
  assert.equal(ago(7199), FRESH_STEPS)
  assert.equal(ago(7200), undefined)
  assert.equal(freshness('', now), undefined)
})
