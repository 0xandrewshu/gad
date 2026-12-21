import { useEffect, useState } from 'react'
import { Button } from './Button'

/** Picks rows by their keys, or stops picking them. `rest` is the whole table, when it was the box in its heading that was
 * ticked and there are more pages than the one it ticks. */
export type Pick = (keys: string[], on: boolean, rest?: Rest) => void
export type Rest = { of: string; keys: string[] }

/** The check box in a table's heading: it picks the rows on this page. `of` names the table, `keys` is every row's key. */
export function PickPage({ of, shown, keys, picked, pick }: { of: string; shown: string[]; keys: string[]; picked: Set<string>; pick: Pick }) {
  const n = shown.filter((k) => picked.has(k)).length
  const more = shown.length < keys.length
  // An offer names the rows the table had, so it ends when they change, or the table goes.
  const rows = JSON.stringify(keys.toSorted())
  useEffect(() => () => pick([], true), [rows]) // eslint-disable-line react-hooks/exhaustive-deps -- pick only sets state
  return (
    <input
      type="checkbox"
      aria-label={more ? `Select this page of ${of}` : `Select all in ${of}`}
      checked={n > 0 && n === shown.length}
      ref={(el) => {
        if (el) el.indeterminate = n > 0 && n < shown.length
      }}
      onChange={(e) => pick(shown, e.target.checked, more ? { of, keys } : undefined)}
    />
  )
}

/** The picked rows of a page's tables, by key. `rest` is what PickRest offers: the other pages of the table whose page was just
 * picked. Anything else that's picked or cleared, a change of the table's rows or of the filters (forget), ends the offer. */
export function usePicked() {
  const [picked, setPicked] = useState<Set<string>>(() => new Set())
  const [rest, setRest] = useState<Rest>()
  const pick: Pick = (keys, on, more) => {
    setPicked((now) => {
      const next = new Set(now)
      for (const k of keys) (on ? next.add(k) : next.delete(k))
      return next
    })
    setRest(on ? more : undefined)
  }
  return { picked, setPicked, pick, rest, forget: () => setRest(undefined) }
}

/** "Select all 38 in the table", in the bar over the picked rows, once a page of them is picked. */
export const PickRest = ({ rest, pick }: { rest?: Rest; pick: Pick }) =>
  rest && (
    <Button variant="text" title={rest.of} onClick={() => pick(rest.keys, true)}>
      Select all {rest.keys.length} in the table
    </Button>
  )
