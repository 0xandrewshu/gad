// The fields the list of plans uses of GET /api/plans (go/schema/plans.v1.json).
export type Plan = {
  id: string
  slug: string
  title: string
  status: string
  created_at: string | null
  updated_at: string
  counts: { completed: number; skipped: number; done: number; total: number }
  open_blockers: number
}

/** What each column sorts by. */
const by = {
  title: (p: Plan) => p.title,
  progress: (p: Plan) => (p.counts.total ? p.counts.done / p.counts.total : 0),
  blockers: (p: Plan) => p.open_blockers,
  created: (p: Plan) => p.created_at ?? '',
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

/** The page's sections, without the empty ones. */
export const sections = (plans: Plan[]) =>
  [
    { title: 'Active', plans: plans.filter((p) => p.status !== 'completed' && p.status !== 'shelved') },
    { title: 'Completed', plans: plans.filter((p) => p.status === 'completed') },
    { title: 'Shelved', plans: plans.filter((p) => p.status === 'shelved') },
  ].filter((s) => s.plans.length > 0)
