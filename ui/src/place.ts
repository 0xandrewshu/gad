import { flushSync } from 'react-dom'
import { headBottom } from './stickyHead'

/** Shows newer data, keeping what's being read where it is in the window. It goes by the last element with
 * an id above the reading line, since the server's HTML is replaced whole, and the browser then loses its place. */
export function keepPlace(change: () => void) {
  let id = ''
  let was = -Infinity
  if (scrollY >= 40) {
    const line = headBottom() + 32
    for (const e of document.querySelectorAll('main [id]')) {
      const { top, height } = e.getBoundingClientRect()
      if (height > 0 && top <= line && top >= was) [id, was] = [e.id, top]
    }
  }
  flushSync(change)
  const now = id ? document.getElementById(id)?.getBoundingClientRect().top : undefined
  if (now !== undefined && now !== was) scrollBy(0, now - was)
}
