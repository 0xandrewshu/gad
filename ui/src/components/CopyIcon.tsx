import { Check, Copy, Play, Search } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Button } from './Button'
import { Dialog } from './Dialog'

const ICONS = { copy: Copy, play: Play, search: Search }

/** An icon button, drawn as a copy, a play or a magnifying glass, that copies a text, and shows a tick for a moment once it has. When the browser won't
 * copy, it shows the text to select instead. */
export function CopyIcon({ text, label, icon = 'copy' }: { text: string; label: string; icon?: keyof typeof ICONS }) {
  const [state, setState] = useState<'copied' | 'refused'>()
  useEffect(() => {
    if (state !== 'copied') return
    const timer = setTimeout(() => setState(undefined), 2000)
    return () => clearTimeout(timer)
  }, [state])
  const Icon = state === 'copied' ? Check : ICONS[icon]
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(text))
      .then(
        () => setState('copied'),
        () => setState('refused'),
      )
  return (
    <>
      <button type="button" className="icon" aria-label={label} title={label} onClick={copy}>
        <Icon />
      </button>
      <span className="sr-only" role="status">
        {state === 'copied' && 'Copied'}
      </span>
      {state === 'refused' && (
        <Dialog className="ask" title="Copy this prompt" close={() => setState(undefined)}>
          <p>Your browser didn’t allow copying. Select this and copy it:</p>
          <pre className="cmd" tabIndex={0}>
            {text}
          </pre>
          <div className="actions">
            <Button onClick={() => setState(undefined)}>Close</Button>
          </div>
        </Dialog>
      )}
    </>
  )
}
