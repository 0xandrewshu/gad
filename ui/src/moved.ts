import { ADMIN_TABS, adminHref } from './adminData.ts'

/** Where a page that has moved is now, with its filters and row, or undefined for an address that hasn't. Activity,
 * Machines and Server were pages before they were the Admin page's tabs, with the log at Server's ?tab=logs, and the
 * Blockers page was the Inbox, whose other tab, ?tab=tasks, is gone. /admin is its first tab. */
export function movedTo({ pathname, search, hash }: { pathname: string; search: string; hash: string }): string | undefined {
  if (pathname === '/admin') return adminHref(ADMIN_TABS[0][0])
  if (pathname === '/activity') return adminHref('activity') + search + hash
  if (pathname === '/machines') return adminHref('machines') + hash
  const tab = new URLSearchParams(search).get('tab')
  if (pathname === '/server') return adminHref(tab === 'logs' ? 'logs' : 'runtime')
  if (pathname === '/inbox') return '/blockers' + (tab === 'tasks' ? '' : search)
}
