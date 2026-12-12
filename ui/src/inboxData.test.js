import assert from 'node:assert/strict'
import test from 'node:test'
import { blockerRows, proposalRows, defaultSort, filterRows, groupRows, nextSort, onTab, readView, sortRows, statusLabel, taskRows, withPriority, writeView } from './inboxData.ts'
import { priorityLabel } from './priority.ts'

// A task, written short: t('1.2', { status: 'in_progress', waits: 1 }).
const t = (slug, { waits = 0, status = 'todo', priority = 'medium', updated_at = '2026-12-05T10:00:00Z', ...more } = {}) => ({
  slug, title: `Do ${slug}`, title_html: '', kind: 'task', status, priority, comments_html: '', anchor: `task_${slug}`, breakdown: [], log: [],
  links_html: '', updated_at, question: null, worked_in: null,
  waits_on: Array.from({ length: waits }, (_, i) => ({ id: `w${i}`, kind: 'task', task: '9.9', text: '9.9', text_html: '', href: '', yours: false })),
  ...more,
})
const q = (slug, { sent_back = '', holds = [], asked_at = '2026-12-05T09:00:00Z', ...more } = {}) =>
  t(slug, { kind: 'question', title: `Keep ${slug}?`, question: { sent_back, holds, asked_at, options: [], status: sent_back ? 'review' : 'open', step: '' }, ...more })
const a = (number, { state = 'open', waits = 0, holds = [], priority = 'medium', asked_at = '2026-12-05T08:00:00Z' } = {}) => ({
  priority,
  status: waits ? 'not_ready' : state === 'open' ? 'open' : state,
  id: `id-${number}`, number, text: `Do ${number} yourself`, state, holds, asked_at, updated_at: asked_at,
  waits_on: Array.from({ length: waits }, () => ({ kind: 'task' })),
})
const plan = (slug, { tasks = [], questions = [], actions = [], repo = 'github.com/me/gad', summaries = {}, tags } = {}) => ({
  slug, title: `Plan ${slug}`, repo, tags, phases: [{ slug: '1', title: 'One', title_html: '', tasks }], questions, actions, summaries,
})

const plans = [
  plan('alpha', {
    tasks: [t('1.1', { status: 'in_progress' }), t('1.2'), t('1.3', { waits: 1, status: 'blocked' }), t('1.4', { status: 'completed' }), t('1.5', { status: 'paused' })],
    questions: [q('B1', { holds: ['1.3'] }), q('B2', { sent_back: 'clarify' }), q('B3', { waits: 1 }), q('B4', { status: 'completed' })],
    actions: [a('B5', { holds: ['1.2', '1.3'] }), a('B6', { state: 'done' }), a('B7', { waits: 1 })],
    summaries: { 'B1': 'Why it matters.', '1.1': 'Build it.' },
    tags: ['ui', 'batch-2'],
  }),
  plan('beta', { tasks: [t('2.1', { priority: 'high', updated_at: '2026-12-05T12:00:00Z' })], questions: [q('B1', { asked_at: '2026-12-05T11:00:00Z' })], repo: null }),
]

test('the blockers waiting on the user', () => {
  const rows = blockerRows({ plans, requests: [] })
  assert.deepEqual(rows.map((r) => r.key), ['alpha:B1', 'alpha:B5', 'beta:B1'], 'sent back, waiting, answered and done ones are left out')
  const [b1, b5] = rows
  assert.equal(b1.href, '/plans/alpha#blockers-B1')
  assert.equal(b5.href, '/plans/alpha#blockers-id-B5', 'an action is found by its id in the Blockers tab')
  assert.deepEqual([b1.holds, b5.holds], [['1.3'], ['1.2', '1.3']])
  assert.deepEqual([b1.summary, b5.summary], ['Why it matters.', ''])
  assert.deepEqual(rows.map(statusLabel), ['Question', 'Action', 'Question'])
  assert.equal(b1.at, '2026-12-05T09:00:00Z', 'a question is dated when it was asked')
})

test('the tasks that are in progress or can start', () => {
  const rows = taskRows(plans)
  assert.deepEqual(rows.map((r) => r.key), ['alpha:1.1', 'alpha:1.2', 'beta:2.1'], 'blocked, finished and paused tasks are left out')
  assert.deepEqual(rows.map(statusLabel), ['⌛ In Progress', '⬜ Can start', '⬜ Can start'])
  assert.equal(rows[0].href, '/plans/alpha#task_1.1')
  assert.equal(rows[0].summary, 'Build it.')
})

test('sorting', () => {
  const blockers = blockerRows({ plans, requests: [] })
  assert.deepEqual(sortRows(blockers, defaultSort('blockers')).map((r) => r.key), ['beta:B1', 'alpha:B1', 'alpha:B5'], 'all medium, so the newest asked first')
  assert.deepEqual(sortRows(blockers, { column: 'holds', down: true }).map((r) => r.key), ['alpha:B5', 'alpha:B1', 'beta:B1'])
  const tasks = taskRows(plans)
  assert.deepEqual(sortRows(tasks, defaultSort('tasks')).map((r) => r.key), ['alpha:1.1', 'alpha:1.2', 'beta:2.1'], 'in progress first')
  assert.deepEqual(sortRows(tasks, { column: 'priority', down: true }).map((r) => r.key), ['beta:2.1', 'alpha:1.1', 'alpha:1.2'], 'high first')
  const five = ['low', 'highest', 'medium', 'lowest', 'high'].map((priority, i) => t(`3.${i}`, { priority }))
  const ranked = sortRows(taskRows([plan('gamma', { tasks: five })]), { column: 'priority', down: true })
  assert.deepEqual(ranked.map((r) => priorityLabel(r.priority)), ['Highest', 'High', 'Medium', 'Low', 'Lowest'])
  assert.deepEqual(sortRows(tasks, { column: 'at', down: true }).map((r) => r.key)[0], 'beta:2.1')
  assert.deepEqual(nextSort({ column: 'at', down: true }, 'at'), { column: 'at', down: false }, 'the same column turns round')
  assert.deepEqual(nextSort({ column: 'at', down: true }, 'title'), { column: 'title', down: false })
  assert.deepEqual(nextSort({ column: 'title', down: false }, 'priority'), { column: 'priority', down: true }, 'highest first')
  assert.deepEqual(nextSort({ column: 'title', down: false }, 'holds'), { column: 'holds', down: true }, 'most held up first')
})

test('a priority changed on a row', () => {
  const change = (rows, key, p) => withPriority({ plans, requests: [] }, rows.find((r) => r.key === key), p)
  const order = (ps) => sortRows(blockerRows(ps), defaultSort('blockers')).map((r) => `${r.key} ${r.priority}`)
  assert.deepEqual(order(change(blockerRows({ plans, requests: [] }), 'alpha:B5', 'high')), ['alpha:B5 high', 'beta:B1 medium', 'alpha:B1 medium'], 'an action goes first')
  assert.deepEqual(order(change(blockerRows({ plans, requests: [] }), 'beta:B1', 'lowest')), ['alpha:B1 medium', 'alpha:B5 medium', 'beta:B1 lowest'], "and only that plan's B1 goes last")
  const tasks = taskRows(change(taskRows(plans), 'alpha:1.2', 'highest').plans)
  assert.deepEqual(tasks.map((r) => r.priority), ['medium', 'highest', 'high'])
  assert.deepEqual(blockerRows({ plans, requests: [] }).map((r) => r.priority), ['medium', 'medium', 'medium'], 'the old plans stay as they were')
})

test('finding and filtering', () => {
  const rows = [...blockerRows({ plans, requests: [] }), ...taskRows(plans)]
  const keys = (f) => filterRows(rows, { q: '', plan: '', repo: '', group: '', tags: [], tagMode: 'only', ...f }).map((r) => r.key)
  assert.deepEqual(keys({ q: 'MATTERS' }), ['alpha:B1'], 'in the description, ignoring case')
  assert.deepEqual(keys({ q: 'plan beta' }), ['beta:B1', 'beta:2.1'], 'in the plan')
  assert.deepEqual(keys({ q: '1.2' }), ['alpha:1.2'], 'by number')
  assert.deepEqual(keys({ plan: 'beta' }), ['beta:B1', 'beta:2.1'])
  assert.deepEqual(keys({ repo: 'github.com/me/gad' }).length, 4)
  assert.deepEqual(keys({ tags: ['cli', 'ui'] }).length, 4, "by the plan's tags, any of them")
  assert.deepEqual(keys({ tags: ['ui'], tagMode: 'except' }), ['beta:B1', 'beta:2.1'], 'an untagged plan is not hidden')
})

test('grouping by plan keeps the sort', () => {
  const groups = groupRows(sortRows(blockerRows({ plans, requests: [] }), defaultSort('blockers')))
  assert.deepEqual(groups.map((g) => [g.resource.slug, g.rows.map((r) => r.number)]), [['beta', ['B1']], ['alpha', ['B1', 'B5']]])
})

test('the view in the address', () => {
  assert.deepEqual(readView(''), { tab: 'blockers', sort: defaultSort('blockers'), q: '', plan: '', repo: '', group: '', tags: [], tagMode: 'only' })
  assert.equal(writeView(readView('')), '/inbox', 'defaults are left out')
  const v = readView('?tab=tasks&sort=priority&q=x&plan=alpha&repo=r&group=plan&tags=ui,cli&tag_mode=except')
  assert.deepEqual(v, { tab: 'tasks', sort: { column: 'priority', down: false }, q: 'x', plan: 'alpha', repo: 'r', group: 'plan', tags: ['ui', 'cli'], tagMode: 'except' })
  assert.equal(writeView(v), '/inbox?tab=tasks&sort=priority&q=x&plan=alpha&repo=r&group=plan&tags=ui,cli&tag_mode=except')
  assert.deepEqual(readView(writeView(v).slice('/inbox'.length)), v, 'round trip')
  assert.deepEqual(readView('?sort=status').sort, defaultSort('blockers'), "a column the tab hasn't is ignored")
  assert.deepEqual(readView('?tab=nope&group=nope'), readView(''))
})

test('a reply that is saved and not sent is still your turn', () => {
  const plan = { slug: 'p', title: 'P', repo: '', summaries: {}, phases: [], questions: [], actions: [{ number: 'B1', id: 'a', text: 'Release', status: 'ready', holds: [] }] }
  assert.deepEqual(blockerRows({ plans: [plan], requests: [] }).map(statusLabel), ['Action · Needs review'])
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
  assert.deepEqual([one, two].map(statusLabel), ['Question', 'Action · Needs review'])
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
  const picked = { ...readView(''), plan: 'request:12' }
  assert.equal(onTab(picked, 'tasks').plan, '', 'a request has no tasks')
  assert.equal(onTab(picked, 'blockers').plan, 'request:12')
  assert.equal(onTab({ ...picked, plan: 'alpha' }, 'tasks').plan, 'alpha')
})

test('Something else instead, saved and not sent, is ready to send, and says so', () => {
  const saved = q('B1')
  Object.assign(saved.question, { sent_back: 'other', status: 'ready' })
  const action = { ...a('B2'), status: 'ready', sent_back: 'other' }
  const rows = blockerRows({ plans: [plan('alpha', { questions: [saved], actions: [action] })], requests: [] })
  assert.deepEqual(rows.map(statusLabel), ['Question · Needs review · Something else instead', 'Action · Needs review · Something else instead'])
})

test('proposalRows: a blocker whose Conversation has a draft proposal, whatever its own state', () => {
  const entry = (status, step) => ({ what: 'proposal', id: 'r', count: 1, undone_at: '', undone_by: '', request: { slug: '7', status, step, updated_at: '' } })
  const said = (kind, e, ...replies) => ({ kind, actor: kind === 'send_back' ? 'user' : 'agent', sent_back: '', created_at: '2026-12-11T15:03:00Z', entry: e, replies })
  const q = (slug, ...replies) => ({ slug, title: `Q ${slug}`, status: 'skipped', question: { status: 'dropped', holds: ['3.2'], replies } })
  const plan = {
    slug: 'p', title: 'P', repo: null, phases: [], summaries: {},
    questions: [q('1.1', said('send_back', null, said('proposed', entry('open', 'draft')))), q('1.2', said('proposed', entry('dropped', null))), q('1.3')],
    actions: [],
  }
  const rows = proposalRows([plan])
  assert.deepEqual(rows.map((r) => [r.number, r.kind, r.holds.join(), r.at]), [['1.1', 'proposal', '3.2', '2026-12-11T15:03:00Z']])
  assert.equal(statusLabel(rows[0]), 'Proposal')
})
