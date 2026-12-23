import { useState, type ReactNode } from 'react'
import { send } from './api'
import { Button, buttonLink } from './components/Button'
import { Bits, Html } from './Html'
import type { Live } from './live'
import { blockerHref, findTask, list, named } from './needs'
import { isDone, type Comment, type Page, type Task } from './plan'
import { runThatLeft } from './runs'
import { Reviewed } from './Stages'
import { conversation, newestFirst, withUndos } from './status.ts'
import { took, when } from './time'
import { UndoDialog } from './UndoDialog'

/** A blocker's Conversation: what the user and the agents wrote on it, newest first, with each reply under what it's
 * about, and beside them what agents changed, proposed or didn't change. run is
 * what an agent is doing about what the user wrote last. live, for the entries' buttons. */
export function Thread({ page, comments: all, run, live }: { page: Page; comments: Comment[]; run?: ReactNode; live?: Live }) {
  const comments = withUndos(conversation(all.filter((c) => c.kind !== 'raised'))) // From shows a raised one
  const last = comments.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')
  return (
    comments.length > 0 && (
      <section className="thread" aria-label="Conversation">
        {newestFirst(comments).map((c, i) => (c.entry ? <EntryBox key={c.id} c={c} reload={live?.reload} /> : <Said key={c.id || i} page={page} c={c} now={c === last} run={c === last && run} />))}
      </section>
    )
  )
}

const changes = (n: number) => `${n} ${n === 1 ? 'change' : 'changes'}`
const who = (actor: string) => (actor === 'user' || actor === 'human' ? 'You' : actor === 'agent' ? 'An agent' : actor === 'gad' ? 'gad' : 'Someone')

/** What an agent changed, proposed or didn't change, with what can still be done about it: Undo a change, Apply or
 * Discard a proposal. Its state is the change's or the request's now, so an undo made anywhere shows here. reload
 * shows the page as it is after one of those; without it there are no buttons. A plan's Conversation and a
 * request's both use it. */
export function EntryBox({ c, reload }: { c: Comment; reload?: () => Promise<void> | void }) {
  const e = c.entry!
  const [undoing, setUndoing] = useState(false)
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState(false) // applied or discarded, though the page didn't show it yet
  const [error, setError] = useState('')
  const undone = c.kind === 'changed' && e.undone_at !== ''
  const r = e.request
  const draft = c.kind === 'proposed' && r?.status === 'open' && r.step === 'draft' && !done
  const kind = { changed: 'Changed', proposed: 'Proposed', unchanged: 'No change', undone: 'Undone' }[c.kind as 'changed' | 'proposed' | 'unchanged' | 'undone']
  const title = {
    changed: e.elsewhere ? `${who(c.actor)} changed it elsewhere` : `An agent made ${changes(e.count)}`,
    proposed: `An agent proposed ${changes(e.count)}`,
    unchanged: 'An agent changed nothing',
    undone: `${who(e.undone_by)} undid ${changes(e.count)}`,
  }[c.kind as 'changed' | 'proposed' | 'unchanged' | 'undone']
  if (c.kind === 'undone')
    return (
      <section className="entry" aria-label={kind}>
        <header>
          <b>
            <span className="kind">{kind}</span>
            {title}
          </b>
          <span>{when(c.created_at)}</span>
        </header>
        <p>{e.count === 1 ? 'It is' : 'They are'} struck through below, in what the agent made.</p>
      </section>
    )
  async function act(what: 'apply' | 'discard') {
    setBusy(true)
    setError('')
    try {
      await send(`/api/requests/${encodeURIComponent(r!.slug)}/${what}`, { updated_at: r!.updated_at })
    } catch (err) {
      setError(`Not ${what === 'apply' ? 'applied' : 'discarded'}: ${(err as Error).message}`)
      setBusy(false)
      return
    }
    try {
      await reload?.()
    } catch {
      setError(`${what === 'apply' ? 'Applied' : 'Discarded'}, but the page didn't refresh: reload it to see what changed.`)
      setDone(true)
    }
    setBusy(false)
  }
  const proposal = c.kind === 'proposed' && r && !draft && !done && (
    <p className="soft">
      {r.status === 'done' ? 'Applied' : r.status === 'dropped' ? 'Discarded' : `Request ${r.slug} has it now`}:{' '}
      <a href={`/requests/${encodeURIComponent(r.slug)}`}>request {r.slug}</a>.
    </p>
  )
  return (
    <section id={`entry-${c.id}`} className={`entry${draft ? ' ask' : ''}`} aria-label={kind}>
      <header>
        <b>
          <span className={`kind${draft ? ' ask' : ''}`}>{kind}</span>
          {title}
        </b>
        <span>{when(c.created_at)}</span>
      </header>
      <Html html={c.body_html} className={undone ? 'taken-back' : undefined} />
      {undone && <p className="tag">undone at {when(e.undone_at)}</p>}
      {proposal}
      {error && (
        <p className="failed" role="alert">
          {error}
        </p>
      )}
      {reload && ((c.kind === 'changed' && !undone && e.id) || draft) && (
        <div className="actions">
          {c.kind === 'changed' ? (
            <Button className="bg-background" onClick={() => setUndoing(true)}>{e.count === 1 ? 'Undo it' : `Undo these ${e.count}`}</Button>
          ) : (
            <>
              <Button variant="go" disabled={busy} onClick={() => void act('apply')}>
                Apply
              </Button>
              <Button className="bg-background" disabled={busy} onClick={() => void act('discard')}>
                Discard
              </Button>
            </>
          )}
        </div>
      )}
      {undoing && (
        <UndoDialog
          changes={[e.id]}
          title={`Undo: ${title.replace(/^An agent made/, 'what an agent made,')}`}
          close={() => setUndoing(false)}
          done={() => {
            setUndoing(false)
            void reload?.()
          }}
        />
      )}
    </section>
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
            <a className={buttonLink('default', 'bg-background')} href={blockerHref(next.slug)}>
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
        <Head title={c.sent_back === 'other' ? 'You picked Something else instead' : c.kind === 'send_back' ? 'You sent it back' : c.kind === 'answer' ? 'You answered' : 'You wrote'} at={when(c.updated_at)} />
        <Html html={c.body_html} />
      </div>
    ) : (
      <div className={c.verdict === 'concern' || c.kind === 'raised' ? 'agent warn' : 'agent'}>
        <Head title={titleOf(c)} at={[when(c.created_at), c.started_at && `took ${took(c.started_at, c.created_at)}`].filter(Boolean).join(', ')} />
        <Html html={c.body_html} />
        <Reviewed work={runThatLeft(page.reviews, c.id)} />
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
    changed: 'An agent made changes',
    proposed: 'An agent proposed changes',
    unchanged: 'An agent changed nothing',
    undone: 'Undone',
  })[c.kind]
