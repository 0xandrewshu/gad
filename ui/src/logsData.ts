/** A line of gad's log, as GET /api/server/logs sends it (LogLine in go/api/logs.go). */
export type LogLine = {
  n: number // its number in the file
  time: string // RFC 3339, or '' when the line isn't JSON
  level: string // DEBUG, INFO, WARN or ERROR; '' when the line isn't JSON
  msg: string
  pid?: number
  source: string // api (gad serve), ui (gad serve in dev mode, which runs the page's dev server) or cli (any other command); '' when the line doesn't say, as before gad logged it
  details: [string, string][] // the other attributes, in the order they were logged
}

/** A page of the lines that match, newest first, and how many do in all. */
export type LogPage = { lines: LogLine[]; total: number }

export type LogFilters = { q: string; level: 'DEBUG' | 'INFO' | 'WARN'; source: '' | 'api' | 'cli' | 'ui'; mine: boolean }

/** GET /api/server/logs's address for a page of the lines that the filters let through. `pid` is this server's process. */
export function logsPath(f: LogFilters, pid: number, page: number, size: number): string {
  const q = new URLSearchParams()
  if (f.q.trim()) q.set('q', f.q.trim())
  q.set('level', f.level)
  if (f.source) q.set('source', f.source)
  if (f.mine) q.set('pid', String(pid))
  q.set('page', String(page))
  q.set('size', String(size))
  return `/api/server/logs?${q}`
}
