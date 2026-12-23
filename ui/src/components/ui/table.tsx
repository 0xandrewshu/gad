import { ArrowDown, ArrowUp } from 'lucide-react'
import type { ReactNode } from 'react'

/** A heading that sorts its table: plain, in the heading's grey, until it's the column the rows are by or under the
 * mouse. The table's cells, stripes and columns are still main.css's: its element rules style a plan's markdown tables
 * too, and a page's column and picked-row rules override cells, which a utility here would beat (docs/frontend.md). */
export const SORTED = 'aria-[sort]:text-foreground'

/** The button inside a sortable heading, with an arrow when the rows are by it. */
export function SortButton({ by, down, onClick, children }: { by: boolean; down: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" className="p-0 whitespace-nowrap hover:bg-[var(--hover)] hover:text-foreground" onClick={onClick}>
      {children}
      {by && (down ? <ArrowDown className="ml-1" /> : <ArrowUp className="ml-1" />)}
    </button>
  )
}
