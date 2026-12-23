import { ArrowLeft, ArrowRight } from 'lucide-react'
import { Fragment, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Fold, MarkIcon } from './components/icons'
import { Button } from './components/Button'
import { Agents, MachineLine, onLine, RunBox, StartedBox, stopAgents, useNow } from './Agents'
import { Refused, save } from './api'
import { BlockerPriority, Holds, numberOf, titleOf } from './BlockerLine'
import { Columns, type Open } from './Columns'
import { CommentBox, type Box } from './CommentBox'
import { CopyPrompt } from './CopyPrompt'
import { Bits, capital, Html } from './Html'
import type { Live } from './live'
import { allTasks, blockerHref, blockersOf, findTask, isOpen, isWaiting, labelOf, list, named, priorityOf, promptFor, stateOf, stillNeeds, taskLink, tasksAfter, waitsFor, type Bit, type Blocker, type Blockers, type Draft, type Drafts, type Outside, type Yours } from './needs'
import { PriorityIcon } from './Priority'
import { justClosed, type Mark } from './states'
import { useCurrentInView } from './Sidebars'
import { GoesOn } from './Summary'
import { workOn } from './runs'
import { Clock, Reviewed } from './Stages'
import { groupsOf, isLive, lastSaid, noteResult, replacedBy, replaces, repliesOf, replyTo, runOf, startedOn, statusOf, underHeading, waitingProposals } from './status'
import { AnswerBox, OptionCard } from './OptionCard'
import { From, Thread } from './Thread'
import { dated, when } from './time'
import { isClosed, isDone, isStartable, type Action, type Page, type Question, type Task } from './plan'

// Picks that aren't one of the question's options; the server has the same. WORDS is the answer to a
// question without options, and RESET takes back what was saved.
const NEW = 'new'
const CLARIFY = 'clarify'
const OTHER = 'other' // "Something else instead": not an answer, what to do in its place
const WORDS = ''
const RESET = 'reset'
const CHECK = 'check' // only for a blocker outside the plan

type Props = {
  live: Live
  at?: string
  blockers: Blockers
  drafts: Drafts
  setDrafts: (change: (d: Drafts) => Drafts) => void
  open: Open
  setOpen: (o: Open) => void
}

/** What waits on the user, one at a time, with the list on the left and the context on the right. */
export function BlockersTab({ live, at, blockers, drafts, setDrafts, open, setOpen }: Props) {
  const { page } = live
  const groups = groupsOf(page, blockers)
  const all = groups.flatMap((g) => g.items)
  const you = all.filter((x): x is Yours => blockers.you.includes(x as Yours))
  // One in an old link can be gone from the plan: show the next that's open.
  // Without one in the address, the one that shows stays, also when an agent files another before it.
  const shown = useRef<string>(undefined)
  const b = all.find((x) => x.key === at) ?? you.find((x) => x.key === shown.current && isOpen(x)) ?? you.find(isOpen) ?? all[0]
  const change = (key: string, d: Draft | undefined) => setDrafts((all) => ({ ...all, [key]: d && { ...all[key], ...d, details: { ...all[key]?.details, ...d.details } } }))

  // The question that's open stays in sight, also when it moves to another group.
  const picks = useCurrentInView(`${b.key} ${groups.find((g) => g.items.includes(b))!.title}`)
  const heading = useRef<HTMLHeadingElement>(null)
  useLayoutEffect(() => {
    scrollTo(0, 0)
    if (shown.current !== undefined && shown.current !== b.key) heading.current?.focus({ preventScroll: true })
    shown.current = b.key
  }, [b.key])

  // Put the blocker that shows in the address. Without one there, answering the first open question would
  // show the next, while the user may still want to write a comment. settled has already moved on.
  useLayoutEffect(() => {
    const here = at === undefined ? '#blockers' : blockerHref(at)
    if (at !== b.key && location.hash === here) location.replace(blockerHref(b.key))
  }, [at, b.key])

  const yours = you.find((x) => x.key === b.key)
  const shut = isClosed(page)
  const draft = drafts[b.key] ?? {}
  const box: Box = {
    value: draft.comment ?? '',
    onChange: (comment) => change(b.key, { comment }),
    // A wait on a task, or on another plan's blocker, takes no comments here.
    post: b.kind !== 'outside' || b.waits.kind === 'external' ? async (body) => live.put(await save(page.slug, `blockers/${encodeURIComponent(b.key)}/comments`, { body })) : undefined,
  }

  return (
    <Columns
      open={open}
      setOpen={setOpen}
      className="blockers-tab"
      left={{
        label: 'Blockers',
        content: (
          <>
            <div ref={picks}>
              {groups.map((g) => (
                <Group key={g.title} title={g.title} items={g.items} at={b.key} page={page} folds={g.turn === 'filed'} />
              ))}
            </div>
            {!shut && <Agents live={live} blockersOf={blockersOf} />}
          </>
        ),
      }}
      right={{ label: 'About this blocker', content: <About page={page} b={b} /> }}
    >
      <h2 ref={heading} tabIndex={-1}>
        <Html as="span" html={titleOf(b)} />
      </h2>
      <p className="soft turn">
        <span>{yours ? `${yours.kind === 'ask' ? 'For you to do, ' : 'Question '}${you.indexOf(yours) + 1} of ${you.length}` : b.kind === 'outside' ? 'Outside this plan' : shut ? 'For you' : 'Yours to answer later'}</span>
        {b.kind !== 'outside' && <TurnNow page={page} b={b} />}
        <BlockerPriority live={live} b={b} />
      </p>
      {!shut && onLine(runOf(page, b.key)) && <MachineLine live={live} run={runOf(page, b.key)!} />}
      {!shut && b.kind !== 'outside' && <Banner live={live} b={b} />}
      {shut && <Shut page={page} b={b} draft={draft} noted={!box.post} />}
      {!shut && (!yours || (b.kind === 'question' && isWaiting(b.task))) && <Later page={page} b={b} />}
      {b.kind !== 'outside' && <Reviewed work={page.reviews.findLast((w) => w.kind === 'filed' && w.task === numberOf(b))} />}
      {b.kind !== 'outside' && <Replaces page={page} number={numberOf(b)} />}
      {b.kind === 'question' && b.task.question && <From page={page} comments={b.task.question.replies} />}
      {b.kind === 'question' && b.task.question && <Why q={b.task.question} />}
      {b.kind === 'question' && b.task.status === 'skipped' && <Dropped page={page} number={b.key} why={b.task.comments_html} q={b.task.question!} />}
      {shut && b.kind === 'question' && b.task.status !== 'skipped' && <Asked q={b.task.question!} />}
      {b.kind === 'question' &&
        (!shut && b.task.status !== 'skipped' ? (
          <Answer key={b.key} live={live} b={b} draft={draft} change={(d) => change(b.key, d)} box={box} />
        ) : (
          <>
            <CommentBox key={b.key} {...box} />
            <Thread live={live} page={page} comments={b.task.question!.replies} />
          </>
        ))}
      {b.kind === 'ask' && <Todo a={b.waits} />}
      {shut && b.kind === 'ask' && b.waits.state !== 'open' && <Done page={page} a={b.waits} />}
      {b.kind === 'ask' && (
        <>
          {!shut && yours?.kind === 'ask' && <Settle key={b.key} live={live} b={yours} draft={draft} change={(d) => change(b.key, d)} />}
          <CommentBox key={`${b.key} comment`} {...box} />
          <Thread live={live} page={page} comments={besidesOutcome(b.waits)} />
        </>
      )}
      {b.kind === 'outside' && (
        <>
          {!shut ? <Ask key={b.key} live={live} b={b} draft={draft} change={(d) => change(b.key, d)} box={box} /> : <CommentBox key={b.key} {...box} />}
          <Thread live={live} page={page} comments={b.waits.replies} />
        </>
      )}
      <Steps all={all} at={all.indexOf(b)} />
    </Columns>
  )
}

/** An action's comments, without the one that says how it went, which Done shows. With replies to it, it stays. */
function besidesOutcome(a: Action) {
  const done = a.state === 'done' ? a.replies.findLast((c) => c.kind === 'answer') : undefined
  return a.replies.filter((c) => c !== done || c.replies.length > 0)
}

/** To the blockers before and after this one, in the order of the list. */
const Steps = ({ all, at }: { all: Blocker[]; at: number }) =>
  all.length > 1 && (
    <nav className="actions steps" aria-label="Previous and next blocker">
      <Step to={all[at - 1]}><ArrowLeft /> Previous</Step>
      <Step to={all[at + 1]}>Next <ArrowRight /></Step>
    </nav>
  )

const Step = ({ to, children }: { to?: Blocker; children: ReactNode }) => (
  <Button disabled={!to} onClick={() => to && location.assign(blockerHref(to.key))}>
    {children}
  </Button>
)

/** With folds, the list stays shut until it's opened, or one in it shows. */
function Group({ title, items, at, page, folds }: { title: string; items: Blocker[]; at: string; page: Page; folds: boolean }) {
  const now = useNow()
  const within = items.some((b) => b.key === at)
  const [open, setOpen] = useState(within)
  useLayoutEffect(() => {
    if (within) setOpen(true)
  }, [within])
  return (
    <>
      {folds ? (
        <h3>
          <button type="button" className="fold-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
            <Fold open={open} /> {title} <span className="num">{items.length}</span>
          </button>
        </h3>
      ) : (
        <h3>{title}</h3>
      )}
      {(!folds || open) && items.map((b) => (
        <a key={b.key} className={`pick${justClosed(statusOf(page, b).closed ?? '', now) ? ' fresh' : ''}`} href={blockerHref(b.key)} aria-current={b.key === at || undefined}>
          <span className="num">{numberOf(b)}</span>
          <span>
            <Html as="span" html={titleOf(b)} /> <PriorityIcon value={priorityOf(b)} />
          </span>
          <PickNote page={page} b={b} />
        </a>
      ))}
    </>
  )
}

/** A blocker's status in words. An agent at work has a clock that runs. */
function TurnText({ page, b, listed = false }: { page: Page; b: Blocker; listed?: boolean }) {
  const s = listed ? underHeading(statusOf(page, b)) : statusOf(page, b)
  return (
    <>
      {s.text}
      {s.since && <> <Clock since={s.since} /></>}
    </>
  )
}

/** The same at the right of a question's first line, with a way down to what an agent said. */
function TurnNow({ page, b }: { page: Page; b: Blocker }) {
  const { turn } = statusOf(page, b)
  if (turn === 'outside') return null
  const said = b.kind === 'question' ? lastSaid(b.task.question!) : undefined
  const note = noteResult(repliesOf(b))?.entry?.kind
  const what =
    note === 'changed' && (turn === 'dropped' || turn === 'done')
      ? 'See what changed'
      : note === 'unchanged' && turn === 'you'
        ? 'See why'
        : replyTo(said)
          ? 'See the agent’s reply'
          : runOf(page, b.key)?.state === 'failed'
            ? 'See what went wrong'
            : ''
  const entry = what === 'See what changed' || what === 'See why' ? noteResult(repliesOf(b))?.entry : undefined
  const jump = () => (entry ? toEntry(entry.id) : document.querySelector('.thread > .reply')?.scrollIntoView({ block: 'center' }))
  return (
    <span>
      <span className={`st st-${turn}`}>
        <MarkIcon mark={turn} /> <TurnText page={page} b={b} />
      </span>
      {what && (
        <>
          {' · '}
          <Button variant="text" onClick={jump}>
            {what}
          </Button>
        </>
      )}
    </span>
  )
}

/** Scrolls to a Conversation entry, by its comment's ID (EntryBox). */
const toEntry = (id: string) => document.getElementById(`entry-${id}`)?.scrollIntoView({ block: 'center' })

/** Under the status line, only while something waits: the agent at work on a note for Something else instead (with
 * Stop), proposals that wait on the user, or why a note came back. The Conversation keeps them all. */
function Banner({ live, b }: { live: Live; b: Yours }) {
  const [error, setError] = useState('')
  const page = live.page
  const cs = repliesOf(b)
  const run = runOf(page, b.kind === 'ask' ? b.waits.number : b.key)
  const { turn } = statusOf(page, b)
  const back = b.kind === 'question' ? b.task.question!.sent_back : b.waits.sent_back
  const proposals = waitingProposals(cs)
  const came = noteResult(cs)?.entry
  const conv = () => proposals.length > 0 && toEntry(proposals[proposals.length - 1].id) // the newest
  if (turn === 'filed') {
    const until = workOn(page, numberOf(b))?.until
    return (
      <div className="banner busy">
        <span className="dot" aria-hidden="true" />
        <span className="grow">
          Another agent is making sure this {b.kind === 'ask' ? 'action' : 'question'} is clear.{until && <> It’s yours by {when(until)} at the latest.</>} You can {b.kind === 'ask' ? 'do' : 'answer'} it now, and that ends the review.
        </span>
      </div>
    )
  }
  if (turn === 'review' && back === 'other' && run?.state === 'running' && !onLine(run))
    return (
      <div className="banner busy" role="status">
        <span className="dot" aria-hidden="true" />
        <span className="grow">
          An agent started on your note on {dated(run.started_at)}, on this server.
          {b.holds.length > 0 && <> The {b.holds.length === 1 ? 'task' : 'tasks'} it holds up wait until it’s done.</>}
          {error && <small role="alert"> {error}</small>}
        </span>
        <Button onClick={() => stopAgents(live, run.task).catch((err: Error) => setError(`Not stopped: ${err.message}`))}>Stop</Button>
      </div>
    )
  if (proposals.length > 0)
    return (
      <div className="banner you">
        <span className="grow">
          <b>
            {proposals.length} {proposals.length === 1 ? 'proposal waits' : 'proposals wait'} on you
          </b>
          , since {dated(proposals[0].created_at)}: an agent proposed {proposals.length === 1 ? 'it' : 'them'} in a reply, and nothing changes until you apply {proposals.length === 1 ? 'it' : 'them'}.
        </span>
        <Button variant="banner" onClick={conv}>Review {proposals.length === 1 ? 'it' : 'them'}</Button>
      </div>
    )
  if (turn === 'you' && came?.kind === 'unchanged')
    return (
      <div className="banner you">
        <span className="grow">
          On {dated(came.created_at)}, an agent handed this back, and nothing changed. Your note is in the Conversation below: pick Something else instead again with a new note, or pick an option.
        </span>
      </div>
    )
  return null
}

/** The line under a blocker in the list. It's inside a link, so it has none of its own. */
function PickNote({ page, b }: { page: Page; b: Blocker }) {
  const proposals = b.kind === 'outside' ? 0 : waitingProposals(repliesOf(b)).length
  return (
    <>
      <PickLine page={page} b={b} />
      {proposals > 0 && (
        <span className="pill">
          {proposals} {proposals === 1 ? 'proposal' : 'proposals'} for you
        </span>
      )}
    </>
  )
}

function PickLine({ page, b }: { page: Page; b: Blocker }) {
  const { turn } = statusOf(page, b)
  const line = (mark: Mark, text: ReactNode, className?: string) => (
    <small className={className}>
      <MarkIcon mark={mark} />
      <span>{text}</span>
    </small>
  )
  if (turn === 'later' && b.kind !== 'outside') {
    const waits = waitsFor(page, b.kind === 'ask' ? b.waits : b.task)
    return line('later', <>Not ready{waits.length > 0 ? <> · waiting for <Bits bits={waits.map(unlinked)} /></> : ' · on hold'}</>, 'st st-later')
  }
  const run = runOf(page, b.key)
  const on = isLive(run) && run!.machine // where its agent is, when client machines are in use
  if (turn !== 'later' && turn !== 'outside')
    return line(
      turn,
      <>
        <TurnText page={page} b={b} listed />
        {on && ` · ${on}`}
      </>,
      `st st-${turn}`,
    )
  const request = b.kind === 'outside' ? b.waits.request : null
  if (request && request.status !== 'completed') return line('agent', `Asked an agent, as ${request.task}`, 'st st-agent')
  return (
    <small className="plain">
      <Holds blocker={b} plain />
    </small>
  )
}
const unlinked = (bit: Bit) => (typeof bit === 'string' ? bit : { ...bit, href: undefined })

/** Why a question is asked, and the files and web pages it's about. */
const Why = ({ q }: { q: Question }) => (
  <>
    {q.background_html && (
      <>
        <h3>{q.options.length > 0 ? 'Why you’re being asked' : 'What you’re being asked'}</h3>
        <Html html={q.background_html} />
      </>
    )}
    {q.look_html && (
      <>
        <h3>What to look at</h3>
        <Html as="ul" html={q.look_html} />
      </>
    )}
  </>
)

/** What an action is: the steps to take, and what to look at first. */
const Todo = ({ a }: { a: Action }) => (
  <>
    {a.body_html && (
      <>
        <h3>What to do</h3>
        <Html html={a.body_html} />
      </>
    )}
    {a.files_html && (
      <>
        <h3>What to look at</h3>
        <Html html={a.files_html} />
      </>
    )}
  </>
)

/** When a blocker that isn't the user's to answer is resolved, or becomes theirs. */
function Later({ page, b }: { page: Page; b: Blocker }) {
  if (b.kind === 'question') {
    const waits = waitsFor(page, b.task, true)
    return (
      <p className="lead">
        {waits.length > 0 ? <>You can answer this after <Bits bits={waits} />. What it’s about may not exist yet, so the options are off.</> : 'This question is on hold, so the options are off.'}{' '}
        If the question is unclear, you can already send it back.
      </p>
    )
  }
  if (b.kind === 'ask') {
    return (
      <p className="lead">
        You can do this after <Bits bits={waitsFor(page, b.waits, true)} />.
      </p>
    )
  }
  if (b.waits.kind === 'user_action' || b.waits.kind === 'user_question') {
    return (
      <p className="lead">
        This is for you{b.waits.kind === 'user_action' ? ' to do' : ''}, in another plan: <Bits bits={[{ html: b.waits.text_html, href: b.waits.href }]} />. Answer it there, and it resolves here too.
      </p>
    )
  }
  return <p className="lead">This isn’t part of the plan. {b.waits.kind === 'task' ? 'It resolves by itself when that task is done.' : 'An agent resolves it once it has happened.'}</p>
}

/** A plan that's completed or archived takes no answers. What the user had picked stays to be read, and what they wrote
 * when there's no box for it (noted). */
function Shut({ page, b, draft, noted }: { page: Page; b: Blocker; draft: Draft; noted: boolean }) {
  const same = page.next?.same[b.key]
  const note = [noted ? draft.comment : '', ...Object.values(draft.details ?? {})].map((t) => t?.trim()).filter(Boolean).join('\n\n')
  const pick =
    draft.pick &&
    ({ [NEW]: 'New option', [RESET]: 'Reset', [CLARIFY]: b.kind === 'outside' ? 'Clarify' : 'No decision - please clarify', [CHECK]: 'Check now', [OTHER]: 'Something else instead' }[draft.pick] ?? draft.pick)
  return (
    <>
      <div className="agent warn">
        <b>This plan is {page.status}, so it doesn’t take answers</b>
        {page.next && (
          <p>
            <GoesOn page={page} />
            {same && (
              <>
                {' '}
                It has the same {b.kind === 'ask' ? 'action' : 'question'}. <a href={same.href}>{!same.open ? 'See it there' : b.kind === 'ask' ? 'Open it there' : 'Answer it there'}</a>
              </>
            )}
          </p>
        )}
      </div>
      {(pick || note) && (
        <div className="failed lost" role="alert">
          <b>Not saved</b>
          {pick && <p>You picked: {pick}</p>}
          {note && (
            <>
              <p>You wrote:</p>
              <pre>{note}</pre>
            </>
          )}
        </div>
      )}
    </>
  )
}

/** The options of a question that can only be read. */
const Asked = ({ q }: { q: Question }) =>
  q.options.length > 0 && (
    <>
      <h3>The options</h3>
      <Options q={q} />
    </>
  )

type FormProps<B> = { live: Live; b: B; draft: Draft; change: (d: Draft | undefined) => void; box: Box }
type AskedBlocker = Extract<Yours, { kind: 'question' }>
type Failure = { text: string; again?: Sent }

/** Saves picks one at a time, since each needs the updated_at that the one before it left. Of the picks
 * made while one is under way, only the last counts. read is the updated_at of what's being changed, as
 * the server wants it, or undefined when it's gone. */
function useSaver({ change, live, post, read }: {
  change: (d: Draft | undefined) => void
  live: Live
  post: (s: Sent, at: object) => Promise<Page>
  read: (p: Page | undefined) => object | undefined
}) {
  const [saving, setSaving] = useState(false)
  const [failed, setFailed] = useState<Failure>()
  const queue = useRef<{ busy: boolean; waiting?: Sent; newer?: boolean }>({ busy: false })
  function send(first: Sent) {
    if (queue.current.busy) queue.current.waiting = first
    else live.saving(sendAll(first))
  }
  /** Ends in whether everything was saved. */
  async function sendAll(first: Sent): Promise<boolean> {
    let ok = true
    queue.current = { busy: true }
    setSaving(true)
    setFailed(undefined)
    let at = read(undefined) ?? {}
    for (let s: Sent | undefined = first; s; s = queue.current.waiting) {
      queue.current.waiting = undefined
      queue.current.newer = false
      try {
        const p = await post(s, at)
        at = read(p) ?? at
        live.put(p)
        // A later pick stays the one that shows: it's still to be saved, or waits for its text. What was sent is the
        // answer's text now.
        if (!queue.current.waiting && !queue.current.newer) change(s.option === RESET ? { pick: undefined } : { pick: undefined, details: { [s.option]: undefined } })
      } catch (err) {
        const now = err instanceof Refused ? err.page : undefined
        const text = `Not saved: ${(err as Error).message.replace(/\.$/, '')}.`
        ok = false
        if (now && isClosed(now)) {
          live.put(now) // Shut says why, and what wasn't saved
          change({ pick: (queue.current.waiting ?? s).option })
        } else if (now) {
          live.put(now)
          change({ pick: undefined })
          setFailed({ text: `${text} This is how it is now. What you wrote is still here: check it, and pick again.` })
        } else setFailed({ text, again: queue.current.waiting ?? s })
        break
      }
    }
    queue.current = { busy: false }
    setSaving(false)
    return ok
  }
  const picked = () => {
    queue.current.newer = true
  }
  return { saving, failed, setFailed, send, picked }
}

/** A click on an option saves it, with its text. The picked option holds that text, and a button for what's written
 * after the click, or for an option that needs it. */
function PickForm({ page, b, draft, change, saver, stored, answer, needsNote, hint, options, verb, done, children }: {
  page: Page
  b: Blocker
  draft: Draft
  change: (d: Draft | undefined) => void
  saver: ReturnType<typeof useSaver>
  stored: boolean // whether there's something to reset on the server
  answer: Sent | null
  needsNote: (option: string) => boolean
  hint: (pick: string) => string
  options: (p: Picks) => ReactNode
  verb: [first: string, again: string] // the button's name for a new pick, and for more on the saved one
  done: string // what the picked option says once it's saved
  children: ReactNode // what was saved, and what it does
}) {
  const { saving, failed, setFailed, send, picked } = saver
  const pick = draft.pick ?? answer?.option
  const textOf = (option: string) => draft.details?.[option] ?? (option === answer?.option ? answer.note : '')
  const text = pick === undefined ? '' : textOf(pick)
  const changed = (option: string) => option !== answer?.option || oneLine(textOf(option)) !== oneLine(answer.note)
  const unsaved = pick !== undefined && changed(pick)
  // An option that needs text waits for it, and what was saved before stays until then.
  const waits = unsaved && needsNote(pick) && !oneLine(text)
  const set = (option: string) => {
    change({ pick: option })
    picked()
    if ((needsNote(option) && !oneLine(textOf(option))) || (!saving && !changed(option))) return
    send({ option, note: textOf(option) })
  }
  const reset = () => {
    if (stored || saving) return send({ option: RESET, note: '' })
    setFailed(undefined)
    change({ pick: undefined, details: pick === undefined ? {} : { [pick]: undefined } })
  }
  const resetButton = (
    <Button disabled={!stored && !saving && draft.pick === undefined} onClick={reset}>
      Reset
    </Button>
  )
  const box = pick !== undefined && (
    <AnswerBox
      label={pick === OTHER ? 'What to do instead' : undefined}
      value={text}
      onChange={(t) => change({ pick, details: { [pick]: t } })}
      placeholder={hint(pick)}
      readOnly={saving}
      status={saving ? 'Saving…' : waits ? `Not saved: this one needs your text.${stored ? ' What you saved before still counts.' : ''}` : unsaved || failed ? 'Not saved yet.' : done}
    >
      <Button variant={unsaved && !waits ? 'go' : 'default'} disabled={saving || !unsaved || waits} onClick={() => send({ option: pick, note: text })}>
        {pick !== answer?.option ? verb[0] : verb[1]}
      </Button>
      {resetButton}
    </AnswerBox>
  )
  return (
    <form onSubmit={(e) => e.preventDefault()}>
      {options({ pick, saved: saving ? undefined : answer?.option, set, box })}
      {failed && (
        <Failed error={failed.text}>
          {failed.again && (
            <Button variant="text" onClick={() => send(failed.again!)}>
              Try again
            </Button>
          )}
        </Failed>
      )}
      {pick === undefined && stored && <div className="actions">{resetButton}</div>}
      {b.kind !== 'question' && <CopyPrompt prompt={promptFor(page, b, text)} />}
      <div className="state" role="status">
        {pick === undefined ? (
          <p className="soft">
            {b.kind === 'outside' ? 'Clicking an option asks an agent.' : b.kind === 'question' && isWaiting(b.task) ? 'Clicking “No decision” sends it back.' : 'Clicking an option answers it, but does not automatically submit it to the agent.'}
          </p>
        ) : (
          !saving && !unsaved && children
        )}
      </div>
    </form>
  )
}

/** The form of a question. */
function Answer({ live, b, draft, change, box }: FormProps<AskedBlocker>) {
  const { page } = live
  const q = b.task.question!
  const state = stateOf(b.task)
  const started = state === 'completed' ? b.holds.filter((t) => t.status === 'in_progress' || t.status === 'completed') : []
  const saver = useSaver({
    change,
    live,
    // started is what the user saw when they clicked, also for a pick that had to wait.
    post: (s, at) => save(page.slug, `questions/${encodeURIComponent(b.key)}/answer`, { ...s, ...at, started: started.map((t) => t.slug) }),
    read: (p = page) => {
      const question = findTask(p, b.key)?.question
      return question ? { updated_at: question.updated_at } : undefined
    },
  })

  const waiting = isWaiting(b.task)
  const run = runOf(page, b.key)
  const other = startedOn(page, b.key)
  const thread = (
    <Thread
      live={live}
      page={page}
      comments={q.replies}
      run={other ? <StartedBox live={live} started={other} task={b.task} /> : run && !onLine(run) && <RunBox live={live} run={run} back={!q.answer || q.sent_back !== ''} waiting={waiting} other={q.sent_back === 'other'} />}
    />
  )

  // An answer that work relies on, or that isn't in the page's words, is more than a click to replace.
  if (state === 'completed' && !draft.editing && (started.length > 0 || !q.answer)) {
    return (
      <>
        {saver.failed && <Failed error={saver.failed.text} />}
        <Locked
          q={q}
          saved={<Saved page={page} b={b} q={q} />}
          thread={
            <>
              <CommentBox {...box} />
              {thread}
            </>
          }
          edit={() => change({ editing: true })}
        />
      </>
    )
  }
  const hint = (pick: string) =>
    ({
      [NEW]: 'Describe your option (required)',
      [CLARIFY]: 'Say what’s unclear (optional)',
      [WORDS]: 'Say what you decided, or how it went (required)',
      [OTHER]: 'Say what to do instead (required)',
    })[pick] ?? (isChanges(pick) ? 'Say what to change (required)' : 'Add a condition or anything the agent should know (optional)')

  return (
    <>
      {started.length > 0 && <Started tasks={started} />}
      <PickForm
        page={page}
        b={b}
        draft={draft}
        change={change}
        saver={saver}
        verb={['Save answer', 'Save answer']}
        done={(statusOf(page, b).turn === 'review' && !isLive(run)) || (q.sent_back === 'other' && q.status === 'ready') ? 'Saved, not submitted to the agent.' : 'Saved.'}
        stored={state === 'completed' || q.sent_back !== ''}
        answer={q.answer}
        needsNote={(o) => o === NEW || o === WORDS || o === OTHER || isChanges(o)}
        hint={hint}
        options={(picks) => (
          <>
            {(!waiting || q.options.length > 0) && <h3>{waiting ? 'The options so far' : 'Your options'}</h3>}
            {waiting ? (
              q.options.length > 0 && <Options q={q} />
            ) : q.options.length > 0 ? (
              <Options q={q} {...picks} />
            ) : (
              <fieldset className="options" aria-label="Options">
                <Plain value={WORDS} {...picks} name="Answer in words" what="There are no options to pick from. Write your answer, or how it went if this is something to do." />
              </fieldset>
            )}
            <h3>Rejection options</h3>
            <fieldset className="options" aria-label="Rejection options">
              {q.options.length > 0 && !waiting && <Plain value={NEW} {...picks} name="New option" what="None of these. Describe what you want, and that becomes your answer." />}
              <Plain value={CLARIFY} {...picks} name="No decision - please clarify" what="The question goes back to an agent, and the tasks it holds up keep waiting." />
            </fieldset>
            <h3>Manage this blocker</h3>
            <fieldset className="options" aria-label="Manage this blocker">
              <Plain value={OTHER} {...picks} name="Something else instead" what={OTHER_WHAT} />
            </fieldset>
          </>
        )}
      >
        <Saved page={page} b={b} q={q} />
      </PickForm>
      <CommentBox {...box} />
      {thread}
    </>
  )
}

/** The form of a blocker outside the plan. The user can't settle it, so a pick is a task for an agent. */
function Ask({ live, b, draft, change, box }: FormProps<Outside>) {
  const { page } = live
  const request = b.waits.request
  const saver = useSaver({
    change,
    live,
    post: (s, at) => save(page.slug, `blockers/${b.key}/request`, { ...s, ...at }),
    read: (p = page) => {
      const w = allTasks(p).flatMap((t) => t.waits_on).find((w) => w.id === b.key)
      return w && { updated_at: w.updated_at, request_updated_at: w.request?.updated_at ?? '' }
    },
  })
  const task = request ? findTask(page, request.task) : undefined
  const open = request && request.status !== 'completed' ? request : null
  if (open && task && open.status !== 'todo') {
    return (
      <>
        <div className="saved">
          <b>An agent has this</b>
          <p>
            Task <Bits bits={[taskLink(task)]} />: {labelOf(task).toLowerCase()}.
          </p>
        </div>
        <CommentBox {...box} />
      </>
    )
  }
  return (
    <>
      {task && !open && (
        <div className="saved">
          <b>An agent looked into this</b>
          <p>
            Task <Bits bits={[taskLink(task)]} /> is done, and this is still open.{' '}
            {task.log.length > 0 && <a href={`#${task.log[0]}`}>Read what it found</a>}
          </p>
        </div>
      )}
      <PickForm
        page={page}
        b={b}
        draft={draft}
        change={change}
        saver={saver}
        verb={['Ask an agent', 'Update the request']}
        done="Asked."
        stored={open !== null}
        answer={open && { option: open.option, note: open.note }}
        needsNote={(o) => o === NEW}
        hint={(pick) =>
          ({ [NEW]: 'Say what to do instead (required)', [CLARIFY]: 'Say what’s unclear (optional)' })[pick] ?? 'Add anything the agent should know, such as where to look (optional)'
        }
        options={(picks) => (
          <>
            <h3>Ask an agent</h3>
            <fieldset className="options" aria-label="Ask an agent">
              <Plain value={CLARIFY} {...picks} tag="Asked" name="Clarify" what="Explain what this waits for, who does it, and why the work can’t go on without it." />
              <Plain value={NEW} {...picks} tag="Asked" name="New option" what="Don’t just wait for this. Say what to do instead, and an agent changes the plan." />
              <Plain value={CHECK} {...picks} tag="Asked" name="Check now" what="Find out whether this has happened, and resolve it if it has." />
            </fieldset>
          </>
        )}
      >
        {task && (
          <div className="saved">
            <b>Waiting for an agent</b>
            <p>
              It’s in the plan as Task <Bits bits={[taskLink(task)]} />, at High priority. The next agent on this plan does it.
            </p>
          </div>
        )}
      </PickForm>
      <CommentBox {...box} />
    </>
  )
}

type Picks = { pick?: string; saved?: string; set: (v: string) => void; box: ReactNode }
const OTHER_WHAT = 'Don’t decide this. Say what to do instead, such as close it because another question covers it, or skip a task it holds up. An agent does it when you submit.'
type Sent = { option: string; note: string }
const isChanges = (option?: string) => option?.toLowerCase() === 'request changes'
/** A comment as the server saves it. */
const oneLine = (s: string) => s.trim().replace(/\s+/g, ' ')

/** An action has nothing to pick, so it has a button. Once it's done, it can be taken back until a task has started on it. */
function Settle({ live, b, draft, change }: Omit<FormProps<Extract<Yours, { kind: 'ask' }>>, 'box'>) {
  const { page } = live
  const a = b.waits
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const note = draft.details?.done ?? ''
  async function send(body: object) {
    setSaving(true)
    setError('')
    try {
      live.put(await save(page.slug, `blockers/${b.key}/outcome`, { ...body, updated_at: a.updated_at }))
      if ('outcome' in body) change({ pick: undefined, details: 'other' in body ? { other: undefined } : { done: undefined } })
    } catch (err) {
      setError(`Not saved: ${(err as Error).message}`)
      if (err instanceof Refused && err.page) live.put(err.page)
    }
    setSaving(false)
  }
  if (a.state === 'dropped') return <Done page={page} a={a} />
  if (a.state === 'done') {
    const started = b.holds.some(hasStarted)
    return (
      <>
        <Done page={page} a={a} />
        <div className="state" role="status">
          <p>
            {a.status !== 'done' && 'Not reviewed yet: send it to an agent with the button under the list. '}
            <Frees page={page} held={b.holds} /> {!started && (b.holds.length > 0 ? 'You can take this back until a task that waited for it has started.' : 'You can take this back.')}
          </p>
        </div>
        {error && <Failed error={error} />}
        {!started && (
          <div className="actions">
            <Button disabled={saving} onClick={() => send({ reset: true })}>
              Take it back
            </Button>
          </div>
        )}
      </>
    )
  }
  const choice = draft.pick ?? (a.sent_back === 'other' ? OTHER : 'done')
  const instead = draft.details?.other ?? ''
  const doneBox = (
    <AnswerBox label="How it went" value={note} onChange={(t) => change({ details: { done: t } })} placeholder="Say how it went (required to say it’s done)" readOnly={saving}>
      <Button variant={note.trim() ? 'go' : 'default'} disabled={!note.trim() || saving} onClick={() => send({ outcome: note })}>
        {saving ? 'Saving…' : 'It’s done'}
      </Button>
    </AnswerBox>
  )
  // Saved, the note stays as it was sent until it's taken back: an agent may be doing it already.
  const otherBox =
    a.sent_back === 'other' ? (
      <div className="option-answer">
        <div className="saved said">
          <Html html={a.sent_back_html} />
        </div>
        <div className="actions">
          <Button disabled={saving || isLive(runOf(page, a.number))} onClick={() => send({ reset: true })}>
            Take it back
          </Button>
          {a.status === 'open' && a.step === 'failed' ? (
            <span className="failed" role="status">
              The agent didn’t finish{runOf(page, a.number)?.detail ? `: ${runOf(page, a.number)!.detail}` : ''}. Your note is kept.
            </span>
          ) : (
            <span className="soft" role="status">
              {a.status === 'ready' ? 'Saved, not submitted to the agent.' : isLive(runOf(page, a.number)) ? 'An agent is doing what you asked.' : 'Sent.'}
            </span>
          )}
        </div>
      </div>
    ) : (
      <AnswerBox label="What to do instead" value={instead} onChange={(t) => change({ pick: OTHER, details: { other: t } })} placeholder="Say what to do instead (required)" readOnly={saving}>
        <Button variant={instead.trim() ? 'go' : 'default'} disabled={!instead.trim() || saving} onClick={() => send({ other: true, outcome: instead })}>
          {saving ? 'Saving…' : 'Save answer'}
        </Button>
      </AnswerBox>
    )
  const name = `settle-${a.id}`
  return (
    <>
      {error && <Failed error={error} />}
      <form onSubmit={(e) => e.preventDefault()}>
        <h3>How did it go?</h3>
        <fieldset className="options" aria-label="How did it go?">
          <OptionCard name={name} checked={choice === 'done'} onPick={() => change({ pick: 'done' })} answer={doneBox}>
            <b>Done, or how it went</b>
            <span className="what">Say what happened. An agent checks what it can, then frees the tasks it holds up.</span>
          </OptionCard>
        </fieldset>
        <h3>Manage this blocker</h3>
        <fieldset className="options" aria-label="Manage this blocker">
          <OptionCard name={name} checked={choice === OTHER} onPick={() => change({ pick: OTHER })} answer={otherBox}>
            <b>
              Something else instead
              {a.sent_back === 'other' && <em className="ok">Your answer</em>}
            </b>
            <span className="what">You won’t do this. Say what to do instead, such as drop it because a task no longer needs it. An agent does it when you submit.</span>
          </OptionCard>
        </fieldset>
      </form>
      <CopyPrompt prompt={promptFor(page, b, choice === OTHER ? instead : note)} />
    </>
  )
}

/** How an action went, or why nobody needs it anymore. */
const Done = ({ page, a }: { page: Page; a: Action }) =>
  a.state === 'dropped' ? (
    <Dropped page={page} number={a.number} why={a.outcome_html} />
  ) : (
    <div className="saved said">
      <header>
        <b>What you did</b>
        <span>{when(a.done_at)}</span>
      </header>
      <Html html={a.outcome_html} />
    </div>
  )

const hasStarted = (t: Task) => t.status === 'in_progress' || t.status === 'completed'

/** Above one that took another's place: which, and why. */
function Replaces({ page, number }: { page: Page; number: string }) {
  const old = replaces(page, number)
  return (
    old && (
      <p className="soft">
        In place of <a href={old.href}>{old.number}</a>: <Html as="span" html={old.why} />
      </p>
    )
  )
}

/** What an agent resolved because nobody needs it anymore, or because another took its place. */
const Dropped = ({ page, number, why, q }: { page: Page; number: string; why: string; q?: Question }) => {
  const next = replacedBy(page, number)
  return (
    <>
      <div className="saved">
        {next ? (
          <>
            <b>
              <a href={next.href}>{next.number}</a> took its place
            </b>
            <p>
              <Html as="span" html={capital(next.why)} />
            </p>
          </>
        ) : (
          <>
            <b>This was dropped: nobody needs it anymore</b>
            {why && (
              <p>
                <Html as="span" html={capital(why.replace(/^Dropped:\s*/, ''))} />
              </p>
            )}
            <p>There’s nothing to answer.</p>
          </>
        )}
      </div>
      {q && q.options.length > 0 && (
        <>
          <h3>The options were</h3>
          <Options q={q} />
        </>
      )}
    </>
  )
}

/** "Tasks 1.6 (sketch the migration) and 1.7 (build it)". */
const Tasks = ({ tasks }: { tasks: Task[] }) => (
  <>
    {tasks.length > 1 ? 'Tasks' : 'Task'} <Bits bits={list(tasks.map(named))} />
  </>
)

/** What the tasks that waited for something do now that it's settled. */
function Frees({ page, held }: { page: Page; held: Task[] }) {
  const open = held.filter((t) => !isDone(t))
  if (held.length > 0 && open.length === 0) return <>The work that needed this is done.</>
  const ready = open.filter((t) => t.waits_on.length === 0 && t.status === 'todo')
  const started = open.filter((t) => t.status === 'in_progress')
  return (
    <>
      {ready.length > 0 && <><Tasks tasks={ready} /> {isStartable(page) ? 'can start' : ready.length > 1 ? 'need nothing else' : 'needs nothing else'}.</>}
      {started.length > 0 && <> <Tasks tasks={started} /> {started.length > 1 ? 'have' : 'has'} started.</>}
      {open.filter((t) => t.waits_on.length > 0 && t.status !== 'in_progress').map((t) => (
        <Fragment key={t.slug}> <Tasks tasks={[t]} /> still waits for <Bits bits={waitsFor(page, t)} />.</Fragment>
      ))}
    </>
  )
}

const Failed = ({ error, children }: { error: string; children?: ReactNode }) => (
  <p className="failed" role="alert">
    {error} {children}
  </p>
)

function Options({ q, pick, saved, set, box }: { q: Question; pick?: string; saved?: string; set?: (v: string) => void; box?: ReactNode }) {
  const name = useId()
  return (
    <>
      {q.example_html && <Html html={capital(q.example_html)} />}
      <fieldset className="options" aria-label="Options">
        {q.options.map((o) => {
          // With no cost of its own, what the agent wrote about an option is its trade-off.
          const rows = [
            ['Then', o.then_html],
            ['Trade-off', o.cost_html || (o.name_html && o.detail_html)],
          ].filter(([, html]) => html)
          const what = o.cost_html || !o.name_html ? o.detail_html : ''
          const body = (
            <>
              <b>
                {o.name_html ? (
                  <>
                    {o.key}. <Html as="span" html={o.name_html} />
                  </>
                ) : (
                  o.key
                )}
                {q.recommended === o.key && <em>Agent recommends</em>}
                {saved === o.key && pick === o.key && <em className="ok">Your answer</em>}
              </b>
              {what && <Html className="what" html={capital(what)} />}
              {rows.length > 0 && (
                <dl>
                  {rows.map(([label, html]) => (
                    <Fragment key={label}>
                      <dt>{label}</dt>
                      <dd>
                        <Html html={capital(html)} />
                      </dd>
                    </Fragment>
                  ))}
                </dl>
              )}
            </>
          )
          return set ? (
            <OptionCard key={o.key} name={name} checked={pick === o.key} onPick={() => set(o.key)} answer={box}>
              {body}
            </OptionCard>
          ) : (
            <div key={o.key} className="option only">
              <label>{body}</label>
            </div>
          )
        })}
      </fieldset>
      {q.more_html && <Html html={q.more_html} />}
      {q.recommendation_html && (
        <div className="soft recommends">
          <span>The agent recommends: </span>
          <Html html={q.recommendation_html} />
        </div>
      )}
    </>
  )
}

const Plain = ({ value, pick, saved, set, box, name, what, tag = 'Your answer' }: Picks & { value: string; name: string; what: string; tag?: string }) => (
  <OptionCard name="other" checked={pick === value} onPick={() => set(value)} answer={box}>
    <b>
      {name}
      {saved === value && pick === value && <em className="ok">{tag}</em>}
    </b>
    <span className="what">{what}</span>
  </OptionCard>
)

/** What saving did, and what happens next. What was saved is in the thread. */
function Saved({ page, b, q }: { page: Page; b: AskedBlocker; q: Question }) {
  const run = runOf(page, b.key)
  if (!q.sent_back) {
    const late = b.holds.length > 0 && b.holds.every(isDone)
    return (
      <p>
        {!late && q.status !== 'done' && 'Saved. The work that needs it starts once an agent has reviewed it. '}
        <Frees page={page} held={b.holds} />
        {run?.state === 'running' && ' You can leave this page.'}
        {run?.state === 'waiting' && ` ${page.agent.max === 2 ? 'Two' : page.agent.max} checks run at a time.`}
        {(run?.state === 'failed' || run?.state === 'stopped') && q.submit && ' It wasn’t checked.'}
      </p>
    )
  }
  const held = b.holds.filter((t) => !isDone(t))
  return (
    <p>
      {q.sent_back === 'other' ? (
        isLive(run) ? (
          'An agent is doing what you asked. It does all of it, or nothing and gives this back to you. '
        ) : (
          <>An agent does what you asked when you submit it: all of it, or nothing and it gives this back to you. {!page.agent.off && q.submit && 'Use the button under the list. '}</>
        )
      ) : q.sent_back === 'changes' ? (
        'This needs an agent that can change files. The next one on this plan does it, and then it’s yours again. '
      ) : isLive(run) || startedOn(page, b.key) ? (
        'An agent has it, and then it’s yours again. '
      ) : (
        <>The next agent on this plan replies, and then it’s yours again. {!page.agent.off && q.submit && 'To have it now, use the button under the list. '}</>
      )}
      {isWaiting(b.task) && b.task.waits_on.length > 0 && <>You can answer it after <Bits bits={waitsFor(page, b.task, true)} />. </>}
      {held.length > 0 && <><Tasks tasks={held} /> {held.length > 1 ? 'keep' : 'keeps'} waiting.</>}
    </p>
  )
}

/** An answer that can be read, and changed only after asking to. */
const Locked = ({ q, saved, thread, edit }: { q: Question; saved: ReactNode; thread: ReactNode; edit: () => void }) => (
  <>
    {saved}
    {thread}
    <p>
      <Button variant="text" onClick={edit}>
        Change the answer
      </Button>
    </p>
    {q.options.length > 0 && (
      <>
        <h3>The options</h3>
        <Options q={q} />
      </>
    )}
  </>
)

/** An agent that has started on the old answer isn't told about a new one. */
const Started = ({ tasks }: { tasks: Task[] }) => (
  <p className="failed">
    Work that relied on this answer has already started: <Bits bits={tasks.flatMap((t, i) => [i ? ', ' : '', ...named(t)])} />. If you change the answer, tell the agent
    yourself. gad doesn’t.
  </p>
)

/** What an answer frees, and where the question comes from. */
function About({ page, b }: { page: Page; b: Blocker }) {
  const q = b.kind === 'question' ? b.task.question! : undefined
  const shut = isClosed(page)
  const turn = statusOf(page, b).turn
  const answered = shut || (b.kind !== 'outside' && ['ready', 'review', 'done', 'dropped'].includes(turn))
  // A note for Something else instead decides nothing: what it holds up waits for the agent, or for the user again.
  const other = !shut && (q ? q.sent_back : b.kind === 'ask' ? b.waits.sent_back : '') === 'other' && (turn === 'ready' || turn === 'review')
  const more = tasksAfter(page, b.holds).length
  return (
    <div className="about">
      <section>
        <h3>{b.kind === 'outside' ? 'Holds up' : other ? 'What it holds up' : answered ? 'What this held up' : 'If you answer this'}</h3>
        {b.holds.length === 0 && <p>It doesn’t hold up a task in this plan.</p>}
        <ul className="plain">
          {b.holds.map((t) => (
            <li key={t.slug}>
              <Bits bits={named(t)} />
              {b.kind !== 'outside' && !shut && (
                <small>
                  <Bits bits={stillNeeds(page, t, b)} />
                </small>
              )}
            </li>
          ))}
        </ul>
        {more > 0 && (
          <p className="soft">
            {more} more {more === 1 ? 'task comes' : 'tasks come'} after {b.holds.length > 1 ? 'those' : 'that'}.
          </p>
        )}
      </section>
      {q?.undo_html && !shut && (
        <section>
          <h3>Change your mind?</h3>
          <Html html={capital(q.undo_html)} />
        </section>
      )}
      {q && q.see_also.length > 0 && (
        <section>
          <h3>From the plan</h3>
          {q.see_also.map((p, i) => (
            <Passage key={i} {...p} />
          ))}
        </section>
      )}
      {q?.files_html && (
        <section>
          <h3>Files</h3>
          <Html html={q.files_html} />
        </section>
      )}
    </div>
  )
}

const Passage = ({ title, href, html }: Question['see_also'][number]) => {
  const link = href ? <a href={href}>{title}</a> : title
  if (!html) return <p>{link}</p>
  return (
    <details open={html.length < 1500}>
      <summary>{title}</summary>
      <Html html={html} />
      <p>
        <a href={href}>Open in the plan</a>
      </p>
    </details>
  )
}
