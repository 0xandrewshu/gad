import assert from 'node:assert/strict'
import test from 'node:test'
import { filterPlans, machinesOf, nextSort, readFilters, readSort, sections, sortPlans, tagsOf, workspaceName, writeQuery, writeSort } from './planOrder.ts'

const p = (title, { status = 'active', created = '2026-12-01', updated = '2026-12-01T10:00:00Z', done = 0, total = 0, blockers = 0, repo = 'github.com/acme/shop', ws = [], yours = 0, working = false, slug = title, tags } = {}) => ({
  id: title, slug, title, status, tags, created_at: created, updated_at: updated, counts: { completed: done, skipped: 0, done, total }, open_blockers: blockers,
  stale: false, repo, workspaces: ws.map((b) => ({ slug: b, host: 'mac', machine: { id: `m-${b}`, name: b === 'y' ? 'travel' : 'studio' }, directory: `~/code/shop-${b}`, branch: `feat/${b}`, last_at: updated })),
  yours: Array.from({ length: yours }, (_, i) => ({ number: `B${i + 1}`, kind: 'user_question', title: 'Which?' })), agent_working: working,
})
const order = (plans, sort) => sortPlans(plans, readSort(`?sort=${sort}`)).map((x) => x.title).join(' ')

test('each column sorts both ways', () => {
  const plans = [
    p('b', { created: '2026-12-01', updated: '2026-12-03T09:00:00.5Z', done: 9, total: 20, blockers: 2 }),
    p('C', { created: '2026-12-02', updated: '2026-12-03T09:00:00Z', done: 3, total: 4, blockers: 10 }),
    p('a', { created: null, updated: '2026-12-02T09:00:00Z' }),
  ]
  assert.equal(order(plans, 'title'), 'a b C')
  assert.equal(order(plans, '-title'), 'C b a')
  assert.equal(order(plans, 'progress'), 'a b C') // by the share done, not the count
  assert.equal(order(plans, '-blockers'), 'C b a')
  assert.equal(order(plans, 'created'), 'b C a') // a has no date: last both ways
  assert.equal(order(plans, '-created'), 'C b a')
  assert.equal(order(plans, '-updated'), 'b C a')
})

test('equal plans keep their order, both ways', () => {
  const plans = [p('x'), p('y'), p('z')]
  assert.equal(order(plans, 'blockers'), 'x y z')
  assert.equal(order(plans, '-blockers'), 'x y z')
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

test('sections by status, without the empty ones', () => {
  const of = (plans, group, ws) => sections(plans, group, ws).map((s) => `${s.title}: ${s.plans.map((x) => x.title).join(' ')}`)
  const plans = [
    p('a', { status: 'completed', done: 2, total: 2 }),
    p('b', { yours: 1, done: 2, total: 2 }), // finished, and a question: it waits on the user
    p('c', { status: 'archived' }),
    p('d', { done: 1, total: 2 }),
    p('e', { done: 3, total: 3 }),
    p('f', { status: 'completed', yours: 1 }), // closed: its question waits on no one
  ]
  assert.deepEqual(of(plans), ['Waiting on you: b', 'In progress: d', 'Finished, not closed: e', 'Closed: a c f'])
  assert.deepEqual(of([p('a', { status: 'completed' })]), ['Closed: a'])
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
    p('Search autocomplete', { slug: '2026-11-24-search', ws: ['x'], yours: 1, working: true }),
    p('Dark mode', { repo: 'github.com/acme/web', done: 2, total: 2 }),
    p('CSV export', { status: 'completed', working: true }),
  ]
  const titles = (q) => filterPlans(plans, readFilters(q)).map((x) => x.title).join(', ')
  assert.equal(titles('?q=SEARCH'), 'Search autocomplete')
  assert.equal(titles('?q=2026-11-24'), 'Search autocomplete')
  assert.equal(titles('?repo=github.com/acme/web'), 'Dark mode')
  assert.equal(titles('?workspace=x'), 'Search autocomplete')
  assert.equal(titles('?machine=m-x'), 'Search autocomplete')
  assert.equal(titles('?machine=m-nope'), '')
  assert.equal(titles('?state=you'), 'Search autocomplete')
  assert.equal(titles('?state=finished'), 'Dark mode')
  assert.equal(titles('?state=working'), 'Search autocomplete') // not the closed one
  assert.equal(titles('?state=nope&group=nope'), 'Search autocomplete, Dark mode, CSV export')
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
