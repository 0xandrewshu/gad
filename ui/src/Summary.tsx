import type { ReactNode } from 'react'
import { CopyText } from './components/CopyText'
import { workOf } from './needs'
import type { Live } from './live'
import { isPaused, type Page, type Task } from './plan'
import { TurningNote, type Turning } from './StatusCard'
import { isoMinute } from './time'

/** The plan's slug and ID under its title, each copied by a click, and its tags. */
export const PlanNames = ({ page }: { page: Page }) => (
  <>
    <p className="plan-names">
      <CopyText text={page.slug} label="Copy the plan slug" /> <span className="dot" aria-hidden="true">•</span>{' '}
      <CopyText text={page.id} label="Copy the plan ID" />
    </p>
    {page.tags && page.tags.length > 0 && (
      <p className="plan-tags">
        {page.tags.map((t) => (
          <a key={t} className="plan-tag" href={`/?tags=${encodeURIComponent(t)}`} title={`The plans tagged ${t}`}>
            {t}
          </a>
        ))}
      </p>
    )}
  </>
)

/** When the plan was made and last changed, in the plan's panel. */
export const PlanDates = ({ page }: { page: Page }) => (
  <dl className="pairs plan-dates">
    {page.created_at && (
      <>
        <dt>Created</dt>
        {page.created_time ? <dd title={page.created_time}>{isoMinute(page.created_time)}</dd> : <dd title="gad has no time for it: the plan was stored from a file later">{page.created_at}</dd>}
      </>
    )}
    {page.updated_at && (
      <>
        <dt>Updated</dt>
        <dd title={page.updated_at}>{isoMinute(page.updated_at)}</dd>
      </>
    )}
  </dl>
)

/** Above the Summary's text, what's happening to the plan: a request closing or reopening it, or that it's paused or
 * closed. Its numbers, status and priority are in the plan's panel (PlanPanel.tsx). */
export function Summary({ live, turning }: { live: Live; turning: Turning }) {
  const { page } = live
  return (
    <>
      {turning.request && <TurningNote page={page} request={turning.request} />}
      <Standing page={page} doing={workOf(page).filter((t) => t.status === 'in_progress')} />
    </>
  )
}

/** What it means that a plan is paused, with what an agent may still finish, or closed, with the plan it goes on in. */
function Standing({ page, doing }: { page: Page; doing: Task[] }): ReactNode {
  if (isPaused(page))
    return (
      <p className="standing">
        <strong>Paused{page.paused_at && <span title={page.paused_at}> on {isoMinute(page.paused_at)}</span>}.</strong> It isn’t on the Blockers page, and agents don’t start its tasks.
        {doing.length > 0 &&
          ` ${doing.length === 1 ? `Task ${doing[0].slug} is` : `Tasks ${doing.map((t) => t.slug).join(', ')} are`} in progress, so ${doing.length === 1 ? 'its agent' : 'their agents'} may still finish ${doing.length === 1 ? 'it' : 'them'}.`}
      </p>
    )
  if (page.status === 'archived')
    return (
      <p className="standing">
        <strong>Archived.</strong> Its open tasks are kept, and agents don’t start them. <GoesOn page={page} />
      </p>
    )
  if (page.status === 'completed' && page.next)
    return (
      <p className="standing">
        <strong>Completed.</strong> <GoesOn page={page} />
      </p>
    )
}

/** "It goes on in Move the product pages 2." */
export const GoesOn = ({ page: { next } }: { page: Page }) =>
  next && (
    <>
      It goes on in <a href={next.href}>{next.title}</a>.
    </>
  )

