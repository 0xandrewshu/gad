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

/** A moment as ISO 8601 in local time, to the minute: "2026-12-07 21:58". */
export function isoMinute(at: string): string {
  const d = new Date(at)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`
}

/** Seconds as a clock: "0:28", "12:05". */
export const clock = (seconds: number) => `${Math.floor(seconds / 60)}:${String(Math.floor(seconds % 60)).padStart(2, '0')}`

export const took = (from: string, to: string) => clock(Math.max(0, (Date.parse(to) - Date.parse(from)) / 1000))
