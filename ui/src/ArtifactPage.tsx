import { useEffect, type ReactNode } from 'react'
import { apiURL, useGet } from './api'
import { Html } from './Html'
import { Stale } from './Stale'
import { TopBar } from './TopBar'

// GET /api/plans/{slug}/artifacts/{artifact}: artifactPage in go/api/files.go. The two *html fields are
// safe to insert, as a plan's are.
type Artifact = {
  plan_slug: string
  plan_status: string
  label: string
  title: string
  title_html: string
  path: string
  tasks: string[]
  view: 'markdown' | 'text' | 'page' | 'image' | 'url' | 'missing' | 'none'
  version: string
  html: string
  text: string
  why: string
  branch: string
  worktree: string
}

/** One file of a plan, read from the checkout gad serve runs in. */
export function ArtifactPage({ plan, slug }: { plan: string; slug: string }) {
  const address = `/api/plans/${encodeURIComponent(plan)}/artifacts/${encodeURIComponent(slug)}`
  const { data: a, error } = useGet<Artifact>(address)
  useEffect(() => {
    if (a) document.title = `${a.label}: ${a.title} · gad`
  }, [a])
  const planPage = `/plans/${encodeURIComponent(plan)}`
  return (
    <>
      <TopBar at="plans" />
      <main className="page">
        <p className="crumb">
          <a href="/">Plans</a> / <a href={planPage}>{plan}</a> / {a?.label ?? slug}
        </p>
        {a ? (
          <>
            <header className="file-head">
              <Html as="h1" html={a.title_html} />
              <p className="soft">{a.view === 'url' ? a.path : <code>{a.path}</code>}</p>
              <p className="soft">{a.tasks.length ? <>For {links(a.tasks, planPage)}</> : 'For the whole plan'}</p>
            </header>
            <Contents a={a} raw={apiURL(`${address}/raw?v=${a.version}`)} />
            <Stale error={error} />
          </>
        ) : (
          <p role={error && 'alert'}>{error ? `Can't load this file: ${error}` : 'Loading…'}</p>
        )}
      </main>
    </>
  )
}

const links = (tasks: string[], planPage: string): ReactNode[] =>
  tasks.map((t, i) => (
    <span key={t}>
      {i > 0 && ', '}
      <a href={`${planPage}#task_${t}`}>{t}</a>
    </span>
  ))

function Contents({ a, raw }: { a: Artifact; raw: string }) {
  switch (a.view) {
    case 'markdown':
      return <Html html={a.html} />
    case 'text':
      return <pre>{a.text}</pre>
    case 'image':
      return <img src={raw} alt={a.title} />
    case 'page':
      return (
        <>
          {/* Never allow-same-origin: its scripts could then read gad's API. */}
          <iframe className="file-frame" sandbox="allow-scripts" title={a.title} src={raw} />
          <p className="soft">It can't load anything from the internet here. If something is missing, open the file itself in a browser.</p>
        </>
      )
    case 'url':
      return (
        <p>
          <a className="away" href={a.path} target="_blank" rel="noopener noreferrer">
            Open the page
          </a>
        </p>
      )
    case 'missing':
      return (
        <div className="file-note">
          <p>
            <strong>gad has no text of this file, and it isn't in this checkout.</strong>
          </p>
          <p>
            <WhereToLook a={a} /> To give gad its text: <code>gad artifacts import &lt;folder&gt;</code>.
          </p>
        </div>
      )
    default:
      return (
        <div className="file-note">
          <p>
            <strong>This file can't be shown here:</strong> {a.why}.
          </p>
        </div>
      )
  }
}

function WhereToLook({ a }: { a: Artifact }) {
  if (a.plan_status === 'completed' || a.plan_status === 'archived')
    return <>The plan is {a.plan_status}: the file may be in an old plans repo or another checkout.</>
  if (!a.branch && !a.worktree) return <>It may be on another branch, or in another checkout.</>
  return (
    <>
      Look for it where the plan was first stored from:{' '}
      {a.branch && (
        <>
          the branch <code>{a.branch}</code>
          {a.worktree && ', in '}
        </>
      )}
      {a.worktree && <code>{a.worktree}</code>}.
    </>
  )
}
