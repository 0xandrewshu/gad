// GET /api/plans/{slug}: mdplan.Page in go/internal/mdplan/page.go, and a question's parts in
// question.go. Every *_html is safe to insert: the server turns a plan's own HTML into text.

export type Page = {
  slug: string
  title: string
  title_html: string
  status: string
  intro_html: string
  sections: Section[]
  phases: Phase[]
  artifacts: number
  agent: PageAgent
}

/** The agents that the page can start (go/api/agents.go). off is why it can't, and where is the other repo. */
export type PageAgent = { off: '' | 'not_installed' | 'no_checkout' | 'other_repo'; where: string; max: number; runs: Run[] }

/** An agent on a question, until it's done. Its reply is then in the question's thread. */
export type Run = {
  task: string
  state: 'waiting' | 'running' | 'stopped' | 'failed' | 'changed'
  started_at: string
  problem: '' | 'not_installed' | 'outdated' | 'not_logged_in' | 'usage_limit' | 'too_slow' | 'bad_reply' | 'failed' | 'stopped'
  detail: string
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
  kind: 'task' | 'decision'
  status: Status
  priority: 'high' | 'medium' | 'low'
  comments_html: string
  anchor: string
  breakdown: string[]
  log: string[]
  links_html: string
  waits_on: WaitsOn[]
  question: Question | null
}

/** An open blocker. task is the number of the task it waits on, when that's in this plan. */
export type WaitsOn = {
  id: string
  updated_at: string
  kind: 'task' | 'user' | 'date' | 'external'
  task: string
  text: string
  text_html: string
  href: string
  request: Request | null
}

/** The task that asks an agent to do something about a blocker outside the plan. The page makes it. */
export type Request = { task: string; updated_at: string; status: Status; option: string; note: string }

/** A decision's Design in parts, any of which may be empty. */
export type Question = {
  title_html: string
  updated_at: string
  sent_back: '' | 'clarify' | 'changes'
  sent_back_html: string
  submit: '' | 'clarify' | 'review' // what "Submit to agent" would ask about it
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

/** What the user or an agent wrote on a question, with the replies to it, oldest first. What the user
 * wrote some other way than on the page has no id and no times. */
export type Comment = {
  id: string
  kind: 'answer' | 'send_back' | 'rewrite' | 'review' | 'raised' | 'comment'
  verdict: '' | 'fine' | 'concern'
  actor: string
  body_html: string
  started_at: string
  created_at: string
  updated_at: string
  questions: string[] // those a review filed. On a raised one, the question whose review filed it
  replies: Comment[]
}

export type Option = { key: string; name_html: string; detail_html: string; cost_html: string; then_html: string }

export type Status = 'completed' | 'skipped' | 'in_progress' | 'blocked' | 'paused' | 'todo'

export const isDone = (t: Task) => t.status === 'completed' || t.status === 'skipped'

/** Where the plan describes the task: its Task Breakdown entry, else its Task List row. */
export const taskHref = (t: Task) => '#' + (t.breakdown[0] ?? t.anchor)
