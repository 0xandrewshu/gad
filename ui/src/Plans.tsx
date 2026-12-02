import { useEffect, useState } from 'react'

// The fields this page uses of GET /api/plans (go/schema/plans.v1.json).
type Plan = {
  id: string
  title: string
  status: string
  created_at: string | null
}

async function fetchPlans(signal: AbortSignal): Promise<Plan[]> {
  const res = await fetch('/api/plans', { signal })
  if (!res.ok) {
    // gad answers {"error": "…"}; a proxy in between may not answer JSON at all.
    const body = await res.json().catch(() => null)
    throw new Error(body?.error ?? `${res.status} ${res.statusText}`)
  }
  return (await res.json()).plans
}

export function Plans() {
  const [plans, setPlans] = useState<Plan[]>()
  const [error, setError] = useState<string>()

  useEffect(() => {
    const abort = new AbortController()
    fetchPlans(abort.signal).then(setPlans, (err: Error) => {
      if (!abort.signal.aborted) setError(err.message)
    })
    return () => abort.abort()
  }, [])

  return (
    <main>
      <h1>Plans</h1>
      <PlanTable plans={plans} error={error} />
    </main>
  )
}

function PlanTable({ plans, error }: { plans?: Plan[]; error?: string }) {
  if (error) return <p role="alert">Can't load the plans: {error}</p>
  if (!plans) return <p>Loading…</p>
  if (plans.length === 0) return <p>No plans yet.</p>
  return (
    <table>
      <thead>
        <tr>
          <th scope="col">Title</th>
          <th scope="col">Status</th>
          <th scope="col">Created</th>
        </tr>
      </thead>
      <tbody>
        {plans.map((p) => (
          <tr key={p.id}>
            <td>{p.title}</td>
            <td>{p.status}</td>
            <td>{p.created_at}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
