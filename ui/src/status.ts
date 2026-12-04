// Whose turn it is on each blocker, for the Blockers tab. No React here, so that Node's test runner can run
// it (status.test.js).

import { isWaiting, stateOf, type Blocker, type Blockers, type Yours } from './needs.ts'
import type { Comment, Page, Question, Run } from './plan.ts'
import { clock } from './time.ts'

/** Whose turn it is. Submitting what was saved is the user's. */
export type Turn = 'you' | 'submit' | 'agent' | 'later' | 'outside' | 'closed'

export const TURN = {
  you: { mark: '🚨', label: 'Waiting for you' },
  submit: { mark: '⏳', label: 'Waiting to submit' },
  agent: { mark: '⏩', label: 'Waiting for agent' },
  closed: { mark: '✅', label: 'Closed' },
}

/** detail is a word or two after the turn. since is when the agent started, for a clock in its place. */
export type Status = { turn: Turn; detail: string; since?: string }

export const runOf = (page: Page, task: string): Run | undefined => page.agent.runs.find((r) => r.task === task)
export const isLive = (r?: Run) => r?.state === 'running' || r?.state === 'waiting'

/** What the user wrote last on a question, if it's still what counts or an agent replied to it. */
export const lastSaid = (q: Question): Comment | undefined => q.replies.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')

/** The agent's reply to that. */
export const replyTo = (c?: Comment): Comment | undefined => c?.replies.findLast((r) => r.kind === 'rewrite' || r.kind === 'review')

export function statusOf(page: Page, b: Blocker): Status {
  if (b.kind === 'outside') return { turn: 'outside', detail: '' }
  if (b.kind === 'ask') return { turn: 'you', detail: '' }
  const q = b.task.question!
  const state = stateOf(b.task)
  if (isWaiting(b.task) && !q.sent_back) return { turn: 'later', detail: '' }
  const run = runOf(page, b.key)
  if (run?.state === 'running') return { turn: 'agent', detail: '', since: run.started_at }
  if (run?.state === 'waiting') return { turn: 'agent', detail: 'queued' }
  if (q.submit && !page.agent.off) {
    const detail = run?.state === 'failed' || run?.state === 'stopped' ? run.state : q.submit === 'clarify' ? 'sent back' : ''
    return { turn: 'submit', detail }
  }
  if (q.sent_back) return { turn: 'agent', detail: '' }
  const said = lastSaid(q)
  if (state === 'completed') {
    const review = replyTo(said)
    const raised = review?.questions.join(' and ')
    return { turn: 'closed', detail: raised ? `raised ${raised}` : review?.verdict === 'concern' ? 'concern' : '' }
  }
  if (run?.state === 'changed') return { turn: 'you', detail: 'changed' }
  if (replyTo(said)?.kind === 'rewrite') return { turn: 'you', detail: 'rewritten' }
  return { turn: 'you', detail: !said && q.replies.some((c) => c.kind === 'raised') ? 'new' : '' }
}

/** "Waiting for you, rewritten". */
export function statusText(s: Status, now = Date.now()): string {
  if (s.turn === 'later' || s.turn === 'outside') return ''
  const detail = s.since ? clock(Math.max(0, (now - Date.parse(s.since)) / 1000)) : s.detail
  return TURN[s.turn].label + (detail && `, ${detail}`)
}

export type Group = { title: string; items: Blocker[] }

/** The list, by whose turn it is. A group with nothing in it is left out. */
export function groupsOf(page: Page, { you, later, outside }: Blockers): Group[] {
  const all = [...you, ...later, ...outside]
  const groups: [string, Turn[]][] = [
    ['Waiting on you', ['you', 'submit']],
    ['Waiting on agent', ['agent']],
    ['Later', ['later']],
    ['Outside this plan', ['outside']],
    ['Closed', ['closed']],
  ]
  return groups.map(([title, turns]) => ({ title, items: all.filter((b) => turns.includes(statusOf(page, b).turn)) })).filter((g) => g.items.length > 0)
}

/** The questions that "Submit to agent" sends: everything saved that no agent has replied to. */
export const toSubmit = (page: Page, { you }: Blockers): Extract<Yours, { kind: 'question' }>[] =>
  you.filter((b) => b.kind === 'question').filter((b) => statusOf(page, b).turn === 'submit')

const and = (a: string[]) => (a.length < 2 ? a.join('') : `${a.slice(0, -1).join(', ')} and ${a.at(-1)}`)

/** "Sends 3: rewrite 1.3 and review your answers to 1.2 and 1.4." */
export function sends(page: Page, blockers: Blockers): string {
  const all = toSubmit(page, blockers)
  const of = (what: Question['submit']) => all.filter((b) => b.task.question!.submit === what).map((b) => b.key)
  const [rewrite, review] = [of('clarify'), of('review')]
  const parts = [rewrite.length > 0 && `rewrite ${and(rewrite)}`, review.length > 0 && `review your ${review.length > 1 ? 'answers' : 'answer'} to ${and(review)}`]
  if (all.length === 0) return 'No new answers to submit.'
  return `Sends ${all.length}: ${and(parts.filter((p) => p !== false))}. Uses your Claude plan’s limits.`
}

/** Why a run has no reply, for the user. */
export function problemText(r: Run): string {
  const said = r.detail && ` It said: “${r.detail.replace(/\.$/, '')}”.`
  switch (r.problem) {
    case 'not_installed':
      return 'Claude Code isn’t on this machine’s PATH anymore.'
    case 'outdated':
      return 'This Claude Code is too old to be kept read-only, so gad didn’t use it. Update it, and submit again.'
    case 'not_logged_in':
      return 'Claude Code isn’t logged in on this machine. Run `claude` in a terminal, log in, and submit again.'
    case 'usage_limit':
      return `You’ve reached your Claude plan’s usage limit. Submit again once it resets.${said}`
    case 'too_slow':
      return 'The agent hadn’t replied after 5 minutes, so gad stopped it.'
    case 'bad_reply':
      return `The agent replied, but not with something that gad can use${r.detail ? ` (${r.detail.replace(/\.$/, '')})` : ''}. Submitting again often works.`
    default:
      return `The agent stopped with an error.${said}`
  }
}
