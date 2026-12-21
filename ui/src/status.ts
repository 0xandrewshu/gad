// Whose turn it is on each blocker, for the Blockers tab. No React here, so that Node's test runner can run
// it (status.test.js).

import { blockerHref, isFiled, isWaiting, priorityOf, type Blocker, type Blockers, type Yours } from './needs.ts'
import { isClosed, type Comment, type Page, type PageAgent, type Question, type Run, type Started } from './plan.ts'
import { byPriority } from './priority.ts'
import { closedWords, LABEL, lastClosedFirst, TURN, words, type StateTurn } from './states.ts'
import { stageText, workOn } from './runs.ts'
import { clock } from './time.ts'

/** Whose turn it is: a stored state's, or a blocker outside the plan, or one nobody can answer in a closed plan. */
export type Turn = StateTurn | 'outside' | 'closed'

/** text is empty for one that says what it waits for instead. since is when an agent started, for a clock after the
 * text. closed is when a done or dropped one was closed. */
export type Status = { turn: Turn; text: string; since?: string; closed?: string }

export const runOf = (page: Page, task: string): Run | undefined => page.agent.runs.find((r) => r.task === task)
/** The agent of another session that has a question, when this page has none at work on it. */
export const startedOn = (page: Page, task: string): Started | undefined => (isLive(runOf(page, task)) ? undefined : page.started.find((s) => s.task === task))
export const isLive = (r?: Run) => r?.state === 'running' || r?.state === 'waiting'

/** What agents are at work on in a plan, also on other servers and machines: each question or action, and what for. The
 * plan is loaded again when one of these is gone, since an agent is done with it. */
export const atWork = (a: PageAgent): string[] => [
  ...a.runs.filter(isLive).map((r) => r.task),
  ...a.work.filter((w) => w.live).map((w) => `${w.task} ${w.kind}`),
]

/** What the user wrote last on a question, if it's still what counts or an agent replied to it. */
/** A thread as the page lists it, newest first, by the time each comment shows: the user's last change, an agent's
 * posting. One without a time is what the user wrote last. */
export function newestFirst<C extends { actor: string; created_at: string; updated_at: string }>(cs: C[]): C[] {
  const at = (c: C) => (c.actor === 'user' ? c.updated_at : c.created_at) || '~'
  return [...cs].reverse().sort((a, b) => (at(a) < at(b) ? 1 : at(a) > at(b) ? -1 : 0))
}

/** A thread as the Conversation shows it: the entries that say what an agent changed, proposed or didn't change come
 * out from under the note they answer, to stand on their own beside the comments, in time. */
export function conversation<C extends { entry: unknown; replies: C[] }>(cs: C[]): C[] {
  const out: C[] = []
  // An entry shows no replies: one written under it stands beside it too.
  const take = (e: C) => {
    const s = strip(e)
    out.push({ ...s, replies: [] }, ...s.replies)
  }
  const strip = (c: C): C => ({ ...c, replies: c.replies.filter((r) => (r.entry ? (take(r), false) : true)).map(strip) })
  const kept = cs.filter((c) => (c.entry ? (take(c), false) : true)).map(strip)
  return [...kept, ...out]
}

/** A Conversation's comments, with an Undone entry for each change taken back since: dated when it was undone, by
 * whoever undid it. The change's own entry stays, struck through. */
export function withUndos<C extends { id: string; kind: string; actor: string; created_at: string; updated_at: string; entry: { undone_at: string; undone_by: string } | null }>(cs: C[]): C[] {
  const undos = cs
    .filter((c) => c.kind === 'changed' && c.entry?.undone_at)
    .map((c) => ({ ...c, id: `${c.id}:undone`, kind: 'undone', actor: c.entry!.undone_by, created_at: c.entry!.undone_at, updated_at: c.entry!.undone_at }))
  return [...cs, ...undos]
}

type Said = { kind: string; actor: string; sent_back: string; created_at: string; entry: { request: { status: string; step: string } | null } | null; replies: Said[] }

/** The proposals in a thread that wait on the user: drafts nobody has applied or discarded yet. */
export function waitingProposals<C extends Said>(cs: C[]): C[] {
  const out: C[] = []
  const walk = (cs: C[]) =>
    cs.forEach((c) => {
      if (c.kind === 'proposed' && c.entry?.request?.status === 'open' && c.entry.request.step === 'draft') out.push(c)
      walk(c.replies as C[])
    })
  walk(cs)
  return out
}

/** What came of what the user wrote last, when it was a note they picked Something else instead for: the entry its run
 * left, changed or unchanged, if it has finished. */
export function noteResult<C extends Said>(cs: C[]): { note: C; entry?: C } | undefined {
  const note = cs.findLast((c) => c.actor === 'user' && (c.kind === 'answer' || c.kind === 'send_back'))
  if (note?.sent_back !== 'other') return undefined
  return { note, entry: (note.replies as C[]).findLast((r) => r.kind === 'changed' || r.kind === 'unchanged') }
}

/** What the user and agents wrote on a blocker of the plan. */
export const repliesOf = (b: Blocker): Comment[] => (b.kind === 'question' ? b.task.question!.replies : b.waits.replies)

export const lastSaid = (q: Question): Comment | undefined => q.replies.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')

/** The agent's reply to that: a rewrite or a review, or to a question sent back, the plain reply it saves when it
 * only explains and leaves the question as it was. */
export const replyTo = (c?: Comment): Comment | undefined =>
  c?.replies.findLast((r) => r.kind === 'rewrite' || r.kind === 'review' || (c.kind === 'send_back' && r.kind === 'comment' && r.actor !== 'user'))

/** The number of the question or action that took this one's place ("B6"), '' when none did. Its outcome says so
 * (store.ReplaceQuestion). */
const tookPlace = (outcome: string) => /^Dropped: replaced by ([\w.]+): /.exec(outcome)?.[1] ?? ''

type Place = { number: string; href: string; why: string }

/** Every question and action of a plan that another took the place of. */
const replaced = (page: Page): (Place & { by: string })[] => [
  ...page.questions.map((t) => ({ number: t.slug, href: blockerHref(t.slug), outcome: t.comments_html ?? '' })),
  // An action's outcome comes without the word that says it's dropped.
  ...page.actions.map((a) => ({ number: a.number, href: blockerHref(a.id), outcome: a.state === 'dropped' ? `Dropped: ${a.outcome_html}` : '' })),
].flatMap(({ number, href, outcome }) => {
  const by = tookPlace(outcome)
  return by ? [{ number, href, by, why: outcome.replace(/^[^:]*:[^:]*: */, '') }] : []
})

/** What took the place of the question or action with this number, and why. */
export function replacedBy(page: Page, number: string): Place | undefined {
  const old = replaced(page).find((r) => r.number === number)
  const action = page.actions.find((a) => a.number === old?.by)
  return old && { number: old.by, href: blockerHref(action?.id ?? old.by), why: old.why }
}

/** What the question or action with this number took the place of, and why. */
export const replaces = (page: Page, number: string): Place | undefined => replaced(page).find((r) => r.by === number)

export function statusOf(page: Page, b: Blocker): Status {
  const s = activeStatus(page, b)
  return isClosed(page) && (s.turn === 'you' || s.turn === 'ready' || s.turn === 'later') ? { turn: 'closed', text: 'Not open for answers' } : s
}

const IN_SHARED = 'waits in the shared gad'

/** The stored state, and a few words on how far it is. */
function activeStatus(page: Page, b: Blocker): Status {
  if (b.kind === 'outside') return { turn: 'outside', text: '' }
  const q = b.kind === 'question' ? b.task.question! : undefined
  const { status, step, submit } = b.kind === 'ask' ? b.waits : q!
  const number = b.kind === 'ask' ? b.waits.number : b.key // runs and starts go by number
  const run = runOf(page, number)
  const work = workOn(page, number)
  const other = startedOn(page, number)
  // It waits for the agents of the shared database, which this one was copied from: the ones here leave it alone.
  const copied = page.agent.copied.includes(number) && !isLive(run)
  if (copied && isFiled({ status, step })) return { turn: 'filed', text: 'Waits in the shared gad' }
  if (isFiled({ status, step }) && !isLive(run)) {
    // Its only words are where its review is: "Reviewing 0:22".
    const { text, since } = work ? stageText(work) : { text: 'queued' }
    return { turn: 'filed', text: text[0].toUpperCase() + text.slice(1), since }
  }
  const turn: StateTurn = isLive(run) ? 'review' : TURN[status]
  const closed = turn === 'done' || turn === 'dropped' ? (b.kind === 'ask' ? b.waits : q!).resolved_at || undefined : undefined
  const at = (more = '', since?: string): Status => ({ turn, text: closed ? closedWords(turn, closed, more) : words(turn, more), since, closed })
  const back = q ? q.sent_back : b.kind === 'ask' ? b.waits.sent_back : ''
  const note = noteResult(repliesOf(b))?.entry?.kind // what came of a note for Something else instead
  switch (turn) {
    case 'review':
      if (copied) return at(IN_SHARED)
      if (work) {
        const { text, since } = stageText(work)
        return at(text, since)
      }
      // Just sent, or on a server from before it kept the stages.
      if (run?.state === 'running') return at('writing', run.started_at)
      if (run?.state === 'waiting') return at('queued')
      if (other) return at('an agent has it')
      return at(back === 'changes' || page.agent.off || !submit ? 'for the next agent' : '')
    case 'ready':
      return at(back === 'clarify' ? 'asked to clarify' : back === 'changes' ? 'changes asked' : back === 'other' ? 'something else asked' : '')
    case 'you': {
      // A question on a paused task can't be answered yet.
      if (b.kind === 'question' && isWaiting(b.task)) return { turn: 'later', text: words('later') }
      if (step === 'failed') return at('agent failed')
      if (note === 'unchanged') return at('an agent changed nothing')
      const old = replaces(page, number)
      if (old && !repliesOf(b).some((c) => c.kind === 'answer' || c.kind === 'send_back')) return at(`replaces ${old.number}`)
      if (!q) return at()
      const said = lastSaid(q)
      return at(run?.state === 'changed' ? 'changed' : replyTo(said)?.kind === 'rewrite' ? 'rewritten' : !said && q.replies.some((c) => c.kind === 'raised') ? 'new' : '')
    }
    case 'dropped': {
      const next = replacedBy(page, number)
      return at(next ? `replaced by ${next.number}` : note === 'changed' ? 'for your note' : '')
    }
    case 'done': {
      const check = q && replyTo(lastSaid(q))
      if (check?.kind !== 'review') return at(note === 'changed' ? 'for your note' : '')
      return at(check.questions.length > 0 ? `raised ${check.questions.join(' and ')}` : check.verdict === 'concern' ? 'concern' : '')
    }
  }
  return at()
}

/** "With an agent · writing 0:14". */
export const statusText = (s: Status, now = Date.now()) => s.text + (s.since ? ` ${clock(Math.max(0, (now - Date.parse(s.since)) / 1000))}` : '')

/** The same for the list, whose heading says already that an agent has it: "Writing". */
export const underHeading = (s: Status): Status => {
  const text = s.turn === 'review' && s.text.startsWith(`${LABEL.review} · `) ? s.text.slice(LABEL.review.length + 3) : s.text
  return { ...s, text: text.charAt(0).toUpperCase() + text.slice(1) }
}

export type Group = { turn: Turn; title: string; items: Blocker[] }

/** How many blockers wait for a reply now: as many as the list has under "Ready for you", and those with a proposal
 * that waits on the user. */
export const countOnYou = (page: Page, { you, later }: Blockers) =>
  [...you, ...later].filter((b) => ['you', 'ready'].includes(statusOf(page, b).turn) || waitingProposals(repliesOf(b)).length > 0).length

/** The list, by state, with the highest priority first, and the done and dropped ones with the last closed first. A group with nothing in it is left out. */
export function groupsOf(page: Page, { you, later, outside }: Blockers): Group[] {
  const all = [...you, ...later, ...outside]
  const turns: Turn[] = ['you', 'ready', 'review', 'filed', 'later', 'outside', 'done', 'dropped', 'closed']
  const title = (t: Turn) => (t === 'outside' ? 'Outside this plan' : t === 'closed' ? 'Closed' : LABEL[t])
  const status = new Map(all.map((b) => [b, statusOf(page, b)]))
  const closed = (b: Blocker) => status.get(b)!.closed ?? ''
  const of = (turn: Turn) => all.filter((b) => status.get(b)!.turn === turn).sort((a, b) => lastClosedFirst(closed(a), closed(b)) || byPriority(priorityOf(a), priorityOf(b)))
  return turns.map((turn) => ({ turn, title: title(turn), items: of(turn) })).filter((g) => g.items.length > 0)
}

/** What the button sends to agents: the replies and finished actions that no review has closed. */
export const toSubmit = (page: Page, { you }: Blockers): Yours[] =>
  you.filter((b) => {
    const { submit, status, number } = stored(b)
    // With no agent to start here, what's sent already is with the next one.
    return !!submit && !((page.agent.off || page.agent.copied.includes(number)) && status === 'review') && !isLive(runOf(page, number)) && !startedOn(page, number)
  })

/** What Send needs of a question or an action. */
export const stored = (b: Yours) => (b.kind === 'question' ? { number: b.key, ...b.task.question! } : b.waits)

const and = (a: string[]) => (a.length < 2 ? a.join('') : `${a.slice(0, -1).join(', ')} and ${a.at(-1)}`)

/** The button that sends answers to an agent, on a plan and on a request: "Submit 2 answers to agent". */
export const submitLabel = (n: number) => (n === 0 ? 'Submit to agent' : `Submit ${n} ${n === 1 ? 'answer' : 'answers'} to agent`)

/** What the button is called, and what it does: optional, since the next agent on the plan replies to a question sent back. */
export function sends(page: Page, blockers: Blockers): { label: string; text: string } {
  const all = toSubmit(page, blockers)
  const of = (what: Question['submit']) => all.filter((b) => stored(b).submit === what).map((b) => stored(b).number)
  const [rewrite, check, other] = [[...of('clarify'), ...of('changes')], of('review'), of('other')]
  const label = submitLabel(all.length)
  if (all.length === 0) return { label, text: `There’s nothing ${page.agent.runs.some(isLive) ? 'more ' : ''}to send.` }
  const text = [
    rewrite.length > 0 && `An agent replies to ${rewrite.length > 2 ? `${rewrite.length} questions` : and(rewrite)}.`,
    check.length > 0 && `An agent checks your ${check.length > 1 ? 'answers' : 'answer'} to ${and(check)}, and the work that waits starts once it has.`,
    other.length > 0 && `An agent does what you asked on ${and(other)}.`,
    page.agent.off ? 'It goes to the next agent on this plan.' : 'Uses your Claude plan’s limits.',
  ]
  return { label, text: text.filter((t) => t !== false).join(' ') }
}

/** Why a run has no reply, for the user. */
export function problemText(r: Run): string {
  const said = r.detail && ` It said: “${r.detail.replace(/\.$/, '')}”.`
  switch (r.problem) {
    case 'machine':
      return r.detail
    case 'not_installed':
      return 'Claude Code isn’t on this machine’s PATH anymore.'
    case 'outdated':
      return 'This Claude Code is too old for gad to use. Update it, and try again.'
    case 'not_logged_in':
      return 'Claude Code isn’t logged in on this machine. Run `claude` in a terminal, log in, and try again.'
    case 'usage_limit':
      return `You’ve reached your Claude plan’s usage limit. Try again once it resets.${said}`
    case 'too_slow':
      return 'The agent hadn’t replied after 10 minutes, so gad stopped it.'
    case 'taken':
      return 'Another agent started on it first.'
    case 'bad_reply':
      return `The agent replied, but not with something that gad can use${r.detail ? ` (${r.detail.replace(/\.$/, '')})` : ''}. Trying again often works.`
    default:
      return `The agent stopped with an error.${said}`
  }
}
