import { memo } from 'react'
import type { Bit } from './needs'

/** HTML from the server. It's memoized because React sets innerHTML again on every render. */
export const Html = memo(({ as: Tag = 'div', html, className }: { as?: 'div' | 'span' | 'h1' | 'h2' | 'b' | 'ul'; html: string; className?: string }) => (
  <Tag className={className} dangerouslySetInnerHTML={{ __html: html }} />
))

/** The same HTML, starting with a capital: for part of a sentence that stands on its own. Only a plain
 * word is changed, so a name in code or a link stays as it is. */
export const capital = (html: string) => html.replace(/^(<p>)?[a-z](?=[a-z]*[,.:;]?(\s|<|$))/, (start) => start.slice(0, -1) + start.slice(-1).toUpperCase())

/** A line of text with links and formatting in it. */
export const Bits = ({ bits }: { bits: Bit[] }) =>
  bits.map((b, i) => {
    if (typeof b === 'string') return b
    const inner = b.html === undefined ? b.text : <Html as="span" html={b.html} />
    return b.href ? (
      <a key={i} href={b.href} title={b.title}>
        {inner}
      </a>
    ) : (
      <span key={i}>{inner}</span>
    )
  })
