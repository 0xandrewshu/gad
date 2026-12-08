import assert from 'node:assert/strict'
import test from 'node:test'
import { blockersOf } from './needs.ts'
import { countOnYou, groupsOf, replyTo, sends, statusOf, statusText, toSubmit } from './status.ts'

const task = (slug, more = {}) => ({ slug, title: slug, title_html: '', kind: 'task', status: 'todo', waits_on: [], question: null, ...more })
// A question is written short: what's different from an open one.
const q = (slug, { status = 'todo', waits_on = [], ...question } = {}) =>
  task(slug, { kind: 'question', status, waits_on, question: { sent_back: '', submit: '', answer: null, holds: [], options: [], replies: [], ...question } })
const said = (kind, ...replies) => ({ kind, replies: replies.map((r) => ({ kind: r, questions: [], replies: [] })) })
const reviewed = (verdict, ...questions) => ({ ...answered, submit: '', replies: [{ kind: 'answer', replies: [{ kind: 'review', verdict, questions, replies: [] }] }] })
const run = (slug, state, more) => ({ task: slug, state, started_at: '', problem: '', detail: '', ...more })
const page = (tasks, runs = [], off = '', started = []) => ({ started, slug: 'demo', status: 'active', phases: [{ tasks: tasks.filter((t) => !t.question) }], questions: tasks.filter((t) => t.question), actions: tasks.flatMap((t) => t.waits_on.filter((w) => w.yours).map((w) => ({ ...w, state: 'open', holds: [t.slug], waits_on: [] }))), agent: { off, where: '', max: 2, runs } })
const status = (p, slug, now) => {
  const { you, later } = blockersOf(p)
  return statusText(statusOf(p, [...you, ...later].find((b) => b.key === slug)), now)
}

const back = { sent_back: 'clarify', submit: 'clarify', replies: [said('send_back')] }
const answered = { status: 'completed', submit: 'review', replies: [said('answer')] }

test('whose turn it is', () => {
  const one = (more, runs, off) => status(page([q('1.1', more)], runs, off), '1.1', Date.parse('2026-12-03T10:00:14Z'))
  const running = run('1.1', 'running', { started_at: '2026-12-03T10:00:00Z' })
  assert.equal(one(), 'Waiting for you')
  assert.equal(one({ replies: [said('send_back', 'rewrite')] }), 'Waiting for you, rewritten')
  assert.equal(one({ replies: [said('send_back', 'rewrite'), said('answer')] }), 'Waiting for you') // answered, then reset
  assert.equal(one({ replies: [said('send_back')] }, [run('1.1', 'changed')]), 'Waiting for you, changed')
  assert.equal(one({ replies: [said('raised')] }), 'Waiting for you, new')
  assert.equal(one({ replies: [said('raised'), said('send_back', 'rewrite')] }), 'Waiting for you, rewritten')
  // Another agent rewrote it after this run failed.
  assert.equal(one({ replies: [said('send_back')] }, [run('1.1', 'failed')]), 'Waiting for you')

  assert.equal(one(answered), 'Answered, not checked yet')
  assert.equal(one({ ...answered, submit: '' }), 'Answered') // in a chat, or too late for a check
  assert.equal(one(answered, [running]), 'Answered, being checked 0:14')
  assert.equal(one(answered, [run('1.1', 'waiting')]), 'Answered, check queued')
  assert.equal(one(answered, [run('1.1', 'failed', { problem: 'too_slow' })]), 'Answered, not checked')
  assert.equal(one(answered, [run('1.1', 'stopped')]), 'Answered, not checked')
  assert.equal(one(reviewed('fine')), 'Answered, checked')
  assert.equal(one(reviewed('concern', '1.1B', '1.1C')), 'Answered, raised 1.1B and 1.1C')
  assert.equal(one(reviewed('concern')), 'Answered, concern')
  assert.equal(one({ status: 'skipped' }), 'Dropped: not needed anymore')

  assert.equal(one(back), 'Sent back')
  assert.equal(one(back, [running]), 'Being answered 0:14')
  assert.equal(one(back, [run('1.1', 'waiting')]), 'Sent back, reply queued')
  assert.equal(one(back, [run('1.1', 'stopped')]), 'Sent back, not answered')
  assert.equal(one({ sent_back: 'changes' }), 'Sent back, for the next agent') // one that can write
})

test('a plan that is closed takes no answers', () => {
  const p = { ...page([q('1.1'), q('1.2', back), q('1.3', answered), q('1.4', { waits_on: [{ task: '1.1' }], status: 'blocked' })]), status: 'archived' }
  const blockers = blockersOf(p)
  assert.deepEqual(groupsOf(p, blockers).map((g) => [g.title, g.items.map((b) => b.key)]), [['Answered', ['1.3']], ['Closed', ['1.1', '1.2', '1.4']]])
  assert.equal(status(p, '1.1'), 'Not open for answers')
  assert.equal(countOnYou(p, blockers), 0)
})

test('a question that another session has', () => {
  const elsewhere = [{ task: '1.1', where: '~/code/shop on main', started_at: '2026-12-03T09:00:00Z' }]
  const taken = (what, runs) => page([q('1.1', what)], runs, '', elsewhere)
  assert.equal(status(taken(back), '1.1'), 'Sent back, an agent has it')
  assert.equal(status(taken(answered), '1.1'), 'Answered, being checked')
  assert.equal(status(taken(back, [run('1.1', 'failed', { problem: 'taken' })]), '1.1'), 'Sent back, an agent has it')
  assert.equal(status(taken(back, [run('1.1', 'waiting')]), '1.1'), 'Sent back, reply queued') // the user started another
  assert.deepEqual(toSubmit(taken(back), blockersOf(taken(back))), [])
})

test('an action', () => {
  const p = page([task('2.1', { status: 'blocked', waits_on: [{ id: 'z', kind: 'user_action', yours: true, task: '', text: 'release' }] })])
  const at = (state) => {
    p.actions[0].state = state
    const b = blockersOf(p)
    return [status(p, 'z'), groupsOf(p, b)[0].title, countOnYou(p, b), b.open]
  }
  assert.deepEqual(at('open'), ['Waiting for you', 'Waiting on you', 1, 1])
  assert.deepEqual(at('done'), ['Done', 'Answered', 0, 0])
  assert.deepEqual(at('dropped'), ['Dropped: not needed anymore', 'Answered', 0, 0])
})

test('a question that waits, and was sent back', () => {
  const waiting = { status: 'blocked', waits_on: [{ id: 'x', kind: 'task', task: '2.1', text: '2.1' }] }
  const p = page([q('1.1', { ...waiting, ...back }), q('1.2', { ...waiting, replies: [said('send_back', 'rewrite')] }), task('2.1')])
  const b = blockersOf(p)
  assert.equal(status(p, '1.1'), 'Sent back')
  assert.deepEqual(groupsOf(p, b).map((g) => `${g.title}: ${g.items.map((x) => x.key).join(' ')}`), ['With an agent: 1.1', 'Later: 1.2'])
  assert.deepEqual([toSubmit(p, b).map((x) => x.key), b.open], [['1.1'], 1])
})

test('where no agent can be started', () => {
  assert.equal(status(page([q('1.1', back)], [], 'not_installed'), '1.1'), 'Sent back, for the next agent')
  assert.equal(status(page([q('1.1', answered)], [], 'other_repo'), '1.1'), 'Answered, not checked yet')
})

test('the list and the batch', () => {
  const p = page(
    [
      q('1.1', { ...answered, submit: '' }), q('1.2', answered), q('1.3'), q('1.4', back), q('1.5', back), q('1.6', answered),
      q('1.7', { status: 'blocked', waits_on: [{ id: 'x', kind: 'task', task: '2.1', text: '2.1' }] }),
      task('2.1', { waits_on: [{ id: 'y', kind: 'external', task: '', text: 'a release' }, { id: 'z', kind: 'user_action', yours: true, task: '', text: 'say yes' }], status: 'blocked' }),
    ],
    [run('1.5', 'running')],
  )
  const b = blockersOf(p)
  assert.deepEqual(groupsOf(p, b).map((g) => `${g.title}: ${g.items.map((x) => x.key).join(' ')}`), [
    'Waiting on you: 1.3 z', 'With an agent: 1.4 1.5', 'Waiting for review: 1.2 1.6', 'Answered: 1.1', 'Later: 1.7', 'Outside this plan: y',
  ])
  assert.equal(countOnYou(p, b), 2)
  assert.deepEqual(toSubmit(p, b).map((x) => x.key), ['1.2', '1.4', '1.6'])
})

test('the button says what it does', () => {
  const button = (...questions) => {
    const p = page(questions)
    return sends(p, blockersOf(p))
  }
  const [a, b, c] = ['1.1', '1.2', '1.3']
  assert.deepEqual(button(q(a, answered), q(b, back), q(c, answered)), {
    label: 'Submit 3 answers to agent',
    text: 'Optional. Without this, the next agent on this plan replies to 1.2. Your answers to 1.1 and 1.3 already count. An agent looks for conflicts with the code and the plan. Uses your Claude plan’s limits.',
  })
  assert.equal(button(q(a, answered)).label, 'Submit 1 answer to agent')
  assert.match(button(q(a, answered)).text, /Your answer to 1\.1 already counts\./)
  assert.equal(button(q(a, answered), q(b, answered)).label, 'Submit 2 answers to agent')
  assert.match(button(q(a, back), q(b, back), q(c, back)).text, /replies to 3 questions\./)
  assert.deepEqual(button(q(a)), { label: 'Submit to agent', text: 'There’s nothing to check or reply to. Your answers count without it.' })
})

test("an agent's plain reply to a question sent back is its reply; the user's own isn't", () => {
  const sent = (...replies) => ({ kind: 'send_back', replies })
  const plain = (actor) => ({ kind: 'comment', actor, questions: [], replies: [] })
  assert.equal(replyTo(sent(plain('agent')))?.actor, 'agent')
  assert.equal(replyTo(sent(plain('user'))), undefined)
  assert.equal(replyTo({ kind: 'answer', replies: [plain('agent')] }), undefined) // a review checks an answer
})
