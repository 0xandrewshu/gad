import { useState } from 'react'
import { Button } from './components/Button'
import { DataTable, type Column as TableColumn } from './components/DataTable'
import { setBlockerPriority, setRequestBlockerPriority, setTaskPriority, useGet } from './api'
import {
  blockerRows,
  proposalRows,
  COLUMNS,
  filterRows,
  groupRows,
  nextSort,
  onTab,
  readView,
  requestOf,
  sortRows,
  statusLabel,
  taskRows,
  typeLabel,
  withPriority,
  writeView,
  type Column,
  type Filters,
  type InboxData,
  type Row,
  type Tab,
  type View,
} from './inboxData'
import { useLatest } from './latest'
import { tagsOf } from './planOrder'
import { PriorityControl } from './Priority'
import type { Priority } from './priority'
import { Stale } from './Stale'
import { TagFilter } from './TagFilter'
import { when } from './time'
import { TopBar } from './TopBar'

/** The blockers waiting on the user, from every active plan and open request, and the plans' open tasks. */
export function Inbox() {
  const { data, error, set } = useGet<InboxData>('/api/inbox')
  const latest = useLatest(data)
  async function savePriority(r: Row, p: Priority) {
    await (r.resource.type === 'request' ? setRequestBlockerPriority : r.kind === 'task' ? setTaskPriority : setBlockerPriority)(r.resource.slug, r.number, p)
    set(withPriority(latest.current ?? { plans: [], requests: [] }, r, p), 'saved')
  }
  return (
    <>
      <TopBar at="inbox" />
      <main className="page">
        <h1>Inbox</h1>
        {data ? <InboxView data={data} savePriority={savePriority} /> : error ? <p role="alert">Can't load the inbox: {error}</p> : <p>Loading…</p>}
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

const INTRO: Record<Tab, string> = {
  blockers: 'Questions and actions only you can clear, on plans and requests. Each one holds up what’s listed beside it.',
  tasks: 'Tasks in progress, and tasks an agent can start now.',
}
const NONE: Record<Tab, string> = { blockers: 'Nothing is waiting on you.', tasks: 'No task is in progress or can start.' }
const CLEAR: Partial<Filters> = { q: '', plan: '', repo: '', tags: [] }

type SavePriority = (r: Row, p: Priority) => Promise<void>

function InboxView({ data, savePriority }: { data: InboxData; savePriority: SavePriority }) {
  const { plans, requests } = data
  const [view, setView] = useState(() => readView(location.search))
  function change(to: Partial<View>) {
    const next = { ...view, ...to }
    setView(next)
    history.replaceState(null, '', writeView(next))
  }
  const all: Record<Tab, Row[]> = { blockers: blockerRows(data), tasks: taskRows(plans) }
  const shown: Record<Tab, Row[]> = { blockers: filterRows(all.blockers, onTab(view, 'blockers')), tasks: filterRows(all.tasks, onTab(view, 'tasks')) }
  const rows = sortRows(shown[view.tab], view.sort)
  const waiting = filterRows(proposalRows(plans), onTab(view, 'blockers')) // counted on both tabs, listed on Blockers
  const proposals = view.tab === 'blockers' ? sortRows(waiting, view.sort) : []
  const repos = [...new Set([...plans.map((p) => p.repo), ...requests.flatMap((r) => r.repos ?? [])].filter((r) => r !== null))].sort()
  const filtered = view.q || view.plan || view.repo || view.tags.length > 0
  const tags = tagsOf(plans)
  const resource = view.tab === 'blockers'
  const planOptions = plans.toSorted((a, b) => a.title.localeCompare(b.title)).map((p) => (
    <option key={p.slug} value={p.slug}>
      {p.title}
    </option>
  ))
  const tab = (t: Tab, label: string) => (
    <a
      href={writeView(onTab(view, t))}
      aria-current={view.tab === t ? 'page' : undefined}
      onClick={(e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return // a new tab or window, as the browser does
        e.preventDefault()
        change(onTab(view, t))
      }}
    >
      {label} <span className="num">{shown[t].length + (t === 'blockers' ? waiting.length : 0)}</span>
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
        <select aria-label={resource ? 'Resource' : 'Plan'} value={view.plan} onChange={(e) => change({ plan: e.target.value })}>
          <option value="">{resource ? 'All resources' : 'All plans'}</option>
          {resource ? (
            <>
              <optgroup label="Plans">{planOptions}</optgroup>
              {requests.length > 0 && (
                <optgroup label="Requests">
                  {requests.map(requestOf).map((r) => (
                    <option key={r.key} value={r.key}>
                      {r.slug}. {r.title}
                    </option>
                  ))}
                </optgroup>
              )}
            </>
          ) : (
            planOptions
          )}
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
              {g ? (resource ? 'Resource' : 'Plan') : 'None'}
            </button>
          ))}
        </span>
      </div>
      <p className="soft intro">{INTRO[view.tab]}</p>
      {proposals.length > 0 && (
        <section aria-labelledby="inbox-proposals">
          <h2 id="inbox-proposals">Proposals waiting for you</h2>
          <p className="soft">Changes an agent proposed in a reply. Nothing changes until you apply them, in the blocker’s Conversation.</p>
          <RowTable tab="blockers" rows={proposals} view={view} sortBy={(c) => change({ sort: nextSort(view.sort, c) })} savePriority={savePriority} />
        </section>
      )}
      {proposals.length > 0 && rows.length > 0 && <h2>Questions and actions</h2>}
      {rows.length === 0 ? (
        proposals.length === 0 && <p>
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
        <RowTable tab={view.tab} rows={rows} view={view} sortBy={(c) => change({ sort: nextSort(view.sort, c) })} savePriority={savePriority} />
      )}
      {view.tab === 'tasks' && <p className="soft note">Blocked tasks are left out: they show up here once what they wait on is done.</p>}
    </>
  )
}

function RowTable({ tab, rows, view, sortBy, savePriority }: { tab: Tab; rows: Row[]; view: View; sortBy: (c: Column) => void; savePriority: SavePriority }) {
  const grouped = view.group === 'plan'
  const cells: Record<Column, Omit<TableColumn<Row>, 'key' | 'label'>> = {
    number: { cell: (r) => r.number, td: () => ({ className: 'num' }) },
    title: { primary: true, cell: (r) => <a href={r.href}>{r.title}</a> },
    plan: { cell: (r) => <a href={r.resource.href}>{r.resource.title}</a> },
    type: { cell: (r) => typeLabel(r.resource) },
    kind: { cell: statusLabel },
    holds: { cell: (r) => r.holds.join(', ') },
    status: { cell: statusLabel, td: () => ({ className: 'nowrap' }) },
    priority: { cell: (r) => <PriorityControl value={r.priority} of={`${r.kind} ${r.number}`} foot={r.resource.type === 'request' ? 'Saved at once.' : undefined} save={(p) => savePriority(r, p)} /> },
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
    .filter((c) => !(grouped && (c.column === 'plan' || c.column === 'type')))
    .map(({ column, label }) => ({ key: column, label, sortable: true, ...cells[column] }))
  const table = { className: 'inbox', columns, rowKey: (r: Row) => r.key, sort: view.sort, onSort: sortBy, under: (r: Row) => r.summary, indent: true }
  return grouped ? (
    <DataTable
      {...table}
      groups={groupRows(rows).map((g) => ({
        key: g.resource.key,
        heading: (
          <>
            {g.resource.type === 'request' && <span className="soft">Request {g.resource.slug}: </span>}
            <a href={g.resource.href}>{g.resource.title}</a> <span className="num">{g.rows.length}</span>
          </>
        ),
        rows: g.rows,
      }))}
    />
  ) : (
    <DataTable {...table} rows={rows} />
  )
}
