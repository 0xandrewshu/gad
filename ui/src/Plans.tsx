import { useState } from 'react'
import { useGet } from './api'
import { nextSort, readSort, sections, sortPlans, writeSort, type Column, type Plan, type Sort } from './planOrder'

const COLUMNS: [Column, string][] = [
  ['title', 'Title'],
  ['progress', 'Progress'],
  ['blockers', 'Blockers'],
  ['created', 'Created'],
  ['updated', 'Updated'],
]

export function Plans() {
  const { data, error } = useGet<{ plans: Plan[] }>('/api/plans')
  return (
    <main className="page">
      <h1>Plans</h1>
      <PlanSections plans={data?.plans} error={error} />
    </main>
  )
}

/** A table for each status, all sorted the same way. */
function PlanSections({ plans, error }: { plans?: Plan[]; error?: string }) {
  const [sort, setSort] = useState(() => readSort(location.search))
  if (error) return <p role="alert">Can't load the plans: {error}</p>
  if (!plans) return <p>Loading…</p>
  if (plans.length === 0) return <p>No plans yet.</p>

  // In the address too, so the order is the same on coming back from a plan.
  function sortBy(column: Column) {
    const next = nextSort(sort, column)
    setSort(next)
    history.replaceState(null, '', writeSort(next))
  }
  return sections(plans).map((s) => (
    <section key={s.title} aria-label={`${s.title} plans`}>
      <h2>
        {s.title} <span className="num">{s.plans.length}</span>
      </h2>
      <PlanTable plans={sortPlans(s.plans, sort)} sort={sort} sortBy={sortBy} />
    </section>
  ))
}

function PlanTable({ plans, sort, sortBy }: { plans: Plan[]; sort: Sort; sortBy: (c: Column) => void }) {
  return (
    <div className="scroll">
      <table className="plans">
        <thead>
          <tr>
            {COLUMNS.map(([column, label]) => (
              <th key={column} scope="col" aria-sort={sort.column !== column ? undefined : sort.down ? 'descending' : 'ascending'}>
                <button type="button" onClick={() => sortBy(column)}>
                  {label}
                </button>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {plans.map((p) => (
            <tr key={p.id}>
              <td>
                <a href={`/plans/${encodeURIComponent(p.slug)}`}>{p.title}</a>
              </td>
              <td className="nowrap" title={`${p.counts.completed} completed, ${p.counts.skipped} skipped`}>
                {p.counts.done} of {p.counts.total}
              </td>
              <td className={p.open_blockers ? undefined : 'soft'}>{p.open_blockers}</td>
              <td className="nowrap">{p.created_at}</td>
              <td className="nowrap">
                <LocalDay time={p.updated_at} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/** A timestamp's day here, written as created_at is (Swedish dates are YYYY-MM-DD). */
function LocalDay({ time }: { time: string }) {
  const at = new Date(time)
  return (
    <time dateTime={time} title={at.toLocaleString()}>
      {at.toLocaleDateString('sv')}
    </time>
  )
}
