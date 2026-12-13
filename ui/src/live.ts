import { useEffect, useLayoutEffect, useRef } from 'react'
import { get, type SetData } from './api'
import type { Page, PageAgent } from './plan'
import { atWork } from './status'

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

/** Saves one change made on the plan's page, such as a priority, and shows the plan as it is then. It throws the reason
 * when gad refuses. */
export async function saveNow(live: Live, send: () => Promise<Page>) {
  // An answer may be saving, and its reply would show the page from before this change: wait for it, as Send does.
  if (!(await live.saved())) throw new Error('your last change isn’t saved yet. See the question')
  const was = live.latest()
  const done = await send()
  await live.reload().catch(() => {
    if (live.latest() === was) live.put(done) // what's shown since may have a save that done is older than
  })
}

/** The plan, with the agents that work on it kept up to date. useGet does that for what's in the database,
 * which tells of a run's start and end but not of the stages in between: those are asked for here, while there's work, so
 * that each one doesn't make every open page load its whole plan. */
export function useLive(page: Page, setPage: SetData<Page>, hold: (save: Promise<unknown>) => void): Live {
  const latest = useRef(page)
  const changes = useRef(0)
  const saves = useRef(new Set<Promise<boolean>>())
  const put: SetData<Page> = (p, how) => {
    changes.current++
    latest.current = p
    setPage(p, how)
  }
  // useGet found a newer one.
  useLayoutEffect(() => {
    if (latest.current === page) return
    changes.current++
    latest.current = page
  }, [page])
  const busy = atWork(page.agent).length > 0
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
        const still = atWork(agent)
        const ended = atWork(latest.current.agent).some((key) => !still.includes(key))
        const now = ended ? await get<Page>(path, abort.signal) : { ...latest.current, agent }
        if (current()) put(now, ended ? 'loaded' : 'part')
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
    put: (p) => put(p),
    latest: () => latest.current,
    saving: (s) => {
      saves.current.add(s)
      hold(s)
      s.finally(() => saves.current.delete(s))
    },
    saved: async () => (await Promise.all(saves.current)).every(Boolean),
    reload: async () => {
      for (;;) {
        await Promise.allSettled(saves.current)
        const at = changes.current
        const now = await get<Page>(`/api/plans/${encodeURIComponent(latest.current.slug)}`)
        if (changes.current === at && saves.current.size === 0) return put(now, 'loaded')
      }
    },
  }
}
