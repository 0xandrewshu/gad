import { Drawer as Base } from '@base-ui/react/drawer'
import type { ReactNode, RefObject } from 'react'
import { Button } from './Button'

/** A drawer on the right, with a title, a line under it and Close. It stays open beside the page, which stays usable,
 * until it's closed. A swipe doesn't close it, so what's typed in it isn't lost by a slip. With focusContent false, what's
 * in it takes the focus itself (a form's first field); else the drawer's first control does. */
export function Drawer({ open, close, opener, title, description, closeLabel, focusContent = true, children }: {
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
          <Base.Popup className="drawer" initialFocus={focusContent ? undefined : false} finalFocus={opener}>
            <Base.Content>
              <div className="drawer-head">
                <div>
                  <Base.Title>{title}</Base.Title>
                  {description && <Base.Description className="soft">{description}</Base.Description>}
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
