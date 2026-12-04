import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Agents, Clock, RunBox } from './Agents'
import { Refused, save } from './api'
import { Holds, titleOf } from './BlockersSection'
import { Columns, type Open } from './Columns'
import { CopyPrompt } from './CopyPrompt'
import { Bits, capital, Html } from './Html'
import type { Live } from './live'
import { allTasks, blockerHref, blockersOf, findTask, isOpen, isWaiting, labelOf, list, named, promptFor, STATE, stateOf, stillNeeds, taskLink, tasksAfter, waitsFor, type Bit, type Blocker, type Blockers, type Outside, type Yours } from './needs'
import { useCurrentInView } from './Sidebars'
import { groupsOf, lastSaid, replyTo, runOf, statusOf, statusText, TURN } from './status'
import { From, Thread } from './Thread'
import { isDone, type Page, type Question, type Task } from './plan'

/** What the user has picked and written that isn't saved yet, by blocker. editing is for an answer that
 * a click doesn't change until they ask for it. */
export type Drafts = Record<string, Draft | undefined>
type Draft = { pick?: string; note?: string; editing?: boolean }

// Picks that aren't one of the question's options; the server has the same. WORDS is the answer to a
// question without options, and RESET takes back what was saved.
const NEW = 'new'
const CLARIFY = 'clarify'
const WORDS = ''
const RESET = 'reset'
const CHECK = 'check' // only for a blocker outside the plan

/** Forgets a comment in its box once an agent has rewritten the question for it: it's in the thread. */
export function useForgetSent(page: Page, drafts: Drafts, setDrafts: Props['setDrafts']) {
  const saved = useRef<Record<string, string | undefined>>({})
  useEffect(() => {
    const was = saved.current
    saved.current = Object.fromEntries(allTasks(page).filter((t) => t.question).map((t) => [t.slug, t.question!.answer?.note]))
    const gone = Object.keys(was).filter((k) => was[k] !== undefined && saved.current[k] === undefined && oneLine(drafts[k]?.note ?? '') === was[k] && drafts[k])
    if (gone.length > 0) setDrafts((all) => ({ ...all, ...Object.fromEntries(gone.map((k) => [k, undefined])) }))
  }, [page])
}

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
  const { page, put: setPage } = live
  const groups = groupsOf(page, blockers)
  const all = groups.flatMap((g) => g.items)
  const you = all.filter((x): x is Yours => blockers.you.includes(x as Yours))
  // An answered ask is gone from the plan, and so can be one in an old link: show the next that's open.
  const b = all.find((x) => x.key === at) ?? you.find(isOpen) ?? all[0]
  const change = (key: string, d: Draft | undefined) => setDrafts((all) => ({ ...all, [key]: d && { ...all[key], ...d } }))

  // The question that's open stays in sight, also when it moves to another group.
  const picks = useCurrentInView(`${b.key} ${groups.find((g) => g.items.includes(b))!.title}`)
  const heading = useRef<HTMLHeadingElement>(null)
  const shown = useRef<string>(undefined)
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
  const i = yours ? you.indexOf(yours) : -1
  const next = [...you.slice(i + 1), ...you.slice(0, i)].find(isOpen)

  // An older ask is gone once it's settled, so the next question takes its place.
  function settled(p: Page) {
    setPage(p)
    change(b.key, undefined)
    location.replace(next ? blockerHref(next.key) : '#blockers')
    scrollTo(0, 0)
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
                <Group key={g.title} title={g.title} items={g.items} at={b.key} page={page} />
              ))}
            </div>
            {page.status === 'active' && <Agents live={live} blockersOf={blockersOf} />}
          </>
        ),
      }}
      right={{ label: 'About this blocker', content: <About page={page} b={b} /> }}
    >
      <h2 ref={heading} tabIndex={-1}>
        <Html as="span" html={titleOf(b)} />
      </h2>
      <p className="soft turn">
        <span>{yours ? `Question ${you.indexOf(yours) + 1} of ${you.length}` : b.kind === 'outside' ? 'Outside this plan' : 'Yours to answer later'}</span>
        {yours && <TurnNow page={page} b={yours} />}
      </p>
      {(!yours || (b.kind === 'question' && isWaiting(b.task))) && <Later page={page} b={b} />}
      {b.kind === 'question' && b.task.question && <From page={page} comments={b.task.question.replies} />}
      {b.kind === 'question' && b.task.question && <Why q={b.task.question} />}
      {b.kind === 'question' && (
        <Answer key={b.key} live={live} b={b} draft={drafts[b.key] ?? {}} change={(d) => change(b.key, d)} />
      )}
      {yours?.kind === 'ask' && (
        <Settle key={b.key} live={live} b={yours} draft={drafts[b.key] ?? {}} change={(d) => change(b.key, d)} settled={settled} />
      )}
      {b.kind === 'outside' && <Ask key={b.key} live={live} b={b} draft={drafts[b.key] ?? {}} change={(d) => change(b.key, d)} />}
      <Steps all={all} at={all.indexOf(b)} />
    </Columns>
  )
}

/** To the blockers before and after this one, in the order of the list. */
const Steps = ({ all, at }: { all: Blocker[]; at: number }) =>
  all.length > 1 && (
    <nav className="actions steps" aria-label="Previous and next blocker">
      <Step to={all[at - 1]}>← Previous</Step>
      <Step to={all[at + 1]}>Next →</Step>
    </nav>
  )

const Step = ({ to, children }: { to?: Blocker; children: ReactNode }) => (
  <button type="button" className="btn" disabled={!to} onClick={() => to && location.assign(blockerHref(to.key))}>
    {children}
  </button>
)

const Group = ({ title, items, at, page }: { title: string; items: Blocker[]; at: string; page: Page }) => (
  <>
    <h3>{title}</h3>
    {items.map((b) => (
      <a key={b.key} className="pick" href={blockerHref(b.key)} aria-current={b.key === at || undefined}>
        <span className="num">{b.kind === 'question' && b.key}</span>
        <Html as="span" html={titleOf(b)} />
        <PickNote page={page} b={b} />
      </a>
    ))}
  </>
)

/** A blocker's status in words. An agent at work has a clock that runs. */
function TurnText({ page, b }: { page: Page; b: Blocker }) {
  const s = statusOf(page, b)
  if (s.since) return <>{TURN.agent.label}, <Clock since={s.since} /></>
  return statusText(s)
}

/** The same at the right of a question's first line, with a way down to what an agent said. */
function TurnNow({ page, b }: { page: Page; b: Yours }) {
  const { turn } = statusOf(page, b)
  if (turn === 'later' || turn === 'outside') return null
  const said = b.kind === 'question' ? lastSaid(b.task.question!) : undefined
  const what = replyTo(said) ? 'See the agent’s reply' : runOf(page, b.key)?.state === 'failed' ? 'See what went wrong' : ''
  const jump = () => {
    const replies = document.querySelectorAll('.thread > .reply')
    replies[replies.length - 1]?.scrollIntoView({ block: 'center' })
  }
  return (
    <span>
      <span className={`st st-${turn}`}>
        {TURN[turn].mark} <TurnText page={page} b={b} />
      </span>
      {what && (
        <>
          {' · '}
          <button type="button" className="text" onClick={jump}>
            {what}
          </button>
        </>
      )}
    </span>
  )
}

/** The line under a blocker in the list. It's inside a link, so it has none of its own. */
function PickNote({ page, b }: { page: Page; b: Blocker }) {
  const { turn } = statusOf(page, b)
  const line = (mark: string, text: ReactNode, className?: string) => (
    <small className={className}>
      <i>{mark}</i>
      <span>{text}</span>
    </small>
  )
  if (turn === 'later' && b.kind === 'question') {
    const waits = waitsFor(page, b.task)
    return line('⏳', waits.length > 0 ? <>Waiting for <Bits bits={waits.map(unlinked)} /></> : 'On hold')
  }
  if (turn !== 'later' && turn !== 'outside') return line(TURN[turn].mark, <TurnText page={page} b={b} />, `st st-${turn}`)
  const request = b.kind === 'outside' ? b.waits.request : null
  if (request && request.status !== 'completed') return line(STATE[request.status === 'todo' ? 'ready' : 'in_progress'].mark, `Asked an agent, as ${request.task}`)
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

/** When a blocker that isn't the user's to answer clears, or becomes theirs. */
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
  if (b.kind === 'outside' && b.waits.kind === 'date') return <p className="lead">This clears by itself on that day.</p>
  return <p className="lead">This isn’t part of the plan. {b.kind === 'outside' && b.waits.kind === 'task' ? 'It clears by itself when that task is done.' : 'An agent clears it once it has happened.'}</p>
}

type FormProps<B> = { live: Live; b: B; draft: Draft; change: (d: Draft | undefined) => void }
type Decision = Extract<Yours, { kind: 'question' }>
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
        // A later pick stays the one that shows: it's still to be saved, or waits for its comment.
        if (!queue.current.waiting && !queue.current.newer) change(s.option === RESET ? undefined : { pick: undefined })
      } catch (err) {
        const now = err instanceof Refused ? err.page : undefined
        const text = `Not saved: ${(err as Error).message.replace(/\.$/, '')}.`
        ok = false
        if (now) {
          live.put(now)
          change({ pick: undefined })
          setFailed({ text: `${text} This is how it is now. Your comment is still here: check it, and pick again.` })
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

/** A form with no save button. A click on an option saves it, and a comment is saved when the user leaves its box. */
function PickForm({ page, b, draft, change, saver, stored, answer, needsNote, hint, options, children }: {
  page: Page
  b: Blocker
  draft: Draft
  change: (d: Draft | undefined) => void
  saver: ReturnType<typeof useSaver>
  stored: boolean // whether there's something to reset on the server
  answer: Sent | null
  needsNote: (option: string) => boolean
  hint: (pick?: string) => string
  options: (p: Picks) => ReactNode
  children: ReactNode // what was saved, and what it does
}) {
  const { saving, failed, setFailed, send, picked } = saver
  const comments = useId()
  const pick = draft.pick ?? answer?.option
  const note = draft.note ?? answer?.note ?? ''
  // An option that needs a comment waits for it, and what was saved before stays until then.
  const waits = pick !== undefined && needsNote(pick) && oneLine(note) === ''
  const same = (option?: string) => option === answer?.option && oneLine(note) === (answer?.note ?? '')
  const trySend = (option?: string) => {
    if (option === undefined || (needsNote(option) && oneLine(note) === '') || (!saving && same(option))) return
    send({ option, note })
  }
  const set = (option: string) => {
    change({ pick: option })
    picked()
    trySend(option)
  }
  return (
    <form onSubmit={(e) => e.preventDefault()}>
      {options({ pick, saved: saving ? undefined : answer?.option, set })}
      <h3 id={comments}>Comments</h3>
      <textarea aria-labelledby={comments} value={note} placeholder={hint(pick)} onChange={(e) => change({ note: e.target.value })} onBlur={() => trySend(pick)} />
      <Actions page={page} b={b} note={note}>
        <button
          type="button"
          className="btn"
          disabled={!stored && !saving && draft.pick === undefined && note === ''}
          onClick={() => {
            if (stored || saving) return send({ option: RESET, note: '' })
            setFailed(undefined)
            change(undefined)
          }}
        >
          Reset answer
        </button>
      </Actions>
      {failed && (
        <Failed error={failed.text}>
          {failed.again && (
            <button type="button" className="text" onClick={() => send(failed.again!)}>
              Try again
            </button>
          )}
        </Failed>
      )}
      <div className="state" role="status">
        {saving ? (
          <p className="soft">Saving…</p>
        ) : pick === undefined ? (
          <p className="soft">{oneLine(note) ? 'Pick an option to save your comment.' : 'Clicking an option saves it.'}</p>
        ) : waits ? (
          <p className="soft">Not saved yet: this one needs a comment.{stored && ' Until then, what you saved before still counts.'}</p>
        ) : !same(pick) ? (
          !failed && <p className="soft">Your comment is saved when you click outside its box.</p>
        ) : (
          children
        )}
      </div>
    </form>
  )
}

/** The form of a question. */
function Answer({ live, b, draft, change }: FormProps<Decision>) {
  const { page } = live
  const q = b.task.question!
  const state = stateOf(b.task)
  const started = state === 'completed' ? b.holds.filter((t) => t.status === 'in_progress' || t.status === 'completed') : []
  const saver = useSaver({
    change,
    live,
    // started is what the user saw when they clicked, also for a pick that had to wait.
    post: (s, at) => save(page.slug, `tasks/${encodeURIComponent(b.key)}/answer`, { ...s, ...at, started: started.map((t) => t.slug) }),
    read: (p = page) => {
      const question = findTask(p, b.key)?.question
      return question ? { updated_at: question.updated_at } : undefined
    },
  })

  const waiting = isWaiting(b.task)
  const run = runOf(page, b.key)
  const thread = <Thread page={page} comments={q.replies} run={run && <RunBox live={live} run={run} back={!q.answer || q.sent_back !== ''} waiting={waiting} />} />

  // An answer that work relies on, or that isn't in the page's words, is more than a click to replace.
  if (state === 'completed' && !draft.editing && (started.length > 0 || !q.answer)) {
    return (
      <>
        {saver.failed && <Failed error={saver.failed.text} />}
        <Locked q={q} thread={thread} edit={() => change({ editing: true })} />
      </>
    )
  }
  const hint = (pick?: string) =>
    ({
      [NEW]: 'Describe your option (required)',
      [CLARIFY]: 'Say what’s unclear (optional)',
      [WORDS]: 'Say what you decided, or how it went (required)',
    })[pick ?? '-'] ?? (isChanges(pick) ? 'Say what to change (required)' : 'Add a condition or anything the agent should know (optional)')

  return (
    <>
      {started.length > 0 && <Started tasks={started} />}
      <PickForm
        page={page}
        b={b}
        draft={draft}
        change={change}
        saver={saver}
        stored={state === 'completed' || q.sent_back !== ''}
        answer={q.answer}
        needsNote={(o) => o === NEW || o === WORDS || isChanges(o)}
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
                <Plain value={WORDS} {...picks} name="Answer in words" what="There are no options to pick from. Write your answer in Comments, or how it went if this is something to do." />
              </fieldset>
            )}
            <h3>Rejection options</h3>
            <fieldset className="options" aria-label="Rejection options">
              {q.options.length > 0 && !waiting && <Plain value={NEW} {...picks} name="New option" what="None of these. Describe what you want in Comments, and that becomes your answer." />}
              <Plain value={CLARIFY} {...picks} name="No decision - please clarify" what="The question goes back to an agent, and the tasks it holds up keep waiting." />
            </fieldset>
          </>
        )}
      >
        <Saved b={b} q={q} />
      </PickForm>
      {thread}
    </>
  )
}

/** The form of a blocker outside the plan. The user can't settle it, so a pick is a task for an agent. */
function Ask({ live, b, draft, change }: FormProps<Outside>) {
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
      <div className="saved">
        <b>An agent has this</b>
        <p>
          Task <Bits bits={[taskLink(task)]} />: {labelOf(task).toLowerCase()}.
        </p>
      </div>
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
        stored={open !== null}
        answer={open && { option: open.option, note: open.note }}
        needsNote={(o) => o === NEW}
        hint={(pick) =>
          ({ [NEW]: 'Say what to do instead (required)', [CLARIFY]: 'Say what’s unclear (optional)' })[pick ?? '-'] ?? 'Add anything the agent should know, such as where to look (optional)'
        }
        options={(picks) => (
          <>
            <h3>Ask an agent</h3>
            <fieldset className="options" aria-label="Ask an agent">
              <Plain value={CLARIFY} {...picks} name="Clarify" what="Explain what this waits for, who does it, and why the work can’t go on without it." />
              <Plain value={NEW} {...picks} name="New option" what="Don’t just wait for this. Say in Comments what to do instead, and an agent changes the plan." />
              <Plain value={CHECK} {...picks} name="Check now" what="Find out whether this has happened, and clear it if it has." />
            </fieldset>
          </>
        )}
      >
        {task && (
          <div className="saved">
            <b>Waiting for an agent</b>
            <p>
              It’s in the plan as Task <Bits bits={[taskLink(task)]} />, at High priority. An agent working on this plan picks it up when its turn comes.
            </p>
          </div>
        )}
      </PickForm>
    </>
  )
}

type Picks = { pick?: string; saved?: string; set: (v: string) => void }
type Sent = { option: string; note: string }
const isChanges = (option?: string) => option?.toLowerCase() === 'request changes'
/** A comment as the server saves it. */
const oneLine = (s: string) => s.trim().replace(/\s+/g, ' ')

/** An older ask is a line of text with nothing to pick, and can't be taken back, so it has a button. */
function Settle({ live, b, draft, change, settled }: FormProps<Extract<Yours, { kind: 'ask' }>> & { settled: (p: Page) => void }) {
  const { page } = live
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const comments = useId()
  const note = draft.note ?? ''
  async function send() {
    setSaving(true)
    setError('')
    try {
      settled(await save(page.slug, `blockers/${b.key}/outcome`, { outcome: note, updated_at: b.waits.updated_at }))
    } catch (err) {
      setError(`Not saved: ${(err as Error).message}`)
      if (err instanceof Refused && err.page) live.put(err.page)
    }
    setSaving(false)
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (note.trim() && !saving) send()
      }}
    >
      <h3 id={comments}>Comments</h3>
      <textarea aria-labelledby={comments} value={note} placeholder="Say what you decided, or how it went (required)" onChange={(e) => change({ note: e.target.value })} />
      {error && <Failed error={error} />}
      <Actions page={page} b={b} note={note}>
        <button type="submit" className="btn go" disabled={!note.trim() || saving}>
          {saving ? 'Saving…' : 'Save answer'}
        </button>
      </Actions>
    </form>
  )
}

const Failed = ({ error, children }: { error: string; children?: ReactNode }) => (
  <p className="failed" role="alert">
    {error} {children}
  </p>
)

function Options({ q, pick, saved, set }: { q: Question; pick?: string; saved?: string; set?: (v: string) => void }) {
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
          return (
            <label key={o.key} className={set ? 'option' : 'option only'}>
              {set && <input type="radio" name={name} checked={pick === o.key} onChange={() => set(o.key)} />}
              <b>
                {o.name_html ? (
                  <>
                    {o.key}. <Html as="span" html={o.name_html} />
                  </>
                ) : (
                  o.key
                )}
                {q.recommended === o.key && <em>Agent recommends</em>}
                {saved === o.key && pick === o.key && <em className="ok">Saved</em>}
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
            </label>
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

const Plain = ({ value, pick, saved, set, name, what }: Picks & { value: string; name: string; what: string }) => (
  <label className="option">
    <input type="radio" name="other" checked={pick === value} onChange={() => set(value)} />
    <b>
      {name}
      {saved === value && pick === value && <em className="ok">Saved</em>}
    </b>
    <span className="what">{what}</span>
  </label>
)

/** What saving did. What was saved is in the thread. */
function Saved({ b, q }: { b: Decision; q: Question }) {
  const held = b.holds.filter((t) => !isDone(t))
  if (!q.sent_back) return <p className="soft">Saved.</p>
  return (
    <p className="soft">
      There’s no decision yet, so {held.length > 0 ? <>it still holds up <Bits bits={list(held.map(named))} /></> : 'it stays open'}. It comes back to you once an agent has{' '}
      {q.sent_back === 'changes' ? 'made the changes' : 'rewritten the question'}
      {isWaiting(b.task) && ', and what it waits for is done'}.
    </p>
  )
}

/** An answer that can be read, and changed only after asking to. */
const Locked = ({ q, thread, edit }: { q: Question; thread: ReactNode; edit: () => void }) => (
  <>
    {thread}
    <p>
      <button type="button" className="text" onClick={edit}>
        Change the answer
      </button>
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

/** The buttons under a form. A question is submitted to an agent, so only the others have a prompt to copy. */
const Actions = ({ page, b, note, children }: { page: Page; b: Blocker; note: string; children: ReactNode }) =>
  b.kind === 'question' ? <div className="actions">{children}</div> : <CopyPrompt prompt={promptFor(page, b, note)}>{children}</CopyPrompt>

/** What an answer frees, and where the question comes from. */
function About({ page, b }: { page: Page; b: Blocker }) {
  const q = b.kind === 'question' ? b.task.question! : undefined
  const answered = b.kind === 'question' && stateOf(b.task) === 'completed'
  const more = tasksAfter(page, b.holds).length
  return (
    <div className="about">
      <section>
        <h3>{b.kind === 'outside' ? 'Holds up' : answered ? 'What this held up' : 'If you answer this'}</h3>
        {b.holds.length === 0 && <p>It doesn’t hold up a task in this plan.</p>}
        <ul className="plain">
          {b.holds.map((t) => (
            <li key={t.slug}>
              <Bits bits={named(t)} />
              {b.kind !== 'outside' && (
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
      {q?.undo_html && (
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
      {b.kind === 'question' && (
        <section>
          <h3>In the plan</h3>
          <p>
            <Bits bits={[{ text: `Decision ${b.key}`, href: `#${b.task.breakdown[0] ?? b.task.anchor}` }]} />
          </p>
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
