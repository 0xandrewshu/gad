// The Requests page's data, and what it shows of it. No React here, so it's tested with node.
import type { Run } from './plan'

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
  kind: 'close' | 'archive' | 'combine' | 'spin_off' | 'update' | 'new_plan' | 'general' | 'reopen' | 'undo'
  status: 'queued' | 'checking' | 'waiting' | 'checked' | 'done' | 'failed' | 'cancelled'
  body: string | null
  action: string | null
  check_only: boolean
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
  state: 'open' | 'sent_back' | 'answered'
  thread: ReqComment[]
  created_at: string
  updated_at: string
}

/** What a request's agents are doing (GET /api/requests/{number}/agent): its check, and its reply to the user's last
 * message, while they wait, run, or failed. */
export type RequestAgent = {
  off: '' | 'not_installed' | 'no_checkout'
  max: number
  running: number
  runs: (Run & { task: 'check' | 'reply'; ahead: number })[]
}

/** agentLine is what the page says about a request's agents: the run under way first, then one that failed; null when
 * there's nothing to say. */
export function agentLine(status: Request['status'], a: RequestAgent): { kind: 'busy' | 'wait' | 'failed' | 'off'; text: string; since?: string; run?: Run } | null {
  const what = (r: { task: string }) => (r.task === 'check' ? 'checking this request' : 'writing a reply to you')
  const running = a.runs.find((r) => r.state === 'running')
  if (running) return { kind: 'busy', text: `An agent is ${what(running)}`, since: running.started_at }
  const waiting = a.runs.find((r) => r.state === 'waiting')
  if (waiting)
    return {
      kind: 'wait',
      text: `Waiting for an agent to start ${what(waiting)}: ${waiting.ahead ? `${waiting.ahead} ahead of it, ` : ''}${a.running} of ${a.max} at work now`,
    }
  const failed = a.runs.find((r) => r.state === 'failed' || r.state === 'stopped')
  if (failed) return { kind: 'failed', text: failed.task === 'check' ? 'The agent didn’t finish checking it' : 'The agent didn’t reply to your message', run: failed }
  if (status === 'queued' || status === 'checking') {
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
  undone_by?: string
}

/** One change that a check proposed. */
export type Change = {
  op: string
  plan?: string
  task?: string
  status?: string
  title?: string
  body?: string
  to_plan?: string
  kind?: string
  waits_on?: string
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

/** The Summary's 4 cards. */
export type Counts = { draft_plans: number; blockers: number; messages: number; artifacts: number }

export type Message = {
  id: string
  from: 'you' | 'agent'
  title: string // You asked, You wrote, An agent wrote
  body: string
  html: string
  parent_id?: string
  created_at: string
}

export type GroupedBlocker = { id: string; plan?: string; slug: string; title: string; kind: string; state: string }

export type BlockerGroup = {
  key: 'you' | 'agent' | 'review' | 'answered' | 'outside'
  title: string
  blockers: GroupedBlocker[]
}

export type PageArtifact = { label: string; title: string; about: string; kind: 'note' | 'link' | 'plan'; target: string }

/** The Summary's cards, in order: the number, what it counts, and the section it links to. */
export function cards(c: Counts): { n: number; text: string; href: string }[] {
  const s = (n: number, one: string, many: string) => (n === 1 ? one : many)
  return [
    { n: c.draft_plans, text: s(c.draft_plans, 'plan with a draft', 'plans with a draft'), href: '#artifacts' },
    { n: c.blockers, text: s(c.blockers, 'blocker', 'blockers'), href: '#blockers' },
    { n: c.messages, text: s(c.messages, 'message', 'messages'), href: '#conversation' },
    { n: c.artifacts, text: s(c.artifacts, 'artifact', 'artifacts'), href: '#artifacts' },
  ]
}

/** A draft whose changes wait for the user to apply or discard them. */
export const drafted = (r: Request) => r.status === 'checked' && (r.proposal?.changes.length ?? 0) > 0

/** Whose turn it is: the user's (an issue, or a failed check), an agent's, or nobody's. */
export type Turn = 'you' | 'submit' | 'agent' | 'closed'

export function turnOf(r: Listed): Turn {
  if (r.status === 'waiting') return r.open > 0 ? 'you' : 'submit'
  if (drafted(r)) return 'you'
  if (r.status === 'failed') return 'submit'
  if (r.status === 'queued' || r.status === 'checking') return 'agent'
  return 'closed'
}

export const MARK: Record<Turn, string> = {
  you: '🚨',
  submit: '⏳',
  agent: '⏩',
  closed: '✅',
}

/** The status line under a request: an emoji and words, as the Blockers tab writes them. */
export function statusOf(r: Listed, undoneBy = r.undone_by ?? ''): [string, string] {
  if (undoneBy) return ['↩️', `Undone by ${undoneBy}`]
  switch (r.status) {
    case 'waiting':
      if (r.open === 0) return [MARK.submit, 'Waiting to submit']
      return [
        MARK.you,
        `Waiting for you, ${r.open === r.issues ? `${r.issues} ${r.issues === 1 ? 'blocker' : 'blockers'}` : `${r.open} of ${r.issues} left`}`,
      ]
    case 'failed':
      return [MARK.submit, 'Waiting to submit, failed']
    case 'queued':
      return [MARK.agent, 'Waiting for agent, queued']
    case 'checking':
      return [MARK.agent, r.proposal ? 'Waiting for gad' : 'Waiting for agent, checking']
    case 'checked':
      return drafted(r) ? [MARK.you, 'Draft ready'] : ['🔎', 'Checked only']
    case 'cancelled':
      return ['✖️', 'Cancelled']
    default:
      return [MARK.closed, 'Done']
  }
}

/** The list's headings, in order, each with its requests: oldest first, but the done ones newest first. */
export function groups(rs: Listed[]): [string, Listed[]][] {
  const out: [string, Listed[]][] = [
    ['Waiting on you', rs.filter((r) => turnOf(r) === 'you' || turnOf(r) === 'submit').sort(byNumber)],
    ['Waiting on agent', rs.filter((r) => turnOf(r) === 'agent').sort(byNumber)],
    ['Done', rs.filter((r) => turnOf(r) === 'closed').sort((a, b) => byNumber(b, a))],
  ]
  return out.filter(([, items]) => items.length > 0)
}

const byNumber = (a: Listed, b: Listed) => Number(a.slug) - Number(b.slug)

/** How many requests wait on the user: the count in the bar. */
export const yours = (rs: Listed[]) => rs.filter((r) => turnOf(r) !== 'agent' && turnOf(r) !== 'closed').length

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

/** What saving a pick of a request's question posts: the blocker's endpoint and its body. Only the built-in clarify sends
 * it back; an option is answered by its key, whatever the key. */
export function answerCall(key: string, text: string): ['send_back' | 'answer', object] {
  if (key === CLARIFY) return ['send_back', { comment: text || 'Please clarify.' }]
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

/** A check's notes: those of the latest check, which saves them all at once. */
export function lastChecks(cs: ReqComment[]): ReqComment[] {
  const checks = cs.filter((c) => c.kind === 'check')
  const at = checks.at(-1)?.created_at
  return checks.filter((c) => c.created_at === at)
}

/** A proposed change, in words: what gad will do. */
export function changeText(c: Change): string {
  switch (c.op) {
    case 'plan_status':
      return `Mark ${c.plan} ${c.status}`
    case 'task_status':
      return `Mark ${c.task} ${c.status}`
    case 'note':
      return `Add the section “${c.title}” to ${c.plan}`
    case 'todo':
      return `Add the to-do “${c.title}” to ${c.plan}`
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
  close: ['Record what was learned, in the parent plan or the plan itself', 'Keep what was put off as to-dos', 'Mark the plan completed'],
  archive: ['Record why it stopped', 'Mark the work that was done', 'Mark the plan archived. Its open tasks stay open'],
  combine: ['Make a new plan with the open tasks of each', 'Archive the plans, with links to the new one'],
  spin_off: ['Make a new plan with the tasks you picked', 'Move them there, with links between the two plans'],
  undo: ['Take back what the request changed, and keep the later work'],
  update: ['Read the plans and what you asked', 'Draft the changes, plan by plan, for you to apply'],
  new_plan: ['Read what you asked and the plans it names', 'Draft the new plan, for you to apply'],
  general: ['Work out what you asked, and answer it', 'Draft any changes to plans, for you to apply'],
  reopen: ['Check why it was closed, and what changed since', 'Mark the plan active again, with the tasks to take up again', 'Note that it was reopened, and why'],
}

/** The kind of request an action asks for, from its first word, as the server's KindOfAction (store/requests.go)
 * finds it: the text up to the first space, with punctuation trimmed from both ends. */
export function kindOfAction(action: string): Request['kind'] {
  const verb = action.toLowerCase().trim().split(' ')[0].replace(/^[.,:;!]+|[.,:;!]+$/g, '')
  if (verb === 'archive' || verb === 'close' || verb === 'update' || verb === 'reopen') return verb
  if (verb === 'new' || verb === 'create') return 'new_plan'
  return 'general'
}

/** Whether a plan can be picked for a request with this action, as the server checks it: none open on
 * it; closed for Reopen; any for Update or a request in words; open for the rest. */
export function fitsAction(p: { status: string; request?: unknown }, action: string): boolean {
  if (p.request) return false
  const shut = p.status === 'completed' || p.status === 'archived'
  const kind = kindOfAction(action)
  if (kind === 'reopen') return shut
  return kind === 'update' || kind === 'general' || !shut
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
  if (kind === 'archive') return 'Archive automatically'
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

/** How one of a request's blockers stands: an answer is in review until a check has run since it was saved. A request
 * that's done or cancelled has no check to come. */
export function blockerStatus(data: RequestPage, b: RequestBlocker): { turn: 'you' | 'review' | 'answered'; mark: string; text: string } {
  if (b.state === 'open') return { turn: 'you', mark: '🚨', text: 'Unanswered' }
  const said = b.thread.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')
  const text = b.state === 'sent_back' ? 'Answered: sent back' : 'Answered'
  const { status } = data.request
  const checked = said && data.comments.some((c) => c.kind === 'check' && Date.parse(c.created_at) > Date.parse(said.updated_at))
  if (checked) return { turn: 'answered', mark: '✅', text: `${text}, checked` }
  if (status === 'done' || status === 'cancelled') return { turn: 'answered', mark: '✅', text }
  return { turn: 'review', mark: '⌛', text: `${text}, ${status === 'queued' || status === 'checking' ? 'being checked' : 'not checked yet'}` }
}

/** The page's groups of blockers, with the answers no check has seen apart from those one has. */
export function reviewGroups(data: RequestPage): BlockerGroup[] {
  return data.groups.flatMap((g): BlockerGroup[] => {
    if (g.key !== 'answered') return [g]
    const waits = (x: GroupedBlocker) => data.request.blockers?.some((b) => b.id === x.id && blockerStatus(data, b).turn === 'review')
    const split: BlockerGroup[] = [
      { key: 'review', title: 'Waiting for review', blockers: g.blockers.filter(waits) },
      { ...g, blockers: g.blockers.filter((x) => !waits(x)) },
    ]
    return split.filter((x) => x.blockers.length > 0)
  })
}
