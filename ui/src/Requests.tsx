import { useRef, useState } from 'react'
import { send, setRequestPriority, useGet } from './api'
import { Button } from './components/Button'
import { DataTable, type Column } from './components/DataTable'
import { RequestDrawer } from './components/RequestDrawer'
import { useLatest } from './latest'
import type { Plan } from './planOrder'
import { PriorityControl } from './Priority'
import type { Priority } from './priority'
import { RequestForm } from './RequestForm'
import { cancellable, eachPlan, groups, nextSort, readSort, reopenable, requestPath, sortOf, sortRequests, statusOf, turnOf, writeSort, type Listed, type Sort, type SortColumn } from './requestsData'
import { Stale } from './Stale'
import { LocalDay } from './components/LocalDay'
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
  const plans = useGet<{ plans: Plan[] }>('/api/plans').data?.plans ?? []
  const [asking, setAsking] = useState(() => location.pathname === requestPath(NEW))
  const opener = useRef<HTMLElement>(null)
  const [picked, setPicked] = useState<Set<string>>(() => new Set())
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState('')
  function close() {
    setAsking(false)
    history.replaceState(null, '', `/requests${sort ? writeSort(sort) : ''}`)
  }
  function sortBy(now: Sort, column: SortColumn) {
    const next = nextSort(now, column)
    setSort(next)
    history.replaceState(null, '', writeSort(next))
  }
  /** Saves a request's priority, and shows it in the list. It throws the reason when gad refuses. */
  async function savePriority(number: string, priority: Priority) {
    const { request } = await setRequestPriority(number, priority)
    list.set({ requests: (latest.current ?? []).map((r) => (r.slug === number ? { ...r, ...request } : r)) }, 'saved')
  }
  // A request that can be closed, or one that has finished and can be reopened, can be picked. One that has moved on
  // since drops out of the pick.
  const closable = new Set((all ?? []).filter(cancellable).map((r) => r.slug))
  const reopens = new Set((all ?? []).filter(reopenable).map((r) => r.slug))
  const can = new Set([...closable, ...reopens])
  const toClose = [...picked].filter((n) => closable.has(n))
  const toReopen = [...picked].filter((n) => reopens.has(n))
  const pick = (numbers: string[], on: boolean) => {
    setPicked((now) => {
      const next = new Set(now)
      for (const n of numbers) (on ? next.add(n) : next.delete(n))
      return next
    })
  }
  // Each is one call to the API, in turn, and a mechanical one: no agent is started. One that fails doesn't stop the rest.
  async function change(numbers: string[], what: 'cancel' | 'reopen', done: string) {
    setBusy(true)
    setSaid('')
    const { ok, failed } = await eachPlan(numbers, (n) => send(`/api/requests/${n}/${what}`, {}))
    // Only the requests that were done leave the pick: what was picked or cleared meanwhile stays as the user left it.
    setPicked((now) => new Set([...now].filter((n) => !ok.some((o) => o.plan === n))))
    if (failed.length) setSaid(`Couldn't ${done} ${failed.map((f) => `${f.plan} (${f.error})`).join(', ')}.${ok.length ? ` ${ok.length} done.` : ''}`)
    setBusy(false)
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
        {toClose.length + toReopen.length > 0 && (
          <div className="action-bar" role="toolbar" aria-label="Act on the requests you picked">
            <b>{toClose.length + toReopen.length} selected</b>
            {toClose.length > 0 && (
              <Button disabled={busy} onClick={() => change(toClose, 'cancel', 'close')}>
                Close {toClose.length === 1 ? 'request' : 'requests'}
              </Button>
            )}
            {toReopen.length > 0 && (
              <Button disabled={busy} onClick={() => change(toReopen, 'reopen', 'reopen')}>
                Reopen {toReopen.length === 1 ? 'request' : 'requests'}
              </Button>
            )}
            <Button variant="text" onClick={() => setPicked(new Set())}>
              Clear
            </Button>
          </div>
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
          // A table for each, as on the Plans page.
          groups(all).map(([title, rows]) => {
            const now = sortOf(rows, sort)
            return (
              <section key={title} aria-label={`${title} requests`}>
                <h2>
                  {title} <span className="num">{rows.length}</span>
                </h2>
                <DataTable
                  className="requests-list"
                  columns={columns(rows, can, picked, pick, savePriority)}
                  rows={sortRequests(rows, now)}
                  rowKey={(r) => r.slug}
                  rowProps={(r) => ({ className: picked.has(r.slug) && can.has(r.slug) ? 'on' : undefined })}
                  sort={now}
                  onSort={(key) => sortBy(now, key as SortColumn)} // only the sortable columns call it
                />
              </section>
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

const columns = (rows: Listed[], can: Set<string>, picked: Set<string>, pick: (numbers: string[], on: boolean) => void, savePriority: (number: string, p: Priority) => Promise<void>): Column<Listed>[] => [
  {
    key: 'pick',
    label: (() => {
      const here = rows.filter((r) => can.has(r.slug)).map((r) => r.slug)
      return here.length > 0 ? (
        <input type="checkbox" aria-label="Select all in this section" checked={here.every((n) => picked.has(n))} onChange={(e) => pick(here, e.target.checked)} />
      ) : (
        <span className="sr-only">Select</span>
      )
    })(),
    cell: (r) =>
      can.has(r.slug) && (
        <input type="checkbox" aria-label={`Select request ${r.slug}`} checked={picked.has(r.slug)} onChange={(e) => pick([r.slug], e.target.checked)} />
      ),
  },
  { key: 'number', label: '#', sortable: true, cell: (r) => r.slug, td: () => ({ className: 'num' }) },
  { key: 'title', label: 'Request', primary: true, cell: (r) => <a href={requestPath(r.slug)}>{r.title}</a> },
  {
    key: 'plans',
    label: 'Plans',
    cell: ({ plans: [first, ...more] }) =>
      first ? (
        <>
          <a href={`/plans/${encodeURIComponent(first.plan_slug)}`}>{first.plan_slug}</a>
          {more.length > 0 && <span className="soft" title={more.map((p) => p.plan_slug).join('\n')}> and {more.length} more</span>}
        </>
      ) : (
        <span className="soft">None</span>
      ),
  },
  {
    key: 'status',
    label: 'Status',
    cell: (r) => {
      const [mark, text] = statusOf(r)
      return (
        <span className={`st st-${turnOf(r)}`}>
          {mark} {text}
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
  { key: 'created', label: 'Created', sortable: true, cell: (r) => <LocalDay time={r.created_at} />, td: () => ({ className: 'nowrap' }) },
  { key: 'updated', label: 'Updated', sortable: true, cell: (r) => <LocalDay time={r.updated_at} />, td: () => ({ className: 'nowrap' }) },
]
