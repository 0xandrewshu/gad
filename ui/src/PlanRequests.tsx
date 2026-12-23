import { ClipboardCheck, Plus } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'
import { MarkIcon } from './components/icons'
import { send, setRequestPriority, type SetData } from './api'
import { Button } from './components/Button'
import { DataTable, type Column } from './components/DataTable'
import { LocalDay } from './components/LocalDay'
import { RequestDrawer } from './components/RequestDrawer'
import type { Plan } from './planOrder'
import { useLatest } from './latest'
import { PriorityControl } from './Priority'
import { RequestForm } from './RequestForm'
import { requestPath, requestsOfPlan, REVIEW, statusOf, turnOf, type Listed, type Request, type RequestPage } from './requestsData'

/** The icon buttons in a plan's header: New request, the request form in a drawer with this plan added, and Review plan,
 * the same form filled in; then children, more icon buttons. Sending a request closes the drawer and stays on the plan. */
export function NewRequest({ slug, plans, sent, children }: { slug: string; plans: Plan[]; sent: (r: Request) => void; children?: ReactNode }) {
  const [form, setForm] = useState<{ n: number; action?: string; text?: string }>() // each opening is a new form
  const opener = useRef<HTMLButtonElement | null>(null) // the button that gets the focus back
  const open = (from: HTMLButtonElement, filled?: { action: string; text: string }) => {
    opener.current = from
    setForm({ n: Date.now(), action: filled?.action, text: filled?.text })
  }
  return (
    <>
      <div className="head-icons">
        <button type="button" className="icon main" aria-label="New request" title="New request" onClick={(e) => open(e.currentTarget)}>
          <Plus />
        </button>
        <button type="button" className="icon" aria-label={REVIEW.label} title={`${REVIEW.label}: ${REVIEW.hint.toLowerCase()}`} onClick={(e) => open(e.currentTarget, REVIEW)}>
          <ClipboardCheck />
        </button>
        {children}
      </div>
      <RequestDrawer open={!!form} close={() => setForm(undefined)} opener={opener}>
        {form && (
          <RequestForm
            key={form.n}
            plans={plans}
            picked={[slug]}
            action={form.action}
            text={form.text}
            made={(r) => {
              setForm(undefined)
              sent(r)
            }}
            autoFocus
          />
        )}
      </RequestDrawer>
    </>
  )
}

/** The plan's requests, open and finished, newest first, each with the link to this plan to remove. */
export function RequestsTab({ planID, requests, error, set }: {
  planID?: string // undefined while the plans load
  requests?: Listed[]
  error?: string
  set: SetData<{ requests: Listed[] }>
}) {
  const [busy, setBusy] = useState('')
  const [said, setSaid] = useState<{ ok: boolean; text: string }>()
  const latest = useLatest(requests)
  if (!planID || !requests) return <main className="page">{error ? <p role="alert">Can't load the requests: {error}</p> : <p>Loading…</p>}</main>
  const mine = requestsOfPlan(requests, planID)
  async function remove(r: Listed) {
    setBusy(r.slug)
    setSaid(undefined)
    try {
      const page = await send<RequestPage>(`/api/requests/${r.slug}/plans/${planID}/remove`, {})
      set({ requests: latest.current!.map((x) => (x.slug === r.slug ? { ...x, ...page.request } : x)) }, 'saved')
      setSaid({ ok: true, text: `Removed the link between request ${r.slug} and this plan. Changes already made stay: Undo on the request takes them back.` })
    } catch (err) {
      setSaid({ ok: false, text: (err as Error).message })
    }
    setBusy('')
  }
  const columns: Column<Listed>[] = [
    { key: 'number', label: '#', cell: (r) => r.slug, td: () => ({ className: 'num' }) },
    { key: 'title', label: 'Request', primary: true, cell: (r) => <a href={requestPath(r.slug)}>{r.title}</a> },
    {
      key: 'status',
      label: 'State',
      cell: (r) => {
        const [mark, text] = statusOf(r)
        return (
          <span className={`st st-${turnOf(r)}`}>
            <MarkIcon mark={mark} /> {text}
          </span>
        )
      },
    },
    {
      key: 'priority',
      label: 'Priority',
      cell: (r) => (
        <PriorityControl
          value={r.priority}
          of={`request ${r.slug}`}
          foot="Saved at once."
          save={async (p) => {
            const page = await setRequestPriority(r.slug, p)
            set({ requests: latest.current!.map((x) => (x.slug === r.slug ? { ...x, ...page.request } : x)) }, 'saved')
          }}
        />
      ),
    },
    { key: 'updated', label: 'Updated', cell: (r) => <LocalDay time={r.updated_at} />, td: () => ({ className: 'nowrap' }) },
    {
      key: 'link',
      label: 'Link to this plan',
      cell: (r) =>
        r.plans.some((p) => p.plan_id === planID && p.role === 'new') ? (
          <span className="soft">Made this plan</span>
        ) : (
          <Button variant="text" disabled={!!busy} aria-label={`Remove the link of request ${r.slug} to this plan`} onClick={() => void remove(r)}>
            Remove
          </Button>
        ),
    },
  ]
  return (
    <main className="page">
      {said && (
        <p role={said.ok ? 'status' : 'alert'} className={said.ok ? undefined : 'failed'}>
          {said.text}
        </p>
      )}
      {mine.length === 0 ? (
        <p className="soft">No requests about this plan.</p>
      ) : (
        <DataTable className="requests-list plan-requests" of={['request', 'requests']} columns={columns} rows={mine} rowKey={(r) => r.slug} />
      )}
    </main>
  )
}
