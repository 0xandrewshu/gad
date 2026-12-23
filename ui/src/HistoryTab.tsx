import { useState } from 'react'
import { Activity } from './Activity'
import type { Since } from './activityData'
import { setPlanReview } from './api'
import { Button } from './components/Button'
import { saveNow, type Live } from './live'
import { yourState } from './review'

/** The address of the History tab, with only the changes since a review or all of them. */
export const historyHref = (since: Since) => (since ? `#history-${since}` : '#history')

/** The History tab of a plan's page: what was changed in it, with Undo, as on the Activity page. "Since your review" and
 * "Since the AI review" keep the changes to its text that the Review section counts, and under yours is where you mark it
 * reviewed, since that's where you finish reading. */
export function HistoryTab({ live, since }: { live: Live; since: Since }) {
  const { page } = live
  const review = page.review
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const options: { since: Since; label: string; count?: number }[] = [
    { since: '', label: 'All changes' },
    ...(review
      ? [
          { since: 'human' as const, label: 'Since your review', count: review.human_at ? review.changes_since_human : undefined },
          { since: 'ai' as const, label: 'Since the AI review', count: review.ai_at ? review.changes_since_ai : undefined },
        ]
      : []),
  ]
  async function mark() {
    setSaving(true)
    setError('')
    try {
      await saveNow(live, () => setPlanReview(page.slug, true))
    } catch (err) {
      setError(`Not saved: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setSaving(false)
  }
  const filters = options.length > 1 && (
    <span role="group" aria-label="Which changes" className="toggle">
      {options.map((o) => (
        <button key={o.since} type="button" aria-pressed={since === o.since} onClick={() => (location.hash = historyHref(o.since))}>
          {o.label}
          {o.count !== undefined && o.count > 0 && <span className="review-behind"> · {o.count}</span>}
        </button>
      ))}
    </span>
  )
  const under = since === 'human' && review && !yourState(review).ticked && (
    <div className="history-mark">
      {error && (
        <p role="alert" className="card-error">
          {error}
        </p>
      )}
      <Button variant="go" disabled={saving} onClick={() => void mark()}>
        Mark reviewed
      </Button>
    </div>
  )
  // A new review time moves what "since" means: start the list again.
  return <Activity key={`${since} ${review?.human_at} ${review?.ai_at}`} one={{ slug: page.slug, since, filters, under }} />
}
