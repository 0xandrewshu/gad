import { Popover } from '@base-ui/react/popover'
import { Input } from './components/Field'
import { useRef, useState, type KeyboardEvent } from 'react'
import { Caret } from './components/icons'
import { Button } from './components/Button'
import { cn } from './lib/utils'
import type { Tagged } from './api'
import type { Plan } from './planOrder'
import { asTag, changes, cycle, picked, shareOf, shown, summary, tagProblem, type Pending, type Share } from './tagEdit'

// Setting plan tags on the Plans page: + Tag under a
// plan's title edits that plan's tags, saving each tick at once; Tags in the action bar edits the picked plans', with a
// dash for a tag some of them have, and saves on Apply. Both send POST /api/plans/tags.

/** Saves a change of tags and puts the answer in the list; it throws the reason when gad refuses. */
export type SaveTags = (body: { plans: string[]; add?: string[]; remove?: string[] }) => Promise<Tagged>

/** + Tag under a plan's title. */
export function RowTagEditor({ plan, all, save }: { plan: Plan; all: { tag: string; count: number }[]; save: SaveTags }) {
  const [open, setOpen] = useState(false)
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger render={<Button variant="bare" className="plan-tag add" title="Add or take off tags" aria-label={`Tags of ${plan.title}`} />}>+ Tag</Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner className="menu-at" align="start" sideOffset={4}>
          <Popover.Popup className="menu tag-menu" aria-label={`Tags of ${plan.title}`}>
            <TagPicker plans={[plan]} all={all} save={save} close={() => setOpen(false)} live />
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

/** Tags, in the action bar over the picked plans. */
export function BulkTagEditor({ plans, all, save }: { plans: Plan[]; all: { tag: string; count: number }[]; save: SaveTags }) {
  const [open, setOpen] = useState(false)
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger render={<Button className={cn(open && 'border-link bg-pick font-strong text-link', 'data-popup-open:border-link data-popup-open:bg-pick data-popup-open:font-strong data-popup-open:text-link')} />}>
        Tags{' '}
        <Caret />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner className="menu-at" align="start" sideOffset={6}>
          <Popover.Popup className="menu tag-menu" aria-label="Tags of the picked plans">
            <TagPicker plans={plans} all={all} save={save} close={() => setOpen(false)} />
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

/** The editor: a field that finds a tag or adds a new one, then a check box per tag. live saves each tick; otherwise
 * the ticks wait for Apply. */
function TagPicker({ plans, all, save, close, live = false }: { plans: Plan[]; all: { tag: string; count: number }[]; save: SaveTags; close: () => void; live?: boolean }) {
  const [typed, setTyped] = useState('')
  const [pending, setPending] = useState<Pending>({})
  // The tags shown when it opened stay while it's open, even when a save takes the last of one off.
  const [seen] = useState(() => all.map((a) => a.tag))
  const [added, setAdded] = useState<string[]>([])
  // Saves under way: a live editor's ticks show at once, as pending, until theirs is over.
  const [saving, setSaving] = useState(0)
  const busy = saving > 0
  const applying = busy && !live // what Apply sends is set, and it closes the editor: no more changes until it's over
  const turns = useRef(new Map<string, number>()) // how many times each tag was put on or off, live
  const [error, setError] = useState('')
  const counts = new Map(all.map((a) => [a.tag, a.count]))
  const listed = [...new Set([...seen, ...all.map((a) => a.tag), ...plans.flatMap((p) => p.tags ?? []), ...added])]
  const q = asTag(typed)
  const matches = listed.filter((t) => t.includes(q))
  const known = listed.includes(q)
  const problem = q && !known ? tagProblem(q) : ''
  const canAdd = q !== '' && !known && !problem
  const n = plans.length
  const said = summary(plans, pending)

  async function send(body: { add?: string[]; remove?: string[] }, after?: () => void) {
    setSaving((n) => n + 1)
    setError('')
    try {
      await save({ plans: plans.map((p) => p.slug), ...body })
      after?.()
    } catch (err) {
      setError(`Not saved: ${(err as Error).message}`)
    } finally {
      setSaving((n) => n - 1)
    }
  }
  /** Live: shows the tag on or off now, and saves it. Shown as saved once the tag's last save is over, or as it was if it
   * failed. */
  function put(tag: string, on: boolean) {
    const turn = (turns.current.get(tag) ?? 0) + 1
    turns.current.set(tag, turn)
    setPending((p) => ({ ...p, [tag]: on }))
    void send(on ? { add: [tag] } : { remove: [tag] }).finally(() => {
      if (turns.current.get(tag) !== turn) return // a later click's save is still to come
      setPending((p) => {
        const next = { ...p }
        delete next[tag]
        return next
      })
    })
  }
  function tick(tag: string, share: Share) {
    if (live) put(tag, shown(share, pending, tag) !== 'all')
    else setPending(cycle(share, pending, tag))
  }
  function add() {
    if (!canAdd || applying) return
    setAdded([...added, q])
    setTyped('')
    if (live) put(q, true)
    else setPending({ ...pending, [q]: true })
  }
  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key !== 'Enter') return
    e.preventDefault()
    if (canAdd) add()
    else if (matches.length === 1 && !busy) {
      tick(matches[0], shareOf(plans, matches[0]))
      setTyped('')
    }
  }

  return (
    <div className="tag-editor">
      <label className="soft" htmlFor="tag-editor-q">
        {n === 1 ? 'Tags of this plan' : `Tags of the ${n} picked plans`}
      </label>
      <Input className="w-full text-foreground" id="tag-editor-q" type="text" autoComplete="off" spellCheck={false} placeholder="Find or add a tag" value={typed} onChange={(e) => setTyped(e.target.value)} onKeyDown={onKey} autoFocus />
      {problem && <p className="tag-problem">{problem}</p>}
      {error && (
        <p role="alert" className="tag-problem">
          {error}
        </p>
      )}
      <div className="tag-options">
        {canAdd && (
          <Button variant="bare" className="tag-new" disabled={busy} onClick={add}>
            + Add new tag “{q}”{n > 1 && ` to all ${n}`}
          </Button>
        )}
        {matches.map((tag) => {
          const share = shareOf(plans, tag)
          const now = shown(share, pending, tag)
          const changed = !live && picked(pending, tag) !== undefined
          return (
            <label key={tag}>
              <input
                type="checkbox"
                checked={now === 'all'}
                disabled={applying}
                ref={(el) => {
                  if (el) el.indeterminate = now === 'some'
                }}
                onChange={() => tick(tag, share)}
              />
              <span className="grow">{tag}</span>
              {changed && <span className="tag-change">{pending[tag] ? 'add' : 'take off'}</span>}
              <span className="soft">{n > 1 ? `on ${now === 'some' ? plans.filter((p) => p.tags?.includes(tag)).length : now === 'all' ? n : 0} of ${n}` : (counts.get(tag) ?? 0)}</span>
            </label>
          )
        })}
        {matches.length === 0 && !canAdd && !problem && <p className="soft">No tags yet. Type one to add it.</p>}
      </div>
      {!live && n > 1 && <p className="soft">A dash: some of them have it. A click puts it on all, then takes it off all, then leaves it.</p>}
      <div className="tag-menu-foot">
        {live ? (
          <>
            <span className="soft">{busy ? 'Saving…' : 'Saved as you tick. Undo it on Activity.'}</span>
            <Button className="px-4 py-1" onClick={close}>Done</Button>
          </>
        ) : (
          <>
            <span>{said || 'No changes yet'}</span>
            <span className="tag-menu-buttons">
              <Button variant="text" onClick={close}>
                Cancel
              </Button>
              <Button variant="go" className="px-4 py-1" disabled={!said || busy} onClick={() => void send(changes(pending), close)}>
                {busy ? 'Applying…' : 'Apply'}
              </Button>
            </span>
          </>
        )}
      </div>
    </div>
  )
}
