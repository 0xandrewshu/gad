import assert from 'node:assert/strict'
import test from 'node:test'
import { changeText, groups, lastChecks, parseAnswer, parseIssue, statusOf, turnOf, yours } from './requestsData.ts'

const r = (slug, status, more = {}) => ({
  slug,
  status,
  issues: 0,
  open: 0,
  proposal: null,
  ...more,
})

test('whose turn, and the status line', () => {
  assert.equal(turnOf(r('1', 'waiting', { issues: 2, open: 2 })), 'you')
  assert.equal(turnOf(r('1', 'waiting', { issues: 2, open: 0 })), 'submit')
  assert.equal(turnOf(r('1', 'failed')), 'submit')
  assert.equal(turnOf(r('1', 'checking')), 'agent')
  assert.equal(turnOf(r('1', 'checked')), 'closed')
  assert.deepEqual(statusOf(r('1', 'waiting', { issues: 2, open: 2 })), ['🚨', 'Waiting for you, 2 issues'])
  assert.deepEqual(statusOf(r('1', 'waiting', { issues: 2, open: 1 })), ['🚨', 'Waiting for you, 1 of 2 left'])
  assert.deepEqual(statusOf(r('1', 'done'), '14'), ['↩️', 'Undone by 14'])
  assert.deepEqual(statusOf(r('1', 'checking', { proposal: { changes: [] } })), ['⏩', 'Waiting for gad'])
})

test('groups: the user first, the done ones newest first, and empty ones left out', () => {
  const g = groups([r('3', 'done'), r('9', 'done'), r('5', 'queued'), r('4', 'failed'), r('2', 'waiting', { issues: 1, open: 1 })])
  assert.deepEqual(
    g.map(([t, rs]) => [t, rs.map((x) => x.slug)]),
    [
      ['Waiting on you', ['2', '4']],
      ['Waiting on agent', ['5']],
      ['Done', ['9', '3']],
    ],
  )
  assert.equal(yours([r('3', 'done'), r('4', 'failed'), r('2', 'waiting', { issues: 1, open: 1 })]), 2)
})

test('an issue, and an answer to it', () => {
  const body = '**Dependabot**\n\nIt matters.\n\nEvidence: GitHub says\nso.\n\n- A: Close anyway\n- B: Wait.\n\nRecommendation: B.'
  const p = parseIssue(body)
  assert.deepEqual(p, {
    title: 'Dependabot',
    text: ['It matters.', 'Evidence: GitHub says so.'],
    options: [
      { key: 'A', text: 'Close anyway' },
      { key: 'B', text: 'Wait.' },
    ],
    recommended: 'B',
  })
  assert.deepEqual(parseAnswer('B: Wait. Not yet.', p.options), {
    key: 'B',
    comment: 'Not yet.',
  })
  assert.deepEqual(parseAnswer('A: Close anyway.', p.options), {
    key: 'A',
    comment: '',
  })
  assert.deepEqual(parseAnswer('Delete them.', p.options), {
    key: '',
    comment: 'Delete them.',
  })
  assert.deepEqual(parseIssue('**Which?**\n\nEvidence: x\n').options, [])
})

test('the latest check, and changes in words', () => {
  const c = (id, at) => ({ id, kind: 'check', created_at: at })
  assert.deepEqual(
    lastChecks([c('a', '1'), { id: 'i', kind: 'issue', created_at: '1' }, c('b', '2'), c('c', '2')]).map((x) => x.id),
    ['b', 'c'],
  )
  assert.equal(changeText({ op: 'task_status', task: 'p:1.2', status: 'completed' }), 'Mark p:1.2 completed')
  assert.equal(changeText({ op: 'todo', plan: 'p', title: 'Tests' }), 'Add the to-do “Tests” to p')
})
