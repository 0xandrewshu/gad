import { useEffect, useState } from 'react'
import { headBottom } from './stickyHead'

/** The last of these headings above the reading line, by its id, for the Contents to mark: "" above them all. It looks for
 * them again when what's on the page changes. */
export function useReading(anchors: string[], page: unknown) {
  const [at, setAt] = useState('')
  const key = JSON.stringify([...new Set(anchors)])
  useEffect(() => {
    const headings = (JSON.parse(key) as string[]).map((a) => document.getElementById(a)).filter((e) => e !== null)
    let frame = 0
    const update = () => {
      frame = 0
      let best = ''
      let bestTop = -Infinity
      const line = headBottom() + 32
      for (const e of headings) {
        const top = e.getBoundingClientRect().top
        if (top <= line && top >= bestTop) [best, bestTop] = [e.id, top]
      }
      setAt(best)
    }
    const schedule = () => {
      frame ||= requestAnimationFrame(update)
    }
    update()
    addEventListener('scroll', schedule, { passive: true })
    addEventListener('resize', schedule)
    return () => {
      cancelAnimationFrame(frame)
      removeEventListener('scroll', schedule)
      removeEventListener('resize', schedule)
    }
  }, [key, page])
  return at
}
