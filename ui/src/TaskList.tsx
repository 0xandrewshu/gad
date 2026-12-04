import { Bits, Html } from './Html'
import { blockerHref, labelOf, needsOf, STATE, stateOf } from './needs'
import { taskHref, type Page, type Task } from './plan'

/** The Task List's table. The last column is worked out, and then the task's own Brief comments. */
export const TaskList = ({ page }: { page: Page }) => (
  <div className="scroll">
    <table className="task-list">
      <thead>
        <tr>
          <th scope="col">#</th>
          <th scope="col">Task</th>
          <th scope="col">Status</th>
          <th scope="col">Priority</th>
          <th scope="col">What it needs</th>
        </tr>
      </thead>
      {page.phases.map((p) => (
        <tbody key={p.slug}>
          <tr>
            <th className="phase" colSpan={5} scope="rowgroup">
              <Html as="span" html={p.title_html} />
            </th>
          </tr>
          {p.tasks.map((t) => (
            <Row key={t.slug} page={page} task={t} />
          ))}
        </tbody>
      ))}
    </table>
  </div>
)

function Row({ page, task: t }: { page: Page; task: Task }) {
  const state = stateOf(t)
  const needs = needsOf(page, t)
  return (
    <tr id={t.anchor}>
      <td>{t.breakdown.length > 0 ? <a href={taskHref(t)}>{t.slug}</a> : t.slug}</td>
      <td>
        {t.question && <strong>Decision: </strong>}
        <Html as="span" html={t.question?.title_html ?? t.title_html} />
      </td>
      <td>{state === 'you' ? <a className="tag" href={blockerHref(t.slug)}>Needs you</a> : `${STATE[state].mark} ${labelOf(t)}`}</td>
      <td>{t.priority[0].toUpperCase() + t.priority.slice(1)}</td>
      <td>
        {state === 'you' && <a href={blockerHref(t.slug)}>Answer</a>}
        {needs.length > 0 && (
          <div>
            <Bits bits={needs} />
          </div>
        )}
        {t.comments_html && <Html html={t.comments_html} />}
        {t.links_html && <Html className="arts" html={t.links_html} />}
      </td>
    </tr>
  )
}
