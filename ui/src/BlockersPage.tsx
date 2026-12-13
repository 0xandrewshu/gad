import { useEffect, useState } from 'react'
import { Button } from './components/Button'
import { DataTable, type Column as TableColumn } from './components/DataTable'
import { get, setBlockerPriority, setRequestBlockerPriority, useGet } from './api'
import {
  blockerRows,
  proposalRows,
  COLUMNS,
  filedRows,
  filterRows,
  groupRows,
  kindLabel,
  nextSort,
  onePerBlocker,
  readView,
  requestOf,
  sortRows,
  typeLabel,
  withPriority,
  writeView,
  type Column,
  type Filters,
  type BlockersData,
  type BlockersPlan,
  type BlockersWork,
  type Row,
  type View,
} from './blockersData'
import { useLatest } from './latest'
import { tagsOf } from './planOrder'
import { BulkPriority, PriorityControl } from './Priority'
import type { Priority } from './priority'
import { eachPlan } from './requestsData'
import { stageText } from './runs'
import { Clock } from './Stages'
import { Stale } from './Stale'
import { inOrder } from './tagEdit'
import { TagFilter } from './TagFilter'
import { when } from './time'
import { TopBar } from './TopBar'

/** The blockers waiting on the user, from every active plan and open request. */
export function BlockersPage() {
  const { data, error, set } = useGet<BlockersData>('/api/blockers')
  const latest = useLatest(data)
  async function savePriority(r: Row, p: Priority) {
    await (r.resource.type === 'request' ? setRequestBlockerPriority : setBlockerPriority)(r.resource.slug, r.number, p)
    set(withPriority(latest.current ?? { plans: [], requests: [] }, r, p), 'saved')
  }
  return (
    <>
      <TopBar at="blockers" />
      <main className="page">
        <h1>Blockers</h1>
        <p className="soft">Questions and actions only you can clear, on plans and requests. Each one holds up what’s listed beside it.</p>
        {data ? <BlockersView data={data} savePriority={savePriority} /> : error ? <p role="alert">Can't load the blockers: {error}</p> : <p>Loading…</p>}
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

const CLEAR: Partial<Filters> = { q: '', plan: '', repo: '', tags: [] }

type SavePriority = (r: Row, p: Priority) => Promise<void>

function BlockersView({ data, savePriority }: { data: BlockersData; savePriority: SavePriority }) {
  const { plans, requests } = data
  const [view, setView] = useState(() => readView(location.search))
  function change(to: Partial<View>) {
    const next = { ...view, ...to }
    setView(next)
    history.replaceState(null, '', writeView(next))
  }
  const all = blockerRows(data)
  const rows = sortRows(filterRows(all, view), view.sort)
  const proposals = sortRows(filterRows(proposalRows(plans), view), view.sort)
  const filed = filterRows(filedRows(useWork(plans)), view)
  const repos = [...new Set([...plans.map((p) => p.repo), ...requests.flatMap((r) => r.repos ?? [])].filter((r) => r !== null))].sort()
  const filtered = view.q || view.plan || view.repo || view.tags.length > 0
  const tags = tagsOf(plans)
  const [picked, setPicked] = useState<Set<string>>(() => new Set())
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState('')
  const [queue] = useState(inOrder) // a row's change waits for a change of many, and so stays when it was made later
  // Only what's in sight: the bar leaves alone a picked row that the filters hide, until it shows again.
  const chosen = [...rows, ...proposals].filter((r) => picked.has(r.key))
  const blockers = onePerBlocker(chosen)
  function pick(keys: string[], on: boolean) {
    const next = new Set(picked)
    for (const k of keys) (on ? next.add(k) : next.delete(k))
    setPicked(next)
  }
  /** One call for each blocker, in turn. One that fails doesn't stop the rest, and the pick stays, so it can be tried again. */
  async function saveAll(p: Priority) {
    setBusy(true)
    setSaid('')
    const { failed } = await queue(() => eachPlan(blockers.map((r) => r.key), (key) => savePriority(blockers.find((r) => r.key === key)!, p)))
    if (failed.length) setSaid(`Priority not changed for ${failed.map((f) => { const r = blockers.find((b) => b.key === f.plan)!; return `${r.number} of ${r.resource.title} (${f.error})` }).join(', ')}.`)
    setBusy(false)
  }
  const table = { view, sortBy: (c: Column) => change({ sort: nextSort(view.sort, c) }), savePriority: (r: Row, p: Priority) => queue(() => savePriority(r, p)), picked, pick }
  return (
    <>
      <div className="filters">
        <input type="search" placeholder="Find" aria-label="Find a blocker" value={view.q} onChange={(e) => change({ q: e.target.value })} />
        <select aria-label="Resource" value={view.plan} onChange={(e) => change({ plan: e.target.value })}>
          <option value="">All resources</option>
          <optgroup label="Plans">
            {plans.toSorted((a, b) => a.title.localeCompare(b.title)).map((p) => (
              <option key={p.slug} value={p.slug}>
                {p.title}
              </option>
            ))}
          </optgroup>
          {requests.length > 0 && (
            <optgroup label="Requests">
              {requests.map(requestOf).map((r) => (
                <option key={r.key} value={r.key}>
                  {r.slug}. {r.title}
                </option>
              ))}
            </optgroup>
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
        {(tags.length > 0 || view.tags.length > 0) && <TagFilter all={tags} tags={view.tags} tagMode={view.tagMode} change={change} of="the blockers of" />}
        {filtered && (
          <Button variant="text" onClick={() => change(CLEAR)}>
            Clear
          </Button>
        )}
        <span className="grow" />
        <span className="soft" id="blockers-group">
          Group by
        </span>
        <span role="group" aria-labelledby="blockers-group" className="toggle">
          {(['', 'plan'] as const).map((g) => (
            <button key={g} type="button" aria-pressed={view.group === g} onClick={() => change({ group: g })}>
              {g ? 'Resource' : 'None'}
            </button>
          ))}
        </span>
      </div>
      {chosen.length > 0 && (
        <div className="action-bar" role="toolbar" aria-label="Act on the blockers you picked">
          <b>{chosen.length} selected</b>
          <BulkPriority
            of="the picked blockers"
            values={blockers.map((r) => r.priority)}
            foot={blockers.some((r) => r.resource.type === 'request') ? 'Sets all the picked blockers at once. Activity can undo it for a plan’s, not a request’s.' : 'Sets all the picked blockers at once. Undo it on Activity.'}
            disabled={busy}
            pick={(p) => void saveAll(p)}
          />
          <Button variant="text" className="clear" onClick={() => setPicked(new Set())}>
            Clear
          </Button>
        </div>
      )}
      {said && (
        <p role="alert" className="failed">
          {said}
        </p>
      )}
      {proposals.length > 0 && (
        <section aria-labelledby="blockers-proposals">
          <h2 id="blockers-proposals">Proposals waiting for you</h2>
          <p className="soft">Changes an agent proposed in a reply. Nothing changes until you apply them, in the blocker’s Conversation.</p>
          <RowTable {...table} rows={proposals} of="proposals" />
        </section>
      )}
      {proposals.length > 0 && rows.length > 0 && <h2>Questions and actions</h2>}
      {rows.length === 0 ? (
        proposals.length === 0 && <p>
          {all.length === 0 ? (
            'Nothing is waiting on you.'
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
        <RowTable {...table} rows={rows} of="questions and actions" />
      )}
      {filed.length > 0 && <Filed rows={filed} />}
    </>
  )
}

/** The plans, with where the review of each question that was just filed is now. Its start and end load the page again, but
 * not the stages in between: those are asked for here while there are some. */
function useWork(plans: BlockersPlan[]): BlockersPlan[] {
  const [work, setWork] = useState<{ of: BlockersPlan[]; now: BlockersWork['work'] }>()
  const some = plans.some((p) => p.work.length > 0)
  useEffect(() => {
    if (!some) return
    const abort = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      if (!document.hidden) {
        try {
          setWork({ of: plans, now: (await get<BlockersWork>('/api/blockers/work', abort.signal)).work })
        } catch {
          // gad is being restarted, or is gone: the next look says.
        }
      }
      if (!abort.signal.aborted) timer = setTimeout(look, 2000)
    }
    timer = setTimeout(look, 2000)
    return () => {
      abort.abort()
      clearTimeout(timer)
    }
  }, [plans, some])
  return some && work?.of === plans ? plans.map((p) => ({ ...p, work: work.now[p.slug] ?? [] })) : plans
}

/** The questions and actions that an agent filed and another one is reading: folded, since they're the user's in a minute or
 * two. No count has them, and they can't be picked. */
function Filed({ rows }: { rows: ReturnType<typeof filedRows> }) {
  return (
    <details className="fold">
      <summary>
        Reviewing <span className="num">{rows.length}</span> <small>· {rows.length === 1 ? 'it’s' : 'they’re'} yours in a minute or two</small>
      </summary>
      <p className="soft">An agent filed {rows.length === 1 ? 'this' : 'these'}, and another one is making sure {rows.length === 1 ? 'it’s' : 'they’re'} clear. You can open and answer one now, which ends its review.</p>
      <DataTable
        className="blockers-table"
        rowKey={(r) => r.key}
        rows={rows}
        columns={[
          { key: 'number', label: '#', cell: (r) => r.number, td: () => ({ className: 'num' }) },
          // Both links are gad's own: blockersData.ts builds each as /plans/… or /requests/…, with the name encoded, so
          // neither can be a javascript: address.
          // nosemgrep: typescript.react.security.audit.react-href-var.react-href-var
          { key: 'title', label: 'Question or action', primary: true, cell: (r) => <a href={r.href}>{r.title}</a> },
          // nosemgrep: typescript.react.security.audit.react-href-var.react-href-var
          { key: 'plan', label: 'Resource', cell: (r) => <a href={r.resource.href}>{r.resource.title}</a> },
          { key: 'kind', label: 'Kind', cell: kindLabel },
          { key: 'status', label: 'Status', cell: (r) => <Where work={r.work} />, td: () => ({ className: 'nowrap' }) },
          { key: 'at', label: 'Filed', cell: (r) => <time dateTime={r.at}>{when(r.at)}</time>, td: () => ({ className: 'soft' }) },
        ]}
        under={(r) => r.summary}
        indent={1}
      />
    </details>
  )
}

const Where = ({ work }: { work: Parameters<typeof stageText>[0] }) => {
  const { text, since } = stageText(work)
  return (
    <>
      {text[0].toUpperCase() + text.slice(1)} {since && <Clock since={since} />}
    </>
  )
}

function RowTable({ rows, of, view, sortBy, savePriority, picked, pick }: {
  rows: Row[]
  of: string // what the rows are, for a screen reader
  view: View
  sortBy: (c: Column) => void
  savePriority: SavePriority
  picked: Set<string>
  pick: (keys: string[], on: boolean) => void
}) {
  const grouped = view.group === 'plan'
  const cells: Record<Column, Omit<TableColumn<Row>, 'key' | 'label'>> = {
    number: { cell: (r) => r.number, td: () => ({ className: 'num' }) },
    title: { primary: true, cell: (r) => <a href={r.href}>{r.title}</a> },
    plan: { cell: (r) => <a href={r.resource.href}>{r.resource.title}</a> },
    type: { cell: (r) => typeLabel(r.resource) },
    kind: { cell: kindLabel },
    holds: { cell: (r) => r.holds.join(', ') },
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
  const check: TableColumn<Row, Column | 'pick'> = {
    key: 'pick',
    label: <input type="checkbox" aria-label={`Select all ${of}`} checked={rows.every((r) => picked.has(r.key))} onChange={(e) => pick(rows.map((r) => r.key), e.target.checked)} />,
    cell: (r) => <input type="checkbox" aria-label={`Select ${r.kind} ${r.number} of ${r.resource.title}`} checked={picked.has(r.key)} onChange={(e) => pick([r.key], e.target.checked)} />,
  }
  const columns: TableColumn<Row, Column | 'pick'>[] = [check, ...COLUMNS.filter((c) => !(grouped && (c.column === 'plan' || c.column === 'type'))).map(({ column, label }) => ({ key: column, label, sortable: true, ...cells[column] }))]
  const table = {
    className: 'blockers-table',
    columns,
    rowKey: (r: Row) => r.key,
    rowProps: (r: Row) => ({ className: picked.has(r.key) ? 'on' : undefined }),
    sort: view.sort,
    onSort: (key: Column | 'pick') => sortBy(key as Column), // only the sortable columns call it
    under: (r: Row) => r.summary,
    indent: 2, // the check box and the number
  }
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
