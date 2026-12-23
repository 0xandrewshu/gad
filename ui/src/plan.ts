// GET /api/plans/{slug}: mdplan.Page in go/internal/mdplan/page.go, and a question's parts in
// question.go. Every *_html is safe to insert: the server turns a plan's own HTML into text.

import type { Priority } from './priority.ts'

/** When the user and an AI last reviewed a plan (RFC 3339, UTC; null if never), with the changes to its text since each:
 * 0 when that review never happened. Shown only: nothing waits on a review. */
export type PlanReview = {
  human_at: string | null
  changes_since_human: number
  ai_at: string | null
  ai_model: string | null
  changes_since_ai: number
}

export type Page = {
  id: string
  slug: string
  title: string
  title_html: string
  status: string
  tags?: string[] // left out when it has none
  priority: Priority
  origin_html: string // what the plan came from, with links; "" for nothing
  related_html: string
  head_html: string // what else the plan's header lists, or ""
  intro_html: string // the objective, and what else is above the first section
  sections: Section[]
  phases: Phase[]
  questions: Task[] // for the user, also the answered ones
  actions: Action[]
  artifacts: Artifact[]
  agent: PageAgent
  started: Started[]
  reviews: Work[] // the runs that ended, oldest first
  next: Next | null
  created_at: string | null // YYYY-MM-DD
  created_time: string | null // the moment, when gad knows it: from the plan's ID, if that's on created_at's day
  updated_at: string // when it or any of its rows last changed
  workspaces: PlanWorkspace[] // where agents worked on it, the latest first
  paused_at: string | null // when a paused plan was paused; null for one that isn't
  review?: PlanReview // when you and an AI last reviewed the plan; an older server leaves it out
}

/** A file or a web page of the plan (PageArtifact in go/internal/mdplan). away is a web page, and here is false for a file
 * that isn't in the server's checkout. */
export type Artifact = { label: string; title_html: string; kind: string; href: string; away: boolean; here: boolean; tasks: { slug: string; href: string }[] }

/** A machine that runs gad, by its name now (plan.Machine in go/internal/plan). */
export type Machine = { id: string; name: string }

/** A workspace that worked on a plan, and the machine it's on (ListedWorkspace in go/api/server.go). */
export type PlanWorkspace = { slug: string; host: string; machine: Machine | null; directory: string; branch: string | null; last_at: string }

/** The plan that a completed or archived one goes on in. same has what both ask of the user, by its key here. */
export type Next = { title: string; href: string; same: Record<string, { href: string; open: boolean }> }

/** A question that an agent in another session started on and hasn't finished. where is its checkout and branch, or ''. */
export type Started = { task: string; where: string; machine: Machine | null; started_at: string }

/** The agents that the page can start (go/api/agents.go). off is why it can't, and where the setting that turned them off, or the other repo. */
export type PageAgent = { off: '' | 'turned_off' | 'not_installed' | 'no_checkout' | 'other_repo'; where: string; max: number; reviewer: boolean; runs: Run[]; copied: string[]; work: Work[]; batch: Batch | null }

/** An agent on a question, until it's done. Its reply is then in the question's thread. */
export type Run = {
  task: string
  state: 'waiting' | 'running' | 'stopped' | 'failed' | 'changed'
  started_at: string
  problem: '' | 'not_installed' | 'outdated' | 'not_logged_in' | 'usage_limit' | 'too_slow' | 'bad_reply' | 'taken' | 'failed' | 'stopped' | 'machine'
  detail: string
  machine: string // where it runs or ran, "" unless client machines are in use
  note: string // a line about that
}

/** A stage of a run (PageStage in go/api/work.go). model and effort are '' while it's queued, ended_at and outcome while
 * it's live. */
export type Stage = {
  stage: 'queued' | 'drafting' | 'checking' | 'rewriting'
  model: string
  effort: string
  started_at: string
  ended_at: string
  outcome: '' | 'done' | 'passed' | 'flagged' | 'failed' | 'stopped' | 'changed' | 'lost'
  note: string // what a check found, or why the stage failed
}

/** What came of a second agent's look at what the first one wrote: flagged when it still found a problem in the end, and
 * '' when there was none. */
export type Review = '' | 'passed' | 'rewritten' | 'flagged' | 'failed'

/** A run on a question, an action or a request, with its stages, oldest first (PageWork in go/api/work.go). kind is filed
 * for a question that's read before the user is asked: until is when they're asked at the latest, and it has no stage
 * before a server takes it. review is as of now in a live one, and why what it found. reply is the comment that a run that ended left, or ''. */
export type Work = {
  task: string // a number, or for a request's: check or reply
  kind: 'clarify' | 'review' | 'other' | 'check' | 'reply' | 'filed'
  live: boolean
  ahead: number
  until: string
  stages: Stage[]
  review: Review
  why: string
  reply: string
  first: string // the title a filed one had before it was rewritten, or ''
}

/** What a Submit sent, and where each of it is (PageBatch in go/api/work.go). ended_at is '' while any is worked on. */
export type Batch = {
  sent_at: string
  ended_at: string
  items: { task: string; state: Stage['stage'] | 'ready' | 'failed' | 'stopped' | 'changed'; review: Review }[]
}

/** html leaves out the Task List's table, which is between html and after_html. */
export type Section = { anchor: string; title: string; kind: string; html: string; after_html: string; entries: Entry[]; groups: Group[] }
export type Entry = { anchor: string; title: string }
/** A phase's entries in Task Breakdown or the Work Log, by their anchors. */
export type Group = { anchor: string; title: string; entries: string[] }
export type Phase = { slug: string; title: string; title_html: string; tasks: Task[] }

export type Task = {
  slug: string
  title: string
  title_html: string
  kind: 'task' | 'question'
  status: Status
  priority: Priority
  comments_html: string
  anchor: string
  breakdown: string[]
  log: string[]
  links_html: string
  updated_at: string // when it last changed; a question's is its blocker's
  waits_on: WaitsOn[]
  question: Question | null
  worked_in: WorkedIn | null
}

/** Where a finished task was finished, or one in progress started. Older tasks have less. */
export type WorkedIn = {
  at: string
  session: string
  host: string
  directory: string
  branch: string | null
  commit: string | null
  machine?: Machine // left out when not known
}

/** An open blocker. task is the number of the task or question it waits on, when that's in this plan. */
export type WaitsOn = {
  id: string
  updated_at: string
  kind: 'task' | 'user_question' | 'user_action' | 'external'
  priority?: Priority // left out for another plan's question or action, and for what a question waits on
  yours: boolean // it's one of the page's actions
  task: string
  text: string
  text_html: string
  href: string
  request: Request | null
  replies: Comment[] // only an external blocker has any
}

/** Something only the user can do. While it's open, it's their turn once waits_on is empty. */
export type Action = {
  id: string
  updated_at: string
  asked_at: string // when it was filed
  number: string
  priority: Priority
  text: string
  text_html: string
  body_html: string // the steps to take
  files_html: string
  holds: string[]
  waits_on: WaitsOn[]
  state: 'open' | 'done' | 'dropped'
  status: BlockerStatus
  step: string
  submit: Submit
  sent_back: '' | 'other' // 'other' when the user picked "Something else instead", which leaves it open
  sent_back_html: string // their note
  done_at: string // when it was done or dropped
  resolved_at: string // when it was closed; "" while it's open
  outcome_html: string // how it went, or why nobody needs it anymore
  replies: Comment[]
}

/** The task that asks an agent to do something about a blocker outside the plan. The page makes it. */
export type Request = { task: string; updated_at: string; status: Status; option: string; note: string }

export type BlockerStatus = 'not_ready' | 'open' | 'ready' | 'review' | 'done' | 'dropped'
export type Submit = '' | 'clarify' | 'review' | 'changes' | 'other'

/** A question's text in parts, any of which may be empty. */
export type Question = {
  title_html: string
  updated_at: string
  asked_at: string // when the blocker was filed
  resolved_at: string // when it was closed; "" while it's open
  sent_back: '' | 'clarify' | 'changes' | 'other'
  sent_back_html: string
  status: BlockerStatus
  step: string
  submit: Submit // what Send does with it
  look_html: string // its linked files and web pages, as list items
  answer: { option: string; note: string } | null // null too when it was saved in other words than the page's
  background_html: string
  options: Option[]
  more_html: string
  recommended: string
  recommendation_html: string
  undo_html: string
  example_html: string
  see_also: { title: string; href: string; html: string }[]
  files_html: string
  holds: string[]
  replies: Comment[]
}

/** What the user or an agent wrote on a blocker, with the replies to it, oldest first. What the user
 * wrote some other way than on the page has no id and no times. */
export type Comment = {
  id: string
  kind: 'answer' | 'send_back' | 'rewrite' | 'review' | 'raised' | 'comment' | 'changed' | 'proposed' | 'unchanged' | 'undone' // undone: made by the page (withUndos), never stored
  verdict: '' | 'fine' | 'concern'
  actor: string
  body_html: string
  started_at: string
  created_at: string
  updated_at: string
  questions: string[] // those a review filed. On a raised one, the question whose review filed it
  replies: Comment[]
  sent_back: '' | 'clarify' | 'changes' | 'other' // a send-back's mark
  entry: ConvEntry | null // what a Conversation entry (changed, proposed, unchanged) is about
}

/** What a Conversation entry reports (ConvEntry in go/internal/mdplan): a change, or the request that keeps a
 * proposal, as it is now. */
export type ConvEntry = {
  what: '' | 'change' | 'proposal'
  id: string
  count: number // the changes it lists
  undone_at: string // a change taken back since; "" while it's in effect
  undone_by: string
  request: { slug: string; status: string; step: string; updated_at: string } | null
  elsewhere: boolean // a change made to it from the CLI, a terminal agent, a request's check or a reply on another blocker
}

export type Option = { key: string; name_html: string; detail_html: string; cost_html: string; then_html: string }

export type Status = 'completed' | 'skipped' | 'in_progress' | 'blocked' | 'paused' | 'todo'

/** A section that the page makes: it isn't one of the plan's text. */
const made = (kind: string, title: string): Section => ({ anchor: kind, title, kind, html: '', after_html: '', entries: [], groups: [] })

/** The tabs that show the plan itself. */
export type PlanView = 'summary' | 'details'

const isDetail = (s: Section) => s.kind === 'breakdown' || s.kind === 'log'

/** The address of the plan's Blockers section, which the Blockers tab shows instead. */
export const BLOCKERS_SECTION = 'section_blockers'

/** A tab's sections, in the order it shows them. Details has the Task Breakdown and the Work Log. Summary has the rest of the
 * plan, after its objective and the plans it's related to, and then where agents worked on it. */
export function sectionsOf(page: Page, view: PlanView): Section[] {
  if (view === 'details') return page.sections.filter(isDetail)
  return [
    ...(page.intro_html ? [made('objective', 'Objective')] : []),
    made('related', 'Related Plans'),
    ...page.sections.filter((s) => !isDetail(s) && s.anchor !== BLOCKERS_SECTION),
    ...(page.workspaces.length > 0 ? [made('workspaces', 'Workspaces')] : []),
  ]
}

/** The tab that has the place an address names: a task's description and its log are in Details, its row in Summary. */
export const viewOf = (page: Page, anchor: string): PlanView => {
  const details = sectionsOf(page, 'details')
  const has = (s: Section) => s.anchor === anchor || `${s.html}${s.after_html}`.includes(` id="${anchor}"`)
  return details.length > 0 && (anchor === 'details' || (anchor !== '' && details.some(has))) ? 'details' : 'summary'
}

/** Whether the plan is completed or archived. gad then takes no answers for it. A paused plan isn't: its answers go to
 * agents as on an active plan. */
export const isClosed = (page: Page) => page.status === 'completed' || page.status === 'archived'

/** Whether the plan is paused: set aside, still open. It isn't on the Blockers page and agents don't start its tasks, but its
 * questions go to agents as usual. */
export const isPaused = (page: Page) => page.status === 'paused'

/** Whether agents start the plan's tasks: not once it's paused or closed. */
export const isStartable = (page: Page) => !isPaused(page) && !isClosed(page)

export const isDone = (t: Task) => t.status === 'completed' || t.status === 'skipped'

/** Where the plan describes the task: its Task Breakdown entry, else its Task List row. A question is in the Blockers tab. */
export const taskHref = (t: Task) => '#' + (t.breakdown[0] ?? t.anchor)
