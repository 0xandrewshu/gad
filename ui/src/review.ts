// A plan's review pills as the plan's panel shows them (Review.tsx). No React here, so that Node's test runner can run it
// (review.test.js).

import type { PlanReview } from './plan'

/** The plan's unfinished review request, as the requests list has it. */
export type ReviewRequest = { slug: string; status: string; open_blockers: number; created_at: string }

/** What the AI's pill says and is. running: a review request is being checked. raised: its check asked the user
 * something, which the pill links to. Else todo, which the user can tick to ask for a review, or done. */
export type AIPill = { text: string; todo: boolean; title: string; running?: boolean; raised?: string }

/** What the AI's pill says, from the plan's review times and its unfinished review request, if any. */
export function aiState(r: PlanReview, req?: ReviewRequest): AIPill {
  if (req?.status === 'review') return { text: 'Reviewing', todo: false, running: true, title: `Request ${req.slug}: an AI is reviewing this plan` }
  if (req && req.open_blockers > 0) {
    const n = req.open_blockers
    return { text: `${n} ${n === 1 ? 'blocker' : 'blockers'} raised`, todo: true, raised: `/requests/${req.slug}/blockers`, title: `Open the ${n === 1 ? 'question' : `${n} questions`} the AI review raised` }
  }
  if (!r.ai_at) return { text: 'No AI review', todo: true, title: 'No AI has reviewed this plan' }
  const by = r.ai_model ? ` by ${r.ai_model}` : ''
  if (r.changes_since_ai > 0) return { text: since(r.changes_since_ai), todo: true, title: `The plan changed since its AI review${by}` }
  return { text: 'Approved', todo: false, title: `Reviewed${by}, with no changes since` }
}

/** What your pill says, and whether its box is ticked: only while nothing changed since your review. */
export function yourState(r: PlanReview): { text: string; ticked: boolean } {
  if (!r.human_at) return { text: 'Not reviewed', ticked: false }
  if (r.changes_since_human > 0) return { text: since(r.changes_since_human), ticked: false }
  return { text: 'Approved', ticked: true }
}

const since = (n: number) => `${n} ${n === 1 ? 'change' : 'changes'} since`
