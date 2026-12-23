import { adminHref } from './adminData'
import { get, useGet } from './api'
import { useEffect, useState } from 'react'
import { summarize, type Listening } from './listening'
import { blockerRows, type BlockersData } from './blockersData'
import { Tag } from './components/Tag'
import { yours, type Listed } from './requestsData'

/** The Blockers page hands over what it loaded, to count its rows. The other pages only ask for the number. */
type Props = { at: 'plans' | 'requests' | 'admin' } | { at: 'blockers'; waiting: BlockersData | undefined }

/** Whether an agent session waits for what you send (gad inbox wait), asked every 10 seconds: a listener's sign isn't a change to a plan, so the page's version doesn't move with it. */
function ListeningChip() {
  const [seen, setSeen] = useState<Listening>()
  useEffect(() => {
    const abort = new AbortController()
    let asked = 0 // the number of the last question
    let shown = 0 // of the one whose answer is shown: an older one that comes late is passed over
    let gone = 0 // when that answer says nothing any more: its listeners have had to tell again by then
    const ask = () => {
      if (document.hidden) return
      const n = ++asked
      get<Listening>('/api/listeners', abort.signal).then(
        (l) => {
          if (n < shown) return
          shown = n
          gone = Date.now() + l.fresh_seconds * 1000
          setSeen(l)
        },
        () => {
          if (!abort.signal.aborted && n > shown && Date.now() > gone) setSeen(undefined)
        },
      )
    }
    ask()
    const timer = setInterval(ask, 10_000)
    return () => {
      abort.abort()
      clearInterval(timer)
    }
  }, [])
  if (!seen) return null
  const sum = summarize(seen)
  return (
    <span className={`listening ${sum.state}`} title={sum.title}>
      <span className="dot" />
      {sum.text}
    </span>
  )
}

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
          <Tag tone="you" className="m-0 ml-1 inline text-xs" title={`${n} waiting on you`}>
            {n}
          </Tag>
        )}
      </a>
      <a href="/blockers" aria-current={at === 'blockers' ? 'page' : undefined}>
        Blockers{' '}
        {blockers > 0 && (
          <Tag tone="you" className="m-0 ml-1 inline text-xs" title={`${blockers} ${blockers === 1 ? 'blocker' : 'blockers'} waiting on you`}>
            {blockers}
          </Tag>
        )}
      </a>
      <a href={adminHref('activity')} aria-current={at === 'admin' ? 'page' : undefined}>
        Admin
      </a>
      <ListeningChip />
    </nav>
  )
}
