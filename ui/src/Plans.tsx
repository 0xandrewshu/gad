import { useRef, useState, type CSSProperties, type HTMLAttributes } from 'react'
import { LABEL, TURN } from './states'
import { Button } from './components/Button'
import { CopyIcon } from './components/CopyIcon'
import { LocalDay } from './components/LocalDay'
import { DataTable, type Column as TableColumn } from './components/DataTable'
import { RequestDrawer } from './components/RequestDrawer'
import { Tag, type Tone } from './components/Tag'
import { ActionBar, madePath, RequestDialog, type Action } from './PlanActions'
import { useGet } from './api'
import { useNow } from './Agents'
import {
  closed,
  filterPlans,
  finished,
  machinesOf,
  nextSort,
  NO_FILTERS,
  onYou,
  pickable,
  readFilters,
  readSort,
  sections,
  sortPlans,
  tagsOf,
  workspaceName,
  workspacesOf,
  writeQuery,
  type Column,
  type Filters,
  type Plan,
  type Sort,
} from './planOrder'
import { lookupPrompt, startPrompt } from './needs'
import { machineNames, onMachine } from './machinesData'
import { RequestForm } from './RequestForm'
import { freshness } from './time'
import { requestPath } from './requestsData'
import { Stale } from './Stale'
import { PlanTags, TagFilter } from './TagFilter'
import { TopBar } from './TopBar'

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
  const [showClosed, setShowClosed] = useState(false)
  const [form, setForm] = useState<{ action: string; plans: string[]; n: number }>()
  // The button the drawer was opened with, for the focus to go back to.
  const opener = useRef<HTMLElement>(null)
  function openForm(action: string, plans: string[]) {
    opener.current = document.activeElement as HTMLElement
    setForm({ action, plans, n: Date.now() })
  }
  const head = (
    <div className="list-head">
      <h1>Plans</h1>
      <Button className="new" onClick={() => openForm('New plan', [])}>
        + New plan
      </Button>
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
  const drawer = (
    <RequestDrawer open={!!form} close={() => setForm(undefined)} opener={opener}>
      {form && <RequestForm key={form.n} plans={plans ?? []} action={form.action} picked={form.plans} made={(r) => location.assign(requestPath(r.slug))} autoFocus />}
    </RequestDrawer>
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
    const filtered = filters.q || filters.repo || filters.workspace || filters.machine || filters.state || filters.tags.length > 0
    const machines = machinesOf(plans)
    const tags = tagsOf(plans)
    function toggleTag(tag: string) {
      change({ tags: filters.tags.includes(tag) ? filters.tags.filter((t) => t !== tag) : [...filters.tags, tag] })
    }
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
          {machines.length > 0 && (
            <select aria-label="Machine" value={filters.machine} onChange={(e) => change({ machine: e.target.value })}>
              <option value="">All machines</option>
              {filters.machine && !machines.some((m) => m.id === filters.machine) && <option value={filters.machine}>Another machine</option>}
              {machines.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          )}
          <select aria-label="State" value={filters.state} onChange={(e) => change({ state: e.target.value as Filters['state'] })}>
            <option value="">Any state</option>
            <option value="you">Waiting on you</option>
            <option value="finished">Finished, not closed</option>
            <option value="working">An agent is working</option>
          </select>
          {(tags.length > 0 || filters.tags.length > 0) && <TagFilter all={tags} tags={filters.tags} tagMode={filters.tagMode} change={change} />}
          {filtered && (
            <Button variant="text" onClick={() => change(NO_FILTERS)}>
              Clear
            </Button>
          )}
          <span className="soft" role="status">
            {shown.length} {shown.length === 1 ? 'plan' : 'plans'}
          </span>
        </div>
        <ActionBar
          picked={chosen}
          clear={() => setPicked(new Set())}
          open={setAsking}
          form={(action) => openForm(action, chosen.map((p) => p.slug))}
        />
        {asking && <RequestDialog action={asking} picked={chosen} close={() => setAsking(undefined)} done={(made) => location.assign(madePath(made))} />}
        {shown.length === 0 && (
          <p>
            No plans match.{' '}
            <Button variant="text" onClick={() => change(NO_FILTERS)}>
              Clear the filters
            </Button>
          </p>
        )}
        {sections(shown, filters.group, filters.workspace).map((s) => {
          // The closed plans are many and rarely wanted, so that section folds, like a Notion toggle. A search opens it.
          const folds = filters.group === 'status' && s.title === 'Closed'
          const open = !folds || showClosed || filters.q !== ''
          return (
            <section key={s.title + (s.directory ?? '')} aria-label={`${s.title} plans`}>
              <h2>
                {folds && filters.q === '' && (
                  <button type="button" className="fold-toggle" aria-expanded={open} aria-label={`${open ? 'Collapse' : 'Expand'} ${s.title} plans`} onClick={() => setShowClosed(!open)}>
                    <span aria-hidden="true">{open ? '▾' : '▸'}</span>
                  </button>
                )}
                {s.title} {s.directory && <small className="soft">in <code>{s.directory}</code></small>} <span className="num">{s.plans.length}</span>
              </h2>
              {open && (
                <PlanTable plans={sortPlans(s.plans, sort)} all={plans} sort={sort} sortBy={sortBy} picked={picked} pick={pick} group={s.title} filters={filters} toggleTag={toggleTag} />
              )}
            </section>
          )
        })}
      </>
    )
  }
}

function PlanTable({ plans, all, sort, sortBy, picked, pick, group, filters, toggleTag }: {
  plans: Plan[]
  all: Plan[]
  sort: Sort
  sortBy: (c: Column) => void
  picked: Set<string>
  pick: (slugs: string[], on: boolean) => void
  group: string
  filters: Filters
  toggleTag: (tag: string) => void
}) {
  const can = plans.filter(pickable).map((p) => p.slug)
  const now = useNow(60_000) // the cells' blue fades as time passes, even when no plan changes
  const columns: TableColumn<Plan, Column | 'pick' | 'repo' | 'state' | 'actions'>[] = [
    {
      key: 'pick',
      label: can.length > 0 && (
        <input type="checkbox" aria-label={`Select all in ${group}`} checked={can.every((s) => picked.has(s))} onChange={(e) => pick(can, e.target.checked)} />
      ),
      cell: (p) => (
        <input
          type="checkbox"
          aria-label={`Select ${p.title}`}
          checked={picked.has(p.slug) && pickable(p)}
          disabled={!pickable(p)}
          title={pickable(p) ? undefined : 'It has a request already'}
          onChange={(e) => pick([p.slug], e.target.checked)}
        />
      ),
    },
    {
      key: 'title',
      label: 'Title',
      sortable: true,
      primary: true,
      cell: (p) => (
        <>
          <a href={`/plans/${encodeURIComponent(p.slug)}`}>{p.title}</a>
          {p.copy_of && <CopyOf slug={p.copy_of} all={all} />}
          <PlanTags tags={p.tags} picked={filters.tags} tagMode={filters.tagMode} toggle={toggleTag} />
          <div className="state-narrow">
            <StateTags p={p} />
          </div>
        </>
      ),
    },
    {
      key: 'repo',
      label: 'Repository, workspace',
      cell: (p) => (
        <>
          {p.repo ? <span title={p.repo}>{p.repo.split('/').pop()}</span> : <span className="soft">None</span>}
          <Where p={p} />
        </>
      ),
    },
    {
      key: 'progress',
      label: 'Progress',
      sortable: true,
      cell: (p) => `${p.counts.done} of ${p.counts.total}`,
      td: (p) => ({ className: 'nowrap', title: `${p.counts.completed} completed, ${p.counts.skipped} skipped` }),
    },
    { key: 'blockers', label: 'Blockers', sortable: true, cell: (p) => p.open_blockers, td: (p) => ({ className: p.open_blockers ? undefined : 'soft' }) },
    {
      key: 'created',
      label: <span title={FRESH_KEY('was created')}>Created</span>,
      sortable: true,
      cell: (p) => (p.created_time ? <LocalDay time={p.created_time} /> : (p.created_at ?? <span className="soft">Unknown</span>)),
      // Only where the moment is known: a plan with just its day is from before gad kept the time, so long ago.
      td: (p) => freshTd(p.created_time, now),
    },
    {
      key: 'updated',
      label: <span title={FRESH_KEY('changed')}>Updated</span>,
      sortable: true,
      cell: (p) => <LocalDay time={p.updated_at} />,
      td: (p) => freshTd(p.updated_at, now),
    },
    { key: 'state', label: 'State', cell: (p) => <StateTags p={p} /> },
    {
      key: 'actions',
      label: 'Actions',
      // As on a plan's own page: only where there's work an agent could start on.
      cell: (p) => (
        <>
          {!closed(p) && p.counts.done < p.counts.total && <CopyIcon icon="play" text={startPrompt(p, location.origin)} label={`Copy the prompt to start an agent on ${p.title}`} />}
          <CopyIcon icon="search" text={lookupPrompt(p, location.origin)} label={`Copy the prompt to look up ${p.title} in gad and summarize it`} />
        </>
      ),
    },
  ]
  return (
    <DataTable
      className="plans"
      columns={columns}
      rows={plans}
      rowKey={(p) => p.id}
      rowProps={(p) => ({ className: picked.has(p.slug) ? 'on' : undefined })}
      sort={sort}
      onSort={(key) => sortBy(key as Column)} // only the sortable columns call it
    />
  )
}

/** How many workspaces agents worked on it in, and on which machines. Every row says it, so the rows are the same height. */
function Where({ p }: { p: Plan }) {
  const n = p.workspaces.length
  const on = machineNames(p.workspaces)
  return (
    <small className="sub" title={p.workspaces.map((w) => onMachine(w.machine, w.branch ?? 'detached')).join('; ') || undefined}>
      {n} {n === 1 ? 'workspace' : 'workspaces'}
      {on ? `, on ${on}` : ''}
    </small>
  )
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
  const tags: [string, Tone, string?][] = []
  const r = p.request
  const req = r && (
    <Tag key="request" href={requestPath(r.slug)} tone={r.status === 'review' ? 'run' : 'you'}>
      {KIND_WORD[r.kind] ?? r.kind}: {LABEL[TURN[r.status as keyof typeof TURN]].toLowerCase()}
    </Tag>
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
  if (finished(p)) tags.push(['Finished, not closed', 'plain'])
  if (p.stale && !closed(p)) tags.push(['No recent changes', 'plain'])
  if (p.status === 'completed') tags.push(['Completed', 'ok'])
  if (p.status === 'archived') tags.push(['Archived', 'plain'])
  return [
    req,
    ...tags.map(([text, tone, title]) => (
      <Tag key={text} tone={tone} title={title}>
        {text}
      </Tag>
    )),
  ]
}

/** A time's cell, blue behind it by how recent the time is (freshness in time.ts). */
function freshTd(at: string | null | undefined, now: number): HTMLAttributes<HTMLTableCellElement> {
  const fresh = at ? freshness(at, now) : undefined
  return fresh ? { className: 'nowrap fresh', style: { '--fresh': fresh } as CSSProperties } : { className: 'nowrap' }
}

/** What the colour behind a time's cell says, under its heading. */
const FRESH_KEY = (what: string) =>
  `The bluer the cell, the more recently the plan ${what}: brightest within 15 minutes, a step lighter at 30 minutes, 1 hour, 2 hours and so on, doubling each time, and none after about 5 days.`

const KIND_WORD: Record<string, string> = { close: 'Close', archive: 'Archive', combine: 'Combine', spin_off: 'Spin off', undo: 'Undo' }
