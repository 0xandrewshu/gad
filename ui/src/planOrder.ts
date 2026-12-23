import type { Machine, PlanReview } from './plan'
import { PRIORITIES, type Priority } from './priority.ts'

// The fields the list of plans uses of GET /api/plans (ListedPlan in go/api/server.go).
export type Plan = {
  id: string
  slug: string
  title: string
  status: string
  tags?: string[] // left out when it has none
  priority: Priority
  created_at: string | null
  created_time?: string | null // the moment, when gad knows it
  updated_at: string
  counts: { completed: number; skipped: number; done: number; total: number; in_progress: number }
  stale: boolean
  repo: string | null
  copy_of?: string
  workspaces: Workspace[]
  yours: { number: string; title: string; priority: Priority }[] // the questions and actions that wait on the user now
  substate?: Substate // an active plan's, from the server; none for a paused or closed one
  request?: { slug: string; kind: string; status: string; step?: string | null; holds: boolean; in_words?: boolean } | null // its unfinished request
  review?: PlanReview // when the user and an AI last reviewed it; an older server leaves it out
}

/** Where an active plan stands, which the server works out (ListedPlan.Substate in go/api/server.go), in the order the
 * Plans page shows them. */
export type Substate = 'waiting_on_you' | 'in_progress' | 'finished_not_closed'

/** Where agents worked on a plan, the latest first. */
export type Workspace = { slug: string; host: string; machine: Machine | null; directory: string; branch: string | null; last_at: string }

/** The questions and actions that wait on the user now. A paused plan's go on as usual, and a closed one's wait on no one. */
const waiting = (p: Plan) => (onYou(p) || paused(p) ? p.yours : [])
const atPriority = (w: Plan['yours'], level: Priority) => w.filter((y) => y.priority === level).length

/** What each column sorts by. */
const by = {
  title: (p: Plan) => p.title,
  priority: (p: Plan) => -PRIORITIES.indexOf(p.priority), // the highest is the most, so it's first on the first click
  progress: (p: Plan) => (p.counts.total ? p.counts.done / p.counts.total : 0),
  created: (p: Plan) => p.created_time ?? p.created_at ?? '', // the moment when it's known, else the day
  updated: (p: Plan) => Date.parse(p.updated_at),
  // A review: never first on the first click, then the most changes since.
  review: (p: Plan) => sinceReview(p.review?.human_at, p.review?.changes_since_human),
  ai_review: (p: Plan) => sinceReview(p.review?.ai_at, p.review?.changes_since_ai),
  // What waits on the user: the plan with the most at highest priority, then at high, then in all.
  attention: (p: Plan) => {
    const w = waiting(p)
    return [atPriority(w, 'highest'), atPriority(w, 'high'), w.length]
  },
}
export type Column = keyof typeof by
export type Sort = { column: Column; down: boolean }

/** The sort an address asks for: ?sort=title, or ?sort=-updated for newest first. The most recently
 * changed plan first without one. */
export function readSort(search: string): Sort {
  const [, minus, column] = new URLSearchParams(search).get('sort')?.match(/^(-?)(.*)$/) ?? []
  return column && Object.hasOwn(by, column) ? { column: column as Column, down: minus === '-' } : { column: 'updated', down: true }
}

export const writeSort = ({ column, down }: Sort) => `?sort=${down ? '-' : ''}${column}`

/** How far behind a review is, to sort by: the changes since it, and more than any for one that never happened. */
const sinceReview = (at: string | null | undefined, changes = 0) => (at ? changes : Number.MAX_SAFE_INTEGER)

/** The sort after a click on a column: the other way round, or a new column's most useful end first. */
export const nextSort = (sort: Sort, column: Column): Sort => ({ column, down: sort.column === column ? !sort.down : column !== 'title' })

/** Compares what a column sorts by. Of two lists, the first numbers that differ decide. */
function compareBy(x: string | number | number[], y: string | number | number[]): number {
  if (Array.isArray(x) && Array.isArray(y)) return x.map((n, i) => n - y[i]).find((d) => d !== 0) ?? 0
  return typeof x === 'string' ? x.localeCompare(String(y), 'en', { numeric: true }) : Number(x) - Number(y)
}

/** The plans in that order. Equal ones stay as gad listed them, and by Created, ones with no date are last both ways. */
export function sortPlans(plans: Plan[], { column, down }: Sort): Plan[] {
  const compare = (a: Plan, b: Plan) => compareBy(by[column](a), by[column](b))
  const undated = (p: Plan) => Number(column === 'created' && !p.created_at)
  return plans.toSorted((a, b) => undated(a) - undated(b) || (down ? compare(b, a) : compare(a, b)))
}

// Finding, filtering and grouping. All of it is in the address, as the sort
// is, so the list is the same on coming back from a plan.

/** The State filter: a status, or a sub-state of active. */
export type State = '' | 'active' | 'you' | 'progress' | 'finished' | 'paused' | 'closed'
export type Group = 'status' | 'repo' | 'workspace'
/** What the picked tags do: let through only the plans with some of them, or every plan but those. */
export type TagMode = 'only' | 'except'
/** The Your review filter, as gad plans list --review has it: never reviewed by the user, changed since, or not. */
export type ReviewFilter = '' | 'none' | 'changed' | 'current'
/** folded and opened are the sections, by key, folded or opened by hand, away from how they start: every one starts open
 * but Closed. */
export type Filters = {
  q: string
  repo: string
  workspace: string
  machine: string
  state: State
  priority: Priority | ''
  review: ReviewFilter
  group: Group
  tags: string[]
  tagMode: TagMode
  folded: string[]
  opened: string[]
}

const STATES: State[] = ['', 'active', 'you', 'progress', 'finished', 'paused', 'closed']
const PRIORITY_FILTERS: Filters['priority'][] = ['', ...PRIORITIES]
const GROUPS: Group[] = ['status', 'repo', 'workspace']
const REVIEWS: ReviewFilter[] = ['', 'none', 'changed', 'current']
const TAG_MODES: TagMode[] = ['only', 'except']

/** The filters' values with none of them set, for Clear: the grouping stays. */
export const NO_FILTERS = { q: '', repo: '', workspace: '', machine: '', state: '', priority: '', review: '', tags: [] } satisfies Partial<Filters>

export const closed = (p: Plan) => p.status === 'completed' || p.status === 'archived'
export const paused = (p: Plan) => p.status === 'paused'
/** It's active, with a question or an action for the user now. */
export const onYou = (p: Plan) => p.substate === 'waiting_on_you'
/** It can be picked for a request: it has no open request. A closed one can be reopened. */
export const pickable = (p: Plan) => !p.request?.holds
/** It's active, every task is done or dropped, and nothing waits on the user. */
export const finished = (p: Plan) => p.substate === 'finished_not_closed'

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
    priority: pick('priority', PRIORITY_FILTERS),
    review: pick('review', REVIEWS),
    group: pick('group', GROUPS),
    ...readTags(q),
    ...readFolds(q),
  }
}

/** A comma list in an address, each value once. */
const commaList = (q: URLSearchParams, key: string) => [...new Set((q.get(key) ?? '').split(',').map((t) => t.trim()).filter(Boolean))]

/** The folds, as the Plans and Requests pages each keep them in their address. */
export type Folds = Pick<Filters, 'folded' | 'opened'>

export const readFolds = (q: URLSearchParams): Folds => ({ folded: commaList(q, 'folded'), opened: commaList(q, 'opened') })

/** Puts the folds in an address's query, leaving out an empty list. Its commas want unescaping after, as writeQuery does. */
export function writeFolds(q: URLSearchParams, { folded, opened }: Folds) {
  if (folded.length > 0) q.set('folded', folded.join(','))
  if (opened.length > 0) q.set('opened', opened.join(','))
}

/** The tag filter, as the Plans, Blockers and Activity pages each keep it in their address. */
export type TagFilters = Pick<Filters, 'tags' | 'tagMode'>

/** The tag filter an address asks for: tags, a comma list, and tag_mode. */
export function readTags(q: URLSearchParams): TagFilters {
  const mode = q.get('tag_mode')
  return {
    tags: commaList(q, 'tags'),
    tagMode: TAG_MODES.find((m) => m === mode) ?? 'only',
  }
}

/** Puts the tag filter in an address's query, leaving out its mode with no tags. Its commas want unescaping after, as
 * writeQuery does. */
export function writeTags(q: URLSearchParams, { tags, tagMode }: TagFilters) {
  if (tags.length > 0) {
    q.set('tags', tags.join(','))
    if (tagMode !== 'only') q.set('tag_mode', tagMode)
  }
}

/** The address of a sort and filters, without what's left at its default. The tags are one comma list, and their mode is
 * left out with no tags; so are the folds. */
export function writeQuery(sort: Sort, f: Filters): string {
  const q = new URLSearchParams(writeSort(sort))
  const { tags, tagMode, folded, opened, ...rest } = f
  for (const [k, v] of Object.entries(rest)) if (v && !(k === 'group' && v === 'status')) q.set(k, v)
  writeTags(q, { tags, tagMode })
  writeFolds(q, { folded, opened })
  return '?' + q.toString().replaceAll('%2C', ',')
}

/** Whether the picked tags let the plan through: with any of them for only, with none of them for except. */
export function tagged(p: { tags?: string[] }, { tags, tagMode }: TagFilters): boolean {
  if (tags.length === 0) return true
  const has = (p.tags ?? []).some((t) => tags.includes(t))
  return tagMode === 'only' ? has : !has
}

/** Every tag the plans carry, with how many carry it: the most used first, then by name. */
export function tagsOf(plans: { tags?: string[] }[]): { tag: string; count: number }[] {
  const counts = new Map<string, number>()
  for (const p of plans) for (const t of p.tags ?? []) counts.set(t, (counts.get(t) ?? 0) + 1)
  return [...counts].map(([tag, count]) => ({ tag, count })).sort((a, b) => b.count - a.count || a.tag.localeCompare(b.tag))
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
      inState(p, f.state) &&
      (!f.priority || p.priority === f.priority) &&
      reviewIs(p, f.review) &&
      tagged(p, f),
  )
}

/** Whether the plan passes the Your review filter: as gad plans list --review (plan.Review.Matches). A plan from a
 * server that sends no review is never reviewed. */
export function reviewIs(p: Plan, f: ReviewFilter): boolean {
  if (!f) return true
  if (!p.review?.human_at) return f === 'none'
  return f === (p.review.changes_since_human > 0 ? 'changed' : 'current')
}

/** Whether the plan is in the State filter's state. */
function inState(p: Plan, s: State): boolean {
  switch (s) {
    case '':
      return true
    case 'active':
    case 'paused':
      return p.status === s
    case 'closed':
      return closed(p)
    case 'you':
      return onYou(p)
    case 'progress':
      return p.substate === 'in_progress'
    case 'finished':
      return finished(p)
  }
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

/** A section of the page: a group of plans with its own table, or, grouped by status, a state whose sub-states are
 * sections of their own (subs), shown under it. key names it in the address's folds. */
export type Section = { key: string; title: string; plans: Plan[]; directory?: string; subs?: Section[] }

/** The states the page groups by, in order, with their sub-states: Active's
 * come from the server's substate; Paused has none, and Closed none yet. */
const STATE_SECTIONS: { key: string; title: string; has: (p: Plan) => boolean; subs?: { key: Substate; title: string }[] }[] = [
  {
    key: 'active',
    title: 'Active',
    has: (p) => p.status === 'active',
    subs: [
      { key: 'waiting_on_you', title: 'Waiting on you' },
      { key: 'in_progress', title: 'In progress' },
      { key: 'finished_not_closed', title: 'Finished, not closed' },
    ],
  },
  { key: 'paused', title: 'Paused', has: paused },
  { key: 'closed', title: 'Closed', has: closed },
]

/** The page's sections, without the empty ones at either level. By status: Active, with what waits on the user, then
 * what's going on, then what's finished and not closed; then Paused; then Closed. A plan that several workspaces worked
 * on is under each of them. */
export function sections(plans: Plan[], group: Group = 'status', workspace = ''): Section[] {
  let out: Section[]
  if (group === 'repo') {
    const repos = [...new Set(plans.map((p) => p.repo ?? ''))].sort((a, b) => (a && b ? a.localeCompare(b) : a ? -1 : 1))
    out = repos.map((r) => ({ key: r, title: r || 'No repository', plans: plans.filter((p) => (p.repo ?? '') === r) }))
  } else if (group === 'workspace') {
    out = workspacesOf(plans)
      .filter((w) => !workspace || w.slug === workspace)
      .map((w) => ({ key: w.slug, title: w.branch ?? 'detached', directory: w.directory, plans: plans.filter((p) => p.workspaces.some((x) => x.slug === w.slug)) }))
    out.push({ key: '', title: 'No workspace recorded', plans: plans.filter((p) => p.workspaces.length === 0) })
  } else {
    out = STATE_SECTIONS.map((st) => {
      const of = plans.filter(st.has)
      const subs = st.subs?.map((s) => ({ key: `${st.key}.${s.key}`, title: s.title, plans: of.filter((p) => p.substate === s.key) })).filter((s) => s.plans.length > 0)
      return { key: st.key, title: st.title, plans: of, subs }
    })
  }
  return out.filter((s) => s.plans.length > 0)
}

/** The sections that start folded: the closed plans, and the finished requests, as they're many and rarely wanted. */
const FOLDED = new Set(['closed'])

/** Whether a section shows its plans: as it starts, unless it was folded or opened by hand. A search opens every one. */
export const isOpen = (key: string, f: Folds & { q?: string }) =>
  !!f.q?.trim() || (FOLDED.has(key) ? f.opened.includes(key) : !f.folded.includes(key))

/** The folds after a click on a section's arrow. */
export function toggleFold(key: string, f: Folds): Folds {
  const flip = (keys: string[]) => (keys.includes(key) ? keys.filter((k) => k !== key) : [...keys, key])
  return FOLDED.has(key) ? { folded: f.folded, opened: flip(f.opened) } : { folded: flip(f.folded), opened: f.opened }
}

/** The buttons of the bar over picked plans (ActionBar in PlanActions.tsx), by group. */
export type BarButton = 'pause' | 'resume' | 'close' | 'reopen' | 'update' | 'combine' | 'spin_off'
export type Bar = { state: BarButton[]; note?: string; tasks: BarButton[]; asked?: string }

/** What the bar offers for the picked plans. Change state: Pause for active ones, Resume for paused ones, Close for
 * either, and only Reopen for closed ones. Manage tasks: Update, and Spin off for one plan or Combine for several; none
 * for closed plans. Picks that mix states say which button they leave out, and why. When one has a request already, only
 * Pause and Resume stay, as the others make a request, and asked says so. */
export function actionBar(picked: Plan[]): Bar {
  const n = picked.length
  const shut = picked.filter(closed).length
  const held = picked.filter(paused).length
  const taken = picked.filter((p) => !pickable(p)).length
  const asked = `${taken === 1 && n === 1 ? 'It has' : `${taken} of them ${taken === 1 ? 'has' : 'have'}`} a request already: pick only plans without one to ask for more.`
  if (shut > 0 && taken > 0) return { state: [], tasks: [], asked }
  if (shut > 0)
    return shut === n
      ? { state: ['reopen'], tasks: [] }
      : { state: [], note: `${shut} of them ${shut === 1 ? 'is' : 'are'} closed: pick only closed plans to reopen them, or only open ones for the rest.`, tasks: [] }
  const state: BarButton[] = held === 0 ? ['pause', 'close'] : held === n ? ['resume', 'close'] : ['close']
  const note = held > 0 && held < n ? `${held} ${held === 1 ? 'is' : 'are'} paused: pick only paused plans to resume, or only active ones to pause.` : undefined
  if (taken > 0) return { state: state.filter((b) => b !== 'close'), note, tasks: [], asked }
  return { state, note, tasks: ['update', n === 1 ? 'spin_off' : 'combine'] }
}

/** The share of a plan's tasks that are done, as a whole percent. It's rounded down, so 100 means all of them. Undefined without tasks. */
export const percentDone = ({ done, total }: { done: number; total: number }) => (total > 0 ? Math.floor((done * 100) / total) : undefined)

/** A tag in the Attention column: its text, its tone (components/Tag.tsx), what it says on hover, and the
 * priority whose marker and colour it has. */
export type StateTag = { text: string; tone: 'plain' | 'you' | 'ok'; title?: string; priority?: Priority }

/** What's going on in a plan, as the Attention column's tags, besides its request's. */
export function stateTags(p: Plan): StateTag[] {
  const tags: StateTag[] = []
  const yours = waiting(p)
  const titles = (w: Plan['yours']) => w.map((y) => `${y.number}: ${y.title}`).join('\n')
  if (yours.length > 0) tags.push({ text: `${yours.length} for you`, tone: 'you', title: titles(yours) })
  for (const level of ['highest', 'high'] as const) {
    const w = yours.filter((y) => y.priority === level)
    if (w.length > 0) tags.push({ text: `${w.length} ${level}`, tone: 'plain', title: titles(w), priority: level })
  }
  if (paused(p)) {
    tags.push({ text: 'Paused', tone: 'plain', title: 'Not on the Blockers page, and agents don’t start its tasks' })
  }
  if (finished(p)) tags.push({ text: 'Finished, not closed', tone: 'plain' })
  if (p.stale && p.status === 'active') tags.push({ text: 'No recent changes', tone: 'plain' })
  if (p.status === 'completed') tags.push({ text: 'Completed', tone: 'ok' })
  if (p.status === 'archived') tags.push({ text: 'Archived', tone: 'plain' })
  return tags
}

/** A title up to its first colon, for where there's one line for it, under what belongs to it. */
export const shortTitle = (title: string) => title.split(': ')[0]
