import { Pause } from 'lucide-react'
import { FILTER, Input, Select } from './components/Field'
import { useEffect, useRef, useState, type CSSProperties, type HTMLAttributes, type RefObject } from 'react'
import { Band, FoldToggle } from './components/Band'
import { LABEL, TURN } from './states'
import { Button } from './components/Button'
import { CopyIcon } from './components/CopyIcon'
import { LocalDay } from './components/LocalDay'
import { DataTable, type Column as TableColumn } from './components/DataTable'
import { PickPage, PickRest, usePicked, type Pick } from './components/PickPage'
import { Drawer } from './components/Drawer'
import { RequestDrawer } from './components/RequestDrawer'
import { Tag } from './components/Tag'
import { ActionBar, changeStatus, madePath, PauseDialog, RequestDialog, type Action } from './PlanActions'
import { editTags, setPlansPriority, useGet } from './api'
import { useNow } from './Agents'
import {
  closed,
  filterPlans,
  isOpen,
  machinesOf,
  nextSort,
  NO_FILTERS,
  percentDone,
  readFilters,
  readSort,
  sections,
  sortPlans,
  stateTags,
  tagsOf,
  toggleFold,
  workspaceName,
  workspacesOf,
  writeQuery,
  type Column,
  type Filters,
  type Plan,
  type Section,
  type Sort,
} from './planOrder'
import { lookupPrompt, startPrompt } from './needs'
import { RequestForm } from './RequestForm'
import { brief, dated, freshness, isoMinute } from './time'
import { requestPath } from './requestsData'
import { Stale } from './Stale'
import { PlanTags, TagFilter } from './TagFilter'
import { BulkTagEditor, RowTagEditor, type SaveTags } from './TagEditor'
import { inOrder, withTags } from './tagEdit'
import { BulkPriority, PriorityControl, PriorityCount, PriorityMark } from './Priority'
import { PRIORITIES, priorityLabel, type Priority } from './priority'
import { TopBar } from './TopBar'

type SavePriority = (slugs: string[], priority: Priority) => Promise<void>

export function Plans() {
  const { data, error, set, hold } = useGet<{ plans: Plan[] }>('/api/plans')
  // The list as it is now, for a save's answer to go into: a save started on an older list mustn't put that one back.
  const latest = useRef(data)
  useEffect(() => {
    latest.current = data
  })
  const [queue] = useState(inOrder)
  const saveTags: SaveTags = (body) => {
    const saving = queue(() => editTags(body))
    hold(saving)
    return saving.then((out) => {
      if (latest.current) {
        latest.current = { ...latest.current, plans: withTags(latest.current.plans, out.plans) }
        set(latest.current)
      }
      return out
    })
  }
  /** Sets the priority of some plans in one change, and shows it in the list. It throws the reason when gad refuses. */
  const savePriority: SavePriority = async (slugs, priority) => {
    const saving = queue(() => setPlansPriority(slugs, priority))
    hold(saving)
    const now = new Map((await saving).plans.map((p) => [p.slug, p.priority]))
    if (!latest.current) return
    latest.current = { ...latest.current, plans: latest.current.plans.map((p) => ({ ...p, priority: now.get(p.slug) ?? p.priority })) }
    set(latest.current)
  }
  return (
    <>
      <TopBar at="plans" />
      <main className="page">
        <PlanList plans={data?.plans} error={error} saveTags={saveTags} savePriority={savePriority} />
        {data && <Stale error={error} />}
      </main>
    </>
  )
}

/** Find, filter and group the plans, each section sorted the same way. All of it is kept in the address. */
function PlanList({ plans, error, saveTags, savePriority }: { plans?: Plan[]; error?: string; saveTags: SaveTags; savePriority: SavePriority }) {
  const [sort, setSort] = useState(() => readSort(location.search))
  const [filters, setFilters] = useState(() => readFilters(location.search))
  const { picked, setPicked, pick, rest, forget } = usePicked()
  const [asking, setAsking] = useState<Action>()
  const [pausing, setPausing] = useState(false) // asking before pausing plans with a task in progress
  const [refused, setRefused] = useState<string[]>([]) // the plans gad didn't pause or resume, and why
  const [form, setForm] = useState<{ action: string; plans: string[]; n: number }>()
  const [where, setWhere] = useState<string>() // the slug of the plan whose workspaces the drawer shows
  // The button the drawer was opened with, for the focus to go back to.
  const opener = useRef<HTMLElement>(null)
  function openForm(action: string, plans: string[]) {
    opener.current = document.activeElement as HTMLElement
    setWhere(undefined)
    setForm({ action, plans, n: Date.now() })
  }
  function showWorkspaces(p: Plan) {
    opener.current = document.activeElement as HTMLElement
    setForm(undefined)
    setWhere(p.slug)
  }
  const head = (
    <div className="list-head">
      <h1>Plans</h1>
      <Button variant="go" onClick={() => openForm('New plan', [])}>
        + New plan
      </Button>
      {plans && plans.length > 0 && (
        <label>
          Group by{' '}
          <Select className={FILTER} value={filters.group} onChange={(e) => change({ group: e.target.value as Filters['group'] })}>
            <option value="status">Status</option>
            <option value="repo">Repository</option>
            <option value="workspace">Workspace</option>
          </Select>
        </label>
      )}
    </div>
  )
  // In every state of the list, so + New plan works with no plans yet, and in the same place in each, so the form and
  // what's typed in it stay when the plans load.
  const drawer = (
    <RequestDrawer open={!!form} close={() => setForm(undefined)} opener={opener}>
      {form && <RequestForm key={form.n} plans={plans ?? []} action={form.action} picked={form.plans} made={(r) => location.assign(requestPath(r.slug))} autoFocus />}
    </RequestDrawer>
  )
  // Looked up in the list each time, so that what the list polls shows in the open drawer too.
  const shown = where === undefined ? undefined : plans?.find((p) => p.slug === where)
  const workspaces = shown && <WorkspacesDrawer p={shown} close={() => setWhere(undefined)} opener={opener} />
  return (
    <>
      {head}
      {!plans ? (
        error ? (
          <p role="alert">Can't load the plans: {error}</p>
        ) : (
          <p>Loading…</p>
        )
      ) : plans.length === 0 ? (
        <p>No plans yet.</p>
      ) : (
        list(plans)
      )}
      {drawer}
      {workspaces}
    </>
  )

  function show(s: Sort, f: Filters) {
    history.replaceState(null, '', writeQuery(s, f))
  }
  function change(to: Partial<Filters>) {
    const next = { ...filters, ...to }
    setFilters(next)
    forget()
    show(sort, next)
  }
  function sortBy(column: Column) {
    const next = nextSort(sort, column)
    setSort(next)
    show(next, filters)
  }

  function list(plans: Plan[]) {
    const repos = [...new Set(plans.map((p) => p.repo).filter((r) => r !== null))].sort()
    const chosen = plans.filter((p) => picked.has(p.slug))
    /** Pauses or resumes the picked plans; the list shows it once gad has, and the picks are cleared. */
    async function setStatus(to: 'paused' | 'active') {
      const failed = await changeStatus(chosen, to)
      setRefused(failed)
      setPausing(false)
      if (!failed.length) setPicked(new Set())
    }
    const shown = filterPlans(plans, filters)
    const filtered = filters.q || filters.repo || filters.workspace || filters.machine || filters.state || filters.priority || filters.review || filters.tags.length > 0
    const machines = machinesOf(plans)
    const tags = tagsOf(plans)
    function toggleTag(tag: string) {
      change({ tags: filters.tags.includes(tag) ? filters.tags.filter((t) => t !== tag) : [...filters.tags, tag] })
    }
    return (
      <>
        <div className="filters">
          <Input className={FILTER} type="search" placeholder="Find a plan" aria-label="Find a plan" value={filters.q} onChange={(e) => change({ q: e.target.value })} />
          <Select className={FILTER} aria-label="Repository" value={filters.repo} onChange={(e) => change({ repo: e.target.value })}>
            <option value="">All repositories</option>
            {repos.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </Select>
          <Select className={FILTER} aria-label="Workspace" value={filters.workspace} onChange={(e) => change({ workspace: e.target.value })}>
            <option value="">All workspaces</option>
            {workspacesOf(plans).map((w) => (
              <option key={w.slug} value={w.slug}>
                {workspaceName(w)}
              </option>
            ))}
          </Select>
          {machines.length > 0 && (
            <Select className={FILTER} aria-label="Machine" value={filters.machine} onChange={(e) => change({ machine: e.target.value })}>
              <option value="">All machines</option>
              {filters.machine && !machines.some((m) => m.id === filters.machine) && <option value={filters.machine}>Another machine</option>}
              {machines.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </Select>
          )}
          <Select className={FILTER} aria-label="State" value={filters.state} onChange={(e) => change({ state: e.target.value as Filters['state'] })}>
            <option value="">Any state</option>
            <optgroup label="Active">
              <option value="active">All active</option>
              <option value="you">Waiting on you</option>
              <option value="progress">In progress</option>
              <option value="finished">Finished, not closed</option>
            </optgroup>
            <optgroup label="Paused">
              <option value="paused">All paused</option>
            </optgroup>
            <optgroup label="Closed">
              <option value="closed">All closed</option>
            </optgroup>
          </Select>
          <Select className={FILTER} aria-label="Your review" value={filters.review} onChange={(e) => change({ review: e.target.value as Filters['review'] })}>
            <option value="">Any review</option>
            <option value="none">Not reviewed by you</option>
            <option value="changed">Changed since your review</option>
            <option value="current">Up to date with your review</option>
          </Select>
          <Select className={FILTER} aria-label="Priority" value={filters.priority} onChange={(e) => change({ priority: e.target.value as Filters['priority'] })}>
            <option value="">Any priority</option>
            {PRIORITIES.map((p) => (
              <option key={p} value={p}>
                {priorityLabel(p)}
              </option>
            ))}
          </Select>
          {(tags.length > 0 || filters.tags.length > 0) && <TagFilter all={tags} tags={filters.tags} tagMode={filters.tagMode} change={change} />}
          {filtered && (
            <Button variant="text" onClick={() => change(NO_FILTERS)}>
              Clear
            </Button>
          )}
          <span className="soft" role="status">
            {shown.length} {shown.length === 1 ? 'plan' : 'plans'}
          </span>
        </div>
        <ActionBar
          picked={chosen}
          rest={<PickRest rest={rest} pick={pick} />}
          tags={<BulkTagEditor plans={chosen} all={tags} save={saveTags} />}
          clear={() => setPicked(new Set())}
          open={setAsking}
          form={(action) => openForm(action, chosen.map((p) => p.slug))}
          pause={(to) => (to === 'paused' && chosen.some((p) => p.counts.in_progress > 0) ? setPausing(true) : setStatus(to))}
          priority={
            <BulkPriority
              of="the picked plans"
              values={chosen.map((c) => c.priority)}
              foot="Sets all the picked plans at once. Undo it on Activity."
              pick={(p) => {
                setRefused([])
                savePriority(chosen.map((c) => c.slug), p).catch((err: Error) => setRefused([`Priority not changed: ${err.message}`]))
              }}
            />
          }
        />
        {refused.length > 0 && (
          <p role="alert" className="failed">
            {refused.join('\n')}
          </p>
        )}
        {asking && <RequestDialog action={asking} picked={chosen} close={() => setAsking(undefined)} done={(made) => location.assign(madePath(made))} />}
        {pausing && <PauseDialog picked={chosen} close={() => setPausing(false)} pause={() => setStatus('paused')} />}
        {shown.length === 0 && (
          <p>
            No plans match.{' '}
            <Button variant="text" onClick={() => change(NO_FILTERS)}>
              Clear the filters
            </Button>
          </p>
        )}
        {sections(shown, filters.group, filters.workspace).map((s) => {
          const table = (of: Section) => (
            <PlanTable plans={sortPlans(of.plans, sort)} all={plans} sort={sort} sortBy={sortBy} picked={picked} pick={pick} group={of.title} filters={filters} toggleTag={toggleTag} tags={tags} saveTags={saveTags} savePriority={savePriority} showWorkspaces={showWorkspaces} />
          )
          if (filters.group !== 'status') {
            return (
              <section key={s.title + (s.directory ?? '')} aria-label={`${s.title} plans`}>
                <h2>
                  {s.title} {s.directory && <small className="soft">in <code>{s.directory}</code></small>} <span className="num">{s.plans.length}</span>
                </h2>
                {table(s)}
              </section>
            )
          }
          // Grouped by status: each state is a band, with its sub-states under it, and every one folds.
          // While searching every group is open, so the arrows give way to blanks that keep the titles in line.
          const fold = (key: string) => ({ open: isOpen(key, filters), onToggle: filters.q.trim() !== '' ? undefined : () => change(toggleFold(key, filters)) })
          return (
            <Band key={s.key} name={s.key} title={s.title} of="plans" count={s.plans.length} note={bandNote(s)} icon={<StateMark state={s.key} />} {...fold(s.key)}>
              {s.subs
                ? s.subs.map((sub) => (
                    <section key={sub.key} className="substate" aria-label={`${s.title}: ${sub.title}`}>
                      <h3>
                        <FoldToggle of={`${sub.title} plans`} {...fold(sub.key)} />
                        {sub.title} <span className="num">{sub.plans.length}</span>
                        {SUB_NOTES[sub.key] && <small className="soft">{SUB_NOTES[sub.key]}</small>}
                      </h3>
                      {isOpen(sub.key, filters) && table(sub)}
                    </section>
                  ))
                : table(s)}
            </Band>
          )
        })}
      </>
    )
  }
}

function PlanTable({ plans, all, sort, sortBy, picked, pick, group, filters, toggleTag, tags, saveTags, savePriority, showWorkspaces }: {
  plans: Plan[]
  all: Plan[]
  sort: Sort
  sortBy: (c: Column) => void
  picked: Set<string>
  pick: Pick
  group: string
  filters: Filters
  toggleTag: (tag: string) => void
  tags: { tag: string; count: number }[]
  saveTags: SaveTags
  savePriority: SavePriority
  showWorkspaces: (p: Plan) => void
}) {
  const now = useNow(60_000) // the cells' tint fades as time passes, even when no plan changes
  const columns: TableColumn<Plan, Column | 'pick' | 'repo' | 'actions'>[] = [
    {
      key: 'pick',
      label: (shown) => <PickPage of={group} shown={shown.map((p) => p.slug)} keys={plans.map((p) => p.slug)} picked={picked} pick={pick} />,
      cell: (p) => (
        <input
          type="checkbox"
          aria-label={`Select ${p.title}`}
          checked={picked.has(p.slug)}
          onChange={(e) => pick([p.slug], e.target.checked)}
        />
      ),
    },
    {
      key: 'title',
      label: 'Title',
      sortable: true,
      primary: true,
      cell: (p) => (
        <>
          <a href={`/plans/${encodeURIComponent(p.slug)}`}>{p.title}</a>
          {p.copy_of && <CopyOf slug={p.copy_of} all={all} />}
          <PlanTags tags={p.tags} picked={filters.tags} tagMode={filters.tagMode} toggle={toggleTag} edit={<RowTagEditor plan={p} all={tags} save={saveTags} />} />
          <div className="state-narrow">
            <StateTags p={p} />
          </div>
        </>
      ),
    },
    {
      key: 'priority',
      label: 'Priority',
      sortable: true,
      cell: (p) => (closed(p) ? <PriorityMark value={p.priority} /> : <PriorityControl value={p.priority} of={p.title} save={(to) => savePriority([p.slug], to)} />),
    },
    {
      key: 'repo',
      label: 'Repository, latest workspace',
      cell: (p) => (
        <>
          {p.repo ? <span title={p.repo}>{p.repo.split('/').pop()}</span> : <span className="soft">No repository</span>}
          <Where p={p} show={() => showWorkspaces(p)} />
        </>
      ),
    },
    {
      key: 'progress',
      label: 'Progress',
      sortable: true,
      cell: ({ counts }) =>
        counts.total ? (
          <>
            {percentDone(counts)}%
            <span className="sub">
              {counts.done} of {counts.total}
            </span>
          </>
        ) : (
          <span className="soft">No tasks</span>
        ),
      td: ({ counts }) => ({
        className: 'nowrap done-share',
        style: { '--share': percentDone(counts) ?? 0 } as CSSProperties,
        title: `${counts.completed} completed, ${counts.skipped} skipped`,
      }),
    },
    {
      key: 'review',
      label: <span title="When you last marked it reviewed, and the changes to its text since. Sorts by never reviewed, then the most changes since">Your review</span>,
      sortable: true,
      cell: (p) => <ReviewCell at={p.review?.human_at} changes={p.review?.changes_since_human} never="Not reviewed" />,
      td: () => ({ className: 'nowrap' }),
    },
    {
      key: 'ai_review',
      label: <span title="When an AI review last finished, and the changes to the plan's text since">AI review</span>,
      sortable: true,
      cell: (p) => <ReviewCell at={p.review?.ai_at} changes={p.review?.changes_since_ai} never="None" model={p.review?.ai_model} />,
      td: () => ({ className: 'nowrap' }),
    },
    {
      key: 'created',
      label: <span title={FRESH_KEY('was created')}>Created</span>,
      sortable: true,
      cell: (p) => (p.created_time ? <LocalDay time={p.created_time} /> : (p.created_at ?? <span className="soft">Unknown</span>)),
      // Only where the moment is known: a plan with just its day is from before gad kept the time, so long ago.
      td: (p) => freshTd(p.created_time, now),
    },
    {
      key: 'updated',
      label: <span title={FRESH_KEY('changed')}>Updated</span>,
      sortable: true,
      cell: (p) => <LocalDay time={p.updated_at} />,
      td: (p) => freshTd(p.updated_at, now),
    },
    { key: 'attention', label: <span title="Sorts by what waits on you: the most at highest priority first, then at high, then in all">Attention</span>, sortable: true, cell: (p) => <StateTags p={p} /> },
    {
      key: 'actions',
      label: 'Actions',
      // As on a plan's own page: only where there's work an agent could start on.
      cell: (p) => (
        <>
          {p.status === 'active' && p.counts.done < p.counts.total && <CopyIcon icon="play" text={startPrompt(p, location.origin)} label="Copy a prompt to start an agent" />}
          <CopyIcon icon="search" text={lookupPrompt(p, location.origin)} label="Copy a prompt to summarize this plan" />
        </>
      ),
    },
  ]
  return (
    <DataTable
      className="plans"
      of={['plan', 'plans']}
      view={Object.keys(NO_FILTERS).map((k) => filters[k as keyof typeof NO_FILTERS])} // not the folds, which are among them
      columns={columns}
      rows={plans}
      rowKey={(p) => p.id}
      rowProps={(p) => ({ className: picked.has(p.slug) ? 'on' : undefined })}
      sort={sort}
      onSort={(key) => sortBy(key as Column)} // only the sortable columns call it
    />
  )
}

/** A review's cell: when it was, and how many changes to the plan's text came after it. A review that never happened says
 * so: in the Your review column, where it's the user's to do, in bold. */
function ReviewCell({ at, changes = 0, never, model }: { at?: string | null; changes?: number; never: string; model?: string | null }) {
  if (!at) return <span className={never === 'None' ? 'soft' : 'review-none'}>{never}</span>
  return (
    <>
      <time dateTime={at} title={dated(at) + (model ? ` by ${model}` : '')}>
        {brief(at)}
      </time>
      <small className={changes > 0 ? 'sub review-behind' : 'sub'}>{changes > 0 ? `${changes} ${changes === 1 ? 'change' : 'changes'} since` : 'no changes since'}</small>
    </>
  )
}

/** A state's mark in its band: the pause bars for Paused. Active and Closed have none, so their sub-states' titles line
 * up with their own. */
const StateMark = ({ state }: { state: string }) => (state === 'paused' ? <Pause /> : null)

/** What a state's band says it means, with its sub-states' counts. */
function bandNote(s: Section): string {
  const counts = s.subs?.map((sub) => `${sub.plans.length} ${sub.title.charAt(0).toLowerCase()}${sub.title.slice(1)}`).join(', ')
  switch (s.key) {
    case 'active':
      return `Agents work on these.${counts ? ` ${counts}.` : ''}`
    case 'paused':
      return 'Not on the Blockers page, and agents don’t start their tasks. Pick one and choose Resume to put it back.'
    default:
      return 'Nobody works on these.'
  }
}

/** The line beside a sub-state's heading, when it needs one. */
const SUB_NOTES: Record<string, string> = { 'active.finished_not_closed': 'Every task is done or skipped: close it, or add work.' }

/** The latest workspace agents worked on it in: its folder, then the machine and how many others, which opens them all
 * in a drawer. Every row says something here ("0 workspaces"), so the rows are the same height. */
function Where({ p, show }: { p: Plan; show: () => void }) {
  const [latest] = p.workspaces
  if (!latest) return <small className="sub">0 workspaces</small>
  const more = p.workspaces.length - 1
  const on = [latest.machine ? `on ${latest.machine.name}` : 'on a machine gad doesn’t know', more > 0 && `+${more} ${more === 1 ? 'workspace' : 'workspaces'}`].filter(Boolean).join('. ')
  return (
    <>
      <code className="folder" title={`Last used ${isoMinute(latest.last_at)}, branch ${latest.branch ?? 'detached'}`}>
        {latest.directory}
      </code>
      <button type="button" className="link sub" aria-label={`Workspaces of ${p.title}: ${on}`} onClick={show}>
        {on}
      </button>
    </>
  )
}

/** Every workspace agents worked on a plan in, the latest first. */
function WorkspacesDrawer({ p, close, opener }: { p: Plan; close: () => void; opener: RefObject<HTMLElement | null> }) {
  const n = p.workspaces.length
  return (
    <Drawer open close={close} opener={opener} title="Workspaces" description={p.title} closeLabel="Close the workspaces">
      <p className="soft drawer-note">
        {n} {n === 1 ? 'workspace' : 'workspaces'}, the latest first. A workspace is a folder on a machine where an agent started or finished one of its tasks.
      </p>
      <ul className="workspaces">
        {p.workspaces.map((w, i) => (
          <li key={w.slug}>
            <div className="ws-head">
              <b>{w.machine?.name ?? 'A machine gad doesn’t know'}</b>
              {i === 0 && <span className="soft">Latest</span>}
            </div>
            <code>{w.directory}</code>
            <div className="soft">
              Branch <code>{w.branch ?? 'detached'}</code> · last used {isoMinute(w.last_at)}
            </div>
          </li>
        ))}
      </ul>
    </Drawer>
  )
}

/** "Copy of" the plan it was copied from, by its title when that's listed. */
function CopyOf({ slug, all }: { slug: string; all: Plan[] }) {
  const from = all.find((p) => p.slug === slug)
  return (
    <small className="sub">
      Copy of <a href={`/plans/${encodeURIComponent(slug)}`}>{from?.title ?? slug}</a>
    </small>
  )
}

/** What's going on in the plan, as tags. */
function StateTags({ p }: { p: Plan }) {
  const r = p.request
  const req = r && (
    <Tag key="request" href={requestPath(r.slug)} tone={r.status === 'review' ? 'run' : 'you'}>
      {KIND_WORD[r.kind] ?? r.kind}: {LABEL[TURN[r.status as keyof typeof TURN]].toLowerCase()}
    </Tag>
  )
  return [
    req,
    ...stateTags(p).map(({ text, tone, title, priority }) => (
      <Tag key={text} tone={tone} title={title}>
        {priority ? <PriorityCount value={priority}>{text}</PriorityCount> : text}
      </Tag>
    )),
  ]
}

/** A time's cell, tinted by how recent the time is (freshness in time.ts). */
function freshTd(at: string | null | undefined, now: number): HTMLAttributes<HTMLTableCellElement> {
  const fresh = at ? freshness(at, now) : undefined
  return fresh ? { className: 'nowrap fresh', style: { '--fresh': fresh } as CSSProperties } : { className: 'nowrap' }
}

/** What the colour behind a time's cell says, under its heading. */
const FRESH_KEY = (what: string) =>
  `The stronger the cell's tint, the more recently the plan ${what}: brightest within 15 minutes, a step lighter at 15 minutes, 1 hour, 4 hours, 1 day and 2 days, and none after 5 days.`

const KIND_WORD: Record<string, string> = { close: 'Close', archive: 'Archive', combine: 'Combine', spin_off: 'Spin off', review: 'Review', undo: 'Undo' }
