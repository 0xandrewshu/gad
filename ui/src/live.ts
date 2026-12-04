import { useEffect, useRef } from 'react'
import { get } from './api'
import type { Page, PageAgent } from './plan'
import { isLive } from './status'

export type Live = {
  page: Page
  /** Shows the plan as a request just left it. */
  put: (p: Page) => void
  /** The newest plan there is, also before it's drawn. */
  latest: () => Page
  /** Notes a save that's under way. It ends in whether everything was saved. */
  saving: (s: Promise<boolean>) => void
  /** Waits for those saves. */
  saved: () => Promise<boolean>
  /** Loads the plan again after a request whose answer could be older than what's shown. */
  reload: () => Promise<void>
}

const EVERY = 2000

/** The plan, kept up to date while agents work on it. */
export function useLive(page: Page, setPage: (p: Page) => void): Live {
  const latest = useRef(page)
  const changes = useRef(0)
  const saves = useRef(new Set<Promise<boolean>>())
  const put = (p: Page) => {
    changes.current++
    latest.current = p
    setPage(p)
  }
  const busy = page.agent.runs.some(isLive)
  useEffect(() => {
    if (!busy) return
    const path = `/api/plans/${encodeURIComponent(latest.current.slug)}`
    let timer: ReturnType<typeof setTimeout>
    const abort = new AbortController()
    async function look() {
      const at = changes.current
      // A save that ends during this has a newer plan than what's loaded here.
      const current = () => !abort.signal.aborted && changes.current === at && saves.current.size === 0
      try {
        const agent = await get<PageAgent>(`${path}/agent`, abort.signal)
        const was = latest.current.agent.runs.filter(isLive)
        const ended = was.some((r) => !isLive(agent.runs.find((x) => x.task === r.task)))
        const now = ended ? await get<Page>(path, abort.signal) : { ...latest.current, agent }
        if (current()) put(now)
      } catch {
        // gad is being restarted, or is gone. The next look says, and a click would too.
      }
      if (!abort.signal.aborted) timer = setTimeout(look, EVERY)
    }
    timer = setTimeout(look, EVERY)
    return () => {
      abort.abort()
      clearTimeout(timer)
    }
  }, [busy])
  return {
    page,
    put,
    latest: () => latest.current,
    saving: (s) => {
      saves.current.add(s)
      s.finally(() => saves.current.delete(s))
    },
    saved: async () => (await Promise.all(saves.current)).every(Boolean),
    reload: async () => {
      for (;;) {
        await Promise.allSettled(saves.current)
        const at = changes.current
        const now = await get<Page>(`/api/plans/${encodeURIComponent(latest.current.slug)}`)
        if (changes.current === at && saves.current.size === 0) return put(now)
      }
    },
  }
}
