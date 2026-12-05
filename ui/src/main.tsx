import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { ArtifactPage } from './ArtifactPage'
import { PlanPage } from './PlanPage'
import { Plans } from './Plans'
import { Updated } from './Updated'

// Three pages, and the links between them load the page again, so there's no router.
const [, slug, artifact] = location.pathname.match(/^\/plans\/([^/]+)(?:\/([^/]+))?$/)?.map((s) => s && decodeURIComponent(s)) ?? []
const page = slug && artifact ? <ArtifactPage plan={slug} slug={artifact} /> : slug ? <PlanPage slug={slug} /> : <Plans />

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Updated />
    {page}
  </StrictMode>,
)
