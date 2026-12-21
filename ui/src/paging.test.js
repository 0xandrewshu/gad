import assert from 'node:assert/strict'
import test from 'node:test'
import { groupsOn, pageNumbers, pageOf, placeOf, rangeText } from './paging.ts'

test('finds the rows of a page, and stays on the last one when the rows get fewer', () => {
  assert.deepEqual(placeOf(122, 1, 25), { page: 1, last: 5, from: 0, to: 25 })
  assert.deepEqual(placeOf(122, 5, 25), { page: 5, last: 5, from: 100, to: 122 })
  assert.deepEqual(placeOf(50, 5, 25), { page: 2, last: 2, from: 25, to: 50 })
  assert.deepEqual(placeOf(0, 1, 25), { page: 1, last: 1, from: 0, to: 0 })
  assert.equal(pageOf(24, 25), 1)
  assert.equal(pageOf(25, 25), 2)
})

test('says which rows show', () => {
  const said = (total, page) => rangeText(total, placeOf(total, page, 25), ['line', 'lines'])
  assert.equal(said(1, 1), '1 line')
  assert.equal(said(25, 1), '25 lines')
  assert.equal(said(26, 2), '26–26 of 26 lines')
  assert.equal(said(2387, 48), '1,176–1,200 of 2,387 lines')
})

test('offers the pages around this one', () => {
  const said = (page, last) => pageNumbers({ page, last }).map((n) => (n === 'gap' ? '…' : n)).join(' ')
  assert.equal(said(3, 7), '1 2 3 4 5 6 7')
  assert.equal(said(1, 8), '1 2 3 4 5 … 8')
  assert.equal(said(4, 96), '1 2 3 4 5 … 96')
  assert.equal(said(5, 96), '1 … 4 5 6 … 96')
  assert.equal(said(92, 96), '1 … 91 92 93 … 96')
  assert.equal(said(93, 96), '1 … 92 93 94 95 96')
})

test('cuts groups at the page, with the heading of one that goes on', () => {
  const groups = [
    { key: 'a', rows: [1, 2, 3] },
    { key: 'b', rows: [] },
    { key: 'c', rows: [4, 5] },
  ]
  assert.deepEqual(groupsOn(groups, { from: 0, to: 2 }), [{ key: 'a', rows: [1, 2] }])
  assert.deepEqual(groupsOn(groups, { from: 2, to: 4 }), [{ key: 'a', rows: [3] }, { key: 'c', rows: [4] }])
  assert.deepEqual(groupsOn(groups, { from: 4, to: 5 }), [{ key: 'c', rows: [5] }])
})
