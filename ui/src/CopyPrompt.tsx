import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Button } from './components/Button'

/** Buttons, with one after them that copies a prompt for an agent. It shows what it copied. */
export function CopyPrompt({ prompt, children }: { prompt: string; children: ReactNode }) {
  const [copied, setCopied] = useState<'yes' | 'no'>()
  const pre = useRef<HTMLPreElement>(null)
  useEffect(() => {
    if (copied === 'no' && pre.current) getSelection()?.selectAllChildren(pre.current)
  }, [copied])
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(prompt))
      .then(
        () => setCopied('yes'),
        () => setCopied('no'),
      )
  return (
    <>
      <div className="actions">
        {children}
        <Button onClick={copy}>
          Copy prompt
        </Button>
      </div>
      <div className="copied">
        <p className="soft" role="status">
          {copied === 'yes' && 'Copied. Paste it into an agent:'}
          {copied === 'no' && 'Your browser didn’t allow copying. Select this and copy it:'}
        </p>
        {copied && (
          <pre ref={pre} tabIndex={0} aria-label="The prompt">
            {prompt}
          </pre>
        )}
      </div>
    </>
  )
}
