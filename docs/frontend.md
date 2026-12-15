# Frontend preferences

How tables and page layout should look and behave in `ui/`. Follow these for a new page or table, and
check the existing ones against them when one changes. Colors, type, spacing and corners are in [design.md](design.md).

## Layout

- A list page opens on its table. The form that makes a new item stays hidden until its button
  (`+ New plan`, `+ New request`) is clicked, and opens in a drawer on the right.
- Pages use the full width, and a page's two sidebars are the same width.
- Pages that show the same kind of thing look the same: a headed section and table for each group.
- A list grouped in two levels, such as plans by state and then sub-state, shows each top group as a
  band (a shaded bar with its count and a line on what it means) and its sub-groups as smaller
  headings indented under it. Every group folds with an arrow before its name, which carries
  `aria-expanded`; what's folded is kept in the address, and a search opens every group.
- A group that's rarely wanted (closed plans) starts folded.

## Highlights

What hover, picked, focus, disabled and just changed look like is in [design.md](design.md), "States".

- Highlight an item (picked, hovered, or just changed) with a solid tint over its whole box, as the
  picked blocker in a Blockers tab's sidebar is. Not with a coloured bar on one edge, such as an inset
  left border.

## Tables

### Columns

- Give columns even widths, sized to what they hold. No column takes half the page while another
  wraps.
- Avoid wrapping, above all in a column of tags such as Attention: tags sit side by side, and a tag never
  breaks inside.
- Every column has a heading, including the actions column ("Actions").
- Common actions on a row are icons in the actions column, such as copying the prompt that starts an
  agent on a plan.

### Rows

- Keep row heights consistent. Show a row's second line on every row ("0 workspaces",
  "1 workspace"), not only when there's more than one.
- Alternate row colors, on every table, starting with the first row.
- Hovering highlights the whole row.
- A click anywhere on a row opens it, where there's something to open. A check box, an icon or another
  link in the row does its own thing.
- Show what's needed to pick a row, and leave the rest to the page it opens. A row of the Blockers
  table is its title on one line, cut short with the whole title as its tooltip, and under it what it
  belongs to, by the title up to its first colon. No description, number or type columns.
- Links in the Blockers table are underlined only on hover.

## In the code

| For                 | Use                                                                                  |
|---------------------|--------------------------------------------------------------------------------------|
| A table             | `components/DataTable.tsx`, which stripes its rows. Not a `<table>` of your own      |
| Opening a row       | `primary: true` on the column with the row's link (`rowClick.ts` does the rest)      |
| A column's width    | Its `c-<key>` class in `main.css`, not `nth-child`                                   |
| An icon           | One of [Lucide](https://lucide.dev)'s, from `lucide-react`. See below                |
| An icon action      | A button with the class `icon` and an `aria-label`, as in `components/CopyIcon.tsx`  |
| A button, a tag     | `components/Button.tsx`, `components/Tag.tsx`                                        |
| A new-item drawer   | `components/RequestDrawer.tsx`                                                       |
| A modal dialog      | `components/Dialog.tsx`                                                              |

Icons are never an emoji, a character such as ▾ or an SVG of your own. The ones several pages share, such as a
task's or a blocker's state, are in `components/icons.tsx`.

Styling stays in `ui/src/main.css`, with Base UI (`@base-ui/react`) for behaviour: no second styling
system.

## Checking a change

Look at it in the browser, in light and dark, at a wide window and a narrow one. On a narrow window,
hide the least useful columns rather than squeezing the title.
