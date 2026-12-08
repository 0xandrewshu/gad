import { Dialog as Base } from '@base-ui/react/dialog'
import type { ReactNode } from 'react'

/** A modal dialog, open while it's on the page. Escape closes it, and a click outside doesn't, so that
 * what's typed in it isn't lost by a slip. */
export const Dialog = ({ className, title, close, children }: { className: string; title: ReactNode; close: () => void; children: ReactNode }) => (
  <Base.Root open disablePointerDismissal onOpenChange={(open) => !open && close()}>
    <Base.Portal>
      <Base.Backdrop className="backdrop" />
      <Base.Popup className={`dialog ${className}`}>
        <Base.Title>{title}</Base.Title>
        {children}
      </Base.Popup>
    </Base.Portal>
  </Base.Root>
)
