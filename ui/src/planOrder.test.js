import assert from 'node:assert/strict'
import test from 'node:test'
import { shortTitle, actionBar, filterPlans, isOpen, machinesOf, nextSort, percentDone, readFilters, readSort, sections, sortPlans, stateTags, tagsOf, toggleFold, workspaceName, writeQuery, writeSort } from './planOrder.ts'

// An active plan's sub-state, as the server works it out (substate in go/api/server.go).
const substate = (status, yours, done, total) =>
  status !== 'active' ? undefined : yours > 0 ? 'waiting_on_you' : total > 0 && done === total ? 'finished_not_closed' : 'in_progress'

const p = (title, { status = 'active', created = '2026-12-01', updated = '2026-12-01T10:00:00Z', done = 0, total = 0, repo = 'github.com/acme/shop', ws = [], yours = 0, levels = Array(yours).fill('medium'), slug = title, tags, priority = 'medium' } = {}) => ({
  id: title, slug, title, status, tags, priority, created_at: created, updated_at: updated, counts: { completed: done, skipped: 0, done, total, in_progress: 0 },
  stale: false, repo, workspaces: ws.map((b) => ({ slug: b, host: 'mac', machine: { id: `m-${b}`, name: b === 'y' ? 'travel' : 'studio' }, directory: `~/code/shop-${b}`, branch: `feat/${b}`, last_at: updated })),
  yours: levels.map((priority, i) => ({ number: `B${i + 1}`, title: 'Which?', priority })),
  substate: substate(status, levels.length, done, total),
})
const order = (plans, sort) => sortPlans(plans, readSort(`?sort=${sort}`)).map((x) => x.title).join(' ')

test('each column sorts both ways', () => {
  const plans = [
    p('b', { created: '2026-12-01', updated: '2026-12-03T09:00:00.5Z', done: 9, total: 20 }),
    p('C', { created: '2026-12-02', updated: '2026-12-03T09:00:00Z', done: 3, total: 4 }),
    p('a', { created: null, updated: '2026-12-02T09:00:00Z' }),
  ]
  assert.equal(order(plans, 'title'), 'a b C')
  assert.equal(order(plans, '-title'), 'C b a')
  assert.equal(order(plans, 'progress'), 'a b C') // by the share done, not the count
  assert.equal(order(plans, 'created'), 'b C a') // a has no date: last both ways
  assert.equal(order(plans, '-created'), 'C b a')
  assert.equal(order(plans, '-updated'), 'b C a')
})

test('priority sorts the highest first on the first click, and filters', () => {
  const plans = [p('m'), p('l', { priority: 'lowest' }), p('H', { priority: 'highest' }), p('m2'), p('h', { priority: 'high' })]
  assert.deepEqual(nextSort({ column: 'updated', down: true }, 'priority'), { column: 'priority', down: true })
  assert.equal(order(plans, '-priority'), 'H h m m2 l')
  assert.equal(order(plans, 'priority'), 'l m m2 h H')
  const f = readFilters('?priority=high')
  assert.equal(filterPlans(plans, f).map((x) => x.title).join(' '), 'h')
  assert.equal(writeQuery({ column: 'priority', down: true }, f), '?sort=-priority&priority=high')
  assert.equal(readFilters('?priority=urgent').priority, '')
})

test('Attention sorts by what waits on you: the most at highest priority first, then at high, then in all', () => {
  const plans = [
    p('none'),
    p('many', { yours: 5 }),
    p('high', { levels: ['high'] }),
    p('closed', { status: 'completed', levels: ['highest', 'highest'] }), // it waits on no one
    p('highest', { levels: ['highest', 'medium'] }),
    p('paused', { status: 'paused', levels: ['highest', 'highest'] }),
  ]
  assert.deepEqual(nextSort({ column: 'updated', down: true }, 'attention'), { column: 'attention', down: true })
  assert.equal(order(plans, '-attention'), 'paused highest high many none closed')
  const crowd = [p('high', { levels: Array(1001).fill('high') }), p('highest', { levels: ['highest'] })]
  assert.equal(order(crowd, '-attention'), 'highest high', 'however many are at high')
})

test('equal plans keep their order, both ways', () => {
  const plans = [p('x'), p('y'), p('z')]
  assert.equal(order(plans, 'attention'), 'x y z')
  assert.equal(order(plans, '-attention'), 'x y z')
})

test('the sort in the address', () => {
  const newest = { column: 'updated', down: true }
  for (const bad of ['', '?sort=', '?sort=-', '?sort=nope', '?sort=toString']) assert.deepEqual(readSort(bad), newest)
  for (const s of ['?sort=title', '?sort=-updated']) assert.equal(writeSort(readSort(s)), s)
})

test('a click on a column', () => {
  const start = readSort('')
  assert.equal(writeSort(nextSort(start, 'updated')), '?sort=updated')
  assert.equal(writeSort(nextSort(start, 'created')), '?sort=-created')
  assert.equal(writeSort(nextSort(start, 'title')), '?sort=title')
})

test('sections by status: states, then their sub-states, without the empty ones at either level', () => {
  const titles = (s) => s.plans.map((x) => x.title).join(' ')
  const of = (plans) => sections(plans).map((s) => [`${s.key} ${s.title}: ${titles(s)}`, ...(s.subs ?? []).map((u) => `  ${u.key} ${u.title}: ${titles(u)}`)]).flat()
  const plans = [
    p('a', { status: 'completed', done: 2, total: 2 }),
    p('b', { yours: 1, done: 2, total: 2 }), // finished, and a question: it waits on the user
    p('c', { status: 'archived' }),
    p('d', { done: 1, total: 2 }),
    p('e', { done: 3, total: 3 }),
    p('f', { status: 'completed', yours: 1 }), // closed: its question waits on no one
    p('g', { status: 'paused', yours: 1 }), // paused: it has no sub-state
  ]
  assert.deepEqual(of(plans), [
    'active Active: b d e',
    '  active.waiting_on_you Waiting on you: b',
    '  active.in_progress In progress: d',
    '  active.finished_not_closed Finished, not closed: e',
    'paused Paused: g',
    'closed Closed: a c f',
  ])
  assert.deepEqual(of([p('a', { status: 'completed' })]), ['closed Closed: a'])
  assert.deepEqual(of([p('d', { done: 1, total: 2 })]), ['active Active: d', '  active.in_progress In progress: d']) // no empty sub-states
})

test('every state and sub-state folds, in the address; Closed starts folded, and a search opens everything', () => {
  let f = readFilters('')
  assert.deepEqual(['active', 'active.in_progress', 'paused', 'closed'].map((k) => isOpen(k, f)), [true, true, true, false])
  f = { ...f, ...toggleFold('active.in_progress', f) }
  f = { ...f, ...toggleFold('closed', f) }
  assert.deepEqual([isOpen('active.in_progress', f), isOpen('active', f), isOpen('closed', f)], [false, true, true])
  const sort = readSort('')
  assert.equal(writeQuery(sort, f), '?sort=-updated&folded=active.in_progress&opened=closed')
  assert.deepEqual(readFilters(writeQuery(sort, f)), f)
  f = { ...f, ...toggleFold('closed', f) }
  f = { ...f, ...toggleFold('paused', f) }
  assert.deepEqual([isOpen('closed', f), isOpen('paused', f)], [false, false])
  assert.equal(isOpen('closed', { ...f, q: 'csv' }), true)
  assert.equal(isOpen('paused', { ...f, q: 'csv' }), true)
})

test('sections by repo and by workspace', () => {
  const of = (plans, group, ws) => sections(plans, group, ws).map((s) => `${s.title}: ${s.plans.map((x) => x.title).join(' ')}`)
  const plans = [p('a', { repo: 'github.com/acme/web', ws: ['x'] }), p('b', { ws: ['x', 'y'] }), p('c', { repo: null })]
  assert.deepEqual(of(plans, 'repo'), ['github.com/acme/shop: b', 'github.com/acme/web: a', 'No repository: c'])
  assert.deepEqual(of(plans, 'workspace'), ['feat/x: a b', 'feat/y: b', 'No workspace recorded: c'])
  assert.deepEqual(of(plans, 'workspace', 'y'), ['feat/y: b', 'No workspace recorded: c'])
  assert.equal(workspaceName(plans[1].workspaces[1]), 'feat/y in shop-y')
  assert.deepEqual(machinesOf(plans).map((m) => m.name), ['studio', 'travel'])
})

test('find and filter', () => {
  const plans = [
    p('Search autocomplete', { slug: '2026-11-24-search', ws: ['x'], yours: 1 }),
    p('Dark mode', { repo: 'github.com/acme/web', done: 2, total: 2 }),
    p('CSV export', { status: 'completed' }),
    p('Billing', { status: 'paused', yours: 1 }),
    p('Onboarding', { done: 1, total: 3 }),
  ]
  const titles = (q) => filterPlans(plans, readFilters(q)).map((x) => x.title).join(', ')
  assert.equal(titles('?q=SEARCH'), 'Search autocomplete')
  assert.equal(titles('?q=2026-11-24'), 'Search autocomplete')
  assert.equal(titles('?repo=github.com/acme/web'), 'Dark mode')
  assert.equal(titles('?workspace=x'), 'Search autocomplete')
  assert.equal(titles('?machine=m-x'), 'Search autocomplete')
  assert.equal(titles('?machine=m-nope'), '')
  assert.equal(titles('?state=active'), 'Search autocomplete, Dark mode, Onboarding')
  assert.equal(titles('?state=you'), 'Search autocomplete') // not the paused one
  assert.equal(titles('?state=progress'), 'Onboarding')
  assert.equal(titles('?state=finished'), 'Dark mode')
  assert.equal(titles('?state=paused'), 'Billing')
  assert.equal(titles('?state=closed'), 'CSV export')
  assert.equal(titles('?state=nope&group=nope'), 'Search autocomplete, Dark mode, CSV export, Billing, Onboarding')
})

test('filters in the address', () => {
  const sort = readSort('?sort=-updated')
  assert.equal(writeQuery(sort, readFilters('')), '?sort=-updated')
  const f = readFilters('?q=dark mode&repo=github.com/acme/web&state=you&group=repo&workspace=x&machine=m-x')
  assert.deepEqual(readFilters(writeQuery(sort, f)), f)
  assert.equal(readFilters('?group=status').group, 'status')
  const tagged = readFilters('?tags=ui,batch-2,ui&tag_mode=except')
  assert.deepEqual([tagged.tags, tagged.tagMode], [['ui', 'batch-2'], 'except'])
  assert.equal(writeQuery(sort, tagged), '?sort=-updated&tags=ui,batch-2&tag_mode=except')
  assert.deepEqual(readFilters(writeQuery(sort, tagged)), tagged)
  assert.equal(writeQuery(sort, { ...tagged, tags: [] }), '?sort=-updated') // no mode without tags
  assert.equal(readFilters('?tag_mode=nope').tagMode, 'only')
})

test('filter by tags', () => {
  const plans = [p('Index', { tags: ['batch-2', 'self-improve'] }), p('Gepa', { tags: ['self-improve'] }), p('Dark mode', { tags: ['ui'] }), p('Untagged')]
  const titles = (q) => filterPlans(plans, readFilters(q)).map((x) => x.title).join(', ')
  assert.equal(titles('?tags=self-improve'), 'Index, Gepa')
  assert.equal(titles('?tags=ui,batch-2'), 'Index, Dark mode') // any of them
  assert.equal(titles('?tags=batch-2&tag_mode=except'), 'Gepa, Dark mode, Untagged')
  assert.equal(titles('?tags=self-improve,ui&tag_mode=except'), 'Untagged')
  assert.equal(titles('?tags=nope'), '')
  assert.deepEqual(tagsOf(plans), [
    { tag: 'self-improve', count: 2 },
    { tag: 'batch-2', count: 1 },
    { tag: 'ui', count: 1 },
  ])
})

test('the action bar: Change state, then Manage tasks', () => {
  const active = p('a', { done: 1, total: 2 })
  const other = p('b')
  const held = p('c', { status: 'paused' })
  const held2 = p('d', { status: 'paused' })
  const shut = p('e', { status: 'completed' })
  const shut2 = p('f', { status: 'archived' })
  assert.deepEqual(actionBar([active, other]), { state: ['pause', 'close'], note: undefined, tasks: ['update', 'combine'] })
  assert.deepEqual(actionBar([held]), { state: ['resume', 'close'], note: undefined, tasks: ['update', 'spin_off'] })
  assert.deepEqual(actionBar([held, held2]).state, ['resume', 'close'])
  assert.deepEqual(actionBar([active, held, other]), {
    state: ['close'],
    note: '1 is paused: pick only paused plans to resume, or only active ones to pause.',
    tasks: ['update', 'combine'],
  })
  assert.equal(actionBar([active, held, held2]).note, '2 are paused: pick only paused plans to resume, or only active ones to pause.')
  assert.deepEqual(actionBar([shut, shut2]), { state: ['reopen'], tasks: [] }) // closed: only Change state
  assert.deepEqual(actionBar([shut, held]), {
    state: [],
    note: '1 of them is closed: pick only closed plans to reopen them, or only open ones for the rest.',
    tasks: [],
  })
})

test('the action bar with a plan that has a request: Pause and Resume stay, what makes a request goes', () => {
  const request = { slug: '1', kind: 'close', status: 'review', holds: true }
  const asked = { ...p('a', { done: 1, total: 2 }), request }
  const held = { ...p('b', { status: 'paused' }), request }
  const shut = { ...p('c', { status: 'completed' }), request }
  const tail = 'a request already: pick only plans without one to ask for more.'
  assert.deepEqual(actionBar([asked]), { state: ['pause'], note: undefined, tasks: [], asked: `It has ${tail}` })
  assert.deepEqual(actionBar([asked, p('d')]), { state: ['pause'], note: undefined, tasks: [], asked: `1 of them has ${tail}` })
  assert.deepEqual(actionBar([held]).state, ['resume'])
  assert.deepEqual(actionBar([asked, held]), {
    state: [],
    note: '1 is paused: pick only paused plans to resume, or only active ones to pause.',
    tasks: [],
    asked: `2 of them have ${tail}`,
  })
  assert.deepEqual(actionBar([shut, p('d')]), { state: [], tasks: [], asked: `1 of them has ${tail}` })
})

test('the percent done says 100 only when every task is', () => {
  assert.equal(percentDone({ done: 4, total: 20 }), 20)
  assert.equal(percentDone({ done: 199, total: 200 }), 99)
  assert.equal(percentDone({ done: 3, total: 3 }), 100)
  assert.equal(percentDone({ done: 0, total: 5 }), 0)
  assert.equal(percentDone({ done: 0, total: 0 }), undefined)
})

test('the Attention column: a paused plan says so, and its questions are yours as usual', () => {
  const tags = (o) => stateTags(p('x', o)).map((t) => `${t.text} (${t.tone})`)
  assert.deepEqual(tags({ status: 'paused' }), ['Paused (plain)'])
  assert.deepEqual(tags({ status: 'paused', yours: 2 }), ['2 for you (you)', 'Paused (plain)'])
  assert.deepEqual(tags({ yours: 2 }), ['2 for you (you)'])
  assert.deepEqual(tags({ yours: 1 }), ['1 for you (you)'])
  assert.deepEqual(tags({ levels: ['high', 'low', 'highest', 'highest'] }), ['4 for you (you)', '2 highest (plain)', '1 high (plain)'])
  assert.deepEqual(tags({ done: 2, total: 2 }), ['Finished, not closed (plain)'])
  assert.deepEqual(tags({ status: 'completed', yours: 1 }), ['Completed (ok)']) // closed: nothing waits
  assert.deepEqual(tags({ status: 'archived' }), ['Archived (plain)'])
  const stale = (status) => stateTags({ ...p('x', { status }), stale: true }).map((t) => t.text)
  assert.deepEqual([stale('active'), stale('paused')], [['No recent changes'], ['Paused']]) // a paused plan is quiet on purpose
})

test('a title in one short line', () => {
  assert.equal(shortTitle('Gift cards: pay for part of an order: step 1'), 'Gift cards')
  assert.equal(shortTitle('Gift cards at 10:30'), 'Gift cards at 10:30')
})

test('the Your review filter and the review columns, as gad plans list --review has them', () => {
  const review = (human, changes, ai = null, aiChanges = 0) => ({ human_at: human, changes_since_human: changes, ai_at: ai, ai_model: ai && 'opus_5.5', changes_since_ai: aiChanges })
  const plans = [
    { ...p('never'), review: review(null, 0, '2026-12-20T10:00:00Z', 0) },
    { ...p('behind'), review: review('2026-12-19T10:00:00Z', 4, '2026-12-19T10:00:00Z', 4) },
    { ...p('current'), review: review('2026-12-21T10:00:00Z', 0) },
    { ...p('far behind'), review: review('2026-12-18T10:00:00Z', 12) },
    p('old server'), // sends no review: never reviewed
  ]
  const titles = (q) => filterPlans(plans, readFilters(q)).map((x) => x.title).join(', ')
  assert.equal(titles('?review=none'), 'never, old server')
  assert.equal(titles('?review=changed'), 'behind, far behind')
  assert.equal(titles('?review=current'), 'current')
  assert.equal(titles('?review=nope'), 'never, behind, current, far behind, old server')
  const f = readFilters('?review=changed&state=active')
  assert.equal(writeQuery(readSort(''), f), '?sort=-updated&state=active&review=changed')
  assert.deepEqual(readFilters(writeQuery(readSort(''), f)), f)
  // Never reviewed first, then the most changes since; the first click on a column sorts that way.
  assert.equal(nextSort(readSort(''), 'review').down, true)
  assert.equal(order(plans, '-review'), 'never old server far behind behind current')
  assert.equal(order(plans, 'review'), 'current behind far behind never old server')
  assert.equal(order(plans, '-ai_review'), 'current far behind old server behind never')
})
