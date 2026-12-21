import { Check, Copy } from 'lucide-react'
import { CopyDialog } from './components/CopyDialog'
import { MenuOption } from './components/MenuOption'
import { startPrompt, workOf } from './needs'
import { isDone, type Page } from './plan'
import type { Plan } from './planOrder'
import { NewRequest } from './PlanRequests'
import type { Request } from './requestsData'
import { useCopy } from './useCopy'

/** "+ New request" in a plan's header. The menu beside it also copies the prompt that starts an agent on the plan, while
 * the plan is active and has work left. */
export function HeadActions({ page, plans, sent }: { page: Page; plans: Plan[]; sent: (r: Request) => void }) {
  const prompt = startPrompt(page, location.origin)
  const { state, copy, reset } = useCopy(prompt)
  return (
    <>
      <NewRequest slug={page.slug} plans={plans} sent={sent}>
        {page.status === 'active' && workOf(page).some((t) => !isDone(t)) && (
          // It stays open, to say that it's copied.
          <MenuOption
            icon={Copy}
            label={
              <>
                {state === 'copied' ? 'Copied' : 'Copy prompt'}
                {state === 'copied' && <Check />}
              </>
            }
            hint="Paste it into a new session to start an agent on this plan"
            closeOnClick={false}
            onClick={copy}
          />
        )}
      </NewRequest>
      <span className="sr-only" role="status">
        {state === 'copied' && 'Copied'}
      </span>
      {state === 'refused' && <CopyDialog text={prompt} close={reset} />}
    </>
  )
}
