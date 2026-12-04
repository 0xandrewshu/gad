import assert from 'node:assert/strict'
import test from 'node:test'
import { nextSort, readSort, sections, sortPlans, writeSort } from './planOrder.ts'

const p = (title, { status = 'active', created = '2026-12-01', updated = '2026-12-01T10:00:00Z', done = 0, total = 0, blockers = 0 } = {}) => ({
  id: title, slug: title, title, status, created_at: created, updated_at: updated, counts: { completed: done, skipped: 0, done, total }, open_blockers: blockers,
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
  const newest = { column: 'created', down: true }
  for (const bad of ['', '?sort=', '?sort=-', '?sort=nope', '?sort=toString']) assert.deepEqual(readSort(bad), newest)
  for (const s of ['?sort=title', '?sort=-updated']) assert.equal(writeSort(readSort(s)), s)
})

test('a click on a column', () => {
  const start = readSort('')
  assert.equal(writeSort(nextSort(start, 'created')), '?sort=created')
  assert.equal(writeSort(nextSort(start, 'updated')), '?sort=-updated')
  assert.equal(writeSort(nextSort(start, 'title')), '?sort=title')
})

test('sections by status, without the empty ones', () => {
  const of = (plans) => sections(plans).map((s) => `${s.title}: ${s.plans.map((x) => x.title).join(' ')}`)
  assert.deepEqual(of([p('a', { status: 'completed' }), p('b'), p('c', { status: 'shelved' }), p('d')]), ['Active: b d', 'Completed: a', 'Shelved: c'])
  assert.deepEqual(of([p('a', { status: 'completed' })]), ['Completed: a'])
})
