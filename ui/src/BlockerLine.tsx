import type { ReactNode } from 'react'
import { Bits, capital } from './Html'
import { setBlockerPriority } from './api'
import { saveNow, type Live } from './live'
import { list, priorityOf, storedStatus, taskLink, type Blocker } from './needs'
import { isClosed, isDone } from './plan'
import { PriorityControl, PriorityMark } from './Priority'

// What the Blockers tab says of a blocker in a line.

/** A blocker's priority, changed in place while it's open. Another plan's question or action has none here. */
export function BlockerPriority({ live, b }: { live: Live; b: Blocker }) {
  const value = priorityOf(b)
  if (!value) return null
  return (
    <span className="blocker-priority">
      Priority{' '}
      {isClosed(live.page) || ['done', 'dropped'].includes(storedStatus(b) ?? '') ? (
        <PriorityMark value={value} />
      ) : (
        <PriorityControl key={b.key} value={value} of={numberOf(b) || 'this blocker'} save={(p) => saveNow(live, () => setBlockerPriority(live.page.slug, b.key, p))} />
      )}
    </span>
  )
}

/** A question's or an action's number. */
export const numberOf = (b: Blocker) => (b.kind === 'question' ? b.key : b.kind === 'ask' ? b.waits.number : '')

export const titleOf = (b: Blocker) => (b.kind === 'question' ? b.task.question!.title_html : capital(b.waits.text_html))

/** "Holds up 1.6 and 1.7", as links, or as text inside a link. */
export function Holds({ blocker: b, plain }: { blocker: Blocker; plain?: boolean }): ReactNode {
  const held = b.holds.filter((t) => !isDone(t))
  if (held.length === 0) return 'Holds up nothing'
  return (
    <>
      Holds up <Bits bits={list(held.map((t) => [plain ? t.slug : taskLink(t)]))} />
    </>
  )
}
