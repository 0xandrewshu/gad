import { Dialog as Base } from '@base-ui/react/dialog'
import type { ReactNode } from 'react'

// A modal dialog (shadcn/ui's Dialog on Base UI), with gad's look: centred over the page, which the backdrop dims, as
// wide as a reading column and scrolling when it's taller than the window. What's inside keeps main.css's rules, under
// the class dialog-<kind>, which styles nothing of the box itself.

/** A modal dialog, open while it's on the page. Escape closes it, and a click outside doesn't, so that what's typed in it
 * isn't lost by a slip. kind names its contents' rules: undo (UndoDialog) or ask (a question before an action). */
export const Dialog = ({ kind, title, close, children }: { kind: 'undo' | 'ask'; title: ReactNode; close: () => void; children: ReactNode }) => (
  <Base.Root open disablePointerDismissal onOpenChange={(open) => !open && close()}>
    <Base.Portal>
      <Base.Backdrop data-slot="dialog-overlay" className="fixed inset-0 z-30 bg-[var(--backdrop)]" />
      <Base.Popup
        data-slot="dialog-content"
        className={`dialog-${kind} fixed inset-0 z-30 m-auto h-fit max-h-[88vh] w-[min(44rem,calc(100vw-2rem))] max-w-[calc(100%-2em-6px)] overflow-auto rounded-lg border border-border bg-background p-[var(--pad-box)] text-foreground wrap-break-word`}
      >
        <Base.Title>{title}</Base.Title>
        {children}
      </Base.Popup>
    </Base.Portal>
  </Base.Root>
)
