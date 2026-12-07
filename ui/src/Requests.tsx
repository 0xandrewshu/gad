import { useState } from 'react'
import { useGet } from './api'
import type { Plan } from './planOrder'
import { RequestForm } from './RequestForm'
import { groups, requestPath, statusOf, turnOf, type Listed } from './requestsData'
import { Stale } from './Stale'
import { TopBar } from './TopBar'

/** The Requests page: the requests on the left by
 * whose turn it is, under + New request, and the request form. Each request has its own page (RequestView). */
export function Requests() {
  const list = useGet<{ requests: Listed[] }>('/api/requests')
  const all = list.data?.requests
  const [left, setLeft] = useState(() => innerWidth >= 820)
  return (
    <>
      <TopBar at="requests" />
      <div className={`plan blockers-tab requests${left ? ' with-left' : ''}`}>
        <button type="button" className="rail rail-left" aria-label="Show requests" onClick={() => setLeft(true)}>
          Requests
        </button>
        <nav className="side side-left" aria-label="Requests">
          <div className="side-head">
            <strong>Requests</strong>
            <button type="button" aria-label="Hide requests" onClick={() => setLeft(false)}>
              Hide
            </button>
          </div>
          <a className="pick new" href={requestPath(NEW)} aria-current="true">
            + New request
          </a>
          {all && <List all={all} />}
        </nav>
        <main className="page">
          <NewRequest made={(slug) => location.assign(requestPath(slug))} />
          {list.error && <p role="alert">Can't load the requests: {list.error}</p>}
          {all && <Stale error={list.error} />}
        </main>
      </div>
    </>
  )
}

/** The path of the request form, in the place of a request's number. */
export const NEW = 'new'

/** The request form, in the main area. */
function NewRequest({ made }: { made: (slug: string) => void }) {
  const plans = useGet<{ plans: Plan[] }>('/api/plans').data?.plans ?? []
  return (
    <>
      <h2 id="request-title" tabIndex={-1}>
        New request
      </h2>
      <p className="lead">
        Ask an agent anything about your plans and repos: explain how something works, make or change plans, or look into a problem. It can read every
        plan gad keeps, the code of this checkout and of the plans' repos, and the folders opened to agents. It doesn't change code.
      </p>
      <RequestForm plans={plans} made={(r) => made(r.slug)} autoFocus />
    </>
  )
}

function List({ all }: { all: Listed[] }) {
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
