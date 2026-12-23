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
| An icon             | One of [Lucide](https://lucide.dev)'s, from `lucide-react`. See below                |
| An icon action      | A button with the class `icon` and an `aria-label`, as in `components/CopyIcon.tsx`  |
| A button, a tag     | `components/Button.tsx` (`buttonLink()` for a link), `components/Tag.tsx`             |
| A new-item drawer   | `components/RequestDrawer.tsx`                                                       |
| A modal dialog      | `components/Dialog.tsx`; `components/Drawer.tsx` for one beside the page             |
| A text field, a menu | `components/Field.tsx`: `Input`, `Select`, `Textarea`                               |
| A menu's option with help | `components/MenuOption.tsx`, in a `.menu.solid`                                |
| A code to copy      | `components/CopyText.tsx` (`CopyDialog.tsx` when the browser won't copy)             |
| A day in a table    | `components/LocalDay.tsx`: the day, with its time under it                           |

Icons are never an emoji, a character such as ▾ or an SVG of your own. The ones several pages share, such as a
task's or a blocker's state, are in `components/icons.tsx`.

Styling is moving from `ui/src/main.css` to Tailwind CSS and shadcn/ui, one component kind at a time, with Base UI
(`@base-ui/react`) for behaviour throughout. `ui/src/index.css` sets it up: gad's tokens are Tailwind's theme (`text-sm`
is `--text-sm`, `rounded-md` is `--radius-md`, `p-1` is 3px), and `main.css` sits in a layer below Tailwind's
utilities, without Tailwind's reset. Until its kind moves, style a component in `main.css`, and never mix the two on
one element: a moved element drops its old classes, and their rules leave `main.css` in the same commit.

- Tailwind reads only the folders listed by `@source` in `index.css`, so the page's own class names (`.contents`,
  `.hidden`) don't become utilities: add a folder when its components move.
- Moved so far, each in `ui/src/components/ui/`, and imported from the page's own file in `components/`:
  - buttons (`button.tsx`, from `Button.tsx`), and `buttonLink()` for a link that looks like one;
  - tags (`badge.tsx`, from `Tag.tsx`);
  - text fields, menus and text areas (`input.tsx`, from `Field.tsx`). Check boxes and radios are still `main.css`'s;
  - dialogs and drawers (`dialog.tsx` and `sheet.tsx`, from `Dialog.tsx` and `Drawer.tsx`). Their boxes are utilities. What's inside a dialog keeps
    `main.css`'s rules under `.dialog-undo` or `.dialog-ask`, a class that styles nothing of the box itself.
  - a table's sort headings (`table.tsx`, used by `DataTable.tsx`). Its cells, stripes, hover and columns stay
    `main.css`'s: the element rules style a plan's markdown tables too, and a page's rules for its columns and its
    picked rows override cells. Utilities sit in a layer above `main.css`, so a utility on a cell would beat each of
    those rules, whatever its selector: they can only move together, columns and all.
- Where a page placed a moved component by a rule such as `.send .btn`, it now gives it that utility
  (`className="mb-3 w-full"`). `index.css` lists each such utility in its `@source inline(...)`, since Tailwind doesn't
  read the page's files, and `utilities.test.js` fails on one it lacks.
- `npx shadcn@latest add <name>` copies a component into `ui/src/components/ui/` with shadcn's look, not gad's: edit
  it to `docs/design.md`'s sizes, hover, focus ring and corners before using it.

## Checking a change

Look at it in the browser, in light and dark, at a wide window and a narrow one. On a narrow window,
hide the least useful columns rather than squeezing the title.
