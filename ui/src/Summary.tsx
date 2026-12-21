import { useRef, type ReactNode } from 'react'
import { setPlanPriority } from './api'
import { CopyText } from './components/CopyText'
import { stateOf, workOf } from './needs'
import { saveNow, type Live } from './live'
import { isClosed, isDone, isPaused, isStartable, type Page, type Task } from './plan'
import { percentDone } from './planOrder'
import { PriorityControl, PriorityMark } from './Priority'
import { StatusCard, TurningNote, type Turning } from './StatusCard'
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

/** When the plan was made and last changed, under "+ New request". */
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

/** Where the plan stands: how far it is, its status and priority, each changed here, and what can start, unless agents don't start its
 * tasks. */
export function Summary({ live, turning }: { live: Live; turning: Turning }) {
  const { page } = live
  const tasks = workOf(page)
  const done = tasks.filter(isDone).length
  const ready = tasks.filter((t) => stateOf(t) === 'ready').length
  const list = page.sections.find((s) => s.kind === 'task_list')?.anchor
  const percent = percentDone({ done, total: tasks.length })
  return (
    <>
      <div className={isStartable(page) ? 'cards' : 'cards three'}>
        <Card n={percent === undefined ? '0' : `${percent}%`} label={percent === undefined ? 'tasks yet' : `${done} of ${tasks.length} ${plural(tasks.length, 'task')} completed`} to={list} title="Completed or skipped" />
        <StatusCard live={live} turning={turning} />
        <PriorityCard live={live} />
        {isStartable(page) && <Card n={ready} label={`${plural(ready, 'task')} ready`} to={list} title="To do, with nothing holding them up" />}
      </div>
      {turning.request && <TurningNote page={page} request={turning.request} />}
      <Standing page={page} doing={tasks.filter((t) => t.status === 'in_progress')} />
    </>
  )
}

/** The plan's priority. A closed plan keeps the one it has. */
function PriorityCard({ live }: { live: Live }) {
  const { page } = live
  const card = useRef<HTMLDivElement>(null)
  return (
    <div className="card" ref={card}>
      {isClosed(page) ? (
        <strong>
          <PriorityMark value={page.priority} />
        </strong>
      ) : (
        <PriorityControl value={page.priority} of="this plan" save={(p) => saveNow(live, () => setPlanPriority(page.slug, p))} card={card} />
      )}
      <span>priority</span>
    </div>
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

const plural = (n: number, word: string) => (n === 1 ? word : `${word}s`)

/** A count that links to its section. */
const Card = ({ n, label, to, title }: { n: number | string; label: string; to?: string; title: string }) => (
  <a className="card" href={to && `#${to}`} title={title}>
    <strong>{n}</strong>
    <span>{label}</span>
  </a>
)
