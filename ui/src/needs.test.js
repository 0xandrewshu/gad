import assert from 'node:assert/strict'
import test from 'node:test'
import { blockersOf, headline, inline, needsOf, promptFor, startPrompt, stateOf, stillNeeds, tasksAfter } from './needs.ts'

// Tasks are written short: t('1.2', { waits: ['1.1', 'user: say yes', 'plan-b:2.1', '2026-12-09', 'ext: a release'] }).
const t = (slug, { waits = [], ...more } = {}) => ({
  slug, title: `Do ${slug}`, title_html: '', kind: 'task', status: waits.length ? 'blocked' : 'todo', priority: 'medium', comments_html: '',
  anchor: `task_${slug}`, breakdown: [], log: [], question: null, ...more,
  waits_on: waits.map((w, i) => {
    const [, kind, text] = w.match(/^(user|ext): (.*)/) ?? []
    const base = { id: `${slug}-${i}`, updated_at: 'now', task: '', href: '', text: text ?? w, text_html: text ?? w }
    if (kind) return { ...base, kind: kind === 'ext' ? 'external' : 'user' }
    if (/^\d{4}-/.test(w)) return { ...base, kind: 'date' }
    return w.includes(':') ? { ...base, kind: 'task', href: '/plans/plan-b#task_2.1' } : { ...base, kind: 'task', task: w, href: `#task_${w}` }
  }),
})
const q = (slug, { sent_back = '', holds = [], options = [], ...more } = {}) =>
  t(slug, { kind: 'decision', title: `Decision: Keep ${slug}?`, question: { sent_back, holds, options }, ...more })
const page = (tasks, more) => ({ slug: 'demo', status: 'active', phases: [{ slug: '1', tasks }], sections: [], ...more })
const text = (bits) => bits.map((b) => (typeof b === 'string' ? b : (b.text ?? b.html))).join('')
const needs = (p, i) => text(needsOf(p, p.phases[0].tasks[i]))

test('what a task needs', () => {
  const p = page([
    q('1.1'), q('1.2'), q('1.3', { sent_back: 'clarify' }),
    t('2.1', { waits: ['1.1', '1.2'] }), t('2.2', { waits: ['1.1'] }), t('2.3', { waits: ['1.1', '2.1'] }), t('2.4', { waits: ['plan-b:2.1'] }),
    t('2.5', { waits: ['2026-12-09'] }), t('2.6'), t('2.7', { waits: ['user: say yes', 'ext: a release'] }), t('2.8', { waits: ['1.3'] }),
    q('2.9', { waits: ['2.1'], options: [{ key: 'Approve' }] }), q('3.1', { waits: ['2.1', '2.2'], options: [{ key: 'A' }] }),
    q('3.2', { sent_back: 'changes' }), t('3.3', { status: 'completed' }),
  ])
  assert.deepEqual(p.phases[0].tasks.map((_, i) => needs(p, i)), [
    '', '', 'After an agent clarifies it',
    'Needs your answers to 1.1 and 1.2', 'Needs your answer to 1.1', 'Needs your answer to 1.1; after 2.1', 'After plan-b:2.1',
    'After 2026-12-09', '', 'Needs you: say yes; after a release', 'After 1.3',
    'Yours to approve, after 2.1', 'Yours to answer, after 2.1 and 2.2',
    'After an agent makes the changes', '',
  ])
  assert.deepEqual(p.phases[0].tasks.map(stateOf), [
    'you', 'you', 'back', 'blocked', 'blocked', 'blocked', 'blocked', 'blocked', 'ready', 'blocked', 'blocked', 'blocked', 'blocked', 'back', 'completed',
  ])
})

test('states that the status and the blockers disagree on', () => {
  assert.equal(stateOf(t('1.1', { waits: ['1.2'], status: 'todo' })), 'blocked')
  assert.equal(stateOf(t('1.1', { waits: ['1.2'], status: 'in_progress' })), 'in_progress')
  assert.equal(stateOf(t('1.1', { status: 'blocked' })), 'blocked')
  assert.equal(stateOf(t('1.1', { waits: ['1.2'], status: 'paused' })), 'paused')
  assert.equal(stateOf(q('1.1', { status: 'in_progress' })), 'you')
})

const lead = (tasks, more) => text(headline(page(tasks, more)))

test('the line under the progress bar', () => {
  assert.equal(
    lead([q('1.1'), q('1.2'), q('1.3'), t('1.4', { waits: ['1.1', '1.2', '1.3'] }), t('1.5', { waits: ['1.2', '1.3'] }), t('2.1', { waits: ['1.4'] })]),
    'No agent can start until you answer. The shortest way to get one going: answer 1.2 and 1.3, and 1.5 (do 1.5) can start.',
  )
  assert.equal(
    lead([q('1.1'), t('1.2'), t('1.3', { waits: ['1.1', 'user: say yes'] })]),
    'An agent can start 1.2. The shortest way to get the next task going: answer 1.1, settle “say yes”, and 1.3 (do 1.3) can start.',
  )
  assert.equal(
    lead([q('1.1'), t('1.2', { status: 'in_progress' }), t('1.3', { waits: ['1.1'], priority: 'low' }), t('1.4', { waits: ['1.1'], priority: 'high' })]),
    'An agent is working on 1.2. The shortest way to get the next task going: answer 1.1, and 1.4 (do 1.4) can start.',
  )
  assert.equal(lead([q('1.1'), ...['2', '3', '4', '5', '6'].map((n) => t(`1.${n}`))]), 'An agent can start 1.2, 1.3, 1.4 and 2 more. No task waits on your answer.')
})

test('an ask is not called an answer', () => {
  assert.equal(lead([t('1.1', { waits: ['user: push it'] })]), 'No agent can start without you. The shortest way to get one going: settle “push it”, and 1.1 (do 1.1) can start.')
})

test('a question being clarified is not one to answer', () => {
  const tasks = [q('1.1', { sent_back: 'clarify' }), t('1.2', { waits: ['1.1'] })]
  assert.equal(lead(tasks), 'Nothing needs you right now. An agent has to rework 1.1 before you can answer.')
  assert.equal(lead([...tasks, q('1.3', { holds: ['1.4'] }), t('1.4', { waits: ['1.1', '1.3'] })]), 'An agent can rework 1.1. Your answer won’t free a task yet: what it holds up also waits on something else.')
})

test('no line when nothing waits on the user, or the plan is not active', () => {
  assert.equal(lead([t('1.1'), t('1.2', { waits: ['1.1'] })]), '')
  assert.equal(lead([q('1.1', { status: 'completed', holds: ['1.2'] }), t('1.2')]), '')
  assert.equal(lead([q('1.1')], { status: 'shelved' }), '')
})

test('the blockers', () => {
  const p = page([
    q('1.1', { holds: ['1.5'] }), q('1.2', { status: 'completed' }), q('1.3', { waits: ['1.5'] }), q('1.4', { status: 'skipped' }),
    t('1.5', { waits: ['1.1', 'user: say yes', 'ext: a release'] }), t('1.6', { waits: ['ext: a release', 'plan-b:2.1'] }), t('1.7', { waits: ['user: too late'], status: 'completed' }),
  ])
  const b = blockersOf(p)
  const show = (bs) => bs.map((x) => `${x.key} ${x.holds.map((h) => h.slug)}`)
  assert.deepEqual(show(b.you), ['1.1 1.5', '1.2 ', '1.5-1 1.5'])
  assert.deepEqual(show(b.later), ['1.3 '])
  assert.deepEqual(show(b.outside), ['1.5-2 1.5,1.6', '1.6-1 1.6'])
  assert.equal(b.open, 4)
  const none = blockersOf(page([t('1.1'), t('1.2', { waits: ['1.1'] })]))
  assert.deepEqual([none.you, none.later, none.outside, none.open], [[], [], [], 0])
})

test('what an answer does', () => {
  const p = page([q('1.1', { holds: ['1.3', '1.4'] }), q('1.2'), t('1.3', { waits: ['1.1'] }), t('1.4', { waits: ['1.1', '1.2', '1.3'] }), t('1.5', { waits: ['1.4'] }), t('1.6')])
  const [b] = blockersOf(p).you
  assert.deepEqual(b.holds.map((h) => text(stillNeeds(p, h, b))), ['Can start as soon as you answer this', 'Also needs your answer to 1.2; after 1.3'])
  assert.deepEqual(tasksAfter(p, b.holds).map((x) => x.slug), ['1.5'])
})

test('titles inside a sentence', () => {
  assert.equal(inline('Decision: Keep `it`?'), 'keep `it`')
  assert.equal(inline('README says so'), 'README says so')
  assert.equal(inline('A thing'), 'A thing')
})

test('the prompt names everything in full', () => {
  const p = page([q('1.1', { holds: ['1.2'] }), t('1.2', { waits: ['1.1', 'user: cut it'] })])
  const { you } = blockersOf(p)
  const old = promptFor(p, you[1], ' Why?\nReally \n')
  assert.ok(old.includes('Blocker: "cut it", which demo:1.2 (Do 1.2) waits on me for'), old)
  for (const want of ['Plan: demo (read it with `gad plans get demo`)', 'Holds up: demo:1.2 (Do 1.2)', '> Why?\n> Really\n', '`gad tasks get demo:1.2`']) assert.ok(old.includes(want), want)
  const p2 = page([t('1.1', { waits: ['ext: a release'] })])
  const out = promptFor(p2, blockersOf(p2).outside[0], '')
  assert.ok(out.includes('"a release", which demo:1.1 (Do 1.1) waits for\n') && out.includes('whether it has happened') && !out.includes('What I wrote') && !out.includes('each option'), out)
})

test('the prompt that starts an agent', () => {
  const text = startPrompt(page([t('1.1')]))
  for (const want of ['plans/demo.md', '`gad tasks next demo`']) assert.ok(text.includes(want), want)
})
