import type { ReactNode } from 'react'

const TONES = { plain: '', you: ' you', run: ' run', ok: ' ok', quiet: ' quiet' }
export type Tone = keyof typeof TONES

/** A short label: `you` waits on the user, `run` is an agent's work, `ok` is done, `quiet` has no
 * background. With an href it's a link. */
export function Tag({ tone = 'plain', href, title, children }: { tone?: Tone; href?: string; title?: string; children: ReactNode }) {
  const El = href ? 'a' : 'span'
  return (
    <El className={`tag-state${TONES[tone]}`} href={href} title={title}>
      {children}
    </El>
  )
}
