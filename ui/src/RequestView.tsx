import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { goesBack, inTheWay, type Undone } from './activityData'
import { AskAgent } from './Activity'
import { Clock, Coded } from './Agents'
import { get, send, undo, useGet, type SetData } from './api'
import { Columns, startOpen, type Open } from './Columns'
import { Html } from './Html'
import {
  agentLine,
  cards,
  changeText,
  drafted,
  KIND_DOES,
  lastChecks,
  parseAnswer,
  answerCall,
  CLARIFY,
  NEW,
  outsideHref,
  parseIssue,
  requestPath,
  statusOf,
  turnOf,
  type BlockerGroup,
  type Listed,
  type PageArtifact,
  type Request,
  type RequestAgent,
  type RequestBlocker,
  type RequestPage,
  WORDS,
} from './requestsData'
import { Stale } from './Stale'
import { problemText } from './status'
import { useStickyHead } from './stickyHead'
import { when } from './time'
import { TopBar } from './TopBar'

/** A request's own page: its Request tab, with the Summary, the
 * conversation, its blockers and its artifacts, and its Blockers tab. */
export function RequestView({ number, tab }: { number: string; tab: 'request' | 'blockers' }) {
  const { data, error, set } = useGet<RequestPage>(`/api/requests/${encodeURIComponent(number)}`)
  const [open, setOpen] = useState(startOpen)
  const head = useStickyHead()
  useEffect(() => {
    if (data) document.title = `${data.request.title} · gad`
  }, [data])
  const crumb = (
    <p className="crumb">
      <a href="/requests">Requests</a> / {number}
    </p>
  )
  if (!data)
    return (
      <>
        <TopBar at="requests" />
        <main className="page">
          {crumb}
          {error ? (
            <p role="alert">
              Can't load request {number}: {error}
            </p>
          ) : (
            <p>Loading…</p>
          )}
        </main>
      </>
    )
  const n = data.request.blockers?.length ?? 0
  return (
    <>
      <TopBar at="requests" />
      <header className="plan-head" ref={head}>
        {crumb}
        <h1>{data.request.title}</h1>
        <AgentStatus number={number} status={data.request.status} />
        <nav className="tabs" aria-label="Views of this request">
          <a href={requestPath(number)} aria-current={tab === 'request' ? 'page' : undefined}>
            Request
          </a>
          {n > 0 && (
            <a href={`${requestPath(number)}/blockers`} aria-current={tab === 'blockers' ? 'page' : undefined}>
              Blockers{data.counts.blockers > 0 && ` (${data.counts.blockers})`}
            </a>
          )}
        </nav>
      </header>
      {tab === 'blockers' && n > 0 ? (
        <BlockersTab data={data} set={set} open={open} setOpen={setOpen} />
      ) : (
        <Columns
          open={open}
          setOpen={setOpen}
          className="request-tab"
          left={{ label: 'Contents', content: <Contents data={data} /> }}
          right={{ label: 'About this request', content: <AboutBox data={data} /> }}
        >
          <RequestTab data={data} set={set} />
        </Columns>
      )}
      <Stale error={error} />
    </>
  )
}

function Contents({ data }: { data: RequestPage }) {
  const own = data.groups.filter((g) => g.key !== 'outside').flatMap((g) => g.blockers)
  return (
    <div className="contents">
      <a href="#summary">Summary</a>
      <a href="#conversation">Conversation</a>
      {data.groups.length > 0 && <a href="#blockers">Blockers</a>}
      {own.length > 0 && (
        <div className="contents-phases">
          {own.map((b) => (
            <a key={b.id} href={`${requestPath(data.request.slug)}/blockers#${b.slug}`} title={b.title}>
              {b.slug}. {b.title}
            </a>
          ))}
        </div>
      )}
      {data.artifacts.length > 0 && <a href="#artifacts">Artifacts</a>}
    </div>
  )
}

function RequestTab({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  return (
    <>
      <section>
        <h2 id="summary">Summary</h2>
        <SummaryPart data={data} set={set} />
      </section>
      <section>
        <h2 id="conversation">Conversation</h2>
        <Conversation data={data} set={set} />
      </section>
      {data.groups.length > 0 && (
        <section>
          <h2 id="blockers">Blockers</h2>
          {data.groups.map((g) => (
            <Group key={g.key} slug={data.request.slug} group={g} draft={data.request.check_only} />
          ))}
        </section>
      )}
      {data.artifacts.length > 0 && (
        <section>
          <h2 id="artifacts">Artifacts</h2>
          <Artifacts slug={data.request.slug} artifacts={data.artifacts} />
        </section>
      )}
    </>
  )
}

/** The cards, the lead line, and what the user can do now: apply or discard the drafts, submit, try again, cancel, undo. */
function SummaryPart({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const [undoing, setUndoing] = useState(false)
  const [said, setSaid] = useState('')
  const [busy, setBusy] = useState(false)
  const r = data.request
  const listed: Listed = { ...r, issues: data.issues.length, open: data.open }
  const [mark, text] = statusOf(listed, data.undone_by)
  const draft = drafted(r)
  const waitingDraft = r.status === 'waiting' && r.check_only
  async function act(what: string) {
    setSaid('')
    setBusy(true)
    try {
      // Apply and discard name the drafts this page shows, by the request's updated_at: drafts a later check put in their
      // place aren't changed by them.
      set(await send<RequestPage>(`/api/requests/${r.slug}/${what}`, { updated_at: r.updated_at }), 'saved')
    } catch (err) {
      setSaid((err as Error).message)
    }
    setBusy(false)
  }
  const checked = lastChecks(data.comments).filter((c) => !c.body.startsWith('**Summary**'))
  const steps = data.comments.filter((c) => c.kind === 'step')
  return (
    <>
      <p className="soft turn">
        <span>
          Request {r.slug}, asked {when(r.created_at)}
          {r.check_only && ', as a draft'}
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
      <div className="cards">
        {cards(data.counts).map((c) => (
          <a key={c.text} className="card" href={c.href}>
            <strong>{c.n}</strong>
            <span>{c.text}</span>
          </a>
        ))}
      </div>
      <p className="lead">{data.lead}</p>
      {r.status === 'failed' && r.error && <p className="failed">{r.error}. Nothing has changed.</p>}
      {data.undone_by && (
        <p className="saved">
          Undone by <a href={requestPath(data.undone_by)}>request {data.undone_by}</a>. To get it back, undo that one.
        </p>
      )}
      {data.undo_asked && (
        <p className="saved">
          You asked to undo this, in <a href={requestPath(data.undo_asked)}>request {data.undo_asked}</a>. Nothing has changed yet.
        </p>
      )}
      {said && <p className="failed">{said}</p>}
      <div className="actions">
        {(draft || waitingDraft) && (
          <>
            <button type="button" className="btn go" disabled={busy || !draft} title={draft ? undefined : 'Answer the blockers first'} onClick={() => act('apply')}>
              Apply the drafts
            </button>
            <button type="button" className="btn" disabled={busy} onClick={() => (draft ? act('discard') : act('cancel'))}>
              Discard the drafts
            </button>
          </>
        )}
        {r.status === 'waiting' && data.counts.blockers === 0 && (
          <button type="button" className="btn go" disabled={busy} onClick={() => act('submit')}>
            Submit for another check
          </button>
        )}
        {(r.status === 'failed' || draft) && (
          <button type="button" className="btn" disabled={busy} onClick={() => act('retry')}>
            {r.status === 'failed' ? 'Try again' : 'Check again'}
          </button>
        )}
        {(r.status === 'queued' || r.status === 'checking' || (r.status === 'waiting' && !waitingDraft) || r.status === 'failed') && (
          <button type="button" className="btn" disabled={busy} onClick={() => act('cancel')}>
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
      {checked.length > 0 && (
        <details className="fold-plain">
          <summary>What the agent checked ({checked.length})</summary>
          <ul className="checks">
            {checked.map((c) => {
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
        </details>
      )}
      {steps.length > 0 && (
        <details className="fold-plain">
          <summary>What gad did ({steps.length})</summary>
          <ul>
            {steps.map((s) => (
              <li key={s.id}>
                <Md text={s.body} />
              </li>
            ))}
          </ul>
        </details>
      )}
      {undoing && <UndoRequest page={data} close={() => setUndoing(false)} done={(n) => location.assign(requestPath(n))} />}
    </>
  )
}

/** The reply box, then the messages, newest first. */
function Conversation({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function go() {
    setBusy(true)
    setError('')
    const sent = text
    try {
      set(await send<RequestPage>(`/api/requests/${data.request.slug}/comments`, { body: sent }), 'saved')
      setText((now) => (now === sent ? '' : now)) // what was typed meanwhile stays
    } catch (err) {
      setError((err as Error).message)
    }
    setBusy(false)
  }
  const answering = data.messages[0]?.from === 'you' && data.messages.length > 1
  return (
    <>
      <label htmlFor="reply" className="head">
        Reply to the agent
      </label>
      <textarea id="reply" value={text} placeholder="Ask, explain, or say what to change" onChange={(e) => setText(e.target.value)} />
      {error && <p className="failed">{error}</p>}
      <div className="actions">
        <button type="button" className="btn go" disabled={busy || !text.trim()} onClick={go}>
          Send
        </button>
        {answering && <span className="soft">An agent answers your last message.</span>}
      </div>
      <div className="messages">
        {data.messages.map((m) => (
          <div key={m.id} className={m.from === 'you' ? 'saved said' : 'agent'}>
            <header>
              <b>{m.title}</b>
              <span>{when(m.created_at)}</span>
            </header>
            <Html html={m.html} />
          </div>
        ))}
      </div>
    </>
  )
}

/** One group of blockers, as rows that link to the Blockers tab, or to the plan for one outside the request. */
function Group({ slug, group, draft }: { slug: string; group: BlockerGroup; draft: boolean }) {
  const holds = (b: BlockerGroup['blockers'][number]) =>
    group.key === 'outside' ? '' : b.state === 'sent_back' ? 'Answered: sent back to the agent' : b.state === 'answered' ? 'Answered' : draft ? 'Holds up applying the drafts' : 'Holds up the request'
  return (
    <>
      <h3>{group.title}</h3>
      <ul className="blockers">
        {group.blockers.map((b) => (
          <li key={b.id}>
            <div>
              <span className="num">{b.plan ? `${b.plan} ${b.slug}` : b.slug} </span>
              <a href={b.plan ? outsideHref(b) : `${requestPath(slug)}/blockers#${b.slug}`}>{b.title}</a>
            </div>
            <div className="soft">{holds(b) || `In the plan ${b.plan}`}</div>
          </li>
        ))}
      </ul>
    </>
  )
}

/** The notes, links and plans: a note opens in place. */
function Artifacts({ slug, artifacts }: { slug: string; artifacts: PageArtifact[] }) {
  const [shown, setShown] = useState('')
  return (
    <div className="scroll">
      <table className="artifacts">
        <thead>
          <tr>
            <th>Artifact</th>
            <th>Title</th>
            <th>About</th>
          </tr>
        </thead>
        <tbody>
          {artifacts.map((a) => (
            <ArtifactRow key={a.label + a.target} slug={slug} a={a} open={shown === a.label} toggle={() => setShown(shown === a.label ? '' : a.label)} />
          ))}
        </tbody>
      </table>
    </div>
  )
}

function ArtifactRow({ slug, a, open, toggle }: { slug: string; a: PageArtifact; open: boolean; toggle: () => void }) {
  const label =
    a.kind === 'note' ? (
      <button type="button" className="text" aria-expanded={open} onClick={toggle}>
        {a.label}
      </button>
    ) : a.kind === 'link' ? (
      <a href={a.target} target="_blank" rel="noreferrer">
        {a.label}
      </a>
    ) : (
      <a href={`/plans/${encodeURIComponent(a.target)}`}>{a.label}</a>
    )
  return (
    <>
      <tr>
        <td className="nowrap">{label}</td>
        <td>{a.title}</td>
        <td className="soft">{a.about}</td>
      </tr>
      {open && (
        <tr className="note-row">
          <td colSpan={3}>
            <Note slug={slug} label={a.label} />
          </td>
        </tr>
      )}
    </>
  )
}

function Note({ slug, label }: { slug: string; label: string }) {
  const { data, error } = useGet<{ html: string }>(`/api/requests/${encodeURIComponent(slug)}/artifacts/${encodeURIComponent(label)}`)
  if (!data) return <p className="soft">{error ? `Can't load the note: ${error}` : 'Loading…'}</p>
  return <Html className="note" html={data.html} />
}

/** The Blockers tab: the request's blockers by group on the left, and the one picked in the middle, to answer, send back
 * or comment on, as a plan's Blockers tab has them. The address says which: #B1. */
function BlockersTab({ data, set, open, setOpen }: { data: RequestPage; set: SetData<RequestPage>; open: Open; setOpen: (o: Open) => void }) {
  const own = data.groups.filter((g) => g.key !== 'outside').flatMap((g) => g.blockers.map((b) => b.slug))
  const [at, setAt] = useState(() => (own.includes(location.hash.slice(1)) ? location.hash.slice(1) : own[0]))
  useEffect(() => {
    const moved = () => own.includes(location.hash.slice(1)) && setAt(location.hash.slice(1))
    addEventListener('hashchange', moved)
    return () => removeEventListener('hashchange', moved)
  })
  const b = data.request.blockers?.find((x) => x.slug === at)
  const i = own.indexOf(at ?? '')
  // What the user picked and wrote for each blocker until it's saved, and why a save failed, kept here rather than in
  // OneBlocker: it outlives a move to another blocker before the save is known, and the remount a save makes. One
  // blocker saves one answer at a time, so a slow save can't land after a later one.
  const [drafts, setDrafts] = useState<Record<string, Draft | undefined>>({})
  const [saving, setSaving] = useState<Record<string, boolean>>({})
  const inFlight = useRef(new Set<string>())
  const saver = (id: string): Saver => ({
    draft: drafts[id],
    keep: (d) => setDrafts((all) => ({ ...all, [id]: d })),
    saving: !!saving[id],
    begin: () => {
      if (inFlight.current.has(id)) return false
      inFlight.current.add(id)
      setSaving((all) => ({ ...all, [id]: true }))
      return true
    },
    end: () => {
      inFlight.current.delete(id)
      setSaving((all) => ({ ...all, [id]: false }))
    },
  })
  const go = (slug: string) => {
    history.replaceState(null, '', `#${slug}`)
    setAt(slug)
    document.getElementById('blocker-title')?.focus({ preventScroll: true })
  }
  const left = (
    <>
      {data.groups.map((g) => (
        <section key={g.key}>
          <h3>{g.title}</h3>
          {g.blockers.map((x) => {
            const [mark, state] =
              g.key === 'outside' ? ['', `In the plan ${x.plan}`] : drafts[x.id]?.error ? ['⚠️', 'Not saved'] : STATE[x.state as RequestBlocker['state']]
            return g.key === 'outside' ? (
              <a key={x.id} className="pick" href={outsideHref(x)}>
                <span className="num">{x.slug}</span>
                <span>{x.title}</span>
                <small className="st st-closed">
                  <i>{mark}</i>
                  <span>{state}</span>
                </small>
              </a>
            ) : (
              <a
                key={x.id}
                className="pick"
                href={`#${x.slug}`}
                aria-current={x.slug === at ? 'true' : undefined}
                onClick={(e) => {
                  e.preventDefault()
                  go(x.slug)
                }}
              >
                <span className="num">{x.slug}</span>
                <span>{x.title}</span>
                <small className={`st st-${x.state === 'open' ? 'you' : 'closed'}`}>
                  <i>{mark}</i>
                  <span>{state}</span>
                </small>
              </a>
            )
          })}
        </section>
      ))}
      {data.request.status === 'waiting' && data.counts.blockers === 0 && <SubmitAgain data={data} set={set} />}
    </>
  )
  return (
    <Columns open={open} setOpen={setOpen} className="blockers-tab request-blockers" left={{ label: 'Blockers', content: left }} right={{ label: 'About this request', content: <AboutBox data={data} /> }}>
      {b ? (
        <OneBlocker key={b.id + b.updated_at} data={data} b={b} set={set} where={where(data, b)} saver={saver(b.id)} />
      ) : (
        <p>{own.length ? 'Pick a blocker on the left.' : "This request's blockers are all in its plans."}</p>
      )}
      <nav className="actions steps" aria-label="Previous and next blocker">
        <button type="button" className="btn" disabled={i <= 0} onClick={() => go(own[i - 1])}>
          ← Previous
        </button>
        <button type="button" className="btn" disabled={i < 0 || i >= own.length - 1} onClick={() => go(own[i + 1])}>
          Next →
        </button>
      </nav>
    </Columns>
  )
}

const STATE: Record<RequestBlocker['state'], [string, string]> = {
  open: ['🚨', 'Unanswered'],
  sent_back: ['✅', 'Answered: sent back'],
  answered: ['✅', 'Answered'],
}

/** "Question 1 of 2", "For you to do", or Answered. */
function where(data: RequestPage, b: RequestBlocker): string {
  if (b.state !== 'open') return 'Answered'
  const open = (data.request.blockers ?? []).filter((x) => x.state === 'open')
  const n = `${open.indexOf(b) + 1} of ${open.length}`
  return b.kind === 'user_action' ? `For you to do, ${n}` : `Question ${n}`
}

const needsNote = (pick: string) => pick === NEW || pick === WORDS

/** A blocker's answer before it's saved: the pick, the comment, whether an answer is being changed, and why the last save
 * failed. */
type Draft = { pick: string; note: string; changing?: boolean; error?: string }

/** A blocker's draft and its one save at a time, kept by BlockersTab. begin is false while a save is under way. */
type Saver = { draft?: Draft; keep: (d: Draft | undefined) => void; saving: boolean; begin: () => boolean; end: () => void }

/** One blocker, laid out as a plan's is (BlockersTab): unanswered, its options and the rejection options, picked with a
 * click and saved at once, with a comment; answered, the answer, until the user changes it. */
function OneBlocker({ data, b, set, where, saver }: { data: RequestPage; b: RequestBlocker; set: SetData<RequestPage>; where: string; saver: Saver }) {
  const q = parseIssue(`**${b.title}**\n\n${b.body ?? ''}`)
  const last = b.thread.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')
  const had = last?.kind === 'send_back' ? { key: CLARIFY, comment: last.body } : last ? parseAnswer(last.body, q.options) : { key: '', comment: '' }
  const savedKey = !last ? '' : had.key || (q.options.length ? NEW : WORDS)
  const saved = { key: savedKey, note: last ? had.comment : '' }
  const draft: Draft = saver.draft ?? { pick: saved.key, note: saved.note }
  const { pick, note, changing, error = '' } = draft
  const edit = (d: Partial<Draft>) => saver.keep({ ...draft, ...d })
  const setNote = (n: string) => edit({ note: n })
  const busy = saver.saving
  const isAction = b.kind === 'user_action'
  const open = data.request.status === 'waiting'
  const path = `/api/requests/${data.request.slug}/blockers/${b.slug}`
  const comments = useId()
  const name = useId()

  // The page the answer comes back with remounts this blocker; what's kept is BlockersTab's, so it doesn't matter whether
  // it still shows. Saved, the draft goes; not saved, it stays with the error, also when the user has moved on.
  async function post(what: string, body: object, key: string, n: string) {
    if (!saver.begin()) return
    const sent = { ...draft, pick: key, note: n }
    saver.keep({ ...sent, error: '' })
    try {
      set(await send<RequestPage>(`${path}/${what}`, body), 'saved')
      saver.keep(undefined)
    } catch (err) {
      saver.keep({ ...sent, error: `Not saved: ${(err as Error).message}` })
    }
    saver.end()
  }
  function save(key: string, n: string) {
    const text = n.trim()
    if (!key || (needsNote(key) && !text) || (key === saved.key && text === saved.note.trim())) return
    const [what, body] = answerCall(key, text)
    void post(what, body, key, text)
  }
  const choose = (key: string) => {
    edit({ pick: key })
    save(key, note)
  }

  const [mark, state] = STATE[b.state]
  const head = (
    <>
      <h2 id="blocker-title" tabIndex={-1}>
        {b.title}
      </h2>
      <p className="soft turn">
        <span>
          {b.slug}. {where}
        </span>
        <span className={`st st-${b.state === 'open' ? 'you' : 'closed'}`}>
          {mark} {state}
        </span>
      </p>
    </>
  )
  const about = (
    <>
      <h3>{isAction ? 'What to do' : "Why you're being asked"}</h3>
      {q.text.length ? (
        q.text.map((t, i) => (
          <p key={i}>
            <Md text={t} />
          </p>
        ))
      ) : (
        <p className="soft">The agent gave no more than the title.</p>
      )}
    </>
  )

  // Answered: what the user said, until they change it.
  if (b.state !== 'open' && !changing) {
    const picked = q.options.find((o) => o.key === had.key)
    return (
      <>
        {head}
        <h3>Your answer</h3>
        <div className="saved said">
          <header>
            <b>{b.state === 'sent_back' ? (isAction ? "You can't do it" : 'No decision - please clarify') : picked ? `${picked.key}. ${picked.text}` : isAction ? 'Done' : 'In your words'}</b>
            {last && <span>{when(last.created_at)}</span>}
          </header>
          {had.comment && (
            <p>
              <Md text={had.comment} />
            </p>
          )}
        </div>
        <p className="soft">
          {b.state === 'sent_back'
            ? 'Submit the request, and the next check takes it up: it rewrites the question or changes the drafts, and asks again if it has to.'
            : 'The next check goes by this.'}
        </p>
        {open && (
          <div className="actions">
            <button type="button" className="btn" onClick={() => edit({ changing: true })}>
              Change your answer
            </button>
          </div>
        )}
        <details className="fold-plain">
          <summary>{isAction ? 'What it asked you to do' : 'The question'}</summary>
          {about}
        </details>
        <Said thread={b.thread.filter((c) => c !== last)} />
      </>
    )
  }

  // An action: done, with how it went, or it can't be done, which sends it back.
  if (isAction) {
    return (
      <>
        {head}
        {about}
        <h3 id={comments}>Comments</h3>
        <textarea
          aria-labelledby={comments}
          value={note}
          readOnly={busy}
          placeholder="Say how it went, or why you can't (required to say you can't)"
          onChange={(e) => setNote(e.target.value)}
        />
        {error && <p className="failed">{error}</p>}
        <div className="actions">
          <button type="button" className="btn go" disabled={busy} onClick={() => post('answer', { option: '', comment: note.trim() || 'Done.' }, WORDS, note)}>
            {busy ? 'Saving…' : 'It’s done'}
          </button>
          <button type="button" className="btn" disabled={busy || !note.trim()} onClick={() => post('send_back', { comment: note.trim() }, CLARIFY, note)}>
            I can't do it
          </button>
        </div>
        <Said thread={b.thread} />
      </>
    )
  }

  const plain = (key: string, title: string, what: string) => (
    <label className="option">
      <input type="radio" name={name} checked={pick === key} disabled={busy} onChange={() => choose(key)} />
      <b>
        {title}
        {saved.key === key && pick === key && <em className="ok">Your answer</em>}
      </b>
      <span className="what">{what}</span>
    </label>
  )
  const waits = pick !== '' && needsNote(pick) && !note.trim()
  const hint =
    pick === NEW
      ? 'Describe your option (required)'
      : pick === WORDS
        ? 'Say what you decided (required)'
        : pick === CLARIFY
          ? 'Say what’s unclear (optional)'
          : 'Add a condition or anything the agent should know (optional)'
  return (
    <>
      {head}
      {about}
      <form onSubmit={(e) => e.preventDefault()}>
        <h3>Your options</h3>
        <fieldset className="options" aria-label="Options">
          {q.options.length
            ? q.options.map((o) => (
                <label key={o.key} className="option">
                  <input type="radio" name={name} checked={pick === o.key} disabled={busy} onChange={() => choose(o.key)} />
                  <b>
                    {o.key}. <Md text={o.text} />
                    {o.key === q.recommended && <em>Agent recommends</em>}
                    {saved.key === o.key && pick === o.key && <em className="ok">Your answer</em>}
                  </b>
                </label>
              ))
            : plain(WORDS, 'Answer in words', 'There are no options to pick from. Write your answer in Comments.')}
        </fieldset>
        <h3>Rejection options</h3>
        <fieldset className="options" aria-label="Rejection options">
          {q.options.length > 0 && plain(NEW, 'New option', 'None of these. Describe what you want in Comments, and that becomes your answer.')}
          {plain(CLARIFY, 'No decision - please clarify', 'The question goes back to the agent at the next check, and the request waits for it.')}
        </fieldset>
        <h3 id={comments}>Comments</h3>
        <textarea aria-labelledby={comments} value={note} readOnly={busy} placeholder={hint} onChange={(e) => setNote(e.target.value)} onBlur={() => save(pick, note)} />
        {error && <p className="failed">{error}</p>}
        <div className="state" role="status">
          <p className="soft">
            {busy
              ? 'Saving…'
              : pick === ''
                ? note.trim()
                  ? 'Pick an option to save your comment.'
                  : 'Clicking an option answers it.'
                : waits
                  ? 'Not saved yet: this one needs a comment.'
                  : pick !== saved.key || note.trim() !== saved.note.trim()
                    ? 'Your comment is saved when you click outside its box.'
                    : 'Saved. Submit the request once every blocker has an answer.'}
          </p>
        </div>
      </form>
      <Said thread={b.thread} />
    </>
  )
}

/** What the request's agents are doing, asked of gad every few seconds while the page can be seen. What a run
 * did shows when it's done: the page loads again when the plans change. */
function AgentStatus({ number, status }: { number: string; status: Request['status'] }) {
  const [agent, setAgent] = useState<RequestAgent>()
  useEffect(() => {
    const abort = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      if (!document.hidden) {
        try {
          setAgent(await get<RequestAgent>(`/api/requests/${encodeURIComponent(number)}/agent`, abort.signal))
        } catch {
          // gad is being restarted, or is gone: the next look says.
        }
      }
      if (!abort.signal.aborted) timer = setTimeout(look, 2000)
    }
    void look()
    return () => {
      abort.abort()
      clearTimeout(timer)
    }
  }, [number])
  const line = agent && agentLine(status, agent)
  if (!line) return null
  return (
    <div className={`agent-status ${line.kind}`} role="status">
      <span className="dot" aria-hidden="true" />
      <span>
        {line.text}
        {line.since && (
          <>
            {' · '}
            <Clock since={line.since} />
          </>
        )}
        {line.kind === 'busy' && <span className="soft"> · it reads the plans and the code, and this page updates when it's done</span>}
        {line.run && (
          <span className="soft">
            {' · '}
            <Coded text={problemText(line.run)} />
          </span>
        )}
      </span>
    </div>
  )
}

/** A blocker's thread, oldest first. */
function Said({ thread }: { thread: RequestBlocker['thread'] }) {
  const title = (k: string, you: boolean) =>
    you ? (k === 'answer' ? 'You answered' : k === 'send_back' ? 'You sent it back' : 'You wrote') : k === 'answer' ? 'An agent answered' : 'An agent wrote'
  return (
    thread.length > 0 && (
      <section className="thread" aria-label="What you and the agents wrote">
        {thread.map((c) => {
          const you = c.actor !== 'agent' && c.actor !== 'gad'
          return (
            <div key={c.id} className={`${you ? 'saved said' : 'agent'}${c.parent_id ? ' reply' : ''}`}>
              <header>
                <b>{title(c.kind, you)}</b>
                <span>{when(c.created_at)}</span>
              </header>
              <p>
                <Md text={c.body} />
              </p>
            </div>
          )
        })}
      </section>
    )
  )
}

/** Once every blocker has an answer or was sent back: the request goes to another check. */
function SubmitAgain({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const [error, setError] = useState('')
  return (
    <section className="send">
      <h3>Agents</h3>
      {error && <p className="failed">{error}</p>}
      <button
        type="button"
        className="btn go"
        onClick={() => send<RequestPage>(`/api/requests/${data.request.slug}/submit`, {}).then((p) => set(p, 'saved'), (err: Error) => setError(err.message))}
      >
        Submit for another check
      </button>
      <small>An agent checks it again with your answers. Uses your Claude plan's limits.</small>
    </section>
  )
}

/** The right sidebar: what the request does, and its plans. */
function AboutBox({ data }: { data: RequestPage }) {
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
      {r.folders?.length ? (
        <section>
          <h3>{r.folders.length > 1 ? 'Folders' : 'Folder'}</h3>
          {r.folders.map((f) => (
            <p key={f}>
              <code>{f}</code>
            </p>
          ))}
          <p className="soft">Its agent reads the git repos in {r.folders.length > 1 ? 'them' : 'it'} as well.</p>
        </section>
      ) : null}
      <section>
        <h3>{r.plans.length > 1 ? 'Plans' : 'Plan'}</h3>
        {r.plans.map((p) => (
          <p key={p.plan_id}>
            <a href={`/plans/${encodeURIComponent(p.plan_slug)}`}>{p.plan_slug}</a>
          </p>
        ))}
      </section>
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
