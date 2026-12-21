## Task Update Workflow

How to work on this plan. gad writes this section, the same in every plan; change the rest with gad's commands
(`gad help markdown`).

- **Next.** `gad tasks next <plan>` says what to work on.
- **Start.** Run `gad tasks start <plan>:1.1` before any work. It prints the task and the steps to take. If it's refused,
  do what it says: another agent may have the task.
- **Done means verified.** Finish a task only once its **Verification** has been run and passes, and the work is committed.
- **Finish.** `gad tasks finish <plan>:1.1 --log "…"` completes it with its Work Log entry: what changed, problems, design
  decisions, tradeoffs, and what was tried and failed ("Tried X: reverted, do not retry").
- **Keep going.** Start the next task without asking. Stop only when nothing is ready, or the next step needs a decision
  or action only the user can take: a product or UX choice with no approved mockup, real spend, a push, merge or deploy,
  production access, an infrastructure change, or anything destructive or hard to reverse. Fill small spec gaps with a
  sensible default, and say so in the Work Log.
- **Questions for the user,** and things only they can do, are blockers. File one before you ask
  (`gad blockers create --help`), holding up only the tasks that need it, and go on with the rest. Never answer one
  yourself.
- **This plan's Agent Instructions,** when it has them, come right after this section, and `gad tasks start` prints them
  too. Follow them: they add to these rules and the project's, or narrow them. They never approve what only the user can
  decide or do. Change them only when the user asks, sending their words with `--user-asked`.
