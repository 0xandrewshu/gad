import { useState } from 'react'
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
import { Stale } from './Stale'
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
const CLEAR: Partial<Filters> = { q: '', plan: '', repo: '' }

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
  const filtered = view.q || view.plan || view.repo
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
        {filtered && (
          <button type="button" className="text" onClick={() => change(CLEAR)}>
            Clear
          </button>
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
              <button type="button" className="text" onClick={() => change(CLEAR)}>
                Clear the filters
              </button>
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
  const columns = COLUMNS[tab].filter((c) => !(grouped && c.column === 'plan'))
  const body = (rs: Row[]) => rs.map((r) => <RowLines key={r.key} row={r} tab={tab} span={columns.length - 1} planColumn={!grouped} />)
  return (
    <div className="scroll">
      <table className="inbox">
        <thead>
          <tr>
            {columns.map(({ column, label }) => (
              <th key={column} scope="col" className={`c-${column}`} aria-sort={view.sort.column !== column ? undefined : view.sort.down ? 'descending' : 'ascending'}>
                <button type="button" onClick={() => sortBy(column)}>
                  {label}
                </button>
              </th>
            ))}
          </tr>
        </thead>
        {grouped ? (
          groupRows(rows).map((g) => (
            <tbody key={g.plan.slug}>
              <tr>
                <th className="phase" colSpan={columns.length} scope="rowgroup">
                  <a href={`/plans/${encodeURIComponent(g.plan.slug)}`}>{g.plan.title}</a> <span className="num">{g.rows.length}</span>
                </th>
              </tr>
              {body(g.rows)}
            </tbody>
          ))
        ) : (
          <tbody>{body(rows)}</tbody>
        )}
      </table>
    </div>
  )
}

/** A row, and the line under it with its description. */
function RowLines({ row: r, tab, span, planColumn }: { row: Row; tab: Tab; span: number; planColumn: boolean }) {
  return (
    <>
      <tr className="main">
        <td className="num">{r.number}</td>
        <td className="title">
          <a href={r.href}>{r.title}</a>
        </td>
        {planColumn && (
          <td>
            <a href={`/plans/${encodeURIComponent(r.plan.slug)}`}>{r.plan.title}</a>
          </td>
        )}
        {tab === 'blockers' ? (
          <>
            <td>{statusLabel(r)}</td>
            <td>{r.holds.join(', ')}</td>
          </>
        ) : (
          <>
            <td className="nowrap">{statusLabel(r)}</td>
            <td>{priorityLabel(r)}</td>
          </>
        )}
        <td className="soft">
          <time dateTime={r.at} title={r.at && new Date(r.at).toLocaleString()}>
            {when(r.at)}
          </time>
        </td>
      </tr>
      <tr className="desc">
        <td />
        <td colSpan={span}>{r.summary}</td>
      </tr>
    </>
  )
}
