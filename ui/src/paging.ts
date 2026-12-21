// Which rows of a table are on the page it shows, and what its pager says (components/Paged.tsx). No React here, so that
// Node's test runner can run it (paging.test.js).

/** The rows a page that the pager offers. A table starts on the first. */
export const SIZES = [25, 50, 100]

/** What a table's rows are, one and several, for the count under it. */
export type Noun = [one: string, many: string]

/** The page a table shows: its number and the last one's, and its rows, from `from` up to but not `to`. */
export type Place = { page: number; last: number; from: number; to: number }

/** Where a page is among the rows. Past the last page it's the last one, as when the rows got fewer meanwhile. */
export function placeOf(total: number, page: number, size: number): Place {
  const last = Math.max(1, Math.ceil(total / size))
  const at = Math.min(Math.max(1, page), last)
  return { page: at, last, from: (at - 1) * size, to: Math.min(at * size, total) }
}

/** The page that the row at this index is on. */
export const pageOf = (index: number, size: number) => Math.floor(index / size) + 1

const count = (n: number) => n.toLocaleString('en-US')

/** "26–50 of 122 requests", or "8 requests" when they're all here. */
export function rangeText(total: number, { last, from, to }: Place, [one, many]: Noun): string {
  if (last === 1) return `${count(total)} ${total === 1 ? one : many}`
  return `${count(from + 1)}–${count(to)} of ${count(total)} ${many}`
}

/** The pages to offer: every one up to seven, else the first, the last and those around this one, with gaps. There are
 * always seven then, so that the buttons stay in place from page to page. */
export function pageNumbers({ page, last }: Pick<Place, 'page' | 'last'>): (number | 'gap')[] {
  const run = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => from + i)
  if (last <= 7) return run(1, last)
  if (page <= 4) return [...run(1, 5), 'gap', last]
  if (page >= last - 3) return [1, 'gap', ...run(last - 4, last)]
  return [1, 'gap', ...run(page - 1, page + 1), 'gap', last]
}

/** The groups with rows on the page, each with only those. One that goes on over the page has its heading on both. */
export function groupsOn<R, G extends { rows: R[] }>(groups: G[], { from, to }: Pick<Place, 'from' | 'to'>): G[] {
  let start = 0
  return groups.flatMap((g) => {
    const rows = g.rows.slice(Math.max(0, from - start), Math.max(0, to - start))
    start += g.rows.length
    return rows.length > 0 ? [{ ...g, rows }] : []
  })
}
