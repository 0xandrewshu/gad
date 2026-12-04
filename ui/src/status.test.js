import assert from 'node:assert/strict'
import test from 'node:test'
import { blockersOf } from './needs.ts'
import { groupsOf, sends, statusOf, statusText, toSubmit } from './status.ts'

const task = (slug, more = {}) => ({ slug, title: slug, title_html: '', kind: 'task', status: 'todo', waits_on: [], question: null, ...more })
// A question is written short: what's different from an open one.
const q = (slug, { status = 'todo', waits_on = [], ...question } = {}) =>
  task(slug, { kind: 'decision', status, waits_on, question: { sent_back: '', submit: '', answer: null, holds: [], options: [], replies: [], ...question } })
const said = (kind, ...replies) => ({ kind, replies: replies.map((r) => ({ kind: r, questions: [], replies: [] })) })
const reviewed = (verdict, ...questions) => ({ ...answered, submit: '', replies: [{ kind: 'answer', replies: [{ kind: 'review', verdict, questions, replies: [] }] }] })
const run = (slug, state, more) => ({ task: slug, state, started_at: '', problem: '', detail: '', ...more })
const page = (tasks, runs = [], off = '') => ({ slug: 'demo', status: 'active', phases: [{ tasks }], agent: { off, where: '', max: 2, runs } })
const status = (p, slug, now) => {
  const { you, later } = blockersOf(p)
  return statusText(statusOf(p, [...you, ...later].find((b) => b.key === slug)), now)
}

const back = { sent_back: 'clarify', submit: 'clarify', replies: [said('send_back')] }
const answered = { status: 'completed', submit: 'review', replies: [said('answer')] }

test('whose turn it is', () => {
  const one = (more, runs, off) => status(page([q('1.1', more)], runs, off), '1.1', Date.parse('2026-12-03T10:00:14Z'))
  assert.equal(one(), 'Waiting for you')
  assert.equal(one({ replies: [said('send_back', 'rewrite')] }), 'Waiting for you, rewritten')
  assert.equal(one({ replies: [said('send_back', 'rewrite'), said('answer')] }), 'Waiting for you') // answered, then reset
  assert.equal(one({ replies: [said('send_back')] }, [run('1.1', 'changed')]), 'Waiting for you, changed')
  assert.equal(one(back), 'Waiting to submit, sent back')
  assert.equal(one(answered), 'Waiting to submit')
  assert.equal(one(answered, [run('1.1', 'failed', { problem: 'too_slow' })]), 'Waiting to submit, failed')
  assert.equal(one(back, [run('1.1', 'stopped')]), 'Waiting to submit, stopped')
  assert.equal(one(back, [run('1.1', 'waiting')]), 'Waiting for agent, queued')
  assert.equal(one(back, [run('1.1', 'running', { started_at: '2026-12-03T10:00:00Z' })]), 'Waiting for agent, 0:14')
  assert.equal(one({ sent_back: 'changes' }), 'Waiting for agent') // one that can write
  assert.equal(one({ ...answered, submit: '' }), 'Closed')
  assert.equal(one(reviewed('fine')), 'Closed')
  assert.equal(one(reviewed('concern', '1.1B', '1.1C')), 'Closed, raised 1.1B and 1.1C')
  assert.equal(one(reviewed('concern')), 'Closed, concern')
  assert.equal(one({ replies: [said('raised')] }), 'Waiting for you, new')
  assert.equal(one({ replies: [said('raised'), said('send_back', 'rewrite')] }), 'Waiting for you, rewritten')
  // Another agent rewrote it after this run failed.
  assert.equal(one({ replies: [said('send_back')] }, [run('1.1', 'failed')]), 'Waiting for you')
})

test('a question that waits, and was sent back', () => {
  const waiting = { status: 'blocked', waits_on: [{ id: 'x', kind: 'task', task: '2.1', text: '2.1' }] }
  const p = page([q('1.1', { ...waiting, ...back }), q('1.2', { ...waiting, replies: [said('send_back', 'rewrite')] }), task('2.1')])
  const b = blockersOf(p)
  assert.equal(status(p, '1.1'), 'Waiting to submit, sent back')
  assert.deepEqual(groupsOf(p, b).map((g) => `${g.title}: ${g.items.map((x) => x.key).join(' ')}`), ['Waiting on you: 1.1', 'Later: 1.2'])
  assert.deepEqual([toSubmit(p, b).map((x) => x.key), b.open], [['1.1'], 1])
})

test('where no agent can be started', () => {
  assert.equal(status(page([q('1.1', back)], [], 'not_installed'), '1.1'), 'Waiting for agent')
  assert.equal(status(page([q('1.1', answered)], [], 'other_repo'), '1.1'), 'Closed')
})

test('the list and the batch', () => {
  const p = page(
    [
      q('1.1', { ...answered, submit: '' }), q('1.2', answered), q('1.3'), q('1.4', back), q('1.5', back), q('1.6', answered),
      q('1.7', { status: 'blocked', waits_on: [{ id: 'x', kind: 'task', task: '2.1', text: '2.1' }] }),
      task('2.1', { waits_on: [{ id: 'y', kind: 'external', task: '', text: 'a release' }, { id: 'z', kind: 'user', task: '', text: 'say yes' }], status: 'blocked' }),
    ],
    [run('1.5', 'running')],
  )
  const b = blockersOf(p)
  assert.deepEqual(groupsOf(p, b).map((g) => `${g.title}: ${g.items.map((x) => x.key).join(' ')}`), [
    'Waiting on you: 1.2 1.3 1.4 1.6 z', 'Waiting on agent: 1.5', 'Later: 1.7', 'Outside this plan: y', 'Closed: 1.1',
  ])
  assert.deepEqual(toSubmit(p, b).map((x) => x.key), ['1.2', '1.4', '1.6'])
  assert.equal(sends(p, b), 'Sends 3: rewrite 1.4 and review your answers to 1.2 and 1.6. Uses your Claude plan’s limits.')
  const none = page([q('1.1')])
  assert.equal(sends(none, blockersOf(none)), 'No new answers to submit.')
})
