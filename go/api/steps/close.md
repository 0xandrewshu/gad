To close a plan that's finished, check:

1. **Every task is done or skipped.** A finished task's code has reached main (`gad tasks check <task>`): one finished on a
   branch that isn't merged is an issue. Finished work that isn't marked done gets its status.
2. **Nobody is on it.** An agent working on it now, or another plan that waits on its open work, is an issue.
3. **Tests worth adding**, from what the plan changed: each is a to-do in the plan, with the files.
4. **Work it put off** (Future to-dos, "later", "follow-up"): each is a to-do in the plan, unless one is there already.
5. **Code and docs that name the plan:** each one that relies on the plan's text is a to-do to put that context where it's
   used, with the file and line.
6. **Files it left behind** (scratch files, mockups, research that only it used): a to-do, or an issue when only the user
   can say whether to keep them.
7. **The parent plan,** from its Origin: a section there, `Child Plan: <title>`, with a summary, the design decisions and
   the gotchas. With no parent, or one that's closed already (it takes no changes), that section goes in the plan itself.

Then its status is completed. Its open questions can't be answered once it's closed.
