// What each task needs, and what the user's answers would let an agent start. No React here, so that
// Node's test runner can run it (needs.test.js).

import { isDone, taskHref, type Action, type Page, type Task, type WaitsOn } from './plan.ts'
import { byPriority, type Priority } from './priority.ts'

/** Where a task stands, for the user: a question is theirs unless something has to happen first. */
export type State = 'completed' | 'skipped' | 'in_progress' | 'you' | 'back' | 'filed' | 'ready' | 'blocked' | 'paused'

/** The states, in the order the summary counts them. */
export const STATE: Record<State, { label: string; count: string }> = {
  completed: { label: 'Completed', count: 'completed' },
  skipped: { label: 'Skipped', count: 'skipped' },
  in_progress: { label: 'In Progress', count: 'in progress' },
  you: { label: 'Ready for you', count: 'ready for you' },
  back: { label: 'With an agent', count: 'with an agent' }, // sent back
  filed: { label: 'Reviewing', count: 'being reviewed' }, // an agent reads it before the user is asked
  ready: { label: 'Can start', count: 'can start' },
  blocked: { label: 'Blocked', count: 'blocked' },
  paused: { label: 'Paused', count: 'paused' },
}

/** Whether a second agent is reading a question or an action that was just filed: it's the user's once that's done. */
export const isFiled = (b: { status: string; step: string }) => b.status === 'not_ready' && b.step === 'checking'

export function stateOf(t: Task): State {
  if (t.question && isFiled(t.question)) return 'filed'
  // An agent that failed hands the question back, with the reply kept.
  if (t.question?.status === 'open' && t.question.step === 'failed') return 'you'
  if (isDone(t) || t.status === 'paused') return t.status as State
  if (t.waits_on.length > 0 || t.status === 'blocked') return t.status === 'in_progress' ? 'in_progress' : 'blocked'
  if (t.question) return t.question.sent_back ? 'back' : 'you'
  return t.status === 'in_progress' ? 'in_progress' : 'ready'
}

/** Whether a question can't be answered yet. */
export const isWaiting = (t: Task) => ['blocked', 'paused'].includes(stateOf(t))

/** A state's name, for one task. */
export const labelOf = (t: Task) => (t.question?.status === 'ready' && stateOf(t) === 'back' ? 'Needs review' : STATE[stateOf(t)].label)

/** A line of text with links and formatting in it. */
export type Bit = string | { text?: string; html?: string; href?: string; title?: string }

/** The tasks of the Task List, and then what the user is asked. */
export const allTasks = (page: Page) => [...workOf(page), ...page.questions]
export const workOf = (page: Page) => page.phases.flatMap((p) => p.tasks)
export const findAction = (page: Page, id: string) => page.actions.find((a) => a.id === id)
export const findTask = (page: Page, slug: string) => allTasks(page).find((t) => t.slug === slug)

/** The address of a blocker in the Blockers tab. */
export const blockerHref = (key: string) => `#blockers-${key}`

/** "a, b and c", with each item a line of its own. */
export const list = (items: Bit[][]): Bit[] =>
  items.flatMap((item, i) => [...(i === 0 ? [] : [i === items.length - 1 ? ' and ' : ', ']), ...item])

const plural = (n: number, one: string, many = one + 's') => (n === 1 ? one : many)
const cap = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s)

/** The same line, starting with a capital. */
const capped = (bits: Bit[]): Bit[] => (typeof bits[0] === 'string' ? [cap(bits[0]), ...bits.slice(1)] : bits)

/** A title in the middle of a sentence: "Keep it?" is "keep it", and "gad" or "README" stay. */
export const inline = (title: string) => title.replace(/\?$/, '').replace(/^[A-Z](?=[a-z]+( |$))/, (c) => c.toLowerCase())

export const taskLink = (t: Task): Bit => ({ text: t.slug, href: taskHref(t), title: t.title })

/** "1.6 (sketch the migration)". */
export const named = (t: Task): Bit[] => [taskLink(t), ` (${inline(t.title)})`]

/** What an open blocker waits on, in a few words. */
const waitBit = (page: Page, w: WaitsOn): Bit => {
  const t = w.task ? findTask(page, w.task) : undefined
  if (t) return taskLink(t)
  return w.href ? { text: w.text, href: w.href } : { html: w.text_html }
}

/** What an open task waits for: "1.6 and 2.1", or with the tasks' titles. */
export const waitsFor = (page: Page, t: { waits_on: WaitsOn[] }, titles = false): Bit[] =>
  list(t.waits_on.map((w) => { const on = findTask(page, w.task); return titles && on ? named(on) : [waitBit(page, w)] }))

type Split = { answers: Task[]; asks: WaitsOn[]; rest: WaitsOn[] }

/** A task's open blockers: questions the user can answer now, actions they can do now, and the rest. */
function split(page: Page, waits: WaitsOn[]): Split {
  const s: Split = { answers: [], asks: [], rest: [] }
  for (const w of waits) {
    const t = w.task ? findTask(page, w.task) : undefined
    if (w.yours && !findAction(page, w.id)?.waits_on.length) s.asks.push(w)
    else if (t && stateOf(t) === 'you') s.answers.push(t)
    else s.rest.push(w)
  }
  return s
}

/** "your answers to 1.3 and 1.4", then what else, as parts of a sentence. */
function waitClauses(page: Page, waits: WaitsOn[]): Bit[][] {
  const { answers, asks, rest } = split(page, waits)
  const out: Bit[][] = []
  if (answers.length) out.push([`needs your ${plural(answers.length, 'answer')} to `, ...list(answers.map((t) => [taskLink(t)]))])
  if (asks.length) out.push(['needs you: ', ...list(asks.map((w) => [{ html: w.text_html, href: blockerHref(w.id) }]))])
  if (rest.length) out.push(['after ', ...list(rest.map((w) => [waitBit(page, w)]))])
  return out
}

const join = (clauses: Bit[][], by: string): Bit[] => clauses.flatMap((c, i) => (i === 0 ? c : [by, ...c]))

/** What a task needs before it can go on. Empty when it needs nothing, or is the user's to answer. */
export function needsOf(page: Page, t: Task): Bit[] {
  if (isDone(t)) return []
  const state = stateOf(t)
  if (state === 'back') return [{ changes: 'After an agent makes the changes', other: 'After an agent does what you asked' }[t.question!.sent_back as string] ?? 'After an agent clarifies it']
  if (state === 'you') return []
  if (state === 'filed') return ['After an agent reviews it']
  if (t.question && t.waits_on.length > 0) {
    const approval = t.question.options[0]?.key.toLowerCase() === 'approve'
    return [`Yours to ${approval ? 'approve' : 'answer'}, `, ...join(waitClauses(page, t.waits_on), '; ')]
  }
  return capped(join(waitClauses(page, t.waits_on), '; '))
}

/** Something in the Blockers tab. key is in its address: a question's number, or a blocker's ID. */
export type Blocker = Yours | Outside
export type Outside = { key: string; kind: 'outside'; waits: WaitsOn; holds: Task[] }
export type Yours = { key: string; kind: 'question'; task: Task; holds: Task[] } | { key: string; kind: 'ask'; waits: Action; holds: Task[] }

export type Blockers = {
  // Each with the highest priority first.
  you: Yours[] // questions and actions, with those answered, sent back or dropped
  later: Blocker[] // questions and actions that wait on something else first
  outside: Outside[] // another plan, a date, or anything else
  open: number // how many still hold something up, without the later ones
}

/** Everything that waits on the user or on something outside the plan. */
export function blockersOf(page: Page): Blockers {
  const out: Blockers = { you: [], later: [], outside: [], open: 0 }
  const tasks = allTasks(page)
  const asks: Yours[] = page.actions.map((a) => ({ key: a.id, kind: 'ask', waits: a, holds: tasks.filter((t) => a.holds.includes(t.slug)) }))
  const outside = new Map<string, Outside>()
  for (const t of tasks) {
    if (t.question) {
      const b: Yours = { key: t.slug, kind: 'question', task: t, holds: tasks.filter((x) => t.question!.holds.includes(x.slug)) }
      const state = stateOf(t)
      // One that waits can still be sent back, and then it's somebody's turn.
      if (isWaiting(t) && !t.question.sent_back) out.later.push(b)
      else out.you.push(b)
      if (state === 'you' || state === 'back' || t.question.status === 'ready' || (isWaiting(t) && t.question.sent_back)) out.open++
    }
    if (isDone(t)) continue
    for (const w of t.waits_on) {
      if (!w.task && !w.yours) {
        // Several tasks can wait on one thing. Each has its own row.
        const same = outside.get(w.kind + w.text)
        // The comments of every row show on the one blocker, whichever row they were written on.
        if (same) {
          same.holds.push(t)
          // Their rows can have different priorities, set from the CLI: the highest counts.
          if (byPriority(w.priority, same.waits.priority) < 0) same.waits = { ...same.waits, priority: w.priority }
          const had = new Set(same.waits.replies.map((c) => c.id))
          const more = w.replies.filter((c) => !had.has(c.id))
          if (more.length) same.waits = { ...same.waits, replies: [...same.waits.replies, ...more].sort((a, b) => a.created_at.localeCompare(b.created_at)) }
        } else outside.set(w.kind + w.text, { key: w.id, kind: 'outside', waits: w, holds: [t] })
      }
    }
  }
  const later = (b: Yours) => b.kind === 'ask' && b.waits.status === 'not_ready' && !isFiled(b.waits) // one that's being reviewed can be done already
  out.you.push(...asks.filter((b) => !later(b)))
  out.later.push(...asks.filter(later))
  out.outside.push(...outside.values())
  out.open += asks.filter((b) => isOpen(b) || isUnsent(b)).length + outside.size
  for (const bs of [out.you, out.later, out.outside]) bs.sort(highestFirst)
  return out
}

/** A blocker's own priority; undefined for another plan's question or action, which has it there. */
export const priorityOf = (b: Blocker) => (b.kind === 'question' ? b.task : b.waits).priority

const highestFirst = (a: Blocker, b: Blocker) => byPriority(priorityOf(a), priorityOf(b))

/** A task that others in the plan wait on. Their waits on it share one priority. */
export type Awaited = { id: string; task: Task; holds: Task[]; priority: Priority }

/** The tasks of the plan that other open tasks wait on, the highest first. */
export function awaitedOf(page: Page): Awaited[] {
  const out = new Map<string, Awaited>()
  for (const t of workOf(page)) {
    if (isDone(t)) continue
    for (const w of t.waits_on) {
      const on = w.kind === 'task' && w.task && w.priority ? findTask(page, w.task) : undefined
      if (!on) continue
      const had = out.get(on.slug)
      if (had) had.holds.push(t)
      else out.set(on.slug, { id: w.id, task: on, holds: [t], priority: w.priority! })
    }
  }
  return [...out.values()].sort((a, b) => byPriority(a.priority, b.priority))
}

/** Whether the user can answer b now. */
export const isOpen = (b: Blocker) => (b.kind === 'ask' && b.waits.status === 'open') || (b.kind === 'question' && stateOf(b.task) === 'you')

/** The stored state of a question or an action; undefined for a blocker outside the plan. */
export const storedStatus = (b: Blocker) => (b.kind === 'question' ? b.task.question?.status : b.kind === 'ask' ? b.waits.status : undefined)

/** Whether the user replied to b and hasn't sent it. */
export const isUnsent = (b: Blocker) => storedStatus(b) === 'ready'

/** The tasks that come after these ones, however far down the line, without them. */
export function tasksAfter(page: Page, first: Task[]): Task[] {
  const seen = new Set(first.map((t) => t.slug))
  const open = allTasks(page).filter((t) => !isDone(t))
  const after = (w: WaitsOn): boolean => (w.task ? seen.has(w.task) : w.yours && !!findAction(page, w.id)?.waits_on.some((x) => seen.has(x.task)))
  for (let found = true; found; ) {
    found = false
    for (const t of open) {
      if (!seen.has(t.slug) && t.waits_on.some(after)) {
        seen.add(t.slug)
        found = true
      }
    }
  }
  return open.filter((t) => seen.has(t.slug) && !first.includes(t))
}

/** What a task still needs once b is answered, in words. */
export function stillNeeds(page: Page, t: Task, b: Blocker): Bit[] {
  if (isDone(t)) return [STATE[stateOf(t)].label]
  const rest = t.waits_on.filter((w) => (b.kind === 'question' ? w.task !== b.key : w.id !== b.key))
  if (t.waits_on.length === 0) return [t.status === 'in_progress' ? 'Started' : t.question ? 'Yours to answer' : 'Can start']
  if (rest.length === 0) return [t.question ? 'Comes to you as soon as you answer this' : 'Can start as soon as you answer this']
  return capped(join(waitClauses(page, rest), '; ')).map((bit, i) => (i === 0 && typeof bit === 'string' ? `Also ${bit[0].toLowerCase()}${bit.slice(1)}` : bit))
}

/** Whether an agent can start anything, and the fewest answers that would free the next task. Empty for
 * a plan that isn't active, or where nothing waits on the user. */
export function headline(page: Page): Bit[] {
  if (page.status !== 'active') return []
  const tasks = allTasks(page)
  const { you } = blockersOf(page)
  const open = you.filter(isOpen)
  const back = tasks.filter((t) => stateOf(t) === 'back' && t.question?.status !== 'ready')
  const unsent = you.filter(isUnsent)
  const backLinks = list(back.map((t) => [{ text: t.slug, href: blockerHref(t.slug) }]))
  if (open.length === 0) {
    if (unsent.length > 0) {
      const links = list(unsent.map((b) => [{ text: b.kind === 'ask' ? b.waits.number : b.key, href: blockerHref(b.key) }]))
      return [`Your ${plural(unsent.length, 'reply', 'replies')} to `, ...links, ` ${plural(unsent.length, 'isn’t', 'aren’t')} sent yet. Send ${plural(unsent.length, 'it', 'them')} in Blockers.`]
    }
    return back.length === 0 ? [] : ['Nothing needs you right now. An agent has to rework ', ...backLinks, ' before you can answer.']
  }

  const ready = tasks.filter((t) => stateOf(t) === 'ready')
  const doing = tasks.filter((t) => stateOf(t) === 'in_progress' && !t.question)
  const some = (ts: Task[]) => {
    const shown = ts.slice(0, ts.length > 4 ? 3 : 4).map((t): Bit[] => [taskLink(t)])
    return list(ts.length > 4 ? [...shown, [`${ts.length - 3} more`]] : shown)
  }
  const now: Bit[] = []
  if (doing.length) now.push(`${plural(doing.length, 'An agent is', 'Agents are')} working on `, ...some(doing), '. ')
  if (ready.length) now.push('An agent can start ', ...some(ready), '. ')
  else if (back.length) now.push('An agent can rework ', ...backLinks, '. ')
  else if (!doing.length) now.push(open.some((b) => b.kind === 'question') ? 'No agent can start until you answer. ' : 'No agent can start without you. ')

  // The fewest answers, then the highest priority, then the order of the Task List.
  const next = tasks
    .filter((t) => !t.question && stateOf(t) === 'blocked' && t.waits_on.length > 0)
    .map((task) => ({ task, ...split(page, task.waits_on) }))
    .filter((n) => n.rest.length === 0)
    .sort((a, b) => a.answers.length + a.asks.length - (b.answers.length + b.asks.length) || byPriority(a.task.priority, b.task.priority))[0]
  if (!next) {
    const holds = open.some((b) => b.holds.some((t) => !isDone(t)))
    const your = plural(open.length, 'answer')
    return [...now, holds ? `Your ${your} won’t free a task yet: what ${plural(open.length, 'it holds', 'they hold')} up also waits on something else.` : `No task waits on your ${your}.`]
  }
  // An action is something to do, not something to say.
  const steps: Bit[][] = []
  if (next.answers.length) steps.push(['answer ', ...list(next.answers.map((t) => [{ text: t.slug, href: blockerHref(t.slug), title: t.title }]))])
  if (next.asks.length) steps.push(['settle ', ...list(next.asks.map((w) => ['“', { html: w.text_html, href: blockerHref(w.id) }, '”']))])
  const one = ready.length || doing.length || back.length ? 'the next task' : 'one'
  return [...now, `The shortest way to get ${one} going: `, ...join(steps, ', '), ', and ', ...named(next.task), ' can start.']
}

/** What "Copy prompt" copies, for a blocker that can't be submitted to an agent. It has to work in one that has never seen the plan. */
export function promptFor(page: Page, b: Exclude<Blocker, { kind: 'question' }>, note: string): string {
  const held = b.holds.map((t) => `${page.slug}:${t.slug} (${t.title})`).join(', ')
  const held1 = b.holds[0] && `${page.slug}:${b.holds[0].slug} (${b.holds[0].title})`
  const what = `"${b.waits.text}"${held1 ? `, which ${held1} waits ${b.kind === 'ask' ? 'on me for' : 'for'}` : b.kind === 'ask' ? ', which is for me to do' : ''}`
  const read = b.kind === 'ask' ? `Read it with \`gad blockers get ${page.slug}:${b.waits.number}\`` : `Read that task with \`gad tasks get ${page.slug}:${b.holds[0].slug}\``
  const steps =
    b.kind === 'outside'
      ? `4. Find out whether it has happened, and say how you know. If it hasn't, say what's still missing and who does it.
5. Say what you'd do and why: keep waiting, or change the plan so that it doesn't have to. Give an example of how that would work.`
      : `4. Go through what I have to do step by step: what each step changes, what can go wrong, and how hard it is to undo. If it's a choice, go through the options the same way.
5. Say what you'd do and why, and whether it's still needed.`
  return `${b.kind === 'outside' ? "A plan waits for something outside it, and I need you to explain it to me." : "I have something to do that a plan waits for, and I need you to explain it first."}

Blocker: ${what}
Plan: ${page.slug} (read it with \`gad plans get ${page.slug}\`)
Holds up: ${held || 'nothing in this plan'}
${note.trim() ? `\nWhat I wrote about it so far:\n${note.trim().replace(/^/gm, '> ')}\n` : ''}
${read}, then the plan, and any files and code the question relies on. Then explain it to me as someone who isn't familiar with this plan:

1. Start with what it is and why it came up, in a few plain sentences.
2. Check for unclear terminology, acronyms, and task or decision IDs. Define each one, and never use an ID without saying what it is.
3. Look for context the question takes for granted, such as how things work today, earlier decisions, or other plans and branches, and fill it in.
${steps}

Say so if something isn't written down, or if it no longer matches the code. Don't change any files, start the work or record an answer: I'll decide after we've talked.`
}

/** Where the plan is, for a prompt: the gad server whose page this is, which may be on another machine. The agent's own
 * gad has to talk to it, or it would read and write a different copy of the plan. */
const whereIsIt = (server: string) =>
  server
    ? `The plan is in the gad server at ${server}, which may be on another machine: it isn't a file in the repo. Check that your \`gad\` talks to that server (\`gad config show\` prints \`runtime.server_url\`; that address is the server's API, so its port isn't the page's, and a tunnel or another name for the same server is fine). On the machine that runs that server, \`runtime.server_url\` is blank and the shared database is the same one: that's fine too. If it uses another database or another server instead, stop and tell me, rather than work on a different copy of the plan.`
    : 'The plan is in the gad database, not a file in the repo.'

/** What "Copy prompt" in the Summary, and the play icon on the Plans page, copy: it starts an agent on the plan. server is
 * the address of the page it's copied from. */
export const startPrompt = ({ slug }: { slug: string }, server = '') => `Work on the plan \`${slug}\`. ${whereIsIt(server)}

1. Read the plan first (\`gad plans get ${slug}\`), above all its Task Update Workflow, and follow that as you go.
2. Run \`gad tasks next ${slug}\` for the task to do, and carry on with it if it has already been started. If another agent seems to be at work on it, ask me first.
3. Do that task, verify it as the plan says, and update the plan in gad. Then take the next one.
4. When you need a decision from me, don't wait and don't guess. File it as a blocker of the plan, of kind user_question, with the background, the options and your recommendation, make it hold up only the tasks that need it, and go on with the next task.
5. When there's no task left that you can do, stop, and tell me what's done and what waits on me.
`

/** What the magnifying glass on the Plans page copies. The user types their own words after it, so it ends open. */
export const lookupPrompt = ({ slug }: { slug: string }, server = '') =>
  `Look up the plan \`${slug}\` in Gad for context, and summarize its goal, its current state, and what's next. ${whereIsIt(server)} Read it with \`gad plans get ${slug}\` and \`gad tasks next --dry-run ${slug}\`. Don't change anything.\n\n`

/** What the user has picked and written that isn't saved yet, by blocker. editing is for an answer that
 * a click doesn't change until they ask for it. */
export type Drafts = Record<string, Draft | undefined>
// details is the text that goes with each option, by its key, and comment what's in the comment box.
export type Draft = { pick?: string; details?: Record<string, string | undefined>; comment?: string; editing?: boolean }

/** The drafts, without the picks for a blocker that changed: a pick is saved later than it's made, and
 * mustn't be saved as the answer to something the user hadn't read. What they wrote stays. */
export function dropPicks(drafts: Drafts, was: Page, now: Page): Drafts {
  const changed = (key: string) => versionOf(was, key) !== versionOf(now, key)
  return Object.fromEntries(Object.entries(drafts).map(([key, d]) => [key, d?.pick !== undefined && changed(key) ? { ...d, pick: undefined } : d]))
}

/** When a question, or a blocker outside the plan and what was asked of an agent about it, last changed. */
function versionOf(page: Page, key: string): string | undefined {
  const question = findTask(page, key)?.question
  if (question) return question.updated_at
  const action = findAction(page, key)
  if (action) return action.updated_at
  const w = allTasks(page).flatMap((t) => t.waits_on).find((w) => w.id === key)
  return w && `${w.updated_at} ${w.request?.updated_at ?? ''}`
}
