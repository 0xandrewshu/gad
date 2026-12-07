import { useEffect, useRef, useState } from 'react'
import { get, send } from './api'
import type { Page } from './plan'
import { closed, type Plan } from './planOrder'
import { requestPath } from './requestsData'

export type Action = 'close' | 'archive' | 'combine' | 'spin_off'

/** The bar under the filters once plans are picked: what can be asked of them. Update,
 * Archive and Close open the request form, filled in for that action; Combine and
 * Spin off keep their dialog, which names the new plan and picks the tasks. */
export function ActionBar({
  picked,
  clear,
  open,
  form,
}: {
  picked: Plan[]
  clear: () => void
  open: (a: Action) => void
  form: (action: string) => void
}) {
  const [why, setWhy] = useState(false)
  if (!picked.length) return null
  const repos = new Set(picked.map((p) => p.repo)).size
  const shut = picked.filter(closed).length
  if (shut > 0)
    return (
      <div className="action-bar" role="toolbar" aria-label="Ask about the plans you picked">
        <b>{picked.length} selected</b>
        {shut === picked.length ? (
          <button type="button" className="btn" onClick={() => form('Reopen')}>
            Reopen
          </button>
        ) : (
          <small role="status" className="soft">
            {shut} of them {shut === 1 ? 'is' : 'are'} closed: pick only closed plans to reopen them, or only open ones for the rest.
          </small>
        )}
        <button type="button" className="text" onClick={clear}>
          Clear
        </button>
      </div>
    )
  return (
    <div className="action-bar" role="toolbar" aria-label="Ask about the plans you picked">
      <b>{picked.length} selected</b>
      <button type="button" className="btn" onClick={() => form('Update')}>
        Update
      </button>
      <button type="button" className="btn" onClick={() => form('Archive')}>
        Archive
      </button>
      <button type="button" className="btn" onClick={() => form('Close')}>
        Close
      </button>
      {picked.length === 1 ? (
        <button type="button" className="btn" onClick={() => open('spin_off')}>
          Spin off tasks
        </button>
      ) : (
        <button type="button" className="btn" aria-disabled={repos > 1} onClick={() => (repos > 1 ? setWhy(true) : open('combine'))}>
          Combine
        </button>
      )}
      <button type="button" className="text" onClick={clear}>
        Clear
      </button>
      {repos > 1 && (
        <small role="status" className={why ? 'why' : 'soft'}>
          Plans from different repositories can't be combined.
        </small>
      )}
    </div>
  )
}

const WORDS: Record<Action, { verb: string; why: string; checks: string[]; ask: (n: number) => string }> = {
  close: {
    verb: 'Close',
    why: 'Its work is done. An agent checks it. Then gad records what was learned and marks it completed.',
    checks: [
      'Every task is done or dropped, and its code is on main',
      'No other plan waits on its tasks',
      'Code and docs that mention the plan become a to-do for a later PR',
      'No agent is working on it',
    ],
    ask: (n) => (n > 1 ? `Request ${n} closes` : 'Request close'),
  },
  archive: {
    verb: 'Archive',
    why: 'It stops unfinished. It keeps its open tasks and can be taken up again.',
    checks: ['No other plan waits on its tasks', "Work that's half done on a branch is named", 'No agent is working on it'],
    ask: (n) => (n > 1 ? `Request ${n} archives` : 'Request archive'),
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

/** The dialog that makes the requests: one for each plan to close or archive, one to combine, one to spin off. */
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
  const dialog = useRef<HTMLDialogElement>(null)
  const w = WORDS[action]
  const [checkOnly, setCheckOnly] = useState(false)
  const [note, setNote] = useState('')
  const [name, setName] = useState('')
  const [tasks, setTasks] = useState<Set<string>>(() => new Set())
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => dialog.current?.showModal(), [])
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
    <dialog ref={dialog} aria-labelledby="ask-title" onClose={close} className="ask">
      <h2 id="ask-title">{title}</h2>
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
          <input id="ask-name" className="wide" value={name} onChange={(e) => setName(e.target.value)} placeholder="Left empty, the agent names it" />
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
      <textarea id="ask-note" value={note} onChange={(e) => setNote(e.target.value)} />
      {error && <p className="failed">{error}</p>}
      <div className="actions">
        <button type="button" className="btn go" disabled={busy || (action === 'spin_off' && !tasks.size)} onClick={go}>
          {w.ask(n)}
        </button>
        <button type="button" className="btn" onClick={() => dialog.current?.close()}>
          Cancel
        </button>
      </div>
    </dialog>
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
