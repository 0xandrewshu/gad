import assert from 'node:assert/strict'
import test from 'node:test'
import { blockersOf } from './needs.ts'
import { underHeading, atWork, conversation, waitingProposals, withUndos, countOnYou, groupsOf, replyTo, sends, statusOf, statusText, toSubmit, newestFirst, replacedBy, replaces } from './status.ts'

const task = (slug, more = {}) => ({ slug, title: slug, title_html: '', kind: 'task', status: 'todo', waits_on: [], question: null, ...more })
// A question is written short: what's different from an open one.
const q = (slug, { status = 'todo', waits_on = [], qstatus = waits_on.length ? 'not_ready' : 'open', ...question } = {}) =>
  task(slug, { kind: 'question', status, waits_on, question: { status: qstatus, step: '', sent_back: '', submit: '', answer: null, holds: [], options: [], replies: [], ...question } })
const said = (kind, ...replies) => ({ kind, replies: replies.map((r) => ({ kind: r, questions: [], replies: [] })) })
const reviewed = (verdict, ...questions) => ({ ...answered, qstatus: 'done', submit: '', replies: [{ kind: 'answer', replies: [{ kind: 'review', verdict, questions, replies: [] }] }] })
const run = (slug, state, more) => ({ task: slug, state, started_at: '', problem: '', detail: '', ...more })
const page = (tasks, runs = [], off = '', started = [], work = [], copied = []) => ({ started, reviews: [], slug: 'demo', status: 'active', phases: [{ tasks: tasks.filter((t) => !t.question) }], questions: tasks.filter((t) => t.question), actions: tasks.flatMap((t) => t.waits_on.filter((w) => w.yours).map((w) => ({ ...w, state: 'open', status: 'open', step: '', submit: '', holds: [t.slug], waits_on: [], replies: [] }))), agent: { off, where: '', max: 2, reviewer: true, runs, copied, work, batch: null } })
const status = (p, slug, now) => {
  const { you, later } = blockersOf(p)
  return statusText(statusOf(p, [...you, ...later].find((b) => b.key === slug)), now)
}

const back = { qstatus: 'ready', sent_back: 'clarify', submit: 'clarify', replies: [said('send_back')] }
const sent = { ...back, qstatus: 'review' }
const answered = { status: 'completed', qstatus: 'ready', submit: 'review', replies: [said('answer')] }
const reviewing = { ...answered, qstatus: 'review' }

test('whose turn it is', () => {
  const one = (more, runs, off) => status(page([q('1.1', more)], runs, off), '1.1', Date.parse('2026-12-03T10:00:14Z'))
  const running = run('1.1', 'running', { started_at: '2026-12-03T10:00:00Z' })
  assert.equal(one(), 'Ready for you')
  assert.equal(one({ replies: [said('send_back', 'rewrite')] }), 'Ready for you · rewritten')
  assert.equal(one({ replies: [said('send_back', 'rewrite'), said('answer')] }), 'Ready for you') // answered, then reset
  assert.equal(one({ replies: [said('send_back')] }, [run('1.1', 'changed')]), 'Ready for you · changed')
  assert.equal(one({ replies: [said('raised')] }), 'Ready for you · new')
  assert.equal(one({ status: 'completed', step: 'failed', submit: 'review', replies: [said('answer')] }), 'Ready for you · agent failed')

  assert.equal(one(answered), 'Needs review')
  assert.equal(one(reviewing), 'With an agent')
  assert.equal(one({ ...reviewing, submit: '' }), 'With an agent · for the next agent')
  assert.equal(one(reviewing, [running]), 'With an agent · writing 0:14')
  assert.equal(one(answered, [run('1.1', 'waiting')]), 'With an agent · queued')
  assert.equal(one(reviewed('fine')), 'Done')
  assert.equal(one(reviewed('concern', '1.1B', '1.1C')), 'Done · raised 1.1B and 1.1C')
  assert.equal(one(reviewed('concern')), 'Done · concern')
  assert.equal(one({ status: 'skipped', qstatus: 'dropped' }), 'Dropped')

  assert.equal(one(back), 'Needs review · asked to clarify')
  assert.equal(one(sent, [running]), 'With an agent · writing 0:14')
  assert.equal(one({ qstatus: 'review', sent_back: 'changes' }), 'With an agent · for the next agent') // one that can write
})

test('a plan that is closed takes no answers', () => {
  const p = { ...page([q('1.1'), q('1.2', back), q('1.3', reviewed('fine')), q('1.4', { waits_on: [{ task: '1.1' }], status: 'blocked' })]), status: 'archived' }
  const blockers = blockersOf(p)
  assert.deepEqual(groupsOf(p, blockers).map((g) => [g.title, g.items.map((b) => b.key)]), [['Done', ['1.3']], ['Closed', ['1.1', '1.2', '1.4']]])
  assert.equal(status(p, '1.1'), 'Not open for answers')
  assert.equal(countOnYou(p, blockers), 0)
})

test('a paused plan takes answers and sends them, as an active one does', () => {
  const seen = (planStatus) => {
    const p = { ...page([q('1.1'), q('1.2', answered)]), status: planStatus }
    const blockers = blockersOf(p)
    return { open: status(p, '1.1'), toSend: toSubmit(p, blockers).map((b) => b.key), sends: sends(p, blockers) }
  }
  assert.deepEqual(seen('paused'), seen('active'))
  assert.deepEqual(seen('paused').toSend, ['1.2'])
})

test('a question that another session has', () => {
  const elsewhere = [{ task: '1.1', where: '~/code/shop on main', started_at: '2026-12-03T09:00:00Z' }]
  const taken = (what, runs) => page([q('1.1', what)], runs, '', elsewhere)
  assert.equal(status(taken(sent), '1.1'), 'With an agent · an agent has it')
  assert.equal(status(taken(reviewing), '1.1'), 'With an agent · an agent has it')
  assert.equal(status(taken(sent, [run('1.1', 'waiting')]), '1.1'), 'With an agent · queued') // the user started another
  assert.deepEqual(toSubmit(taken(sent), blockersOf(taken(sent))), [])
})

test('an action', () => {
  const p = page([task('2.1', { status: 'blocked', waits_on: [{ id: 'z', kind: 'user_action', yours: true, task: '', text: 'release' }] })])
  const at = (state, stored) => {
    Object.assign(p.actions[0], { state, status: stored })
    const b = blockersOf(p)
    return [status(p, 'z'), groupsOf(p, b)[0].title, countOnYou(p, b)]
  }
  assert.deepEqual(at('open', 'open'), ['Ready for you', 'Ready for you', 1])
  assert.deepEqual(at('done', 'ready'), ['Needs review', 'Needs review', 1])
  assert.deepEqual(at('done', 'done'), ['Done', 'Done', 0])
  assert.deepEqual(at('dropped', 'dropped'), ['Dropped', 'Dropped', 0])
})

test('a question that waits, and was sent back', () => {
  const waiting = { status: 'blocked', waits_on: [{ id: 'x', kind: 'task', task: '2.1', text: '2.1' }] }
  const p = page([q('1.1', { ...waiting, ...back }), q('1.2', { ...waiting, replies: [said('send_back', 'rewrite')] }), task('2.1')])
  const b = blockersOf(p)
  assert.equal(status(p, '1.1'), 'Needs review · asked to clarify')
  assert.deepEqual(groupsOf(p, b).map((g) => `${g.title}: ${g.items.map((x) => x.key).join(' ')}`), ['Needs review: 1.1', 'Not ready: 1.2'])
  assert.deepEqual([toSubmit(p, b).map((x) => x.key), b.open], [['1.1'], 1])
})

test('where no agent can be started', () => {
  assert.equal(status(page([q('1.1', sent)], [], 'not_installed'), '1.1'), 'With an agent · for the next agent')
  assert.equal(status(page([q('1.1', answered)], [], 'other_repo'), '1.1'), 'Needs review')
})

test('the list and the batch', () => {
  const p = page(
    [
      q('1.1', reviewed('fine')), q('1.2', answered), q('1.3'), q('1.4', back), q('1.5', sent), q('1.6', answered),
      q('1.7', { status: 'blocked', waits_on: [{ id: 'x', kind: 'task', task: '2.1', text: '2.1' }] }),
      task('2.1', { waits_on: [{ id: 'y', kind: 'external', task: '', text: 'a release' }, { id: 'z', kind: 'user_action', yours: true, task: '', text: 'say yes' }], status: 'blocked' }),
    ],
    [run('1.5', 'running')],
  )
  const b = blockersOf(p)
  assert.deepEqual(groupsOf(p, b).map((g) => `${g.title}: ${g.items.map((x) => x.key).join(' ')}`), [
    'Ready for you: 1.3 z', 'Needs review: 1.2 1.4 1.6', 'With an agent: 1.5', 'Not ready: 1.7', 'Outside this plan: y', 'Done: 1.1',
  ])
  assert.equal(countOnYou(p, b), 5) // Ready for you and Needs review
  assert.deepEqual(toSubmit(p, b).map((x) => x.key), ['1.2', '1.4', '1.6'])
})

test('a question that waits for the agents of the shared database this one is a copy of', () => {
  const p = page([q('1.1', sent), q('1.2', reviewing), q('1.3', { qstatus: 'not_ready', step: 'checking' }), q('1.4', back)], [], '', [], [], ['1.1', '1.3'])
  assert.deepEqual(['1.1', '1.2', '1.3'].map((n) => status(p, n)), ['With an agent · waits in the shared gad', 'With an agent', 'Waits in the shared gad'])
  assert.deepEqual(toSubmit(p, blockersOf(p)).map((b) => b.key), ['1.2', '1.4'])
})

test('the button says what it does', () => {
  const button = (...questions) => {
    const p = page(questions)
    return sends(p, blockersOf(p))
  }
  const [a, b, c] = ['1.1', '1.2', '1.3']
  assert.deepEqual(button(q(a, answered), q(b, back), q(c, answered)), {
    label: 'Submit 3 answers to agent',
    text: 'An agent replies to 1.2. An agent checks your answers to 1.1 and 1.3, and the work that waits starts once it has. Uses your Claude plan’s limits.',
  })
  assert.equal(button(q(a, answered)).label, 'Submit 1 answer to agent')
  assert.match(button(q(a, answered)).text, /checks your answer to 1\.1,/)
  assert.equal(button(q(a, answered), q(b, answered)).label, 'Submit 2 answers to agent')
  assert.match(button(q(a, back), q(b, back), q(c, back)).text, /replies to 3 questions\./)
  assert.deepEqual(button(q(a)), { label: 'Submit to agent', text: 'There’s nothing to send.' })
})

test("an agent's plain reply to a question sent back is its reply; the user's own isn't", () => {
  const sent = (...replies) => ({ kind: 'send_back', replies })
  const plain = (actor) => ({ kind: 'comment', actor, questions: [], replies: [] })
  assert.equal(replyTo(sent(plain('agent')))?.actor, 'agent')
  assert.equal(replyTo(sent(plain('user'))), undefined)
  assert.equal(replyTo({ kind: 'answer', replies: [plain('agent')] }), undefined) // a review checks an answer
})

test('newestFirst: by the time each shows, and what has none is newest', () => {
  const c = (id, actor, created_at, updated_at = created_at) => ({ id, actor, created_at, updated_at })
  const thread = [c('changed', 'user', '1', '4'), c('agent', 'agent', '2', '9'), c('note', 'user', '3'), c('untimed', 'user', '')]
  assert.deepEqual(newestFirst(thread).map((x) => x.id), ['untimed', 'changed', 'note', 'agent'])
})

test('closed ones say when, and the last closed comes first', () => {
  const closed = (slug, resolved_at) => q(slug, { ...reviewed('fine'), resolved_at })
  const p = page([closed('1.1', '2026-12-03T09:00:00Z'), closed('1.2', '2026-12-03T10:00:00Z')])
  const { you, later, outside } = blockersOf(p)
  const [done] = groupsOf(p, { you, later, outside })
  assert.deepEqual(done.items.map((b) => b.key), ['1.2', '1.1'])
  assert.match(statusOf(p, done.items[0]).text, /^Done, at .*\d:\d\d [AP]M$/)
})

test('Something else instead: its words, and what Submit does with it', () => {
  const other = { qstatus: 'ready', sent_back: 'other', submit: 'other', replies: [said('send_back')] }
  const one = (more, runs) => status(page([q('1.1', more)], runs), '1.1', Date.parse('2026-12-03T10:00:14Z'))
  assert.equal(one(other), 'Needs review · something else asked')
  assert.equal(one({ ...other, qstatus: 'review' }, [run('1.1', 'running', { started_at: '2026-12-03T10:00:00Z' })]), 'With an agent · writing 0:14')
  const p = page([q('1.1', other), q('1.2', back)])
  assert.equal(sends(p, blockersOf(p)).text, 'An agent replies to 1.2. An agent does what you asked on 1.1. Uses your Claude plan’s limits.')
  // An action takes it too.
  const a = page([task('2.1', { status: 'blocked', waits_on: [{ id: 'z', kind: 'user_action', yours: true, task: '', text: 'release' }] })])
  Object.assign(a.actions[0], { status: 'ready', sent_back: 'other', submit: 'other' })
  assert.equal(status(a, 'z'), 'Needs review · something else asked')
})

test('conversation: entries come out from under the note they answer', () => {
  const c = (id, entry = null, ...replies) => ({ id, entry, replies })
  const thread = [c('note', null, c('reply'), c('changed', { what: 'change' }), c('more', null, c('proposed', { what: 'proposal' })))]
  const got = conversation(thread)
  assert.deepEqual(got.map((x) => x.id), ['note', 'changed', 'proposed'])
  assert.deepEqual(got[0].replies.map((x) => x.id), ['reply', 'more'])
  assert.deepEqual(got[0].replies[1].replies, [])
  // A reply written under an entry stands beside it, since an entry shows none.
  const asked = conversation([c('changed', { what: 'change' }, c('why?', null, c('because')))])
  assert.deepEqual(asked.map((x) => `${x.id}:${x.replies.map((r) => r.id)}`), ['changed:', 'why?:because'])
})

test('withUndos: an Undone entry for each change taken back, dated and signed by the undo', () => {
  const at = '2026-12-11T15:11:00Z'
  const changed = (id, undone_at = '', undone_by = '') => ({ id, kind: 'changed', actor: 'agent', created_at: at, updated_at: at, entry: { undone_at, undone_by } })
  const got = withUndos([changed('a'), changed('b', '2026-12-11T15:40:00Z', 'user')])
  assert.deepEqual(got.map((c) => `${c.id} ${c.kind} ${c.actor} ${c.created_at}`), [`a changed agent ${at}`, `b changed agent ${at}`, 'b:undone undone user 2026-12-11T15:40:00Z'])
})

test('after a note for Something else instead: for your note, an agent changed nothing, and proposals count', () => {
  const draft = { request: { status: 'open', step: 'draft' } }
  const note = (...replies) => ({ kind: 'send_back', actor: 'user', sent_back: 'other', created_at: '', entry: null, replies })
  const entry = (kind, e = {}) => ({ kind, actor: 'agent', sent_back: '', created_at: '', entry: { request: null, ...e }, replies: [] })
  const one = (more) => status(page([q('1.1', more)]), '1.1')
  assert.equal(one({ status: 'skipped', qstatus: 'dropped', replies: [note(entry('changed'))] }), 'Dropped · for your note')
  assert.equal(one({ replies: [note(entry('unchanged'))] }), 'Ready for you · an agent changed nothing')
  // A newer answer isn't a note, so the old run's entry says nothing of it.
  assert.equal(one({ qstatus: 'ready', status: 'completed', submit: 'review', replies: [note(entry('unchanged')), { kind: 'answer', actor: 'user', sent_back: '', replies: [] }] }), 'Needs review')
  const p = page([q('1.1', { status: 'skipped', qstatus: 'dropped', replies: [note(entry('changed'), entry('proposed', draft))] }), q('1.2', { status: 'skipped', qstatus: 'dropped', replies: [note(entry('proposed', { request: { status: 'dropped', step: '' } }))] })])
  assert.equal(countOnYou(p, blockersOf(p)), 1)
  assert.deepEqual(waitingProposals(p.questions[0].question.replies).map((c) => c.kind), ['proposed'])
})

test('what agents are at work on: runs here, and any other server’s, but not what ended', () => {
  const a = {
    runs: [{ task: '1.1', state: 'running' }, { task: '1.2', state: 'failed' }],
    work: [{ task: '1.1', kind: 'review', live: true }, { task: '1.2', kind: 'review', live: false }, { task: 'B3', kind: 'filed', live: true }],
  }
  assert.deepEqual(atWork(a), ['1.1', '1.1 review', 'B3 filed'])
})

test('one that a second agent is reading before it’s the user’s', () => {
  const stage = (stage) => [{ task: '1.1', kind: 'filed', live: true, ahead: 0, stages: [{ stage, started_at: '2026-12-03T10:00:00Z' }] }]
  const p = (work) => page([q('1.1', { qstatus: 'not_ready', step: 'checking' }), q('1.2')], [], '', [], work)
  const one = (work) => status(p(work), '1.1', Date.parse('2026-12-03T10:00:22Z'))
  assert.equal(one([]), 'Queued')
  assert.equal(one(stage('checking')), 'Reviewing 0:22')
  assert.equal(one(stage('rewriting')), 'Rewriting 0:22')
  const now = p(stage('checking'))
  const blockers = blockersOf(now)
  assert.equal(countOnYou(now, blockers), 1) // only 1.2
  assert.equal(blockers.open, 1)
  assert.deepEqual(groupsOf(now, blockers).map((g) => `${g.turn} ${g.title}: ${g.items.map((b) => b.key)}`), ['you Ready for you: 1.2', 'filed Reviewing: 1.1'])
  assert.equal(blockers.you.length, 2) // it can be answered already
})

test('the stages of a run, beside its turn', () => {
  const work = [{ task: '1.1', kind: 'clarify', live: true, ahead: 2, stages: [{ stage: 'queued', started_at: 't' }] }]
  assert.equal(status(page([q('1.1', sent)], [], '', [], work), '1.1'), 'With an agent · queued, 2 ahead')
  const s = statusOf(page([q('1.1', sent)], [], '', [], work), blockersOf(page([q('1.1', sent)])).you[0])
  assert.equal(underHeading(s).text, 'Queued, 2 ahead')
})

test('one that took another’s place, and that one', () => {
  const old = q('1.1', { status: 'skipped', qstatus: 'dropped', sent_back: '' })
  old.comments_html = 'Dropped: replaced by B6: It didn’t say: which copy.'
  const p = page([old, q('B6')])
  assert.equal(status(p, '1.1'), 'Dropped · replaced by B6')
  assert.equal(status(p, 'B6'), 'Ready for you · replaces 1.1')
  assert.deepEqual(replacedBy(p, '1.1'), { number: 'B6', href: '#blockers-B6', why: 'It didn’t say: which copy.' })
  assert.deepEqual([replaces(p, 'B6').number, replaces(p, '1.1'), replacedBy(p, 'B6')], ['1.1', undefined, undefined])
  // An action's outcome has no "Dropped:", which its state says. What the user wrote on one that's done isn't a link.
  const act = { number: 'B1', id: 'b1', state: 'dropped', status: 'dropped', step: '', submit: '', holds: [], waits_on: [], replies: [], outcome_html: 'replaced by B6: The steps were gone.' }
  const acts = { ...page([q('B6')]), actions: [act] }
  assert.deepEqual(replacedBy(acts, 'B1'), { number: 'B6', href: '#blockers-B6', why: 'The steps were gone.' })
  assert.equal(replaces(acts, 'B6').number, 'B1')
  assert.equal(replacedBy({ ...acts, actions: [{ ...act, state: 'done' }] }, 'B1'), undefined)
  assert.equal(status(page([old, q('B6', { replies: [said('answer')], qstatus: 'ready', submit: 'review' })]), 'B6'), 'Needs review')
})
