import { useState } from 'react'
import { setPlanStatus } from './api'
import { Button } from './components/Button'
import type { Live } from './live'
import { isClosed, isPaused } from './plan'

/** The pause mark: two bars. */
export const PauseMark = () => (
  <svg width="11" height="11" viewBox="0 0 10 10" fill="currentColor" aria-hidden="true">
    <rect x="1.5" y="1" width="2.5" height="8" />
    <rect x="6" y="1" width="2.5" height="8" />
  </svg>
)

const PlayMark = () => (
  <svg width="11" height="11" viewBox="0 0 14 14" fill="currentColor" aria-hidden="true">
    <path d="M3 1.5l9.5 5.5-9.5 5.5z" />
  </svg>
)

/** Pause or Resume, in a plan's header beside + New request. It
 * changes the status at once, with no agent request; a closed plan has neither, since a request closes and reopens it. */
export function PauseButton({ live }: { live: Live }) {
  const { page } = live
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  if (isClosed(page)) return null
  const paused = isPaused(page)
  async function click() {
    setBusy(true)
    setError('')
    try {
      // An answer may be saving, and its reply would show the page from before this change: wait for it, as Send does.
      if (!(await live.saved())) throw new Error('your last change isn’t saved yet. See the question')
      const done = await setPlanStatus(page.slug, paused ? 'active' : 'paused')
      await live.reload().catch(() => live.put(done)) // a save may have landed since
    } catch (err) {
      setError(`Not ${paused ? 'resumed' : 'paused'}: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setBusy(false)
  }
  return (
    <span className="pause">
      <Button
        className="pause-button"
        onClick={click}
        disabled={busy}
        title={paused ? 'Put it back in the Inbox and the lists of work' : 'Take it out of the Inbox and the lists of work, without closing it'}
      >
        {paused ? <PlayMark /> : <PauseMark />}
        {paused ? 'Resume' : 'Pause'}
      </Button>
      {error && (
        <span role="alert" className="error">
          {error}
        </span>
      )}
    </span>
  )
}
