import { Fragment, useEffect, useState, type ReactNode } from 'react'
import { Input, Textarea } from './components/Field'
import { Button } from './components/Button'
import { Dialog } from './components/Dialog'
import { get, send, setPlanStatus } from './api'
import type { Page } from './plan'
import { actionBar, closed, type BarButton, type Plan } from './planOrder'
import { requestPath } from './requestsData'

export type Action = 'close' | 'combine' | 'spin_off'

/** The bar under the filters once plans are picked: what can be asked of them, in two groups
 *. Change state pauses or resumes them at once, and Close and
 * Reopen open the request form, filled in for that action; Manage tasks has Update, which does the same, and Combine
 * and Spin off, which keep their dialog, which names the new plan and picks the tasks. Closed plans can only be
 * reopened. tags edits the picked plans' tags, and priority sets their priority at once; closed plans keep theirs. Tags,
 * Priority, Pause and Resume are for any plan; the rest make a request, so they need plans without one already (). */
export function ActionBar({
  picked,
  rest,
  clear,
  open,
  form,
  pause,
  tags,
  priority,
}: {
  picked: Plan[]
  rest: ReactNode // offers the other pages, once a page is picked
  clear: () => void
  open: (a: Action) => void
  form: (action: string) => void
  pause: (to: 'paused' | 'active') => void
  tags: ReactNode
  priority: ReactNode
}) {
  const [why, setWhy] = useState(false)
  if (!picked.length) return null
  const repos = new Set(picked.map((p) => p.repo)).size
  const { state, note, tasks, asked } = actionBar(picked)
  const button: Record<BarButton, ReactNode> = {
    pause: <Button onClick={() => pause('paused')}>Pause</Button>,
    resume: <Button onClick={() => pause('active')}>Resume</Button>,
    close: <Button onClick={() => form('Close')}>Close</Button>,
    reopen: <Button onClick={() => form('Reopen')}>Reopen</Button>,
    update: <Button onClick={() => form('Update')}>Update</Button>,
    spin_off: <Button onClick={() => open('spin_off')}>Spin off tasks</Button>,
    combine: (
      <Button aria-disabled={repos > 1} onClick={() => (repos > 1 ? setWhy(true) : open('combine'))}>
        Combine
      </Button>
    ),
  }
  const each = (bs: BarButton[]) => bs.map((b) => <Fragment key={b}>{button[b]}</Fragment>)
  return (
    <div className="action-bar" role="toolbar" aria-label="Act on the plans you picked">
      <b>{picked.length} selected</b>
      {rest}
      {(state.length > 0 || note) && (
        <Group label="Change state">
          {each(state)}
          {note && (
            <small role="status" className="soft">
              {note}
            </small>
          )}
        </Group>
      )}
      {tasks.length > 0 && (
        <Group label="Manage tasks">
          {each(tasks)}
          {tasks.includes('combine') && repos > 1 && (
            <small role="status" className={why ? 'why' : 'soft'}>
              Plans from different repositories can't be combined.
            </small>
          )}
        </Group>
      )}
      <span className="divider" aria-hidden="true" />
      {tags}
      {!picked.some(closed) && priority}
      {asked && (
        <small role="status" className="soft">
          {asked}
        </small>
      )}
      <Button variant="text" className="ml-auto" onClick={clear}>
        Clear
      </Button>
    </div>
  )
}

/** A labelled group of the bar's buttons, after a divider. */
function Group({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <span className="divider" aria-hidden="true" />
      <span className="group" role="group" aria-label={label}>
        <span className="group-label" aria-hidden="true">
          {label}
        </span>
        {children}
      </span>
    </>
  )
}

/** Pauses or resumes each plan, and says which ones gad refused, if any. */
export async function changeStatus(plans: Plan[], to: 'paused' | 'active'): Promise<string[]> {
  const failed: string[] = []
  for (const p of plans) {
    try {
      await setPlanStatus(p.slug, to)
    } catch (err) {
      failed.push(`${p.title}: ${(err as Error).message}`)
    }
  }
  return failed
}

/** Asks before pausing plans with a task in progress: pausing doesn't stop the agent on it. */
export function PauseDialog({ picked, close, pause }: { picked: Plan[]; close: () => void; pause: () => Promise<void> }) {
  const busyOnes = picked.filter((p) => p.counts.in_progress > 0)
  const [working, setWorking] = useState<{ plan: Plan; tasks: string[] }[]>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    Promise.all(
      busyOnes.map((plan) =>
        get<Page>(`/api/plans/${encodeURIComponent(plan.slug)}`).then((page) => ({
          plan,
          tasks: page.phases.flatMap((ph) => ph.tasks.filter((t) => t.kind === 'task' && t.status === 'in_progress').map((t) => t.slug)),
        })),
      ),
    ).then(setWorking, (err: Error) => setError(err.message))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, for the plans picked when it opened
  }, [])
  const n = picked.length
  return (
    <Dialog kind="ask" title={n === 1 ? `Pause ${picked[0].title}?` : `Pause ${n} plans?`} close={close}>
      <p>{n === 1 ? 'It leaves' : 'They leave'} the Blockers page, and agents don’t start {n === 1 ? 'its' : 'their'} tasks. Their questions and comments still go to agents as usual.</p>
      {working?.map(({ plan, tasks }) => (
        <p key={plan.id} className="in-progress">
          {tasks.length === 1 ? 'Task' : 'Tasks'} {andList(tasks)}
          {n > 1 && ` of ${plan.title}`} {tasks.length === 1 ? 'is' : 'are'} in progress: {tasks.length === 1 ? 'its agent' : 'their agents'} can still finish {tasks.length === 1 ? 'it' : 'them'}.
        </p>
      ))}
      {!working && !error && <p className="soft">Looking up the tasks in progress…</p>}
      {error && <p className="failed">Can’t load the tasks in progress: {error}</p>}
      <div className="actions">
        <Button
          variant="go"
          disabled={busy}
          onClick={async () => {
            setBusy(true)
            await pause()
            setBusy(false)
          }}
        >
          Pause
        </Button>
        <Button onClick={close}>Cancel</Button>
      </div>
    </Dialog>
  )
}

/** "2.3", "2.3 and 2.4", "2.3, 2.4 and 3.1". */
const andList = (xs: string[]) => (xs.length < 2 ? (xs[0] ?? '') : `${xs.slice(0, -1).join(', ')} and ${xs.at(-1)}`)

const WORDS: Record<Action, { verb: string; why: string; checks: string[]; ask: (n: number) => string }> = {
  close: {
    verb: 'Close',
    why: 'It ends. An agent checks it: finished work is marked completed, and work that stopped is marked archived, keeping its open tasks.',
    checks: [
      'Whether every task is done or dropped (completed), or some stay open (archived)',
      'Finished work has its code on main; stopped work has why it stopped, written down',
      'No other plan waits on its tasks',
      'Code and docs that mention a finished plan become a to-do for a later PR',
      'No agent is working on it',
    ],
    ask: (n) => (n > 1 ? `Request ${n} closes` : 'Request close'),
  },
  combine: {
    verb: 'Combine',
    why: 'Their open tasks go into one new plan, and these plans are archived.',
    checks: [
      'No two tasks do the same thing, or contradict each other',
      "Tasks already done elsewhere aren't carried over",
      'Questions and blockers move with their tasks',
      'No agent is working on any of them',
    ],
    ask: () => 'Request combining',
  },
  spin_off: {
    verb: 'Spin off',
    why: 'The tasks you pick move to a new plan. This plan stays open and links to it.',
    checks: [
      "Nothing that stays behind waits on a task that moves, unless it's linked",
      "The two plans don't change the same files at the same time",
      'No agent is working on a task that moves',
    ],
    ask: () => 'Request spin-off',
  },
}

/** The dialog that makes the requests: one for each plan to close, one to combine, one to spin off. */
export function RequestDialog({
  action,
  picked,
  close,
  done,
}: {
  action: Action
  picked: Plan[]
  close: () => void
  done: (made: string[]) => void
}) {
  const w = WORDS[action]
  const [checkOnly, setCheckOnly] = useState(false)
  const [note, setNote] = useState('')
  const [name, setName] = useState('')
  const [tasks, setTasks] = useState<Set<string>>(() => new Set())
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const n = picked.length
  const title = `${w.verb}: ${n === 1 ? picked[0].title : `${n} plans`}`
  const named = action === 'combine' || action === 'spin_off'
  async function go() {
    setBusy(true)
    setError('')
    const base = {
      kind: action,
      check_only: checkOnly,
      body: note,
      ...(named && name.trim() ? { new_title: name.trim() } : {}),
    }
    const sets = action === 'combine' ? [picked.map((p) => p.slug)] : picked.map((p) => [p.slug])
    const made: string[] = []
    const failed: string[] = []
    for (const plans of sets) {
      try {
        const r = await send<{ request: { slug: string } }>('/api/requests', {
          ...base,
          plans,
          tasks: action === 'spin_off' ? [...tasks] : [],
        })
        made.push(r.request.slug)
      } catch (err) {
        failed.push(`${plans.join(', ')}: ${(err as Error).message}`)
      }
    }
    setBusy(false)
    if (failed.length) setError(failed.join('\n'))
    else done(made)
  }
  return (
    <Dialog kind="ask" title={title} close={close}>
      <p>{w.why}</p>
      {n > 1 && (
        <details open={n < 5}>
          <summary>The {n} plans</summary>
          <ul>
            {picked.map((p) => (
              <li key={p.id}>
                {p.title}{' '}
                <small className="soft">
                  {p.counts.done} of {p.counts.total}
                  {p.repo && `, ${p.repo.split('/').pop()}`}
                </small>
              </li>
            ))}
          </ul>
        </details>
      )}
      {named && (
        <>
          <h3>
            <label htmlFor="ask-name">Name of the new plan</label>
          </h3>
          <Input id="ask-name" className="w-full" value={name} onChange={(e) => setName(e.target.value)} placeholder="Left empty, the agent names it" />
        </>
      )}
      {action === 'spin_off' && <PickTasks slug={picked[0].slug} picked={tasks} set={setTasks} />}
      <h3>What the agent checks first</h3>
      <ul>
        {w.checks.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      <h3>Then</h3>
      <label className="opt">
        <input type="radio" name="then" checked={!checkOnly} onChange={() => setCheckOnly(false)} /> {w.verb} if there are no issues
        <small>
          With an issue that needs you, nothing changes until you've answered it
          {n > 1 && action !== 'combine' ? '. The other plans go ahead' : ''}. You can undo it afterwards.
        </small>
      </label>
      <label className="opt">
        <input type="radio" name="then" checked={checkOnly} onChange={() => setCheckOnly(true)} /> Only check, and show me what it would do
      </label>
      <h3>
        <label htmlFor="ask-note">
          Anything the agent should know? <small className="soft">Optional</small>
        </label>
      </h3>
      <Textarea id="ask-note" value={note} onChange={(e) => setNote(e.target.value)} />
      {error && <p className="failed">{error}</p>}
      <div className="actions">
        <Button variant="go" disabled={busy || (action === 'spin_off' && !tasks.size)} onClick={go}>
          {w.ask(n)}
        </Button>
        <Button onClick={close}>
          Cancel
        </Button>
      </div>
    </Dialog>
  )
}

/** The open tasks of the plan to spin off from, by phase: a phase's box picks all its tasks. */
function PickTasks({ slug, picked, set }: { slug: string; picked: Set<string>; set: (s: Set<string>) => void }) {
  const [page, setPage] = useState<Page>()
  const [error, setError] = useState('')
  useEffect(() => {
    get<Page>(`/api/plans/${encodeURIComponent(slug)}`).then(setPage, (err: Error) => setError(err.message))
  }, [slug])
  if (error) return <p className="failed">Can't load the plan's tasks: {error}</p>
  if (!page) return <p>Loading the tasks…</p>
  const phases = page.phases
    .map((ph) => ({
      ph,
      tasks: ph.tasks.filter((t) => t.kind === 'task' && t.status !== 'completed' && t.status !== 'skipped'),
    }))
    .filter((x) => x.tasks.length)
  const toggle = (slugs: string[], on: boolean) => {
    const next = new Set(picked)
    for (const s of slugs) {
      if (on) next.add(s)
      else next.delete(s)
    }
    set(next)
  }
  return (
    <>
      <h3>
        Tasks to move{' '}
        <small className="soft" role="status">
          {picked.size} {picked.size === 1 ? 'task' : 'tasks'}
        </small>
      </h3>
      <div className="tasks">
        {phases.map(({ ph, tasks }) => {
          const n = tasks.filter((t) => picked.has(t.slug)).length
          return (
            <div key={ph.slug}>
              <label>
                <input
                  type="checkbox"
                  checked={n === tasks.length}
                  ref={(el) => {
                    if (el) el.indeterminate = n > 0 && n < tasks.length
                  }}
                  onChange={(e) =>
                    toggle(
                      tasks.map((t) => t.slug),
                      e.target.checked,
                    )
                  }
                />{' '}
                <b>
                  Phase {ph.slug}: {ph.title}
                </b>
              </label>
              {tasks.map((t) => (
                <label key={t.slug} className="t">
                  <input type="checkbox" checked={picked.has(t.slug)} onChange={(e) => toggle([t.slug], e.target.checked)} /> {t.slug} {t.title}
                </label>
              ))}
            </div>
          )
        })}
        {!phases.length && <p>The plan has no open tasks to move.</p>}
      </div>
    </>
  )
}

/** Where the page goes once requests are made: the first of them. */
export const madePath = (made: string[]) => requestPath(made[0])
