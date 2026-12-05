// Whose turn it is on each blocker, for the Blockers tab. No React here, so that Node's test runner can run
// it (status.test.js).

import { isOpen, isWaiting, stateOf, type Blocker, type Blockers, type Yours } from './needs.ts'
import { isClosed, type Comment, type Page, type Question, type Run, type Started } from './plan.ts'
import { clock } from './time.ts'

/** Whose turn it is. An answer counts as soon as it's saved, so nobody's turn is left then. In a plan that's
 * completed or archived, what's still open is closed. */
export type Turn = 'you' | 'agent' | 'answered' | 'later' | 'outside' | 'closed'

export const MARK = { you: '🚨', agent: '⏩', answered: '✅', closed: '🔒' }

/** text is empty for one that says what it waits for instead. since is when an agent started, for a clock after the text. */
export type Status = { turn: Turn; text: string; since?: string }

export const runOf = (page: Page, task: string): Run | undefined => page.agent.runs.find((r) => r.task === task)
/** The agent of another session that has a question, when this page has none at work on it. */
export const startedOn = (page: Page, task: string): Started | undefined => (isLive(runOf(page, task)) ? undefined : page.started.find((s) => s.task === task))
export const isLive = (r?: Run) => r?.state === 'running' || r?.state === 'waiting'

/** What the user wrote last on a question, if it's still what counts or an agent replied to it. */
export const lastSaid = (q: Question): Comment | undefined => q.replies.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')

/** The agent's reply to that. */
export const replyTo = (c?: Comment): Comment | undefined => c?.replies.findLast((r) => r.kind === 'rewrite' || r.kind === 'review')

export function statusOf(page: Page, b: Blocker): Status {
  const s = activeStatus(page, b)
  return isClosed(page) && s.turn !== 'answered' ? { turn: 'closed', text: 'Not open for answers' } : s
}

function activeStatus(page: Page, b: Blocker): Status {
  if (b.kind === 'outside') return { turn: 'outside', text: '' }
  if (b.kind === 'ask') {
    if (b.waits.state === 'dropped') return DROPPED
    if (b.waits.state === 'done') return { turn: 'answered', text: 'Done' }
    return isOpen(b) ? { turn: 'you', text: 'Waiting for you' } : { turn: 'later', text: '' }
  }
  const q = b.task.question!
  const state = stateOf(b.task)
  if (state === 'skipped') return DROPPED
  if (isWaiting(b.task) && !q.sent_back) return { turn: 'later', text: '' }
  const run = runOf(page, b.key)
  const other = startedOn(page, b.key)
  const ended = run?.state === 'failed' || run?.state === 'stopped'
  const said = lastSaid(q)
  if (q.sent_back) {
    const at = (text: string, since?: string): Status => ({ turn: 'agent', text, since })
    if (run?.state === 'running') return at('Being rewritten', run.started_at)
    if (run?.state === 'waiting') return at('Sent back, rewrite queued')
    if (other) return at('Sent back, an agent has it')
    if (!q.submit || page.agent.off) return at('Sent back, for the next agent')
    return at(ended ? 'Sent back, not rewritten' : 'Sent back')
  }
  if (state === 'completed') {
    const at = (more: string, since?: string): Status => ({ turn: 'answered', text: 'Answered' + (more && `, ${more}`), since })
    if (run?.state === 'running') return at('being checked', run.started_at)
    if (run?.state === 'waiting') return at('check queued')
    if (other) return at('being checked')
    const check = replyTo(said)
    if (check?.kind === 'review') return at(check.questions.length > 0 ? `raised ${check.questions.join(' and ')}` : check.verdict === 'concern' ? 'concern' : 'checked')
    return at(ended && q.submit ? 'not checked' : '')
  }
  const more = run?.state === 'changed' ? 'changed' : replyTo(said)?.kind === 'rewrite' ? 'rewritten' : !said && q.replies.some((c) => c.kind === 'raised') ? 'new' : ''
  return { turn: 'you', text: 'Waiting for you' + (more && `, ${more}`) }
}
const DROPPED: Status = { turn: 'answered', text: 'Dropped: not needed anymore' }

/** "Answered, being checked 0:14". */
export const statusText = (s: Status, now = Date.now()) => s.text + (s.since ? ` ${clock(Math.max(0, (now - Date.parse(s.since)) / 1000))}` : '')

export type Group = { title: string; items: Blocker[] }

/** How many blockers wait on the user now: as many as the list has under "Waiting on you". */
export const countOnYou = (page: Page, { you }: Blockers) => you.filter((b) => statusOf(page, b).turn === 'you').length

/** The list, by whose turn it is. A group with nothing in it is left out. */
export function groupsOf(page: Page, { you, later, outside }: Blockers): Group[] {
  const all = [...you, ...later, ...outside]
  const groups: [string, Turn][] = [
    ['Waiting on you', 'you'],
    ['With an agent', 'agent'],
    ['Answered', 'answered'],
    ['Later', 'later'],
    ['Outside this plan', 'outside'],
    ['Closed', 'closed'],
  ]
  return groups.map(([title, turn]) => ({ title, items: all.filter((b) => statusOf(page, b).turn === turn) })).filter((g) => g.items.length > 0)
}

/** The questions that the button sends to agents: those to rewrite, and the answers that nobody has checked. */
export const toSubmit = (page: Page, { you }: Blockers): Extract<Yours, { kind: 'question' }>[] =>
  page.agent.off ? [] : you.filter((b) => b.kind === 'question').filter((b) => b.task.question!.submit !== '' && !isLive(runOf(page, b.key)) && !startedOn(page, b.key))

const and = (a: string[]) => (a.length < 2 ? a.join('') : `${a.slice(0, -1).join(', ')} and ${a.at(-1)}`)

/** What the button is called, and what it does: "Rewrite B1 and check 2 answers". */
export function sends(page: Page, blockers: Blockers): { label: string; text: string } {
  const all = toSubmit(page, blockers)
  const of = (what: Question['submit']) => all.filter((b) => b.task.question!.submit === what).map((b) => b.key)
  const [rewrite, check] = [of('clarify'), of('review')]
  if (all.length === 0) return { label: 'Check answers', text: `There’s nothing ${page.agent.runs.some(isLive) ? 'more ' : ''}to check or rewrite. Your answers count without it.` }
  const parts = [
    rewrite.length > 0 && `rewrite ${rewrite.length > 2 ? `${rewrite.length} questions` : and(rewrite)}`,
    check.length > 0 && `check ${check.length === 1 && rewrite.length > 0 ? check[0] : `${check.length} ${check.length > 1 ? 'answers' : 'answer'}`}`,
  ].filter((p) => p !== false)
  const label = and(parts)
  const text = [
    'Optional.',
    rewrite.length > 0 && `Without this, the next agent on this plan rewrites ${and(rewrite)}.`,
    check.length > 0 && `Your ${check.length > 1 ? 'answers' : 'answer'} to ${and(check)} already ${check.length > 1 ? 'count' : 'counts'}. An agent looks for conflicts with the code and the plan.`,
    'Uses your Claude plan’s limits.',
  ]
  return { label: label[0].toUpperCase() + label.slice(1), text: text.filter((t) => t !== false).join(' ') }
}

/** Why a run has no reply, for the user. */
export function problemText(r: Run): string {
  const said = r.detail && ` It said: “${r.detail.replace(/\.$/, '')}”.`
  switch (r.problem) {
    case 'not_installed':
      return 'Claude Code isn’t on this machine’s PATH anymore.'
    case 'outdated':
      return 'This Claude Code is too old to be kept read-only, so gad didn’t use it. Update it, and try again.'
    case 'not_logged_in':
      return 'Claude Code isn’t logged in on this machine. Run `claude` in a terminal, log in, and try again.'
    case 'usage_limit':
      return `You’ve reached your Claude plan’s usage limit. Try again once it resets.${said}`
    case 'too_slow':
      return 'The agent hadn’t replied after 5 minutes, so gad stopped it.'
    case 'taken':
      return 'Another agent started on it first.'
    case 'bad_reply':
      return `The agent replied, but not with something that gad can use${r.detail ? ` (${r.detail.replace(/\.$/, '')})` : ''}. Trying again often works.`
    default:
      return `The agent stopped with an error.${said}`
  }
}
