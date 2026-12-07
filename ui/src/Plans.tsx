import { useEffect, useState, type ReactNode } from 'react'
import { ActionBar, madePath, RequestDialog, type Action } from './PlanActions'
import { useGet } from './api'
import {
  closed,
  filterPlans,
  finished,
  nextSort,
  onYou,
  pickable,
  readFilters,
  readSort,
  sections,
  sortPlans,
  workspaceName,
  workspacesOf,
  writeQuery,
  type Column,
  type Filters,
  type Plan,
  type Sort,
} from './planOrder'
import { RequestForm } from './RequestForm'
import { requestPath } from './requestsData'
import { Stale } from './Stale'
import { TopBar } from './TopBar'

const COLUMNS: [Column | '', string][] = [
  ['title', 'Title'],
  ['', 'Repository, workspace'],
  ['progress', 'Progress'],
  ['blockers', 'Blockers'],
  ['updated', 'Updated'],
  ['', 'State'],
]

export function Plans() {
  const { data, error } = useGet<{ plans: Plan[] }>('/api/plans')
  return (
    <>
      <TopBar at="plans" />
      <main className="page">
        <PlanList plans={data?.plans} error={error} />
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

/** Find, filter and group the plans, each section sorted the same way. All of it is kept in the address. */
function PlanList({ plans, error }: { plans?: Plan[]; error?: string }) {
  const [sort, setSort] = useState(() => readSort(location.search))
  const [filters, setFilters] = useState(() => readFilters(location.search))
  const [picked, setPicked] = useState<Set<string>>(() => new Set())
  const [asking, setAsking] = useState<Action>()
  const [form, setForm] = useState<{ action: string; plans: string[]; n: number }>()
  const head = (
    <div className="list-head">
      <h1>Plans</h1>
      <button type="button" className="btn new" onClick={() => setForm({ action: 'New plan', plans: [], n: Date.now() })}>
        + New plan
      </button>
      {plans && plans.length > 0 && (
        <label>
          Group by{' '}
          <select value={filters.group} onChange={(e) => change({ group: e.target.value as Filters['group'] })}>
            <option value="status">Status</option>
            <option value="repo">Repository</option>
            <option value="workspace">Workspace</option>
          </select>
        </label>
      )}
    </div>
  )
  // In every state of the list, so + New plan works with no plans yet, and in the same place in each, so the form and
  // what's typed in it stay when the plans load.
  const drawer = form && (
    <Drawer close={() => setForm(undefined)}>
      <RequestForm key={form.n} plans={plans ?? []} action={form.action} picked={form.plans} made={(r) => location.assign(requestPath(r.slug))} autoFocus />
    </Drawer>
  )
  return (
    <>
      {head}
      {!plans ? (
        error ? (
          <p role="alert">Can't load the plans: {error}</p>
        ) : (
          <p>Loading…</p>
        )
      ) : plans.length === 0 ? (
        <p>No plans yet.</p>
      ) : (
        list(plans)
      )}
      {drawer}
    </>
  )

  function show(s: Sort, f: Filters) {
    history.replaceState(null, '', writeQuery(s, f))
  }
  function change(to: Partial<Filters>) {
    const next = { ...filters, ...to }
    setFilters(next)
    show(sort, next)
  }
  function sortBy(column: Column) {
    const next = nextSort(sort, column)
    setSort(next)
    show(next, filters)
  }

  function list(plans: Plan[]) {
    const repos = [...new Set(plans.map((p) => p.repo).filter((r) => r !== null))].sort()
    const chosen = plans.filter((p) => picked.has(p.slug) && pickable(p))
    function pick(slugs: string[], on: boolean) {
      const next = new Set(picked)
      for (const s of slugs) {
        if (on) next.add(s)
        else next.delete(s)
      }
      setPicked(next)
    }
    const shown = filterPlans(plans, filters)
    const filtered = filters.q || filters.repo || filters.workspace || filters.state
    return (
      <>
        <div className="filters">
          <input type="search" placeholder="Find a plan" aria-label="Find a plan" value={filters.q} onChange={(e) => change({ q: e.target.value })} />
          <select aria-label="Repository" value={filters.repo} onChange={(e) => change({ repo: e.target.value })}>
            <option value="">All repositories</option>
            {repos.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
          <select aria-label="Workspace" value={filters.workspace} onChange={(e) => change({ workspace: e.target.value })}>
            <option value="">All workspaces</option>
            {workspacesOf(plans).map((w) => (
              <option key={w.slug} value={w.slug}>
                {workspaceName(w)}
              </option>
            ))}
          </select>
          <select aria-label="State" value={filters.state} onChange={(e) => change({ state: e.target.value as Filters['state'] })}>
            <option value="">Any state</option>
            <option value="you">Waiting on you</option>
            <option value="finished">Finished, not closed</option>
            <option value="working">An agent is working</option>
          </select>
          {filtered && (
            <button type="button" className="text" onClick={() => change({ q: '', repo: '', workspace: '', state: '' })}>
              Clear
            </button>
          )}
          <span className="soft" role="status">
            {shown.length} {shown.length === 1 ? 'plan' : 'plans'}
          </span>
        </div>
        <ActionBar
          picked={chosen}
          clear={() => setPicked(new Set())}
          open={setAsking}
          form={(action) => setForm({ action, plans: chosen.map((p) => p.slug), n: Date.now() })}
        />
        {asking && <RequestDialog action={asking} picked={chosen} close={() => setAsking(undefined)} done={(made) => location.assign(madePath(made))} />}
        {shown.length === 0 && (
          <p>
            No plans match.{' '}
            <button type="button" className="text" onClick={() => change({ q: '', repo: '', workspace: '', state: '' })}>
              Clear the filters
            </button>
          </p>
        )}
        {sections(shown, filters.group, filters.workspace).map((s) => (
          <section key={s.title + (s.directory ?? '')} aria-label={`${s.title} plans`}>
            <h2>
              {s.title} {s.directory && <small className="soft">in <code>{s.directory}</code></small>} <span className="num">{s.plans.length}</span>
            </h2>
            <PlanTable plans={sortPlans(s.plans, sort)} all={plans} sort={sort} sortBy={sortBy} picked={picked} pick={pick} group={s.title} />
          </section>
        ))}
      </>
    )
  }
}

/** The request form, in a drawer on the right: it stays open beside the plans until it's sent or closed. */
function Drawer({ close, children }: { close: () => void; children: ReactNode }) {
  useEffect(() => {
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && close()
    addEventListener('keydown', esc)
    return () => removeEventListener('keydown', esc)
  }, [close])
  return (
    <aside className="drawer" aria-labelledby="drawer-title">
      <div className="drawer-head">
        <div>
          <h2 id="drawer-title">New request</h2>
          <p className="soft">An agent works on it. It can read every plan gad keeps, the code of this checkout and of the plans' repos, and the folders opened to agents. It can't change code.</p>
        </div>
        <button type="button" className="text" aria-label="Close the request form" onClick={close}>
          Close
        </button>
      </div>
      {children}
    </aside>
  )
}

function PlanTable({ plans, all, sort, sortBy, picked, pick, group }: {
  plans: Plan[]
  all: Plan[]
  sort: Sort
  sortBy: (c: Column) => void
  picked: Set<string>
  pick: (slugs: string[], on: boolean) => void
  group: string
}) {
  const can = plans.filter(pickable).map((p) => p.slug)
  return (
    <div className="scroll">
      <table className="plans">
        <thead>
          <tr>
            <th scope="col" className="c">
              {can.length > 0 && (
                <input type="checkbox" aria-label={`Select all in ${group}`} checked={can.every((s) => picked.has(s))} onChange={(e) => pick(can, e.target.checked)} />
              )}
            </th>
            {COLUMNS.map(([column, label]) =>
              column ? (
                <th key={column} scope="col" aria-sort={sort.column !== column ? undefined : sort.down ? 'descending' : 'ascending'}>
                  <button type="button" onClick={() => sortBy(column)}>
                    {label}
                  </button>
                </th>
              ) : (
                <th key={label} scope="col">
                  {label}
                </th>
              ),
            )}
          </tr>
        </thead>
        <tbody>
          {plans.map((p) => (
            <tr key={p.id} className={picked.has(p.slug) ? 'on' : undefined}>
              <td className="c">
                <input
                  type="checkbox"
                  aria-label={`Select ${p.title}`}
                  checked={picked.has(p.slug) && pickable(p)}
                  disabled={!pickable(p)}
                  title={pickable(p) ? undefined : 'It has a request already'}
                  onChange={(e) => pick([p.slug], e.target.checked)}
                />
              </td>
              <td>
                <a href={`/plans/${encodeURIComponent(p.slug)}`}>{p.title}</a>
                {p.copy_of && <CopyOf slug={p.copy_of} all={all} />}
                <div className="state-narrow">
                  <StateTags p={p} />
                </div>
              </td>
              <td>
                {p.repo ? <span title={p.repo}>{p.repo.split('/').pop()}</span> : <span className="soft">None</span>}
                <small className="sub">{where(p)}</small>
              </td>
              <td className="nowrap" title={`${p.counts.completed} completed, ${p.counts.skipped} skipped`}>
                {p.counts.done} of {p.counts.total}
              </td>
              <td className={p.open_blockers ? undefined : 'soft'}>{p.open_blockers}</td>
              <td className="nowrap">
                <LocalDay time={p.updated_at} />
              </td>
              <td>
                <StateTags p={p} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/** Where agents worked on it: the branch, or how many workspaces. */
function where(p: Plan) {
  if (p.workspaces.length > 1) return `${p.workspaces.length} workspaces`
  const w = p.workspaces[0]
  return w ? (w.branch ?? 'detached') : ''
}

/** "Copy of" the plan it was copied from, by its title when that's listed. */
function CopyOf({ slug, all }: { slug: string; all: Plan[] }) {
  const from = all.find((p) => p.slug === slug)
  return (
    <small className="sub">
      Copy of <a href={`/plans/${encodeURIComponent(slug)}`}>{from?.title ?? slug}</a>
    </small>
  )
}

/** What's going on in the plan, as tags. */
function StateTags({ p }: { p: Plan }) {
  const tags: [string, string, string?][] = []
  const r = p.request
  const req = r && (
    <a key="request" href={requestPath(r.slug)} className={`tag-state ${r.status === 'waiting' || r.status === 'failed' ? 'you' : 'run'}`}>
      {KIND_WORD[r.kind] ?? r.kind}: {REQ_STATUS[r.status] ?? r.status}
    </a>
  )
  if (onYou(p)) {
    const [first] = p.yours
    const what =
      p.yours.length > 1
        ? `${p.yours.length} for you`
        : first.kind === 'user_question'
          ? 'Question for you'
          : 'Action for you'
    tags.push([what, 'you', p.yours.map((y) => `${y.number}: ${y.title}`).join('\n')])
  }
  if (p.agent_working && !closed(p)) tags.push(['Agent working', 'run'])
  if (finished(p)) tags.push(['Finished, not closed', ''])
  if (p.stale && !closed(p)) tags.push(['No recent changes', ''])
  if (p.status === 'completed') tags.push(['Completed', 'ok'])
  if (p.status === 'archived') tags.push(['Archived', ''])
  return [
    req,
    ...tags.map(([text, kind, title]) => (
      <span key={text} className={`tag-state ${kind}`} title={title}>
        {text}
      </span>
    )),
  ]
}

const KIND_WORD: Record<string, string> = { close: 'Close', archive: 'Archive', combine: 'Combine', spin_off: 'Spin off', undo: 'Undo' }
const REQ_STATUS: Record<string, string> = { queued: 'queued', checking: 'checking', waiting: 'waiting for you', failed: 'failed' }

/** A timestamp's day here, written as created_at is (Swedish dates are YYYY-MM-DD). */
function LocalDay({ time }: { time: string }) {
  const at = new Date(time)
  return (
    <time dateTime={time} title={at.toLocaleString()}>
      {at.toLocaleDateString('sv')}
    </time>
  )
}
