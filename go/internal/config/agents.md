- Work from the plans in gad, not from a list of your own. `gad plans list` names this repo's plans, and
  `gad tasks next <plan>` says what to work on.
- Begin each task with `gad tasks start <plan>:<number>`, before any work. It prints the task and the steps to take. When
  it's refused, do what it says: another agent may have the task.
- End it with `gad tasks finish <plan>:<number> --log "…"`, once you've checked the work and committed it.
