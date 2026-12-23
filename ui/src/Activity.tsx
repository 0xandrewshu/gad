import { ArrowRight } from 'lucide-react'
import { FILTER, Select } from './components/Field'
import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { Button } from './components/Button'
import { Table, type Column } from './components/DataTable'
import { Dialog } from './components/Dialog'
import { Paged } from './components/Paged'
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
  NO_FILTERS,
  plain,
  readView,
  resumeCommand,
  writeView,
  type ActivityPage,
  type Day,
  type Entry,
  type Since,
  type Undone,
  type View,
} from './activityData'
import { get, send, undo, useGet } from './api'
import { machineHref, type PageMachine } from './machinesData'
import { tagsOf } from './planOrder'
import { SIZES } from './paging'
import { Stale } from './Stale'
import { TagFilter } from './TagFilter'

/** What a plan's History tab shows: the plan, and whether only the changes since a review. */
export type OnePlan = { slug: string; since: Since; filters?: ReactNode; under?: ReactNode }

/** What agents and the user changed in the plans, newest first, with Undo. With one, it's that plan's History tab: no
 * Plan filter or column, its filters out of the address (which is the tab's), and the plan's own filters and actions. */
export function Activity({ one }: { one?: OnePlan }) {
  const [view, setView] = useState(() => (one ? { ...readView(''), plan: one.slug } : readView(location.search)))
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(SIZES[0])
  const since = one?.since ?? ''
  useEffect(() => setPage(1), [since])
  const path = activityPath(view, page, size, since)
  const { data, error, set } = useGet<ActivityPage>(path)
  const [plans, setPlans] = useState<ListedPlan[]>([])
  const [machines, setMachines] = useState<PageMachine[]>([])
  const [open, setOpen] = useState<Set<string>>(() => new Set())
  const [asking, setAsking] = useState<Asking>()
  const [said, setSaid] = useState('')
  const loadPlans = useCallback(
    () =>
      get<{ plans: ListedPlan[] }>('/api/plans').then(
        (r) => setPlans(r.plans.toSorted((a, b) => a.title.localeCompare(b.title))),
        () => {},
      ),
    [],
  )
  useEffect(() => {
    void loadPlans()
    get<{ machines: PageMachine[] }>('/api/machines').then(
      (r) => setMachines(r.machines.toSorted((a, b) => a.name.localeCompare(b.name))),
      () => {},
    )
  }, [loadPlans])

  function change(to: Partial<View>) {
    const next = { ...view, ...to }
    setView(next)
    if (!('as' in to)) setPage(1) // the layout shows the same entries another way
    if (!one) history.replaceState(null, '', location.pathname + writeView(next))
  }
  const repos = [...new Set(plans.map((p) => p.repo).filter((r) => r !== null))].sort()
  const tags = tagsOf(plans)
  const filtered = view.who || view.kind || (!one && view.plan) || view.repo || view.machine || view.tags.length > 0
  function toggle(id: string) {
    const o = new Set(open)
    if (o.has(id)) o.delete(id)
    else o.add(id)
    setOpen(o)
  }
  async function undone(request: string) {
    setAsking(undefined)
    setSaid(`Undone, as request ${request}. You can undo that too.`)
    void loadPlans() // it may have put back a plan or a tag that the filters offer
    const now = await get<ActivityPage>(activityPath(view, 1, size, since)).catch(() => undefined) // the undo is the newest
    if (now) {
      setPage(1)
      set(now, 'loaded')
      setOpen(new Set(now.entries.slice(0, 1).map((e) => e.id)))
    }
  }

  return (
    <div className={one ? 'activity page' : 'activity'}>
      <p className="soft">
        What agents and you changed in {one ? 'this plan' : 'the plans'}, newest first. You can undo a change, or all of a session’s that show under its name, and later work stays. Each undo is a request
        of its own, with a number.
      </p>
      <div className="filters">
        {one?.filters}
        <Select className={FILTER} aria-label="Who" value={view.who} onChange={(e) => change({ who: e.target.value as View['who'] })}>
          <option value="">Everyone</option>
          <option value="agent">Agents</option>
          <option value="user">You</option>
        </Select>
        <Select className={FILTER} aria-label="Kind of change" value={view.kind} onChange={(e) => change({ kind: e.target.value as View['kind'] })}>
          <option value="">Every change</option>
          <option value="plan">Plans</option>
          <option value="task">Tasks</option>
          <option value="answer">Questions and answers</option>
          <option value="file">Files</option>
        </Select>
        {!one && (
          <Select className={FILTER} aria-label="Plan" value={view.plan} onChange={(e) => change({ plan: e.target.value })}>
            <option value="">All plans</option>
            {view.plan && !plans.some((p) => p.slug === view.plan) && <option value={view.plan}>{view.plan}</option>}
            {plans.map((p) => (
              <option key={p.slug} value={p.slug}>
                {p.title}
              </option>
            ))}
          </Select>
        )}
        {!one && (repos.length > 0 || view.repo) && (
          <Select className={FILTER} aria-label="Repository" value={view.repo} onChange={(e) => change({ repo: e.target.value })}>
            <option value="">All repositories</option>
            {view.repo && !repos.includes(view.repo) && <option value={view.repo}>{view.repo}</option>}
            {repos.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </Select>
        )}
        {(machines.length > 1 || view.machine) && ( // a filter in the URL stays visible, to clear
          <Select className={FILTER} aria-label="Machine" value={view.machine} onChange={(e) => change({ machine: e.target.value })}>
            <option value="">All machines</option>
            {view.machine && !machines.some((m) => m.id === view.machine) && <option value={view.machine}>Another machine</option>}
            {machines.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </Select>
        )}
        {!one && (tags.length > 0 || view.tags.length > 0) && <TagFilter all={tags} tags={view.tags} tagMode={view.tagMode} change={change} of="the changes to" />}
        {filtered && (
          <Button variant="text" onClick={() => change(one ? { ...NO_FILTERS, plan: one.slug } : NO_FILTERS)}>
            Clear
          </Button>
        )}
        <span className="grow" />
        <label>
          Group by{' '}
          <Select className={FILTER} value={view.as} onChange={(e) => change({ as: e.target.value as View['as'] })}>
            <option value="timeline">One timeline</option>
            <option value="sessions">Sessions</option>
            <option value="commands">gad commands</option>
          </Select>
        </label>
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
      ) : data.total === 0 ? (
        <p>
          {/* With a filter set, the review's changes may be there, only filtered out. */}
          {since && !view.who && !view.kind && !view.machine ? `No changes to the plan's text since ${since === 'human' ? 'your' : 'the AI'} review.` : 'No changes match.'}
        </p>
      ) : (
        <Paged
          total={data.total}
          page={page}
          size={size}
          of={['change', 'changes']}
          change={(p, n) => {
            setPage(p)
            setSize(n)
          }}
        >
          {byDay(data.entries).map((d) => (
            <section key={d.day} aria-label={dayName(d.day)}>
              <h2>{dayName(d.day)}</h2>
              <EntryTable day={d} as={view.as} open={open} toggle={toggle} ask={setAsking} onePlan={!!one} />
            </section>
          ))}
        </Paged>
      )}
      {one?.under}
      {data && <Stale error={error} />}
      {asking && <UndoDialog asking={asking} close={() => setAsking(undefined)} done={undone} />}
    </div>
  )
}

/** A plan as GET /api/plans lists it, with what the filters need. */
type ListedPlan = { slug: string; title: string; repo: string | null; tags?: string[] }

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
    <div className="ses-head">
      <b>{who(e)}</b>
      {!e.by_user && (e.directory || e.machine) && <small>{[e.machine?.name, last(e.directory), e.branch].filter(Boolean).join(', ')}</small>}
      <small>{from === to ? from : `${from} to ${to}`}</small>
      <small>{plans.join(', ')}</small>
      {requests.map((r) => (
        <small key={r}>Request {r}</small>
      ))}
      {!e.by_user && e.session && n > 0 && (
        <Button variant="text" className="ml-auto max-[640px]:ml-0" onClick={() => ask({ entries, whole: true })}>
          {n > 1 ? `Undo all ${n}` : 'Undo'}
        </Button>
      )}
    </div>
  )
}

/** A day's entries as a table: one row each, opening to what it changed under it. By session, each session's are under
 * its heading, which says who and where, so the Who column goes. */
function EntryTable({ day, as, open, toggle, ask, onePlan }: {
  day: Day
  as: View['as']
  open: Set<string>
  toggle: (id: string) => void
  ask: (a: Asking) => void
  onePlan: boolean
}) {
  const bySession = as === 'sessions'
  const columns: Column<Entry>[] = [
    {
      key: 'time',
      label: 'Time',
      cell: (e) => (
        <time dateTime={e.end} title={new Date(e.end).toLocaleString()}>
          {clock(e.end)}
        </time>
      ),
    },
    { key: 'subject', label: 'Subject', cell: (e) => e.subjects[0]?.subject ?? '', td: (e) => ({ title: subjectsTitle(e) }) },
    { key: 'change', label: 'Change', cell: (e) => e.subjects[0]?.change ?? '', td: (e) => ({ title: subjectsTitle(e) }) },
    ...(as === 'commands'
      ? [{ key: 'command', label: 'Command', cell: (e: Entry) => commandsOf(e).map((c) => <code key={c}>gad {c}</code>) }]
      : []),
    {
      key: 'what',
      label: 'What changed',
      primary: true,
      cell: (e) => (
        <button type="button" className="what" aria-expanded={open.has(e.id)} onClick={() => toggle(e.id)}>
          <Sentence e={e} />
          {e.undone && <Tag tone="plain" className="ml-2">{e.undone === 'all' ? 'Undone' : 'Partly undone'}</Tag>}
        </button>
      ),
    },
    ...(onePlan
      ? []
      : [
          {
            key: 'plan',
            label: 'Plan',
            cell: (e: Entry) =>
              e.plan.deleted ? <span className="soft">{e.plan.title} (deleted)</span> : <a href={`/plans/${encodeURIComponent(e.plan.slug)}`}>{e.plan.title}</a>,
          },
        ]),
    ...(bySession
      ? []
      : [
          {
            key: 'who',
            label: 'Who',
            cell: (e: Entry) => (
              <>
                {who(e)}
                <small className="sub">{e.by_user ? 'on the page' : [e.machine?.name ?? e.host, e.branch].filter(Boolean).join(', ') || '\u00a0'}</small>
              </>
            ),
          },
        ]),
  ]
  const table = {
    className: 'activity-table',
    columns,
    rowKey: (e: Entry) => e.id,
    rowProps: (e: Entry) => ({ className: e.undone === 'all' ? 'gone' : undefined }),
    under: (e: Entry) => open.has(e.id) && <More e={e} ask={ask} />,
    indent: 1,
  }
  return bySession ? (
    <Table
      {...table}
      groups={day.sessions.map((s) => ({ key: s.key, heading: <SessionHead entries={s.entries} ask={ask} />, rows: s.entries }))}
    />
  ) : (
    <Table {...table} rows={day.entries} />
  )
}

/** Every subject and change of an entry, for a tooltip: "Task: Update; Work log: Create". */
const subjectsTitle = (e: Entry) => e.subjects.map((s) => `${s.subject}: ${s.change}${s.count > 1 ? ` (${s.count})` : ''}`).join('; ') || undefined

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
                <del>{d.from ?? 'none'}</del> <ArrowRight /> <ins>{d.to ?? 'none'}</ins>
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
          <Button className="mt-3" onClick={() => ask({ entries: [e], whole: false })}>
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
    <Dialog kind="undo" title={title} close={close}>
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
