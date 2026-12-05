import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { Activity } from './Activity'
import { ArtifactPage } from './ArtifactPage'
import { PlanPage } from './PlanPage'
import { Plans } from './Plans'
import { Requests } from './Requests'
import { Updated } from './Updated'

// Five pages, and the links between them load the page again, so there's no router.
const [, slug, artifact] = location.pathname.match(/^\/plans\/([^/]+)(?:\/([^/]+))?$/)?.map((s) => s && decodeURIComponent(s)) ?? []
const request = location.pathname.match(/^\/requests(?:\/([^/]+))?$/)
const page =
  slug && artifact ? (
    <ArtifactPage plan={slug} slug={artifact} />
  ) : slug ? (
    <PlanPage slug={slug} />
  ) : request ? (
    <Requests number={request[1]} />
  ) : location.pathname === '/activity' ? (
    <Activity />
  ) : (
    <Plans />
  )

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Updated />
    {page}
  </StrictMode>,
)
