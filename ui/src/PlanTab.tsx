import { Fragment, memo, useLayoutEffect } from 'react'
import { Columns, type Open } from './Columns'
import { Html } from './Html'
import { PlanPanel } from './PlanPanel'
import { Artifacts, Contents } from './Sidebars'
import { useReading } from './reading'
import { headBottom } from './stickyHead'
import { Summary } from './Summary'
import { TaskList } from './TaskList'
import type { Live } from './live'
import { sectionsOf, type Page, type PlanView, type Section } from './plan'
import type { Turning } from './StatusCard'
import { Workspaces } from './Workspaces'

/** One of the two tabs that show the plan itself, with its headings and artifacts on the left and the plan's panel on the
 * right. */
export function PlanTab({ live, view, anchor, open, setOpen, turning }: { live: Live; view: PlanView; anchor: string; open: Open; setOpen: (o: Open) => void; turning: Turning }) {
  const { page } = live
  const sections = sectionsOf(page, view)
  const at = useReading(
    sections.flatMap((s) => [s.anchor, ...s.groups.map((g) => g.anchor), ...s.entries.map((e) => e.anchor)]),
    page,
  )
  // The address can name a place in the plan, which wasn't there yet when the browser looked for it.
  useLayoutEffect(() => {
    if (anchor === '' || anchor === view) {
      scrollTo(0, 0) // not returned: it's a promise in newer browsers, which React would call to clean up
      return
    }
    const el = document.getElementById(anchor)
    el?.closest('details')?.setAttribute('open', '')
    el?.scrollIntoView()
    // A table's row scrolls in the table's own box, which leaves out its scroll margin, so it can end up under the header.
    const hidden = el ? headBottom() + 15 - el.getBoundingClientRect().top : 0
    if (hidden > 0) scrollBy(0, -hidden)
  }, [anchor, view])
  return (
    <Columns
      key={view} // each tab's first section has no margin above it, and its own folds
      open={open}
      setOpen={setOpen}
      className="plan-tab"
      left={{
        label: 'Contents',
        content: (
          <>
            <Contents sections={sections} at={at || (sections[0]?.anchor ?? '')} />
            <div className="side-part">
              <h3>Artifacts</h3>
              <Artifacts page={page} />
            </div>
          </>
        ),
      }}
      right={{ label: 'Plan', hide: 'the plan panel', content: <PlanPanel live={live} turning={turning} /> }}
    >
      {view === 'summary' && <Summary live={live} turning={turning} />}
      {sections.map((s) => (
        <SectionView key={s.anchor} section={s} live={live} anchor={s.kind === 'task_list' ? anchor : ''} />
      ))}
    </Columns>
  )
}

/** The anchor is the address's, only for the section that looks for it, so that a new one doesn't draw the others again. */
const SectionView = memo(({ section: s, live, anchor }: { section: Section; live: Live; anchor: string }) => {
  return (
    <section>
      <h2 id={s.anchor}>{s.title}</h2>
      {s.html && <Html html={s.html} />}
      {s.kind === 'objective' && <Html html={live.page.intro_html} />}
      {s.kind === 'related' && <Related page={live.page} />}
      {s.kind === 'task_list' && <TaskList live={live} anchor={anchor} />}
      {s.kind === 'workspaces' && <Workspaces page={live.page} />}
      {s.after_html && <Html html={s.after_html} />}
    </section>
  )
})

/** The plan it came from and the ones beside it, then what else the plan's own header lists. */
function Related({ page }: { page: Page }) {
  const rows = [
    ['Origin', page.origin_html],
    ['Related', page.related_html],
  ].filter(([, html]) => html)
  return (
    <>
      {rows.length > 0 ? (
        <dl className="pairs">
          {rows.map(([name, html]) => (
            <Fragment key={name}>
              <dt>{name}</dt>
              <dd>
                <Html as="span" html={html} />
              </dd>
            </Fragment>
          ))}
        </dl>
      ) : (
        <p className="soft">None</p>
      )}
      {page.head_html && <Html html={page.head_html} />}
    </>
  )
}
