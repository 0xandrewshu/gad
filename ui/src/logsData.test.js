import assert from 'node:assert/strict'
import test from 'node:test'
import { filterLines, parseLines } from './logsData.ts'

const lines = parseLines([
  '{"time":"2026-12-06T10:00:00Z","level":"INFO","msg":"Request received","pid":1,"request_id":"r1","exe":"/x/gad","cwd":"~","url":"/api/plans","status":200,"user_agent":"Chrome"}',
  '{"time":"2026-12-06T10:00:01Z","level":"DEBUG","msg":"Request received","pid":1,"source":"api","url":"/api/plans/a/agent","delegated_from":""}',
  '{"time":"2026-12-06T10:00:02Z","level":"ERROR","msg":"save failed","pid":2,"source":"cli","err":"locked"}',
  'not json',
])

test('parses lines, leaving out the noise', () => {
  assert.deepEqual(lines[0].details, [
    ['request_id', 'r1'],
    ['url', '/api/plans'],
    ['status', '200'],
  ])
  assert.equal(lines[0].pid, 1)
  assert.deepEqual(lines[1].details, [['url', '/api/plans/a/agent']])
  assert.deepEqual(lines[3], { key: 3, time: '', level: '', msg: 'not json', source: '', details: [] })
  assert.deepEqual(
    lines.map((l) => l.source),
    ['api', 'api', 'cli', ''],
  )
})

test('filters, newest first', () => {
  const msgs = (f) => filterLines(lines, { q: '', level: 'INFO', source: '', mine: false, ...f }, 1).map((l) => l.key)
  assert.deepEqual(msgs({}), [3, 2, 0])
  assert.deepEqual(msgs({ level: 'DEBUG' }), [3, 2, 1, 0])
  assert.deepEqual(msgs({ level: 'WARN' }), [3, 2])
  assert.deepEqual(msgs({ mine: true }), [3, 0])
  assert.deepEqual(msgs({ source: 'cli' }), [3, 2])
  assert.deepEqual(msgs({ source: 'api', level: 'DEBUG' }), [3, 1, 0])
  assert.deepEqual(msgs({ q: 'LOCKED' }), [3, 2])
  assert.deepEqual(msgs({ q: 'url=/api/plans' }), [3, 0])
})
