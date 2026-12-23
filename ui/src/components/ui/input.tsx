import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

// The page's text fields (shadcn/ui's Input, NativeSelect and Textarea), with gad's look: a line around, the page's
// background, the text's colour, and the corners of a button. A field's font is the text's (main.css's element rules).
const field = 'min-w-0 rounded-md border border-border bg-background text-inherit'

/** A field's look, for a field another component draws, such as Base UI's Combobox.Input. */
export const FIELD = cn(field, 'px-2 py-[var(--pad-control)]')

/** A field in a row of filters, which stops at a width so the row wraps. */
export const FILTER = 'max-w-[16rem]'

/** A line of text, or a search. */
export const Input = ({ className, ...props }: ComponentProps<'input'>) => <input data-slot="input" className={cn(field, 'px-2 py-[var(--pad-control)]', className)} {...props} />

/** A menu, the browser's own. */
export const NativeSelect = ({ className, ...props }: ComponentProps<'select'>) => <select data-slot="native-select" className={cn(field, 'px-2 py-[var(--pad-control)]', className)} {...props} />

/** Lines of text, as tall as five at first; the user can make it taller. */
export const Textarea = ({ className, ...props }: ComponentProps<'textarea'>) => (
  <textarea data-slot="textarea" className={cn(field, 'block min-h-[5rem] w-full resize-y px-3 py-[var(--pad-control)]', className)} {...props} />
)
