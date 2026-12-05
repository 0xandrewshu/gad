import { useGet } from './api'
import { yours, type Listed } from './requestsData'

/** gad's pages. The count after Requests is what waits on the user. */
export function TopBar({ at }: { at: 'plans' | 'requests' | 'activity' }) {
  const { data } = useGet<{ requests: Listed[] }>('/api/requests')
  const n = data ? yours(data.requests) : 0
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
      <a href="/activity" aria-current={at === 'activity' ? 'page' : undefined}>
        Activity
      </a>
    </nav>
  )
}
