import { Button as Base } from '@base-ui/react/button'
import type { ComponentProps } from 'react'

const CLASSES = { default: 'btn', go: 'btn go', text: 'text', bare: '' }

/** The page's button: `go` is the main action, `text` looks like a link, and `bare` is styled by its className alone. It doesn't submit a form unless
 * it says type="submit". A link that looks like a button stays an <a className="btn">. */
export const Button = ({ variant = 'default', className, type = 'button', ...props }: Omit<ComponentProps<'button'>, 'className'> & { variant?: keyof typeof CLASSES; className?: string; focusableWhenDisabled?: boolean }) => (
  <Base type={type} className={[CLASSES[variant], className].filter(Boolean).join(' ') || undefined} {...props} />
)
