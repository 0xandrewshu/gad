// The Admin page's tabs and their addresses, kept apart from React so node's test runner can check them.

export const ADMIN_TABS = [
  ['activity', 'Activity'],
  ['machines', 'Machines'],
  ['runtime', 'Runtime'],
  ['configs', 'Configs'],
  ['logs', 'Logs'],
] as const

export type AdminTab = (typeof ADMIN_TABS)[number][0]

export const adminHref = (t: AdminTab) => `/admin/${t}`

/** The tab an address shows, or undefined when it isn't the Admin page's. */
export const adminTab = (pathname: string): AdminTab | undefined => ADMIN_TABS.find(([t]) => adminHref(t) === pathname)?.[0]
