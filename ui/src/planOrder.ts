import type { Machine } from './plan'
// The fields the list of plans uses of GET /api/plans (ListedPlan in go/api/server.go).
export type Plan = {
  id: string
  slug: string
  title: string
  status: string
  created_at: string | null
  created_time?: string | null // the moment, when gad knows it
  updated_at: string
  counts: { completed: number; skipped: number; done: number; total: number }
  open_blockers: number
  stale: boolean
  repo: string | null
  copy_of?: string
  workspaces: Workspace[]
  yours: { number: string; kind: 'user_question' | 'user_action'; title: string }[]
  agent_working: boolean
  request?: { slug: string; kind: string; status: string; step?: string | null; holds: boolean; in_words?: boolean } | null // its unfinished request
}

/** Where agents worked on a plan, the latest first. */
export type Workspace = { slug: string; host: string; machine: Machine | null; directory: string; branch: string | null; last_at: string }

/** What each column sorts by. */
const by = {
  title: (p: Plan) => p.title,
  progress: (p: Plan) => (p.counts.total ? p.counts.done / p.counts.total : 0),
  blockers: (p: Plan) => p.open_blockers,
  created: (p: Plan) => p.created_time ?? p.created_at ?? '', // the moment when it's known, else the day
  updated: (p: Plan) => Date.parse(p.updated_at),
}
export type Column = keyof typeof by
export type Sort = { column: Column; down: boolean }

/** The sort an address asks for: ?sort=title, or ?sort=-updated for newest first. Newest plan first without one. */
export function readSort(search: string): Sort {
  const [, minus, column] = new URLSearchParams(search).get('sort')?.match(/^(-?)(.*)$/) ?? []
  return column && Object.hasOwn(by, column) ? { column: column as Column, down: minus === '-' } : { column: 'created', down: true }
}

export const writeSort = ({ column, down }: Sort) => `?sort=${down ? '-' : ''}${column}`

/** The sort after a click on a column: the other way round, or a new column's most useful end first. */
export const nextSort = (sort: Sort, column: Column): Sort => ({ column, down: sort.column === column ? !sort.down : column !== 'title' })

/** The plans in that order. Equal ones stay as gad listed them, and by Created, ones with no date are last both ways. */
export function sortPlans(plans: Plan[], { column, down }: Sort): Plan[] {
  const compare = (a: Plan, b: Plan) => {
    const [x, y] = [by[column](a), by[column](b)]
    return typeof x === 'string' ? x.localeCompare(String(y), 'en', { numeric: true }) : x - Number(y)
  }
  const undated = (p: Plan) => Number(column === 'created' && !p.created_at)
  return plans.toSorted((a, b) => undated(a) - undated(b) || (down ? compare(b, a) : compare(a, b)))
}

// Finding, filtering and grouping. All of it is in the address, as the sort
// is, so the list is the same on coming back from a plan.

export type State = '' | 'you' | 'finished' | 'working'
export type Group = 'status' | 'repo' | 'workspace'
export type Filters = { q: string; repo: string; workspace: string; machine: string; state: State; group: Group }

const STATES: State[] = ['', 'you', 'finished', 'working']
const GROUPS: Group[] = ['status', 'repo', 'workspace']

export const closed = (p: Plan) => p.status === 'completed' || p.status === 'archived'
/** It has a question or an action for the user now. */
export const onYou = (p: Plan) => !closed(p) && p.yours.length > 0
/** It can be picked for a request: it has no open request. A closed one can be reopened. */
export const pickable = (p: Plan) => !p.request?.holds
/** Every task is done or dropped, and the plan isn't closed. */
export const finished = (p: Plan) => !closed(p) && p.counts.total > 0 && p.counts.done === p.counts.total

/** The filters an address asks for; what it doesn't name, or names wrong, is left out. */
export function readFilters(search: string): Filters {
  const q = new URLSearchParams(search)
  const pick = <T extends string>(key: string, from: T[]) => from.find((v) => v === (q.get(key) ?? '')) ?? from[0]
  return {
    q: q.get('q') ?? '',
    repo: q.get('repo') ?? '',
    workspace: q.get('workspace') ?? '',
    machine: q.get('machine') ?? '',
    state: pick('state', STATES),
    group: pick('group', GROUPS),
  }
}

/** The address of a sort and filters, without what's left at its default. */
export function writeQuery(sort: Sort, f: Filters): string {
  const q = new URLSearchParams(writeSort(sort))
  for (const [k, v] of Object.entries(f)) if (v && !(k === 'group' && v === 'status')) q.set(k, v)
  return '?' + q.toString()
}

/** The plans that the filters let through. Find looks in the title and the slug, ignoring case. */
export function filterPlans(plans: Plan[], f: Filters): Plan[] {
  const q = f.q.trim().toLowerCase()
  return plans.filter(
    (p) =>
      (!q || p.title.toLowerCase().includes(q) || p.slug.toLowerCase().includes(q)) &&
      (!f.repo || p.repo === f.repo) &&
      (!f.workspace || p.workspaces.some((w) => w.slug === f.workspace)) &&
      (!f.machine || p.workspaces.some((w) => w.machine?.id === f.machine)) &&
      (f.state === '' || (f.state === 'you' ? onYou(p) : f.state === 'finished' ? finished(p) : p.agent_working && !closed(p))),
  )
}

/** Every workspace that worked on one of the plans, once, by slug. */
export function workspacesOf(plans: Plan[]): Workspace[] {
  const all = new Map<string, Workspace>()
  for (const p of plans) for (const w of p.workspaces) if (!all.has(w.slug)) all.set(w.slug, w)
  return [...all.values()].sort((a, b) => a.slug.localeCompare(b.slug))
}

/** Every machine that one of the plans was worked on, once, by name. */
export function machinesOf(plans: Plan[]): Machine[] {
  const all = new Map<string, Machine>()
  for (const p of plans) for (const w of p.workspaces) if (w.machine && !all.has(w.machine.id)) all.set(w.machine.id, w.machine)
  return [...all.values()].sort((a, b) => a.name.localeCompare(b.name))
}

/** A workspace's name: its branch, and the folder of its checkout. */
export const workspaceName = (w: Workspace) => `${w.branch ?? 'detached'} in ${w.directory.split('/').pop()}`

export type Section = { title: string; plans: Plan[]; directory?: string }

/** The page's sections, without the empty ones. By status: what waits on the user, then what's going on, then what's
 * finished and not closed, then what's closed. A plan that several workspaces worked on is under each of them. */
export function sections(plans: Plan[], group: Group = 'status', workspace = ''): Section[] {
  let out: Section[]
  if (group === 'repo') {
    const repos = [...new Set(plans.map((p) => p.repo ?? ''))].sort((a, b) => (a && b ? a.localeCompare(b) : a ? -1 : 1))
    out = repos.map((r) => ({ title: r || 'No repository', plans: plans.filter((p) => (p.repo ?? '') === r) }))
  } else if (group === 'workspace') {
    out = workspacesOf(plans)
      .filter((w) => !workspace || w.slug === workspace)
      .map((w) => ({ title: w.branch ?? 'detached', directory: w.directory, plans: plans.filter((p) => p.workspaces.some((x) => x.slug === w.slug)) }))
    out.push({ title: 'No workspace recorded', plans: plans.filter((p) => p.workspaces.length === 0) })
  } else {
    out = [
      { title: 'Waiting on you', plans: plans.filter(onYou) },
      { title: 'In progress', plans: plans.filter((p) => !closed(p) && !onYou(p) && !finished(p)) },
      { title: 'Finished, not closed', plans: plans.filter((p) => finished(p) && !onYou(p)) },
      { title: 'Closed', plans: plans.filter(closed) },
    ]
  }
  return out.filter((s) => s.plans.length > 0)
}
