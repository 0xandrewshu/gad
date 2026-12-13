import assert from 'node:assert/strict'
import test from 'node:test'
import { batchText, modelName, reviewText, stageText, stepsOf } from './runs.ts'

const at = (s) => new Date(Date.UTC(2026, 11, 12, 10, 0, s)).toISOString()
const stage = (stage, from, to, more = {}) => ({
  stage, model: stage === 'queued' ? '' : 'claude-opus-5-5', effort: stage === 'queued' ? '' : 'high', started_at: at(from), ended_at: to === undefined ? '' : at(to),
  outcome: to === undefined ? '' : 'done', note: '', ...more,
})
const work = (stages, more = {}) => ({ task: 'B3', kind: 'clarify', live: stages.some((s) => !s.ended_at), ahead: 0, until: '', stages, review: '', why: '', reply: '', first: '', ...more })
const names = (w, reviewer) => stepsOf(w, reviewer).map((s) => `${s.name}${s.time && ` ${s.time}`} ${s.state}`)

test('where a run is, in the words that every page uses', () => {
  assert.deepEqual(stageText(work([], { live: true })), { text: 'queued' }) // filed, and no server has taken it yet
  assert.deepEqual(stageText(work([stage('queued', 0)], { ahead: 2 })), { text: 'queued, 2 ahead' })
  const wait = stage('queued', 0, 5)
  assert.deepEqual(stageText(work([wait, stage('drafting', 5)])), { text: 'writing', since: at(5) })
  assert.equal(stageText(work([wait, stage('drafting', 5)], { kind: 'review' })).text, 'going over your answer')
  assert.equal(stageText(work([wait, stage('drafting', 5, 9), stage('checking', 9)])).text, 'reviewing')
  assert.equal(stageText(work([wait, stage('drafting', 5, 9), stage('checking', 9, 12), stage('rewriting', 12)])).text, 'rewriting')
})

test('the steps of a run', () => {
  const wait = stage('queued', 0, 20)
  const wrote = stage('drafting', 20, 36)
  const flagged = stage('checking', 36, 55, { outcome: 'flagged', note: 'It doesn’t say where.' })
  assert.deepEqual(names(work([wait, stage('drafting', 20)]), true), ['Writing now', 'Review next'])
  assert.deepEqual(names(work([wait, stage('drafting', 20)]), false), ['Writing now'])
  assert.deepEqual(names(work([wait, wrote, stage('checking', 36)]), true), ['Wrote 0:16 done', 'Reviewing now'])
  assert.deepEqual(names(work([wait, wrote, flagged, stage('rewriting', 55)]), true), ['Wrote 0:16 done', 'Reviewed 0:19 done', 'Rewriting now', 'Review next'])
  assert.deepEqual(names(work([wait, wrote, flagged, stage('rewriting', 55, 69), stage('checking', 69, 90, { outcome: 'passed' })]), true), [
    'Queued 0:20 done', 'Wrote 0:16 done', 'Reviewed 0:19 done', 'Rewrote 0:14 done', 'Reviewed again 0:21 done',
  ])
  assert.deepEqual(names(work([stage('queued', 0, 0), stage('drafting', 0, 9, { outcome: 'stopped' })], { kind: 'review' })), ['Writing 0:09 failed'])
  const failed = stepsOf(work([wrote, stage('checking', 36, 40, { outcome: 'failed', note: 'too slow' })]), true)[1]
  assert.deepEqual([failed.name, failed.state, failed.note, failed.by], ['Review', 'failed', 'too slow', 'Opus 5.5, high'])
})

test('a model by its name', () => {
  assert.equal(modelName('claude-opus-5-5'), 'Opus 5.5')
  assert.equal(modelName('claude-haiku-4-5-20251001'), 'Haiku 4.5')
  assert.equal(modelName('claude-fable-5'), 'Fable 5')
  assert.equal(modelName('opus'), 'opus')
  assert.equal(modelName(''), '')
})

test('what a review did', () => {
  assert.deepEqual(reviewText(work([])), { text: '', warn: false })
  assert.equal(reviewText(work([], { review: 'passed' })).text, 'Reviewed: nothing to change')
  assert.equal(reviewText(work([], { review: 'rewritten', why: 'The hatch isn’t explained.' })).text, 'Reviewed and rewritten. The review found: The hatch isn’t explained.')
  assert.equal(reviewText(work([], { review: 'rewritten', kind: 'filed' })).text, 'Reviewed and rewritten before you saw it')
  assert.equal(reviewText(work([], { review: 'flagged' })).warn, true)
  assert.deepEqual(reviewText(work([], { review: 'failed' })), { text: 'Not reviewed', warn: true })
})

test('how far a batch is', () => {
  const batch = (ended, ...items) => ({ sent_at: at(0), ended_at: ended, items: items.map(([state, review = ''], i) => ({ task: `B${i}`, state, review })) })
  assert.deepEqual(batchText(batch('', ['ready'], ['ready', 'rewritten'], ['checking'], ['drafting'], ['queued'])), { ready: '2 of 5 ready', rest: '1 reviewing, 1 writing, 1 queued', after: '' })
  assert.deepEqual(batchText(batch(at(126), ['ready', 'rewritten'], ['ready', 'failed'], ['ready', 'passed'])), { ready: '3 of 3 ready', rest: '', after: 'Took 2:06. 1 was rewritten, and 1 wasn’t reviewed.' })
  assert.deepEqual(batchText(batch(at(5), ['ready'], ['failed'], ['stopped'])), { ready: '1 of 3 ready', rest: '1 failed, 1 stopped', after: 'Took 0:05.' })
})
