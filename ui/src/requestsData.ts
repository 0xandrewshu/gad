// The Requests page's data, and what it shows of it. No React here, so it's tested with node.
import { closedWords, LABEL, lastClosedFirst, TURN, words, type Mark, type StateTurn } from './states.ts'
import type { Comment, ConvEntry, Run, Work } from './plan'
import { byPriority, type Priority } from './priority.ts'
import { writeFolds, type Folds } from './planOrder.ts'
import { stageNow, stageText } from './runs.ts'
import { newestFirst, withUndos } from './status.ts'

export type RequestPlan = {
  plan_id: string
  plan_slug: string
  role: string
  plan_version: string | null
}

export type Request = {
  id: string
  slug: string
  title: string
  kind: 'close' | 'archive' | 'combine' | 'spin_off' | 'update' | 'new_plan' | 'general' | 'reopen' | 'review' | 'undo'
  status: 'open' | 'ready' | 'review' | 'done' | 'dropped' // whose turn
  step: 'questions' | 'draft' | 'failed' | 'answers' | 'queued' | 'checking' | 'applying' | 'changed' | 'unchanged' | 'reopened' | null
  body: string | null
  action: string | null
  check_only: boolean
  priority: Priority
  folders?: string[] // more folders its agent reads: the git repos in each
  proposal: { changes: Change[] } | null
  error: string | null
  actor: string
  finished_at: string | null
  created_at: string
  updated_at: string
  plans: RequestPlan[]
  blockers?: RequestBlocker[]
}

/** A question or an action on a request, B1 and on. */
export type RequestBlocker = {
  id: string
  slug: string
  title: string
  kind: 'user_question' | 'user_action'
  body: string | null
  outcome: string | null
  resolved_at: string | null
  status: 'open' | 'ready' | 'review' | 'done' | 'dropped'
  step: 'clarify' | 'other' | null // the reply sends it back: to clarify it, or for something else instead
  priority: Priority
  thread: ReqComment[]
  created_at: string
  updated_at: string
}

/** What a request's agents are doing (GET /api/requests/{number}/agent): its check, and its reply to the user's last
 * message, while they wait, run, or failed. */
export type RequestAgent = {
  off: '' | 'turned_off' | 'not_installed' | 'no_checkout' | 'copied'
  where: string // turned_off: the setting that did it
  max: number
  running: number
  reviewer: boolean
  runs: (Run & { task: 'check' | 'reply'; ahead: number })[]
  work: Work[] // the runs that go on, with their stages, also another server's
  reviews: Work[] // those that ended, oldest first
}

/** agentLine is what the page says about a request's agents: the run under way first, also another server's, then one
 * that failed; null when there's nothing to say. */
export function agentLine(status: Request['status'], a: RequestAgent): { kind: 'busy' | 'wait' | 'failed' | 'off'; text: string; since?: string; run?: Run; work?: Work } | null {
  const what = (r: { task: string }) => (r.task === 'check' ? 'writing the changes' : 'writing a reply to you')
  const work = a.work.find((w) => stageText(w).since)
  if (work) {
    const made = work.task === 'check' ? 'drafts' : 'reply'
    const { since } = stageText(work)
    const text = { checking: `Another agent is reviewing the ${made}`, rewriting: `The agent is fixing its ${made}` }[stageNow(work)!.stage as string]
    return { kind: 'busy', text: text ?? `An agent is ${what(work)}`, since, work }
  }
  const running = a.runs.find((r) => r.state === 'running')
  if (running) return { kind: 'busy', text: `An agent is ${what(running)}`, since: running.started_at }
  const waits = (ahead: number) => `Waiting for an agent to be free${ahead ? ` · ${ahead} ahead` : ''}`
  const waiting = a.runs.find((r) => r.state === 'waiting')
  if (waiting) return { kind: 'wait', text: `${waits(waiting.ahead)} · ${a.running} of ${a.max} at work now` }
  const elsewhere = a.work.find((w) => w.live) // in another server's queue, whose agents this one can't count
  if (elsewhere) return { kind: 'wait', text: waits(elsewhere.ahead) }
  const failed = a.runs.find((r) => r.state === 'failed' || r.state === 'stopped')
  if (failed) return { kind: 'failed', text: failed.task === 'check' ? 'The agent didn’t finish checking it' : 'The agent didn’t reply to your message', run: failed }
  if (a.off === 'copied') return { kind: 'off', text: 'Waits in the shared gad, which this one was copied from: its agents have it' }
  if (status === 'review') {
    if (a.off === 'turned_off') return { kind: 'off', text: `No agent can start: this server’s agents are turned off (${a.where})` }
    if (a.off === 'not_installed') return { kind: 'off', text: 'No agent can start: Claude Code isn’t on this machine’s PATH' }
    if (a.off === 'no_checkout') return { kind: 'off', text: 'No agent can start: gad serve runs outside a git checkout' }
    return { kind: 'wait', text: 'Queued: an agent starts on it in a few seconds' }
  }
  return null
}

/** A request in the list, with how many issues it has and how many have no answer. */
export type Listed = Request & {
  issues: number
  open: number
  open_blockers: number // not settled yet, whoever's turn it is, as on the Plans page
  undone_by?: string
}

/** One change that a check proposed. */
export type Change = {
  op: string
  plan?: string
  task?: string
  status?: string
  priority?: string
  title?: string
  body?: string
  to_plan?: string
  kind?: string
  waits_on?: string
  old?: string
  new?: string
  why?: string
}

export type ReqComment = {
  id: string
  parent_id: string | null
  kind: 'check' | 'issue' | 'answer' | 'send_back' | 'comment' | 'step' | 'undo'
  verdict: string | null
  body: string
  actor: string
  created_at: string
  updated_at: string
}

export type Issue = ReqComment & { answer: ReqComment | null }

export type RequestPage = {
  request: Request
  comments: ReqComment[]
  issues: Issue[]
  open: number
  changes: string[]
  undone_by: string
  undo_asked: string // an open request that asks an agent to undo it
  // The Request tab
  counts: Counts
  lead: string
  messages: Message[] // newest first
  groups: BlockerGroup[]
  artifacts: PageArtifact[]
}

/** What the Request tab's cards count, and what the page doesn't show. */
export type Counts = { draft_plans: number; blockers: number; messages: number; artifacts: number }

export type Message = {
  id: string
  from: 'you' | 'agent'
  title: string // You asked, You wrote, An agent wrote
  body: string
  html: string
  parent_id?: string
  created_at: string
  kind: '' | 'changed' | 'proposed' | 'unchanged' // an entry that says what an agent's reply changed; '' for a message
  entry: ConvEntry | null
}

/** The conversation as a plan's Conversation draws it: messages and entries, with an Undone entry for each change
 * taken back since, newest first. */
export const conversationOf = (ms: Message[]): Comment[] =>
  newestFirst(
    withUndos(
      // oldest first, as a thread is: newestFirst keeps the server's order among messages of one moment
      [...ms].reverse().map((m): Comment => ({
        id: m.id, kind: m.kind || 'comment', verdict: '', actor: m.from === 'you' ? 'user' : 'agent', body_html: m.html, started_at: '',
        created_at: m.created_at, updated_at: m.created_at, questions: [], replies: [], sent_back: '', entry: m.entry,
      })),
    ),
  )

export type GroupedBlocker = { id: string; plan?: string; slug: string; title: string; kind: string; status: string; step?: string }

export type BlockerGroup = {
  key: Turn | 'outside'
  title: string
  blockers: GroupedBlocker[]
}

export type PageArtifact = { label: string; title: string; about: string; kind: 'note' | 'link' | 'plan'; target: string }

/** The cards after the request's status and priority, in order: the number, what it counts, and the section it links to. Plans
 * with a draft have one only while there are any. */
export function cards(c: Counts): { n: number; text: string; href: string; title: string }[] {
  const s = (n: number, one: string, many: string) => (n === 1 ? one : many)
  return [
    { n: c.blockers, text: s(c.blockers, 'blocker', 'blockers'), href: '#blockers', title: 'Waiting on you' },
    ...(c.draft_plans ? [{ n: c.draft_plans, text: s(c.draft_plans, 'plan with a draft', 'plans with a draft'), href: '#artifacts', title: 'Changed once you apply the drafts' }] : []),
  ]
}

/** The line on what happens next, with what comes before its colon apart, to be strong. Undefined when it says no more than the
 * status does. */
export function leadParts(lead: string): { head: string; rest: string } | undefined {
  if (!lead || lead === 'Done.') return undefined
  const i = lead.indexOf(': ')
  return i < 0 ? { head: '', rest: lead } : { head: lead.slice(0, i + 1), rest: lead.slice(i + 2) }
}

/** A draft whose changes wait for the user to apply or discard them. */
export const drafted = (r: Pick<Request, 'status' | 'step'>) => r.status === 'open' && r.step === 'draft'

/** It waits for replies to its blockers, or for them to be sent. */
export const asking = (r: Pick<Request, 'status' | 'step'>) => r.status === 'ready' || (r.status === 'open' && r.step === 'questions')

export const failed = (r: Pick<Request, 'status' | 'step'>) => r.status === 'open' && r.step === 'failed'
/** The user took a finished request back: it waits for them to try it again or close it. */
export const reopened = (r: Pick<Request, 'status' | 'step'>) => r.status === 'open' && r.step === 'reopened'
/** Whether the request is finished, so it can be reopened. */
export const reopenable = (r: Pick<Request, 'status'>) => r.status === 'done' || r.status === 'dropped'

/** Whether the request can be cancelled, as the request's page offers it: while it's in review, while it asks and no draft
 * waits for the answers, or once it failed. */
export const cancellable = (r: Pick<Request, 'status' | 'step' | 'check_only'>) =>
  r.status === 'review' || (asking(r) && !r.check_only) || failed(r) || reopened(r)

/** Whether the request isn't finished, so it can be dropped from the list, whatever it's at. */
export const inFlight = (r: Pick<Request, 'status'>) => !reopenable(r)

/** Whether dropping it loses changes drafted for the user: a draft, or one that asks something before its drafts can be
 * applied. Reopening it doesn't bring them back (Request.HoldsDrafts in go/internal/store/carry.go). */
export const holdsDrafts = (r: Pick<Request, 'status' | 'step' | 'check_only' | 'proposal'>) =>
  drafted(r) || (asking(r) && r.check_only && (r.proposal?.changes?.length ?? 0) > 0)

/** The call that drops a request: a draft is discarded, which takes its changes away too, and anything else cancelled. */
export const dropCall = (r: Pick<Request, 'status' | 'step'>) => (drafted(r) ? 'discard' : 'cancel')

/** Whether the list offers to reopen it. gad refuses an undo: that takes a new request. */
export const canReopen = (r: Pick<Request, 'status' | 'kind'>) => reopenable(r) && r.kind !== 'undo'

export type Turn = StateTurn

/** Whose turn it is, from the stored status. */
export const turnOf = (r: Pick<Request, 'status'>): Turn => TURN[r.status]

/** Where a request stands: a mark, the state, and how far it is in it or why it's the user's, if there's more to say. */
export function standingOf(r: Listed, undoneBy = r.undone_by ?? ''): { mark: Mark; state: string; more: string } {
  if (undoneBy) return { mark: 'undone', state: `Undone by ${undoneBy}`, more: '' }
  const turn = turnOf(r)
  return { mark: turn, state: LABEL[turn], more: more(r) }
}

/** The status line under a request: a mark and words, as the Blockers tab writes them. */
export function statusOf(r: Listed, undoneBy?: string): [Mark, string] {
  const { mark, state, more } = standingOf(r, undoneBy)
  return [mark, state + (more && ` · ${more}`)]
}

/** How far it is, or why it's the user's. */
function more(r: Listed): string {
  if (drafted(r)) return 'draft ready'
  if (failed(r)) return 'agent failed'
  if (reopened(r)) return 'reopened'
  if (r.status === 'open' && r.issues > 0) return r.open === r.issues ? `${r.issues} ${r.issues === 1 ? 'blocker' : 'blockers'}` : `${r.open} of ${r.issues} left`
  if (r.status === 'review') return r.step === 'applying' || r.step === 'queued' ? r.step : '' // the request's page says which stage it's in (agentLine)
  return r.status === 'done' && r.step === 'unchanged' && r.check_only ? 'checked only' : ''
}

/** A section of the Requests page. key names it in the address's folds: `closed`, the finished ones, starts folded (isOpen in
 * planOrder.ts). note says what its requests wait for. */
export type RequestGroup = { key: string; title: string; note: string; requests: Listed[] }

/** The page's sections, in order, without the empty ones: oldest first, but the finished ones newest first. */
export function groups(rs: Listed[]): RequestGroup[] {
  const of = (...turns: Turn[]) => rs.filter((r) => turns.includes(turnOf(r))).sort(byNumber)
  const out: RequestGroup[] = [
    { key: 'you', title: LABEL.you, note: 'Apply a draft, answer blockers, or try again.', requests: of('you') },
    { key: 'ready', title: LABEL.ready, note: 'You answered the blockers. Submit them to the agent to go on.', requests: of('ready') },
    { key: 'review', title: LABEL.review, note: 'Nothing to do until the agent is done.', requests: of('review') },
    { key: 'closed', title: 'Done and dropped', note: 'Nobody works on these.', requests: of('done', 'dropped').reverse() },
  ]
  return out.filter((g) => g.requests.length > 0)
}

export type SortColumn = 'number' | 'blockers' | 'priority' | 'created' | 'updated'
export type Sort = { column: SortColumn; down: boolean }

const compare: Record<SortColumn, (a: Listed, b: Listed) => number> = {
  number: (a, b) => byNumber(a, b),
  blockers: (a, b) => a.open_blockers - b.open_blockers,
  priority: (a, b) => byPriority(b.priority, a.priority), // the highest is the most, as on the Plans page
  created: (a, b) => a.created_at.localeCompare(b.created_at),
  updated: (a, b) => a.updated_at.localeCompare(b.updated_at),
}

/** The sort in the address; undefined until the user picks one, when each section has its own (sortOf). */
export function readSort(search: string): Sort | undefined {
  const [, minus, column] = new URLSearchParams(search).get('sort')?.match(/^(-?)(.*)$/) ?? []
  return column && Object.hasOwn(compare, column) ? { column: column as SortColumn, down: minus === '-' } : undefined
}

/** The address of a sort, if one was picked, and the folds. */
export function writeQuery(sort: Sort | undefined, folds: Folds): string {
  const q = new URLSearchParams()
  if (sort) q.set('sort', (sort.down ? '-' : '') + sort.column)
  writeFolds(q, folds)
  return q.size > 0 ? '?' + q.toString().replaceAll('%2C', ',') : ''
}

/** How a section is sorted: as the user picked for them all, else the highest priority first, and the finished ones, whose
 * priority no longer matters, newest first. */
export const sortOf = (rows: Listed[], picked?: Sort): Sort => picked ?? (rows.every(reopenable) ? { column: 'number', down: true } : { column: 'priority', down: true })

/** The sort after a click on a column: the other way round, or a new column's newest or highest first. */
export const nextSort = (now: Sort, column: SortColumn): Sort => ({ column, down: now.column === column ? !now.down : true })

/** A section's requests in that order. Equal ones stay as groups has them. */
export const sortRequests = (rows: Listed[], { column, down }: Sort) => rows.toSorted((a, b) => (down ? compare[column](b, a) : compare[column](a, b)))

const byNumber = (a: Listed, b: Listed) => Number(a.slug) - Number(b.slug)

/** How many requests wait on the user: the count in the bar. */
export const yours = (rs: Listed[]) => rs.filter((r) => r.status === 'open' || r.status === 'ready').length

/** An issue as readCheck writes it: "**Title**", what it's about, "- A: text" for each option, and "Recommendation: A." */
export type Parsed = {
  title: string
  text: string[]
  options: { key: string; text: string }[]
  recommended: string
}

export function parseIssue(body: string): Parsed {
  const lines = body.split('\n')
  const title = (lines[0] ?? '').replace(/^\*\*(.*)\*\*$/, '$1')
  const options: Parsed['options'] = []
  let recommended = ''
  const text: string[] = []
  let para: string[] = []
  const flush = () => {
    if (para.length) text.push(para.join(' '))
    para = []
  }
  for (const line of lines.slice(1)) {
    const o = line.match(/^- ([A-Za-z0-9]+): (.+)$/)
    const r = line.match(/^Recommendation: ([A-Za-z0-9]+)\.?$/)
    if (o) options.push({ key: o[1], text: o[2] })
    else if (r) recommended = r[1]
    else if (line.trim() === '') flush()
    else para.push(line.trim())
  }
  flush()
  return { title, text, options, recommended }
}

// The rejection options, as on a plan's Blockers tab: a question can take an answer of the user's own, or go back. Their
// keys have a colon, which an option's key can't (parseIssue), so an option keyed clarify is an answer.
export const NEW = ':new'
export const CLARIFY = ':clarify'
export const WORDS = ':words'
/** "Something else instead": not an answer, a note on what to do in its place, for the next check. */
export const OTHER = ':other'
const MARK_OTHER = 'Other:'

/** Whether a send-back is "Something else instead", and its note without the mark. */
export const otherNote = (body: string) => (body.startsWith(MARK_OTHER) ? body.slice(MARK_OTHER.length).trim() : undefined)

/** What saving a pick of a request's question posts: the blocker's endpoint and its body. Only the built-in clarify sends
 * it back; an option is answered by its key, whatever the key. */
export function answerCall(key: string, text: string): ['send_back' | 'answer', object] {
  if (key === CLARIFY) return ['send_back', { comment: text || 'Please clarify.' }]
  if (key === OTHER) return ['send_back', { other: true, comment: text }]
  if (key === NEW || key === WORDS) return ['answer', { option: '', comment: text }]
  return ['answer', { option: key, comment: text }]
}

/** An answer as the API saves it: "B: Wait. <comment>" for an option, or only the comment. */
export function parseAnswer(body: string, options: Parsed['options']): { key: string; comment: string } {
  for (const o of options) {
    const head = `${o.key}: ${o.text.replace(/\.$/, '')}.`
    if (body === head || body.startsWith(head + ' ')) return { key: o.key, comment: body.slice(head.length).trim() }
  }
  return { key: '', comment: body }
}

/** The requests that are about a plan, or made it, newest first. */
export const requestsOfPlan = <R extends Pick<Request, 'slug' | 'plans'>>(rs: R[], planID: string) =>
  rs.filter((r) => r.plans.some((p) => p.plan_id === planID)).sort((a, b) => Number(b.slug) - Number(a.slug))

/** The plan's unfinished review request, for the AI's review pill. */
export const reviewing = <R extends Pick<Request, 'slug' | 'plans' | 'kind' | 'status'>>(rs: R[], planID: string) =>
  requestsOfPlan(rs, planID).find((r) => r.kind === 'review' && inFlight(r))

/** The plan's unfinished request to close or to reopen it, unless it's a draft, which only says what it would do. */
export const turning = <R extends Pick<Request, 'slug' | 'plans' | 'kind' | 'status' | 'check_only'>>(rs: R[], planID: string, to: 'close' | 'reopen') =>
  requestsOfPlan(rs, planID).find((r) => inFlight(r) && !r.check_only && (r.kind === to || (to === 'close' && r.kind === 'archive')))

/** A check's notes: those of the latest check, which saves them all at once. */
export function lastChecks(cs: ReqComment[]): ReqComment[] {
  const checks = cs.filter((c) => c.kind === 'check')
  const at = checks.at(-1)?.created_at
  return checks.filter((c) => c.created_at === at)
}

/** A new task's priority after what describes it, when it isn't the default, as the server's priorityWords
 * (api/replychanges.go). */
const priorityWords = (p?: string) => (!p || p === 'medium' ? '' : `, ${p[0].toUpperCase()}${p.slice(1)} priority`)

/** A proposed change, in words: what gad will do. */
export function changeText(c: Change): string {
  switch (c.op) {
    case 'plan_status':
      return `Mark ${c.plan} ${c.status}`
    case 'task_status':
      return `Mark ${c.task} ${c.status}`
    case 'task_priority':
      return `Set ${c.task}'s priority to ${c.priority}`
    case 'note':
      return `Add the note “${c.title}” to ${c.plan}`
    case 'task':
      return `Add the task “${c.title}” to ${c.plan}${priorityWords(c.priority)}`
    case 'edit':
      return c.new ? `In ${c.task || c.plan}, change “${c.old}” to “${c.new}”` : `In ${c.task || c.plan}, remove “${c.old}”`
    case 'todo':
      return `Add the to-do “${c.title}” to ${c.plan}${priorityWords(c.priority)}`
    case 'link':
      return `Link ${c.plan} to ${c.to_plan} (${c.kind})`
    case 'blocker':
      return `Make ${c.task} wait on ${c.waits_on}`
    case 'new_plan':
      return `Make the plan ${c.plan ?? c.title}`
    case 'move_task':
      return `Move ${c.task} to ${c.to_plan}`
    case 'undo':
      return c.status === 'old' ? 'Undo the changes, putting the old text back over later edits' : 'Undo the changes, keeping the later edits'
  }
  return c.op
}

/** What the request does when nobody has checked it yet: the steps of its kind. */
export const KIND_DOES: Record<Request['kind'], string[]> = {
  close: ['Decide from its tasks whether the work was finished or stopped', 'Record what was learned, or why it stopped, in the parent plan or the plan itself', 'Mark the plan completed, or archived when tasks stay open'],
  archive: ['Record why it stopped', 'Mark the work that was done', 'Mark the plan archived. Its open tasks stay open'],
  combine: ['Make a new plan with the open tasks of each', 'Archive the plans, with links to the new one'],
  spin_off: ['Make a new plan with the tasks you picked', 'Move them there, with links between the two plans'],
  undo: ['Take back what the request changed, and keep the later work'],
  update: ['Read the plans and what you asked', 'Draft the changes, plan by plan, for you to apply'],
  new_plan: ['Read what you asked and the plans it names', 'Draft the new plan, for you to apply'],
  general: ['Work out what you asked, and answer it', 'Draft any changes to plans, for you to apply'],
  reopen: ['Check why it was closed, and what changed since', 'Mark the plan active again, with the tasks to take up again', 'Note that it was reopened, and why'],
  review: ['Look for what contradicts itself, the code or other plans', 'Ask you what only you can settle, and draft the fixes', 'Record an AI review of the plan'],
}

/** The kind of request an action asks for, from its first word, as the server's KindOfAction (store/requests.go)
 * finds it: the text up to the first space, with punctuation trimmed from both ends. */
export function kindOfAction(action: string): Request['kind'] {
  const verb = action.toLowerCase().trim().split(' ')[0].replace(/^[.,:;!]+|[.,:;!]+$/g, '')
  if (verb === 'archive') return 'close' // Archive and Close are one action: the agent picks completed or archived
  if (verb === 'close' || verb === 'update' || verb === 'reopen' || verb === 'review') return verb
  if (verb === 'new' || verb === 'create') return 'new_plan'
  return 'general'
}

/** "Review plan", beside a plan's "+ New request": a request already written, to edit before it's sent. Its action makes it
 * a review request (kindOfAction), as ticking the AI's review pill does without the words. */
export const REVIEW = {
  label: 'Review plan',
  hint: 'Find inconsistencies, and plans that need an update',
  action: 'Review',
  text: `Review this plan, and check whether any plan needs to be updated.

- Inconsistencies in this plan: task statuses, descriptions, notes, links and questions that contradict each other, or that no longer match the code and git history.
- Other plans: ones that overlap with this one, contradict it or depend on it, and are now out of date.

Propose a fix for each thing you find, in whichever plan it's in. Ask me where only I can settle it. If nothing is wrong, say what you checked.`,
}

/** Whether a plan can be picked for a request with this action, as the server checks it: none open on
 * it, though Update and a request in words may join others of those two; closed for Reopen; any for those two; open for
 * the rest. */
export function fitsAction(p: { status: string; request?: { holds: boolean; in_words?: boolean } | null }, action: string): boolean {
  const shut = p.status === 'completed' || p.status === 'archived'
  const kind = kindOfAction(action)
  const words = kind === 'update' || kind === 'general' || kind === 'review' // several of these may be open on a plan (one review)
  if (p.request?.holds && !(words && p.request.in_words)) return false
  if (kind === 'reopen') return shut
  return words || !shut
}

/** eachPlan makes a request for each plan in turn, so they're numbered in order. One that fails doesn't stop the rest:
 * what was made and what failed come back apart, so a retry can send only the plans that failed. */
export async function eachPlan<T>(plans: string[], one: (plan: string) => Promise<T>) {
  const ok: { plan: string; request: T }[] = []
  const failed: { plan: string; error: string }[] = []
  for (const plan of plans) {
    try {
      ok.push({ plan, request: await one(plan) })
    } catch (err) {
      failed.push({ plan, error: (err as Error).message })
    }
  }
  return { ok, failed }
}

/** Close is about one plan, so closing several sends one request for each. */
export const onePerPlan = (action: string) => kindOfAction(action) === 'close'

/** The request form's primary button, from the action's kind: what it does once nothing needs the user. */
export function autoLabel(action: string): string {
  const kind = kindOfAction(action)
  if (kind === 'close') return 'Close automatically'
  if (kind === 'update') return 'Update automatically'
  if (kind === 'reopen') return 'Reopen automatically'
  if (kind === 'new_plan') return 'Create automatically'
  return 'Start automatically'
}

/** Where a blocker of a plan the request is about opens in the plan's Blockers tab, whose address names a question by its
 * number and an action by its ID (needs.ts blockersOf). */
export const outsideHref = (b: { plan?: string; id: string; slug: string; kind: string }) =>
  `/plans/${encodeURIComponent(b.plan ?? '')}#blockers-${b.kind === 'user_action' ? b.id : b.slug}`

/** A request's path on the page. */
export const requestPath = (slug: string) => `/requests/${encodeURIComponent(slug)}`

/** planMatches are the plans whose title or slug has every word of q, those whose title starts with q first: the
 * request form's suggestions (RequestForm's PlanPicker). */
export function planMatches<P extends { slug: string; title: string }>(plans: P[], q: string, max = 8): P[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean)
  const first = q.trim().toLowerCase()
  return plans
    .filter((p) => words.every((w) => `${p.title} ${p.slug}`.toLowerCase().includes(w)))
    .sort((a, b) => Number(!a.title.toLowerCase().startsWith(first)) - Number(!b.title.toLowerCase().startsWith(first)))
    .slice(0, max)
}

/** The user hasn't replied to it: it's theirs, or it was dropped first. */
export const unanswered = (b: RequestBlocker) =>
  b.status === 'open' || (b.status === 'dropped' && !b.thread.some((c) => c.kind === 'answer' || c.kind === 'send_back'))

/** When a done or dropped one was closed; "" for the rest. */
const closedAt = (b: Pick<RequestBlocker, 'status' | 'resolved_at'>) =>
  TURN[b.status] === 'done' || TURN[b.status] === 'dropped' ? (b.resolved_at ?? '') : ''

/** How one of a request's blockers stands. */
export function blockerStatus(b: Pick<RequestBlocker, 'status' | 'step' | 'resolved_at'>): { turn: Turn; text: string; closed: string } {
  const turn = TURN[b.status]
  const closed = closedAt(b)
  const more = b.step === 'clarify' ? 'asked to clarify' : b.step === 'other' ? 'something else asked' : ''
  return { turn, text: closed ? closedWords(turn, closed, more) : words(turn, more), closed }
}

/** A group's blockers as the sidebar lists them: the last closed first, and the open ones by priority, then as they came. */
export function sidebarOrder<G extends { id: string }>(group: G[], own: Pick<RequestBlocker, 'id' | 'status' | 'resolved_at' | 'priority'>[]): G[] {
  const at = new Map(own.map((o) => [o.id, closedAt(o)]))
  const priority = new Map(own.map((o) => [o.id, o.priority]))
  return [...group].sort((a, b) => lastClosedFirst(at.get(a.id) ?? '', at.get(b.id) ?? '') || byPriority(priority.get(a.id), priority.get(b.id)))
}
