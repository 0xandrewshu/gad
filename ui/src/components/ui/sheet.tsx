import { Drawer as Base } from '@base-ui/react/drawer'
import type { ReactNode, RefObject } from 'react'
import { Button } from './button'

// A drawer on the right (shadcn/ui's Sheet, on Base UI's Drawer), with gad's look: under the top bar, as wide as a form,
// with a line on its left and a soft shadow, and a head with its title, a line under it and Close.

/** A drawer on the right, with a title, a line under it and Close. It stays open beside the page, which stays usable,
 * until it's closed. A swipe doesn't close it, so what's typed in it isn't lost by a slip. With focusContent false, what's
 * in it takes the focus itself (a form's first field); else the drawer's first control does. */
export function Sheet({ open, close, opener, title, description, closeLabel, focusContent = true, children }: {
  open: boolean
  close: () => void
  opener: RefObject<HTMLElement | null>
  title: ReactNode
  description?: ReactNode
  closeLabel: string
  focusContent?: boolean
  children: ReactNode
}) {
  return (
    <Base.Root open={open} modal={false} disablePointerDismissal swipeDirection="right" onOpenChange={(open, { reason }) => !open && reason !== 'swipe' && close()}>
      <Base.Portal>
        <Base.Viewport>
          <Base.Popup
            data-slot="sheet-content"
            className="fixed top-[3rem] right-0 bottom-0 z-20 w-[min(32rem,100vw)] overflow-auto border-l border-border bg-background px-[var(--page-margin)] pt-[var(--page-margin)] pb-8 shadow-[-4px_0_16px_var(--shadow-soft)] wrap-break-word"
            initialFocus={focusContent ? undefined : false}
            finalFocus={opener}
          >
            <Base.Content>
              <div data-slot="sheet-header" className="flex justify-between gap-4 border-b border-border pb-4">
                <div>
                  <Base.Title className="m-0 border-0 p-0">{title}</Base.Title>
                  {description && <Base.Description className="mt-0.5 mb-0 text-muted-foreground">{description}</Base.Description>}
                </div>
                <Button variant="text" aria-label={closeLabel} onClick={close}>
                  Close
                </Button>
              </div>
              {children}
            </Base.Content>
          </Base.Popup>
        </Base.Viewport>
      </Base.Portal>
    </Base.Root>
  )
}
