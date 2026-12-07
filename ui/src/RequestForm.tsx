import { useEffect, useRef, useState } from 'react'
import { send } from './api'
import type { Plan } from './planOrder'
import { autoLabel, eachPlan, fitsAction, onePerPlan, planMatches, requestPath, type Request } from './requestsData'
import { setUnsaved } from './Updated'

/** The one request form: what should happen, in words, with an optional action and
 * plans. Shown in the main area of the Requests page and in a drawer on the Plans page. The primary button carries the
 * request out once nothing needs the user; Draft stops before changing any plan. */
export function RequestForm({
  plans,
  action: action0 = '',
  picked: picked0 = [],
  made,
  autoFocus,
}: {
  plans: Plan[] // every plan: the picker offers the ones the action fits
  action?: string
  picked?: string[] // plan slugs
  made: (r: Request) => void
  autoFocus?: boolean
}) {
  const [text, setText] = useState('')
  const [action, setAction] = useState(action0)
  const [picked, setPicked] = useState<string[]>(picked0)
  const [busy, setBusy] = useState<'' | 'send' | 'draft'>('') // while it's sent, nothing can change what's sent
  const [error, setError] = useState('')
  const [done, setDone] = useState<{ plan: string; request: Request }[]>([]) // made for some plans, before one failed
  const title = (slug: string) => plans.find((p) => p.slug === slug)?.title ?? slug
  const empty = !text.trim() && !action.trim()
  // What's typed here isn't lost to a reload when gad serve is updated; a form that's closed, or whose
  // request was made, holds nothing.
  const changed = text.trim() !== '' || action !== action0 || picked.join() !== picked0.join()
  const alive = useRef(true)
  useEffect(() => setUnsaved(changed), [changed])
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
      setUnsaved(false)
    }
  }, [])
  async function go(draft: boolean) {
    setBusy(draft ? 'draft' : 'send')
    setError('')
    const one = (plans: string[]) =>
      send<{ request: Request }>('/api/requests', {
        action: action.trim() || undefined,
        body: text.trim() || undefined,
        plans,
        check_only: draft,
      }).then((r) => r.request)
    let first: Request
    try {
      if (onePerPlan(action) && picked.length > 1) {
        // Close is about one plan: several get a request each, as the dialog sent them before. One that fails doesn't stop
        // the rest, and only the plans without a request stay, to try again.
        const { ok, failed } = await eachPlan(picked, (plan) => one([plan]))
        if (!alive.current) return
        if (failed.length) {
          setDone([...done, ...ok])
          setPicked(failed.map((f) => f.plan))
          setError(`No request for ${failed.length === 1 ? 'this plan' : 'these plans'}: ${failed.map((f) => `${title(f.plan)}: ${f.error}`).join('; ')}`)
          setBusy('')
          return
        }
        first = ok[0].request
      } else {
        first = await one(picked)
      }
      first = done[0]?.request ?? first // the first of the plans' requests, when an earlier try made some
    } catch (err) {
      if (!alive.current) return
      setError((err as Error).message)
      setBusy('')
      return
    }
    // Not from a form that was closed meanwhile: another may be open, with its own unsaved text.
    if (!alive.current) return
    setUnsaved(false)
    made(first)
  }
  return (
    <form
      className="request-form"
      onSubmit={(e) => {
        e.preventDefault()
        void go(false)
      }}
    >
      <label htmlFor="rf-what" className="head">
        What should happen?
      </label>
      <textarea id="rf-what" rows={8} value={text} autoFocus={autoFocus} readOnly={!!busy} onChange={(e) => setText(e.target.value)} />
      <div className="two">
        <div>
          <label htmlFor="rf-action" className="head">
            Action <span className="soft">Optional</span>
          </label>
          <input
            id="rf-action"
            className="wide"
            value={action}
            placeholder="Leave empty and the agent works it out"
            readOnly={!!busy}
            onChange={(e) => setAction(e.target.value)}
          />
        </div>
        <div>
          <label htmlFor="rf-plan" className="head">
            Plans <span className="soft">Optional</span>
          </label>
          <div className="chips">
            {picked.map((s) => (
              <span key={s} className="chip">
                {title(s)}
                <button type="button" aria-label={`Remove ${title(s)}`} disabled={!!busy} onClick={() => setPicked(picked.filter((x) => x !== s))}>
                  ×
                </button>
              </span>
            ))}
            <PlanPicker
              id="rf-plan"
              disabled={!!busy}
              plans={plans.filter((p) => !picked.includes(p.slug) && fitsAction(p, action))}
              pick={(slug) => !busy && setPicked([...picked, slug])}
            />
          </div>
        </div>
      </div>
      <p className="soft">Add each plan that should change: the agent changes only those, and the plans it makes. A question needs none.</p>
      {done.length > 0 && (
        <p role="status">
          Made {done.length === 1 ? 'a request' : 'requests'} for{' '}
          {done.map((d, i) => (
            <span key={d.plan}>
              {i > 0 && ', '}
              <a href={requestPath(d.request.slug)}>{title(d.plan)}</a>
            </span>
          ))}
          .
        </p>
      )}
      {error && (
        <p role="alert" className="failed">
          {error}
        </p>
      )}
      <div className="actions">
        <button type="submit" className="btn go" disabled={!!busy || empty}>
          {busy === 'send' ? 'Sending…' : autoLabel(action)}
        </button>
        <button type="button" className="btn" disabled={!!busy || empty} onClick={() => void go(true)}>
          {busy === 'draft' ? 'Sending…' : 'Draft'}
        </button>
      </div>
      <p className="soft">
        Either way the request gets its own page, with the conversation, any questions for you, and what it made. Draft stops before changing any plan.
      </p>
    </form>
  )
}

/** "+ Add a plan": a box that suggests plans as you type (a combobox). Arrows move, Enter or a click adds, Escape closes. */
function PlanPicker({ id, plans, pick, disabled }: { id: string; plans: Plan[]; pick: (slug: string) => void; disabled?: boolean }) {
  const [q, setQ] = useState('')
  const [open, setOpen] = useState(false)
  const [at, setAt] = useState(0)
  const shown = planMatches(plans, q)
  const list = `${id}-list`
  function choose(p: Plan) {
    pick(p.slug)
    setQ('')
    setAt(0)
  }
  return (
    <div className="plan-picker">
      <input
        id={id}
        className="wide"
        role="combobox"
        aria-expanded={open && shown.length > 0}
        aria-controls={list}
        aria-autocomplete="list"
        aria-activedescendant={open && shown[at] ? `${list}-${at}` : undefined}
        autoComplete="off"
        placeholder="+ Add a plan: type to find one"
        readOnly={disabled}
        value={q}
        onChange={(e) => {
          setQ(e.target.value)
          setOpen(true)
          setAt(0)
        }}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault()
            setOpen(true)
            if (shown.length) setAt((at + (e.key === 'ArrowDown' ? 1 : shown.length - 1)) % shown.length)
          } else if (e.key === 'Enter') {
            e.preventDefault() // not the form's submit
            if (open && shown[at]) choose(shown[at])
          } else if (e.key === 'Escape' && open) {
            e.preventDefault()
            e.stopPropagation() // not the drawer's
            setOpen(false)
          }
        }}
      />
      {open && shown.length > 0 && (
        <ul id={list} role="listbox" className="suggest">
          {shown.map((p, i) => (
            <li
              key={p.slug}
              id={`${list}-${i}`}
              role="option"
              aria-selected={i === at}
              onMouseDown={(e) => e.preventDefault() /* keep the focus */}
              onMouseEnter={() => setAt(i)}
              onClick={() => choose(p)}
            >
              {p.title}
              <span className="soft">{p.slug}</span>
            </li>
          ))}
        </ul>
      )}
      {open && q.trim() && !shown.length && <p className="soft suggest-none">No plan matches.</p>}
    </div>
  )
}
