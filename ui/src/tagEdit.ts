// Editing plan tags on the Plans page: what the editor shows and what it sends.

/** A tag: lower-case letters, digits and hyphens, 1 to 32 characters, starting with a letter or digit (plan.TagRule). */
export const TAG_RULE = /^[a-z0-9][a-z0-9-]{0,31}$/

/** What's wrong with a tag, or '' when it's a good one. */
export const tagProblem = (tag: string) => (TAG_RULE.test(tag) ? '' : 'A tag is lower-case letters, digits and hyphens, up to 32, starting with a letter or digit.')

/** What's typed in the editor's field, as a tag. */
export const asTag = (typed: string) => typed.trim().toLowerCase()

/** How many of the plans have a tag: on all of them, some or none. */
export type Share = 'all' | 'some' | 'none'

export function shareOf(plans: { tags?: string[] }[], tag: string): Share {
  const n = plans.filter((p) => p.tags?.includes(tag)).length
  return n === 0 ? 'none' : n === plans.length ? 'all' : 'some'
}

/** The changes picked in the bulk editor and not yet applied: true puts a tag on every plan, false takes it off. */
export type Pending = Record<string, boolean>

/** The change picked for a tag, if any. Only pending's own keys count: a tag may be named as something every object has,
 * such as constructor. */
export const picked = (pending: Pending, tag: string): boolean | undefined => (Object.hasOwn(pending, tag) ? pending[tag] : undefined)

/** What a click on a tag picks next. One on some of the plans goes to all, then none, then back as it was; one on all
 * or none of them goes to the other and back. */
export function cycle(share: Share, pending: Pending, tag: string): Pending {
  const next = { ...pending }
  const now = picked(pending, tag)
  if (share === 'some') {
    if (now === undefined) next[tag] = true
    else if (now) next[tag] = false
    else delete next[tag]
  } else if (now === undefined) next[tag] = share === 'none'
  else delete next[tag]
  return next
}

/** Where a tag stands once the pending changes are applied. */
export function shown(share: Share, pending: Pending, tag: string): Share {
  const now = picked(pending, tag)
  return now === undefined ? share : now ? 'all' : 'none'
}

/** Runs saves one at a time, in the order they're made, so that the last click on a tag is the one that stays, and an
 * older save's answer never comes after a newer one's. A save that fails doesn't stop the next. */
export function inOrder(): <T>(save: () => Promise<T>) => Promise<T> {
  let last: Promise<unknown> = Promise.resolve()
  return (save) => {
    const next = last.then(save)
    last = next.catch(() => {})
    return next
  }
}

/** The call that applies the pending changes. */
export function changes(pending: Pending): { add: string[]; remove: string[] } {
  const tags = Object.keys(pending).sort()
  return { add: tags.filter((t) => pending[t]), remove: tags.filter((t) => !pending[t]) }
}

/** What applying the pending changes does, in words: "3 tags to add, 1 to take off". Counts plans that change. */
export function summary(plans: { tags?: string[] }[], pending: Pending): string {
  let add = 0
  let off = 0
  for (const [tag, on] of Object.entries(pending)) {
    const have = plans.filter((p) => p.tags?.includes(tag)).length
    if (on) add += plans.length - have
    else off += have
  }
  const parts = []
  if (add) parts.push(`${add} ${add === 1 ? 'tag' : 'tags'} to add`)
  if (off) parts.push(`${off} to take off`)
  return parts.join(', ')
}

/** The plans with the tags a save answered: a plan left without any has none (undefined), as the list sends it. */
export function withTags<P extends { slug: string; tags?: string[] }>(plans: P[], saved: { slug: string; tags: string[] }[]): P[] {
  const by = new Map(saved.map((s) => [s.slug, s.tags]))
  return plans.map((p) => {
    const tags = by.get(p.slug)
    return tags === undefined ? p : { ...p, tags: tags.length ? tags : undefined }
  })
}
