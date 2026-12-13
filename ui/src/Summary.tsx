import { Pause } from 'lucide-react'
import { setPlanPriority } from './api'
import { CopyPrompt } from './CopyPrompt'
import { Bits, Html } from './Html'
import { blockersOf, headline, startPrompt, stateOf, workOf } from './needs'
import { saveNow, type Live } from './live'
import { machineHref, onMachine } from './machinesData'
import { isClosed, isDone, isPaused, taskHref, type Page, type Task } from './plan'
import { PriorityControl, PriorityMark } from './Priority'
import { isoMinute, when } from './time'

/** Where the plan stands: its status, its counts, what would get it going, and what's in progress. */
export function Summary({ page }: { page: Page }) {
  const tasks = workOf(page)
  const closedLine = (isClosed(page) && (
    <p className="soft">
      <GoesOn page={page} /> To take it up again, pick it on the Plans page and choose Reopen.
    </p>
  )) || (isPaused(page) && <Paused page={page} doing={tasks.filter((t) => t.status === 'in_progress')} />)
  if (tasks.length + page.questions.length === 0) {
    // Its tasks may be gone, but where they were worked on is still worth showing.
    if (page.workspaces.length === 0) return closedLine || null
    return (
      <>
        {closedLine}
        <Workspaces page={page} />
      </>
    )
  }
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
                {t.worked_in && (
                  <small className="soft">
                    {' '}
                    {[onMachine(t.worked_in.machine, t.worked_in.branch), `since ${when(t.worked_in.at)}`].filter(Boolean).join(', ')}
                  </small>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
      {page.workspaces.length > 0 && <Workspaces page={page} />}
      {page.status === 'active' && tasks.some((t) => !isDone(t)) && (
        <CopyPrompt prompt={startPrompt(page, location.origin)}>
          <span className="soft">To start an agent on this plan, paste this into a new session:</span>
        </CopyPrompt>
      )}
    </>
  )
}

/** What a paused plan says at the top of its summary: since when, what that means, and what an agent may still finish. */
function Paused({ page, doing }: { page: Page; doing: Task[] }) {
  return (
    <div className="paused-note">
      <p>
        <strong>Paused{page.paused_at && <span title={page.paused_at}> on {isoMinute(page.paused_at)}</span>}.</strong> It isn’t on the Blockers page, and agents don’t start its tasks. Its questions and comments still go to agents as
        usual.
      </p>
      {doing.length > 0 && (
        <p className="soft">
          {doing.length === 1 ? `Task ${doing[0].slug} is` : `Tasks ${doing.map((t) => t.slug).join(', ')} are`} in progress, so {doing.length === 1 ? 'its agent' : 'their agents'} may still finish{' '}
          {doing.length === 1 ? 'it' : 'them'}.
        </p>
      )}
    </div>
  )
}

/** Where agents worked on the plan, the latest first: each workspace's machine, folder and branch. */
function Workspaces({ page }: { page: Page }) {
  return (
    <>
      <h3>Workspaces</h3>
      <div className="scroll">
        <table className="workspaces">
          <thead>
            <tr>
              <th scope="col">Machine</th>
              <th scope="col">Folder</th>
              <th scope="col">Branch</th>
              <th scope="col">Last used</th>
            </tr>
          </thead>
          <tbody>
            {page.workspaces.map((w) => (
              <tr key={w.slug}>
                <td>{w.machine ? <a href={machineHref(w.machine)}>{w.machine.name}</a> : <span title="Used before gad kept machines">{w.host}</span>}</td>
                <td>
                  <code>{w.directory}</code>
                </td>
                <td>{w.branch ? <code>{w.branch}</code> : <span className="soft">detached</span>}</td>
                <td className="nowrap" title={w.last_at}>
                  {when(w.last_at)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  )
}

/** The plan's status and priority, and when it was made and last changed, at the top right of the plan's page. */
export function PlanMeta({ live }: { live: Live }) {
  const { page } = live
  const tasks = workOf(page)
  const [cls, text] =
    page.status === 'completed'
      ? ['st-answered', 'Completed']
      : page.status === 'archived'
        ? ['st-closed', 'Archived']
        : page.status === 'paused'
          ? ['st-paused', 'Paused']
          : tasks.length > 0 && tasks.every(isDone)
            ? ['st-you', 'Finished, not closed']
            : ['st-agent', 'Active']
  return (
    <div className="plan-meta">
      <span>Status</span>
      <span className={`st ${cls}`}>
        {page.status === 'paused' && <Pause />}
        {text}
      </span>
      <span>Priority</span>
      <span>
        {isClosed(page) ? (
          <PriorityMark value={page.priority} />
        ) : (
          <PriorityControl value={page.priority} of="this plan" save={(p) => saveNow(live, () => setPlanPriority(page.slug, p))} />
        )}
      </span>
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
      {page.tags && page.tags.length > 0 && (
        <>
          <span>Tags</span>
          <span className="plan-tags">
            {page.tags.map((t) => (
              <a key={t} className="plan-tag" href={`/?tags=${encodeURIComponent(t)}`} title={`The plans tagged ${t}`}>
                {t}
              </a>
            ))}
          </span>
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
