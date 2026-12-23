import { ChevronLeft, ChevronRight } from 'lucide-react'
import { Select } from './Field'
import { useRef, type ReactNode } from 'react'
import { pageNumbers, pageOf, placeOf, rangeText, SIZES, type Noun } from '../paging'
import { headBottom } from '../stickyHead'
import { Button } from './Button'

/** A page of rows and the pager under it: how many rows there are, how many show at once, and the other pages. Every table
 * has one. DataTable pages the rows it's given. A list that the API pages (Activity, Logs) goes in one of these itself. */
export function Paged({ total, page, size, of, change, children }: {
  /** The rows on every page together. */
  total: number
  page: number
  size: number
  of: Noun
  change: (page: number, size: number) => void
  children: ReactNode
}) {
  const box = useRef<HTMLDivElement>(null)
  const place = placeOf(total, page, size)
  function go(to: number) {
    change(to, size)
    // The pager is at the window's bottom, so the next page is read from its top.
    const above = (box.current?.getBoundingClientRect().top ?? 0) - headBottom() - 9
    if (above < 0) scrollBy(0, above)
  }
  return (
    <div className="paged" ref={box}>
      {children}
      <nav className="pager" aria-label={`Pages of ${of[1]}`}>
        <div>
          <span role="status">{rangeText(total, place, of)}</span>
          {total > SIZES[0] && (
            <label className="soft">
              Rows{' '}
              {/* The first row that shows stays on the page. */}
              <Select className="text-foreground" value={size} onChange={(e) => change(pageOf(place.from, Number(e.target.value)), Number(e.target.value))}>
                {SIZES.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </Select>
            </label>
          )}
          {place.last > 1 && (
            <div className="pages">
              <Button variant="bare" className="step" aria-label="Previous page" disabled={place.page === 1} focusableWhenDisabled onClick={() => go(place.page - 1)}>
                <ChevronLeft /> <span className="wide">Previous</span>
              </Button>
              {pageNumbers(place).map((n, i) =>
                n === 'gap' ? (
                  <span key={`gap-${i}`} className="gap wide" aria-hidden="true">
                    …
                  </span>
                ) : (
                  <Button key={n} variant="bare" className="wide" aria-label={`Page ${n}`} aria-current={n === place.page ? 'page' : undefined} onClick={() => go(n)}>
                    {n}
                  </Button>
                ),
              )}
              <span className="narrow">
                Page {place.page} of {place.last}
              </span>
              <Button variant="bare" className="step" aria-label="Next page" disabled={place.page === place.last} focusableWhenDisabled onClick={() => go(place.page + 1)}>
                <span className="wide">Next</span> <ChevronRight />
              </Button>
            </div>
          )}
        </div>
      </nav>
    </div>
  )
}
