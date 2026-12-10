import { useEffect, useState } from 'react'
import { get } from './api'

const EVERY = 5000

const unsaved = new Set<string>()

/** Notes whether a part of the page has something that loading it again would lose. Each part says so under its own
 * name, so one that has nothing doesn't speak for another. */
export const setUnsaved = (part: string, has: boolean) => {
  if (has) unsaved.add(part)
  else unsaved.delete(part)
}

/** Keeps an open page in step with gad serve, which restarts by itself after an update: loads the page again,
 * or offers to while there's something in it that isn't saved. */
export function Updated() {
  const [to, setTo] = useState<string>()
  useEffect(() => {
    let first: string | undefined
    let timer: ReturnType<typeof setTimeout>
    const abort = new AbortController()
    async function look() {
      clearTimeout(timer)
      try {
        if (!document.hidden) {
          const { version } = await get<{ version: string }>('/api/version', abort.signal)
          first ??= version
          if (version !== first) {
            if (!unsaved.size) return location.reload()
            setTo(version)
          }
        }
      } catch {
        // gad is restarting, or is gone.
      }
      if (!abort.signal.aborted) timer = setTimeout(look, EVERY)
    }
    look()
    document.addEventListener('visibilitychange', look)
    return () => {
      abort.abort()
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', look)
    }
  }, [])
  if (!to) return null
  return (
    <p className="updated" role="status">
      gad was updated to {to}. Save what you wrote here, then{' '}
      <button type="button" onClick={() => location.reload()}>
        load the page again
      </button>
      .
    </p>
  )
}
