import type { ReactNode } from 'react'
import { Bits, capital, Html } from './Html'
import { setBlockerPriority } from './api'
import { DataTable } from './components/DataTable'
import { saveNow, type Live } from './live'
import { allTasks, awaitedOf, blockerHref, blockersOf, isOpen, isUnsent, list, priorityOf, storedStatus, taskLink, type Awaited, type Blocker } from './needs'
import { isClosed, isDone } from './plan'
import { PriorityControl, PriorityMark } from './Priority'

/** What holds the plan up, by who has to act, with the plan's own table folded under it. */
export function BlockersSection({ live, html }: { live: Live; html: string }) {
  const { page } = live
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
      {open.length > 0 ? <Rows live={live} blockers={open} /> : <p className="soft">Nothing right now.</p>}
      {unsent.length > 0 && (
        <>
          <h3>Needs review</h3>
          <p className="soft">You replied and haven’t sent it.</p>
          <Rows live={live} blockers={unsent} />
        </>
      )}
      {back.length > 0 && (
        <>
          <h3>With an agent</h3>
          <Rows live={live} blockers={back} />
        </>
      )}
      {outside.length > 0 && (
        <>
          <h3>Outside this plan</h3>
          <Rows live={live} blockers={outside} />
        </>
      )}
      {onAgents && (
        <>
          <h3>Agents</h3>
          <p>The other blocked tasks wait on earlier tasks in this plan. Those resolve by themselves, and the Task List shows them.</p>
          <Waits live={live} waits={awaitedOf(page)} />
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

const Rows = ({ live, blockers }: { live: Live; blockers: Blocker[] }) => (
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
          <span>
            <Holds blocker={b} />
          </span>
          <BlockerPriority live={live} b={b} />
        </div>
      </li>
    ))}
  </ul>
)

/** The tasks that others wait on, folded. A wait's priority is its own, not that of either task. */
const Waits = ({ live, waits }: { live: Live; waits: Awaited[] }) =>
  waits.length > 0 && (
    <details className="waits">
      <summary>The priorities of those waits</summary>
      <DataTable
        className="waits"
        columns={[
          { key: 'task', label: 'Waits on', primary: true, cell: (w) => <Bits bits={[taskLink(w.task), ` ${w.task.title}`]} /> },
          { key: 'holds', label: 'Holds up', cell: (w) => <Bits bits={list(w.holds.map((t) => [taskLink(t)]))} /> },
          {
            key: 'priority',
            label: 'Priority',
            cell: (w) =>
              isClosed(live.page) ? (
                <PriorityMark value={w.priority} />
              ) : (
                <PriorityControl value={w.priority} of={`the wait on task ${w.task.slug}`} save={(p) => saveNow(live, () => setBlockerPriority(live.page.slug, w.id, p))} />
              ),
          },
        ]}
        rows={waits}
        rowKey={(w) => w.task.slug}
      />
    </details>
  )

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
