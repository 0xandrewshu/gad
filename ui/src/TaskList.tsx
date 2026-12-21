import { setTaskPriority } from './api'
import { DataTable, type Column } from './components/DataTable'
import { TaskIcon } from './components/icons'
import { Bits, Html } from './Html'
import { needsOf, STATE, stateIn } from './needs'
import { saveNow, type Live } from './live'
import { isClosed, taskHref, type Page, type Task, type WorkedIn } from './plan'
import { PriorityControl, PriorityMark } from './Priority'
import { when } from './time'

/** The Task List's table. The last column is worked out, and then the task's own Brief comments. It opens on the page of the
 * task that the address names. */
export function TaskList({ live, anchor }: { live: Live; anchor: string }) {
  const { page } = live
  const columns: Column<Task>[] = [
    { key: 'number', label: '#', primary: true, cell: (t) => (t.breakdown.length > 0 ? <a href={taskHref(t)}>{t.slug}</a> : t.slug) },
    { key: 'task', label: 'Task', cell: (t) => <Html as="span" html={t.title_html} /> },
    {
      key: 'status',
      label: 'Status',
      cell: (t) => (
        <span className={`task-state is-${stateIn(page, t)}`}>
          <TaskIcon state={stateIn(page, t)} />
          {STATE[stateIn(page, t)].label}
        </span>
      ),
    },
    { key: 'priority', label: 'Priority', cell: (t) => <TaskPriority live={live} task={t} /> },
    { key: 'needs', label: 'What it needs', cell: (t) => <Needs page={page} task={t} /> },
  ]
  return (
    <DataTable
      className="task-list"
      of={['task', 'tasks']}
      at={anchor}
      columns={columns}
      groups={page.phases.map((p) => ({ key: p.slug, heading: <Html as="span" html={p.title_html} />, rows: p.tasks }))}
      rowKey={(t) => t.slug}
      rowProps={(t) => ({ id: t.anchor })}
    />
  )
}

/** A task's priority, changed in place. A closed plan's tasks keep theirs. */
const TaskPriority = ({ live, task: t }: { live: Live; task: Task }) =>
  isClosed(live.page) || t.kind !== 'task' || !t.priority ? (
    <PriorityMark value={t.priority} />
  ) : (
    <PriorityControl value={t.priority} of={`task ${t.slug}`} save={(p) => saveNow(live, () => setTaskPriority(live.page.slug, t.slug, p))} />
  )

function Needs({ page, task: t }: { page: Page; task: Task }) {
  const needs = needsOf(page, t)
  return (
    <>
      {needs.length > 0 && (
        <div>
          <Bits bits={needs} />
        </div>
      )}
      {t.comments_html && <Html html={t.comments_html} />}
      {t.links_html && <Html className="arts" html={t.links_html} />}
      {t.worked_in && <Worked w={t.worked_in} done={t.status === 'completed'} />}
    </>
  )
}

/** When and where the task was finished, or started: the machine, then the branch and commit, with the checkout, host and
 * session in its tooltip. A task from before gad kept these shows what there is. */
function Worked({ w, done }: { w: WorkedIn; done: boolean }) {
  const where = [w.branch, w.commit?.slice(0, 7)].filter(Boolean).join(' · ')
  const who = [w.directory && `in ${w.directory}`, w.host && `on ${w.host}`, w.session && `by ${w.session}`].filter(Boolean).join(' ')
  return (
    <div className="worked" title={who || undefined}>
      {done ? 'Finished' : 'Started'} {when(w.at)}
      {w.machine && ` on ${w.machine.name}`}
      {where && <>: <code>{where}</code></>}
    </div>
  )
}
