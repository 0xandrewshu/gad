// A click anywhere on a table's row opens what the row is about: the link or button in its main cell, which
// is DataTable's `primary` column, or the first cell in a table from a plan's markdown. main.css gives such a
// row the pointer. The link itself stays what a keyboard or a screen reader uses.

const MAIN = 'table.data tbody tr > .primary, table:not(.data) tbody tr > :first-child'

function open(e: MouseEvent) {
  if (e.defaultPrevented || (e.button !== 0 && e.button !== 1)) return
  const at = e.target as Element
  // What's clickable itself does its own thing, and so does the whole cell around a check box or an icon.
  if (at.closest('a, button, input, select, textarea, label, summary') || at.closest('td')?.querySelector(':scope > input, :scope > button.icon')) return
  if (getSelection()?.toString()) return // the end of selecting text, not a click
  let row = at.closest('tbody tr')
  const second = row?.classList.contains('under') // a row's second line
  if (second) row = row!.previousElementSibling
  const main = row && [...row.children].find((c) => c.matches(MAIN))
  const target = main?.querySelector<HTMLElement>('a, button')
  // Under a button is what the button opened, such as a note: a click there reads it, not closes it.
  if (!target || (second && !(target instanceof HTMLAnchorElement))) return
  const aside = e.button === 1 || e.metaKey || e.ctrlKey || e.shiftKey
  if (target instanceof HTMLAnchorElement && aside) window.open(target.href, '_blank', 'noreferrer')
  else if (e.button === 0) target.click()
}

export function openRowsOnClick() {
  document.addEventListener('click', open)
  document.addEventListener('auxclick', open) // the middle button
}
