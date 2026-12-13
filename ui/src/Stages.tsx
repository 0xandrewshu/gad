import { Check, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import type { Batch, Work } from './plan'
import { batchText, reviewText, stepsOf, type Step } from './runs'
import { clock } from './time'

/** How long an agent has worked, and counting. */
export function Clock({ since }: { since: string }) {
  const [, tick] = useState(0)
  useEffect(() => {
    const timer = setInterval(() => tick((n) => n + 1), 1000)
    return () => clearInterval(timer)
  }, [])
  return <span className="clock">{clock(Math.max(0, (Date.now() - Date.parse(since)) / 1000))}</span>
}

/** The steps a run went through, each with its time, and the model and effort under it. */
export function Stages({ work, reviewer = false }: { work: Work; reviewer?: boolean }) {
  const steps = stepsOf(work, reviewer)
  return (
    steps.length > 0 && (
      <ul className="stages">
        {steps.map((s, i) => (
          <StepItem key={i} s={s} />
        ))}
      </ul>
    )
  )
}

const StepItem = ({ s }: { s: Step }) => (
  <li className={s.state} aria-current={s.state === 'now' ? 'step' : undefined}>
    {s.state === 'done' && <><Check /><span className="sr-only">done: </span></>}
    {s.state === 'failed' && <><X /><span className="sr-only">failed: </span></>}
    {s.name} {s.since ? <Clock since={s.since} /> : s.time}
    {s.by && <small>{s.by}</small>}
    {s.note && <small>{s.note}</small>}
  </li>
)

/** What a second agent's review of something did, as a line that opens to the run's steps. */
export function Reviewed({ work }: { work?: Work }) {
  const { text, warn } = work ? reviewText(work) : { text: '', warn: false }
  if (!work || !text) return null
  return (
    <details className={warn ? 'reviewed warn' : 'reviewed'}>
      <summary>{text}</summary>
      {work.first && <p>It was first asked as: “{work.first}”</p>}
      <Stages work={work} />
    </details>
  )
}

/** How far the last Submit is: a line and a bar, with a piece for each thing that was sent. */
export function BatchProgress({ batch, on }: { batch: Batch; on?: string }) {
  const { ready, rest, after } = batchText(batch)
  return (
    <>
      <p role="status">
        <b>{ready}</b>
        {rest && `, ${rest}`}
      </p>
      <div className="bar" aria-hidden="true">
        {batch.items.toSorted((a, b) => ORDER.indexOf(a.state) - ORDER.indexOf(b.state)).map((x) => (
          <i key={x.task} className={x.state} />
        ))}
      </div>
      <small>
        {after || (
          <>
            Sent <Clock since={batch.sent_at} /> ago{on && `, to ${on}`}
          </>
        )}
      </small>
    </>
  )
}
const ORDER = ['ready', 'failed', 'stopped', 'changed', 'checking', 'rewriting', 'drafting', 'queued']
