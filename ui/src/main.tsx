import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { Admin } from './Admin'
import { adminTab } from './adminData'
import { loadConfig } from './api'
import { ArtifactPage } from './ArtifactPage'
import { BlockersPage } from './BlockersPage'
import { movedTo } from './moved'
import { PlanPage } from './PlanPage'
import { Plans } from './Plans'
import { Requests } from './Requests'
import { RequestView } from './RequestView'
import { openRowsOnClick } from './rowClick'
import { Updated } from './Updated'

// A link from before a page moved opens it where it is now.
const moved = movedTo(location)
if (moved) history.replaceState(null, '', moved)

// Seven pages, and the links between them load the page again, so there's no router.
const [, slug, artifact] = location.pathname.match(/^\/plans\/([^/]+)(?:\/([^/]+))?$/)?.map((s) => s && decodeURIComponent(s)) ?? []
const request = location.pathname.match(/^\/requests(?:\/([^/]+)(\/blockers)?)?$/)
const tab = adminTab(location.pathname)
const page =
  slug && artifact ? (
    <ArtifactPage plan={slug} slug={artifact} />
  ) : slug ? (
    <PlanPage slug={slug} />
  ) : request && request[1] && request[1] !== 'new' ? (
    <RequestView number={decodeURIComponent(request[1])} tab={request[2] ? 'blockers' : 'request'} />
  ) : request ? (
    <Requests />
  ) : location.pathname === '/blockers' ? (
    <BlockersPage />
  ) : tab ? (
    <Admin tab={tab} />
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
