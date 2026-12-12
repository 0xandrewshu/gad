/** How much something matters, highest first: the order every list sorts priorities in. */
export const PRIORITIES = ['highest', 'high', 'medium', 'low', 'lowest'] as const
export type Priority = (typeof PRIORITIES)[number]

/** What the page shows for one: "Highest". Nothing for what has no priority. */
export const priorityLabel = (p: Priority | '' | null) => (p ? p[0].toUpperCase() + p.slice(1) : '')

const rank = (p?: Priority | '' | null) => (p ? PRIORITIES.indexOf(p) : PRIORITIES.length)

/** Sorts the highest first, and what has no priority last. */
export const byPriority = (a?: Priority | '' | null, b?: Priority | '' | null) => rank(a) - rank(b)
