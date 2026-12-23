import { ArrowLeft, ArrowRight, CircleCheck, Wrench } from 'lucide-react'
import { Textarea } from './components/Field'
import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ArtifactIcon, MarkIcon } from './components/icons'
import { CopyText } from './components/CopyText'
import { adminHref } from './adminData'
import { Button, buttonLink } from './components/Button'
import { DataTable, type Column } from './components/DataTable'
import { UndoDialog } from './UndoDialog'
import { Coded, useNow } from './Agents'
import type { Work } from './plan'
import { runThatLeft } from './runs'
import { Clock, Reviewed, Stages } from './Stages'
import { get, send, setRequestPriority, useGet, type SetData } from './api'
import { EntryBox } from './Thread'
import { Columns, startOpen, type Open } from './Columns'
import { CommentBox } from './CommentBox'
import { AnswerBox, OptionCard } from './OptionCard'
import { Html } from './Html'
import {
  agentLine,
  blockerStatus,
  sidebarOrder,
  cards,
  changeText,
  drafted,
  asking,
  cancellable,
  reopened,
  failed,
  unanswered,
  KIND_DOES,
  lastChecks,
  parseAnswer,
  answerCall,
  CLARIFY,
  NEW,
  OTHER,
  otherNote,
  conversationOf,
  outsideHref,
  parseIssue,
  requestPath,
  standingOf,
  leadParts,
  type GroupedBlocker,
  type Listed,
  type PageArtifact,
  type RequestPlan,
  type Request,
  type RequestAgent,
  type RequestBlocker,
  type RequestPage,
  WORDS,
} from './requestsData'
import { PriorityControl, PriorityIcon, PriorityMark } from './Priority'
import { byPriority } from './priority'
import { justClosed, type Mark } from './states'
import { useReading } from './reading'
import { useCurrentInView } from './Sidebars'
import { Stale } from './Stale'
import { problemText } from './status'
import { useStickyHead } from './stickyHead'
import { SubmitButton } from './SubmitButton'
import { isoMinute, when } from './time'
import { TopBar } from './TopBar'

/** A request's own page, laid out as a plan's is: its Request tab, with where it stands, the
 * conversation, its blockers and its artifacts, and its Blockers tab. */
export function RequestView({ number, tab }: { number: string; tab: 'request' | 'blockers' }) {
  const { data, error, set } = useGet<RequestPage>(`/api/requests/${encodeURIComponent(number)}`)
  const [open, setOpen] = useState(startOpen)
  const head = useStickyHead()
  const agent = useRequestAgent(number)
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
      <header className="plan-head tinted" ref={head}>
        <div className="head-row">
          <div>
            {crumb}
            <h1>{data.request.title}</h1>
            <p className="plan-names">
              <CopyText text={data.request.slug} label="Copy the request number" /> <span className="dot" aria-hidden="true">•</span>{' '}
              <CopyText text={data.request.id} label="Copy the request ID" />
            </p>
          </div>
          <div className="head-side">
            <RequestDates request={data.request} />
          </div>
        </div>
        <AgentStatus agent={agent} status={data.request.status} />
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
          className="plan-tab request-tab"
          left={{ label: 'Contents', content: <Contents data={data} /> }}
          right={{ label: 'About this request', content: <AboutBox data={data} set={set} /> }}
        >
          <RequestTab data={data} set={set} reviews={agent?.reviews ?? []} />
        </Columns>
      )}
      <Stale error={error} />
    </>
  )
}

/** When it was asked, last changed and finished, where a plan's page has its dates. */
const RequestDates = ({ request: r }: { request: Request }) => (
  <dl className="pairs plan-dates">
    {(
      [
        ['Created', r.created_at],
        ['Updated', r.updated_at],
        ['Finished', r.finished_at],
      ] as const
    ).map(
      ([name, at]) =>
        at && (
          <Fragment key={name}>
            <dt>{name}</dt>
            <dd title={at}>{isoMinute(at)}</dd>
          </Fragment>
        ),
    )}
  </dl>
)

/** The Request tab's headings, with the one being read marked, and the request's own blockers under theirs. */
function Contents({ data }: { data: RequestPage }) {
  const own = data.groups.filter((g) => g.key !== 'outside').flatMap((g) => g.blockers)
  const sections = [['conversation', 'Conversation'], ...(data.groups.length ? [['blockers', 'Blockers']] : []), ...(data.artifacts.length ? [['artifacts', 'Artifacts']] : [])]
  const at = useReading(
    sections.map(([anchor]) => anchor),
    data,
  )
  const reading = at || sections[0][0]
  const nav = useCurrentInView(reading)
  return (
    <div className="contents" ref={nav}>
      {sections.map(([anchor, title]) => (
        <Fragment key={anchor}>
          <a href={`#${anchor}`} aria-current={reading === anchor || undefined}>
            {title}
          </a>
          {anchor === 'blockers' && own.length > 0 && (
            <div className="contents-entries">
              {own.map((b) => (
                <a key={b.id} href={`${requestPath(data.request.slug)}/blockers#${b.slug}`} title={b.title}>
                  {b.slug} {b.title}
                </a>
              ))}
            </div>
          )}
        </Fragment>
      ))}
    </div>
  )
}

function RequestTab({ data, set, reviews }: { data: RequestPage; set: SetData<RequestPage>; reviews: Work[] }) {
  return (
    <>
      <SummaryPart data={data} set={set} />
      <section>
        <h2 id="conversation">Conversation</h2>
        <Conversation data={data} set={set} reviews={reviews} />
      </section>
      {data.groups.length > 0 && (
        <section>
          <h2 id="blockers">Blockers</h2>
          <Blockers data={data} />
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

/** The cards, the line on what happens next, and what the user can do now: apply or discard the drafts, submit, try again, cancel, undo. */
function SummaryPart({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const [undoing, setUndoing] = useState(false)
  const [said, setSaid] = useState('')
  const [busy, setBusy] = useState(false)
  const r = data.request
  const listed: Listed = { ...r, issues: data.issues.length, open: data.open, open_blockers: (r.blockers ?? []).filter((b) => !b.resolved_at).length }
  const { mark, state, more } = standingOf(listed, data.undone_by)
  const lead = failed(r) && r.error ? undefined : leadParts(data.lead) // the error below says more
  const counts = cards(data.counts)
  const priority = useRef<HTMLDivElement>(null)
  const draft = drafted(r)
  const waitingDraft = asking(r) && r.check_only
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
      <div className={counts.length > 1 ? 'cards' : 'cards three'}>
        <div className="card">
          <strong className={CARD_COLOR[mark]}>{state}</strong>
          <span>status{more && ` · ${more}`}</span>
        </div>
        <div className="card" ref={priority}>
          <PriorityControl value={r.priority} of={`request ${r.slug}`} foot="Saved at once." save={async (p) => set(await setRequestPriority(r.slug, p), 'saved')} card={priority} />
          <span>priority</span>
        </div>
        {counts.map((c) => (
          <a key={c.href} className="card" href={c.href !== '#blockers' || data.groups.length ? c.href : undefined} title={c.title}>
            <strong>{c.n}</strong>
            <span>{c.text}</span>
          </a>
        ))}
      </div>
      {lead && (
        <p className="standing">
          {lead.head && <strong>{lead.head}</strong>} {lead.rest}
        </p>
      )}
      {failed(r) && r.error && <p className="failed">{r.error}. Nothing has changed.</p>}
      {data.undone_by && (
        <p className="standing">
          Undone by <a href={requestPath(data.undone_by)}>request {data.undone_by}</a>. To get it back, undo that one.
        </p>
      )}
      {data.undo_asked && (
        <p className="standing">
          You asked to undo this, in <a href={requestPath(data.undo_asked)}>request {data.undo_asked}</a>. Nothing has changed yet.
        </p>
      )}
      {said && <p className="failed">{said}</p>}
      <div className="actions">
        {(draft || waitingDraft) && (
          <>
            <Button variant="go" disabled={busy || !draft} title={draft ? undefined : 'Answer the blockers first'} onClick={() => act('apply')}>
              Apply the drafts
            </Button>
            <Button disabled={busy} onClick={() => (draft ? act('discard') : act('cancel'))}>
              Discard the drafts
            </Button>
          </>
        )}
        {asking(r) && <SubmitButton count={toReview(data)} disabled={busy || data.counts.blockers > 0} onClick={() => act('submit')} />}
        {(failed(r) || reopened(r) || draft) && (
          <Button disabled={busy} onClick={() => act('retry')}>
            {failed(r) || reopened(r) ? 'Try again' : 'Check again'}
          </Button>
        )}
        {cancellable(r) && (
          <Button disabled={busy} onClick={() => act('cancel')}>
            Cancel the request
          </Button>
        )}
        {r.status === 'done' && !data.undone_by && !data.undo_asked && data.changes.length > 0 && (
          <Button onClick={() => setUndoing(true)}>
            Undo
          </Button>
        )}
        {steps.length > 0 && (
          <a className={buttonLink()} href={adminHref('activity')}>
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
                  {c.verdict === 'fix' ? <Wrench className="fix" /> : <CircleCheck className="ok" />}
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

/** The colour of the status card's words, as a plan's has them: the user's turn, an agent's, and done. */
const CARD_COLOR: Partial<Record<Mark, string>> = { you: 'is-you', ready: 'is-you', review: 'is-run', done: 'is-done' }

/** The reply box, then the messages, newest first. */
function Conversation({ data, set, reviews }: { data: RequestPage; set: SetData<RequestPage>; reviews: Work[] }) {
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const saves = useRef(0) // a reload started before a save doesn't show the page from before it
  async function go() {
    setBusy(true)
    setError('')
    const sent = text
    try {
      set(await send<RequestPage>(`/api/requests/${data.request.slug}/comments`, { body: sent }), 'saved')
      saves.current++
      setText((now) => (now === sent ? '' : now)) // what was typed meanwhile stays
    } catch (err) {
      setError((err as Error).message)
    }
    setBusy(false)
  }
  const answering = data.messages[0]?.from === 'you' && data.messages.length > 1
  const reload = async () => {
    const at = saves.current
    const page = await get<RequestPage>(`/api/requests/${encodeURIComponent(data.request.slug)}`)
    if (saves.current === at) set(page, 'saved')
  }
  return (
    <>
      <label htmlFor="reply" className="head">
        Reply to the agent
      </label>
      <Textarea id="reply" value={text} placeholder="Ask, explain, or say what to change" onChange={(e) => setText(e.target.value)} />
      {error && <p className="failed">{error}</p>}
      <div className="actions">
        <Button variant="go" disabled={busy || !text.trim()} onClick={go}>
          Send
        </Button>
        {answering && <span className="soft">An agent answers your last message.</span>}
      </div>
      <div className="messages">
        {conversationOf(data.messages).map((c) => {
          const m = data.messages.find((m) => m.id === c.id)
          return c.entry || !m ? (
            <EntryBox key={c.id} c={c} reload={reload} />
          ) : (
            <div key={m.id} className={m.from === 'you' ? 'saved said' : 'agent'}>
              <header>
                <b>{m.title}</b>
                <span>{when(m.created_at)}</span>
              </header>
              <Html html={m.html} />
              <Reviewed work={runThatLeft(reviews, m.id)} />
            </div>
          )
        })}
      </div>
    </>
  )
}

/** The blockers by group, each with a link to the Blockers tab, or to its plan for one outside the request. */
function Blockers({ data }: { data: RequestPage }) {
  const { slug, check_only: draft, blockers = [] } = data.request
  const standing = (x: GroupedBlocker) => {
    if (x.plan)
      return (
        <>
          In the plan <a href={`/plans/${encodeURIComponent(x.plan)}`}>{x.plan}</a>
        </>
      )
    const own = blockers.find((b) => b.id === x.id)
    if (!own || unanswered(own)) return draft ? 'Holds up applying the drafts' : 'Holds up the request'
    const { turn, text } = blockerStatus(own)
    return (
      <>
        <MarkIcon mark={turn} /> {text}
      </>
    )
  }
  const columns: Column<GroupedBlocker>[] = [
    { key: 'number', label: '#', cell: (b) => b.slug },
    { key: 'blocker', label: 'Blocker', primary: true, cell: (b) => <a href={b.plan ? outsideHref(b) : `${requestPath(slug)}/blockers#${b.slug}`}>{b.title}</a> },
    { key: 'standing', label: 'Status', cell: standing },
  ]
  return <DataTable className="blocker-groups" of={['blocker', 'blockers']} columns={columns} groups={data.groups.map((g) => ({ key: g.key, heading: g.title, rows: g.blockers }))} rowKey={(b) => b.id} />
}

/** The notes, links and plans: a note opens in place. */
function Artifacts({ slug, artifacts }: { slug: string; artifacts: PageArtifact[] }) {
  const [shown, setShown] = useState('')
  const label = (a: PageArtifact) =>
    a.kind === 'note' ? (
      <Button variant="text" aria-expanded={shown === a.label} onClick={() => setShown(shown === a.label ? '' : a.label)}>
        {a.label}
      </Button>
    ) : a.kind === 'link' ? (
      <a href={a.target} target="_blank" rel="noreferrer">
        {a.label}
      </a>
    ) : (
      <a href={`/plans/${encodeURIComponent(a.target)}`}>{a.label}</a>
    )
  const columns: Column<PageArtifact>[] = [
    { key: 'artifact', label: 'Artifact', primary: true, cell: label, td: () => ({ className: 'nowrap' }) },
    { key: 'title', label: 'Title', cell: (a) => a.title },
    { key: 'about', label: 'About', cell: (a) => a.about, td: () => ({ className: 'soft' }) },
  ]
  return (
    <DataTable
      className="artifacts"
      of={['artifact', 'artifacts']}
      columns={columns}
      rows={artifacts}
      rowKey={(a) => a.label + a.target}
      under={(a) => shown === a.label && <Note slug={slug} label={a.label} />}
    />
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
  const groups = data.groups
  const own = groups.filter((g) => g.key !== 'outside').flatMap((g) => sidebarOrder(g.blockers, data.request.blockers ?? []).map((b) => b.slug))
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
    keep: (change) => setDrafts((all) => ({ ...all, [id]: change(all[id]) })),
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
  const now = useNow()
  const left = (
    <>
      {groups.map((g) => (
        <section key={g.key}>
          <h3>{g.title}</h3>
          {sidebarOrder(g.blockers, data.request.blockers ?? []).map((x) => {
            const mine = data.request.blockers?.find((b) => b.id === x.id)
            const { turn, text: state, closed = '' }: { turn: Mark; text: string; closed?: string } = drafts[x.id]?.error
              ? { turn: 'you', text: 'Not saved' }
              : g.key !== 'outside' && mine
                ? blockerStatus(mine)
                : { turn: 'closed', text: `In the plan ${x.plan}` }
            return g.key === 'outside' ? (
              <a key={x.id} className="pick" href={outsideHref(x)}>
                <span className="num">{x.slug}</span>
                <span>{x.title}</span>
                <small className="plain st st-closed">{state}</small>
              </a>
            ) : (
              <a
                key={x.id}
                className={`pick${justClosed(closed, now) ? ' fresh' : ''}`}
                href={`#${x.slug}`}
                aria-current={x.slug === at ? 'true' : undefined}
                onClick={(e) => {
                  e.preventDefault()
                  go(x.slug)
                }}
              >
                <span className="num">{x.slug}</span>
                <span>
                  {x.title} <PriorityIcon value={mine?.priority} />
                </span>
                <small className={`st st-${turn}`}>
                  <MarkIcon mark={drafts[x.id]?.error ? 'unsaved' : turn} />
                  <span>{state}</span>
                </small>
              </a>
            )
          })}
        </section>
      ))}
      {asking(data.request) && <SubmitAgain data={data} set={set} />}
    </>
  )
  return (
    <Columns open={open} setOpen={setOpen} className="blockers-tab request-blockers" left={{ label: 'Blockers', content: left }} right={{ label: 'About this request', content: <AboutBox data={data} set={set} /> }}>
      {b ? (
        <OneBlocker key={b.id + b.updated_at} data={data} b={b} set={set} where={where(data, b)} saver={saver(b.id)} />
      ) : (
        <p>{own.length ? 'Pick a blocker on the left.' : "This request's blockers are all in its plans."}</p>
      )}
      <nav className="actions steps" aria-label="Previous and next blocker">
        <Button disabled={i <= 0} onClick={() => go(own[i - 1])}>
          <ArrowLeft /> Previous
        </Button>
        <Button disabled={i < 0 || i >= own.length - 1} onClick={() => go(own[i + 1])}>
          Next <ArrowRight />
        </Button>
      </nav>
    </Columns>
  )
}

/** How many of a request's replies are to be sent. */
const toReview = (data: RequestPage) => (data.request.blockers ?? []).filter((b) => b.status === 'ready').length

/** "Question 1 of 2" or "For you to do", or the blocker's kind once it's replied to. */
function where(data: RequestPage, b: RequestBlocker): string {
  if (!unanswered(b)) return b.kind === 'user_action' ? 'Action' : 'Question'
  const open = (data.request.blockers ?? []).filter(unanswered).sort((x, y) => byPriority(x.priority, y.priority))
  const n = `${open.indexOf(b) + 1} of ${open.length}`
  return b.kind === 'user_action' ? `For you to do, ${n}` : `Question ${n}`
}

const needsNote = (pick: string) => pick === NEW || pick === WORDS || pick === OTHER

/** What isn't saved yet on a blocker: the pick, the text for each option, the comment, whether an action's answer is
 * being changed, and why the last save failed. */
type Draft = { pick?: string; details?: Record<string, string>; comment?: string; changing?: boolean; error?: string }

/** A blocker's draft and its one save at a time, kept by BlockersTab. begin is false while a save is under way. */
type Saver = { draft?: Draft; keep: (change: (was?: Draft) => Draft | undefined) => void; saving: boolean; begin: () => boolean; end: () => void }

/** One blocker, laid out as a plan's is (BlockersTab): unanswered, its options and the rejection options, picked with a
 * click and saved at once, with a comment; answered, the answer, until the user changes it. */
function OneBlocker({ data, b, set, where, saver }: { data: RequestPage; b: RequestBlocker; set: SetData<RequestPage>; where: string; saver: Saver }) {
  const q = parseIssue(`**${b.title}**\n\n${b.body ?? ''}`)
  const last = b.thread.findLast((c) => c.kind === 'answer' || c.kind === 'send_back')
  const other = last?.kind === 'send_back' ? otherNote(last.body) : undefined
  const had =
    other !== undefined ? { key: OTHER, comment: other } : last?.kind === 'send_back' ? { key: CLARIFY, comment: last.body } : last ? parseAnswer(last.body, q.options) : { key: '', comment: '' }
  const savedKey = !last ? '' : had.key || (q.options.length ? NEW : WORDS)
  const saved = { key: savedKey, note: last ? had.comment : '' }
  const draft: Draft = saver.draft ?? {}
  const { changing, error = '' } = draft
  const pick = draft.pick ?? saved.key
  const isAction = b.kind === 'user_action'
  // An action has the one text, for how it went.
  const textOf = (key: string) => draft.details?.[key] ?? (key === saved.key && !isAction ? saved.note : '')
  const note = textOf(isAction ? WORDS : pick)
  // Each change goes on the draft as it is then: a save ends after the user may have typed more.
  const edit = (d: Partial<Draft>) => saver.keep((was) => ({ ...was, ...d }))
  const setNote = (key: string, text: string) => saver.keep((was) => ({ ...was, pick: key, details: { ...was?.details, [key]: text } }))
  const busy = saver.saving
  const open = asking(data.request)
  const path = `/api/requests/${data.request.slug}/blockers/${b.slug}`
  const name = useId()

  // The page the answer comes back with remounts this blocker; what's kept is BlockersTab's, so it doesn't matter whether
  // it still shows. Saved, the draft goes; not saved, it stays with the error, also when the user has moved on.
  async function post(what: string, body: object, key: string, n: string) {
    if (!saver.begin()) return
    saver.keep((was) => ({ ...was, pick: key, details: { ...was?.details, [key]: n }, error: '' }))
    try {
      set(await send<RequestPage>(`${path}/${what}`, body), 'saved')
      saver.keep((was) => {
        const others = Object.entries(was?.details ?? {}).filter(([k]) => k !== key)
        return others.length || was?.comment ? { details: Object.fromEntries(others), comment: was?.comment } : undefined
      })
    } catch (err) {
      edit({ error: `Not saved: ${(err as Error).message}` })
    }
    saver.end()
  }
  const changed = (key: string) => key !== saved.key || textOf(key).trim() !== saved.note.trim()
  function save(key: string) {
    const text = textOf(key).trim()
    if (!key && !text) return
    if ((needsNote(key) && !text) || !changed(key)) return
    const [what, body] = answerCall(key, text)
    void post(what, body, key, text)
  }
  const choose = (key: string) => {
    edit({ pick: key })
    save(key)
  }

  const box = {
    value: draft.comment ?? '',
    onChange: (comment: string) => edit({ comment }),
    post: async (body: string) => {
      if (!saver.begin()) throw new Error('another save is under way')
      try {
        set(await send<RequestPage>(`${path}/comments`, { body }), 'saved')
      } finally {
        saver.end()
      }
    },
  }

  const { turn, text: state } = blockerStatus(b)
  const head = (
    <>
      <h2 id="blocker-title" tabIndex={-1}>
        {b.title}
      </h2>
      <p className="soft turn">
        <span>
          {b.slug}. {where}
        </span>
        <span className={`st st-${turn}`}>
          <MarkIcon mark={turn} /> {state}
        </span>
        <span className="blocker-priority">
          Priority{' '}
          {![data.request.status, b.status].some((s) => s === 'done' || s === 'dropped') ? (
            <PriorityControl
              value={b.priority}
              of={b.slug}
              foot="Saved at once."
              save={async (priority) => set(await send<RequestPage>(`${path}/priority`, { priority }), 'saved')}
            />
          ) : (
            <PriorityMark value={b.priority} />
          )}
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

  // Dropped with its request before the user answered: there's nothing to answer anymore.
  if (b.status === 'dropped' && unanswered(b)) {
    return (
      <>
        {head}
        {about}
        <p className="soft">Dropped: the request ended before you answered.</p>
        <CommentBox {...box} />
        <Said thread={b.thread} />
      </>
    )
  }

  // Answered, where it can't just be picked again: what the user said, until they change it.
  if (!unanswered(b) && !changing && (isAction || !open)) {
    const picked = q.options.find((o) => o.key === had.key)
    return (
      <>
        {head}
        <h3>Your answer</h3>
        <div className="saved said">
          <header>
            <b>
              {other !== undefined
                ? 'Something else instead'
                : last?.kind === 'send_back'
                  ? isAction
                    ? "You can't do it"
                    : 'No decision - please clarify'
                  : picked
                    ? `${picked.key}. ${picked.text}`
                    : isAction
                      ? 'Done'
                      : 'In your words'}
            </b>
            {last && <span>{when(last.created_at)}</span>}
          </header>
          {had.comment && (
            <p>
              <Md text={had.comment} />
            </p>
          )}
        </div>
        <p className="soft">
          {other !== undefined
            ? 'Submit the request, and the next check does what you wrote, through its changes, and doesn’t ask this again unless it can’t.'
            : last?.kind === 'send_back'
              ? 'Submit the request, and the next check takes it up: it answers you or changes the drafts, and asks again if it has to.'
              : 'The next check goes by this.'}
        </p>
        {open && (
          <div className="actions">
            <Button onClick={() => edit({ changing: true })}>
              Change your answer
            </Button>
          </div>
        )}
        <details className="fold-plain">
          <summary>{isAction ? 'What it asked you to do' : 'The question'}</summary>
          {about}
        </details>
        <CommentBox {...box} />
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
        {error && <p className="failed">{error}</p>}
        <AnswerBox
          label="How it went"
          value={note}
          onChange={(t) => setNote(WORDS, t)}
          placeholder="Say how it went, why you can’t, or what to do instead (required unless it’s done)"
          readOnly={busy}
        >
          <Button variant="go" disabled={busy} onClick={() => post('answer', { option: '', comment: note.trim() || 'Done.' }, WORDS, note)}>
            {busy ? 'Saving…' : 'It’s done'}
          </Button>
          <Button disabled={busy || !note.trim()} onClick={() => post('send_back', { comment: note.trim() }, CLARIFY, note)}>
            I can't do it
          </Button>
          <Button disabled={busy || !note.trim()} onClick={() => post('send_back', { other: true, comment: note.trim() }, OTHER, note)}>
            Something else instead
          </Button>
        </AnswerBox>
        <CommentBox {...box} />
        <Said thread={b.thread} />
      </>
    )
  }

  const unsaved = !last || changed(pick)
  const waits = unsaved && needsNote(pick) && !note.trim()
  const hint =
    pick === NEW
      ? 'Describe your option (required)'
      : pick === WORDS
        ? 'Say what you decided (required)'
        : pick === CLARIFY
          ? 'Say what’s unclear (optional)'
          : pick === OTHER
            ? 'Say what to do instead (required)'
            : 'Add a condition or anything the agent should know (optional)'
  const answer = (
    <AnswerBox
      value={note}
      onChange={(t) => setNote(pick, t)}
      placeholder={hint}
      readOnly={busy}
      status={busy ? 'Saving…' : waits ? 'Not saved: this one needs your text.' : unsaved ? 'Not saved yet.' : 'Saved, not submitted to the agent.'}
    >
      <Button variant={unsaved && !waits ? 'go' : 'default'} disabled={busy || !unsaved || waits} onClick={() => save(pick)}>
        Save answer
      </Button>
    </AnswerBox>
  )
  // A question without options has the one answer, in words, and it starts picked once anything is written.
  const card = (key: string, body: ReactNode) => (
    <OptionCard key={key} name={name} checked={draft.pick === key || (!draft.pick && saved.key === key && !!last)} disabled={busy} onPick={() => choose(key)} answer={answer}>
      {body}
    </OptionCard>
  )
  const plain = (key: string, title: string, what: string) =>
    card(
      key,
      <>
        <b>
          {title}
          {!!last && saved.key === key && <em className="ok">Your answer</em>}
        </b>
        <span className="what">{what}</span>
      </>,
    )
  return (
    <>
      {head}
      {about}
      <form onSubmit={(e) => e.preventDefault()}>
        <h3>Your options</h3>
        <fieldset className="options" aria-label="Options">
          {q.options.length
            ? q.options.map((o) =>
                card(
                  o.key,
                  <b>
                    {o.key}. <Md text={o.text} />
                    {o.key === q.recommended && <em>Agent recommends</em>}
                    {saved.key === o.key && <em className="ok">Your answer</em>}
                  </b>,
                ),
              )
            : plain(WORDS, 'Answer in words', 'There are no options to pick from. Write your answer.')}
        </fieldset>
        <h3>Rejection options</h3>
        <fieldset className="options" aria-label="Rejection options">
          {q.options.length > 0 && plain(NEW, 'New option', 'None of these. Describe what you want, and that becomes your answer.')}
          {plain(CLARIFY, 'No decision - please clarify', 'The question goes back to the agent at the next check, and the request waits for it.')}
        </fieldset>
        <h3>Manage this blocker</h3>
        <fieldset className="options" aria-label="Manage this blocker">
          {plain(OTHER, 'Something else instead', 'Don’t decide this. Say what to do instead: the next check does it, and doesn’t ask this again.')}
        </fieldset>
        {error && <p className="failed">{error}</p>}
        <div className="state" role="status">
          <p className="soft">{!last && draft.pick === undefined ? 'Clicking an option answers it, but does not automatically submit it to the agent.' : !unanswered(b) && !unsaved ? 'Submit the request once every blocker has an answer.' : ''}</p>
        </div>
      </form>
      <CommentBox {...box} />
      <Said thread={b.thread} />
    </>
  )
}

/** What the request's agents are doing, asked of gad every few seconds while the page can be seen. What a run
 * did shows when it's done: the page loads again when the plans change. */
function useRequestAgent(number: string): RequestAgent | undefined {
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
  return agent
}

/** The line about them under the request's title. Once the drafts wait on the user, it's what their review did. */
function AgentStatus({ agent, status }: { agent?: RequestAgent; status: Request['status'] }) {
  const line = agent && agentLine(status, agent)
  if (!line) return status === 'open' ? <Reviewed work={agent?.reviews.findLast((w) => w.task === 'check')} /> : null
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
        {line.work?.why && <small className="sub">The review found: {line.work.why}</small>}
        {line.work && <Stages work={line.work} reviewer={agent.reviewer} />}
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

/** A blocker's thread, newest first. */
function Said({ thread }: { thread: RequestBlocker['thread'] }) {
  const title = (k: string, you: boolean) =>
    you ? (k === 'answer' ? 'You answered' : k === 'send_back' ? 'You sent it back' : 'You wrote') : k === 'answer' ? 'An agent answered' : 'An agent wrote'
  // A note for Something else instead is a send-back with a mark, which only agents need to read.
  const other = (c: RequestBlocker['thread'][number]) => (c.kind === 'send_back' ? otherNote(c.body) : undefined)
  return (
    thread.length > 0 && (
      <section className="thread" aria-label="What you and the agents wrote">
        {thread.toReversed().map((c) => {
          const you = c.actor !== 'agent' && c.actor !== 'gad'
          return (
            <div key={c.id} className={`${you ? 'saved said' : 'agent'}${c.parent_id ? ' reply' : ''}`}>
              <header>
                <b>{other(c) !== undefined ? 'You picked Something else instead' : title(c.kind, you)}</b>
                <span>{when(c.created_at)}</span>
              </header>
              <p>
                <Md text={other(c) ?? c.body} />
              </p>
            </div>
          )
        })}
      </section>
    )
  )
}

/** Sends the answers to another check, once every blocker has one or was sent back. */
function SubmitAgain({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const [error, setError] = useState('')
  return (
    <section className="send">
      <h3>Agents</h3>
      {error && <p className="failed">{error}</p>}
      <SubmitButton
        className="mb-3 w-full"
        count={toReview(data)}
        disabled={data.counts.blockers > 0}
        onClick={() => send<RequestPage>(`/api/requests/${data.request.slug}/submit`, {}).then((p) => set(p, 'saved'), (err: Error) => setError(err.message))}
      />
      <small>{data.counts.blockers > 0 ? 'Answer every blocker first.' : "An agent checks it again with your answers. Uses your Claude plan's limits."}</small>
    </section>
  )
}

/** The right sidebar: what the request does, and its plans. */
function AboutBox({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const r = data.request
  const changes = r.proposal?.changes ?? []
  const finished = r.status === 'done' || r.status === 'dropped'
  const heading =
    r.status === 'done'
      ? 'What gad did'
      : drafted(r)
        ? 'What gad would do'
        : data.issues.length && asking(r)
          ? "Once you've answered"
          : 'If there are no issues'
  const lines: ReactNode[] = changes.length ? changes.map(changeText) : KIND_DOES[r.kind]
  return (
    <div className="about">
      {r.status !== 'dropped' && (
        <section>
          <h3>{heading}</h3>
          <ol>
            {lines.map((l, i) => (
              <li key={i}>{l}</li>
            ))}
          </ol>
          {!finished && <p className="soft">All of it at once, or none of it{r.check_only && ', and only once you apply it'}.</p>}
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
      <AboutPlans data={data} set={set} />
    </div>
  )
}

/** The request's plans, each with a Remove that takes it off the request. A plan it made stays. */
function AboutPlans({ data, set }: { data: RequestPage; set: SetData<RequestPage> }) {
  const r = data.request
  const named = data.artifacts.filter((a) => a.kind === 'plan') // the same plans in the same order, with their titles
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState<{ ok: boolean; text: string }>()
  async function remove(p: RequestPlan) {
    setBusy(true)
    setSaid(undefined)
    try {
      set(await send<RequestPage>(`/api/requests/${r.slug}/plans/${p.plan_id}/remove`, {}), 'saved')
      setSaid({ ok: true, text: `Removed ${p.plan_slug}. Changes already made stay.` })
    } catch (err) {
      setSaid({ ok: false, text: (err as Error).message })
    }
    setBusy(false)
  }
  return (
    <section>
      <h3>{r.plans.length > 1 ? 'Plans' : 'Plan'}</h3>
      {r.plans.length > 0 && (
        <ul className="plain files">
          {r.plans.map((p, i) => (
            <li key={p.plan_id}>
              <ArtifactIcon kind="plan" />
              <div>
                <a className="name" href={`/plans/${encodeURIComponent(named[i]?.target ?? p.plan_slug)}`}>
                  {named[i]?.title ?? p.plan_slug}
                </a>
                <div className="soft">{named[i]?.target ?? p.plan_slug}</div>
                {p.role !== 'new' && (
                  <Button variant="text" className="text-muted-foreground underline" disabled={busy} aria-label={`Remove ${p.plan_slug}`} onClick={() => void remove(p)}>
                    Remove
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {r.plans.length === 0 && <p className="soft">None</p>}
      {said && (
        <p role={said.ok ? 'status' : 'alert'} className={said.ok ? 'soft' : 'failed'}>
          {said.text}
        </p>
      )}
    </section>
  )
}

/** Undo of all that a request changed: what goes back, or what's in the way. */
const UndoRequest = ({ page, close, done }: { page: RequestPage; close: () => void; done: (request: string) => void }) => (
  <UndoDialog
    changes={page.changes}
    title={`Undo: request ${page.request.slug}, ${page.request.title.replace(':', '')}`}
    close={close}
    done={(u) => done(u.request?.slug ?? page.request.slug)}
  />
)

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
