import { useEffect, useState, useSyncExternalStore } from 'react'
import { useGet, type SetData } from './api'
import { BlockersTab } from './BlockersTab'
import { startOpen } from './Columns'
import { Html } from './Html'
import { useLive } from './live'
import { blockersOf, dropPicks, type Drafts } from './needs'
import { useLatest } from './latest'
import { NewRequest, RequestsTab } from './PlanRequests'
import { PlanTab } from './PlanTab'
import { PauseButton } from './Pause'
import { PlanMeta } from './Summary'
import type { Page } from './plan'
import type { Plan as ListedPlan } from './planOrder'
import { requestPath, requestsOfPlan, yours, type Listed, type Request } from './requestsData'
import { Stale } from './Stale'
import { countOnYou } from './status'
import { useStickyHead } from './stickyHead'
import { TopBar } from './TopBar'
import { setUnsaved } from './Updated'

export function PlanPage({ slug }: { slug: string }) {
  const [drafts, setDrafts] = useState<Drafts>({})
  const { data: page, error, set, hold } = useGet<Page>(`/api/plans/${encodeURIComponent(slug)}`, (was, now) => setDrafts((d) => dropPicks(d, was, now)))
  useEffect(() => {
    if (page) document.title = `${page.title} · gad`
  }, [page])
  if (page)
    return (
      <>
        <TopBar at="plans" />
        <Plan page={page} setPage={set} hold={hold} drafts={drafts} setDrafts={setDrafts} />
        <Stale error={error} />
      </>
    )
  return (
    <>
      <TopBar at="plans" />
      <main className="page">
        <Crumb slug={slug} />
        {error ? <p role="alert">Can't load this plan: {error}</p> : <p>Loading…</p>}
      </main>
    </>
  )
}

const Crumb = ({ slug }: { slug: string }) => (
  <p className="crumb">
    <a href="/">Plans</a> / {slug}
  </p>
)

/** The part of the address after "#", decoded. */
function useAnchor(): string {
  const hash = useSyncExternalStore(
    (changed) => {
      addEventListener('hashchange', changed)
      return () => removeEventListener('hashchange', changed)
    },
    () => location.hash,
  )
  try {
    return decodeURIComponent(hash.slice(1))
  } catch {
    return '' // not an anchor of ours, such as "#%"
  }
}

// The address says what's open: #requests is that tab, #blockers is that tab, #blockers-1.3 one question in it, and anything
// else is a place in the Plan tab.
function Plan({ page, setPage, hold, drafts, setDrafts }: {
  page: Page
  setPage: SetData<Page>
  hold: (save: Promise<unknown>) => void
  drafts: Drafts
  setDrafts: (change: (d: Drafts) => Drafts) => void
}) {
  const anchor = useAnchor()
  const [open, setOpen] = useState(startOpen)
  const head = useStickyHead()
  const live = useLive(page, setPage, hold)
  useEffect(() => setUnsaved('blockers', Object.values(drafts).some((d) => d && (d.pick !== undefined || d.editing || [d.comment, ...Object.values(d.details ?? {})].some((t) => t !== undefined && t !== '')))), [drafts])
  const blockers = blockersOf(page)
  const onYou = countOnYou(page, blockers)
  const any = blockers.you.length + blockers.later.length + blockers.outside.length > 0
  const [, key] = any ? (anchor.match(/^blockers(?:-(.+))?$/) ?? []) : []
  const onBlockers = any && /^blockers(-|$)/.test(anchor)
  const onRequests = anchor === 'requests'
  const listed = useGet<{ plans: ListedPlan[] }>('/api/plans')
  const plans = listed.data?.plans
  const requests = useGet<{ requests: Listed[] }>('/api/requests')
  const latest = useLatest(requests.data?.requests)
  const planID = plans?.find((p) => p.slug === page.slug)?.id
  const waiting = planID ? yours(requestsOfPlan(requests.data?.requests ?? [], planID)) : 0
  const [sent, setSent] = useState<Request>()
  // The new request shows in the tab at once, before the next look at the server.
  function onSent(r: Request) {
    setSent(r)
    const now = latest.current // the list may have changed while the request was sent
    if (now && !now.some((x) => x.slug === r.slug)) requests.set({ requests: [...now, { ...r, issues: 0, open: 0, open_blockers: 0 }] }, 'saved')
  }
  return (
    <>
      <header className="plan-head" ref={head}>
        <div className="head-row">
          <div>
            <Crumb slug={page.slug} />
            <Html as="h1" html={page.title_html} />
          </div>
          <div className="head-side">
            <PlanMeta live={live} />
            <PauseButton live={live} />
            <NewRequest slug={page.slug} plans={plans ?? []} sent={onSent} />
          </div>
        </div>
        {sent && (
          <p role="status">
            <a href={requestPath(sent.slug)}>Request {sent.slug}</a> sent.
          </p>
        )}
        <nav className="tabs" aria-label="Views of this plan">
          <a href="#summary" aria-current={onBlockers || onRequests ? undefined : 'page'}>
            Plan
          </a>
          <a href="#requests" aria-current={onRequests ? 'page' : undefined} title={waiting > 0 ? `${waiting} waiting on you` : undefined}>
            Requests{waiting > 0 && ` (${waiting})`}
          </a>
          {any && (
            <a href="#blockers" aria-current={onBlockers ? 'page' : undefined}>
              Blockers{onYou > 0 && ` (${onYou})`}
            </a>
          )}
        </nav>
      </header>
      {onRequests ? (
        <RequestsTab planID={planID} requests={requests.data?.requests} error={requests.error ?? listed.error} set={requests.set} />
      ) : onBlockers ? (
        <BlockersTab live={live} at={key} blockers={blockers} drafts={drafts} setDrafts={setDrafts} open={open} setOpen={setOpen} />
      ) : (
        <PlanTab live={live} anchor={anchor} open={open} setOpen={setOpen} />
      )}
    </>
  )
}
