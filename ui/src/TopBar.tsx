import { adminHref } from './adminData'
import { useGet } from './api'
import { blockerRows, type BlockersData } from './blockersData'
import { Tag } from './components/Tag'
import { yours, type Listed } from './requestsData'

/** The Blockers page hands over what it loaded, to count its rows. The other pages only ask for the number. */
type Props = { at: 'plans' | 'requests' | 'admin' } | { at: 'blockers'; waiting: BlockersData | undefined }

/** gad's pages. The counts after Blockers and Requests are what waits on the user: plans' and requests' blockers, and requests. */
export function TopBar(props: Props) {
  const { at } = props
  const { data } = useGet<{ requests: Listed[] }>('/api/requests')
  const counted = useGet<{ count: number }>(props.at === 'blockers' ? null : '/api/blockers/count').data
  const n = data ? yours(data.requests) : 0
  const blockers = props.at !== 'blockers' ? (counted?.count ?? 0) : props.waiting ? blockerRows(props.waiting).length : 0
  return (
    <nav className="top" aria-label="gad">
      <b className="logo">gad</b>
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
