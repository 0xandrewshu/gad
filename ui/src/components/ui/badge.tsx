import { cva, type VariantProps } from 'class-variance-authority'
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

// A short label (shadcn/ui's Badge), with gad's look: what's going on in a plan, a request or a machine. A priority's
// icon inside one stands level with the text.
export const tagVariants = cva(
  'mr-1 mb-0.5 inline-block rounded-sm px-2 py-0.5 text-sm whitespace-nowrap no-underline [&_.priority]:inline [&_.priority_.lucide]:mr-1 [&_.priority_.lucide]:h-[1em] [&_.priority_.lucide]:align-[-0.125em]',
  {
    variants: {
      tone: {
        /** Grey. */
        plain: 'bg-secondary',
        /** Waits on the user. */
        you: 'bg-primary font-strong text-primary-foreground',
        /** An agent's work. */
        run: 'bg-run/12 text-run',
        /** Done. */
        ok: 'bg-secondary text-done',
        /** No background. */
        quiet: 'bg-transparent text-muted-foreground',
        /** The machine the server runs on. */
        server: 'bg-pick text-link',
        /** A machine whose token was stopped. */
        revoked: 'bg-secondary text-muted-foreground line-through',
      },
    },
    defaultVariants: { tone: 'plain' },
  },
)

export type Tone = NonNullable<VariantProps<typeof tagVariants>['tone']>

/** A tag; with an href it's a link. */
export function Badge({ tone, href, title, className, children }: { tone?: Tone; href?: string; title?: string; className?: string; children: ReactNode }) {
  const El = href ? 'a' : 'span'
  return (
    <El data-slot="badge" className={cn(tagVariants({ tone }), className)} href={href} title={title}>
      {children}
    </El>
  )
}
