# Frontend preferences

How tables and page layout should look and behave in `ui/`. Follow these for a new page or table, and
check the existing ones against them when one changes.

## Layout

- A list page opens on its table. The form that makes a new item stays hidden until its button
  (`+ New plan`, `+ New request`) is clicked, and opens in a drawer on the right.
- Pages use the full width, and a page's two sidebars are the same width.
- Pages that show the same kind of thing look the same: a headed section and table for each group.

## Tables

### Columns

- Give columns even widths, sized to what they hold. No column takes half the page while another
  wraps.
- Avoid wrapping, above all in a column of tags such as State: tags sit side by side, and a tag never
  breaks inside.
- Every column has a heading, including the actions column ("Actions").
- Common actions on a row are icons in the actions column, such as copying the prompt that starts an
  agent on a plan.

### Rows

- Keep row heights consistent. Show a row's second line on every row ("0 workspaces",
  "1 workspace"), not only when there's more than one.
- Alternate row colors, on every table.
- Hovering highlights the whole row.
- A click anywhere on a row opens it, where there's something to open. A check box, an icon or another
  link in the row does its own thing.

## In the code

| For                 | Use                                                                                  |
|---------------------|--------------------------------------------------------------------------------------|
| A table             | `components/DataTable.tsx`, which stripes its rows. Not a `<table>` of your own      |
| Opening a row       | `primary: true` on the column with the row's link (`rowClick.ts` does the rest)      |
| A column's width    | Its `c-<key>` class in `main.css`, not `nth-child`                                   |
| An icon action      | A button with the class `icon` and an `aria-label`, as in `components/CopyIcon.tsx`  |
| A button, a tag     | `components/Button.tsx`, `components/Tag.tsx`                                        |
| A new-item drawer   | `components/RequestDrawer.tsx`                                                       |
| A modal dialog      | `components/Dialog.tsx`                                                              |

Styling stays in `ui/src/main.css`, with Base UI (`@base-ui/react`) for behaviour: no second styling
system.

## Checking a change

Look at it in the browser, in light and dark, at a wide window and a narrow one. On a narrow window,
hide the least useful columns rather than squeezing the title.
