import { useRef, useState } from 'react'
import { useGet } from './api'
import { Button } from './components/Button'
import { DataTable, type Column } from './components/DataTable'
import { RequestDrawer } from './components/RequestDrawer'
import type { Plan } from './planOrder'
import { RequestForm } from './RequestForm'
import { groups, requestPath, statusOf, turnOf, type Listed } from './requestsData'
import { Stale } from './Stale'
import { when } from './time'
import { TopBar } from './TopBar'

/** The path of the request form, in the place of a request's number: the list with the form open. */
const NEW = 'new'

/** The Requests page: the requests by whose turn it
 * is, and + New request, which opens the request form. Each request has its own page (RequestView). */
export function Requests() {
  const list = useGet<{ requests: Listed[] }>('/api/requests')
  const all = list.data?.requests
  const plans = useGet<{ plans: Plan[] }>('/api/plans').data?.plans ?? []
  const [asking, setAsking] = useState(() => location.pathname === requestPath(NEW))
  const opener = useRef<HTMLElement>(null)
  function close() {
    setAsking(false)
    history.replaceState(null, '', '/requests')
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
          groups(all).map(([title, rows]) => (
            <section key={title} aria-label={`${title} requests`}>
              <h2>
                {title} <span className="num">{rows.length}</span>
              </h2>
              <DataTable className="requests-list" columns={COLUMNS} rows={rows} rowKey={(r) => r.slug} />
            </section>
          ))
        )}
        {all && <Stale error={list.error} />}
        <RequestDrawer open={asking} close={close} opener={opener}>
          {asking && <RequestForm plans={plans} made={(r) => location.assign(requestPath(r.slug))} autoFocus />}
        </RequestDrawer>
      </main>
    </>
  )
}

const COLUMNS: Column<Listed>[] = [
  { key: 'number', label: '#', cell: (r) => r.slug, td: () => ({ className: 'num' }) },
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
  {
    key: 'asked',
    label: 'Asked',
    cell: (r) => (
      <time dateTime={r.created_at} title={new Date(r.created_at).toLocaleString()}>
        {when(r.created_at)}
      </time>
    ),
    td: () => ({ className: 'soft' }),
  },
]
