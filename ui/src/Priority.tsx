import { Menu } from '@base-ui/react/menu'
import { useRef, useState, type KeyboardEvent, type ReactElement } from 'react'
import { Button } from './components/Button'
import { PRIORITIES, priorityLabel, type Priority } from './priority'
import { inOrder } from './tagEdit'

// A priority as a marker, and the menu that changes it: arrows
// up or down, or two lines for Medium, then the word. Medium is faint, so what was raised or lowered stands out.

const MARKS: Record<Priority, string> = {
  highest: 'M3 8.5l5-4 5 4M3 13l5-4 5 4',
  high: 'M3 10.5l5-4.5 5 4.5',
  medium: 'M4 6.5h8M4 10h8',
  low: 'M3 6l5 4.5 5-4.5',
  lowest: 'M3 3.5l5 4 5-4M3 8l5 4 5-4',
}

const Mark = ({ p }: { p: Priority }) => (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d={MARKS[p]} />
  </svg>
)

const Caret = () => (
  <span aria-hidden="true" className="caret">
    ▾
  </span>
)

/** The marker and its word. */
const Level = ({ p }: { p: Priority }) => (
  <>
    <Mark p={p} />
    <span>{priorityLabel(p)}</span>
  </>
)

/** A priority that can't be changed here, such as a closed plan's. Nothing for what has none. */
export const PriorityMark = ({ value }: { value?: Priority | '' | null }) =>
  value ? (
    <span className={`priority p-${value}`} title={priorityLabel(value)}>
      <Level p={value} />
    </span>
  ) : null

/** Only the marker, after a title in a narrow list. Nothing for Medium. */
export const PriorityIcon = ({ value }: { value?: Priority }) =>
  value && value !== 'medium' ? (
    <span className={`priority p-${value}`} title={`Priority: ${priorityLabel(value)}`}>
      <Mark p={value} />
      <span className="sr-only">{priorityLabel(value)} priority</span>
    </span>
  ) : null

/** The menu of the five, under its trigger. Keys 1 to 5 pick one. counts says how many of the picked things have each. */
export function PriorityMenu({ trigger, label, value, counts, foot, pick }: {
  trigger: ReactElement
  label: string
  value?: Priority
  counts?: Partial<Record<Priority, number>>
  foot: string
  pick: (p: Priority) => void
}) {
  const [open, setOpen] = useState(false)
  function choose(p: Priority) {
    setOpen(false)
    pick(p)
  }
  function key(e: KeyboardEvent) {
    const p = /^[1-5]$/.test(e.key) && !e.ctrlKey && !e.metaKey && !e.altKey ? PRIORITIES[Number(e.key) - 1] : undefined
    if (!p) return
    e.preventDefault()
    e.stopPropagation()
    choose(p)
  }
  return (
    <Menu.Root open={open} onOpenChange={setOpen}>
      <Menu.Trigger render={trigger} />
      <Menu.Portal>
        <Menu.Positioner className="menu-at" align="start" sideOffset={4}>
          <Menu.Popup className="menu priority-menu" aria-label={label} onKeyDownCapture={key}>
            <Menu.RadioGroup value={value ?? ''}>
              {PRIORITIES.map((p, i) => (
                <Menu.RadioItem key={p} value={p} className={`p-${p}`} closeOnClick onClick={() => choose(p)}>
                  <Mark p={p} />
                  <span className="grow">{priorityLabel(p)}</span>
                  {counts ? <span className="soft">{counts[p]}</span> : <kbd aria-hidden="true">{i + 1}</kbd>}
                </Menu.RadioItem>
              ))}
            </Menu.RadioGroup>
            <p className="soft">{foot}</p>
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  )
}

/** The priority of one thing, with the menu to change it. A pick shows at once; when save throws, the old one is back,
 * with the reason. */
export function PriorityControl({ value, of, save, foot = 'Saved at once. Undo it on Activity.' }: {
  value: Priority
  of: string // what it's the priority of, for a screen reader: "task 1.2"
  save: (p: Priority) => Promise<void>
  foot?: string
}) {
  const [picked, setPicked] = useState<Priority>()
  const [error, setError] = useState('')
  const turn = useRef(0)
  const [queue] = useState(inOrder) // two quick picks are saved in turn, so that the last one stays
  const shown = picked ?? value
  async function pick(p: Priority) {
    if (p === shown) return
    const mine = ++turn.current
    setPicked(p)
    setError('')
    try {
      await queue(() => save(p))
    } catch (err) {
      if (turn.current === mine) setError(`Not changed: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    if (turn.current === mine) setPicked(undefined) // a later pick is still being saved otherwise
  }
  return (
    <>
      <PriorityMenu
        trigger={
          <Button variant="bare" className={`priority p-${shown}`} title={priorityLabel(shown)} aria-label={`Priority of ${of}: ${priorityLabel(shown)}`}>
            <Level p={shown} />
            <Caret />
          </Button>
        }
        label={`Priority of ${of}`}
        value={shown}
        foot={foot}
        pick={pick}
      />
      {error && (
        <span role="alert" className="error priority-error">
          {error}
        </span>
      )}
    </>
  )
}
