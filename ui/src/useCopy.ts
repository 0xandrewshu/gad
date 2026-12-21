import { useEffect, useState } from 'react'

/** Puts a text on the clipboard. Browsers have navigator.clipboard only on https and localhost, and gad's page is often on
 * another machine's plain http address, so there it answers a copy event, the older way. */
export async function copyText(text: string) {
  if (navigator.clipboard) return navigator.clipboard.writeText(text)
  const put = (e: ClipboardEvent) => {
    e.preventDefault()
    e.stopImmediatePropagation()
    e.clipboardData?.setData('text/plain', text)
  }
  document.addEventListener('copy', put, true)
  try {
    if (!document.execCommand('copy')) throw new Error('the browser refused to copy')
  } finally {
    document.removeEventListener('copy', put, true)
  }
}

/** Copies a text: copied for a moment once it has, and refused when the browser won't, until reset. */
export function useCopy(text: string) {
  const [state, setState] = useState<'copied' | 'refused'>()
  useEffect(() => {
    if (state !== 'copied') return
    const timer = setTimeout(() => setState(undefined), 2000)
    return () => clearTimeout(timer)
  }, [state])
  const copy = () =>
    copyText(text).then(
      () => setState('copied'),
      () => setState('refused'),
    )
  return { state, copy, reset: () => setState(undefined) }
}
