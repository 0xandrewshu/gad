/** A line of gad's log (logx: one JSON object per line), as the Admin page's Logs tab shows it. */
export type LogLine = {
  key: number
  time: string // RFC 3339, or '' when the line isn't JSON
  level: string // DEBUG, INFO, WARN or ERROR; '' when the line isn't JSON
  msg: string
  pid?: number
  source: string // api (gad serve), ui (gad serve in dev mode, which runs the page's dev server) or cli (any other command); '' when the line doesn't say, as before gad logged it
  details: [string, string][] // the other attributes, in the order they were logged, without NOISE
}

/** Attributes every line has, or that only repeat what the Runtime tab already says. */
const NOISE = new Set(['time', 'level', 'msg', 'pid', 'source', 'exe', 'delegated_from', 'cwd', 'proto', 'host', 'remote_addr', 'user_agent', 'referer'])

/** Parses the lines GET /api/server/logs sends. A line that isn't a JSON object is kept as its message. */
export function parseLines(lines: string[]): LogLine[] {
  return lines.map((raw, key) => {
    let o: unknown
    try {
      o = JSON.parse(raw)
    } catch {
      // kept as text below
    }
    if (!o || typeof o !== 'object' || Array.isArray(o)) return { key, time: '', level: '', msg: raw, source: '', details: [] }
    const r = o as Record<string, unknown>
    const details: [string, string][] = []
    for (const [k, v] of Object.entries(r)) {
      if (NOISE.has(k) || v === '' || v === null || v === undefined) continue
      details.push([k, typeof v === 'string' ? v : JSON.stringify(v)])
    }
    return {
      key,
      time: typeof r.time === 'string' ? r.time : '',
      level: typeof r.level === 'string' ? r.level : '',
      msg: typeof r.msg === 'string' ? r.msg : '',
      pid: typeof r.pid === 'number' ? r.pid : undefined,
      source: typeof r.source === 'string' ? r.source : 'request_id' in r ? 'api' : '', // only the API logs requests
      details,
    }
  })
}

const RANK: Record<string, number> = { DEBUG: 0, INFO: 1, WARN: 2, ERROR: 3 }

export type LogFilters = { q: string; level: 'DEBUG' | 'INFO' | 'WARN'; source: '' | 'api' | 'cli' | 'ui'; mine: boolean }

/** The lines at or above the level, from the source if one is picked, from this server's process when mine, holding q in the message or a detail;
 * newest first. A line that isn't JSON always counts as shown, so nothing unexpected is hidden. */
export function filterLines(lines: LogLine[], f: LogFilters, pid: number): LogLine[] {
  const q = f.q.trim().toLowerCase()
  return lines
    .filter((l) => {
      if (!l.level) return true
      if ((RANK[l.level] ?? 1) < RANK[f.level]) return false
      if (f.source && l.source !== f.source) return false
      if (f.mine && l.pid !== pid) return false
      return !q || l.msg.toLowerCase().includes(q) || l.details.some(([k, v]) => `${k}=${v}`.toLowerCase().includes(q))
    })
    .reverse()
}
