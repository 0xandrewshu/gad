import { ArrowDown, ArrowUp } from 'lucide-react'
import { Fragment, type HTMLAttributes, type ReactNode } from 'react'

export type Column<R, K extends string = string> = {
  /** Names the column: its cells have the class c-<key>, which CSS sizes and hides it by. */
  key: K
  label: ReactNode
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
} & ({ rows: R[]; groups?: never } | { rows?: never; groups: { key: string; heading: ReactNode; rows: R[] }[] })

/** The page's data table, scrolling sideways when it doesn't fit. Sorting is the caller's: this shows
 * which column it's by, and says when a heading is clicked. */
export function DataTable<R, K extends string>({ className, columns, rows, groups, rowKey, rowProps, sort, onSort, under, indent = 0 }: Props<R, K>) {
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
  return (
    <div className="scroll">
      <table className={`data ${className}`}>
        <thead>
          <tr>
            {columns.map((c) => (
              <th key={c.key} scope="col" className={`c-${c.key}`} aria-sort={!c.sortable || sort?.column !== c.key ? undefined : sort.down ? 'descending' : 'ascending'}>
                {c.sortable ? (
                  <button type="button" onClick={() => onSort?.(c.key)}>
                    {c.label}
                    {sort?.column === c.key && (sort.down ? <ArrowDown /> : <ArrowUp />)}
                  </button>
                ) : (
                  c.label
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
