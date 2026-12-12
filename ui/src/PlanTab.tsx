import { memo, useEffect, useLayoutEffect, useState } from 'react'
import { BlockersSection } from './BlockersSection'
import { Columns, type Open } from './Columns'
import { Html } from './Html'
import { Contents, Outline } from './Sidebars'
import { headBottom } from './stickyHead'
import { Summary } from './Summary'
import { TaskList } from './TaskList'
import type { Live } from './live'
import type { Page, Section } from './plan'

/** The whole plan, with its headings on the left and its tasks on the right. */
export function PlanTab({ live, anchor, open, setOpen }: { live: Live; anchor: string; open: Open; setOpen: (o: Open) => void }) {
  const { page } = live
  const at = useReading(page)
  // The address can name a place in the plan, which wasn't there yet when the browser looked for it.
  useLayoutEffect(() => {
    if (anchor === '' || anchor === 'summary') {
      scrollTo(0, 0) // not returned: it's a promise in newer browsers, which React would call to clean up
      return
    }
    const el = document.getElementById(anchor)
    el?.closest('details')?.setAttribute('open', '')
    el?.scrollIntoView()
  }, [anchor])
  return (
    <Columns
      open={open}
      setOpen={setOpen}
      left={{ label: 'Contents', content: <Contents page={page} at={at.heading || 'summary'} /> }}
      right={{ label: 'Tasks', content: <Outline page={page} at={at.entry} /> }}
    >
      <section>
        <h2 id="summary">Summary</h2>
        <Html html={page.intro_html} />
        <Summary page={page} />
      </section>
      {page.sections.map((s) => (
        <SectionView key={s.anchor} section={s} live={live} />
      ))}
    </Columns>
  )
}

const SectionView = memo(({ section: s, live }: { section: Section; live: Live }) => {
  // The workflow section is instructions for agents, the same in every plan, so it starts folded.
  if (s.kind === 'workflow') {
    return (
      <details className="fold">
        <summary>
          <h2 id={s.anchor}>{s.title}</h2>
        </summary>
        <Html html={s.html} />
      </details>
    )
  }
  return (
    <section>
      <h2 id={s.anchor}>{s.title}</h2>
      {s.anchor === 'section_blockers' ? <BlockersSection live={live} html={s.html} /> : <Html html={s.html} />}
      {s.kind === 'task_list' && <TaskList live={live} />}
      {s.after_html && <Html html={s.after_html} />}
    </section>
  )
})

/** The last heading above the reading line, and the last heading or task's entry. */
function useReading(page: Page) {
  const [at, setAt] = useState({ heading: '', entry: '' })
  useEffect(() => {
    const headings = page.sections.flatMap((s) => [s.anchor, ...s.groups.map((g) => g.anchor), ...s.entries.map((e) => e.anchor)])
    const tasks = page.phases.flatMap((p) => p.tasks.flatMap((t) => [...t.breakdown, ...t.log]))
    const find = (anchors: string[]) => [...new Set(anchors)].map((a) => document.getElementById(a)).filter((e) => e !== null)
    const [forHeading, forEntry] = [find(headings), find([...headings, ...tasks])]
    const last = (els: HTMLElement[]) => {
      let best = ''
      let bestTop = -Infinity
      const line = headBottom() + 32
      for (const e of els) {
        const top = e.getBoundingClientRect().top
        if (top <= line && top >= bestTop) [best, bestTop] = [e.id, top]
      }
      return best
    }
    let frame = 0
    const update = () => {
      frame = 0
      const next = { heading: last(forHeading), entry: last(forEntry) }
      setAt((old) => (old.heading === next.heading && old.entry === next.entry ? old : next))
    }
    const schedule = () => {
      frame ||= requestAnimationFrame(update)
    }
    update()
    addEventListener('scroll', schedule, { passive: true })
    addEventListener('resize', schedule)
    return () => {
      cancelAnimationFrame(frame)
      removeEventListener('scroll', schedule)
      removeEventListener('resize', schedule)
    }
  }, [page])
  return at
}
