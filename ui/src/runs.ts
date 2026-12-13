// Where an agent's work is, in the page's words: Queued, Writing, Reviewing,
// Rewriting and Ready, and no others. Writing is the first agent's work on something the user sent, and Reviewing a second
// agent reading it before the user does. No React here, so that Node's test runner can run it (runs.test.js).

import type { Batch, Page, Stage, Work } from './plan.ts'
import { clock, took } from './time.ts'

/** The live run on a question or an action, by its number, on any server or machine. */
export const workOn = (page: Page, task: string): Work | undefined => page.agent.work.find((w) => w.live && w.task === task)

/** The stage a live run is in. A filed question that no server has taken yet has none: it's queued. */
export const stageNow = (w: Work): Stage | undefined => w.stages.at(-1)

/** Where a live run is: "queued, 2 ahead", "writing", and since when, for a clock after it. */
export function stageText(w: Work): { text: string; since?: string } {
  const s = stageNow(w)
  switch (s?.stage) {
    case 'drafting':
      return { text: w.kind === 'review' ? 'going over your answer' : 'writing', since: s.started_at }
    case 'checking':
      return { text: 'reviewing', since: s.started_at }
    case 'rewriting':
      return { text: 'rewriting', since: s.started_at }
  }
  return { text: w.ahead > 0 ? `queued, ${w.ahead} ahead` : 'queued' }
}

/** "claude-opus-5-5" is "Opus 5.5". A name that isn't like that stays as it is. */
export function modelName(model: string): string {
  const [, family, version] = /^claude-([a-z]+)-(\d+(?:-\d{1,2})*)(?:-\d{8})?$/.exec(model) ?? []
  return family ? `${family[0].toUpperCase()}${family.slice(1)} ${version.replaceAll('-', '.')}` : model
}

/** One step of a run, as the page lists them. by is the model and effort, and time how long it took, '' for one that
 * goes on (it has a clock, from since) or hasn't begun. */
export type Step = { name: string; state: 'done' | 'failed' | 'now' | 'next'; time: string; since: string; by: string; note: string }

const DONE = { queued: 'Queued', drafting: 'Wrote', checking: 'Reviewed', rewriting: 'Rewrote' }
const NOW = { queued: 'Queued', drafting: 'Writing', checking: 'Reviewing', rewriting: 'Rewriting' }

/** A run's steps. While it goes on, its wait is left out, and with reviewer, the review that's next is there too. */
export function stepsOf(w: Work, reviewer: boolean): Step[] {
  const seen = new Set<string>()
  const steps = w.stages.flatMap((s): Step[] => {
    const live = w.live && !s.ended_at
    const own = s.stage === 'drafting' && w.kind === 'review'
    const again = seen.has(s.stage) ? ' again' : ''
    seen.add(s.stage)
    if (s.stage === 'queued' && (w.live || took(s.started_at, s.ended_at) === '0:00')) return []
    const bad = ['failed', 'stopped', 'changed', 'lost'].includes(s.outcome)
    return [
      {
        name: live ? (own ? 'Going over your answer' : NOW[s.stage]) : (bad ? { ...DONE, drafting: 'Writing', checking: 'Review', rewriting: 'Rewrite' }[s.stage] : own ? 'Went over your answer' : DONE[s.stage]) + again,
        state: live ? 'now' : bad ? 'failed' : 'done',
        time: live ? '' : took(s.started_at, s.ended_at),
        since: live ? s.started_at : '',
        by: [modelName(s.model), s.effort].filter(Boolean).join(', '),
        note: bad ? s.note : '',
      },
    ]
  })
  const now = w.live && stageNow(w)?.stage
  if (reviewer && (now === 'drafting' || now === 'rewriting')) steps.push({ name: 'Review', state: 'next', time: '', since: '', by: '', note: '' })
  return steps
}

/** What a run's review came to, in a line, and whether the user should know of it. The reason is in what the agent
 * wrote when something is still wrong, so it's only here when it was put right. '' for no review. */
export function reviewText(w: Work): { text: string; warn: boolean } {
  switch (w.review) {
    case 'passed':
      return { text: 'Reviewed: nothing to change', warn: false }
    case 'rewritten':
      return { text: `Reviewed and rewritten${w.kind === 'filed' ? ' before you saw it' : ''}${w.why && `. The review found: ${w.why}`}`, warn: false }
    case 'flagged':
      return { text: 'Reviewed: there’s still a problem after one rewrite', warn: true }
    case 'failed':
      return { text: 'Not reviewed', warn: true }
  }
  return { text: '', warn: false }
}

/** The run that left a comment. */
export const runThatLeft = (runs: Work[], comment: string): Work | undefined => (comment ? runs.find((w) => w.reply === comment) : undefined)

const LIVE = ['queued', 'drafting', 'checking', 'rewriting']
export const isGoing = (state: Batch['items'][number]['state']) => LIVE.includes(state)

/** How far a Submit's batch is: "2 of 5 ready", then what the others do, and once all are done, how it went. */
export function batchText(b: Batch): { ready: string; rest: string; after: string } {
  const n = (...states: string[]) => b.items.filter((x) => states.includes(x.state)).length
  const say = (count: number, what: string) => (count > 0 ? [`${count} ${what}`] : [])
  const rest = [
    ...say(n('rewriting'), 'rewriting'),
    ...say(n('checking'), 'reviewing'),
    ...say(n('drafting'), 'writing'),
    ...say(n('queued'), 'queued'),
    ...say(n('failed'), 'failed'),
    ...say(n('stopped'), 'stopped'),
    ...say(n('changed'), 'changed meanwhile'),
  ]
  const of = (review: string) => b.items.filter((x) => x.state === 'ready' && x.review === review).length
  const was = (count: number, what: string, whats: string) => (count === 0 ? [] : [`${count} ${count === 1 ? what : whats}`])
  const went = [...was(of('rewritten') + of('flagged'), 'was rewritten', 'were rewritten'), ...was(of('failed'), 'wasn’t reviewed', 'weren’t reviewed')]
  return {
    ready: `${n('ready')} of ${b.items.length} ready`,
    rest: rest.join(', '),
    after: b.ended_at ? [`Took ${clock((Date.parse(b.ended_at) - Date.parse(b.sent_at)) / 1000)}.`, went.length > 0 && `${went.join(', and ')}.`].filter(Boolean).join(' ') : '',
  }
}
