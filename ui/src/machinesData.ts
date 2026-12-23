// The machines that run gad against this server: GET /api/machines, and how
// the pages name where something was done, the machine first ("on laptop, feat/search"). Kept apart from React so
// node's test runner can check it.

import { adminHref } from './adminData.ts'
import type { Machine } from './plan'

/** A machine as the Admin page's Machines tab shows it (PageMachine in go/api/machinesview.go). */
export type PageMachine = {
  id: string
  name: string
  slug: string
  host: string
  this_server: boolean
  joined_at: string | null
  last_seen_at: string | null
  revoked_at: string | null
  polled_at: string | null // when its client daemon last asked for work
  polling: boolean // it asked within the last minute
  workspaces: { slug: string; repo: string; directory: string; branch: string | null; last_used_at: string | null }[]
  in_progress: { plan: string; plan_title: string; task: string; title: string; started_at: string; branch: string | null }[]
}

/** A machine's link on the Admin page's Machines tab. */
export const machineHref = (m: Machine) => `${adminHref('machines')}#m-${encodeURIComponent(m.id)}`

/** Where something was done, the machine first: "on laptop, feat/search", or what of that is known. */
export function onMachine(machine: Machine | null | undefined, branch: string | null | undefined): string {
  if (machine) return branch ? `on ${machine.name}, ${branch}` : `on ${machine.name}`
  return branch ?? ''
}

/** The machines of some workspaces, once each, in the order first seen: "laptop and desktop". */
export function machineNames(ws: { machine: Machine | null }[]): string {
  const names = [...new Set(ws.map((w) => w.machine?.name).filter((n): n is string => !!n))]
  return names.length <= 1 ? (names[0] ?? '') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`
}

/** A machine's state, for its tag: the one this server runs on, joined, never joined (seen before machines had
 * tokens, or in a database no other machine uses), or revoked. */
export function machineState(m: Pick<PageMachine, 'revoked_at' | 'this_server' | 'joined_at'>): { text: string; tone: 'revoked' | 'server' | 'plain' } {
  if (m.revoked_at) return { text: 'Revoked', tone: 'revoked' }
  if (m.this_server) return { text: 'This server', tone: 'server' }
  return m.joined_at ? { text: 'Joined', tone: 'plain' } : { text: 'Not joined', tone: 'plain' }
}

/** A repo's short name, the last part of its address. */
export const repoName = (repo: string) => repo.split('/').filter(Boolean).pop() ?? repo
