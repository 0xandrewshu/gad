import { Fragment, useEffect, useRef, useState } from 'react'
import { ArtifactIcon, Fold } from './components/icons'
import { Html } from './Html'
import type { Page, Section } from './plan'

/** The tab's headings. Task Breakdown and the Work Log list their tasks by phase. Another section's entries show while
 * it's being read, or when opened. */
export function Contents({ sections, at }: { sections: Section[]; at: string }) {
  const nav = useCurrentInView(at)
  return (
    <div className="contents" ref={nav}>
      {sections.map((s) => (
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
      {phases && (
        <div className="contents-phases">
          {s.groups.map((g) => {
            // A phase of the Task Breakdown has no heading of its own there, so its address is its first task's. An entry that
            // names no task is a group by itself.
            const tasks = s.entries.filter((e) => g.entries.includes(e.anchor) && e.title !== g.title)
            return (
              <Fragment key={g.anchor}>
                {link(g.anchor, g.title, at === g.anchor && !tasks.some((e) => e.anchor === at))}
                {tasks.length > 0 && <div className="contents-entries">{tasks.map((e) => link(e.anchor, e.title.replace(/^Task (\S+) — /, '$1 '), at === e.anchor))}</div>}
              </Fragment>
            )
          })}
        </div>
      )}
      {s.entries.length > 0 && !phases && (
        <div className="contents-entries" id={list} hidden={!open}>
          {s.entries.map((e) => link(e.anchor, e.title, at === e.anchor))}
        </div>
      )}
    </>
  )
}

/** The plan's files and web pages, each with its short name and the tasks it's for. */
export const Artifacts = ({ page }: { page: Page }) =>
  page.artifacts.length === 0 ? (
    <p className="soft files">None yet</p>
  ) : (
    <ul className="plain files">
      {page.artifacts.map((a) => (
        <li key={a.label}>
          <ArtifactIcon kind={a.kind} />
          <div>
            <a className={a.away ? 'name away' : 'name'} href={a.href} {...(a.away && { target: '_blank', rel: 'noopener noreferrer' })}>
              <Html as="span" html={a.title_html} />
            </a>
            <div className="soft">
              {a.label}
              {a.tasks.length > 0 && ', for '}
              {a.tasks.map((t, i) => (
                <Fragment key={t.slug}>
                  {i > 0 && ', '}
                  <a href={t.href}>Task {t.slug}</a>
                </Fragment>
              ))}
              {!a.here && ', not in this checkout'}
            </div>
          </div>
        </li>
      ))}
    </ul>
  )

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
