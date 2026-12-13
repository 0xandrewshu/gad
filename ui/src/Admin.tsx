import { Activity } from './Activity'
import { ADMIN_TABS, adminHref, type AdminTab } from './adminData'
import { Machines } from './Machines'
import { Configs, Logs, Runtime } from './Server'
import { TopBar } from './TopBar'

/** What's behind the plans: what changed in them, the machines that run gad, and the server's
 * binary, database, config and log. Each tab has its own address. */
export function Admin({ tab }: { tab: AdminTab }) {
  return (
    <>
      <TopBar at="admin" />
      <main className="page">
        <h1>Admin</h1>
        <nav className="tabs" aria-label="Admin">
          {ADMIN_TABS.map(([t, label]) => (
            <a key={t} href={adminHref(t)} aria-current={tab === t ? 'page' : undefined}>
              {label}
            </a>
          ))}
        </nav>
        {tab === 'activity' ? <Activity /> : tab === 'machines' ? <Machines /> : tab === 'runtime' ? <Runtime /> : tab === 'configs' ? <Configs /> : <Logs />}
      </main>
    </>
  )
}
