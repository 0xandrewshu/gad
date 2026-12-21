import type { ReactNode } from 'react'
import { Fold } from './icons'

/** The arrow before a heading that folds its group, named by `of` ("Closed plans"). Without onToggle, as while a search opens every
 * group, it's a blank that keeps the titles in line. */
export function FoldToggle({ open, of, onToggle }: { open: boolean; of: string; onToggle?: () => void }) {
  if (!onToggle) return <span className="fold-toggle" aria-hidden="true" />
  return (
    <button type="button" className="fold-toggle" aria-expanded={open} aria-label={`${open ? 'Collapse' : 'Expand'} ${of}`} onClick={onToggle}>
      <Fold open={open} />
    </button>
  )
}

/** A top group of a list page: a shaded bar with its name, its count and a line on what it means, over what it holds while
 * it's open. */
export function Band({ name, title, of, count, note, icon, open, onToggle, children }: {
  /** Its class, band-<name>. */
  name: string
  title: string
  /** What it's a group of: "plans". */
  of: string
  count: number
  note: ReactNode
  icon?: ReactNode
  open: boolean
  onToggle?: () => void
  children: ReactNode
}) {
  return (
    <section className="state" aria-label={`${title} ${of}`}>
      <div className={`band band-${name}`}>
        <h2>
          <FoldToggle open={open} of={`${title} ${of}`} onToggle={onToggle} />
          {icon}
          {title} <span className="num">{count}</span>
        </h2>
        <p>{note}</p>
      </div>
      {open && children}
    </section>
  )
}
