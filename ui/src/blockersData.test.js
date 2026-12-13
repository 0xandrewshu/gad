import assert from 'node:assert/strict'
import test from 'node:test'
import { blockerRows, DEFAULT_SORT, filedRows, filterRows, groupRows, kindLabel, nextSort, onePerBlocker, proposalRows, readView, sortRows, withPriority, writeView } from './blockersData.ts'
import { priorityLabel } from './priority.ts'

// A question and an action, written short: q('B1', { holds: ['1.2'] }).
const q = (slug, { sent_back = '', holds = [], waits = 0, status = 'todo', priority = 'medium', asked_at = '2026-12-05T09:00:00Z' } = {}) => ({
  slug, title: `Keep ${slug}?`, kind: 'question', status, priority, updated_at: '2026-12-05T10:00:00Z',
  question: { sent_back, holds, asked_at, options: [], status: sent_back ? 'review' : 'open', step: '' },
  waits_on: Array.from({ length: waits }, (_, i) => ({ id: `w${i}`, kind: 'task', task: '9.9', text: '9.9', text_html: '', href: '', yours: false })),
})
const a = (number, { state = 'open', waits = 0, holds = [], priority = 'medium', asked_at = '2026-12-05T08:00:00Z' } = {}) => ({
  priority,
  status: waits ? 'not_ready' : state === 'open' ? 'open' : state,
  id: `id-${number}`, number, text: `Do ${number} yourself`, state, holds, asked_at, updated_at: asked_at,
  waits_on: Array.from({ length: waits }, () => ({ kind: 'task' })),
})
const plan = (slug, { questions = [], actions = [], repo = 'github.com/me/gad', summaries = {}, tags } = {}) => ({
  slug, title: `Plan ${slug}`, repo, tags, questions, actions, summaries, work: [],
})

const plans = [
  plan('alpha', {
    questions: [q('B1', { holds: ['1.3'] }), q('B2', { sent_back: 'clarify' }), q('B3', { waits: 1 }), q('B4', { status: 'completed' })],
    actions: [a('B5', { holds: ['1.2', '1.3'] }), a('B6', { state: 'done' }), a('B7', { waits: 1 })],
    summaries: { B1: 'Why it matters.' },
    tags: ['ui', 'batch-2'],
  }),
  plan('beta', { questions: [q('B1', { asked_at: '2026-12-05T11:00:00Z' })], repo: null }),
]

test('the blockers waiting on the user', () => {
  const rows = blockerRows({ plans, requests: [] })
  assert.deepEqual(rows.map((r) => r.key), ['alpha:B1', 'alpha:B5', 'beta:B1'], 'sent back, waiting, answered and done ones are left out')
  const [b1, b5] = rows
  assert.equal(b1.href, '/plans/alpha#blockers-B1')
  assert.equal(b5.href, '/plans/alpha#blockers-id-B5', 'an action is found by its id in the Blockers tab')
  assert.deepEqual([b1.holds, b5.holds], [['1.3'], ['1.2', '1.3']])
  assert.deepEqual([b1.summary, b5.summary], ['Why it matters.', ''])
  assert.deepEqual(rows.map(kindLabel), ['Question', 'Action', 'Question'])
  assert.equal(b1.at, '2026-12-05T09:00:00Z', 'a question is dated when it was asked')
})

test('sorting', () => {
  const blockers = blockerRows({ plans, requests: [] })
  assert.deepEqual(sortRows(blockers, DEFAULT_SORT).map((r) => r.key), ['beta:B1', 'alpha:B1', 'alpha:B5'], 'all medium, so the newest asked first')
  assert.deepEqual(sortRows(blockers, { column: 'holds', down: true }).map((r) => r.key), ['alpha:B5', 'alpha:B1', 'beta:B1'])
  const five = ['low', 'highest', 'medium', 'lowest', 'high'].map((priority, i) => q(`B${i}`, { priority }))
  const ranked = sortRows(blockerRows({ plans: [plan('gamma', { questions: five })], requests: [] }), DEFAULT_SORT)
  assert.deepEqual(ranked.map((r) => priorityLabel(r.priority)), ['Highest', 'High', 'Medium', 'Low', 'Lowest'])
  assert.deepEqual(sortRows(blockers, { column: 'at', down: true }).map((r) => r.key)[0], 'beta:B1')
  assert.deepEqual(nextSort({ column: 'at', down: true }, 'at'), { column: 'at', down: false }, 'the same column turns round')
  assert.deepEqual(nextSort({ column: 'at', down: true }, 'title'), { column: 'title', down: false })
  assert.deepEqual(nextSort({ column: 'title', down: false }, 'priority'), { column: 'priority', down: true }, 'highest first')
  assert.deepEqual(nextSort({ column: 'title', down: false }, 'holds'), { column: 'holds', down: true }, 'most held up first')
})

test('a priority changed on a row', () => {
  const change = (rows, key, p) => withPriority({ plans, requests: [] }, rows.find((r) => r.key === key), p)
  const order = (ps) => sortRows(blockerRows(ps), DEFAULT_SORT).map((r) => `${r.key} ${r.priority}`)
  assert.deepEqual(order(change(blockerRows({ plans, requests: [] }), 'alpha:B5', 'high')), ['alpha:B5 high', 'beta:B1 medium', 'alpha:B1 medium'], 'an action goes first')
  assert.deepEqual(order(change(blockerRows({ plans, requests: [] }), 'beta:B1', 'lowest')), ['alpha:B1 medium', 'alpha:B5 medium', 'beta:B1 lowest'], "and only that plan's B1 goes last")
  assert.deepEqual(blockerRows({ plans, requests: [] }).map((r) => r.priority), ['medium', 'medium', 'medium'], 'the old plans stay as they were')
})

test('several rows about one blocker count once', () => {
  const rows = blockerRows({ plans, requests: [{ slug: '12', title: 'Tidy up', blockers: [{ slug: 'B1', title: 'Pick', kind: 'user_question', status: 'open', priority: 'medium', summary: '', created_at: '' }] }] })
  const proposal = { ...rows[0], key: 'alpha:B1:proposal', kind: 'proposal' }
  assert.deepEqual(onePerBlocker([...rows, proposal]).map((r) => r.key), ['alpha:B1', 'alpha:B5', 'beta:B1', 'request:12:B1'], "B1 of each plan and request is its own")
  assert.deepEqual(onePerBlocker([proposal]).map((r) => r.key), ['alpha:B1:proposal'])
})

test('finding and filtering', () => {
  const rows = blockerRows({ plans, requests: [] })
  const keys = (f) => filterRows(rows, { q: '', plan: '', repo: '', group: '', tags: [], tagMode: 'only', ...f }).map((r) => r.key)
  assert.deepEqual(keys({ q: 'MATTERS' }), ['alpha:B1'], 'in the description, ignoring case')
  assert.deepEqual(keys({ q: 'plan beta' }), ['beta:B1'], 'in the plan')
  assert.deepEqual(keys({ q: 'b5' }), ['alpha:B5'], 'by number')
  assert.deepEqual(keys({ plan: 'beta' }), ['beta:B1'])
  assert.deepEqual(keys({ repo: 'github.com/me/gad' }), ['alpha:B1', 'alpha:B5'])
  assert.deepEqual(keys({ tags: ['cli', 'ui'] }), ['alpha:B1', 'alpha:B5'], "by the plan's tags, any of them")
  assert.deepEqual(keys({ tags: ['ui'], tagMode: 'except' }), ['beta:B1'], 'an untagged plan is not hidden')
})

test('grouping by plan keeps the sort', () => {
  const groups = groupRows(sortRows(blockerRows({ plans, requests: [] }), DEFAULT_SORT))
  assert.deepEqual(groups.map((g) => [g.resource.slug, g.rows.map((r) => r.number)]), [['beta', ['B1']], ['alpha', ['B1', 'B5']]])
})

test('the view in the address', () => {
  assert.deepEqual(readView(''), { sort: DEFAULT_SORT, q: '', plan: '', repo: '', group: '', tags: [], tagMode: 'only' })
  assert.equal(writeView(readView('')), '/blockers', 'defaults are left out')
  const v = readView('?sort=priority&q=x&plan=alpha&repo=r&group=plan&tags=ui,cli&tag_mode=except')
  assert.deepEqual(v, { sort: { column: 'priority', down: false }, q: 'x', plan: 'alpha', repo: 'r', group: 'plan', tags: ['ui', 'cli'], tagMode: 'except' })
  assert.equal(writeView(v), '/blockers?sort=priority&q=x&plan=alpha&repo=r&group=plan&tags=ui,cli&tag_mode=except')
  assert.deepEqual(readView(writeView(v).slice('/blockers'.length)), v, 'round trip')
  assert.deepEqual(readView('?sort=status').sort, DEFAULT_SORT, "a column there isn't is ignored")
  assert.deepEqual(readView('?group=nope'), readView(''))
})

test('a reply that is saved and not sent is still your turn', () => {
  const plan = { slug: 'p', title: 'P', repo: '', summaries: {}, questions: [], actions: [{ number: 'B1', id: 'a', text: 'Release', status: 'ready', holds: [] }] }
  assert.deepEqual(blockerRows({ plans: [plan], requests: [] }).map(kindLabel), ['Action · Needs review'])
})

test("requests' blockers beside the plans'", () => {
  const b = (slug, more = {}) => ({ slug, title: `Pick ${slug}`, kind: 'user_question', status: 'open', priority: 'medium', summary: '', created_at: '2026-12-05T10:00:00Z', ...more })
  const data = {
    plans,
    requests: [{ slug: '12', title: 'Tidy up', repos: ['github.com/me/gad'], tags: ['cli'], blockers: [b('B1', { priority: 'high' }), b('B2', { kind: 'user_action', status: 'ready' })] }, { slug: '13', title: 'Explain it', blockers: [b('B1')] }],
  }
  const rows = blockerRows(data)
  const keys = (rs) => rs.map((r) => r.key)
  assert.deepEqual(keys(rows), ['alpha:B1', 'alpha:B5', 'beta:B1', 'request:12:B1', 'request:12:B2', 'request:13:B1'])
  const [one, two] = rows.slice(3)
  assert.equal(one.href, '/requests/12/blockers#B1')
  assert.deepEqual([one.resource.href, one.holds], ['/requests/12', ['The request']])
  assert.deepEqual([one, two].map(kindLabel), ['Question', 'Action · Needs review'])
  const find = (f) => keys(filterRows(rows, { ...readView(''), ...f }))
  assert.deepEqual(find({ plan: 'request:12' }), ['request:12:B1', 'request:12:B2'])
  assert.deepEqual(find({ q: 'tidy' }), ['request:12:B1', 'request:12:B2'])
  assert.deepEqual(find({ repo: 'github.com/me/gad' }), ['alpha:B1', 'alpha:B5', 'request:12:B1', 'request:12:B2'], "its plans' repos")
  assert.deepEqual(find({ tags: ['cli'] }), ['request:12:B1', 'request:12:B2'], "its plans' tags")
  assert.deepEqual(keys(sortRows(rows, { column: 'type', down: true })).slice(0, 3), ['request:13:B1', 'request:12:B1', 'request:12:B2'], 'by type, then by title')
  assert.deepEqual(groupRows(rows).map((g) => g.resource.key), ['alpha', 'beta', 'request:12', 'request:13'])
  const after = withPriority(data, one, 'lowest')
  assert.deepEqual(after.requests.map((r) => r.blockers.map((x) => x.priority)), [['lowest', 'medium'], ['medium']])
  assert.equal(after.plans, plans)
})

test('Something else instead, saved and not sent, is ready to send, and says so', () => {
  const saved = q('B1')
  Object.assign(saved.question, { sent_back: 'other', status: 'ready' })
  const action = { ...a('B2'), status: 'ready', sent_back: 'other' }
  const rows = blockerRows({ plans: [plan('alpha', { questions: [saved], actions: [action] })], requests: [] })
  assert.deepEqual(rows.map(kindLabel), ['Question · Needs review · Something else instead', 'Action · Needs review · Something else instead'])
})

test('proposalRows: a blocker whose Conversation has a draft proposal, whatever its own state', () => {
  const entry = (status, step) => ({ what: 'proposal', id: 'r', count: 1, undone_at: '', undone_by: '', request: { slug: '7', status, step, updated_at: '' } })
  const said = (kind, e, ...replies) => ({ kind, actor: kind === 'send_back' ? 'user' : 'agent', sent_back: '', created_at: '2026-12-11T15:03:00Z', entry: e, replies })
  const q = (slug, ...replies) => ({ slug, title: `Q ${slug}`, status: 'skipped', question: { status: 'dropped', holds: ['3.2'], replies } })
  const plan = {
    slug: 'p', title: 'P', repo: null, summaries: {},
    questions: [q('1.1', said('send_back', null, said('proposed', entry('open', 'draft')))), q('1.2', said('proposed', entry('dropped', null))), q('1.3')],
    actions: [],
  }
  const rows = proposalRows([plan])
  assert.deepEqual(rows.map((r) => [r.number, r.kind, r.holds.join(), r.at]), [['1.1', 'proposal', '3.2', '2026-12-11T15:03:00Z']])
  assert.equal(kindLabel(rows[0]), 'Proposal')
})

test('what an agent is reading isn’t the user’s yet, and has rows of its own', () => {
  const work = (task) => ({ task, kind: 'filed', live: true, ahead: 0, stages: [] })
  const filed = { status: 'not_ready', step: 'checking' }
  const question = q('B1')
  const action = a('B2')
  const p = { ...plan('alpha', { questions: [{ ...question, question: { ...question.question, ...filed } }, q('B3')], actions: [{ ...action, ...filed }] }), work: [work('B1'), work('B2'), work('B3')] }
  assert.deepEqual(blockerRows({ plans: [p], requests: [] }).map((r) => r.number), ['B3'])
  assert.deepEqual(filedRows([p]).map((r) => `${r.number} ${r.kind} ${r.work.task}`), ['B1 question B1', 'B2 action B2']) // B3 is the user's by now
  assert.deepEqual(filterRows(filedRows([p]), { q: 'yourself', plan: '', repo: '', tags: [], tagMode: 'any' }).map((r) => r.number), ['B2'])
})
