import { useEffect, useState, type ReactNode } from 'react'
import { Button } from './components/Button'
import { Dialog } from './components/Dialog'
import { Tag } from './components/Tag'
import {
  activityPath,
  byDay,
  canUndo,
  changesOf,
  commandsOf,
  dayName,
  goesBack,
  inTheWay,
  KINDS,
  plain,
  readView,
  resumeCommand,
  writeView,
  type ActivityPage,
  type Entry,
  type Undone,
  type View,
} from './activityData'
import { get, send, undo, useGet } from './api'
import { machineHref, onMachine, type PageMachine } from './machinesData'
import { Stale } from './Stale'
import { TopBar } from './TopBar'

/** What agents and the user changed in the plans, newest first, with Undo. */
export function Activity() {
  const [view, setView] = useState(() => readView(location.search))
  const path = activityPath(view)
  const { data, error, set } = useGet<ActivityPage>(path)
  const [older, setOlder] = useState<{ path: string; entries: Entry[]; next?: string }>()
  const [plans, setPlans] = useState<{ slug: string; title: string }[]>([])
  const [machines, setMachines] = useState<PageMachine[]>([])
  const [open, setOpen] = useState<Set<string>>(() => new Set())
  const [asking, setAsking] = useState<Asking>()
  const [said, setSaid] = useState('')
  useEffect(() => {
    get<{ plans: { slug: string; title: string }[] }>('/api/plans').then(
      (r) => setPlans(r.plans.toSorted((a, b) => a.title.localeCompare(b.title))),
      () => {},
    )
    get<{ machines: PageMachine[] }>('/api/machines').then(
      (r) => setMachines(r.machines.toSorted((a, b) => a.name.localeCompare(b.name))),
      () => {},
    )
  }, [])

  function change(to: Partial<View>) {
    const next = { ...view, ...to }
    setView(next)
    history.replaceState(null, '', location.pathname + writeView(next))
  }
  const more = older?.path === path ? older : undefined
  const entries = [...(data?.entries ?? []), ...(more?.entries ?? [])]
  const next = more ? more.next : data?.next
  async function loadOlder() {
    if (!next) return
    const page = await get<ActivityPage>(activityPath(view, next))
    setOlder({ path, entries: [...(more?.entries ?? []), ...page.entries], next: page.next })
  }
  function toggle(id: string) {
    const o = new Set(open)
    if (o.has(id)) o.delete(id)
    else o.add(id)
    setOpen(o)
  }
  async function undone(request: string) {
    setAsking(undefined)
    setSaid(`Undone, as request ${request}. You can undo that too.`)
    const now = await get<ActivityPage>(path).catch(() => undefined)
    if (now) {
      setOlder(undefined)
      set(now, 'loaded')
      setOpen(new Set(now.entries.slice(0, 1).map((e) => e.id)))
    }
  }

  return (
    <>
      <TopBar at="activity" />
      <main className="page activity">
        <h1>Activity</h1>
        <p className="soft">
          What agents and you changed in the plans, newest first. You can undo a change or a whole session, and later work stays. Each undo is a request of its own, with a
          number.
        </p>
        <div className="filters">
          <select aria-label="Who" value={view.who} onChange={(e) => change({ who: e.target.value as View['who'] })}>
            <option value="">Everyone</option>
            <option value="agent">Agents</option>
            <option value="user">You</option>
          </select>
          <select aria-label="Kind of change" value={view.kind} onChange={(e) => change({ kind: e.target.value as View['kind'] })}>
            <option value="">Every change</option>
            <option value="plan">Plans</option>
            <option value="task">Tasks</option>
            <option value="answer">Questions and answers</option>
            <option value="file">Files</option>
          </select>
          <select aria-label="Plan" value={view.plan} onChange={(e) => change({ plan: e.target.value })}>
            <option value="">All plans</option>
            {view.plan && !plans.some((p) => p.slug === view.plan) && <option value={view.plan}>{view.plan}</option>}
            {plans.map((p) => (
              <option key={p.slug} value={p.slug}>
                {p.title}
              </option>
            ))}
          </select>
          {(machines.length > 1 || view.machine) && ( // a filter in the URL stays visible, to clear
            <select aria-label="Machine" value={view.machine} onChange={(e) => change({ machine: e.target.value })}>
              <option value="">All machines</option>
              {view.machine && !machines.some((m) => m.id === view.machine) && <option value={view.machine}>Another machine</option>}
              {machines.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          )}
          <label>
            Show as{' '}
            <select value={view.as} onChange={(e) => change({ as: e.target.value as View['as'] })}>
              <option value="sessions">Sessions</option>
              <option value="timeline">One timeline</option>
              <option value="commands">gad commands</option>
            </select>
          </label>
          <span className="soft" role="status">
            {data && `${entries.length}${next ? '+' : ''} ${entries.length === 1 ? 'change' : 'changes'}`}
          </span>
        </div>
        <p className="said" role="status">
          {said}
        </p>
        {!data ? (
          error ? (
            <p role="alert">Can't load the activity: {error}</p>
          ) : (
            <p>Loading…</p>
          )
        ) : entries.length === 0 ? (
          <p>No changes match.</p>
        ) : (
          byDay(entries).map((d) => (
            <section key={d.day} aria-label={dayName(d.day)}>
              <h2>{dayName(d.day)}</h2>
              {view.as === 'sessions'
                ? d.sessions.map((s) => (
                    <section className="ses" key={s.key} aria-label={`${who(s.entries[0])}, ${clock(s.entries.at(-1)!.start)}`}>
                      <SessionHead entries={s.entries} ask={setAsking} />
                      {s.entries.map((e) => (
                        <Row key={e.id} e={e} as={view.as} open={open.has(e.id)} toggle={toggle} ask={setAsking} />
                      ))}
                    </section>
                  ))
                : d.entries.map((e) => <Row key={e.id} e={e} as={view.as} open={open.has(e.id)} toggle={toggle} ask={setAsking} />)}
            </section>
          ))
        )}
        {next && (
          <Button className="older" onClick={loadOlder}>
            Show older changes
          </Button>
        )}
        {data && <Stale error={error} />}
        {asking && <UndoDialog asking={asking} close={() => setAsking(undefined)} done={undone} />}
      </main>
    </>
  )
}

/** An undo to ask about: some entries, or a whole session's on this page. */
type Asking = { entries: Entry[]; whole: boolean }

const clock = (at: string) => new Date(at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const short = (s: string) => s.slice(0, 8)
const last = (path?: string) => path?.split('/').filter(Boolean).pop() ?? ''

function who(e: Entry): string {
  if (e.by_user) return 'You'
  if (!e.session) return 'gad'
  return 'Agent'
}

function SessionHead({ entries, ask }: { entries: Entry[]; ask: (a: Asking) => void }) {
  const e = entries[0]
  const from = clock(entries.at(-1)!.start)
  const to = clock(e.end)
  const plans = [...new Set(entries.map((x) => x.plan.title))]
  const n = entries.filter(canUndo).length
  const requests = [...new Set(entries.map((x) => x.request).filter(Boolean))]
  return (
    <header>
      <b>{who(e)}</b>
      {!e.by_user && (e.directory || e.machine) && <small>{[e.machine?.name, last(e.directory), e.branch].filter(Boolean).join(', ')}</small>}
      <small>{from === to ? from : `${from} to ${to}`}</small>
      <small>{plans.join(', ')}</small>
      {requests.map((r) => (
        <small key={r}>Request {r}</small>
      ))}
      {!e.by_user && e.session && n > 0 && (
        <Button variant="text" onClick={() => ask({ entries, whole: true })}>
          {n > 1 ? `Undo all ${n}` : 'Undo'}
        </Button>
      )}
    </header>
  )
}

function Row({ e, as, open, toggle, ask }: { e: Entry; as: View['as']; open: boolean; toggle: (id: string) => void; ask: (a: Asking) => void }) {
  const tag = e.undone === 'all' ? 'Undone' : e.undone === 'some' ? 'Partly undone' : KINDS[e.kind]
  return (
    <>
      <button type="button" className={`ev${e.undone === 'all' ? ' gone' : ''}`} aria-expanded={open} onClick={() => toggle(e.id)}>
        <time dateTime={e.end} title={new Date(e.end).toLocaleString()}>
          {clock(e.end)}
        </time>
        <span>
          {as === 'commands' && <code>gad {commandsOf(e).join(', ')}</code>} <Sentence e={e} />
          {as !== 'sessions' && (
            <small className="sub">
              {who(e)} {e.machine ? onMachine(e.machine, e.branch) : e.branch && `on ${e.branch}`}, {e.plan.title}
            </small>
          )}
        </span>
        <Tag tone={e.undone ? 'plain' : 'quiet'}>{tag}</Tag>
      </button>
      {open && <More e={e} ask={ask} />}
    </>
  )
}

const Sentence = ({ e }: { e: Entry }) => (
  <span className="sentence">
    {e.sentence.map((p, i) => (p.bold ? <b key={i}>{p.text}</b> : <span key={i}>{p.text}</span>))}
  </span>
)

function More({ e, ask }: { e: Entry; ask: (a: Asking) => void }) {
  return (
    <div className="more">
      <dl>
        {e.undone && (
          <>
            <dt>Undone</dt>
            <dd>{e.undone === 'all' ? 'All of it' : 'Some of its changes'}</dd>
          </>
        )}
        {e.details.map((d, i) => (
          <Item key={i} label={d.label}>
            {d.from !== undefined || d.to !== undefined ? (
              <>
                <del>{d.from ?? 'none'}</del> → <ins>{d.to ?? 'none'}</ins>
              </>
            ) : (
              <span className="pre">{d.text}</span>
            )}
          </Item>
        ))}
        {!!e.more && <Item label="And">{e.more} more</Item>}
        <Item label="Plan">
          {e.plan.deleted ? (
            `${e.plan.title} (deleted)`
          ) : (
            <a href={`/plans/${encodeURIComponent(e.plan.slug)}`}>{e.plan.title}</a>
          )}
        </Item>
        <Item label={e.changes.length > 1 ? 'Commands' : 'Command'}>
          {commandsOf(e).map((c) => (
            <code key={c}>gad {c}</code>
          ))}
        </Item>
        {e.request && <Item label="Request">{e.request}</Item>}
        {e.by_user ? (
          <Item label="Session">you, on the page</Item>
        ) : !e.session ? (
          <Item label="Made by">gad itself</Item>
        ) : (
          <>
            <Item label="Session">
              <code title={e.session}>{short(e.session)}</code> {e.agent && <small className="soft">{e.agent}</small>} <CopyButton text={resumeCommand(e)} label="Copy resume command" />
            </Item>
            {e.machine && (
              <Item label="Machine">
                <a href={machineHref(e.machine)}>{e.machine.name}</a>
                {e.host && <small className="soft"> hostname {e.host} then</small>}
              </Item>
            )}
            {e.repo && <Item label="Repository">{e.repo}</Item>}
            {e.directory && (
              <Item label="Folder">
                <code>{e.directory}</code>
                {e.host && !e.machine && <small className="soft"> on {e.host}</small>}
              </Item>
            )}
            {e.branch && (
              <Item label="Branch">
                <code>{e.branch}</code>
              </Item>
            )}
            {e.commit && (
              <Item label="Commit">
                <code title={e.commit}>{e.commit.slice(0, 7)}</code>
              </Item>
            )}
          </>
        )}
      </dl>
      {e.undo_asked ? (
        <p className="soft">
          Undo asked, in <a href={`/requests/${e.undo_asked}`}>request {e.undo_asked}</a>.
        </p>
      ) : (
        canUndo(e) && (
          <Button onClick={() => ask({ entries: [e], whole: false })}>
            Undo
          </Button>
        )
      )}
    </div>
  )
}

const Item = ({ label, children }: { label: string; children: ReactNode }) => (
  <>
    <dt>{label}</dt>
    <dd>{children}</dd>
  </>
)

function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState('')
  const copy = () =>
    navigator.clipboard.writeText(text).then(
      () => setDone('Copied'),
      () => setDone(`Copy this: ${text}`),
    )
  return (
    <>
      <Button variant="text" onClick={copy} title={text}>
        {label}
      </Button>{' '}
      <small className="soft" role="status">
        {done}
      </small>
    </>
  )
}

/** A list, with what's past the first 8 folded away. */
function Lines({ lines }: { lines: string[] }) {
  const li = (l: string, i: number) => <li key={i}>{l}</li>
  return (
    <>
      <ul>{lines.slice(0, 8).map(li)}</ul>
      {lines.length > 8 && (
        <details>
          <summary>{lines.length - 8} more</summary>
          <ul>{lines.slice(8).map(li)}</ul>
        </details>
      )}
    </>
  )
}

/** Says what an undo would do, from a dry run, and does it. With later work in the way, it gives the command instead. */
function UndoDialog({ asking, close, done }: { asking: Asking; close: () => void; done: (request: string) => void }) {
  const [preview, setPreview] = useState<Undone>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const { entries, whole } = asking
  const e = entries[0]
  const plans = [...new Set(entries.map((x) => x.plan.title))]
  const slug = new Set(entries.map((x) => x.plan.slug)).size === 1 ? e.plan.slug : undefined
  const title = whole
    ? `Undo: ${entries.filter(canUndo).length} changes to ${plans.join(', ')}, by session ${short(e.session ?? '')}`
    : `Undo: ${plain(e.sentence)}`.slice(0, 200)
  const body = { changes: changesOf(entries), title }
  useEffect(() => {
    undo({ ...body, dry_run: true }).then(setPreview, (err: Error) => setError(err.message))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, for what was asked
  }, [])
  async function go() {
    setBusy(true)
    setError('')
    try {
      const r = await undo({ ...body, dry_run: false })
      done(r.request?.slug ?? '')
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  const r = preview?.result
  const inWay = preview?.conflicts ?? []
  return (
    <Dialog className="undo" title={title} close={close}>
      <p>
        {whole
          ? `${entries.length} ${entries.length === 1 ? 'entry' : 'entries'} in ${plans.join(', ')}: all that this session did from ${clock(entries.at(-1)!.start)} to ${clock(e.end)} on this page. Other sessions' work stays.`
          : `Changed at ${clock(e.end)}, in ${e.plan.title}.`}
      </p>
      {!preview && !error && <p>Checking what would change…</p>}
      {inWay.length > 0 && (
        <>
          <h3>Later work is in the way</h3>
          <ul>
            {inWay.map((c) => (
              <li key={c.entity + c.row_id + (c.field ?? '')}>{inTheWay(c, slug)}</li>
            ))}
          </ul>
          <AskAgent preview={preview!} changes={body.changes} title={body.title} />
        </>
      )}
      {r && (
        <>
          <h3>What goes back</h3>
          <Lines lines={r.rows.map((x) => goesBack(x, slug))} />
          {r.started.length > 0 && (
            <>
              <h3>Your code stays as it is</h3>
              <p>Undo only changes the plan. These tasks were started or finished since: check that their code still fits it.</p>
              <ul>
                {r.started.map((s) => (
                  <li key={s.change_id + s.ref}>
                    {s.ref} {s.title}{' '}
                    <small className="soft">
                      {s.status}
                      {s.commit_hash && (
                        <>
                          , commit <code>{s.commit_hash.slice(0, 7)}</code>
                        </>
                      )}
                    </small>
                  </li>
                ))}
              </ul>
            </>
          )}
          <p className="soft">Nothing is in the way, so gad does it at once. It becomes a request, which you can undo too.</p>
        </>
      )}
      {error && <p role="alert">{error}</p>}
      <div className="actions">
        {r && (
          <Button variant="go" onClick={go} disabled={busy}>
            Undo
          </Button>
        )}
        {inWay.length > 0 && <CopyButton text={preview!.command} label="Copy command" />}
        <Button onClick={close}>
          Cancel
        </Button>
      </div>
    </Dialog>
  )
}

/** When later work is in the way: ask an agent to undo, which keeps the later work or asks you; without one, the command. */
export function AskAgent({ preview, changes, title }: { preview: Undone; changes: string[]; title: string }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  if (!preview.can_ask)
    return (
      <>
        <p>
          gad can't undo this by itself, so nothing changes. Claude Code can't be started here, so run this command in the repo. It keeps
          the later edits, or with --resolve=old puts the old text back over them.
        </p>
        <pre className="cmd">
          <code>{preview.command}</code>
        </pre>
      </>
    )
  async function go() {
    setBusy(true)
    setError('')
    try {
      const r = await send<{ request: { slug: string } }>('/api/undo/ask', { changes, title })
      location.assign(`/requests/${r.request.slug}`)
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  return (
    <>
      <p>
        gad can't undo this by itself. An agent can work out how, and keep that work. It asks you what it can't settle, and until then
        nothing changes. It uses your Claude plan's limits.
      </p>
      {error && <p className="failed">{error}</p>}
      <Button variant="go" disabled={busy} onClick={go}>
        Ask an agent to undo
      </Button>
    </>
  )
}
