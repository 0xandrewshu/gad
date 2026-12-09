// The words, colours and marks of the states that requests and blockers share. Yellow is the
// user's turn (open and ready), blue an agent's, green done. No React here, so that Node's test runner can run it.

/** A stored state, as a turn: its name is the class that colours it (main.css, .st-*). */
export type StateTurn = 'later' | 'you' | 'ready' | 'review' | 'done' | 'dropped'

export const TURN = { not_ready: 'later', open: 'you', ready: 'ready', review: 'review', done: 'done', dropped: 'dropped' } as const

export const LABEL: Record<StateTurn, string> = {
  later: 'Not ready',
  you: 'Ready for you',
  ready: 'Needs review',
  review: 'In review',
  done: 'Done',
  dropped: 'Dropped',
}

export const MARK: Record<StateTurn | 'agent' | 'closed', string> = {
  later: '⏳',
  you: '🚨',
  ready: '📨',
  review: '⌛',
  done: '✅',
  dropped: '✖️',
  agent: '⏩',
  closed: '🔒',
}

/** "Ready for you · agent failed". */
export const words = (turn: StateTurn, more = '') => LABEL[turn] + (more && ` · ${more}`)
