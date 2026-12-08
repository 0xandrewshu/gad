import { Drawer as Base } from '@base-ui/react/drawer'
import type { ReactNode, RefObject } from 'react'
import { Button } from './Button'

/** The request form, in a drawer on the right: it stays open beside the page, which stays usable, until
 * it's sent or closed. A swipe doesn't close it, so what's typed isn't lost by a slip. */
export function RequestDrawer({ open, close, opener, children }: { open: boolean; close: () => void; opener: RefObject<HTMLElement | null>; children: ReactNode }) {
  return (
    <Base.Root open={open} modal={false} disablePointerDismissal swipeDirection="right" onOpenChange={(open, { reason }) => !open && reason !== 'swipe' && close()}>
      <Base.Portal>
        <Base.Viewport>
          {/* The form takes the focus itself. */}
          <Base.Popup className="drawer" initialFocus={false} finalFocus={opener}>
            <Base.Content>
              <div className="drawer-head">
                <div>
                  <Base.Title>New request</Base.Title>
                  <Base.Description className="soft">An agent works on it. It can read every plan gad keeps, the code of this checkout and of the plans' repos, and the folders opened to agents. It can't change code.</Base.Description>
                </div>
                <Button variant="text" aria-label="Close the request form" onClick={close}>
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
