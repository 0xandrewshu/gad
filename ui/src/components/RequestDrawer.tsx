import type { ReactNode, RefObject } from 'react'
import { Drawer } from './Drawer'

/** The request form, in a drawer on the right: it stays open beside the page until it's sent or closed. The form takes
 * the focus itself. */
export function RequestDrawer({ open, close, opener, children }: { open: boolean; close: () => void; opener: RefObject<HTMLElement | null>; children: ReactNode }) {
  return (
    <Drawer
      open={open}
      close={close}
      opener={opener}
      title="New request"
      description="An agent works on it. It has a full shell, so it can do whatever you can on this computer."
      closeLabel="Close the request form"
      focusContent={false}
    >
      {children}
    </Drawer>
  )
}
