import { useEffect, useState } from 'react'
import { get, useGet } from './api'
import { filterLines, parseLines, type LogFilters, type LogLine } from './logsData'
import { Stale } from './Stale'
import { when } from './time'
import { TopBar } from './TopBar'

/** What GET /api/server says about this gad serve. config is what `gad config show --json` prints. */
type Server = {
  version: string
  pid: number
  exe: string
  log_file: string
  started_at: string
  database: string
  shared_db: string
  config: {
    settings: Record<string, { value: unknown; source: string }>
    runtime: {
      mode: string
      exe: string
      built_in: string
      delegated_from: string
      global_dir: string
      global_file: string
      repo_root: string
      repo_file: string
      repo_trusted: boolean
      log_dir: string
    }
  } | null
}

type Tab = 'status' | 'logs'
const tabOf = (search: string): Tab => (new URLSearchParams(search).get('tab') === 'logs' ? 'logs' : 'status')

/** The binary that's serving, the database it serves, and the config in effect (`gad config show`), and its log. */
export function ServerPage() {
  const { data, error } = useGet<Server>('/api/server')
  const [tab, setTab] = useState(() => tabOf(location.search))
  const link = (t: Tab, label: string) => (
    <a
      href={t === 'logs' ? '?tab=logs' : '/server'}
      aria-current={tab === t ? 'page' : undefined}
      onClick={(e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return // a new tab or window, as the browser does
        e.preventDefault()
        setTab(t)
        history.replaceState(null, '', t === 'logs' ? '?tab=logs' : '/server')
      }}
    >
      {label}
    </a>
  )
  return (
    <>
      <TopBar at="server" />
      <main className="page">
        <h1>Server</h1>
        <nav className="tabs" aria-label="Server">
          {link('status', 'Status')}
          {link('logs', 'Logs')}
        </nav>
        {!data ? (
          error ? (
            <p role="alert">Can't load the server's status: {error}</p>
          ) : (
            <p>Loading…</p>
          )
        ) : tab === 'logs' ? (
          <Logs s={data} />
        ) : (
          <ServerView s={data} />
        )}
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

const EVERY = 3000

/** The log's last lines, newest first, loaded again every few seconds while the page is in view. */
function useLog(): { lines?: LogLine[]; error?: string } {
  const [state, setState] = useState<{ lines?: LogLine[]; error?: string }>({})
  useEffect(() => {
    const abort = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      clearTimeout(timer)
      if (!document.hidden) {
        try {
          const { lines } = await get<{ lines: string[] }>(`/api/server/logs?n=${LINES}`, abort.signal)
          setState({ lines: parseLines(lines) })
        } catch (e) {
          if (abort.signal.aborted) return
          setState((s) => ({ ...s, error: e instanceof Error ? e.message : String(e) }))
        }
      }
      if (!abort.signal.aborted) timer = setTimeout(look, EVERY)
    }
    look()
    document.addEventListener('visibilitychange', look)
    return () => {
      abort.abort()
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', look)
    }
  }, [])
  return state
}

const LINES = 500
const SOURCES: [LogFilters['source'], string][] = [
  ['', 'All sources'],
  ['api', 'API: gad serve'],
  ['ui', "UI: dev mode's page server"],
  ['cli', 'CLI: other gad commands'],
]
const LEVELS: [LogFilters['level'], string][] = [
  ['DEBUG', 'All levels'],
  ['INFO', 'Info and up'],
  ['WARN', 'Warnings and errors'],
]

function Logs({ s }: { s: Server }) {
  const { lines, error } = useLog()
  const [f, setF] = useState<LogFilters>({ q: '', level: 'INFO', source: '', mine: false })
  const change = (to: Partial<LogFilters>) => setF({ ...f, ...to })
  const shown = lines ? filterLines(lines, f, s.pid) : []
  return (
    <>
      <div className="filters">
        <input type="search" placeholder="Find" aria-label="Find in the log" value={f.q} onChange={(e) => change({ q: e.target.value })} />
        <select aria-label="Level" value={f.level} onChange={(e) => change({ level: e.target.value as LogFilters['level'] })}>
          {LEVELS.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </select>
        <select aria-label="Source" value={f.source} onChange={(e) => change({ source: e.target.value as LogFilters['source'] })}>
          {SOURCES.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </select>
        <label>
          <input type="checkbox" checked={f.mine} onChange={(e) => change({ mine: e.target.checked })} /> Only this server (process {s.pid})
        </label>
      </div>
      <p className="soft intro">
        The last {LINES} lines of <code>{s.log_file || 'no log'}</code>, newest first. gad commands run in this checkout write here too.
      </p>
      {error && (
        <p role="alert">
          Can't load the log{lines ? ' again' : ''}: {error}
        </p>
      )}
      {!lines ? (
        !error && <p>Loading…</p>
      ) : shown.length === 0 ? (
        <p>{lines.length === 0 ? 'The log is empty.' : 'Nothing matches.'}</p>
      ) : (
        <div className="scroll">
          <table className="log">
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Source</th>
                <th scope="col">Level</th>
                <th scope="col">Message</th>
                <th scope="col">Details</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((l) => (
                <tr key={l.key} className={l.level === 'ERROR' ? 'error' : l.level === 'WARN' ? 'warn' : undefined}>
                  <td className="nowrap soft">
                    <time dateTime={l.time} title={l.time && new Date(l.time).toLocaleString()}>
                      {when(l.time)}
                    </time>
                  </td>
                  <td className="nowrap">{l.source ? (
                      l.source.toUpperCase()
                    ) : (
                      <span className="soft" title="Logged by a gad from before lines said where they came from">
                        –
                      </span>
                    )}</td>
                  <td className="nowrap">{l.level.toLowerCase()}</td>
                  <td>{l.msg}</td>
                  <td className="soft">
                    {l.pid !== undefined && l.pid !== s.pid && <span>pid={l.pid} </span>}
                    {l.details.map(([k, v]) => (
                      <span key={k}>
                        {k}={v}{' '}
                      </span>
                    ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}

const MODE: Record<string, string> = {
  local: 'Local: built in a checkout of gad',
  global: 'Global: installed',
  '': "Unknown: can't tell whether it was built in a checkout",
}

function ServerView({ s }: { s: Server }) {
  const r = s.config?.runtime
  const shared = s.shared_db && s.database === s.shared_db
  return (
    <>
      <h2>Binary</h2>
      <Fields
        rows={[
          ['Version', s.version],
          ['Path', s.exe],
          ['Mode', r && MODE[r.mode], 'text'],
          ['Built in', r?.built_in],
          ['Handed over by', r?.delegated_from],
          ['Process', String(s.pid), 'text'],
          ['Serving since', s.started_at && new Date(s.started_at).toLocaleString(), 'text'],
        ]}
      />
      <h2>Database</h2>
      <Fields
        rows={[
          ['Path', s.database],
          ['Shared', s.shared_db ? (shared ? 'Yes: the shared database every checkout uses' : `No: the shared one is ${s.shared_db}`) : undefined, 'text'],
        ]}
      />
      <h2>Config files</h2>
      {r ? (
        <Fields
          rows={[
            ['Global', r.global_file],
            ['Repo', r.repo_file && `${r.repo_file}${r.repo_trusted ? '' : ' (not trusted: only its db.path applies)'}`],
            ['Logs', r.log_dir],
          ]}
        />
      ) : (
        <p className="soft">No config was loaded.</p>
      )}
      {s.config && <Settings settings={s.config.settings} />}
      <p className="soft note">
        As the server loaded them when it started. <code>gad config show</code> prints the same in a terminal.
      </p>
    </>
  )
}

/** Label and value rows: paths and such as code, unless a row says 'text'. A row with no value says so. */
function Fields({ rows }: { rows: [string, string | undefined, 'text'?][] }) {
  return (
    <div className="scroll">
      <table className="fields">
        <tbody>
          {rows.map(([label, value, text]) => (
            <tr key={label}>
              <th scope="row">{label}</th>
              <td>{!value ? <span className="soft">none</span> : text ? value : <code>{value}</code>}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function Settings({ settings }: { settings: Record<string, { value: unknown; source: string }> }) {
  const keys = Object.keys(settings).sort()
  return (
    <>
      <h2>Settings</h2>
      <div className="scroll">
        <table className="fields">
          <thead>
            <tr>
              <th scope="col">Key</th>
              <th scope="col">Value</th>
              <th scope="col">From</th>
            </tr>
          </thead>
          <tbody>
            {keys.map((k) => {
              const { value, source } = settings[k]
              const shown = value === null || value === undefined || value === '' ? undefined : typeof value === 'string' ? value : JSON.stringify(value)
              return (
                <tr key={k} className={source === 'default' || source === 'unset' ? 'soft' : undefined}>
                  <th scope="row">
                    <code>{k}</code>
                  </th>
                  <td>{shown ? <code>{shown}</code> : <span className="soft">none</span>}</td>
                  <td>{source}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </>
  )
}
