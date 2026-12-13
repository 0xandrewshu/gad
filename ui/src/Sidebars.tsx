import { useEffect, useRef, useState } from 'react'
import { Fold, TaskIcon } from './components/icons'
import { Bits, Html } from './Html'
import { labelOf, needsOf, stateOf } from './needs'
import { isDone, taskHref, type Page, type Section, type Task } from './plan'

/** The plan's headings. Task Breakdown and the Work Log list their phases: the tasks are in the other
 * sidebar. Another section's entries show while it's being read, or when opened. */
export function Contents({ page, at }: { page: Page; at: string }) {
  const nav = useCurrentInView(at)
  return (
    <div className="contents" ref={nav}>
      <a href="#summary" aria-current={at === 'summary' || undefined}>
        Summary
      </a>
      {page.sections.map((s) => (
        <ContentsSection key={s.anchor} section={s} at={at} />
      ))}
    </div>
  )
}

function ContentsSection({ section: s, at }: { section: Section; at: string }) {
  const [pinned, setPinned] = useState<boolean>() // opened or closed by hand
  const reading = at === s.anchor || s.entries.some((e) => e.anchor === at)
  const phases = s.groups.length > 0
  const open = phases || (pinned ?? reading)
  const list = `contents-${s.anchor}`
  const link = (anchor: string, title: string, current: boolean) => (
    <a key={anchor} href={`#${anchor}`} title={title} aria-current={current || undefined}>
      {title}
    </a>
  )
  return (
    <>
      <div className="contents-head">
        {link(s.anchor, s.title, open ? at === s.anchor : reading)}
        {s.entries.length > 0 && !phases && (
          <button type="button" aria-label={`Entries in ${s.title}`} aria-expanded={open} aria-controls={list} onClick={() => setPinned(!open)}>
            <Fold open={open} />
          </button>
        )}
      </div>
      {phases && <div className="contents-phases">{s.groups.map((g) => link(g.anchor, g.title, at === g.anchor || g.entries.includes(at)))}</div>}
      {s.entries.length > 0 && !phases && (
        <div className="contents-entries" id={list} hidden={!open}>
          {s.entries.map((e) => link(e.anchor, e.title, at === e.anchor))}
        </div>
      )}
    </>
  )
}

/** Every task by phase, in Task List order, with what holds it up. */
export function Outline({ page, at }: { page: Page; at: string }) {
  const nav = useCurrentInView(at)
  return (
    <div className="outline" ref={nav}>
      {page.phases.map((p) => (
        <section key={p.slug}>
          <div className="phase-head">
            {p.title}
            <span title="Completed or skipped">
              {p.tasks.filter(isDone).length}/{p.tasks.length}
            </span>
          </div>
          {p.tasks.map((t) => (
            <OutlineTask key={t.slug} page={page} task={t} current={t.breakdown.includes(at) || t.log.includes(at)} />
          ))}
        </section>
      ))}
    </div>
  )
}

function OutlineTask({ page, task: t, current }: { page: Page; task: Task; current: boolean }) {
  const label = labelOf(t)
  const needs = needsOf(page, t)
  return (
    <div className={`task${isDone(t) ? ' done' : ''}`} aria-current={current || undefined}>
      <span role="img" aria-label={label} title={label}>
        <TaskIcon state={stateOf(t)} />
      </span>
      <div>
        <a className="name" href={taskHref(t)} title={t.title}>
          {t.slug} <Html as="span" html={t.question?.title_html ?? t.title_html} />
        </a>
        {!isDone(t) && <div className="why">{needs.length > 0 ? <Bits bits={needs} /> : label}</div>}
      </div>
      {t.log.length > 0 && (
        <a className="log" href={`#${t.log[0]}`} aria-label={`Work Log for ${t.slug}`}>
          Log
        </a>
      )}
    </div>
  )
}

/** Scrolls a sidebar so that its current link shows. */
export function useCurrentInView(at: string) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const side = ref.current?.parentElement
    const current = ref.current?.querySelector('[aria-current]')
    if (!side || !current) return
    // Not scrollIntoView, which can scroll the plan too.
    const [s, c] = [side.getBoundingClientRect(), current.getBoundingClientRect()]
    const head = 48 // the sticky "Contents … Hide"
    if (c.top < s.top + head) side.scrollTop -= s.top + head - c.top
    // Its end may be below the window, or behind the Blockers tab's Agents panel.
    const bottom = Math.min(s.bottom, innerHeight, side.querySelector('.send')?.getBoundingClientRect().top ?? innerHeight)
    if (c.top >= s.top + head && c.bottom > bottom) side.scrollTop += c.bottom - bottom + 8
  }, [at])
  return ref
}
