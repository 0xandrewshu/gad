// The words and colours of the states that requests and blockers share. Yellow is the
// user's turn (open and ready), blue an agent's, green done. No React here, so that Node's test runner can run it.
import { when } from './time.ts'

/** A stored state, as a turn: its name is the class that colours it (main.css, .st-*). */
export type StateTurn = 'later' | 'you' | 'ready' | 'review' | 'filed' | 'done' | 'dropped'

export const TURN = { not_ready: 'later', open: 'you', ready: 'ready', review: 'review', done: 'done', dropped: 'dropped' } as const

export const LABEL: Record<StateTurn, string> = {
  later: 'Not ready',
  you: 'Ready for you',
  ready: 'Needs review',
  review: 'With an agent',
  filed: 'Reviewing',
  done: 'Done',
  dropped: 'Dropped',
}

/** What a status line's icon stands for: a state, or what else a line can say (components/icons.tsx has the icons). */
export type Mark = StateTurn | 'agent' | 'closed' | 'undone' | 'unsaved'

/** "Ready for you · agent failed". */
export const words = (turn: StateTurn, more = '') => LABEL[turn] + (more && ` · ${more}`)

/** "Done, at 1:10 PM · concern": words, with when it was closed. */
export const closedWords = (turn: StateTurn, at: string, more = '') => LABEL[turn] + (at && `, at ${when(at)}`) + (more && ` · ${more}`)

/** How long one that was just closed stands out in a list. */
export const FRESH_MS = 5 * 60 * 1000

export const justClosed = (at: string, now = Date.now()) => !!at && now - Date.parse(at) < FRESH_MS

/** For a sort: the one closed last comes first, and one with no time last. */
export const lastClosedFirst = (a: string, b: string) => (Date.parse(b) || 0) - (Date.parse(a) || 0)
