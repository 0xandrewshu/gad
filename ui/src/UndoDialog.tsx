import { TriangleAlert } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Button } from './components/Button'
import { Dialog } from './components/Dialog'
import { goesBack, inTheWay, type Undone } from './activityData'
import { AskAgent } from './Activity'
import { undo } from './api'

/** Undo of some changes, by their IDs: what goes back, or what later work is in the way, with an agent to ask. A
 * request's changes, and a Conversation entry's. */
export function UndoDialog({ changes, title, close, done }: { changes: string[]; title: string; close: () => void; done: (u: Undone) => void }) {
  const [preview, setPreview] = useState<Undone>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const body = { changes, title }
  useEffect(() => {
    undo({ ...body, dry_run: true }).then(setPreview, (err: Error) => setError(err.message))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, for what was asked
  }, [])
  async function go() {
    setBusy(true)
    setError('')
    try {
      done(await undo({ ...body, dry_run: false }))
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  const inWay = preview?.conflicts ?? []
  return (
    <Dialog className="undo" title={title} close={close}>
      {!preview && !error && <p>Checking what would change…</p>}
      {inWay.length > 0 && (
        <>
          <h3><TriangleAlert /> Later work is in the way</h3>
          <ul>
            {inWay.map((c) => (
              <li key={c.entity + c.row_id + (c.field ?? '')}>{inTheWay(c)}</li>
            ))}
          </ul>
          <AskAgent preview={preview!} changes={changes} title={title} />
        </>
      )}
      {preview?.result && (
        <>
          <h3>What goes back</h3>
          <ul>
            {preview.result.rows.map((x) => (
              <li key={x.entity + x.row_id}>{goesBack(x)}</li>
            ))}
          </ul>
          <p className="soft">Nothing is in the way, so gad does it at once, with no agent. The undo is a request of its own.</p>
        </>
      )}
      {error && <p className="failed">{error}</p>}
      <div className="actions">
        {preview?.result && (
          <Button variant="go" disabled={busy} onClick={go}>
            Undo
          </Button>
        )}
        <Button onClick={close}>Cancel</Button>
      </div>
    </Dialog>
  )
}
