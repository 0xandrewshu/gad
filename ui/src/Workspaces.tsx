import { DataTable, type Column } from './components/DataTable'
import { machineHref } from './machinesData'
import type { Page } from './plan'
import { when } from './time'

const COLUMNS: Column<Page['workspaces'][number]>[] = [
  { key: 'machine', label: 'Machine', primary: true, cell: (w) => (w.machine ? <a href={machineHref(w.machine)}>{w.machine.name}</a> : <span title="Used before gad kept machines">{w.host}</span>) },
  { key: 'folder', label: 'Folder', cell: (w) => <code>{w.directory}</code> },
  { key: 'branch', label: 'Branch', cell: (w) => (w.branch ? <code>{w.branch}</code> : <span className="soft">detached</span>) },
  { key: 'used', label: 'Last used', cell: (w) => when(w.last_at), td: (w) => ({ className: 'nowrap', title: w.last_at }) },
]

/** Where agents worked on the plan, the latest first: each workspace's machine, folder and branch. */
export const Workspaces = ({ page }: { page: Page }) => <DataTable className="workspaces" of={['workspace', 'workspaces']} columns={COLUMNS} rows={page.workspaces} rowKey={(w) => w.slug} />
