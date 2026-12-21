import { useEffect, useRef, useState } from 'react'
import { Button } from './components/Button'
import { copyText } from './useCopy'

/** A button that copies a prompt for an agent, and shows what it copied. */
export function CopyPrompt({ prompt }: { prompt: string }) {
  const [copied, setCopied] = useState<'yes' | 'no'>()
  const pre = useRef<HTMLPreElement>(null)
  useEffect(() => {
    if (copied === 'no' && pre.current) getSelection()?.selectAllChildren(pre.current)
  }, [copied])
  const copy = () =>
    copyText(prompt).then(
      () => setCopied('yes'),
      () => setCopied('no'),
    )
  return (
    <>
      <div className="actions">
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
