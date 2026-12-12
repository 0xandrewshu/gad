// The Inbox's rows: the questions and actions waiting on the user, from every active plan and open request, and the
// plans' tasks that are in progress or can start. No React here, so that Node's test runner can run it
// (inboxData.test.js). What's open is decided by needs.ts, as on a plan's own page.

import { blockerHref, STATE, stateOf, type State } from './needs.ts'
import { LABEL } from './states.ts'
import { waitingProposals } from './status.ts'
import { taskHref, type Action, type Phase, type Task } from './plan.ts'
import { readTags, tagged, writeTags, type TagFilters } from './planOrder.ts'
import { byPriority } from './priority.ts'
import { requestPath } from './requestsData.ts'

/** A plan as GET /api/inbox gives it (InboxPlan in go/api/inbox.go). */
export type InboxPlan = {
  slug: string
  title: string
  repo: string | null
  tags?: string[] // left out when it has none
  phases: Phase[]
  questions: Task[]
  actions: Action[]
  summaries: Record<string, string> // by task or blocker number
}

/** An open request with blockers waiting on the user (InboxRequest in go/api/inbox.go). */
export type InboxRequest = {
  slug: string
  title: string
  repos?: string[] // of the plans it's about, as its tags are; each left out when there are none
  tags?: string[]
  blockers: { slug: string; title: string; kind: 'user_question' | 'user_action'; status: 'open' | 'ready'; priority: Task['priority']; summary: string; created_at: string }[]
}

/** GET /api/inbox. */
export type InboxData = { plans: InboxPlan[]; requests: InboxRequest[] }

/** What a row belongs to. Its key is a plan's slug, or request:12, which no slug can be. */
export type Resource = { type: 'plan' | 'request'; key: string; slug: string; title: string; href: string; repos: string[]; tags?: string[] }

export type Tab = 'blockers' | 'tasks'
export type Kind = 'question' | 'action' | 'task' | 'proposal'

/** A row of either tab. */
export type Row = {
  key: string // unique across plans and requests
  number: string // 1.2, or B1
  title: string
  href: string // where it is on its plan's or request's page
  resource: Resource
  kind: Kind
  state: State // a task's; 'you' for a blocker
  unsent?: boolean // a blocker you replied to and haven't sent
  other?: boolean // a blocker you picked "Something else instead" on
  proposals?: number // of a proposal row, how many wait in the blocker's Conversation
  priority: Task['priority']
  holds: string[] // the numbers of the tasks a blocker holds up, or "The request"
  at: string // when a blocker was asked, or a task last changed
  summary: string
}

const planHref = (p: InboxPlan, hash = '') => `/plans/${encodeURIComponent(p.slug)}${hash}`
const planOf = (p: InboxPlan): Resource => ({ type: 'plan', key: p.slug, slug: p.slug, title: p.title, href: planHref(p), repos: p.repo ? [p.repo] : [], tags: p.tags })
export const requestOf = (r: InboxRequest): Resource => ({ type: 'request', key: `request:${r.slug}`, slug: r.slug, title: r.title, href: requestPath(r.slug), repos: r.repos ?? [], tags: r.tags })

/** The questions and actions that are your turn, of plans and of requests: to answer, or to send a reply you saved. */
export function blockerRows({ plans, requests }: InboxData): Row[] {
  return [...plans.flatMap(planBlockers), ...requests.flatMap(requestBlockers)]
}

const requestBlockers = (r: InboxRequest) =>
  r.blockers.map((b): Row => ({
    key: `request:${r.slug}:${b.slug}`, number: b.slug, title: b.title, href: `${requestPath(r.slug)}/blockers#${b.slug}`, resource: requestOf(r),
    kind: b.kind === 'user_question' ? 'question' : 'action', state: 'you', unsent: b.status === 'ready', priority: b.priority, holds: ['The request'], at: b.created_at,
    summary: b.summary,
  }))

function planBlockers(p: InboxPlan): Row[] {
  return [
    ...p.questions
      .filter((q) => stateOf(q) === 'you' || q.question?.status === 'ready')
      .map((q): Row => ({
        key: `${p.slug}:${q.slug}`, number: q.slug, title: q.title, href: planHref(p, blockerHref(q.slug)), resource: planOf(p),
        kind: 'question', state: 'you', unsent: q.question?.status === 'ready', other: q.question?.sent_back === 'other', priority: q.priority, holds: q.question?.holds ?? [], at: q.question?.asked_at || q.updated_at,
        summary: p.summaries[q.slug] ?? '',
      })),
    ...p.actions
      .filter((a) => a.status === 'open' || a.status === 'ready')
      .map((a): Row => ({
        key: `${p.slug}:${a.number}`, number: a.number, title: a.text, href: planHref(p, blockerHref(a.id)), resource: planOf(p),
        kind: 'action', state: 'you', unsent: a.status === 'ready', other: a.sent_back === 'other', priority: a.priority, holds: a.holds, at: a.asked_at, summary: p.summaries[a.number] ?? '',
      })),
  ]
}

/** The blockers whose Conversation has proposals that wait on the user, whatever the blocker's own state: an agent
 * proposed them in a reply, and nothing changes until the user applies them. */
export function proposalRows(plans: InboxPlan[]): Row[] {
  return plans.flatMap((p) => [
    ...p.questions.map((q) => ({ waiting: waitingProposals(q.question?.replies ?? []), number: q.slug, title: q.title, href: planHref(p, blockerHref(q.slug)), priority: q.priority, holds: q.question?.holds ?? [] })),
    ...p.actions.map((a) => ({ waiting: waitingProposals(a.replies), number: a.number, title: a.text, href: planHref(p, blockerHref(a.id)), priority: a.priority, holds: a.holds })),
  ]
    .filter((x) => x.waiting.length > 0)
    .map((x): Row => ({
      key: `${p.slug}:${x.number}:proposal`, number: x.number, title: x.title, href: x.href, resource: planOf(p), kind: 'proposal', state: 'you', priority: x.priority, holds: x.holds,
      at: x.waiting[0].created_at, summary: '', proposals: x.waiting.length,
    })))
}

/** The tasks that are in progress or can start. Blocked, paused and finished ones are left out. */
export function taskRows(plans: InboxPlan[]): Row[] {
  return plans.flatMap((p) =>
    p.phases
      .flatMap((ph) => ph.tasks)
      .filter((t) => ['in_progress', 'ready'].includes(stateOf(t)))
      .map((t): Row => ({
        key: `${p.slug}:${t.slug}`, number: t.slug, title: t.title, href: planHref(p, taskHref(t)), resource: planOf(p),
        kind: 'task', state: stateOf(t), priority: t.priority, holds: [], at: t.updated_at, summary: p.summaries[t.slug] ?? '',
      })),
  )
}

/** The Inbox's data once r has another priority, until it loads again. */
export function withPriority({ plans, requests }: InboxData, r: Row, priority: Task['priority']): InboxData {
  const set = <T extends object>(xs: T[], mine: (x: T) => boolean) => xs.map((x) => (mine(x) ? { ...x, priority } : x))
  if (r.resource.type === 'request')
    return { plans, requests: requests.map((q) => (q.slug === r.resource.slug ? { ...q, blockers: set(q.blockers, (b) => b.slug === r.number) } : q)) }
  const changed = plans.map((p) =>
    p.slug !== r.resource.slug
      ? p
      : r.kind === 'task'
        ? { ...p, phases: p.phases.map((ph) => ({ ...ph, tasks: set(ph.tasks, (t) => t.slug === r.number) })) }
        : r.kind === 'question'
          ? { ...p, questions: set(p.questions, (q) => q.slug === r.number) }
          : r.kind === 'action'
            ? { ...p, actions: set(p.actions, (a) => a.number === r.number) }
            : { ...p, questions: set(p.questions, (q) => q.slug === r.number), actions: set(p.actions, (a) => a.number === r.number) }, // a proposal's blocker
  )
  return { plans: changed, requests }
}

export const typeLabel = (r: Resource) => (r.type === 'plan' ? 'Plan' : 'Request')

/** A row's status or kind, as the page shows it. */
export const statusLabel = (r: Row) => (r.kind === 'task' ? `${STATE[r.state].mark} ${STATE[r.state].label}` : r.kind === 'proposal' ? (r.proposals === 1 ? 'Proposal' : `${r.proposals} proposals`) : `${r.kind === 'question' ? 'Question' : 'Action'}${r.unsent ? ` · ${LABEL.ready}` : ''}${r.other ? ' · Something else instead' : ''}`)

// Sorting. Each tab has its own columns; the address names one, with a minus for the other way round.

const STATES = Object.keys(STATE) as State[]
const num = (a: string, b: string) => a.localeCompare(b, 'en', { numeric: true })

const by = {
  number: (a: Row, b: Row) => num(a.number, b.number),
  title: (a: Row, b: Row) => a.title.localeCompare(b.title),
  plan: (a: Row, b: Row) => a.resource.title.localeCompare(b.resource.title),
  type: (a: Row, b: Row) => a.resource.type.localeCompare(b.resource.type),
  kind: (a: Row, b: Row) => a.kind.localeCompare(b.kind),
  holds: (a: Row, b: Row) => a.holds.length - b.holds.length,
  status: (a: Row, b: Row) => STATES.indexOf(a.state) - STATES.indexOf(b.state),
  priority: (a: Row, b: Row) => byPriority(b.priority, a.priority), // the highest is the most, as on the Plans page
  at: (a: Row, b: Row) => Date.parse(a.at || '0') - Date.parse(b.at || '0'),
}
export type Column = keyof typeof by
export type Sort = { column: Column; down: boolean }

/** Each tab's columns, in the order the page shows them, with their headings. */
export const COLUMNS: Record<Tab, { column: Column; label: string }[]> = {
  blockers: [
    { column: 'number', label: '#' }, { column: 'title', label: 'Question or action' }, { column: 'plan', label: 'Resource' },
    { column: 'type', label: 'Resource type' }, { column: 'kind', label: 'Kind' }, { column: 'priority', label: 'Priority' }, { column: 'holds', label: 'Holds up' }, { column: 'at', label: 'Asked' },
  ],
  tasks: [
    { column: 'number', label: '#' }, { column: 'title', label: 'Task' }, { column: 'plan', label: 'Plan' },
    { column: 'status', label: 'Status' }, { column: 'priority', label: 'Priority' }, { column: 'at', label: 'Updated' },
  ],
}

/** Highest priority first for blockers; for tasks, in progress before can start. */
export const defaultSort = (tab: Tab): Sort => (tab === 'blockers' ? { column: 'priority', down: true } : { column: 'status', down: false })

/** The sort after a click on a heading: the other way round, or a new column's most useful end first. */
export const nextSort = (sort: Sort, column: Column): Sort => ({ column, down: sort.column === column ? !sort.down : ['at', 'holds', 'priority'].includes(column) })

/** The rows in that order. Ties go by plan or request, then by number, both ways; with the same priority, the newest comes first. */
export function sortRows(rows: Row[], { column, down }: Sort): Row[] {
  return rows.toSorted((a, b) => (down ? by[column](b, a) : by[column](a, b)) || (column === 'priority' && by.at(b, a)) || by.plan(a, b) || by.number(a, b))
}

// Finding, filtering and grouping, all kept in the address, so the page is the same on coming back from a plan.

/** plan is a resource's key, and group by plan is by resource: their names are from when every row was a plan's. */
export type Filters = { q: string; plan: string; repo: string; group: '' | 'plan' } & TagFilters
export type View = { tab: Tab; sort: Sort } & Filters

/** The view an address asks for; what it doesn't name, or names wrong, is the default. */
export function readView(search: string): View {
  const q = new URLSearchParams(search)
  const tab: Tab = q.get('tab') === 'tasks' ? 'tasks' : 'blockers'
  const [, minus, column] = q.get('sort')?.match(/^(-?)(.*)$/) ?? []
  const sort = column && COLUMNS[tab].some((c) => c.column === column) ? { column: column as Column, down: minus === '-' } : defaultSort(tab)
  return { tab, sort, q: q.get('q') ?? '', plan: q.get('plan') ?? '', repo: q.get('repo') ?? '', group: q.get('group') === 'plan' ? 'plan' : '', ...readTags(q) }
}

/** The Inbox's address for a view, without what's at its default. */
export function writeView(v: View): string {
  const q = new URLSearchParams()
  if (v.tab !== 'blockers') q.set('tab', v.tab)
  const d = defaultSort(v.tab)
  if (v.sort.column !== d.column || v.sort.down !== d.down) q.set('sort', `${v.sort.down ? '-' : ''}${v.sort.column}`)
  for (const k of ['q', 'plan', 'repo', 'group'] as const) if (v[k]) q.set(k, v[k])
  writeTags(q, v)
  const s = q.toString().replaceAll('%2C', ',')
  return '/inbox' + (s ? '?' + s : '')
}

/** The view on the other tab, in its usual order. Requests have no tasks, so one picked in the filter isn't kept there. */
export const onTab = (v: View, tab: Tab): View =>
  v.tab === tab ? v : { ...v, tab, sort: defaultSort(tab), plan: tab === 'tasks' && v.plan.startsWith('request:') ? '' : v.plan }

/** The rows the filters let through. Find looks in the number, title, description and plan or request, ignoring case.
 * The tags are the plan's, as on the Plans page; a request has those of the plans it's about, as it has their repos. */
export function filterRows(rows: Row[], f: Filters): Row[] {
  const q = f.q.trim().toLowerCase()
  return rows.filter(
    (r) =>
      (!q || [r.number, r.title, r.summary, r.resource.title, r.resource.slug].some((s) => s.toLowerCase().includes(q))) &&
      (!f.plan || r.resource.key === f.plan) &&
      (!f.repo || r.resource.repos.includes(f.repo)) &&
      tagged(r.resource, f),
  )
}

export type Group = { resource: Resource; rows: Row[] }

/** The rows by plan or request, in the order their first row comes in. */
export function groupRows(rows: Row[]): Group[] {
  const out = new Map<string, Group>()
  for (const r of rows) {
    if (!out.has(r.resource.key)) out.set(r.resource.key, { resource: r.resource, rows: [] })
    out.get(r.resource.key)!.rows.push(r)
  }
  return [...out.values()]
}
