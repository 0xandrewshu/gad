import assert from 'node:assert/strict'
import test from 'node:test'
import { agentLine, answerCall, CLARIFY, NEW, autoLabel, eachPlan, cards, fitsAction, kindOfAction, onePerPlan, outsideHref, planMatches, changeText, groups, lastChecks, parseAnswer, parseIssue, statusOf, turnOf, yours, blockerStatus, reviewGroups } from './requestsData.ts'

const r = (slug, status, more = {}) => ({
  slug,
  status,
  issues: 0,
  open: 0,
  proposal: null,
  ...more,
})

test('whose turn, and the status line', () => {
  assert.equal(turnOf(r('1', 'waiting', { issues: 2, open: 2 })), 'you')
  assert.equal(turnOf(r('1', 'waiting', { issues: 2, open: 0 })), 'submit')
  assert.equal(turnOf(r('1', 'failed')), 'submit')
  assert.equal(turnOf(r('1', 'checking')), 'agent')
  assert.equal(turnOf(r('1', 'checked')), 'closed')
  assert.deepEqual(statusOf(r('1', 'waiting', { issues: 2, open: 2 })), ['🚨', 'Waiting for you, 2 blockers'])
  assert.deepEqual(statusOf(r('1', 'waiting', { issues: 2, open: 1 })), ['🚨', 'Waiting for you, 1 of 2 left'])
  assert.deepEqual(statusOf(r('1', 'done'), '14'), ['↩️', 'Undone by 14'])
  assert.deepEqual(statusOf(r('1', 'checking', { proposal: { changes: [] } })), ['⏩', 'Waiting for gad'])
})

test('groups: the user first, the done ones newest first, and empty ones left out', () => {
  const g = groups([r('3', 'done'), r('9', 'done'), r('5', 'queued'), r('4', 'failed'), r('2', 'waiting', { issues: 1, open: 1 })])
  assert.deepEqual(
    g.map(([t, rs]) => [t, rs.map((x) => x.slug)]),
    [
      ['Waiting on you', ['2', '4']],
      ['Waiting on agent', ['5']],
      ['Done', ['9', '3']],
    ],
  )
  assert.equal(yours([r('3', 'done'), r('4', 'failed'), r('2', 'waiting', { issues: 1, open: 1 })]), 2)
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
})

test('a draft is the user\'s turn, and the Summary cards', () => {
  const d = r('1', 'checked', { proposal: { changes: [{ op: 'task_status' }] } })
  assert.equal(turnOf(d), 'you')
  assert.deepEqual(statusOf(d), ['🚨', 'Draft ready'])
  assert.equal(turnOf(r('1', 'checked', { proposal: { changes: [] } })), 'closed')
  assert.deepEqual(
    cards({ draft_plans: 1, blockers: 3, messages: 4, artifacts: 0 }).map((c) => `${c.n} ${c.text} ${c.href}`),
    ['1 plan with a draft #artifacts', '3 blockers #blockers', '4 messages #conversation', '0 artifacts #artifacts'],
  )
})

test('the request form\'s button, from the action', () => {
  assert.equal(autoLabel(''), 'Start automatically')
  assert.equal(autoLabel('  Archive these'), 'Archive automatically')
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
  const a = (runs, more = {}) => ({ off: '', max: 2, running: 2, runs, ...more })
  const run = (task, state, more = {}) => ({ task, state, started_at: '', problem: '', detail: '', ahead: 0, ...more })
  assert.deepEqual(agentLine('checking', a([run('check', 'running', { started_at: 't' })])), { kind: 'busy', text: 'An agent is checking this request', since: 't' })
  assert.equal(agentLine('waiting', a([run('reply', 'waiting', { ahead: 1 })])).text, 'Waiting for an agent to start writing a reply to you: 1 ahead of it, 2 of 2 at work now')
  assert.equal(agentLine('failed', a([run('check', 'failed', { problem: 'usage_limit' })])).kind, 'failed')
  assert.equal(agentLine('queued', a([])).text, 'Queued: an agent starts on it in a few seconds')
  assert.equal(agentLine('queued', a([], { off: 'not_installed' })).kind, 'off')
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
  assert.equal(fitsAction({ status: 'active', request: { slug: '1' } }, ''), false)
  assert.equal(onePerPlan('Close'), true)
  assert.equal(onePerPlan('Archive'), false)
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
  assert.equal(autoLabel('.Archive'), 'Archive automatically')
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

test("a request's answer is in review until a check has run since it was saved", () => {
  const b = { id: 'b1', state: 'answered', thread: [{ kind: 'answer', created_at: '2026-12-07T10:00:00Z', updated_at: '2026-12-07T10:00:00Z' }] }
  const data = (status, ...checks) => ({
    request: { status, blockers: [b] },
    comments: checks.map((created_at) => ({ kind: 'check', created_at })),
    groups: [{ key: 'answered', title: 'Answered', blockers: [{ id: 'b1' }] }],
  })
  const at = (d) => [blockerStatus(d, b).mark, blockerStatus(d, b).text, reviewGroups(d)[0].title]
  assert.deepEqual(at(data('waiting', '2026-12-07T09:00:00Z')), ['⌛', 'Answered, not checked yet', 'Waiting for review'])
  assert.deepEqual(at(data('checking')), ['⌛', 'Answered, being checked', 'Waiting for review'])
  assert.deepEqual(at(data('waiting', '2026-12-07T11:00:00Z')), ['✅', 'Answered, checked', 'Answered'])
  assert.deepEqual(at(data('cancelled')), ['✅', 'Answered', 'Answered'])
  // Changed after the check: that check didn't see it.
  b.thread[0].updated_at = '2026-12-07T12:00:00Z'
  assert.deepEqual(at(data('waiting', '2026-12-07T11:00:00Z')), ['⌛', 'Answered, not checked yet', 'Waiting for review'])
})
