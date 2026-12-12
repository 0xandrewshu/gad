import { useGet } from './api'
import { Tag } from './components/Tag'
import { blockerRows, proposalRows, type InboxData } from './inboxData'
import { yours, type Listed } from './requestsData'

/** gad's pages. The counts after Inbox and Requests are what waits on the user: plans' and requests' blockers, and requests. */
export function TopBar({ at }: { at: 'plans' | 'inbox' | 'requests' | 'activity' | 'machines' | 'server' }) {
  const { data } = useGet<{ requests: Listed[] }>('/api/requests')
  const inbox = useGet<InboxData>('/api/inbox').data
  const n = data ? yours(data.requests) : 0
  const blockers = inbox ? blockerRows(inbox).length + proposalRows(inbox.plans).length : 0
  return (
    <nav className="top" aria-label="gad">
      <b>gad</b>
      <a href="/" aria-current={at === 'plans' ? 'page' : undefined}>
        Plans
      </a>
      <a href="/requests" aria-current={at === 'requests' ? 'page' : undefined}>
        Requests{' '}
        {n > 0 && (
          <Tag tone="you" title={`${n} waiting on you`}>
            {n}
          </Tag>
        )}
      </a>
      <a href="/inbox" aria-current={at === 'inbox' ? 'page' : undefined}>
        Inbox{' '}
        {blockers > 0 && (
          <Tag tone="you" title={`${blockers} ${blockers === 1 ? 'blocker' : 'blockers'} waiting on you`}>
            {blockers}
          </Tag>
        )}
      </a>
      <a href="/activity" aria-current={at === 'activity' ? 'page' : undefined}>
        Activity
      </a>
      <a href="/machines" aria-current={at === 'machines' ? 'page' : undefined}>
        Machines
      </a>
      <a href="/server" aria-current={at === 'server' ? 'page' : undefined}>
        Server
      </a>
    </nav>
  )
}
