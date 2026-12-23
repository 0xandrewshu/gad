# Design

## Color

Every color of the page is a token in the `:root` block of `ui/src/main.css`, which holds its light
and dark values. Rules use the tokens, never a color of their own. Pick a token by what it means, not
by how it looks: two that match in one theme can differ in the other.

The page is neutral. Leaf is for what needs the user and for main actions (also the picked row, the
logo, the current tab and a plan's progress), amber is for warnings, and the rest of the color marks
state. A new or changed color keeps text at 4.5:1 or better on everything it sits on, a picked row
included, in both themes.

### Surfaces and text

| Token      | Means                              | Use it for                                                           |
|------------|------------------------------------|----------------------------------------------------------------------|
| `--bg`     | The page                           | The page, panels, the top bar, popups, dialogs and inputs            |
| `--side`   | A surface set back from the page   | Side columns, bands, cards, agents' boxes, bars and chips            |
| `--stripe` | Every other row of a table         | Table stripes only. It follows `--side`                              |
| `--code`   | Code, and a quiet fill             | Behind code and commands, plain tags, segmented controls             |
| `--line`   | A boundary                         | Borders, dividers, rules between rows, the empty part of a bar       |
| `--hover`  | Under the mouse                    | A faint leaf laid over what the pointer is on (see "States")        |
| `--pick`   | Picked, and a green box            | The picked row, section, option or filter. Also the boxes below      |
| `--ink`    | Text                               | Body text, headings and the current item                             |
| `--soft`   | Secondary text                     | Second lines, times, headings of columns, what's idle or not started |
| `--link`   | Something you can follow or choose | Links (underlined) and picked borders                                |

`--pick` also fills a few boxes on a plan's page and a request's: the note under the status, and the state of a task that can start or
is in progress. A menu with lines of help in it (`.menu.solid`) is a stronger green. It hangs from what opens it with no gap,
and the corners that meet are square. These go with the two:

| Token               | Use it for                                                        |
|---------------------|-------------------------------------------------------------------|
| `--pick-edge`       | The border of a `--pick` box                                      |
| `--on-pick`         | Icons and strong words on `--pick` or `--menu`                    |
| `--menu`            | The menu's fill                                                   |
| `--menu-edge`       | Its border, and the lines between its options                     |
| `--menu-hover`      | The option under the mouse                                        |
| `--soft-on-menu`    | Secondary text on it                                              |
| `--raised-on-menu`  | Highest and high on it: `--raised` is too faint there             |
| `--lowered-on-menu` | Low and lowest on it, for the same reason                         |
| `--plan-band`       | Neither: the surface behind a plan's or a request's header and tabs |

`--link` is the text's color, so a link needs its underline. A link that's a control (a tab, a
button, a card) is told apart by its shape instead.

### What needs the user

| Token             | Means                             | Use it for                                                            |
|-------------------|-----------------------------------|-----------------------------------------------------------------------|
| `--cta`           | Needs you, or the main action     | The fill of the banner, the main button, "Needs you" tags and counts  |
| `--cta-edge`      | That fill's edge                  | The border around `--cta`                                             |
| `--on-cta`        | Text on `--cta`                   | The only text color on `--cta`                                        |
| `--cta-button`    | A button on a `--cta` banner      | The button's fill and border                                          |
| `--on-cta-button` | Text on `--cta-button`            | That button's words                                                   |
| `--you`           | The mark of what needs you        | A status word or task icon on a plain surface, where a fill is no use |

Keep `--cta` scarce: a second one on a screen competes with what the user has to answer.

### State

| Token       | Means                        | Use it for                                                        |
|-------------|------------------------------|-------------------------------------------------------------------|
| `--run`     | An agent at work             | In-progress marks, the pulsing dot, the current step, busy tints  |
| `--done`    | Finished or fine             | Completed tasks and steps, passed checks. Quiet on purpose        |
| `--bad`     | Failed, removed or blocked   | Failed steps and bars, errors, a diff's removed text, a blocked task |
| `--bad-bg`  | Behind `--bad`               | The state of a blocked task                                       |
| `--warn`    | Look before you go on        | Warning text: a stale page, a failed request, a change to check   |
| `--warn-bg` | A warning's box              | Behind `--warn`, or behind a box that holds a warning             |
| `--added`   | New text                     | A diff's and a change's added text. Not for success: see `--done` |
| `--raised`  | Priority above medium        | Highest and high                                                  |
| `--lowered` | Priority below medium        | Low and lowest. Medium is `--soft`                                |

### One job each

| Token             | Use it for                                                                       |
|-------------------|----------------------------------------------------------------------------------|
| `--logo`          | The keycap's fill in the top bar                                                 |
| `--on-logo`       | The keycap's letters. The tab icon in `ui/index.html` copies both: change them together |
| `--focus`         | The ring around what the keyboard is on                                          |
| `--tab`           | The underline of the current tab                                                 |
| `--string`        | Code highlighting: strings and tag names                                         |
| `--fresh-tint`    | Behind what just changed: `--soft`, thinned by the rule that uses it             |
| `--share-tint`    | Behind a plan's progress, stronger as more is done                               |
| `--frame`         | Under a file's own page, which expects white in both themes                      |
| `--backdrop`      | Dimming the page behind a dialog                                                 |
| `--shadow`        | The shadow of a menu or a raised segment                                         |
| `--shadow-strong` | The shadow of a suggestion list                                                  |
| `--shadow-soft`   | The shadow of a drawer                                                           |

### A width that follows the theme

| Token         | Use it for                                   |
|---------------|----------------------------------------------|
| `--tab-width` | The width of the top bar's `--tab` underline |

## States

One rule for each, on every page.

| State          | Rule                                                                                     |
|----------------|------------------------------------------------------------------------------------------|
| Hover          | `--hover` over the whole box. A button's border also darkens to `--soft`                 |
| Picked         | `--pick` over the whole box, with `--weight-strong` text. A tab keeps its underline      |
| Keyboard focus | One ring: 2.5px of `--focus`, 2px outside the box                                        |
| Disabled       | 45% opacity and the not-allowed pointer                                                  |
| Just changed   | `--fresh-tint`: 35% in a time cell when new, fading in six steps. 21% on a sidebar item  |

- The main button brightens (`brightness(1.05)`) on hover and takes no tint. The dark button on a
  `--cta` banner brightens by 1.6, since 1.05 doesn't show on it.
- A text link keeps its underline rule and takes no tint.
- Where the box has a fill of its own, lay the hover over it
  (`background-image: linear-gradient(var(--hover), var(--hover))`), and never replace the fill.
- A disabled control takes no hover.
- An option's title is its picked text: the long text under it stays regular.
- A time cell's six steps end 15 minutes, 1 hour, 4 hours, 1 day, 2 days and 5 days after the change
  (`ui/src/time.ts`). Its second line is `--ink`, since `--soft` is too close to the tint.

## Typography

Every family, size, weight and line height of text is a token in the same `:root` block. Rules use
the tokens, never a value of their own: the one exception is the logo's `line-height` of 1, which
shapes the keycap. The tab icon in `ui/index.html` is an SVG on its own and can't use either.

### Families

| Token         | Face              | Use it for                                                 |
|---------------|-------------------|------------------------------------------------------------|
| `--font-text` | Commissioner      | Everything that isn't code                                 |
| `--font-code` | Google Sans Code  | Code, commands, paths, a log's details and the logo        |

Both are built into gad from `ui/public/fonts/`, beside their licenses, so the page fetches nothing
from another site. The files are Fontsource's variable `woff2` files, unchanged and split by the
characters they hold. Commissioner's are from `@fontsource-variable/commissioner` 5.3.1 (OFL-1.1);
it has no italic, so the browser slants the upright. A character none of them has comes from the
system's font: a new script needs its file and its `@font-face` rule in `main.css`.

### Sizes

Six, each about 1.15 times the one before. The body is `--text-md`.

| Token        | Size   | Use it for                                                                    |
|--------------|--------|-------------------------------------------------------------------------------|
| `--text-xs`  | 10.5px | Small tags and labels beside an item, the second line in a narrow sidebar row |
| `--text-sm`  | 11.5px | Sidebars, second lines, times, code, `<small>`                                |
| `--text-md`  | 13px   | Body text, tables, fields, buttons, and other `h3` and `h4`                   |
| `--text-lg`  | 15px   | A heading inside a section: a plan's `h3`, a dialog's                         |
| `--text-xl`  | 17px   | A section's heading (`h2`), a plan's title, a card's number                   |
| `--text-2xl` | 22.5px | A list page's title (`h1`)                                                    |

Code follows the text around it in the big headings (`h1 code`, `h2 code`) and inside `<small>`.

A table's column headings keep the table's size, and are told apart by `--soft` and the regular
weight.

### Weights and line heights

| Token              | Value | Use it for                                                      |
|--------------------|-------|-----------------------------------------------------------------|
| `--weight-regular` | 400   | Body text, column headings                                      |
| `--weight-strong`  | 600   | The current item, a button that's the main action, what's picked |
| `--weight-bold`    | 700   | Headings and `<b>`                                              |
| `--leading`        | 1.5   | Text                                                            |
| `--leading-tight`  | 1.3   | Headings, and short items that stack, such as a sidebar's       |

### `rem`

`--rem` (15px) is what `1rem` is. It sizes widths, and the margins too large for the spacing steps,
which didn't shrink with the text. Don't size text in `rem` or `em`.

## Spacing

Padding, margins and gaps come from seven steps of a 3px unit, tokens in the same `:root` block.

| Token       | Size  | Typical use                                      |
|-------------|-------|--------------------------------------------------|
| `--space-1` | 1.5px | Between stacked lines of one item                |
| `--space-2` | 3px   | Between an icon or a tag and its text            |
| `--space-3` | 6px   | Inside a small control, between close neighbors  |
| `--space-4` | 9px   | The common one: see the names below              |
| `--space-5` | 12px  | Between columns, the sides of a button           |
| `--space-6` | 18px  | The page's margin, a list's indent               |
| `--space-7` | 24px  | Between sections                                 |

Where a kind of space has a name, use the name, so that all of its kind change together:

| Token           | Step | Use it for                                  |
|-----------------|------|---------------------------------------------|
| `--pad-row`     | s4   | Above and below a row of a table or a list  |
| `--pad-control` | s3   | Above and below a button's or input's text  |
| `--pad-box`     | s4   | Inside a box, a dialog included             |
| `--gap-block`   | s4   | Between blocks: paragraphs, cards, messages |
| `--page-margin` | s6   | The page's margin                           |

A value of its own is right only where it's not rhythm:

- it lines two things up, such as a heading's `calc(var(--pad-box) + 1px)` under a band's text, or
  the negative margin that cancels a button's padding;
- it nudges an icon onto its text's line (a small `em` margin);
- it's a margin larger than `--space-7`: above an `h2`, or the room at a page's end.

## Corners

| Token         | Radius | Use it for                                             |
|---------------|--------|--------------------------------------------------------|
| `--radius-sm` | 4px    | Tags, code, and what you pick in a list                |
| `--radius-md` | 6px    | Buttons, inputs and boxes                              |
| `--radius-lg` | 6px    | Cards, menus, dialogs and bands                        |

`--radius-md` and `--radius-lg` are equal today. Keep choosing by meaning, so they can part again.

Tags aren't pills. The radii that aren't tokens are circles (`50%`: dots) and the ends of a thin bar
(`2px`).

## Components

The shared pieces of the page are components in `ui/src/components/`. Use them, not an element styled on its own:
`docs/frontend.md` says how they're built. Their looks come from the tokens above, through Tailwind's names for them:

| Tailwind's name                    | gad's token             |
|------------------------------------|-------------------------|
| `background`, `popover`            | `--bg`                  |
| `foreground`                       | `--ink`                 |
| `card`                             | `--side`                |
| `primary`, `primary-foreground`    | `--cta`, `--on-cta`     |
| `secondary`, `muted`               | `--code`                |
| `muted-foreground`                 | `--soft`                |
| `accent`                           | `--hover`               |
| `border`, `input`                  | `--line`                |
| `ring`                             | `--focus`               |
| `destructive`                      | `--bad`                 |
| `link`, `pick`, `run`, `done`, `cta-edge`, `cta-button`, `on-cta-button` | the token of the same name |
| `font-regular`, `font-strong`, `font-bold` | the three weights |
| `text-xs` to `text-2xl`, `rounded-sm` to `rounded-lg` | the sizes and corners of the same name |
| a step of spacing (`p-1`)          | 3px, `--space-2`: `p-2` is `--space-3`, `p-4` `--space-5`, `p-8` `--space-7` |

| Component                      | Use it for                                  | Its kinds, and their tokens                                                                                  |
|--------------------------------|---------------------------------------------|--------------------------------------------------------------------------------------------------------------|
| `Button` (`buttonLink()` for a link that looks like one) | An action                 | `default`: outlined in `--line`, `--hover` over it. `go`: the main action, `--cta` with `--cta-edge`. `submit`: outlined until there's something to send, then `go`'s. `text`: looks like a link, `--link`. `banner`: on a `--cta` banner, `--cta-button`. `bare`: its classes alone |
| `Tag`                          | A short label beside an item                | `plain` on `--code`; `you` (waits on the user) on `--cta`; `run` (an agent's work) in `--run`; `ok` (done) in `--done`; `quiet` in `--soft`, no fill; `server` on `--pick` in `--link`; `revoked`, struck through |
| `Input`, `Select`, `Textarea` (`Field.tsx`) | Text fields and menus          | One look: `--bg`, a line of `--line`, the text's colour, `--radius-md`. `FILTER` caps a filter's width     |
| `Dialog`                       | A choice that stops the page                | Over `--backdrop`, `--bg`, `--radius-lg`                                                                      |
| `Drawer`                       | A form or detail beside the page            | `--bg`, a line of `--line` on its left, `--shadow-soft`                                                       |
| `DataTable`, `Table`           | Rows of data, sortable, a page at a time    | Rows ruled in `--line` and striped in `--stripe`; a sorted heading in `--ink`. Cells and columns are still `main.css`'s |
