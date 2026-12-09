import { useEffect, useState } from 'react'
import { Button } from './Button'
import { Dialog } from './Dialog'

/** An icon button, drawn as a copy, a play or a magnifying glass, that copies a text, and shows a tick for a moment once it has. When the browser won't
 * copy, it shows the text to select instead. */
export function CopyIcon({ text, label, icon = 'copy' }: { text: string; label: string; icon?: 'copy' | 'play' | 'search' }) {
  const [state, setState] = useState<'copied' | 'refused'>()
  useEffect(() => {
    if (state !== 'copied') return
    const timer = setTimeout(() => setState(undefined), 2000)
    return () => clearTimeout(timer)
  }, [state])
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
        <svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          {state === 'copied' ? (
            <path d="M3 8.5l3.2 3.2L13 4.8" />
          ) : icon === 'play' ? (
            <path d="M5 3l8 5-8 5z" />
          ) : icon === 'search' ? (
            <>
              <circle cx="7" cy="7" r="4.5" />
              <path d="M10.5 10.5L14 14" />
            </>
          ) : (
            <>
              <rect x="5.5" y="5.5" width="8" height="8" rx="1.5" />
              <path d="M10.5 3.5v-.5a1 1 0 0 0-1-1H3.5a1.5 1.5 0 0 0-1.5 1.5v6a1 1 0 0 0 1 1h.5" />
            </>
          )}
        </svg>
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
