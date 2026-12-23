import { Check } from 'lucide-react'
import { useState } from 'react'
import { send, setPlanReview } from './api'
import { historyHref } from './HistoryTab'
import { saveNow, type Live } from './live'
import type { Request } from './requestsData'
import type { Turning } from './StatusCard'
import { aiState, yourState } from './review'
import { brief, dated } from './time'

/** The Review section of the plan's panel: when an AI and the user last reviewed the plan, each a pill with the time at the
 * right. Yours is a check box: tick it to mark the plan reviewed now, clear it to reset. The AI's is one while it wants a
 * review: ticking it asks an agent for one (a review request). While that runs it says Reviewing, and when the review asks
 * you something it links to the questions. A pill in the call-to-action colour wants something of the user; a grey one is
 * done, and a blue one is an agent at work. Nothing waits on either. */
export function ReviewSection({ live, turning }: { live: Live; turning: Turning }) {
  const { page } = live
  const review = page.review
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  if (!review) return null // an older server, which keeps no review times
  async function tick(reviewed: boolean) {
    setSaving(true)
    setError('')
    try {
      await saveNow(live, () => setPlanReview(page.slug, reviewed))
    } catch (err) {
      setError(`Not saved: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setSaving(false)
  }
  async function ask() {
    setSaving(true)
    setError('')
    try {
      const r = await send<{ request: Request }>('/api/requests', { kind: 'review', plans: [page.slug] })
      turning.changed(r.request)
    } catch (err) {
      setError(`Not asked: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setSaving(false)
  }
  const ai = aiState(review, turning.review)
  const you = yourState(review)
  return (
    <section>
      <h3>Review</h3>
      <div className="review-rows">
        <span className="review-who">AI</span>
        {ai.running ? (
          <span role="status" className="review-pill running" title={ai.title}>
            <span className="review-dot spin" aria-hidden="true" />
            {ai.text}
          </span>
        ) : ai.raised ? (
          <a className="review-pill review-box todo" href={ai.raised} title={ai.title}>
            <span className="review-dot bang" aria-hidden="true">
              !
            </span>
            {ai.text}
          </a>
        ) : ai.todo ? (
          <label className="review-pill review-box todo" title="Click to ask an AI to review this plan">
            <input type="checkbox" aria-label="Request AI review" checked={false} disabled={saving || !turning.known} onChange={() => void ask()} />
            <span className="review-check" aria-hidden="true" />
            <Since n={review.changes_since_ai} at={review.ai_at} since="ai" text={ai.text} />
          </label>
        ) : (
          <span role="status" className="review-pill" title={ai.title}>
            <span className="review-dot done" aria-hidden="true">
              <Check />
            </span>
            {ai.text}
          </span>
        )}
        {ai.running && turning.review ? (
          <time className="review-at soft" dateTime={turning.review.created_at} title={`Started ${dated(turning.review.created_at)}`}>
            {brief(turning.review.created_at)}
          </time>
        ) : (
          <When at={review.ai_at} />
        )}
        <span className="review-who">You</span>
        <label className={`review-pill review-box${you.ticked ? '' : ' todo'}`} title={you.ticked ? 'Click to clear your approval' : 'Click to approve this plan for building'}>
          <input type="checkbox" aria-label="Reviewed" checked={you.ticked} disabled={saving} onChange={(e) => void tick(e.target.checked)} />
          <span className="review-check" aria-hidden="true">
            {you.ticked && <Check />}
          </span>
          <Since n={review.changes_since_human} at={review.human_at} since="human" text={you.text} />
        </label>
        <When at={review.human_at} />
      </div>
      {error && (
        <p role="alert" className="card-error">
          {error}
        </p>
      )}
    </section>
  )
}

/** A pill's text; "N changes since" opens the History tab on those changes. */
const Since = ({ n, at, since, text }: { n: number; at: string | null; since: 'human' | 'ai'; text: string }) =>
  at && n > 0 ? (
    <a href={historyHref(since)} title="Show these changes">
      {text}
    </a>
  ) : (
    text
  )

/** The time of a review at the end of its row, or a dash for one that never happened. */
const When = ({ at }: { at: string | null }) =>
  at ? (
    <time className="review-at" dateTime={at} title={dated(at)}>
      {brief(at)}
    </time>
  ) : (
    <span className="review-at soft">—</span>
  )
