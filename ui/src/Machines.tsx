import { useEffect } from 'react'
import { get, useGet } from './api'
import { machineState, repoName, type PageMachine } from './machinesData'
import { Stale } from './Stale'
import { when } from './time'
import { TopBar } from './TopBar'

/** The machines that run gad against this server, and what agents on each work on: one row a machine, as the approved mockup has it. */
export function Machines() {
  const { data, error, set } = useGet<{ machines: PageMachine[] }>('/api/machines')
  // A daemon's poll isn't a change of what gad keeps, so the page's check of its version never finds it: ask for the
  // machines again, as often as a daemon polls, so that "Polling" ends when the last daemon stops.
  useEffect(() => {
    const every = setInterval(() => {
      if (document.hidden) return
      get<{ machines: PageMachine[] }>('/api/machines')
        .then((now) => set(now, 'part'))
        .catch(() => {})
    }, 15000)
    return () => clearInterval(every)
  }, [set])
  return (
    <>
      <TopBar at="machines" />
      <main className="page">
        <h1>Machines</h1>
        <p className="soft">
          The computers that run gad against this server, and what agents on each are working on. Rename one with <code>gad machines update</code>; add one with{' '}
          <code>gad machines invite</code> here and <code>gad machines join</code> there.
        </p>
        {!data ? (
          error ? (
            <p role="alert">Can't load the machines: {error}</p>
          ) : (
            <p>Loading…</p>
          )
        ) : data.machines.length === 0 ? (
          <p>No machines yet: one is added when gad first saves on it.</p>
        ) : (
          <MachineTable machines={data.machines} />
        )}
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

function MachineTable({ machines }: { machines: PageMachine[] }) {
  return (
    <div className="scroll">
      <table className="machines">
        <thead>
          <tr>
            <th scope="col">Machine</th>
            <th scope="col">Last seen</th>
            <th scope="col">Workspaces</th>
            <th scope="col">In progress</th>
            <th scope="col">Daemon</th>
            <th scope="col">State</th>
          </tr>
        </thead>
        <tbody>
          {machines.map((m) => {
            const state = machineState(m)
            return (
              <tr key={m.id} id={`m-${m.id}`}>
                <td>
                  <b>{m.name}</b>
                  <small className="sub">{m.host}</small>
                </td>
                <td className="nowrap" title={m.last_seen_at ?? undefined}>
                  {m.last_seen_at ? when(m.last_seen_at) : <span className="soft">Never</span>}
                </td>
                <td>
                  {m.workspaces.length === 0 ? (
                    <span className="soft">None</span>
                  ) : (
                    m.workspaces.map((w) => (
                      <div key={w.slug} title={w.directory}>
                        {repoName(w.repo)} <code>{w.branch ?? 'detached'}</code>
                      </div>
                    ))
                  )}
                </td>
                <td>
                  {m.in_progress.length === 0 ? (
                    <span className="soft">Nothing</span>
                  ) : (
                    m.in_progress.map((t) => (
                      <div key={t.plan + ':' + t.task}>
                        <a href={`/plans/${encodeURIComponent(t.plan)}#task_${encodeURIComponent(t.task)}`}>{t.task}</a> {t.title}
                        <small className="sub">
                          {t.plan_title}
                          {t.started_at && `, started ${when(t.started_at)}`}
                        </small>
                      </div>
                    ))
                  )}
                </td>
                <td className="nowrap">
                  {m.polled_at ? (
                    <>
                      {m.polling ? <span className="polling">Polling</span> : 'Not polling'}
                      <small className="sub" title={m.polled_at}>
                        last {when(m.polled_at)}
                      </small>
                    </>
                  ) : (
                    <span className="soft">—</span>
                  )}
                </td>
                <td>
                  <span className={`tag-state ${state.cls}`} title={m.revoked_at ? `Revoked ${m.revoked_at}: its token no longer works, and its history stays.` : undefined}>
                    {state.text}
                  </span>
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
