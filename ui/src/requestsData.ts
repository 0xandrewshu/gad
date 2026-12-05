// The Requests page's data, and what it shows of it. No React here, so it's tested with node.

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
  kind: 'close' | 'archive' | 'combine' | 'spin_off' | 'undo'
  status: 'queued' | 'checking' | 'waiting' | 'checked' | 'done' | 'failed' | 'cancelled'
  body: string | null
  check_only: boolean
  proposal: { changes: Change[] } | null
  error: string | null
  actor: string
  finished_at: string | null
  created_at: string
  updated_at: string
  plans: RequestPlan[]
  tasks: { task_id: string; task_slug: string }[]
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
  kind: 'check' | 'issue' | 'answer' | 'step' | 'undo'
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
}

/** Whose turn it is: the user's (an issue, or a failed check), an agent's, or nobody's. */
export type Turn = 'you' | 'submit' | 'agent' | 'closed'

export function turnOf(r: Listed): Turn {
  if (r.status === 'waiting') return r.open > 0 ? 'you' : 'submit'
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
        `Waiting for you, ${r.open === r.issues ? `${r.issues} ${r.issues === 1 ? 'issue' : 'issues'}` : `${r.open} of ${r.issues} left`}`,
      ]
    case 'failed':
      return [MARK.submit, 'Waiting to submit, failed']
    case 'queued':
      return [MARK.agent, 'Waiting for agent, queued']
    case 'checking':
      return [MARK.agent, r.proposal ? 'Waiting for gad' : 'Waiting for agent, checking']
    case 'checked':
      return ['🔎', 'Checked only']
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
}

/** A request's path on the page. */
export const requestPath = (slug: string) => `/requests/${encodeURIComponent(slug)}`
