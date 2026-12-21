import { Tooltip } from '@base-ui/react/tooltip'
import { useCopy } from '../useCopy'
import { CopyDialog } from './CopyDialog'

/** A code that copies itself when it's clicked, as its tooltip says. When the browser won't copy, it shows the text to select
 * instead. */
export function CopyText({ text, label }: { text: string; label: string }) {
  const { state, copy, reset } = useCopy(text)
  return (
    <>
      <Tooltip.Root>
        <Tooltip.Trigger className="copy-text" aria-label={`${label}, ${text}`} delay={150} closeOnClick={false} onClick={copy}>
          {text}
        </Tooltip.Trigger>
        <Tooltip.Portal>
          <Tooltip.Positioner className="menu-at" side="bottom" align="start" sideOffset={3}>
            <Tooltip.Popup className="tip">{state === 'copied' ? 'Copied' : 'Click to copy'}</Tooltip.Popup>
          </Tooltip.Positioner>
        </Tooltip.Portal>
      </Tooltip.Root>
      <span className="sr-only" role="status">
        {state === 'copied' && 'Copied'}
      </span>
      {state === 'refused' && <CopyDialog text={text} close={reset} />}
    </>
  )
}
