import assert from 'node:assert/strict'
import test from 'node:test'
import { isoMinute, took, when } from './time.ts'

test('times', () => {
  const now = new Date(2026, 11, 3, 15, 0)
  const at = (...d) => when(new Date(...d).toISOString(), now)
  assert.equal(at(2026, 11, 3, 13, 10), '1:10 PM')
  assert.equal(at(2026, 11, 2, 9, 5), 'Dec 2, 9:05 AM')
  assert.equal(at(2025, 11, 3, 13, 10), 'Dec 3, 2025, 1:10 PM')
  assert.equal(when('', now), '')
  assert.equal(took('2026-12-03T10:00:00.9Z', '2026-12-03T10:00:29Z'), '0:28')
  assert.equal(took('2026-12-03T10:00:00Z', '2026-12-03T10:12:05Z'), '12:05')
})

test('isoMinute: local time, to the minute', () => {
  const at = new Date(2026, 11, 7, 21, 58, 30)
  assert.equal(isoMinute(at.toISOString()), '2026-12-07 21:58')
})
