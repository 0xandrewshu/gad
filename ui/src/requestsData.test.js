import assert from 'node:assert/strict'
import test from 'node:test'
import { isOpen, readFolds, toggleFold } from './planOrder.ts'
import { leadParts, standingOf, canReopen, cancellable, dropCall, holdsDrafts, inFlight, reopenable, agentLine, answerCall, CLARIFY, NEW, OTHER, otherNote, autoLabel, eachPlan, cards, fitsAction, kindOfAction, onePerPlan, requestsOfPlan, turning, outsideHref, planMatches, changeText, groups, lastChecks, parseAnswer, parseIssue, statusOf, turnOf, yours, blockerStatus, sidebarOrder, REVIEW, conversationOf, nextSort, readSort, sortOf, sortRequests, writeQuery } from './requestsData.ts'

const r = (slug, state, more = {}) => ({
  slug,
  status: state.split('/')[0],
  step: state.split('/')[1] ?? null,
  issues: 0,
  open: 0,
  proposal: null,
  ...more,
})

test('whose turn, and the status line', () => {
  assert.equal(turnOf(r('1', 'open/questions', { issues: 2, open: 2 })), 'you')
  assert.equal(turnOf(r('1', 'ready/answers', { issues: 2 })), 'ready')
  assert.equal(turnOf(r('1', 'review/checking')), 'review')
  assert.equal(turnOf(r('1', 'done/unchanged')), 'done')
  assert.deepEqual(statusOf(r('1', 'open/questions', { issues: 2, open: 2 })), ['you', 'Ready for you · 2 blockers'])
  assert.deepEqual(statusOf(r('1', 'open/questions', { issues: 2, open: 1 })), ['you', 'Ready for you · 1 of 2 left'])
  assert.deepEqual(statusOf(r('1', 'open/failed')), ['you', 'Ready for you · agent failed'])
  assert.deepEqual(statusOf(r('1', 'ready/answers', { issues: 2 })), ['ready', 'Needs review'])
  assert.deepEqual(statusOf(r('1', 'done'), '14'), ['undone', 'Undone by 14'])
  assert.deepEqual(statusOf(r('1', 'review/applying')), ['review', 'With an agent · applying'])
  assert.deepEqual(statusOf(r('1', 'dropped')), ['dropped', 'Dropped'])
})

test('groups: the user first, the finished ones newest first, and empty ones left out', () => {
  const g = groups([r('3', 'done'), r('9', 'dropped'), r('5', 'review/queued'), r('6', 'ready/answers'), r('4', 'open/failed'), r('2', 'open/questions', { issues: 1, open: 1 })])
  assert.deepEqual(
    g.map((x) => [x.title, x.requests.map((y) => y.slug)]),
    [
      ['Ready for you', ['2', '4']],
      ['Needs review', ['6']],
      ['With an agent', ['5']],
      ['Done and dropped', ['9', '3']],
    ],
  )
  assert.equal(yours([r('3', 'done'), r('4', 'open/failed'), r('6', 'ready/answers')]), 2)
})

test('the sort: highest first, the finished ones newest first, and the same for every section once picked', () => {
  const at = (slug, state, priority, day) => r(slug, state, { priority, created_at: `2026-12-0${day}`, updated_at: `2026-12-0${9 - day}` })
  const open = [at('2', 'open/failed', 'medium', 1), at('4', 'open/failed', 'low', 2), at('5', 'open/failed', 'highest', 3), at('6', 'open/failed', 'medium', 4)]
  const done = [at('9', 'done', 'low', 5), at('3', 'dropped', 'high', 1)]
  const order = (rows, picked) => sortRequests(rows, sortOf(rows, picked)).map((x) => x.slug)
  assert.deepEqual(order(open), ['5', '2', '6', '4'], 'the same priority stays as it was')
  assert.deepEqual(order(done), ['9', '3'])
  assert.deepEqual(order(done, readSort('?sort=-priority')), ['3', '9'])
  assert.deepEqual(order(open, readSort('?sort=created')), ['2', '4', '5', '6'])
  assert.deepEqual(order(open, readSort('?sort=-updated')), ['2', '4', '5', '6'])
  const asked = [at('2', 'open/questions', 'medium', 1), at('4', 'open/questions', 'low', 2)].map((x, i) => ({ ...x, open_blockers: i + 1 }))
  assert.deepEqual(order(asked, nextSort(sortOf(asked), 'blockers')), ['4', '2'], 'the most blockers first')
  for (const bad of ['', '?sort=', '?sort=-title', '?sort=toString']) assert.equal(readSort(bad), undefined, bad)
  assert.deepEqual(nextSort({ column: 'number', down: true }, 'priority'), { column: 'priority', down: true })
  assert.deepEqual(nextSort({ column: 'priority', down: true }, 'priority'), { column: 'priority', down: false })
})

test('the finished ones start folded, and the address keeps the folds and the sort', () => {
  const keys = groups([r('3', 'done'), r('4', 'open/failed')]).map((g) => g.key)
  let f = readFolds(new URLSearchParams(''))
  assert.deepEqual(keys.map((k) => [k, isOpen(k, f)]), [['you', true], ['closed', false]])
  assert.equal(writeQuery(undefined, f), '')
  for (const k of ['closed', 'you', 'review']) f = toggleFold(k, f)
  assert.deepEqual(keys.map((k) => isOpen(k, f)), [false, true])
  const search = writeQuery({ column: 'priority', down: true }, f)
  assert.equal(search, '?sort=-priority&folded=you,review&opened=closed')
  assert.deepEqual(readFolds(new URLSearchParams(search)), f)
  assert.deepEqual(readSort(search), { column: 'priority', down: true })
})

test('an issue, and an answer to it', () => {
  const body = '**Dependabot**\n\nIt matters.\n\nEvidence: GitHub says\nso.\n\n- A: Close anyway\n- B: Wait.\n\nRecommendation: B.'
  const p = parseIssue(body)
  assert.deepEqual(p, {
    title: 'Dependabot',
    text: ['It matters.', 'Evidence: GitHub says so.'],
    options: [
      { key: 'A', text: 'Close anyway' },
      { key: 'B', text: 'Wait.' },
    ],
    recommended: 'B',
  })
  assert.deepEqual(parseAnswer('B: Wait. Not yet.', p.options), {
    key: 'B',
    comment: 'Not yet.',
  })
  assert.deepEqual(parseAnswer('A: Close anyway.', p.options), {
    key: 'A',
    comment: '',
  })
  assert.deepEqual(parseAnswer('Delete them.', p.options), {
    key: '',
    comment: 'Delete them.',
  })
  assert.deepEqual(parseIssue('**Which?**\n\nEvidence: x\n').options, [])
})

test('the latest check, and changes in words', () => {
  const c = (id, at) => ({ id, kind: 'check', created_at: at })
  assert.deepEqual(
    lastChecks([c('a', '1'), { id: 'i', kind: 'issue', created_at: '1' }, c('b', '2'), c('c', '2')]).map((x) => x.id),
    ['b', 'c'],
  )
  assert.equal(changeText({ op: 'task_status', task: 'p:1.2', status: 'completed' }), 'Mark p:1.2 completed')
  assert.equal(changeText({ op: 'todo', plan: 'p', title: 'Tests' }), 'Add the to-do “Tests” to p')
  assert.equal(changeText({ op: 'task', plan: 'p', title: 'Tidy', priority: 'low' }), 'Add the task “Tidy” to p, Low priority')
  assert.equal(changeText({ op: 'task', plan: 'p', title: 'Tidy', priority: 'medium' }), 'Add the task “Tidy” to p')
  assert.equal(changeText({ op: 'task_priority', task: 'p:1.2', priority: 'high' }), "Set p:1.2's priority to high")
})

test('a draft is the user\'s turn, and the Summary cards', () => {
  const d = r('1', 'open/draft')
  assert.equal(turnOf(d), 'you')
  assert.deepEqual(statusOf(d), ['you', 'Ready for you · draft ready'])
  assert.deepEqual(standingOf(d), { mark: 'you', state: 'Ready for you', more: 'draft ready' })
  assert.deepEqual(standingOf(r('1', 'done'), '14'), { mark: 'undone', state: 'Undone by 14', more: '' })
  const shown = (counts) => cards({ messages: 4, artifacts: 0, ...counts }).map((c) => `${c.n} ${c.text} ${c.href}`)
  assert.deepEqual(shown({ draft_plans: 1, blockers: 3 }), ['3 blockers #blockers', '1 plan with a draft #artifacts'])
  assert.deepEqual(shown({ draft_plans: 0, blockers: 1 }), ['1 blocker #blockers'], 'no card for no drafts')
})

test('the line on what happens next', () => {
  assert.deepEqual(leadParts('Reopened: try again to have an agent check it, or close it.'), { head: 'Reopened:', rest: 'try again to have an agent check it, or close it.' })
  assert.deepEqual(leadParts('An agent is working on it.'), { head: '', rest: 'An agent is working on it.' })
  assert.equal(leadParts('Done.'), undefined, 'the status says so')
})

test('the request form\'s button, from the action', () => {
  assert.equal(autoLabel(''), 'Start automatically')
  assert.equal(autoLabel('  Archive these'), 'Close automatically')
  assert.equal(autoLabel('update'), 'Update automatically')
  assert.equal(autoLabel('New plan'), 'Create automatically')
  assert.equal(autoLabel('Create a plan'), 'Create automatically')
  assert.equal(autoLabel('Explain'), 'Start automatically')
})

test('planMatches: every word in the title or slug, titles that start with it first', () => {
  const plans = [
    { slug: '2026-12-01-ci', title: 'GitHub Actions CI' },
    { slug: '2026-12-06-quick-requests', title: 'Quick requests' },
    { slug: '2026-12-02-requests-page', title: 'A page for requests' },
  ]
  const slugs = (q) => planMatches(plans, q).map((p) => p.slug)
  assert.deepEqual(slugs('req'), ['2026-12-06-quick-requests', '2026-12-02-requests-page'])
  assert.deepEqual(slugs('a page'), ['2026-12-02-requests-page'])
  assert.deepEqual(slugs('12-01'), ['2026-12-01-ci'])
  assert.deepEqual(slugs('quick'), ['2026-12-06-quick-requests'])
  assert.deepEqual(slugs('nothing'), [])
  assert.equal(planMatches(plans, '').length, 3)
  assert.equal(planMatches(plans, '', 2).length, 2)
})

test('agentLine: the run under way, one waiting, one that failed, or a queued request with none yet', () => {
  const a = (runs, more = {}) => ({ off: '', max: 2, running: 2, reviewer: true, runs, work: [], reviews: [], ...more })
  const run = (task, state, more = {}) => ({ task, state, started_at: '', problem: '', detail: '', ahead: 0, ...more })
  assert.deepEqual(agentLine('review', a([run('check', 'running', { started_at: 't' })])), { kind: 'busy', text: 'An agent is writing the changes', since: 't' })
  assert.equal(agentLine('open', a([run('reply', 'waiting', { ahead: 1 })])).text, 'Waiting for an agent to be free · 1 ahead · 2 of 2 at work now')
  // The stages say more, also of a run on another server.
  const stage = (stage) => ({ work: [{ task: 'check', kind: 'check', live: true, ahead: 0, stages: [{ stage, started_at: 't' }] }] })
  assert.equal(agentLine('review', a([], stage('drafting'))).text, 'An agent is writing the changes')
  for (const st of ['review', 'open']) assert.match(agentLine(st, a([], { off: 'copied' })).text, /^Waits in the shared gad/)
  assert.equal(agentLine('review', a([], stage('checking'))).text, 'Another agent is reviewing the drafts')
  assert.equal(agentLine('review', a([], stage('rewriting'))).text, 'The agent is fixing its drafts')
  assert.deepEqual(agentLine('open', a([], stage('queued'))), { kind: 'wait', text: 'Waiting for an agent to be free' })
  assert.equal(agentLine('open', a([run('check', 'failed', { problem: 'usage_limit' })])).kind, 'failed')
  assert.equal(agentLine('review', a([])).text, 'Queued: an agent starts on it in a few seconds')
  assert.equal(agentLine('review', a([], { off: 'not_installed' })).kind, 'off')
  assert.equal(agentLine('done', a([])), null)
})

test('the plans an action fits, as the server checks them', () => {
  assert.equal(kindOfAction('Reopen: these'), 'reopen')
  assert.equal(kindOfAction('Create a plan'), 'new_plan')
  assert.equal(kindOfAction('Explain 1.2'), 'general')
  const open = { status: 'active' }
  const done = { status: 'completed' }
  assert.equal(fitsAction(done, 'Reopen'), true)
  assert.equal(fitsAction(open, 'Reopen'), false)
  assert.equal(fitsAction(done, 'Archive'), false)
  assert.equal(fitsAction(open, 'Archive'), true)
  assert.equal(fitsAction(done, 'Update'), true)
  assert.equal(fitsAction(done, ''), true)
  assert.equal(fitsAction({ status: 'active', request: { slug: '1', holds: true } }, ''), false)
  assert.equal(fitsAction({ status: 'active', request: { slug: '1', holds: false } }, ''), true)
  const words = { status: 'active', request: { slug: '1', holds: true, in_words: true } }
  assert.equal(fitsAction(words, 'Update'), true)
  assert.equal(fitsAction(words, ''), true)
  assert.equal(fitsAction(words, 'Close'), false)
  assert.equal(onePerPlan('Close'), true)
  assert.equal(onePerPlan('Archive'), true)
})

test('kindOfAction finds the kind as the server\'s KindOfAction does', () => {
  // The server takes the text up to the first space and trims punctuation from both ends.
  for (const [action, kind] of [
    ['.Close', 'close'],
    ['(close)', 'general'], // parentheses aren't trimmed
    ['!close!', 'close'],
    ['  CLOSE: these', 'close'],
    ['close\tthese', 'general'], // only a space ends the word
    ['', 'general'],
    ['New', 'new_plan'],
  ]) {
    assert.equal(kindOfAction(action), kind, action)
  }
  assert.equal(onePerPlan('.Close'), true)
  assert.equal(onePerPlan(',close,'), true)
  assert.equal(autoLabel('.Archive'), 'Close automatically')
})

test('outsideHref: a question by its number, an action by its ID, as the plan\'s Blockers tab has them', () => {
  assert.equal(outsideHref({ plan: 'p 1', id: 'q-id', slug: 'B1', kind: 'user_question' }), '/plans/p%201#blockers-B1')
  assert.equal(outsideHref({ plan: 'p', id: 'a-id', slug: 'B2', kind: 'user_action' }), '/plans/p#blockers-a-id')
})

test('eachPlan: a plan that fails doesn\'t stop the rest, and comes back apart', async () => {
  const sent = []
  const { ok, failed } = await eachPlan(['a', 'b', 'c'], async (p) => {
    sent.push(p)
    if (p === 'b') throw new Error('it has an open request')
    return { slug: `r-${p}` }
  })
  assert.deepEqual(sent, ['a', 'b', 'c'])
  assert.deepEqual(ok, [{ plan: 'a', request: { slug: 'r-a' } }, { plan: 'c', request: { slug: 'r-c' } }])
  assert.deepEqual(failed, [{ plan: 'b', error: 'it has an open request' }])
})

test('answerCall: an option keyed clarify is an answer; only the built-in one sends the question back', () => {
  const { options } = parseIssue('**Q**\n\n- clarify: Keep the existing design\n- new: Start over')
  assert.deepEqual(options.map((o) => o.key), ['clarify', 'new'])
  assert.notEqual(options[0].key, CLARIFY)
  assert.notEqual(options[1].key, NEW)
  assert.deepEqual(answerCall('clarify', 'ok'), ['answer', { option: 'clarify', comment: 'ok' }])
  assert.deepEqual(answerCall('new', ''), ['answer', { option: 'new', comment: '' }])
  assert.deepEqual(answerCall(CLARIFY, ''), ['send_back', { comment: 'Please clarify.' }])
  assert.deepEqual(answerCall(NEW, 'mine'), ['answer', { option: '', comment: 'mine' }])
})

test('answerCall: Something else instead sends it back with its note; otherNote reads it back', () => {
  assert.deepEqual(answerCall(OTHER, 'Move 4.2 instead'), ['send_back', { other: true, comment: 'Move 4.2 instead' }])
  assert.equal(otherNote('Other: Move 4.2 instead'), 'Move 4.2 instead')
  assert.equal(otherNote('Please clarify.'), undefined)
})

test("a request's blocker reads as its stored state", () => {
  const at = (status, step = null) => {
    const { turn, text } = blockerStatus({ status, step })
    return `${turn}: ${text}`
  }
  assert.equal(at('open'), 'you: Ready for you')
  assert.equal(at('ready', 'clarify'), 'ready: Needs review · asked to clarify')
  assert.equal(at('review'), 'review: With an agent')
  assert.equal(at('done'), 'done: Done')
  assert.equal(at('dropped'), 'dropped: Dropped')
})

test('a finished request is reopened, an open one closed, and a reopened one is closed or tried again', () => {
  assert.equal(reopenable({ status: 'dropped' }), true)
  assert.equal(reopenable({ status: 'done' }), true)
  assert.equal(reopenable({ status: 'review' }), false)
  assert.equal(cancellable({ status: 'review', step: 'queued', check_only: false }), true)
  assert.equal(cancellable({ status: 'open', step: 'reopened', check_only: false }), true)
  assert.equal(cancellable({ status: 'done', step: 'changed', check_only: false }), false)
})

test('any request in flight can be dropped from the list, and a draft goes with its changes', () => {
  const at = (status, step) => [inFlight({ status }), dropCall({ status, step })]
  assert.deepEqual(at('open', 'draft'), [true, 'discard'])
  for (const [status, step] of [['open', 'questions'], ['open', 'failed'], ['open', 'reopened'], ['ready', 'answers'], ['review', 'queued'], ['review', 'checking']])
    assert.deepEqual(at(status, step), [true, 'cancel'], `${status}/${step}`)
  assert.equal(inFlight({ status: 'done' }), false)
  assert.equal(inFlight({ status: 'dropped' }), false)
  assert.equal(canReopen({ status: 'done', kind: 'update' }), true)
  assert.equal(canReopen({ status: 'done', kind: 'undo' }), false, 'gad refuses it')
  assert.equal(canReopen({ status: 'open', kind: 'update' }), false)
})

test('dropping asks first when drafted changes would be lost', () => {
  const proposal = { changes: [{}] }
  const at = (status, step, check_only, p = proposal) => holdsDrafts({ status, step, check_only, proposal: p })
  assert.equal(at('open', 'draft', true), true)
  assert.equal(at('open', 'questions', true), true, 'drafted, but it asks something first')
  assert.equal(at('ready', 'answers', true), true)
  assert.equal(at('open', 'questions', true, null), false, 'nothing drafted')
  assert.equal(at('open', 'questions', false), false, 'not a draft: its changes were to be made at once')
  assert.equal(at('review', 'checking', true, null), false)
})

test('a plan lists the requests about it, newest first, and counts the ones waiting on you', () => {
  const about = (slug, status, ...ids) => ({ slug, status, plans: ids.map((plan_id) => ({ plan_id })) })
  const all = [about('2', 'done', 'a'), about('9', 'open', 'a', 'b'), about('10', 'ready', 'a'), about('11', 'open', 'b')]
  const mine = requestsOfPlan(all, 'a')
  assert.deepEqual(mine.map((r) => r.slug), ['10', '9', '2'])
  assert.equal(yours(mine), 2)
})

test('the request that closes or reopens a plan is an unfinished one that isn’t a draft', () => {
  const r = (slug, kind, status, more) => ({ slug, kind, status, check_only: false, plans: [{ plan_id: 'a' }], ...more })
  const of = (rs, to = 'close') => turning(rs, 'a', to)?.slug
  assert.equal(of([r('1', 'close', 'done'), r('2', 'update', 'review'), r('3', 'close', 'open')]), '3')
  assert.equal(of([r('1', 'archive', 'review')]), '1')
  assert.equal(of([r('1', 'close', 'open', { check_only: true }), r('2', 'close', 'dropped'), r('3', 'reopen', 'review')]), undefined)
  assert.equal(of([r('3', 'reopen', 'review')], 'reopen'), '3')
  assert.equal(of([r('1', 'close', 'review', { plans: [{ plan_id: 'b' }] })]), undefined)
})

test('a request’s closed blockers say when, and the last closed comes first', () => {
  const b = (id, resolved_at) => ({ id, status: resolved_at ? 'done' : 'open', step: null, resolved_at })
  const own = [b('a', null), b('b', '2026-12-03T09:00:00Z'), b('c', '2026-12-03T10:00:00Z')]
  assert.deepEqual(sidebarOrder(own, own).map((x) => x.id), ['c', 'b', 'a'])
  const ranked = [{ ...b('d', null), priority: 'low' }, { ...b('e', null), priority: 'highest' }, { ...b('f', null), priority: 'low' }]
  assert.deepEqual(sidebarOrder(ranked, ranked).map((x) => x.id), ['e', 'd', 'f'], 'the open ones by priority, then as they came')
  assert.match(blockerStatus(own[1]).text, /^Done, at /)
  assert.equal(blockerStatus(own[0]).text, 'Ready for you')
})

test('Review plan is a review request, which an open plan or a closed one can take', () => {
  assert.equal(kindOfAction(REVIEW.action), 'review')
  assert.ok(fitsAction({ status: 'active' }, REVIEW.action) && fitsAction({ status: 'completed' }, REVIEW.action))
  assert.match(REVIEW.text, /any plan needs to be updated/)
})

test('conversationOf: messages and entries newest first, with an Undone entry for a change taken back', () => {
  const m = (id, at, more = {}) => ({ id, from: 'agent', title: 'An agent wrote', body: '', html: '', created_at: at, kind: '', entry: null, ...more })
  const change = { what: 'change', id: 'c1', count: 1, undone_at: '2026-12-11T15:40:00Z', undone_by: 'user', request: null }
  const got = conversationOf([m('reply', '2026-12-11T15:03:00Z'), m('entry', '2026-12-11T15:03:01Z', { kind: 'changed', entry: change }), m('ask', '2026-12-11T15:00:00Z', { from: 'you' })])
  assert.deepEqual(got.map((c) => `${c.id} ${c.kind} ${c.actor}`), ['entry:undone undone user', 'entry changed agent', 'reply comment agent', 'ask comment user'])
  // At one moment, the server's order (newest first) stands.
  const at = '2026-12-11T15:03:00Z'
  assert.deepEqual(conversationOf([m('entry', at, { kind: 'proposed', entry: { ...change, undone_at: '' } }), m('reply', at)]).map((c) => c.id), ['entry', 'reply'])
})
