import { useEffect, useState, useSyncExternalStore } from 'react'
import { useGet, type SetData } from './api'
import { BlockersTab } from './BlockersTab'
import type { Since } from './activityData'
import { HistoryTab } from './HistoryTab'
import { startOpen } from './Columns'
import { Html } from './Html'
import { useLive } from './live'
import { blockersOf, dropPicks, type Drafts } from './needs'
import { useLatest } from './latest'
import { HeadActions } from './HeadActions'
import { RequestsTab } from './PlanRequests'
import { PlanTab } from './PlanTab'
import { PlanNames } from './Summary'
import { BLOCKERS_SECTION, isClosed, sectionsOf, viewOf, type Page } from './plan'
import type { Plan as ListedPlan } from './planOrder'
import { requestPath, requestsOfPlan, reviewing, turning, yours, type Listed, type Request } from './requestsData'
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

// The address says what's open: #requests is that tab, #blockers is that tab, #blockers-1.3 one question in it, #history
// that tab (#history-human and #history-ai with only the changes since a review), and anything else is a place in the
// Summary or the Details tab (viewOf).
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
  const onBlockers = any && (anchor === BLOCKERS_SECTION || /^blockers(-|$)/.test(anchor))
  const onRequests = anchor === 'requests'
  const [, since] = anchor.match(/^history(?:-(human|ai))?$/) ?? []
  const onHistory = /^history(-(human|ai))?$/.test(anchor)
  const view = viewOf(page, anchor)
  const onPlan = !onBlockers && !onRequests && !onHistory
  const listed = useGet<{ plans: ListedPlan[] }>('/api/plans')
  const plans = listed.data?.plans
  const requests = useGet<{ requests: Listed[] }>('/api/requests')
  const latest = useLatest(requests.data?.requests)
  const planID = plans?.find((p) => p.slug === page.slug)?.id
  const waiting = planID ? yours(requestsOfPlan(requests.data?.requests ?? [], planID)) : 0
  const [sent, setSent] = useState<Request>()
  // A request that was just made or changed shows at once, before the next look at the server.
  function onChanged(r: Request) {
    const now = latest.current // the list may have changed while the request was sent
    if (!now) return
    const had = now.some((x) => x.slug === r.slug)
    requests.set({ requests: had ? now.map((x) => (x.slug === r.slug ? { ...x, ...r } : x)) : [...now, { ...r, issues: 0, open: 0, open_blockers: 0 }] }, 'saved')
  }
  function onSent(r: Request) {
    setSent(r)
    onChanged(r)
  }
  return (
    <>
      <header className="plan-head tinted" ref={head}>
        <div className="head-row">
          <div>
            <Crumb slug={page.slug} />
            <Html as="h1" html={page.title_html} />
            <PlanNames page={page} />
          </div>
          <div className="head-side">
            <HeadActions page={page} plans={plans ?? []} sent={onSent} />
          </div>
        </div>
        {sent && (
          <p role="status">
            <a href={requestPath(sent.slug)}>Request {sent.slug}</a> sent.
          </p>
        )}
        <nav className="tabs" aria-label="Views of this plan">
          <a href="#summary" aria-current={onPlan && view === 'summary' ? 'page' : undefined}>
            Summary
          </a>
          {sectionsOf(page, 'details').length > 0 && (
            <a href="#details" aria-current={onPlan && view === 'details' ? 'page' : undefined}>
              Details
            </a>
          )}
          <a href="#requests" aria-current={onRequests ? 'page' : undefined} title={waiting > 0 ? `${waiting} waiting on you` : undefined}>
            Requests{waiting > 0 && ` (${waiting})`}
          </a>
          {any && (
            <a href="#blockers" aria-current={onBlockers ? 'page' : undefined}>
              Blockers{onYou > 0 && ` (${onYou})`}
            </a>
          )}
          <a href="#history" aria-current={onHistory ? 'page' : undefined}>
            History
          </a>
        </nav>
      </header>
      {onHistory ? (
        <HistoryTab live={live} since={(since ?? '') as Since} />
      ) : onRequests ? (
        <RequestsTab planID={planID} requests={requests.data?.requests} error={requests.error ?? listed.error} set={requests.set} />
      ) : onBlockers ? (
        <BlockersTab live={live} at={key} blockers={blockers} drafts={drafts} setDrafts={setDrafts} open={open} setOpen={setOpen} />
      ) : (
        <PlanTab
          live={live}
          view={view}
          anchor={anchor}
          open={open}
          setOpen={setOpen}
          turning={{
            request: turning(requests.data?.requests ?? [], page.id, isClosed(page) ? 'reopen' : 'close'),
            review: reviewing(requests.data?.requests ?? [], page.id),
            known: !!requests.data,
            changed: onChanged,
          }}
        />
      )}
    </>
  )
}
