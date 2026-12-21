# Frontend preferences

How tables and page layout should look and behave in `ui/`. Follow these for a new page or table, and
check the existing ones against them when one changes. Colors, type, spacing and corners are in [design.md](design.md).

## Layout

- A list page opens on its table. The form that makes a new item stays hidden until its button
  (`+ New plan`, `+ New request`) is clicked, and opens in a drawer on the right.
- Pages use the full width, and a page's two sidebars are the same width.
- Pages that show the same kind of thing look the same: a headed section and table for each group.
- A list page grouped by state, such as Plans and Requests, shows each group as a band (a shaded bar with
  its count and a line on what it means, `components/Band.tsx`) with its table indented under it. Sub-groups,
  such as the active plans', are smaller headings under their band. Every group folds with an arrow before its
  name, which carries `aria-expanded`, and a click anywhere on the heading's row does the same; what's folded is
  kept in the address, and a search opens every group.
- A group that's rarely wanted (closed plans, done and dropped requests) starts folded.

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
  belongs to, by the title up to its first colon. No description, number or type columns. The Requests
  table is the same, with a request's plans under its title, but keeps the number, which a request is called by.
- Links in these two tables (`titled`) are underlined only on hover.

### Pages

- Every table is shown a page at a time, with the same pager under it: how many rows there are, how many show at once
  (25, 50 or 100), and the other pages. With a single page it's only the count. No table gets a pager of its own kind,
  a "Show more" button or a note about paging.
- The pager stays at the window's bottom while its table goes on below it.
- A sort, a search and the filters work on every row, not only the page's, and go back to the first page. Rows that
  come or go while the page is open don't.
- The check box in a heading picks the page's rows. The bar over the picked rows then offers the rest of the table's.
- A link to a row opens the page it's on.

## In the code

| For                 | Use                                                                                  |
|---------------------|--------------------------------------------------------------------------------------|
| A table             | `components/DataTable.tsx`, which stripes and pages its rows. Not a `<table>` of your own |
| A long list         | Paged by the API, with `Table` in a `components/Paged.tsx`, as Activity and Logs are |
| Picking rows        | `components/PickPage.tsx`                                                            |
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
