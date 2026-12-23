import assert from 'node:assert/strict'
import test from 'node:test'
import { aiState, yourState } from './review.ts'

const review = (o) => ({ human_at: null, changes_since_human: 0, ai_at: null, ai_model: null, changes_since_ai: 0, ...o })

test('your pill: not reviewed, changes since, approved; ticked only when nothing changed since', () => {
  assert.deepEqual(yourState(review({})), { text: 'Not reviewed', ticked: false })
  assert.deepEqual(yourState(review({ human_at: '2026-12-20T10:00:00Z', changes_since_human: 4 })), { text: '4 changes since', ticked: false })
  assert.deepEqual(yourState(review({ human_at: '2026-12-20T10:00:00Z', changes_since_human: 1 })), { text: '1 change since', ticked: false })
  assert.deepEqual(yourState(review({ human_at: '2026-12-20T10:00:00Z' })), { text: 'Approved', ticked: true })
})

test("the AI's pill: none and changes since want something of the user, approved doesn't", () => {
  assert.deepEqual([aiState(review({})).text, aiState(review({})).todo], ['No AI review', true])
  const behind = aiState(review({ ai_at: '2026-12-20T10:00:00Z', ai_model: 'opus_5.5', changes_since_ai: 2 }))
  assert.deepEqual([behind.text, behind.todo], ['2 changes since', true])
  assert.match(behind.title, /by opus_5\.5/)
  const done = aiState(review({ ai_at: '2026-12-20T10:00:00Z' }))
  assert.deepEqual([done.text, done.todo, done.title], ['Approved', false, 'Reviewed, with no changes since'])
})

test("the AI's pill while a review request is open: running, then the questions it raised", () => {
  const r = review({ ai_at: '2026-12-20T10:00:00Z' })
  const req = { slug: '31', status: 'review', open_blockers: 0, created_at: '2026-12-22T10:00:00Z' }
  assert.deepEqual([aiState(r, req).text, aiState(r, req).running, aiState(r, req).todo], ['Reviewing', true, false])
  const asked = aiState(r, { ...req, status: 'open', open_blockers: 3 })
  assert.deepEqual([asked.text, asked.raised, asked.todo], ['3 blockers raised', '/requests/31/blockers', true])
  assert.equal(aiState(r, { ...req, status: 'open', open_blockers: 1 }).text, '1 blocker raised')
  // Once its questions are answered, the review times say it again.
  assert.equal(aiState(r, { ...req, status: 'ready', open_blockers: 0 }).text, 'Approved')
})
