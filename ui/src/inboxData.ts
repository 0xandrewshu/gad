// The Inbox's rows: the questions and actions waiting on the user, and the tasks that are in progress or can start,
// from every active plan. No React here, so that Node's test runner can run it
// (inboxData.test.js). What's open is decided by needs.ts, as on a plan's own page.

import { blockerHref, STATE, stateOf, type State } from './needs.ts'
import { LABEL } from './states.ts'
import { taskHref, type Action, type Phase, type Task } from './plan.ts'
import { readTags, tagged, writeTags, type TagFilters } from './planOrder.ts'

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

export type Tab = 'blockers' | 'tasks'
export type Kind = 'question' | 'action' | 'task'

/** A row of either tab. */
export type Row = {
  key: string // unique across plans
  number: string // 1.2, or B1
  title: string
  href: string // where it is on its plan's page
  plan: { slug: string; title: string; repo: string | null; tags?: string[] }
  kind: Kind
  state: State // a task's; 'you' for a blocker
  unsent?: boolean // a blocker you replied to and haven't sent
  priority: Task['priority'] | null // null for an action
  holds: string[] // the numbers of the tasks a blocker holds up
  at: string // when a blocker was asked, or a task last changed
  summary: string
}

const planOf = (p: InboxPlan) => ({ slug: p.slug, title: p.title, repo: p.repo, tags: p.tags })
const planHref = (p: InboxPlan, hash: string) => `/plans/${encodeURIComponent(p.slug)}${hash}`

/** The questions and actions that are your turn: to answer, or to send a reply you saved. */
export function blockerRows(plans: InboxPlan[]): Row[] {
  return plans.flatMap((p) => [
    ...p.questions
      .filter((q) => stateOf(q) === 'you' || q.question?.status === 'ready')
      .map((q): Row => ({
        key: `${p.slug}:${q.slug}`, number: q.slug, title: q.title, href: planHref(p, blockerHref(q.slug)), plan: planOf(p),
        kind: 'question', state: 'you', unsent: q.question?.status === 'ready', priority: q.priority, holds: q.question?.holds ?? [], at: q.question?.asked_at || q.updated_at,
        summary: p.summaries[q.slug] ?? '',
      })),
    ...p.actions
      .filter((a) => a.status === 'open' || a.status === 'ready')
      .map((a): Row => ({
        key: `${p.slug}:${a.number}`, number: a.number, title: a.text, href: planHref(p, blockerHref(a.id)), plan: planOf(p),
        kind: 'action', state: 'you', unsent: a.status === 'ready', priority: null, holds: a.holds, at: a.asked_at, summary: p.summaries[a.number] ?? '',
      })),
  ])
}

/** The tasks that are in progress or can start. Blocked, paused and finished ones are left out. */
export function taskRows(plans: InboxPlan[]): Row[] {
  return plans.flatMap((p) =>
    p.phases
      .flatMap((ph) => ph.tasks)
      .filter((t) => ['in_progress', 'ready'].includes(stateOf(t)))
      .map((t): Row => ({
        key: `${p.slug}:${t.slug}`, number: t.slug, title: t.title, href: planHref(p, taskHref(t)), plan: planOf(p),
        kind: 'task', state: stateOf(t), priority: t.priority, holds: [], at: t.updated_at, summary: p.summaries[t.slug] ?? '',
      })),
  )
}

/** A row's status or kind, as the page shows it. */
export const statusLabel = (r: Row) => (r.kind === 'task' ? `${STATE[r.state].mark} ${STATE[r.state].label}` : `${r.kind === 'question' ? 'Question' : 'Action'}${r.unsent ? ` · ${LABEL.ready}` : ''}`)
export const priorityLabel = (r: Row) => (r.priority ? r.priority[0].toUpperCase() + r.priority.slice(1) : '')

// Sorting. Each tab has its own columns; the address names one, with a minus for the other way round.

const STATES = Object.keys(STATE) as State[]
const PRIORITIES = ['high', 'medium', 'low']
const num = (a: string, b: string) => a.localeCompare(b, 'en', { numeric: true })

const by = {
  number: (a: Row, b: Row) => num(a.number, b.number),
  title: (a: Row, b: Row) => a.title.localeCompare(b.title),
  plan: (a: Row, b: Row) => a.plan.title.localeCompare(b.plan.title),
  kind: (a: Row, b: Row) => a.kind.localeCompare(b.kind),
  holds: (a: Row, b: Row) => a.holds.length - b.holds.length,
  status: (a: Row, b: Row) => STATES.indexOf(a.state) - STATES.indexOf(b.state),
  priority: (a: Row, b: Row) => PRIORITIES.indexOf(a.priority ?? '') - PRIORITIES.indexOf(b.priority ?? ''),
  at: (a: Row, b: Row) => Date.parse(a.at || '0') - Date.parse(b.at || '0'),
}
export type Column = keyof typeof by
export type Sort = { column: Column; down: boolean }

/** Each tab's columns, in the order the page shows them, with their headings. */
export const COLUMNS: Record<Tab, { column: Column; label: string }[]> = {
  blockers: [
    { column: 'number', label: '#' }, { column: 'title', label: 'Question or action' }, { column: 'plan', label: 'Plan' },
    { column: 'kind', label: 'Kind' }, { column: 'holds', label: 'Holds up' }, { column: 'at', label: 'Asked' },
  ],
  tasks: [
    { column: 'number', label: '#' }, { column: 'title', label: 'Task' }, { column: 'plan', label: 'Plan' },
    { column: 'status', label: 'Status' }, { column: 'priority', label: 'Priority' }, { column: 'at', label: 'Updated' },
  ],
}

/** Newest asked first for blockers; for tasks, in progress before can start. */
export const defaultSort = (tab: Tab): Sort => (tab === 'blockers' ? { column: 'at', down: true } : { column: 'status', down: false })

/** The sort after a click on a heading: the other way round, or a new column's most useful end first. */
export const nextSort = (sort: Sort, column: Column): Sort => ({ column, down: sort.column === column ? !sort.down : ['at', 'holds'].includes(column) })

/** The rows in that order. Ties go by plan, then by number, both ways. */
export function sortRows(rows: Row[], { column, down }: Sort): Row[] {
  return rows.toSorted((a, b) => (down ? by[column](b, a) : by[column](a, b)) || by.plan(a, b) || by.number(a, b))
}

// Finding, filtering and grouping, all kept in the address, so the page is the same on coming back from a plan.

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

/** The rows the filters let through. Find looks in the number, title, description and plan, ignoring case. The tags
 * are the plan's, as on the Plans page. */
export function filterRows(rows: Row[], f: Filters): Row[] {
  const q = f.q.trim().toLowerCase()
  return rows.filter(
    (r) =>
      (!q || [r.number, r.title, r.summary, r.plan.title, r.plan.slug].some((s) => s.toLowerCase().includes(q))) &&
      (!f.plan || r.plan.slug === f.plan) &&
      (!f.repo || r.plan.repo === f.repo) &&
      tagged(r.plan, f),
  )
}

export type Group = { plan: Row['plan']; rows: Row[] }

/** The rows by plan, the plans in the order their first row comes in. */
export function groupRows(rows: Row[]): Group[] {
  const out = new Map<string, Group>()
  for (const r of rows) {
    if (!out.has(r.plan.slug)) out.set(r.plan.slug, { plan: r.plan, rows: [] })
    out.get(r.plan.slug)!.rows.push(r)
  }
  return [...out.values()]
}
