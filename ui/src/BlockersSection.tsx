import type { ReactNode } from 'react'
import { Bits, capital, Html } from './Html'
import { allTasks, blockerHref, blockersOf, isOpen, isUnsent, list, storedStatus, taskLink, type Blocker } from './needs'
import { isDone, type Page } from './plan'

/** What holds the plan up, by who has to act, with the plan's own table folded under it. */
export function BlockersSection({ page, html }: { page: Page; html: string }) {
  const { you, outside } = blockersOf(page)
  const open = you.filter(isOpen)
  const unsent = you.filter(isUnsent)
  const back = you.filter((b) => storedStatus(b) === 'review' && !isOpen(b))
  const onAgents = allTasks(page).some((t) => !isDone(t) && t.waits_on.some((w) => w.task))
  if (open.length + unsent.length + back.length + outside.length === 0 && !onAgents) {
    return (
      <>
        <p>Nothing is waiting.</p>
        <Raw html={html} />
      </>
    )
  }
  return (
    <>
      <h3>You</h3>
      {open.length > 0 ? <Rows blockers={open} /> : <p className="soft">Nothing right now.</p>}
      {unsent.length > 0 && (
        <>
          <h3>Needs review</h3>
          <p className="soft">You replied and haven’t sent it.</p>
          <Rows blockers={unsent} />
        </>
      )}
      {back.length > 0 && (
        <>
          <h3>In review</h3>
          <Rows blockers={back} />
        </>
      )}
      {outside.length > 0 && (
        <>
          <h3>Outside this plan</h3>
          <Rows blockers={outside} />
        </>
      )}
      {onAgents && (
        <>
          <h3>Agents</h3>
          <p>The other blocked tasks wait on earlier tasks in this plan. Those resolve by themselves, and the Task List shows them.</p>
        </>
      )}
      <Raw html={html} />
    </>
  )
}

const Raw = ({ html }: { html: string }) => (
  <details className="raw">
    <summary className="soft">All blocker rows, as agents see them</summary>
    <Html html={html} />
  </details>
)

const Rows = ({ blockers }: { blockers: Blocker[] }) => (
  <ul className="blockers">
    {blockers.map((b) => (
      <li key={b.key}>
        <div>
          {numberOf(b) && <span className="num">{numberOf(b)} </span>}
          <a href={blockerHref(b.key)}>
            <Html as="span" html={titleOf(b)} />
          </a>
        </div>
        <div className="soft">
          <Holds blocker={b} />
        </div>
      </li>
    ))}
  </ul>
)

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
