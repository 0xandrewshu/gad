import { Bot, Check, Copy, Link, Play, Search } from 'lucide-react'
import { useCopy } from '../useCopy'
import { CopyDialog } from './CopyDialog'

const ICONS = { bot: Bot, copy: Copy, link: Link, play: Play, search: Search }

/** An icon button, drawn as a copy, a robot, a link, a play or a magnifying glass, that copies a text, and shows a tick for a moment once it has. When the browser won't
 * copy, it shows the text to select instead. */
export function CopyIcon({ text, label, icon = 'copy' }: { text: string; label: string; icon?: keyof typeof ICONS }) {
  const { state, copy, reset } = useCopy(text)
  const Icon = state === 'copied' ? Check : ICONS[icon]
  return (
    <>
      <button type="button" className="icon" aria-label={label} title={label} onClick={copy}>
        <Icon />
      </button>
      <span className="sr-only" role="status">
        {state === 'copied' && 'Copied'}
      </span>
      {state === 'refused' && <CopyDialog text={text} close={reset} />}
    </>
  )
}
