import { CopyPrompt } from './CopyPrompt'
import { Bits, Html } from './Html'
import { blockersOf, headline, startPrompt, stateOf, workOf } from './needs'
import { isClosed, isDone, taskHref, type Page } from './plan'

/** Where the plan stands: its counts, what would get it going, and what's in progress. */
export function Summary({ page }: { page: Page }) {
  const tasks = workOf(page)
  if (tasks.length + page.questions.length === 0) return null
  const blockers = blockersOf(page).open
  const ready = tasks.filter((t) => stateOf(t) === 'ready').length
  const section = (title: string) => page.sections.find((s) => s.title === title)?.anchor
  const doing = tasks.filter((t) => t.status === 'in_progress')
  const lead = headline(page)
  return (
    <>
      <div className="cards">
        <Card n={`${tasks.filter(isDone).length} of ${tasks.length}`} label={`${plural(tasks.length, 'task')} completed`} to={section('Task List')} title="Completed or skipped" />
        <Card n={blockers} label={plural(blockers, 'blocker')} to={section('Blockers')} title="What waits on you, or on something outside this plan" />
        <Card n={ready} label={`${plural(ready, 'task')} ready`} to={section('Task List')} title="To do, with nothing holding them up" />
        <Card n={page.artifacts} label={plural(page.artifacts, 'artifact')} to={section('Artifacts')} title="The plan's files and web pages" />
      </div>
      {isClosed(page) && (
        <p className="lead">
          This plan is {page.status}. <GoesOn page={page} />
        </p>
      )}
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
