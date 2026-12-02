# Seed swap calendar

Let members of a community garden list the seeds they can trade, and book a table at the monthly swap.

- **Created**: 2026-11-02
- **Origin**: (none) Started from a chat at the spring meeting.
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Design** ||||
| 1.1 | Pick the fields of a listing | ✅ Completed | High | |
| 1.2 | Sketch the calendar page | ✅ Completed | Medium | |
| 1.3 | Decide who may book a table | ⬜ TODO | High | |
|| **Phase 2: Build** ||||
| 2.1 | Store the listings | ⬜ TODO | Medium | Waits on 1.1 |
| 2.2 | Show the month | ⬜ TODO | Medium | Waits on 1.1-1.3 |
| 2.3 | Book a table | ⬜ TODO | Low | Waits on 8.1-8.4 |

## Project Background

The garden has about forty members. The swap happens on the first Saturday of each month, in the shed if it rains.

Listings are short: a seed, an amount and a note. Nobody pays.

## Task Breakdown

### Task 1.3 — Decide who may book a table

**Design**: Any member books a table. A guest asks a member to book it for them.
**Relevant files**: `docs/booking.md`
**Unknowns / risks**: The shed fits six tables.
**Verification**: The committee reads the rule and agrees.

### Task 2.2 — Show the month

**Design**: A grid of days, with a dot on each swap day.
**Verification**: The page shows November 2026 with a dot on the 7th.

## Work Log

### Task 1.1

- 2026-11-03: Done. A listing has a seed, an amount in packets and a note.

### Task 1.2

- 2026-11-04: Done. The mock is a plain month grid.

## Additional Notes

Seeds from the shed's own box are free to take without a listing.

## Future to-dos

When the user tells you to save a task for later (not in scope of this plan), add it here as a
checklist item.

- [ ] Send a reminder the day before a swap
  and name the tables that are booked
- [x] Print a sign for the shed door

  The sign says "Swap today" in large type.
