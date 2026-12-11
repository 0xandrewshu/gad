import { Popover } from '@base-ui/react/popover'
import type { ReactNode } from 'react'
import { Button } from './components/Button'
import type { TagFilters, TagMode } from './planOrder'

// Plan tags: the Tags menu in the filters of the Plans, Inbox
// and Activity pages, and each plan's tags under its title on the Plans page. Named apart from Tag, which is the state
// badges.

const MODES: [TagMode, string, string][] = [
  ['only', 'Only these tags', 'Show only'],
  ['except', 'All but these', 'Hide'],
]

/** What the Tags button says: what's picked, and how. */
export function tagLabel({ tags, tagMode }: TagFilters): string {
  if (tags.length === 0) return 'Tags'
  return `${tagMode === 'only' ? 'Only' : 'All but'}: ${tags.join(', ')}`
}

/** The Tags menu: which tags to filter by, each with how many plans carry it, and whether to show only those plans or
 * every plan but those. On a page that lists something else, of names it, such as "the changes to". */
export function TagFilter({ all, tags, tagMode, change, of }: {
  all: { tag: string; count: number }[]
  tags: string[]
  tagMode: TagMode
  change: (to: Partial<TagFilters>) => void
  of?: string
}) {
  const toggle = (tag: string, on: boolean) => change({ tags: on ? [...tags, tag] : tags.filter((t) => t !== tag) })
  return (
    <Popover.Root>
      <Popover.Trigger render={<Button variant="bare" className={tags.length ? 'tag-filter set' : 'tag-filter'} />}>
        <TagIcon />
        <span>{tagLabel({ tags, tagMode })}</span>
        <span aria-hidden="true" className="caret">
          ▾
        </span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner className="menu-at" align="start" sideOffset={6}>
          <Popover.Popup className="menu tag-menu" aria-label="Filter by tag">
            <div role="radiogroup" aria-label="Show" className="segments">
              {MODES.map(([mode, label]) => (
                <label key={mode} className={mode === tagMode ? 'on' : undefined}>
                  <input type="radio" name="tag-mode" value={mode} checked={mode === tagMode} onChange={() => change({ tagMode: mode })} />
                  {label}
                </label>
              ))}
            </div>
            <p className="soft">
              {MODES.find(([m]) => m === tagMode)?.[2]} {of ? `${of} ` : ''}the plans with any of the ticked tags.
            </p>
            {all.length === 0 ? (
              <p className="soft">No plan here has a tag yet. Add one with + Tag under a plan’s title{of ? ' on the Plans page' : ''}.</p>
            ) : (
              <div className="tag-options">
                {all.map(({ tag, count }) => (
                  <label key={tag}>
                    <input type="checkbox" checked={tags.includes(tag)} onChange={(e) => toggle(tag, e.target.checked)} />
                    <span className="grow">{tag}</span>
                    <span className="soft">{count}</span>
                  </label>
                ))}
              </div>
            )}
            <div className="tag-menu-foot">
              <Button variant="text" disabled={tags.length === 0} onClick={() => change({ tags: [] })}>
                Clear tags
              </Button>
              <Popover.Close render={<Button />}>Done</Popover.Close>
            </div>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

/** A plan's tags under its title. A click on one puts it in the filter, or takes it out; it doesn't open the plan. edit,
 * after them, changes them. */
export function PlanTags({ tags = [], picked, tagMode, toggle, edit }: { tags?: string[]; picked: string[]; tagMode: TagMode; toggle: (tag: string) => void; edit?: ReactNode }) {
  if (!tags.length && !edit) return null
  return (
    <span className="plan-tags">
      {tags.map((t) => {
        const on = picked.includes(t)
        return (
          <Button
            key={t}
            variant="bare"
            className={on ? 'plan-tag on' : 'plan-tag'}
            aria-pressed={on}
            title={on ? `Stop filtering by ${t}` : tagMode === 'only' ? `Show only plans tagged ${t}` : `Hide plans tagged ${t}`}
            onClick={() => toggle(t)}
          >
            {t}
          </Button>
        )
      })}
      {edit}
    </span>
  )
}

const TagIcon = () => (
  <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <path d="M20.6 13.4 13.4 20.6a2 2 0 0 1-2.8 0L3 13V3h10l7.6 7.6a2 2 0 0 1 0 2.8Z" />
    <circle cx="7.5" cy="7.5" r="1.5" />
  </svg>
)
