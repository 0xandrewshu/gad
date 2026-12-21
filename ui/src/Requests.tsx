import { useRef, useState } from 'react'
import { MarkIcon } from './components/icons'
import { send, setRequestPriority, useGet } from './api'
import { Band } from './components/Band'
import { Button } from './components/Button'
import { DataTable, type Column } from './components/DataTable'
import { Dialog } from './components/Dialog'
import { PickPage, PickRest, usePicked, type Pick } from './components/PickPage'
import { RequestDrawer } from './components/RequestDrawer'
import { useLatest } from './latest'
import { isOpen, readFolds, shortTitle, toggleFold, type Plan } from './planOrder'
import { BulkPriority, PriorityControl } from './Priority'
import type { Priority } from './priority'
import { RequestForm } from './RequestForm'
import { canReopen, dropCall, eachPlan, groups, holdsDrafts, inFlight, nextSort, readSort, requestPath, sortOf, sortRequests, statusOf, turnOf, writeQuery, type Listed, type RequestGroup, type RequestPage, type RequestPlan, type Sort, type SortColumn } from './requestsData'
import { Stale } from './Stale'
import { inOrder } from './tagEdit'
import { when } from './time'
import { TopBar } from './TopBar'

/** The path of the request form, in the place of a request's number: the list with the form open. */
const NEW = 'new'

/** The Requests page: the requests by whose turn it
 * is, and + New request, which opens the request form. Each request has its own page (RequestView). */
export function Requests() {
  const list = useGet<{ requests: Listed[] }>('/api/requests')
  const all = list.data?.requests
  const latest = useLatest(all)
  const [sort, setSort] = useState(() => readSort(location.search))
  const [folds, setFolds] = useState(() => readFolds(new URLSearchParams(location.search)))
  const listed = useGet<{ plans: Plan[] }>('/api/plans')
  const plans = listed.data?.plans ?? []
  // What to call each request's plans: their titles once they're here, and the slug of one that's been deleted.
  const titles = new Map(plans.map((p) => [p.id, p.title]))
  const nameOf = (p: RequestPlan) => titles.get(p.plan_id) ?? (listed.data || listed.error ? p.plan_slug : '')
  const [asking, setAsking] = useState(() => location.pathname === requestPath(NEW))
  const opener = useRef<HTMLElement>(null)
  const { picked, setPicked, pick, rest } = usePicked()
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState('')
  const [dropping, setDropping] = useState(false)
  const [queue] = useState(inOrder) // a row's change waits for a change of many, and so stays when it was made later
  function close() {
    setAsking(false)
    history.replaceState(null, '', `/requests${writeQuery(sort, folds)}`)
  }
  function sortBy(now: Sort, column: SortColumn) {
    const next = nextSort(now, column)
    setSort(next)
    history.replaceState(null, '', location.pathname + writeQuery(next, folds))
  }
  function fold(key: string) {
    const next = toggleFold(key, folds)
    setFolds(next)
    history.replaceState(null, '', location.pathname + writeQuery(sort, next))
  }
  /** Shows a request as a call left it, until the list loads again. */
  const show = ({ request }: RequestPage) => list.set({ requests: (latest.current ?? []).map((r) => (r.slug === request.slug ? { ...r, ...request } : r)) }, 'saved')
  /** Saves a request's priority, and shows it in the list. It throws the reason when gad refuses. */
  const savePriority = async (number: string, priority: Priority) => show(await setRequestPriority(number, priority))
  // Any request can be picked. What the bar offers depends on where the picked ones are: one in flight can be dropped, and
  // a finished one reopened.
  const chosen = (all ?? []).filter((r) => picked.has(r.slug))
  const toDrop = chosen.filter(inFlight)
  const toReopen = chosen.filter(canReopen)
  const drafts = toDrop.filter(holdsDrafts)
  /** One call to the API for each, in turn: no agent is started, and one that fails doesn't stop the rest. With clear, those
   * done leave the pick; what was picked or cleared meanwhile stays as the user left it. */
  async function change(of: Listed[], one: (r: Listed) => Promise<void>, verb: string, clear: boolean) {
    setBusy(true)
    setSaid('')
    const { ok, failed } = await queue(() => eachPlan(of.map((r) => r.slug), (n) => one(of.find((r) => r.slug === n)!)))
    if (clear) setPicked((now) => new Set([...now].filter((n) => !ok.some((o) => o.plan === n))))
    if (failed.length) setSaid(`Couldn't ${verb} ${failed.map((f) => `${f.plan} (${f.error})`).join(', ')}.${ok.length ? ` ${ok.length} done.` : ''}`)
    setBusy(false)
  }
  // Each names the request as the list showed it, by updated_at, so drafts made since aren't lost with it.
  const drop = () => {
    setDropping(false)
    return change(toDrop, async (r) => show(await send(`/api/requests/${r.slug}/${dropCall(r)}`, { updated_at: r.updated_at })), 'drop', true)
  }
  return (
    <>
      <TopBar at="requests" />
      <main className="page">
        <div className="list-head">
          <h1>Requests</h1>
          <Button
            className="new"
            onClick={() => {
              opener.current = document.activeElement as HTMLElement
              setAsking(true)
            }}
          >
            + New request
          </Button>
        </div>
        {chosen.length > 0 && (
          <div className="action-bar" role="toolbar" aria-label="Act on the requests you picked">
            <b>{chosen.length} selected</b>
            <PickRest rest={rest} pick={pick} />
            <BulkPriority
              of="the picked requests"
              values={chosen.map((r) => r.priority)}
              foot="Sets all the picked requests at once."
              disabled={busy}
              pick={(p) => void change(chosen, (r) => savePriority(r.slug, p), 'change the priority of', false)}
            />
            {toDrop.length > 0 && (
              <Button disabled={busy} title="Stops them where they are. Nothing they propose is applied" onClick={() => (drafts.length > 0 ? setDropping(true) : void drop())}>
                Drop {toDrop.length < chosen.length && `${toDrop.length} in flight`}
              </Button>
            )}
            {toReopen.length > 0 && (
              <Button disabled={busy} onClick={() => void change(toReopen, async (r) => show(await send(`/api/requests/${r.slug}/reopen`, {})), 'reopen', true)}>
                Reopen {toReopen.length < chosen.length && `${toReopen.length} finished`}
              </Button>
            )}
            <Button variant="text" className="clear" onClick={() => setPicked(new Set())}>
              Clear
            </Button>
          </div>
        )}
        {dropping && drafts.length > 0 && (
          <Dialog className="ask" title={toDrop.length === 1 ? `Drop request ${toDrop[0].slug}?` : `Drop ${toDrop.length} requests?`} close={() => setDropping(false)}>
            <p>
              {toDrop.length === 1 ? 'It has' : drafts.length === toDrop.length ? 'They have' : `${drafts.length} of them ${drafts.length === 1 ? 'has' : 'have'}`} changes drafted for you. Dropping discards those changes, and reopening doesn’t bring them back.
            </p>
            <ul>
              {drafts.map((r) => (
                <li key={r.slug}>
                  {r.slug}. {r.title}
                </li>
              ))}
            </ul>
            <div className="actions">
              <Button variant="go" disabled={busy} onClick={() => void drop()}>
                Drop
              </Button>
              <Button onClick={() => setDropping(false)}>Cancel</Button>
            </div>
          </Dialog>
        )}
        {said && <p role="alert" className="failed">{said}</p>}
        <p className="soft">Ask an agent about your plans and repos: explain how something works, make or change plans, or look into a problem.</p>
        {!all ? (
          list.error ? (
            <p role="alert">Can't load the requests: {list.error}</p>
          ) : (
            <p>Loading…</p>
          )
        ) : all.length === 0 ? (
          <p>No requests yet.</p>
        ) : (
          // A band and a table for each, as on the Plans page.
          groups(all).map((g) => {
            const now = sortOf(g.requests, sort)
            return (
              <Band key={g.key} name={g.key} title={g.title} of="requests" count={g.requests.length} note={g.note} open={isOpen(g.key, folds)} onToggle={() => fold(g.key)}>
                <DataTable
                  className="requests-list titled"
                  of={['request', 'requests']}
                  columns={columns(g, nameOf, picked, pick, (n, p) => queue(() => savePriority(n, p)))}
                  rows={sortRequests(g.requests, now)}
                  rowKey={(r) => r.slug}
                  rowProps={(r) => ({ className: picked.has(r.slug) ? 'on' : undefined })}
                  sort={now}
                  onSort={(key) => sortBy(now, key as SortColumn)} // only the sortable columns call it
                />
              </Band>
            )
          })
        )}
        {all && <Stale error={list.error} />}
        <RequestDrawer open={asking} close={close} opener={opener}>
          {asking && <RequestForm plans={plans} made={(r) => location.assign(requestPath(r.slug))} autoFocus />}
        </RequestDrawer>
      </main>
    </>
  )
}

/** The plans a request is about, on one line under its title: the first, and how many more. The tooltip names them all. */
function Plans({ plans, nameOf }: { plans: RequestPlan[]; nameOf: (p: RequestPlan) => string }) {
  const [first, ...more] = plans
  return (
    <div className="subtitle" title={plans.map(nameOf).join('\n') || undefined}>
      {first ? <a href={`/plans/${encodeURIComponent(first.plan_slug)}`}>{shortTitle(nameOf(first))}</a> : <span>No plan</span>}
      {more.length > 0 && <span className="more-plans">and {more.length} more</span>}
    </div>
  )
}

const Time = ({ at }: { at: string }) => (
  <time dateTime={at} title={new Date(at).toLocaleString()}>
    {when(at)}
  </time>
)

const columns = ({ title, requests: rows }: RequestGroup, nameOf: (p: RequestPlan) => string, picked: Set<string>, pick: Pick, savePriority: (number: string, p: Priority) => Promise<void>): Column<Listed>[] => [
  {
    key: 'pick',
    label: (shown) => <PickPage of={title} shown={shown.map((r) => r.slug)} keys={rows.map((r) => r.slug)} picked={picked} pick={pick} />,
    cell: (r) => <input type="checkbox" aria-label={`Select request ${r.slug}`} checked={picked.has(r.slug)} onChange={(e) => pick([r.slug], e.target.checked)} />,
  },
  { key: 'number', label: '#', sortable: true, cell: (r) => r.slug, td: () => ({ className: 'num' }) },
  {
    key: 'title',
    label: 'Request',
    primary: true,
    cell: (r) => (
      <>
        <a href={requestPath(r.slug)} title={r.title}>
          {r.title}
        </a>
        <Plans plans={r.plans} nameOf={nameOf} />
      </>
    ),
  },
  {
    key: 'status',
    label: 'Status',
    cell: (r) => {
      const [mark, text] = statusOf(r)
      return (
        <span className={`st st-${turnOf(r)}`}>
          <MarkIcon mark={mark} /> {text}
        </span>
      )
    },
  },
  { key: 'blockers', label: 'Blockers', sortable: true, cell: (r) => r.open_blockers, td: (r) => ({ className: r.open_blockers ? undefined : 'soft' }) },
  {
    key: 'priority',
    label: 'Priority',
    sortable: true,
    cell: (r) => <PriorityControl value={r.priority} of={`request ${r.slug}`} foot="Saved at once." save={(p) => savePriority(r.slug, p)} />,
  },
  { key: 'created', label: 'Created', sortable: true, cell: (r) => <Time at={r.created_at} />, td: () => ({ className: 'soft' }) },
  { key: 'updated', label: 'Updated', sortable: true, cell: (r) => <Time at={r.updated_at} />, td: () => ({ className: 'soft' }) },
]
