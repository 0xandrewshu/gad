// Times as the page shows them. No React here, so that Node's test runner can run it (time.test.js).

/** "1:10 PM", with the day when it isn't today. Empty for a time that isn't known. */
export function when(at: string, now = new Date()): string {
  if (!at) return ''
  const d = new Date(at)
  const time = d.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' }).replace(/\s/g, ' ')
  if (d.toDateString() === now.toDateString()) return time
  const year = d.getFullYear() === now.getFullYear() ? undefined : 'numeric'
  return `${d.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year })}, ${time}`
}

/** A moment with its date, also today: "Dec 11 at 3:02 PM". */
export function dated(at: string, now = new Date()): string {
  if (!at) return ''
  const d = new Date(at)
  const time = d.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' }).replace(/\s/g, ' ')
  const year = d.getFullYear() === now.getFullYear() ? undefined : 'numeric'
  return `${d.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year })} at ${time}`
}

/** A moment as ISO 8601 in local time, to the minute: "2026-12-07 21:58". */
export function isoMinute(at: string): string {
  const d = new Date(at)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`
}

/** Seconds as a clock: "0:28", "12:05". */
export const clock = (seconds: number) => `${Math.floor(seconds / 60)}:${String(Math.floor(seconds % 60)).padStart(2, '0')}`

export const took = (from: string, to: string) => clock(Math.max(0, (Date.parse(to) - Date.parse(from)) / 1000))

/** How many steps freshness has. The first is the last 15 minutes, and each step after it doubles: 30 minutes, an hour,
 * 2 hours and so on, the last ending at 7680 minutes (about 5 days). */
export const FRESH_STEPS = 10

/** How recently something changed, on a log scale, for the colour that marks it: step 1 within 15 minutes, step 2
 * within 30, step 3 within 60, doubling to step FRESH_STEPS. Undefined once it's older, or when the time isn't known.
 * A time ahead of now (a clock that's off) counts as just now. */
export function freshness(at: string, now = Date.now()): number | undefined {
  const minutes = (now - Date.parse(at)) / 60_000
  if (Number.isNaN(minutes)) return undefined
  const step = minutes < 15 ? 1 : Math.floor(Math.log2(minutes / 15)) + 2
  return step > FRESH_STEPS ? undefined : step
}
