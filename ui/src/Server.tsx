import { useEffect, useState, type ReactNode } from 'react'
import { FILTER, Input, Select } from './components/Field'
import { get, useGet } from './api'
import { DataTable, Table, type Column } from './components/DataTable'
import { Paged } from './components/Paged'
import { logsPath, type LogFilters, type LogLine, type LogPage } from './logsData'
import { SIZES } from './paging'
import { Stale } from './Stale'
import { when } from './time'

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

/** The binary that's serving, and the database it serves. */
export const Runtime = () => <WithServer>{(s) => <RuntimeView s={s} />}</WithServer>

/** The config files, and the config in effect (`gad config show`). */
export const Configs = () => <WithServer>{(s) => <ConfigsView s={s} />}</WithServer>

/** The server's log. */
export const Logs = () => <WithServer>{(s) => <LogView s={s} />}</WithServer>

function WithServer({ children }: { children: (s: Server) => ReactNode }) {
  const { data, error } = useGet<Server>('/api/server')
  if (!data) return error ? <p role="alert">Can't load the server's details: {error}</p> : <p>Loading…</p>
  return (
    <>
      {children(data)}
      <Stale error={error} />
    </>
  )
}

const EVERY = 3000

/** The page of the log at this address, loaded again every few seconds while the page is in view. What was there stays until
 * another address's has loaded. */
function useLog(path: string): { log?: LogPage; error?: string } {
  const [state, setState] = useState<{ log?: LogPage; error?: string }>({})
  useEffect(() => {
    const abort = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      clearTimeout(timer)
      if (!document.hidden) {
        try {
          setState({ log: await get<LogPage>(path, abort.signal) })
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
  }, [path])
  return state
}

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

function LogView({ s }: { s: Server }) {
  const [f, setF] = useState<LogFilters>({ q: '', level: 'INFO', source: '', mine: false })
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(SIZES[0])
  const { log, error } = useLog(logsPath(f, s.pid, page, size))
  const change = (to: Partial<LogFilters>) => {
    setF({ ...f, ...to })
    setPage(1)
  }
  return (
    <>
      <div className="filters">
        <Input className={FILTER} type="search" placeholder="Find" aria-label="Find in the log" value={f.q} onChange={(e) => change({ q: e.target.value })} />
        <Select className={FILTER} aria-label="Level" value={f.level} onChange={(e) => change({ level: e.target.value as LogFilters['level'] })}>
          {LEVELS.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </Select>
        <Select className={FILTER} aria-label="Source" value={f.source} onChange={(e) => change({ source: e.target.value as LogFilters['source'] })}>
          {SOURCES.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </Select>
        <label>
          <input type="checkbox" checked={f.mine} onChange={(e) => change({ mine: e.target.checked })} /> Only this server (process {s.pid})
        </label>
      </div>
      <p className="soft intro">
        {s.log_file ? <code>{s.log_file}</code> : 'No log'}, newest first. gad commands run in this checkout write here too.
      </p>
      {error && (
        <p role="alert">
          Can't load the log{log ? ' again' : ''}: {error}
        </p>
      )}
      {!log ? (
        !error && <p>Loading…</p>
      ) : log.total === 0 ? (
        <p>No lines match.</p>
      ) : (
        <Paged
          total={log.total}
          page={page}
          size={size}
          of={['line', 'lines']}
          change={(p, n) => {
            setPage(p)
            setSize(n)
          }}
        >
          <Table
            className="log"
            columns={logColumns(s.pid)}
            rows={log.lines}
            rowKey={(l) => String(l.n)}
            rowProps={(l) => ({ className: l.level === 'ERROR' ? 'error' : l.level === 'WARN' ? 'warn' : undefined })}
          />
        </Paged>
      )}
    </>
  )
}

/** The log's columns. A line from another process than this server, `pid`, says which. */
const logColumns = (pid: number): Column<LogLine>[] => [
  {
    key: 'time',
    label: 'Time',
    cell: (l) => (
      <time dateTime={l.time} title={l.time && new Date(l.time).toLocaleString()}>
        {when(l.time)}
      </time>
    ),
    td: () => ({ className: 'nowrap soft' }),
  },
  {
    key: 'source',
    label: 'Source',
    cell: (l) =>
      l.source ? (
        l.source.toUpperCase()
      ) : (
        <span className="soft" title="Logged by a gad from before lines said where they came from">
          –
        </span>
      ),
    td: () => ({ className: 'nowrap' }),
  },
  { key: 'level', label: 'Level', cell: (l) => l.level.toLowerCase(), td: () => ({ className: 'nowrap' }) },
  { key: 'message', label: 'Message', cell: (l) => l.msg },
  {
    key: 'details',
    label: 'Details',
    cell: (l) => (
      <>
        {l.pid !== undefined && l.pid !== pid && <span>pid={l.pid} </span>}
        {l.details.map(([k, v]) => (
          <span key={k}>
            {k}={v}{' '}
          </span>
        ))}
      </>
    ),
    td: () => ({ className: 'soft' }),
  },
]

const MODE: Record<string, string> = {
  local: 'Local: built in a checkout of gad',
  global: 'Global: installed',
  '': "Unknown: can't tell whether it was built in a checkout",
}

function RuntimeView({ s }: { s: Server }) {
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
    </>
  )
}

function ConfigsView({ s }: { s: Server }) {
  const r = s.config?.runtime
  return (
    <>
      <h2>Files</h2>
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
      {s.config && <Values settings={s.config.settings} />}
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

type Setting = { key: string; value: unknown; source: string }

const SETTING_COLUMNS: Column<Setting>[] = [
  { key: 'key', label: 'Key', header: true, cell: (s) => <code>{s.key}</code> },
  {
    key: 'value',
    label: 'Value',
    cell: ({ value }) =>
      value === null || value === undefined || value === '' ? (
        <span className="soft">none</span>
      ) : (
        <code>{typeof value === 'string' ? value : JSON.stringify(value)}</code>
      ),
  },
  { key: 'from', label: 'From', cell: (s) => s.source },
]

function Values({ settings }: { settings: Record<string, { value: unknown; source: string }> }) {
  const rows = Object.keys(settings)
    .sort()
    .map((key) => ({ key, ...settings[key] }))
  return (
    <>
      <h2>Values in effect</h2>
      <DataTable
        className="fields"
        of={['setting', 'settings']}
        columns={SETTING_COLUMNS}
        rows={rows}
        rowKey={(s) => s.key}
        rowProps={(s) => ({ className: s.source === 'default' || s.source === 'unset' ? 'soft' : undefined })}
      />
    </>
  )
}
