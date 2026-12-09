import type { ReactNode } from 'react'
import { Bits, Html } from './Html'
import { blockerHref, findTask, list, named } from './needs'
import { isDone, type Comment, type Page, type Task } from './plan'
import { newestFirst } from './status.ts'
import { took, when } from './time'

/** What the user and the agents wrote on a blocker, newest first, with each reply under what it's about.
 * run is what an agent is doing about what the user wrote last. */
export function Thread({ page, comments: all, run }: { page: Page; comments: Comment[]; run?: ReactNode }) {
  const comments = all.filter((c) => c.kind !== 'raised') // From shows it
  const last = comments.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')
  return (
    comments.length > 0 && (
      <section className="thread" aria-label="What you and the agents wrote">
        {newestFirst(comments).map((c, i) => (
          <Said key={c.id || i} page={page} c={c} now={c === last} run={c === last && run} />
        ))}
      </section>
    )
  )
}

/** Above a question that a check filed: which answer it was about. */
export function From({ page, comments }: { page: Page; comments: Comment[] }) {
  const c = comments.find((c) => c.kind === 'raised')
  const t = c && findTask(page, c.questions[0])
  return (
    t && (
      <section className="agent warn from">
        <Head title="This question came from a check" at={when(c.created_at)} />
        <p>
          An agent checked your answer to <Question t={t} /> and found this left open.
        </p>
      </section>
    )
  )
}

const Question = ({ t }: { t: Task }) => (
  <a href={blockerHref(t.slug)}>
    {t.slug} <Html as="span" html={t.question!.title_html} />
  </a>
)

/** The questions that a check filed, and what they hold up. */
function Raised({ page, c, now }: { page: Page; c: Comment; now: boolean }) {
  const questions = c.questions.map((n) => findTask(page, n)).filter((t) => t !== undefined)
  const next = questions.find((t) => !isDone(t))
  const held = [...new Set(questions.filter((t) => !isDone(t)).flatMap((t) => t.question!.holds))].map((n) => findTask(page, n)).filter((t) => t !== undefined).filter((t) => !isDone(t))
  if (questions.length === 0) return null
  return (
    <>
      <ul>
        {questions.map((t) => (
          <li key={t.slug}>
            New question: <Question t={t} />
            {isDone(t) && ' (answered)'}
          </li>
        ))}
      </ul>
      {next && now && (
        <>
          <p>
            Your answer still counts.
            {held.length > 0 && (
              <>
                {' '}
                <Bits bits={list(held.map(named))} /> also {held.length > 1 ? 'wait' : 'waits'} for the new {questions.length > 1 ? 'questions' : 'question'}.
              </>
            )}
          </p>
          <div className="actions">
            <a className="btn" href={blockerHref(next.slug)}>
              Answer {next.slug}
            </a>
          </div>
        </>
      )}
    </>
  )
}

/** now is whether it's what the user wrote last, or a reply to that. */
const Said = ({ page, c, now, run }: { page: Page; c: Comment; now: boolean; run?: ReactNode }) => (
  <>
    {c.actor === 'user' ? (
      <div className="saved said">
        <Head title={c.kind === 'send_back' ? 'You sent it back' : c.kind === 'answer' ? 'You answered' : 'You wrote'} at={when(c.updated_at)} />
        <Html html={c.body_html} />
      </div>
    ) : (
      <div className={c.verdict === 'concern' || c.kind === 'raised' ? 'agent warn' : 'agent'}>
        <Head title={titleOf(c)} at={[when(c.created_at), c.started_at && `took ${took(c.started_at, c.created_at)}`].filter(Boolean).join(', ')} />
        <Html html={c.body_html} />
        {c.kind === 'review' && <Raised page={page} c={c} now={now} />}
      </div>
    )}
    {(c.replies.length > 0 || run) && (
      <div className="reply">
        {run}
        {newestFirst(c.replies).map((r) => (
          <Said key={r.id} page={page} c={r} now={now} />
        ))}
      </div>
    )}
  </>
)

const Head = ({ title, at }: { title: ReactNode; at: string }) => (
  <header>
    <b>{title}</b>
    {at && <span>{at}</span>}
  </header>
)

const titleOf = (c: Comment) =>
  ({
    rewrite: 'An agent rewrote this question',
    review: c.verdict !== 'concern' ? 'Checked: nothing to change' : c.questions.length === 0 ? 'The check has a concern' : c.questions.length === 1 ? 'The check raised a question' : 'The check raised questions',
    raised: 'This question came from a check',
    answer: 'An agent answered',
    send_back: 'An agent sent it back',
    comment: 'An agent wrote',
  })[c.kind]
