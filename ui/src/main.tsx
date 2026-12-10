import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { Activity } from './Activity'
import { loadConfig } from './api'
import { ArtifactPage } from './ArtifactPage'
import { Inbox } from './Inbox'
import { Machines } from './Machines'
import { PlanPage } from './PlanPage'
import { Plans } from './Plans'
import { Requests } from './Requests'
import { RequestView } from './RequestView'
import { openRowsOnClick } from './rowClick'
import { ServerPage } from './Server'
import { Updated } from './Updated'

// Nine pages, and the links between them load the page again, so there's no router.
const [, slug, artifact] = location.pathname.match(/^\/plans\/([^/]+)(?:\/([^/]+))?$/)?.map((s) => s && decodeURIComponent(s)) ?? []
const request = location.pathname.match(/^\/requests(?:\/([^/]+)(\/blockers)?)?$/)
const page =
  slug && artifact ? (
    <ArtifactPage plan={slug} slug={artifact} />
  ) : slug ? (
    <PlanPage slug={slug} />
  ) : request && request[1] && request[1] !== 'new' ? (
    <RequestView number={decodeURIComponent(request[1])} tab={request[2] ? 'blockers' : 'request'} />
  ) : request ? (
    <Requests />
  ) : location.pathname === '/activity' ? (
    <Activity />
  ) : location.pathname === '/inbox' ? (
    <Inbox />
  ) : location.pathname === '/machines' ? (
    <Machines />
  ) : location.pathname === '/server' ? (
    <ServerPage />
  ) : (
    <Plans />
  )

await loadConfig()
openRowsOnClick()
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Updated />
    {page}
  </StrictMode>,
)
