// The plan's and the request's page header stays at the top of the window as the page scrolls. What measures the
// window from its top (the sidebars, links to a heading, which heading is being read) starts below it instead.
import { useCallback, useRef } from 'react'

/** The most of the window a header may cover and still stick: a taller one, a long title on a short window, scrolls
 * away with the page instead, so it never hides what's read. */
const MOST = 0.4

/** A ref for the header, that keeps --head on the page's root at its height, for the CSS of the sidebars and of
 * scrolled-to headings. A callback, since a page may show its header only once it has loaded. */
export function useStickyHead() {
  const stop = useRef<() => void>(null)
  return useCallback((el: HTMLElement | null) => {
    const root = document.documentElement
    stop.current?.()
    stop.current = null
    if (!el) {
      root.style.removeProperty('--head')
      return
    }
    const set = () => {
      const tall = el.offsetHeight > innerHeight * MOST
      el.classList.toggle('unstuck', tall)
      root.style.setProperty('--head', tall ? '0px' : `${el.offsetHeight}px`)
    }
    set()
    const watch = new ResizeObserver(set)
    watch.observe(el)
    addEventListener('resize', set)
    stop.current = () => {
      watch.disconnect()
      removeEventListener('resize', set)
    }
  }, [])
}

/** Where the window's reading area starts: below the sticky header, or at 0 on a page without one. */
export const headBottom = () => Math.max(0, document.querySelector('.plan-head')?.getBoundingClientRect().bottom ?? 0)
