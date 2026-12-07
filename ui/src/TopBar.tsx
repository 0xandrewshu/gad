import { useGet } from './api'
import { blockerRows, type InboxPlan } from './inboxData'
import { yours, type Listed } from './requestsData'

/** gad's pages. The counts after Inbox and Requests are what waits on the user: its blockers, and its requests. */
export function TopBar({ at }: { at: 'plans' | 'inbox' | 'requests' | 'activity' | 'server' }) {
  const { data } = useGet<{ requests: Listed[] }>('/api/requests')
  const inbox = useGet<{ plans: InboxPlan[] }>('/api/inbox').data
  const n = data ? yours(data.requests) : 0
  const blockers = inbox ? blockerRows(inbox.plans).length : 0
  return (
    <nav className="top" aria-label="gad">
      <b>gad</b>
      <a href="/" aria-current={at === 'plans' ? 'page' : undefined}>
        Plans
      </a>
      <a href="/requests" aria-current={at === 'requests' ? 'page' : undefined}>
        Requests{' '}
        {n > 0 && (
          <span className="tag" title={`${n} waiting on you`}>
            {n}
          </span>
        )}
      </a>
      <a href="/inbox" aria-current={at === 'inbox' ? 'page' : undefined}>
        Inbox{' '}
        {blockers > 0 && (
          <span className="tag" title={`${blockers} ${blockers === 1 ? 'blocker' : 'blockers'} waiting on you`}>
            {blockers}
          </span>
        )}
      </a>
      <a href="/activity" aria-current={at === 'activity' ? 'page' : undefined}>
        Activity
      </a>
      <a href="/server" aria-current={at === 'server' ? 'page' : undefined}>
        Server
      </a>
    </nav>
  )
}
