import { CopyPrompt } from './CopyPrompt'
import { Bits, Html } from './Html'
import { blockersOf, headline, startPrompt, stateOf, workOf } from './needs'
import { isClosed, isDone, taskHref, type Page } from './plan'
import { isoMinute } from './time'

/** Where the plan stands: its status, its counts, what would get it going, and what's in progress. */
export function Summary({ page }: { page: Page }) {
  const tasks = workOf(page)
  const closedLine = isClosed(page) && (
    <p className="soft">
      <GoesOn page={page} /> To take it up again, pick it on the Plans page and choose Reopen.
    </p>
  )
  if (tasks.length + page.questions.length === 0) return closedLine || null
  const blockers = blockersOf(page).open
  const ready = tasks.filter((t) => stateOf(t) === 'ready').length
  const section = (title: string) => page.sections.find((s) => s.title === title)?.anchor
  const doing = tasks.filter((t) => t.status === 'in_progress')
  const lead = headline(page)
  return (
    <>
      {closedLine}
      <div className="cards">
        <Card n={`${tasks.filter(isDone).length} of ${tasks.length}`} label={`${plural(tasks.length, 'task')} completed`} to={section('Task List')} title="Completed or skipped" />
        <Card n={blockers} label={plural(blockers, 'blocker')} to={section('Blockers')} title="What waits on you, or on something outside this plan" />
        <Card n={ready} label={`${plural(ready, 'task')} ready`} to={section('Task List')} title="To do, with nothing holding them up" />
        <Card n={page.artifacts} label={plural(page.artifacts, 'artifact')} to={section('Artifacts')} title="The plan's files and web pages" />
      </div>
      {lead.length > 0 && (
        <p className="lead">
          <Bits bits={lead} />
        </p>
      )}
      {doing.length > 0 && (
        <>
          <h3>In progress</h3>
          <ul className="plain">
            {doing.map((t) => (
              <li key={t.slug}>
                <a href={taskHref(t)}>{t.slug}</a> <Html as="span" html={t.title_html} />
              </li>
            ))}
          </ul>
        </>
      )}
      {page.status === 'active' && tasks.some((t) => !isDone(t)) && (
        <CopyPrompt prompt={startPrompt(page)}>
          <span className="soft">To start an agent on this plan, paste this into a new session:</span>
        </CopyPrompt>
      )}
    </>
  )
}

/** The plan's status and when it was made and last changed, at the top right of the plan's page. */
export function PlanMeta({ page }: { page: Page }) {
  const tasks = workOf(page)
  const [cls, text] =
    page.status === 'completed'
      ? ['st-answered', 'Completed']
      : page.status === 'archived'
        ? ['st-closed', 'Archived']
        : tasks.length > 0 && tasks.every(isDone)
          ? ['st-you', 'Finished, not closed']
          : ['st-agent', 'Active']
  return (
    <div className="plan-meta">
      <span>Status</span>
      <span className={`st ${cls}`}>{text}</span>
      {page.created_at && (
        <>
          <span>Created</span>
          {page.created_time ? (
            <span title={page.created_time}>{isoMinute(page.created_time)}</span>
          ) : (
            <span title="gad has no time for it: the plan was stored from a file later">{page.created_at}</span>
          )}
        </>
      )}
      {page.updated_at && (
        <>
          <span>Updated</span>
          <span title={page.updated_at}>{isoMinute(page.updated_at)}</span>
        </>
      )}
    </div>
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

/** A count that links to its section. A plan with no artifacts has no section for them. */
const Card = ({ n, label, to, title }: { n: number | string; label: string; to?: string; title: string }) => (
  <a className="card" href={to && `#${to}`} title={title}>
    <strong>{n}</strong>
    <span>{label}</span>
  </a>
)
