import { useRef } from 'react'
import { setPlanPriority } from './api'
import { stateOf, workOf } from './needs'
import { saveNow, type Live } from './live'
import { isClosed, isDone, isStartable } from './plan'
import { percentDone } from './planOrder'
import { PriorityControl, PriorityMark } from './Priority'
import { ReviewSection } from './Review'
import { StatusControl, type Turning } from './StatusCard'
import { PlanDates } from './Summary'

/** The plan's panel, on the right of its Summary and Details: when it was made and changed, how far it is and what can
 * start (unless agents don't start its tasks), its status and priority, each changed here, and its reviews (Review.tsx). */
export function PlanPanel({ live, turning }: { live: Live; turning: Turning }) {
  const { page } = live
  const tasks = workOf(page)
  const done = tasks.filter(isDone).length
  const ready = tasks.filter((t) => stateOf(t) === 'ready').length
  const list = page.sections.find((s) => s.kind === 'task_list')?.anchor
  const percent = percentDone({ done, total: tasks.length })
  const status = useRef<HTMLDivElement>(null)
  const priority = useRef<HTMLDivElement>(null)
  return (
    <div className="plan-panel">
      <section>
        <h3>Dates</h3>
        <PlanDates page={page} />
      </section>
      <section>
        <h3>Progress</h3>
        <a className="panel-progress" href={list && `#${list}`} title="Completed or skipped">
          <strong>{percent === undefined ? 'No tasks' : `${percent}%`}</strong>
          {percent !== undefined && (
            <span>
              {done} of {tasks.length} {plural(tasks.length, 'task')} completed
            </span>
          )}
        </a>
        {percent !== undefined && (
          <div className="panel-bar" aria-hidden="true">
            <div style={{ width: `${percent}%` }} />
          </div>
        )}
        {isStartable(page) && (
          <dl className="pairs panel-pairs">
            <dt>Ready</dt>
            <dd>
              <a href={list && `#${list}`} title="To do, with nothing holding them up">
                {ready} {plural(ready, 'task')}
              </a>
            </dd>
          </dl>
        )}
      </section>
      <section>
        <h3>Plan</h3>
        <dl className="pairs panel-pairs">
          <dt>Status</dt>
          <dd ref={status}>
            <StatusControl live={live} turning={turning} anchor={status} />
          </dd>
          <dt>Priority</dt>
          <dd ref={priority}>
            {isClosed(page) ? (
              <PriorityMark value={page.priority} />
            ) : (
              <PriorityControl value={page.priority} of="this plan" save={(p) => saveNow(live, () => setPlanPriority(page.slug, p))} card={priority} />
            )}
          </dd>
        </dl>
      </section>
      <ReviewSection live={live} turning={turning} />
    </div>
  )
}

const plural = (n: number, word: string) => (n === 1 ? word : `${word}s`)
