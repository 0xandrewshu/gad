import { useState } from 'react'
import { Button } from './components/Button'
import { DataTable, type Column as TableColumn } from './components/DataTable'
import { useGet } from './api'
import {
  blockerRows,
  COLUMNS,
  filterRows,
  groupRows,
  nextSort,
  priorityLabel,
  readView,
  sortRows,
  statusLabel,
  taskRows,
  writeView,
  type Column,
  type Filters,
  type InboxPlan,
  type Row,
  type Tab,
  type View,
} from './inboxData'
import { tagsOf } from './planOrder'
import { Stale } from './Stale'
import { TagFilter } from './TagFilter'
import { when } from './time'
import { TopBar } from './TopBar'

/** The blockers waiting on the user and the open tasks, from every active plan. */
export function Inbox() {
  const { data, error } = useGet<{ plans: InboxPlan[] }>('/api/inbox')
  return (
    <>
      <TopBar at="inbox" />
      <main className="page">
        <h1>Inbox</h1>
        {data ? <InboxView plans={data.plans} /> : error ? <p role="alert">Can't load the inbox: {error}</p> : <p>Loading…</p>}
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

const INTRO: Record<Tab, string> = {
  blockers: 'Questions and actions only you can clear. Each one holds up the tasks listed beside it.',
  tasks: 'Tasks in progress, and tasks an agent can start now.',
}
const NONE: Record<Tab, string> = { blockers: 'Nothing is waiting on you.', tasks: 'No task is in progress or can start.' }
const CLEAR: Partial<Filters> = { q: '', plan: '', repo: '', tags: [] }

function InboxView({ plans }: { plans: InboxPlan[] }) {
  const [view, setView] = useState(() => readView(location.search))
  function change(to: Partial<View>) {
    const next = { ...view, ...to }
    setView(next)
    history.replaceState(null, '', writeView(next))
  }
  const all: Record<Tab, Row[]> = { blockers: blockerRows(plans), tasks: taskRows(plans) }
  const shown: Record<Tab, Row[]> = { blockers: filterRows(all.blockers, view), tasks: filterRows(all.tasks, view) }
  const rows = sortRows(shown[view.tab], view.sort)
  const repos = [...new Set(plans.map((p) => p.repo).filter((r) => r !== null))].sort()
  const filtered = view.q || view.plan || view.repo || view.tags.length > 0
  const tags = tagsOf(plans)
  const tab = (t: Tab, label: string) => (
    <a
      href={writeView({ ...view, tab: t, sort: readView(`?tab=${t}`).sort })}
      aria-current={view.tab === t ? 'page' : undefined}
      onClick={(e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return // a new tab or window, as the browser does
        e.preventDefault()
        change({ tab: t, sort: readView(`?tab=${t}`).sort })
      }}
    >
      {label} <span className="num">{shown[t].length}</span>
    </a>
  )
  return (
    <>
      <nav className="tabs" aria-label="Inbox">
        {tab('blockers', 'Blockers')}
        {tab('tasks', 'Open tasks')}
      </nav>
      <div className="filters">
        <input type="search" placeholder="Find" aria-label="Find a task or blocker" value={view.q} onChange={(e) => change({ q: e.target.value })} />
        <select aria-label="Plan" value={view.plan} onChange={(e) => change({ plan: e.target.value })}>
          <option value="">All plans</option>
          {plans.toSorted((a, b) => a.title.localeCompare(b.title)).map((p) => (
            <option key={p.slug} value={p.slug}>
              {p.title}
            </option>
          ))}
        </select>
        <select aria-label="Repository" value={view.repo} onChange={(e) => change({ repo: e.target.value })}>
          <option value="">All repositories</option>
          {repos.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>
        {(tags.length > 0 || view.tags.length > 0) && <TagFilter all={tags} tags={view.tags} tagMode={view.tagMode} change={change} of="the blockers and tasks of" />}
        {filtered && (
          <Button variant="text" onClick={() => change(CLEAR)}>
            Clear
          </Button>
        )}
        <span className="grow" />
        <span className="soft" id="inbox-group">
          Group by
        </span>
        <span role="group" aria-labelledby="inbox-group" className="toggle">
          {(['', 'plan'] as const).map((g) => (
            <button key={g} type="button" aria-pressed={view.group === g} onClick={() => change({ group: g })}>
              {g ? 'Plan' : 'None'}
            </button>
          ))}
        </span>
      </div>
      <p className="soft intro">{INTRO[view.tab]}</p>
      {rows.length === 0 ? (
        <p>
          {all[view.tab].length === 0 ? (
            NONE[view.tab]
          ) : (
            <>
              Nothing matches.{' '}
              <Button variant="text" onClick={() => change(CLEAR)}>
                Clear the filters
              </Button>
            </>
          )}
        </p>
      ) : (
        <RowTable tab={view.tab} rows={rows} view={view} sortBy={(c) => change({ sort: nextSort(view.sort, c) })} />
      )}
      {view.tab === 'tasks' && <p className="soft note">Blocked tasks are left out: they show up here once what they wait on is done.</p>}
    </>
  )
}

function RowTable({ tab, rows, view, sortBy }: { tab: Tab; rows: Row[]; view: View; sortBy: (c: Column) => void }) {
  const grouped = view.group === 'plan'
  const cells: Record<Column, Omit<TableColumn<Row>, 'key' | 'label'>> = {
    number: { cell: (r) => r.number, td: () => ({ className: 'num' }) },
    title: { primary: true, cell: (r) => <a href={r.href}>{r.title}</a> },
    plan: { cell: (r) => <a href={`/plans/${encodeURIComponent(r.plan.slug)}`}>{r.plan.title}</a> },
    kind: { cell: statusLabel },
    holds: { cell: (r) => r.holds.join(', ') },
    status: { cell: statusLabel, td: () => ({ className: 'nowrap' }) },
    priority: { cell: priorityLabel },
    at: {
      cell: (r) => (
        <time dateTime={r.at} title={r.at && new Date(r.at).toLocaleString()}>
          {when(r.at)}
        </time>
      ),
      td: () => ({ className: 'soft' }),
    },
  }
  const columns = COLUMNS[tab]
    .filter((c) => !(grouped && c.column === 'plan'))
    .map(({ column, label }) => ({ key: column, label, sortable: true, ...cells[column] }))
  const table = { className: 'inbox', columns, rowKey: (r: Row) => r.key, sort: view.sort, onSort: sortBy, under: (r: Row) => r.summary, indent: true }
  return grouped ? (
    <DataTable
      {...table}
      groups={groupRows(rows).map((g) => ({
        key: g.plan.slug,
        heading: (
          <>
            <a href={`/plans/${encodeURIComponent(g.plan.slug)}`}>{g.plan.title}</a> <span className="num">{g.rows.length}</span>
          </>
        ),
        rows: g.rows,
      }))}
    />
  ) : (
    <DataTable {...table} rows={rows} />
  )
}
