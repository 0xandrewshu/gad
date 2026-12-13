// The Blockers page's rows: the questions and actions waiting on the user, from every active plan and open request. No React here, so that Node's test runner can run it
// (blockersData.test.js). What's open is decided by needs.ts, as on a plan's own page.

import { blockerHref, isFiled, stateOf } from './needs.ts'
import { LABEL } from './states.ts'
import { waitingProposals } from './status.ts'
import type { Action, Task, Work } from './plan.ts'
import { readTags, tagged, writeTags, type TagFilters } from './planOrder.ts'
import { byPriority } from './priority.ts'
import { requestPath } from './requestsData.ts'

/** A plan as GET /api/blockers gives it (BlockersPlan in go/api/blockers.go). */
export type BlockersPlan = {
  slug: string
  title: string
  repo: string | null
  tags?: string[] // left out when it has none
  questions: Task[]
  actions: Action[]
  work: Work[] // its questions and actions that an agent reads before you're asked
  summaries: Record<string, string> // by blocker number
}

/** An open request with blockers waiting on the user (BlockersRequest in go/api/blockers.go). */
export type BlockersRequest = {
  slug: string
  title: string
  repos?: string[] // of the plans it's about, as its tags are; each left out when there are none
  tags?: string[]
  blockers: { slug: string; title: string; kind: 'user_question' | 'user_action'; status: 'open' | 'ready'; priority: Task['priority']; summary: string; created_at: string }[]
}

/** GET /api/blockers/work: each plan's work, by its slug, for while there's some. */
export type BlockersWork = { work: Record<string, Work[]> }

/** GET /api/blockers. */
export type BlockersData = { plans: BlockersPlan[]; requests: BlockersRequest[] }

/** What a row belongs to. Its key is a plan's slug, or request:12, which no slug can be. */
export type Resource = { type: 'plan' | 'request'; key: string; slug: string; title: string; href: string; repos: string[]; tags?: string[] }

export type Kind = 'question' | 'action' | 'proposal'

export type Row = {
  key: string // unique across plans and requests
  number: string // B1
  title: string
  href: string // where it is on its plan's or request's page
  resource: Resource
  kind: Kind
  unsent?: boolean // a blocker you replied to and haven't sent
  other?: boolean // a blocker you picked "Something else instead" on
  proposals?: number // of a proposal row, how many wait in the blocker's Conversation
  priority: Task['priority']
  holds: string[] // the numbers of the tasks a blocker holds up, or "The request"
  at: string // when it was asked
  summary: string
}

const planHref = (p: BlockersPlan, hash = '') => `/plans/${encodeURIComponent(p.slug)}${hash}`
const planOf = (p: BlockersPlan): Resource => ({ type: 'plan', key: p.slug, slug: p.slug, title: p.title, href: planHref(p), repos: p.repo ? [p.repo] : [], tags: p.tags })
export const requestOf = (r: BlockersRequest): Resource => ({ type: 'request', key: `request:${r.slug}`, slug: r.slug, title: r.title, href: requestPath(r.slug), repos: r.repos ?? [], tags: r.tags })

/** The questions and actions that are your turn, of plans and of requests: to answer, or to send a reply you saved. */
export function blockerRows({ plans, requests }: BlockersData): Row[] {
  return [...plans.flatMap(planBlockers), ...requests.flatMap(requestBlockers)]
}

const requestBlockers = (r: BlockersRequest) =>
  r.blockers.map((b): Row => ({
    key: `request:${r.slug}:${b.slug}`, number: b.slug, title: b.title, href: `${requestPath(r.slug)}/blockers#${b.slug}`, resource: requestOf(r),
    kind: b.kind === 'user_question' ? 'question' : 'action', unsent: b.status === 'ready', priority: b.priority, holds: ['The request'], at: b.created_at,
    summary: b.summary,
  }))

function planBlockers(p: BlockersPlan): Row[] {
  return [
    ...p.questions
      .filter((q) => stateOf(q) === 'you' || q.question?.status === 'ready')
      .map((q): Row => ({
        key: `${p.slug}:${q.slug}`, number: q.slug, title: q.title, href: planHref(p, blockerHref(q.slug)), resource: planOf(p),
        kind: 'question', unsent: q.question?.status === 'ready', other: q.question?.sent_back === 'other', priority: q.priority, holds: q.question?.holds ?? [], at: q.question?.asked_at || q.updated_at,
        summary: p.summaries[q.slug] ?? '',
      })),
    ...p.actions
      .filter((a) => a.status === 'open' || a.status === 'ready')
      .map((a): Row => ({
        key: `${p.slug}:${a.number}`, number: a.number, title: a.text, href: planHref(p, blockerHref(a.id)), resource: planOf(p),
        kind: 'action', unsent: a.status === 'ready', other: a.sent_back === 'other', priority: a.priority, holds: a.holds, at: a.asked_at, summary: p.summaries[a.number] ?? '',
      })),
  ]
}

/** The questions and actions that an agent is reading before they're the user's, the first filed first, each with where that is. */
export function filedRows(plans: BlockersPlan[]): (Row & { work: Work })[] {
  return plans.flatMap((p) =>
    p.work.flatMap((work): (Row & { work: Work })[] => {
      const q = p.questions.find((q) => q.slug === work.task && q.question && isFiled(q.question))
      const a = p.actions.find((a) => a.number === work.task && isFiled(a))
      const row = { key: `${p.slug}:${work.task}`, number: work.task, resource: planOf(p), summary: p.summaries[work.task] ?? '', work }
      if (q) return [{ ...row, title: q.title, href: planHref(p, blockerHref(q.slug)), kind: 'question' as const, priority: q.priority, holds: q.question!.holds, at: q.question!.asked_at || q.updated_at }]
      if (a) return [{ ...row, title: a.text, href: planHref(p, blockerHref(a.id)), kind: 'action' as const, priority: a.priority, holds: a.holds, at: a.asked_at }]
      return [] // the user has it by now
    }),
  )
}

/** The blockers whose Conversation has proposals that wait on the user, whatever the blocker's own state: an agent
 * proposed them in a reply, and nothing changes until the user applies them. */
export function proposalRows(plans: BlockersPlan[]): Row[] {
  return plans.flatMap((p) => [
    ...p.questions.map((q) => ({ waiting: waitingProposals(q.question?.replies ?? []), number: q.slug, title: q.title, href: planHref(p, blockerHref(q.slug)), priority: q.priority, holds: q.question?.holds ?? [] })),
    ...p.actions.map((a) => ({ waiting: waitingProposals(a.replies), number: a.number, title: a.text, href: planHref(p, blockerHref(a.id)), priority: a.priority, holds: a.holds })),
  ]
    .filter((x) => x.waiting.length > 0)
    .map((x): Row => ({
      key: `${p.slug}:${x.number}:proposal`, number: x.number, title: x.title, href: x.href, resource: planOf(p), kind: 'proposal', priority: x.priority, holds: x.holds,
      at: x.waiting[0].created_at, summary: '', proposals: x.waiting.length,
    })))
}

/** The page's data once r has another priority, until it loads again. */
export function withPriority({ plans, requests }: BlockersData, r: Row, priority: Task['priority']): BlockersData {
  const set = <T extends object>(xs: T[], mine: (x: T) => boolean) => xs.map((x) => (mine(x) ? { ...x, priority } : x))
  if (r.resource.type === 'request')
    return { plans, requests: requests.map((q) => (q.slug === r.resource.slug ? { ...q, blockers: set(q.blockers, (b) => b.slug === r.number) } : q)) }
  const changed = plans.map((p) =>
    p.slug !== r.resource.slug
      ? p
      : r.kind === 'question'
        ? { ...p, questions: set(p.questions, (q) => q.slug === r.number) }
        : r.kind === 'action'
          ? { ...p, actions: set(p.actions, (a) => a.number === r.number) }
          : { ...p, questions: set(p.questions, (q) => q.slug === r.number), actions: set(p.actions, (a) => a.number === r.number) }, // a proposal's blocker
  )
  return { plans: changed, requests }
}

/** One row for each blocker among these: a proposal's row is about a blocker that may have a row of its own. */
export function onePerBlocker(rows: Row[]): Row[] {
  const out = new Map<string, Row>()
  for (const r of rows) {
    const key = `${r.resource.key}:${r.number}`
    if (!out.has(key)) out.set(key, r)
  }
  return [...out.values()]
}

export const typeLabel = (r: Resource) => (r.type === 'plan' ? 'Plan' : 'Request')

/** A row's kind, as the page shows it. */
export const kindLabel = (r: Row) => (r.kind === 'proposal' ? (r.proposals === 1 ? 'Proposal' : `${r.proposals} proposals`) : `${r.kind === 'question' ? 'Question' : 'Action'}${r.unsent ? ` · ${LABEL.ready}` : ''}${r.other ? ' · Something else instead' : ''}`)

// Sorting. The address names a column, with a minus for the other way round.

const num = (a: string, b: string) => a.localeCompare(b, 'en', { numeric: true })

const by = {
  number: (a: Row, b: Row) => num(a.number, b.number),
  title: (a: Row, b: Row) => a.title.localeCompare(b.title),
  plan: (a: Row, b: Row) => a.resource.title.localeCompare(b.resource.title),
  type: (a: Row, b: Row) => a.resource.type.localeCompare(b.resource.type),
  kind: (a: Row, b: Row) => a.kind.localeCompare(b.kind),
  holds: (a: Row, b: Row) => a.holds.length - b.holds.length,
  priority: (a: Row, b: Row) => byPriority(b.priority, a.priority), // the highest is the most, as on the Plans page
  at: (a: Row, b: Row) => Date.parse(a.at || '0') - Date.parse(b.at || '0'),
}
export type Column = keyof typeof by
export type Sort = { column: Column; down: boolean }

/** The columns, in the order the page shows them, with their headings. */
export const COLUMNS: { column: Column; label: string }[] = [
  { column: 'number', label: '#' }, { column: 'title', label: 'Question or action' }, { column: 'plan', label: 'Resource' },
  { column: 'type', label: 'Resource type' }, { column: 'kind', label: 'Kind' }, { column: 'priority', label: 'Priority' }, { column: 'holds', label: 'Holds up' }, { column: 'at', label: 'Asked' },
]

/** Highest priority first. */
export const DEFAULT_SORT: Sort = { column: 'priority', down: true }

/** The sort after a click on a heading: the other way round, or a new column's most useful end first. */
export const nextSort = (sort: Sort, column: Column): Sort => ({ column, down: sort.column === column ? !sort.down : ['at', 'holds', 'priority'].includes(column) })

/** The rows in that order. Ties go by plan or request, then by number, both ways; with the same priority, the newest comes first. */
export function sortRows(rows: Row[], { column, down }: Sort): Row[] {
  return rows.toSorted((a, b) => (down ? by[column](b, a) : by[column](a, b)) || (column === 'priority' && by.at(b, a)) || by.plan(a, b) || by.number(a, b))
}

// Finding, filtering and grouping, all kept in the address, so the page is the same on coming back from a plan.

/** plan is a resource's key, and group by plan is by resource: their names are from when every row was a plan's. */
export type Filters = { q: string; plan: string; repo: string; group: '' | 'plan' } & TagFilters
export type View = { sort: Sort } & Filters

/** The view an address asks for; what it doesn't name, or names wrong, is the default. */
export function readView(search: string): View {
  const q = new URLSearchParams(search)
  const [, minus, column] = q.get('sort')?.match(/^(-?)(.*)$/) ?? []
  const sort = column && COLUMNS.some((c) => c.column === column) ? { column: column as Column, down: minus === '-' } : DEFAULT_SORT
  return { sort, q: q.get('q') ?? '', plan: q.get('plan') ?? '', repo: q.get('repo') ?? '', group: q.get('group') === 'plan' ? 'plan' : '', ...readTags(q) }
}

/** The page's address for a view, without what's at its default. */
export function writeView(v: View): string {
  const q = new URLSearchParams()
  if (v.sort.column !== DEFAULT_SORT.column || v.sort.down !== DEFAULT_SORT.down) q.set('sort', `${v.sort.down ? '-' : ''}${v.sort.column}`)
  for (const k of ['q', 'plan', 'repo', 'group'] as const) if (v[k]) q.set(k, v[k])
  writeTags(q, v)
  const s = q.toString().replaceAll('%2C', ',')
  return '/blockers' + (s ? '?' + s : '')
}

/** The rows the filters let through. Find looks in the number, title, description and plan or request, ignoring case.
 * The tags are the plan's, as on the Plans page; a request has those of the plans it's about, as it has their repos. */
export function filterRows<R extends Row>(rows: R[], f: Filters): R[] {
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
