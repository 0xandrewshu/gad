import { Button as Base } from '@base-ui/react/button'
import { cva, type VariantProps } from 'class-variance-authority'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

// The page's buttons, in shadcn/ui's shape (a cva of variants on Base UI's Button), with gad's look (docs/design.md).
// Each variant says all of its look, so two never fight over a property. A hover never shows on a disabled button:
// Base UI marks one data-disabled, focusable or not.
const box = 'rounded-md border px-4 py-[var(--pad-control)]'
const hover = 'hover:not-data-disabled:border-muted-foreground hover:not-data-disabled:bg-[image:linear-gradient(var(--hover),var(--hover))]'
const cta = 'border-cta-edge bg-primary font-strong text-primary-foreground bg-none'

export const buttonVariants = cva('no-underline hover:no-underline', {
  variants: {
    variant: {
      /** An outlined button. */
      default: cn(box, 'border-border', hover),
      /** The main action: the call-to-action fill, brighter under the mouse. */
      go: cn(box, cta, 'hover:not-data-disabled:brightness-105'),
      /** Sends answers: outlined while there's nothing to send, the main action once there is. */
      submit: cn(box, 'border-border enabled:border-cta-edge enabled:bg-primary enabled:font-strong enabled:text-primary-foreground enabled:hover:brightness-105'),
      /** Looks like a link. */
      text: 'bg-none p-0 text-link hover:not-data-disabled:underline',
      /** A button inside a leaf banner: dark on the leaf. */
      banner: cn(box, 'border-cta-button bg-cta-button text-on-cta-button hover:not-data-disabled:brightness-160'),
      /** Styled by its className alone. */
      bare: '',
    },
  },
  defaultVariants: { variant: 'default' },
})

export type ButtonVariant = NonNullable<VariantProps<typeof buttonVariants>['variant']>

/** Base UI's Button with one of the variants. It doesn't submit a form unless it says type="submit". */
export const Button = ({ variant, className, type = 'button', ...props }: ComponentProps<typeof Base> & { variant?: ButtonVariant; className?: string }) => (
  <Base type={type} data-slot="button" className={cn(buttonVariants({ variant }), className)} {...props} />
)

/** A link that looks like a button: the same look on an <a>, which also keeps the text's colour. */
export const buttonLink = (variant: ButtonVariant = 'default', className?: string) => cn(buttonVariants({ variant }), 'inline-block text-inherit', className)
