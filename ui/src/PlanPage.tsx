import { useEffect, useState, useSyncExternalStore } from 'react'
import { useGet, type SetData } from './api'
import { BlockersTab } from './BlockersTab'
import { startOpen } from './Columns'
import { Html } from './Html'
import { useLive } from './live'
import { blockersOf, dropPicks, type Drafts } from './needs'
import { PlanTab } from './PlanTab'
import { PlanMeta } from './Summary'
import type { Page } from './plan'
import { Stale } from './Stale'
import { countOnYou } from './status'
import { useStickyHead } from './stickyHead'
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
        <Plan page={page} setPage={set} hold={hold} drafts={drafts} setDrafts={setDrafts} />
        <Stale error={error} />
      </>
    )
  return (
    <main className="page">
      <Crumb slug={slug} />
      {error ? <p role="alert">Can't load this plan: {error}</p> : <p>Loading…</p>}
    </main>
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

// The address says what's open: #blockers is that tab, #blockers-1.3 one question in it, and anything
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
  useEffect(() => setUnsaved(Object.values(drafts).some((d) => d && (d.pick !== undefined || d.editing || [d.comment, ...Object.values(d.details ?? {})].some((t) => t !== undefined && t !== '')))), [drafts])
  const blockers = blockersOf(page)
  const onYou = countOnYou(page, blockers)
  const any = blockers.you.length + blockers.later.length + blockers.outside.length > 0
  const [, key] = any ? (anchor.match(/^blockers(?:-(.+))?$/) ?? []) : []
  const onBlockers = any && /^blockers(-|$)/.test(anchor)
  return (
    <>
      <header className="plan-head" ref={head}>
        <div className="head-row">
          <div>
            <Crumb slug={page.slug} />
            <Html as="h1" html={page.title_html} />
          </div>
          <PlanMeta page={page} />
        </div>
        <nav className="tabs" aria-label="Views of this plan">
          <a href="#summary" aria-current={onBlockers ? undefined : 'page'}>
            Plan
          </a>
          {any && (
            <a href="#blockers" aria-current={onBlockers ? 'page' : undefined}>
              Blockers{onYou > 0 && ` (${onYou})`}
            </a>
          )}
        </nav>
      </header>
      {onBlockers ? (
        <BlockersTab live={live} at={key} blockers={blockers} drafts={drafts} setDrafts={setDrafts} open={open} setOpen={setOpen} />
      ) : (
        <PlanTab page={page} anchor={anchor} open={open} setOpen={setOpen} />
      )}
    </>
  )
}
