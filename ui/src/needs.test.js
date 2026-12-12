import assert from 'node:assert/strict'
import test from 'node:test'
import { awaitedOf, blockersOf, dropPicks, headline, inline, lookupPrompt, needsOf, promptFor, startPrompt, stateOf, stillNeeds, tasksAfter } from './needs.ts'

// Tasks are written short: t('1.2', { waits: ['1.1', 'user: say yes', 'plan-b:2.1', 'ext: a release'] }).
const t = (slug, { waits = [], ...more } = {}) => ({
  slug, title: `Do ${slug}`, title_html: '', kind: 'task', status: waits.length ? 'blocked' : 'todo', priority: 'medium', comments_html: '',
  anchor: `task_${slug}`, breakdown: [], log: [], question: null, ...more,
  waits_on: waits.map((w, i) => {
    const [, kind, text] = w.match(/^(user|ext): (.*)/) ?? []
    const base = { yours: kind === 'user', id: `${slug}-${i}`, updated_at: 'now', task: '', href: '', text: text ?? w, text_html: text ?? w, replies: [] }
    if (kind) return { ...base, kind: kind === 'ext' ? 'external' : 'user_action' }
    return w.includes(':') ? { ...base, kind: 'task', href: '/plans/plan-b#task_2.1' } : { ...base, kind: 'task', task: w, href: `#task_${w}` }
  }),
})
const q = (slug, { sent_back = '', holds = [], options = [], ...more } = {}) =>
  t(slug, { kind: 'question', title: `Keep ${slug}?`, question: { sent_back, holds, options, status: sent_back ? 'review' : 'open', step: '' }, ...more })
// Every action a task waits on is one of the page's, numbered in that order.
const actionsOf = (tasks) =>
  tasks.filter((x) => x.status !== 'completed')
    .flatMap((x) => x.waits_on.filter((w) => w.yours).map((w) => ({ ...w, holds: [x.slug], waits_on: [], state: 'open', status: 'open', body_html: '', files_html: '' })))
    .map((a, i) => ({ ...a, number: `B${i + 1}` }))
const page = (tasks, more) => ({ slug: 'demo', status: 'active', phases: [{ slug: '1', tasks: tasks.filter((x) => !x.question) }], questions: tasks.filter((x) => x.question), actions: actionsOf(tasks), sections: [], ...more })
const text = (bits) => bits.map((b) => (typeof b === 'string' ? b : (b.text ?? b.html))).join('')

test('what a task needs', () => {
  const tasks = [
    q('1.1'), q('1.2'), q('1.3', { sent_back: 'clarify' }),
    t('2.1', { waits: ['1.1', '1.2'] }), t('2.2', { waits: ['1.1'] }), t('2.3', { waits: ['1.1', '2.1'] }), t('2.4', { waits: ['plan-b:2.1'] }),
    t('2.5', { waits: ['ext: Not before 2026-12-09'] }), t('2.6'), t('2.7', { waits: ['user: say yes', 'ext: a release'] }), t('2.8', { waits: ['1.3'] }),
    q('2.9', { waits: ['2.1'], options: [{ key: 'Approve' }] }), q('3.1', { waits: ['2.1', '2.2'], options: [{ key: 'A' }] }),
    q('3.2', { sent_back: 'changes' }), t('3.3', { status: 'completed' }),
  ]
  const p = page(tasks)
  assert.deepEqual(tasks.map((x) => text(needsOf(p, x))), [
    '', '', 'After an agent clarifies it',
    'Needs your answers to 1.1 and 1.2', 'Needs your answer to 1.1', 'Needs your answer to 1.1; after 2.1', 'After plan-b:2.1',
    'After Not before 2026-12-09', '', 'Needs you: say yes; after a release', 'After 1.3',
    'Yours to approve, after 2.1', 'Yours to answer, after 2.1 and 2.2',
    'After an agent makes the changes', '',
  ])
  assert.deepEqual(tasks.map(stateOf), [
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
  assert.equal(lead([q('1.1')], { status: 'archived' }), '')
})

test('the blockers', () => {
  const p = page([
    q('1.1', { holds: ['1.5'] }), q('1.2', { status: 'completed' }), q('1.3', { waits: ['1.5'] }), q('1.4', { status: 'skipped' }),
    t('1.5', { waits: ['1.1', 'user: say yes', 'ext: a release'] }), t('1.6', { waits: ['ext: a release', 'plan-b:2.1'] }), t('1.7', { waits: ['user: too late'], status: 'completed' }),
  ])
  const b = blockersOf(p)
  const show = (bs) => bs.map((x) => `${x.key} ${x.holds.map((h) => h.slug)}`)
  assert.deepEqual(show(b.you), ['1.1 1.5', '1.2 ', '1.4 ', '1.5-1 1.5']) // the answered and the dropped one too
  assert.deepEqual(show(b.later), ['1.3 '])
  assert.deepEqual(show(b.outside), ['1.5-2 1.5,1.6', '1.6-1 1.6'])
  assert.equal(b.open, 4)
  const none = blockersOf(page([t('1.1'), t('1.2', { waits: ['1.1'] })]))
  assert.deepEqual([none.you, none.later, none.outside, none.open], [[], [], [], 0])
})

test('actions: one that holds up two tasks, one that holds up none, and one that waits', () => {
  const yours = (id) => ({ id, updated_at: 'now', kind: 'user_action', yours: true, task: '', href: '', text: id, text_html: id })
  const action = (id, number, more) => ({ ...yours(id), number, state: 'open', status: more?.waits_on?.length ? 'not_ready' : more?.state ?? 'open', holds: [], waits_on: [], body_html: '', files_html: '', ...more })
  const p = page([t('1.1'), t('1.2', { status: 'blocked' }), t('1.3', { status: 'blocked' }), t('1.4', { status: 'blocked' })])
  const [first, two, three, four] = p.phases[0].tasks
  two.waits_on = [yours('merge')]
  three.waits_on = [yours('merge')]
  four.waits_on = [yours('deploy')]
  p.actions = [action('merge', 'B1', { holds: ['1.2', '1.3'] }), action('tell them', 'B2'), action('deploy', 'B3', { holds: ['1.4'], waits_on: first && t('x', { waits: ['1.1'] }).waits_on })]
  const b = blockersOf(p)
  assert.deepEqual(b.you.map((x) => [x.waits.number, x.holds.map((h) => h.slug).join()]), [['B1', '1.2,1.3'], ['B2', '']])
  assert.deepEqual(b.later.map((x) => x.waits.number), ['B3'])
  assert.equal(b.open, 2)
  assert.deepEqual([1, 3].map((i) => text(needsOf(p, p.phases[0].tasks[i]))), ['Needs you: merge', 'After deploy'])
  assert.deepEqual(tasksAfter(p, [first]).map((x) => x.slug), ['1.4'])
  assert.match(promptFor(p, b.you[1], ''), /"tell them", which is for me to do[^]*gad blockers get demo:B2/)
})

test('what an answer does', () => {
  const p = page([q('1.1', { holds: ['1.3', '1.4'] }), q('1.2'), t('1.3', { waits: ['1.1'] }), t('1.4', { waits: ['1.1', '1.2', '1.3'] }), t('1.5', { waits: ['1.4'] }), t('1.6')])
  const [b] = blockersOf(p).you
  assert.deepEqual(b.holds.map((h) => text(stillNeeds(p, h, b))), ['Can start as soon as you answer this', 'Also needs your answer to 1.2; after 1.3'])
  assert.deepEqual(tasksAfter(p, b.holds).map((x) => x.slug), ['1.5'])
})

test('titles inside a sentence', () => {
  assert.equal(inline('Keep `it`?'), 'keep `it`')
  assert.equal(inline('README says so'), 'README says so')
  assert.equal(inline('A thing'), 'A thing')
})

test('the prompt names everything in full', () => {
  const p = page([q('1.1', { holds: ['1.2'] }), t('1.2', { waits: ['1.1', 'user: cut it'] })])
  const { you } = blockersOf(p)
  const old = promptFor(p, you[1], ' Why?\nReally \n')
  assert.ok(old.includes('Blocker: "cut it", which demo:1.2 (Do 1.2) waits on me for'), old)
  for (const want of ['Plan: demo (read it with `gad plans get demo`)', 'Holds up: demo:1.2 (Do 1.2)', '> Why?\n> Really\n', '`gad blockers get demo:B1`']) assert.ok(old.includes(want), want)
  const p2 = page([t('1.1', { waits: ['ext: a release'] })])
  const out = promptFor(p2, blockersOf(p2).outside[0], '')
  assert.ok(out.includes('"a release", which demo:1.1 (Do 1.1) waits for\n') && out.includes('whether it has happened') && !out.includes('What I wrote') && !out.includes('each option'), out)
})

test('the prompt that starts an agent', () => {
  const text = startPrompt(page([t('1.1')]))
  for (const want of ['`gad tasks next demo`', 'gad plans get demo', 'not a file in the repo']) assert.ok(text.includes(want), want)
  assert.ok(!text.includes('plans/demo.md'))
  const remote = startPrompt(page([t('1.1')]), 'https://box.example.com')
  for (const want of ['gad server at https://box.example.com', 'runtime.server_url', 'another machine']) assert.ok(remote.includes(want), want)
})

test('the lookup prompt names the plan and the server, and ends open for more words', () => {
  const text = lookupPrompt(page([t('1.1')]), 'http://localhost:8989')
  for (const want of ['`demo`', 'summarize its goal, its current state, and what\'s next', 'http://localhost:8989', 'gad plans get demo', 'runtime.server_url']) assert.ok(text.includes(want), want)
  assert.ok(text.endsWith('\n\n'))
})

test('a pick is dropped when its question changed, and the comment stays', () => {
  const at = (one, ext, request) => {
    const task = t('2.1', { waits: ['ext: a release'] })
    Object.assign(task.waits_on[0], { updated_at: ext, request: request && { updated_at: request } })
    return page([q('1.1', { question: { updated_at: one } }), q('1.2', { question: { updated_at: 'a' } }), task])
  }
  const drafts = { 1.1: { pick: 'A', comment: 'if cheap' }, 1.2: { pick: 'new' }, '2.1-0': { pick: 'check' } }
  assert.deepEqual(dropPicks(drafts, at('a', 'a'), at('a', 'a')), drafts)
  assert.deepEqual(dropPicks(drafts, at('a', 'a'), at('b', 'a')), { ...drafts, 1.1: { pick: undefined, comment: 'if cheap' } })
  assert.deepEqual(dropPicks(drafts, at('a', 'a'), at('a', 'a', 'b')), { ...drafts, '2.1-0': { pick: undefined } })
  assert.deepEqual(dropPicks(drafts, at('a', 'a'), page([])), { 1.1: { pick: undefined, comment: 'if cheap' }, 1.2: { pick: undefined }, '2.1-0': { pick: undefined } })
})

test('the blockers come highest first', () => {
  const p = page([q('1.1'), q('1.2', { priority: 'high' }), q('1.3', { priority: 'lowest' }), t('2.1', { waits: ['user: say yes', 'ext: a release', 'ext: a quote'] })])
  p.actions[0].priority = 'highest'
  Object.assign(p.phases[0].tasks[0].waits_on[1], { priority: 'low' })
  Object.assign(p.phases[0].tasks[0].waits_on[2], { priority: 'medium' })
  const b = blockersOf(p)
  assert.deepEqual(b.you.map((x) => (x.kind === 'ask' ? x.waits.number : x.key)), ['B1', '1.2', '1.1', '1.3'])
  assert.deepEqual(b.outside.map((x) => x.waits.text), ['a quote', 'a release'])
})

test('one thing that several tasks wait on has the highest of their priorities', () => {
  const p = page([t('1.1', { waits: ['ext: a release'] }), t('1.2', { waits: ['ext: a release'] }), t('1.3', { waits: ['ext: a quote'] })])
  const [one, two, three] = p.phases[0].tasks.map((x) => x.waits_on[0])
  Object.assign(one, { priority: 'low' })
  Object.assign(two, { priority: 'highest' })
  Object.assign(three, { priority: 'medium' })
  assert.deepEqual(blockersOf(p).outside.map((b) => [b.waits.text, b.waits.priority, b.holds.length]), [['a release', 'highest', 2], ['a quote', 'medium', 1]])
  assert.equal(one.priority, 'low', 'the page stays as it was')
})

test('the tasks that others wait on, once each', () => {
  const tasks = [t('1.1'), t('1.2'), t('2.1', { waits: ['1.1', '1.2'] }), t('2.2', { waits: ['1.1', 'ext: a release'] }), t('2.3', { waits: ['1.2'], status: 'completed' })]
  for (const x of tasks) for (const w of x.waits_on) if (w.task) w.priority = w.task === '1.2' ? 'high' : 'medium'
  assert.deepEqual(awaitedOf(page(tasks)).map((w) => [w.task.slug, w.priority, w.holds.map((x) => x.slug)]), [['1.2', 'high', ['2.1']], ['1.1', 'medium', ['2.1', '2.2']]])
})
