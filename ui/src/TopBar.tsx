import { adminHref } from './adminData'
import { useGet } from './api'
import { blockerRows, proposalRows, type BlockersData } from './blockersData'
import { Tag } from './components/Tag'
import { yours, type Listed } from './requestsData'

/** gad's pages. The counts after Blockers and Requests are what waits on the user: plans' and requests' blockers, and requests. */
export function TopBar({ at }: { at: 'plans' | 'blockers' | 'requests' | 'admin' }) {
  const { data } = useGet<{ requests: Listed[] }>('/api/requests')
  const waiting = useGet<BlockersData>('/api/blockers').data
  const n = data ? yours(data.requests) : 0
  const blockers = waiting ? blockerRows(waiting).length + proposalRows(waiting.plans).length : 0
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
      <a href="/blockers" aria-current={at === 'blockers' ? 'page' : undefined}>
        Blockers{' '}
        {blockers > 0 && (
          <Tag tone="you" title={`${blockers} ${blockers === 1 ? 'blocker' : 'blockers'} waiting on you`}>
            {blockers}
          </Tag>
        )}
      </a>
      <a href={adminHref('activity')} aria-current={at === 'admin' ? 'page' : undefined}>
        Admin
      </a>
    </nav>
  )
}
