import { Menu } from '@base-ui/react/menu'
import { Archive, ArchiveRestore, ArchiveX, Pause, Pencil, Play } from 'lucide-react'
import { useState, type RefObject } from 'react'
import { send, setPlanStatus } from './api'
import { MenuOption } from './components/MenuOption'
import { saveNow, type Live } from './live'
import { workOf } from './needs'
import { isClosed, isDone, isPaused, type Page } from './plan'
import { asking, drafted, dropCall, failed, requestPath, type Listed, type Request, type RequestPage } from './requestsData'

/** What the page knows of the plan's requests: the one that's closing or reopening the plan, if any, once the list has
 * loaded (known), and how to show a request that was just made or changed. */
/** The plan's request to close or reopen it, and its unfinished review request (for the Review section); known once the
 * requests are loaded; changed shows one the page just made or changed. */
export type Turning = { request?: Listed; review?: Listed; known: boolean; changed: (r: Request) => void }

/** The plan's status, and the menu that changes it, hanging from anchor. Pausing and resuming are done at once. Archiving and
 * reopening ask an agent, which checks the plan first, and until it has, the menu takes the request back. */
export function StatusControl({ live, turning: { request, known, changed }, anchor }: { live: Live; turning: Turning; anchor: RefObject<HTMLElement | null> }) {
  const { page } = live
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [paused, closed] = [isPaused(page), isClosed(page)]
  async function act(failure: string, change: () => Promise<unknown>) {
    setBusy(true)
    setError('')
    try {
      await change()
    } catch (err) {
      setError(`${failure}: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setBusy(false)
  }
  const pause = () => act(paused ? 'Not resumed' : 'Not paused', () => saveNow(live, () => setPlanStatus(page.slug, paused ? 'active' : 'paused')))
  const ask = (kind: 'close' | 'reopen') =>
    act(kind === 'close' ? 'Not archived' : 'Not reopened', async () => changed((await send<{ request: Request }>('/api/requests', { kind, plans: [page.slug] })).request))
  const takeBack = (r: Request) =>
    act('Not cancelled', async () => changed((await send<RequestPage>(`/api/requests/${encodeURIComponent(r.slug)}/${dropCall(r)}`, { updated_at: r.updated_at })).request))
  const [cls, text] = statusOf(page)
  return (
    <>
      <Menu.Root>
        <Menu.Trigger className={`card-value ${cls}`} title={closed ? 'Reopen the plan' : 'Pause or archive the plan'} aria-label={`Status of this plan: ${text}`}>
          <span>{text}</span>
          <Pencil />
        </Menu.Trigger>
        <Menu.Portal>
          <Menu.Positioner className="menu-at" align="end" anchor={anchor}>
            <Menu.Popup className="menu solid status-menu" aria-label="Change the plan’s status">
              {!closed && (
                <MenuOption
                  icon={paused ? Play : Pause}
                  label={paused ? 'Resume plan' : 'Pause plan'}
                  hint={paused ? 'Return to active plans' : 'Remove from active plans, without closing it'}
                  disabled={busy}
                  onClick={pause}
                />
              )}
              {request ? (
                <MenuOption
                  icon={ArchiveX}
                  label={closed ? 'Cancel reopening' : 'Cancel archiving'}
                  hint={request.plans.length > 1 ? `Take request ${request.slug} back, for all ${request.plans.length} of its plans` : 'Take the request back, and leave the plan as it is'}
                  disabled={busy}
                  onClick={() => takeBack(request)}
                />
              ) : closed ? (
                <MenuOption icon={ArchiveRestore} label="Reopen plan" hint="Ask an agent to check it, then make it active again" disabled={busy || !known} onClick={() => ask('reopen')} />
              ) : (
                <MenuOption icon={Archive} label="Archive plan" hint="Ask an agent to check it, then close it" disabled={busy || !known} onClick={() => ask('close')} />
              )}
            </Menu.Popup>
          </Menu.Positioner>
        </Menu.Portal>
      </Menu.Root>
      {error && (
        <span role="alert" className="card-error">
          {error}
        </span>
      )}
    </>
  )
}

/** The status's colour and words. One whose tasks are all done stays open until it's closed. */
function statusOf(page: Page): [string, string] {
  if (page.status === 'completed') return ['is-done', 'Completed']
  if (page.status === 'archived') return ['', 'Archived']
  if (page.status === 'paused') return ['', 'Paused']
  const tasks = workOf(page)
  return tasks.length > 0 && tasks.every(isDone) ? ['is-you', 'Finished, not closed'] : ['is-run', 'Active']
}

/** What the agent does about a request to close or reopen the plan, or what it waits for. */
export function TurningNote({ page, request: r }: { page: Page; request: Listed }) {
  const closed = isClosed(page)
  const link = <a href={requestPath(r.slug)}>request {r.slug}</a>
  return (
    <p className="standing" role="status">
      <strong>{closed ? 'Reopening.' : 'Archiving.'}</strong>{' '}
      {failed(r) ? (
        <>The agent couldn’t check the plan. Try again in {link}.</>
      ) : asking(r) || drafted(r) || r.status === 'open' ? (
        <>It waits on you: see {link}.</>
      ) : closed ? (
        <>An agent checks the plan first, then makes it active again. Follow it in {link}.</>
      ) : (
        <>An agent checks the plan first and writes up what’s unfinished. Then it closes the plan, and keeps its open tasks. Follow it in {link}.</>
      )}
    </p>
  )
}
