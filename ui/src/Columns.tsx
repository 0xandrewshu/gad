import { useRef, type MouseEvent, type ReactNode } from 'react'
import { flushSync } from 'react-dom'
import { headBottom } from './stickyHead'

// Wide enough for both sidebars, and for a sidebar beside the plan at all. main.css has the same
// second number.
const BOTH = 1200
const BESIDE = 820

export type Side = 'left' | 'right'
export type Open = Record<Side, boolean>
export const startOpen = (): Open => ({ left: innerWidth >= BESIDE, right: innerWidth >= BOTH })

/** A sidebar: its heading, what its Show and Hide buttons call it when that's more than its heading ("the plan panel"),
 * and what's in it. */
type Sidebar = { label: string; hide?: string; content: ReactNode }

/** The page between two sidebars that can be hidden: both tabs have this layout. */
export function Columns({ open, setOpen, left, right, className = '', children }: {
  open: Open
  setOpen: (o: Open) => void
  left: Sidebar
  right: Sidebar
  className?: string
  children: ReactNode
}) {
  const main = useRef<HTMLElement>(null)

  function toggle(side: Side) {
    const other = side === 'left' ? 'right' : 'left'
    const next = { [side]: !open[side], [other]: open[other] && (open[side] || innerWidth >= BOTH) } as Open
    keepPlace(main.current!, () => setOpen(next))
  }
  // On a phone a sidebar covers the plan, so following a link in it closes it.
  function onFollow(e: MouseEvent) {
    if (innerWidth < BESIDE && (e.target as Element).closest('a')) setOpen({ left: false, right: false })
  }
  const sidebar = (side: Side, { label, hide = label.toLowerCase(), content }: Sidebar) => (
    <>
      <button type="button" className={`rail rail-${side}`} aria-label={`Show ${hide}`} onClick={() => toggle(side)}>
        {label}
      </button>
      <nav className={`side side-${side}`} aria-label={label} onClick={onFollow}>
        <div className="side-head">
          <strong>{label}</strong>
          <button type="button" aria-label={`Hide ${hide}`} onClick={() => toggle(side)}>
            Hide
          </button>
        </div>
        {content}
      </nav>
    </>
  )

  return (
    <div className={`plan ${className}${open.left ? ' with-left' : ''}${open.right ? ' with-right' : ''}`}>
      {sidebar('left', left)}
      <main className="page" ref={main}>
        {children}
      </main>
      {sidebar('right', right)}
    </div>
  )
}

/** Runs a change that rewraps the plan, keeping the line at the top of the window where it is. */
function keepPlace(main: HTMLElement, change: () => void) {
  const below = headBottom()
  const line = scrollY < 40 ? undefined : [...main.querySelectorAll('h2, h3, h4, p, li, tr')].find((e) => e.getBoundingClientRect().top >= below)
  const was = line?.getBoundingClientRect().top ?? 0
  flushSync(change)
  if (line) scrollBy(0, line.getBoundingClientRect().top - was)
}
