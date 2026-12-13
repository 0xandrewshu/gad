import { Ban, Bot, ChevronDown, ChevronRight, Circle, CircleAlert, CircleCheck, CirclePause, CircleX, Clock, Hourglass, LoaderCircle, Lock, Send, SkipForward, TriangleAlert, Undo2, type LucideIcon } from 'lucide-react'
import type { State } from '../needs'
import type { Mark } from '../states'

// Which Lucide icon stands for what, for the ones that several pages show. Every icon is one of Lucide's, as wide as
// its text (.lucide in main.css), and hidden from screen readers, so there are words beside it or on its button.

const MARKS: Record<Mark, LucideIcon> = {
  later: Clock,
  you: CircleAlert,
  ready: Send,
  review: Hourglass,
  filed: Hourglass,
  done: CircleCheck,
  dropped: CircleX,
  agent: Bot,
  closed: Lock,
  undone: Undo2,
  unsaved: TriangleAlert,
}

/** Where a request or a blocker stands, in the colour of its words (.st-*). */
export function MarkIcon({ mark }: { mark: Mark }) {
  const Icon = MARKS[mark]
  return <Icon />
}

const STATES: Record<State, LucideIcon> = {
  completed: CircleCheck,
  skipped: SkipForward,
  in_progress: LoaderCircle,
  you: CircleAlert,
  back: Hourglass,
  filed: Hourglass,
  ready: Circle,
  blocked: Ban,
  paused: CirclePause,
}

/** Where a task stands, in a colour of its own: its words have none. */
export function TaskIcon({ state }: { state: State }) {
  const Icon = STATES[state]
  return <Icon className={`task-${state}`} />
}

/** After a button's words: it opens a menu. */
export const Caret = () => <ChevronDown className="caret" />

/** Before a heading that folds. */
export const Fold = ({ open }: { open: boolean }) => (open ? <ChevronDown /> : <ChevronRight />)
