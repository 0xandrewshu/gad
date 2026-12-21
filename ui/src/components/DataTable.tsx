import { ArrowDown, ArrowUp } from 'lucide-react'
import { Fragment, useState, type HTMLAttributes, type ReactNode } from 'react'
import { groupsOn, pageOf, placeOf, SIZES, type Noun } from '../paging'
import { Paged } from './Paged'

export type Column<R, K extends string = string> = {
  /** Names the column: its cells have the class c-<key>, which CSS sizes and hides it by. */
  key: K
  /** Its heading. One that acts on the rows that show, such as a check box for them all, is a function of them. */
  label: ReactNode | ((shown: R[]) => ReactNode)
  /** A click on the heading sorts by it, through onSort. */
  sortable?: boolean
  cell: (row: R) => ReactNode
  /** A click anywhere on the row clicks the link or button in this cell (rowClick.ts). */
  primary?: boolean
  /** Its cell names the row: a <th> rather than a <td>. */
  header?: boolean
  /** What else its cell in a row needs: a class, or a tooltip. */
  td?: (row: R) => HTMLAttributes<HTMLTableCellElement>
}

type Group<R> = { key: string; heading: ReactNode; rows: R[] }

type Props<R, K extends string> = {
  /** The table's own class, for its styles. */
  className: string
  columns: Column<R, K>[]
  rowKey: (row: R) => string
  /** An id or a class for a row. */
  rowProps?: (row: R) => { id?: string; className?: string }
  sort?: { column: string; down: boolean }
  onSort?: (key: K) => void
  /** A second line under a row, where it has one. It starts after the first `indent` columns. */
  under?: (row: R) => ReactNode
  indent?: number
} & ({ rows: R[]; groups?: never } | { rows?: never; groups: Group<R>[] })

/** The page's data table, a page of its rows at a time, with the pager under it. It goes back to the first page when the
 * sort changes, or `view`: what else picks the rows, such as the filters. Rows that come, go or change leave it where it is. */
export function DataTable<R, K extends string>({ of, view, at, ...table }: Props<R, K> & {
  /** What its rows are, for the count: ['plan', 'plans']. */
  of: Noun
  view?: unknown
  /** The id of the row that the address names, if any: it opens on that row's page. */
  at?: string
}) {
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(SIZES[0])
  const rows = table.groups ? table.groups.flatMap((g) => g.rows) : table.rows
  const key = JSON.stringify([table.sort, view])
  // Set while drawing, not in an effect, so that the row an address names is there when the page looks for it.
  const [was, setWas] = useState<{ key: string; at?: string }>({ key })
  let to = page
  if (was.key !== key || was.at !== at) {
    setWas({ key, at })
    const named = at && was.at !== at ? rows.findIndex((r) => table.rowProps?.(r).id === at) : -1
    if (named >= 0) to = pageOf(named, size)
    else if (was.key !== key) to = 1
  }
  const place = placeOf(rows.length, to, size)
  if (place.page !== page) setPage(place.page) // also when the rows got fewer, so that it stays there when there are more again
  const shown = table.groups ? { ...table, groups: groupsOn<R, Group<R>>(table.groups, place) } : { ...table, rows: table.rows.slice(place.from, place.to) }
  return (
    <Paged
      total={rows.length}
      page={page}
      size={size}
      of={of}
      change={(p, n) => {
        setPage(p)
        setSize(n)
      }}
    >
      <Table {...shown} />
    </Paged>
  )
}

/** The table itself, with every row it's given: for rows that come a page at a time, in a Paged. Anything else is a DataTable.
 * It scrolls sideways when it doesn't fit. Sorting is the caller's: this shows which column it's by, and says when a
 * heading is clicked. */
export function Table<R, K extends string>({ className, columns, rows, groups, rowKey, rowProps, sort, onSort, under, indent = 0 }: Props<R, K>) {
  const body = (rs: R[]) =>
    rs.map((r, i) => {
      // Every other row is striped, from the first, with its second line: nth-child would count the two apart.
      const alt = i % 2 === 0 && 'alt'
      const second = under?.(r)
      const has = second !== undefined && second !== null && second !== false
      const { id, className: own } = rowProps?.(r) ?? {}
      return (
        <Fragment key={rowKey(r)}>
          <tr id={id} className={[own, has && 'main', alt].filter(Boolean).join(' ') || undefined}>
            {columns.map((c) => {
              const { className: extra, ...rest } = c.td?.(r) ?? {}
              const Cell = c.header ? 'th' : 'td'
              return (
                <Cell key={c.key} scope={c.header ? 'row' : undefined} {...rest} className={[`c-${c.key}`, c.primary && 'primary', extra].filter(Boolean).join(' ')}>
                  {c.cell(r)}
                </Cell>
              )
            })}
          </tr>
          {has && (
            <tr className={alt ? 'under alt' : 'under'}>
              {indent > 0 && <td colSpan={indent} />}
              <td colSpan={columns.length - indent}>{second}</td>
            </tr>
          )}
        </Fragment>
      )
    })
  const labelOf = (c: Column<R, K>) => (typeof c.label === 'function' ? c.label(groups ? groups.flatMap((g) => g.rows) : rows) : c.label)
  return (
    <div className="scroll">
      <table className={`data ${className}`}>
        <thead>
          <tr>
            {columns.map((c) => (
              <th key={c.key} scope="col" className={`c-${c.key}`} aria-sort={!c.sortable || sort?.column !== c.key ? undefined : sort.down ? 'descending' : 'ascending'}>
                {c.sortable ? (
                  <button type="button" onClick={() => onSort?.(c.key)}>
                    {labelOf(c)}
                    {sort?.column === c.key && (sort.down ? <ArrowDown /> : <ArrowUp />)}
                  </button>
                ) : (
                  labelOf(c)
                )}
              </th>
            ))}
          </tr>
        </thead>
        {groups ? (
          groups.map((g) => (
            <tbody key={g.key}>
              <tr>
                <th className="phase" colSpan={columns.length} scope="rowgroup">
                  {g.heading}
                </th>
              </tr>
              {body(g.rows)}
            </tbody>
          ))
        ) : (
          <tbody>{body(rows)}</tbody>
        )}
      </table>
    </div>
  )
}
