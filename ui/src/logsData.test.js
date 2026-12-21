import assert from 'node:assert/strict'
import test from 'node:test'
import { logsPath } from './logsData.ts'

test('asks for a page of the lines that match', () => {
  const f = { q: '', level: 'INFO', source: '', mine: false }
  assert.equal(logsPath(f, 7, 1, 25), '/api/server/logs?level=INFO&page=1&size=25')
  assert.equal(logsPath({ q: ' a&b ', level: 'WARN', source: 'cli', mine: true }, 7, 3, 50), '/api/server/logs?q=a%26b&level=WARN&source=cli&pid=7&page=3&size=50')
})
