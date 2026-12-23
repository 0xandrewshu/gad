import { X } from 'lucide-react'
import { FIELD, Input, Textarea } from './components/Field'
import { cn } from './lib/utils'
import { Combobox } from '@base-ui/react/combobox'
import { useEffect, useId, useRef, useState } from 'react'
import { Button } from './components/Button'
import { send } from './api'
import type { Plan } from './planOrder'
import { PriorityControl, PriorityMark } from './Priority'
import type { Priority } from './priority'
import { autoLabel, eachPlan, fitsAction, onePerPlan, planMatches, requestPath, type Request } from './requestsData'
import { setUnsaved } from './Updated'

/** The one request form: what should happen, in words, with an optional action and
 * plans. Shown in the main area of the Requests page and in a drawer on the Plans page. The primary button carries the
 * request out once nothing needs the user; Draft stops before changing any plan. */
export function RequestForm({
  plans,
  action: action0 = '',
  picked: picked0 = [],
  text: text0 = '',
  made,
  autoFocus,
}: {
  plans: Plan[] // every plan: the picker offers the ones the action fits
  action?: string
  picked?: string[] // plan slugs
  text?: string // a template's, to edit before it's sent
  made: (r: Request) => void
  autoFocus?: boolean
}) {
  const [text, setText] = useState(text0)
  const [action, setAction] = useState(action0)
  const [picked, setPicked] = useState<string[]>(picked0)
  const [priority, setPriority] = useState<Priority>('medium')
  const [busy, setBusy] = useState<'' | 'send' | 'draft'>('') // while it's sent, nothing can change what's sent
  const [error, setError] = useState('')
  const [done, setDone] = useState<{ plan: string; request: Request }[]>([]) // made for some plans, before one failed
  const title = (slug: string) => plans.find((p) => p.slug === slug)?.title ?? slug
  const empty = !text.trim() && !action.trim()
  // What's typed here isn't lost to a reload when gad serve is updated; a form that's closed, or whose
  // request was made, holds nothing.
  const changed = text !== text0 || action !== action0 || picked.join() !== picked0.join() || priority !== 'medium'
  const alive = useRef(true)
  const part = useId()
  useEffect(() => setUnsaved(part, changed), [part, changed])
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
      setUnsaved(part, false)
    }
  }, [part])
  async function go(draft: boolean) {
    setBusy(draft ? 'draft' : 'send')
    setError('')
    const one = (plans: string[]) =>
      send<{ request: Request }>('/api/requests', {
        action: action.trim() || undefined,
        body: text.trim() || undefined,
        plans,
        check_only: draft,
        priority,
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
    setUnsaved(part, false)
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
      <Textarea className="min-h-[12rem] text-md" id="rf-what" rows={text0 ? 14 : 8} value={text} autoFocus={autoFocus} readOnly={!!busy} onChange={(e) => setText(e.target.value)} />
      <div className="two">
        <div>
          <label htmlFor="rf-action" className="head">
            Action <span className="soft">Optional</span>
          </label>
          <Input
            id="rf-action"
            className="w-full px-3"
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
                  <X />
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
      <div className="with-priority">
        <span className="head">Priority</span>
        {busy ? <PriorityMark value={priority} /> : <PriorityControl value={priority} of="the request" foot="Agents don’t check it sooner." save={async (p) => setPriority(p)} />}
      </div>
      <p className="soft">The agent changes the plans you add. For an update or a request in your own words, also any other plan your text is about: you can remove a link later. A question needs none.</p>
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
        <Button type="submit" variant="go" disabled={!!busy || empty}>
          {busy === 'send' ? 'Sending…' : autoLabel(action)}
        </Button>
        <Button disabled={!!busy || empty} onClick={() => void go(true)}>
          {busy === 'draft' ? 'Sending…' : 'Draft'}
        </Button>
      </div>
      <p className="soft">
        Either way the request gets its own page, with the conversation, any questions for you, and what it made. Draft stops before changing any plan.
      </p>
    </form>
  )
}

/** "+ Add a plan": a box that suggests plans as you type (a combobox). Arrows move, Enter or a click adds, Escape closes.
 * It stays open after an add, for the next one. */
function PlanPicker({ id, plans, pick, disabled }: { id: string; plans: Plan[]; pick: (slug: string) => void; disabled?: boolean }) {
  const [q, setQ] = useState('')
  const [open, setOpen] = useState(false)
  const shown = planMatches(plans, q)
  return (
    <div className="plan-picker">
      <Combobox.Root
        items={plans}
        filteredItems={shown}
        itemToStringLabel={(p: Plan) => p.title}
        // Picking adds to the chips beside it, so the box itself never holds a value.
        value={null}
        onValueChange={(p: Plan | null) => {
          if (p) {
            pick(p.slug)
            setQ('')
          }
        }}
        inputValue={q}
        onInputValueChange={(v, { reason }) => reason !== 'item-press' && setQ(v)}
        open={open && shown.length > 0}
        onOpenChange={(o, { reason }) => reason !== 'item-press' && setOpen(o)}
        autoHighlight
        readOnly={disabled}
      >
        <Combobox.Input
          id={id}
          className={cn(FIELD, 'w-full px-3')}
          placeholder="+ Add a plan: type to find one"
          onFocus={() => setOpen(true)}
          onBlur={() => setOpen(false)}
          onKeyDown={(e) => e.key === 'Enter' && e.preventDefault() /* not the form's submit */}
        />
        <Combobox.Portal>
          {/* Always under the box, so it never covers the fields above: it scrolls when there's no room. */}
          <Combobox.Positioner className="suggest-at" sideOffset={4} collisionAvoidance={{ side: 'none' }}>
            <Combobox.Popup className="suggest">
              <Combobox.List>
                {(p: Plan) => (
                  <Combobox.Item key={p.slug} value={p}>
                    {p.title}
                    <span className="soft">{p.slug}</span>
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>
      {open && q.trim() && !shown.length && <p className="soft suggest-none">No plan matches.</p>}
    </div>
  )
}
