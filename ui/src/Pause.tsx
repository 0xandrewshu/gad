import { Pause, Play } from 'lucide-react'
import { useState } from 'react'
import { setPlanStatus } from './api'
import { Button } from './components/Button'
import { saveNow, type Live } from './live'
import { isClosed, isPaused } from './plan'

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
      await saveNow(live, () => setPlanStatus(page.slug, paused ? 'active' : 'paused'))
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
        title={paused ? 'Put it back on the Blockers page and in the lists of work' : 'Take it off the Blockers page and out of the lists of work, without closing it'}
      >
        {paused ? <Play /> : <Pause />}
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
