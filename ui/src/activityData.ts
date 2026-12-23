// The Activity page's data (GET /api/activity, POST /api/undo) and what it does with it, kept apart from React so
// node's test runner can check it.

import { readTags, writeTags, type TagFilters } from './planOrder.ts'

export type Kind = 'plan' | 'answer' | 'task' | 'file'
export type Part = { text: string; bold?: boolean }
export type Detail = { label: string; from?: string; to?: string; text?: string }

/** A kind of thing an entry changed, and how: Task and Update, and how many rows (activity.Subject in Go). */
export type Subject = { subject: string; change: string; count: number }

/** What one session did to one plan within a short time. changes are newest first. */
export type Entry = {
  id: string
  kind: Kind
  sentence: Part[]
  details: Detail[]
  more?: number
  subjects: Subject[] // what it changed and how, most telling first: the page's Subject and Change columns
  plan: { slug: string; title: string; repo?: string; deleted?: boolean }
  start: string
  end: string
  changes: { id: string; command: string; at: string }[]
  undone?: 'all' | 'some'
  request?: string
  undo_asked?: string // an open request that asks an agent to undo it
  by_user: boolean
  actor: string
  agent?: string
  session?: string
  host?: string
  directory?: string
  repo?: string
  branch?: string
  commit?: string
  machine?: { id: string; name: string } // the machine of its last change, by its name now
}

/** A page of the entries, and how many there are in all. */
export type ActivityPage = { entries: Entry[]; total: number }

export type UndoRow = { entity: string; row_id: string; plan_id: string; ref: string; op: 'update' | 'delete' | 'create'; fields?: string[]; was?: string }
export type UndoConflict = { entity: string; row_id: string; ref: string; field?: string; why: string; old?: unknown; now?: unknown }
export type UndoStarted = { ref: string; title: string; status: string; change_id: string; commit_hash?: string }
export type Undone = {
  result: { change_id: string; undone: string[]; rows: UndoRow[]; kept: UndoConflict[]; started: UndoStarted[]; request?: string } | null
  conflicts: UndoConflict[]
  command: string
  request: { slug: string; title: string } | null
  can_ask: boolean // an agent can be asked to undo it, when later work is in the way
}

export const KINDS: Record<Kind, string> = { plan: 'Plan', task: 'Task', answer: 'Answer', file: 'File' }

/** The page's filters and layout, as kept in the address. The tags are the plans', as on the Plans page. */
export type View = { who: '' | 'user' | 'agent'; kind: '' | Kind; plan: string; repo: string; machine: string; as: 'sessions' | 'timeline' | 'commands' } & TagFilters

/** A plan's History tab can show only the changes since its last review by you (human) or an AI. */
export type Since = '' | 'human' | 'ai'

/** The filters with none of them set, for Clear: the layout stays. */
export const NO_FILTERS = { who: '', kind: '', plan: '', repo: '', machine: '', tags: [] } satisfies Partial<View>

export function readView(search: string): View {
  const q = new URLSearchParams(search)
  const pick = <T extends string>(v: string | null, from: readonly T[]) => from.find((x) => x === v) ?? from[0]
  return {
    who: pick(q.get('who'), ['', 'user', 'agent'] as const),
    kind: pick(q.get('kind'), ['', 'plan', 'task', 'answer', 'file'] as const),
    plan: q.get('plan') ?? '',
    repo: q.get('repo') ?? '',
    machine: q.get('machine') ?? '',
    as: pick(q.get('as'), ['timeline', 'sessions', 'commands'] as const),
    ...readTags(q),
  }
}

/** The address's query for a view, without what's at its default. */
export function writeView(v: View): string {
  const q = new URLSearchParams()
  if (v.who) q.set('who', v.who)
  if (v.kind) q.set('kind', v.kind)
  if (v.plan) q.set('plan', v.plan)
  if (v.repo) q.set('repo', v.repo)
  if (v.machine) q.set('machine', v.machine)
  writeTags(q, v)
  if (v.as !== 'timeline') q.set('as', v.as)
  const s = q.toString().replaceAll('%2C', ',')
  return s ? `?${s}` : ''
}

/** GET /api/activity's address for a page, with the filters the server applies: the tags as tag or not_tag, one a tag. */
export function activityPath(v: View, page: number, size: number, since: Since = ''): string {
  const q = new URLSearchParams()
  if (v.who) q.set('who', v.who)
  if (v.kind) q.set('kind', v.kind)
  if (v.plan) q.set('plan', v.plan)
  if (v.repo) q.set('repo', v.repo)
  for (const t of v.tags) q.append(v.tagMode === 'only' ? 'tag' : 'not_tag', t)
  if (v.machine) q.set('machine', v.machine)
  if (since) q.set('since', since)
  q.set('page', String(page))
  q.set('size', String(size))
  return `/api/activity?${q}`
}

/** Who made an entry's changes: the user, or a session, or what gad itself did. One group a session. */
export const sessionOf = (e: Entry) => (e.by_user ? 'you' : e.session ? `s:${e.session}` : `a:${e.actor}`)

/** The local day of a time, such as 2026-12-04. */
export const dayOf = (at: string) => new Date(at).toLocaleDateString('sv')

export type Day = { day: string; sessions: { key: string; entries: Entry[] }[]; entries: Entry[] }

/** Entries by day, newest first, and within a day by session, in the order each first shows. */
export function byDay(entries: Entry[]): Day[] {
  const days: Day[] = []
  for (const e of entries) {
    const day = dayOf(e.end)
    let d = days.at(-1)
    if (d?.day !== day) days.push((d = { day, sessions: [], entries: [] }))
    d.entries.push(e)
    const key = sessionOf(e)
    const s = d.sessions.find((x) => x.key === key)
    if (s) s.entries.push(e)
    else d.sessions.push({ key, entries: [e] })
  }
  return days
}

/** "Today", "Yesterday", or the day's date. */
export function dayName(day: string, now = new Date()): string {
  const today = now.toLocaleDateString('sv')
  const y = new Date(now)
  y.setDate(y.getDate() - 1)
  if (day === today) return 'Today'
  if (day === y.toLocaleDateString('sv')) return 'Yesterday'
  return new Date(`${day}T12:00:00`).toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' })
}

/** An entry that an undo can take back: not the history's start, and not undone, even in part. */
export const canUndo = (e: Entry) => !e.undone && !e.undo_asked && !e.changes.some((c) => c.command === 'baseline')

/** The changes an undo of these entries takes back. */
export const changesOf = (entries: Entry[]) => entries.filter(canUndo).flatMap((e) => e.changes.map((c) => c.id))

export const plain = (parts: Part[]) => parts.map((p) => p.text).join('')

/** A row's ref without the plan's slug, when it's the one plan the page is about. */
const local = (ref: string, plan = '') => (plan ? ref.replace(`${plan}:`, '') : ref)

/** What an undo puts back, in one line a row. */
export function goesBack(r: UndoRow, plan?: string): string {
  const ref = local(r.ref, plan)
  if (r.op === 'delete') return `${ref} is removed`
  if (r.op === 'create') return `${ref} comes back`
  return `${ref}: ${(r.fields ?? []).join(', ')} goes back${r.was ? `, as ${r.was}` : ''}`
}

/** What's in the way, in one line. */
export const inTheWay = (c: UndoConflict, plan?: string) => `${local(c.ref, plan)}${c.field ? ` ${c.field}` : ''}: ${c.why}`

/** The command that resumes an agent's session, in its directory. */
export function resumeCommand(e: Entry): string {
  const d = e.directory ?? ''
  const quoted = !/[^\w@%+=:,./~-]/.test(d) ? d : d.startsWith('~/') ? `~/'${d.slice(2).replaceAll("'", `'\\''`)}'` : `'${d.replaceAll("'", `'\\''`)}'`
  return `${d ? `cd ${quoted} && ` : ''}claude --resume ${e.session}`
}

/** The commands of an entry, oldest first, each once. */
export const commandsOf = (e: Entry) => [...new Set(e.changes.map((c) => c.command).reverse())]
