import { useId, useState } from 'react'
import { Textarea } from './components/Field'
import { Button } from './components/Button'

export type Box = {
  value: string
  onChange: (text: string) => void
  post?: (body: string) => Promise<void> // without it, the blocker takes no comments
}

/** The top of a blocker's Conversation: the next message of its thread, which is under it, newest first. A comment
 * answers nothing. */
export function CommentBox({ value, onChange, post }: Box) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const label = useId()
  if (!post) return null
  async function send() {
    setBusy(true)
    setError('')
    try {
      await post!(value)
      onChange('')
    } catch (err) {
      setError(`Not saved: ${(err as Error).message}`)
    }
    setBusy(false)
  }
  return (
    <div className="add-comment">
      <h3 id={label}>Conversation</h3>
      <Textarea aria-labelledby={label} value={value} readOnly={busy} placeholder="Ask or note something. This doesn’t answer anything." onChange={(e) => onChange(e.target.value)} />
      {error && (
        <p className="failed" role="alert">
          {error}
        </p>
      )}
      <div className="actions">
        <Button variant={value.trim() ? 'go' : 'default'} disabled={busy || !value.trim()} onClick={() => void send()}>
          {busy ? 'Saving…' : 'Add comment'}
        </Button>
      </div>
    </div>
  )
}
