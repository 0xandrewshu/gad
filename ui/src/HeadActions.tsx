import { CopyIcon } from './components/CopyIcon'
import { startPrompt, workOf } from './needs'
import { isDone, type Page } from './plan'
import type { Plan } from './planOrder'
import { NewRequest } from './PlanRequests'
import type { Request } from './requestsData'

/** The icon buttons in a plan's header: New request and Review plan, then Copy start prompt, while the plan is active and
 * has work left, and Copy URL, the plan's address. */
export function HeadActions({ page, plans, sent }: { page: Page; plans: Plan[]; sent: (r: Request) => void }) {
  return (
    <NewRequest slug={page.slug} plans={plans} sent={sent}>
      {page.status === 'active' && workOf(page).some((t) => !isDone(t)) && <CopyIcon icon="bot" text={startPrompt(page, location.origin)} label="Copy start prompt" />}
      <CopyIcon icon="link" text={`${location.origin}/plans/${encodeURIComponent(page.slug)}`} label="Copy URL" />
    </NewRequest>
  )
}
