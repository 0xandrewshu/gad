import { useEffect, useRef, useState, type ReactNode } from 'react'
import { goesBack, inTheWay, type Undone } from './activityData'
import { AskAgent } from './Activity'
import { Clock } from './Agents'
import { send, undo, useGet } from './api'
import {
  changeText,
  groups,
  KIND_DOES,
  lastChecks,
  parseAnswer,
  parseIssue,
  requestPath,
  statusOf,
  turnOf,
  type Issue,
  type Listed,
  type RequestPage,
} from './requestsData'
import { Stale } from './Stale'
import { when } from './time'
import { TopBar } from './TopBar'

const WIDE = 1200 // px: both sidebars fit beside the request
const NARROW = 820 // px: under this, a sidebar covers the page

/** What the user asked gad to do with their plans, checked by an agent that can only read.
 * It looks like the Blockers tab: the requests on the left by whose turn it is, one in the middle, and what it does on
 * the right. */
export function Requests({ number }: { number?: string }) {
  const list = useGet<{ requests: Listed[] }>('/api/requests')
  const all = list.data?.requests
  const [at, setAt] = useState(number)
  const shown = at ?? (all && groups(all)[0]?.[1][0]?.slug)
  const [left, setLeft] = useState(() => innerWidth >= NARROW)
  const [right, setRight] = useState(() => innerWidth >= WIDE)
  useEffect(() => {
    const back = () => setAt(location.pathname.match(/^\/requests\/([^/]+)$/)?.[1])
    addEventListener('popstate', back)
    return () => removeEventListener('popstate', back)
  }, [])
  function go(slug: string) {
    history.pushState(null, '', requestPath(slug))
    setAt(slug)
    if (innerWidth < NARROW) setLeft(false)
    document.querySelector<HTMLElement>('#request-title')?.focus({ preventScroll: true })
  }
  function side(which: 'left' | 'right', on: boolean) {
    ;(which === 'left' ? setLeft : setRight)(on)
    if (on && innerWidth < WIDE) (which === 'left' ? setRight : setLeft)(false)
  }
  return (
    <>
      <TopBar at="requests" />
      <div className={`plan blockers-tab requests${left ? ' with-left' : ''}${right ? ' with-right' : ''}`}>
        <button type="button" className="rail rail-left" aria-label="Show requests" onClick={() => side('left', true)}>
          Requests
        </button>
        <nav className="side side-left" aria-label="Requests">
          <div className="side-head">
            <strong>Requests</strong>
            <button type="button" aria-label="Hide requests" onClick={() => side('left', false)}>
              Hide
            </button>
          </div>
          {all && <List all={all} at={shown} go={go} />}
          {all && <SubmitBox all={all} />}
        </nav>
        <main className="page">
          {!all ? (
            list.error ? (
              <p role="alert">Can't load the requests: {list.error}</p>
            ) : (
              <p>Loading…</p>
            )
          ) : !shown ? (
            <Empty />
          ) : (
            <One key={shown} slug={shown} all={all} go={go} />
          )}
          {all && <Stale error={list.error} copy={list.copy} />}
        </main>
        <button type="button" className="rail rail-right" aria-label="Show about this request" onClick={() => side('right', true)}>
          About this request
        </button>
        <nav className="side side-right" aria-label="About this request">
          <div className="side-head">
            <strong>About this request</strong>
            <button type="button" aria-label="Hide about this request" onClick={() => side('right', false)}>
              Hide
            </button>
          </div>
          {shown && <AboutBox slug={shown} />}
        </nav>
      </div>
    </>
  )
}

const Empty = () => (
  <>
    <h2>No requests yet</h2>
    <p>
      To close, archive, combine or spin off plans, pick them on the <a href="/">Plans page</a>. An agent checks each request first, and gad makes the
      changes.
    </p>
  </>
)

function List({ all, at, go }: { all: Listed[]; at?: string; go: (s: string) => void }) {
  return groups(all).map(([title, items]) => (
    <section key={title}>
      <h3>{title}</h3>
      {items.map((r) => {
        const [mark, text] = statusOf(r)
        return (
          <a
            key={r.slug}
            className="pick"
            href={requestPath(r.slug)}
            aria-current={r.slug === at ? 'true' : undefined}
            onClick={(e) => {
              e.preventDefault()
              go(r.slug)
            }}
          >
            <span className="num">{r.slug}</span>
            <span>{r.title}</span>
            <small className={`st st-${turnOf(r)}`}>
              <i>{mark}</i>
              <span>{text}</span>
            </small>
          </a>
        )
      })}
    </section>
  ))
}

/** "Submit to agent": the requests whose issues all have an answer, and those whose check failed. */
function SubmitBox({ all }: { all: Listed[] }) {
  const ready = all.filter((r) => turnOf(r) === 'submit')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function go() {
    setBusy(true)
    setError('')
    const failed: string[] = []
    for (const r of ready) {
      await send(`/api/requests/${r.slug}/${r.status === 'failed' ? 'retry' : 'submit'}`, {}).catch((err: Error) =>
        failed.push(`${r.slug}: ${err.message}`),
      )
    }
    setError(failed.join('\n'))
    setBusy(false)
  }
  return (
    <section className="send">
      <h3>Agents</h3>
      {error && <p className="failed">{error}</p>}
      <button type="button" className="btn go" disabled={!ready.length || busy} onClick={go}>
        Submit to agent
      </button>
      <small>
        {ready.length
          ? `Sends ${ready.length}: ${ready.map((r) => (r.status === 'failed' ? `check ${r.slug} again` : `go ahead with ${r.slug}`)).join(' and ')}. Uses your Claude plan's limits.`
          : 'Nothing new to submit.'}
      </small>
    </section>
  )
}

function One({ slug, all, go }: { slug: string; all: Listed[]; go: (s: string) => void }) {
  const { data, error, set } = useGet<RequestPage>(`/api/requests/${slug}`)
  const [undoing, setUndoing] = useState(false)
  const [said, setSaid] = useState('')
  if (!data)
    return error ? (
      <p role="alert">
        Can't load request {slug}: {error}
      </p>
    ) : (
      <p>Loading…</p>
    )
  const r = data.request
  const listed: Listed = { ...r, issues: data.issues.length, open: data.open }
  const [mark, text] = statusOf(listed, data.undone_by)
  const order = groups(all).flatMap(([, items]) => items)
  const i = order.findIndex((x) => x.slug === slug)
  const asking = r.status === 'waiting'
  async function act(what: 'cancel' | 'retry') {
    setSaid('')
    try {
      set(await send<RequestPage>(`/api/requests/${slug}/${what}`, {}), 'saved')
    } catch (err) {
      setSaid((err as Error).message)
    }
  }
  const checked = lastChecks(data.comments)
  const summary = checked.find((c) => c.body.startsWith('**Summary**'))
  const checks = checked.filter((c) => c !== summary)
  const steps = data.comments.filter((c) => c.kind === 'step')
  return (
    <>
      <h2 id="request-title" tabIndex={-1}>
        {r.title}
      </h2>
      <p className="soft turn">
        <span>
          Request {r.slug}. Asked {when(r.created_at)}
          {r.check_only && ', to check only'}
        </span>
        <span className={`st st-${data.undone_by ? 'closed' : turnOf(listed)}`}>
          {mark} {text}
          {r.status === 'checking' && !r.proposal && (
            <>
              {' '}
              <Clock since={r.updated_at} />
            </>
          )}
        </span>
      </p>
      {summary && (
        <p className="lead">
          <Md text={summary.body.replace(/^\*\*Summary\*\*\s*/, '')} />
        </p>
      )}
      {r.body && (
        <p>
          <span className="soft">You wrote:</span> {r.body}
        </p>
      )}
      {r.status === 'failed' && <p className="failed">{r.error}. Nothing has changed. Submit it again to try once more.</p>}
      {r.status === 'queued' && (
        <p className="lead">gad runs a few agents at a time, and starts this one when there's room. Nothing has been checked or changed yet.</p>
      )}
      {r.status === 'checking' && (
        <p className="lead">
          {data.issues.length
            ? 'Your answers are with an agent. It checks again, since the plan may have changed. If it finds nothing new, gad makes the changes.'
            : "An agent is checking this. It can read the plans and the code, but can't change anything. If it finds no issue, gad makes the changes."}
        </p>
      )}
      {data.undone_by && (
        <p className="saved">
          Undone by{' '}
          <a href={requestPath(data.undone_by)} onClick={(e) => (e.preventDefault(), go(data.undone_by))}>
            request {data.undone_by}
          </a>
          . To get it back, undo that one.
        </p>
      )}
      {data.undo_asked && (
        <p className="saved">
          You asked to undo this, in{' '}
          <a href={requestPath(data.undo_asked)} onClick={(e) => (e.preventDefault(), go(data.undo_asked))}>
            request {data.undo_asked}
          </a>
          . Nothing has changed yet.
        </p>
      )}
      {asking && (
        <>
          {data.issues.map((x) => (
            <IssueForm key={x.id} slug={slug} issue={x} saved={(p) => set(p, 'saved')} />
          ))}
          <div className="state" role="status">
            <p className="soft">
              {data.open
                ? 'Clicking an option saves it. Nothing has changed in the plan yet.'
                : 'Saved. It goes ahead when you submit it to the agent, on the left.'}
            </p>
          </div>
        </>
      )}
      {!asking && data.issues.length > 0 && <Answered issues={data.issues} />}
      {checks.length > 0 && (
        <>
          <h3>{asking ? 'What else the agent checked' : 'What the agent checked'}</h3>
          <ul className="checks">
            {checks.map((c) => {
              const [head, ...rest] = c.body.split('\n\n')
              return (
                <li key={c.id}>
                  <span>{c.verdict === 'fix' ? '🔧' : '✅'}</span>
                  <span>
                    <Md text={head} />
                  </span>
                  {rest.length > 0 && (
                    <small>
                      <Md text={rest.join(' ')} />
                    </small>
                  )}
                </li>
              )
            })}
          </ul>
        </>
      )}
      {steps.length > 0 && (
        <>
          <h3>What gad did</h3>
          <ul>
            {steps.map((s) => (
              <li key={s.id}>
                <Md text={s.body} />
              </li>
            ))}
          </ul>
        </>
      )}
      {said && <p className="failed">{said}</p>}
      <div className="actions">
        {(r.status === 'queued' || r.status === 'checking' || r.status === 'waiting' || r.status === 'failed') && (
          <button type="button" className="btn" onClick={() => act('cancel')}>
            Cancel the request
          </button>
        )}
        {r.status === 'done' && !data.undone_by && !data.undo_asked && data.changes.length > 0 && (
          <button type="button" className="btn" onClick={() => setUndoing(true)}>
            Undo
          </button>
        )}
        {steps.length > 0 && (
          <a className="btn" href="/activity">
            Show in Activity
          </a>
        )}
      </div>
      <nav className="actions steps" aria-label="Previous and next request">
        {(
          [
            [-1, '← Previous'],
            [1, 'Next →'],
          ] as const
        ).map(([d, label]) => (
          <button key={d} type="button" className="btn" disabled={!order[i + d]} onClick={() => go(order[i + d].slug)}>
            {label}
          </button>
        ))}
      </nav>
      {undoing && <UndoRequest page={data} close={() => setUndoing(false)} done={(n) => (setUndoing(false), go(n))} />}
    </>
  )
}

/** One issue: its options to click, and a comment, each saved as it's made. */
function IssueForm({ slug, issue, saved }: { slug: string; issue: Issue; saved: (p: RequestPage) => void }) {
  const q = parseIssue(issue.body)
  const had = issue.answer ? parseAnswer(issue.answer.body, q.options) : { key: '', comment: '' }
  const [pick, setPick] = useState(had.key)
  const [comment, setComment] = useState(had.comment)
  const [error, setError] = useState('')
  const id = `issue-${issue.id}`
  async function save(option: string, words: string) {
    if (!option && !words.trim()) return
    setError('')
    try {
      saved(await send<RequestPage>(`/api/requests/${slug}/issues/${issue.id}/answer`, { option, comment: words }))
    } catch (err) {
      setError((err as Error).message)
    }
  }
  return (
    <section className="issue" aria-labelledby={id}>
      <h3 id={id}>
        <Md text={q.title} />
      </h3>
      {q.text.map((t, i) => (
        <p key={i}>
          <Md text={t} />
        </p>
      ))}
      {q.options.length > 0 && (
        <fieldset className="options" aria-labelledby={id}>
          {q.options.map((o) => (
            <label key={o.key} className="option">
              <input
                type="radio"
                name={id}
                value={o.key}
                checked={pick === o.key}
                onChange={() => {
                  setPick(o.key)
                  save(o.key, comment)
                }}
              />
              <b>
                {o.key}: <Md text={o.text} />
                {o.key === q.recommended && <em>Agent recommends</em>}
                {issue.answer && had.key === o.key && <em className="ok">Saved</em>}
              </b>
            </label>
          ))}
        </fieldset>
      )}
      <h4>
        <label htmlFor={`${id}-c`}>{q.options.length ? 'Comments' : 'Your answer'}</label>
      </h4>
      <textarea
        id={`${id}-c`}
        value={comment}
        placeholder={q.options.length ? 'Add a condition or anything the agent should know (optional)' : 'Answer in your own words'}
        onChange={(e) => setComment(e.target.value)}
        onBlur={() => comment.trim() !== had.comment && save(pick, comment)}
      />
      {!q.options.length && issue.answer && <p className="soft">Saved.</p>}
      {error && <p className="failed">{error}</p>}
    </section>
  )
}

/** The issues of a request that's past them, with the answers. */
const Answered = ({ issues }: { issues: Issue[] }) => (
  <>
    <h3>What you were asked</h3>
    <ul>
      {issues.map((x) => (
        <li key={x.id}>
          <Md text={parseIssue(x.body).title} /> <span className="soft">You answered:</span> {x.answer ? <Md text={x.answer.body} /> : 'nothing'}
        </li>
      ))}
    </ul>
  </>
)

/** The right sidebar: what the request does, and its plans. */
function AboutBox({ slug }: { slug: string }) {
  const { data } = useGet<RequestPage>(`/api/requests/${slug}`)
  if (!data) return null
  const r = data.request
  const changes = r.proposal?.changes ?? []
  const finished = r.status === 'done' || r.status === 'cancelled'
  const heading =
    r.status === 'done'
      ? 'What gad did'
      : r.status === 'checked'
        ? 'What gad would do'
        : data.issues.length && r.status === 'waiting'
          ? "Once you've answered"
          : 'If there are no issues'
  const lines: ReactNode[] = changes.length ? changes.map(changeText) : KIND_DOES[r.kind]
  return (
    <div className="about">
      {r.status !== 'cancelled' && (
        <section>
          <h3>{heading}</h3>
          <ol>
            {lines.map((l, i) => (
              <li key={i}>{l}</li>
            ))}
          </ol>
          {!finished && <p className="soft">All of it at once, or none of it.</p>}
        </section>
      )}
      {!finished && (
        <section>
          <h3>Change your mind?</h3>
          <p>You can undo it afterwards, here or in Activity. Later work stays.</p>
        </section>
      )}
      <section>
        <h3>{r.plans.length > 1 ? 'Plans' : 'Plan'}</h3>
        {r.plans.map((p) => (
          <p key={p.plan_id}>
            <a href={`/plans/${encodeURIComponent(p.plan_slug)}`}>{p.plan_slug}</a>
          </p>
        ))}
      </section>
      {r.tasks.length > 0 && (
        <section>
          <h3>Tasks</h3>
          <p>{r.tasks.map((t) => t.task_slug).join(', ')}</p>
        </section>
      )}
    </div>
  )
}

/** Undo of all that a request changed: what goes back, or what's in the way. */
function UndoRequest({ page, close, done }: { page: RequestPage; close: () => void; done: (request: string) => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [preview, setPreview] = useState<Undone>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const r = page.request
  const body = {
    changes: page.changes,
    title: `Undo: request ${r.slug}, ${r.title.replace(':', '')}`,
  }
  useEffect(() => {
    dialog.current?.showModal()
    undo({ ...body, dry_run: true }).then(setPreview, (err: Error) => setError(err.message))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, for what was asked
  }, [])
  async function go() {
    setBusy(true)
    setError('')
    try {
      const u = await undo({ ...body, dry_run: false })
      done(u.request?.slug ?? r.slug)
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  const inWay = preview?.conflicts ?? []
  return (
    <dialog ref={dialog} aria-labelledby="undo-title" onClose={close} className="undo">
      <h2 id="undo-title">{body.title}</h2>
      {!preview && !error && <p>Checking what would change…</p>}
      {inWay.length > 0 && (
        <>
          <h3>⚠️ Later work is in the way</h3>
          <ul>
            {inWay.map((c) => (
              <li key={c.entity + c.row_id + (c.field ?? '')}>{inTheWay(c)}</li>
            ))}
          </ul>
          <AskAgent preview={preview!} changes={body.changes} title={body.title} />
        </>
      )}
      {preview?.result && (
        <>
          <h3>What goes back</h3>
          <ul>
            {preview.result.rows.map((x) => (
              <li key={x.entity + x.row_id}>{goesBack(x)}</li>
            ))}
          </ul>
          <p className="soft">Nothing is in the way, so gad does it at once, with no agent. The undo is a request of its own.</p>
        </>
      )}
      {error && <p className="failed">{error}</p>}
      <div className="actions">
        {preview?.result && (
          <button type="button" className="btn go" disabled={busy} onClick={go}>
            Undo
          </button>
        )}
        <button type="button" className="btn" onClick={() => dialog.current?.close()}>
          Cancel
        </button>
      </div>
    </dialog>
  )
}

/** A line of a check's markdown: **bold** and `code`. */
function Md({ text }: { text: string }) {
  return text
    .split(/(\*\*[^*]+\*\*|`[^`]+`)/)
    .map((s, i) =>
      s.startsWith('**') && s.endsWith('**') && s.length > 4 ? (
        <b key={i}>{s.slice(2, -2)}</b>
      ) : s.startsWith('`') && s.endsWith('`') && s.length > 2 ? (
        <code key={i}>{s.slice(1, -1)}</code>
      ) : (
        s
      ),
    )
}
