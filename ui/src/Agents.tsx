import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Button } from './components/Button'
import { stop, submit } from './api'
import type { Blockers } from './needs'
import type { Live } from './live'
import type { Batch, Run, Started, Task } from './plan'
import { SubmitButton } from './SubmitButton'
import { stageNow, stageText, workOn } from './runs'
import { BatchProgress, Clock, Stages } from './Stages'
import { isLive, problemText, sends, statusOf, statusText, stored, toSubmit } from './status'
import { when } from './time'

/** The time now, again every so often: for what changes as time passes. */
export function useNow(every = 15_000) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every)
    return () => clearInterval(timer)
  }, [every])
  return now
}

/** Text with `code` in it. */
export const Coded = ({ text }: { text: string }) => text.split('`').map((s, i) => (i % 2 ? <code key={i}>{s}</code> : s))

/** Stops the agent on one question, or all of them. */
export async function stopAgents(live: Live, task?: string) {
  const agent = await stop(live.page.slug, task)
  // One may have replied just before the stop, and others may have been sent since.
  await live.reload().catch(() => live.put({ ...live.latest(), agent }))
}

/** Right after the list of blockers: the agents at work, and the button that has them check or rewrite what was saved. */
export function Agents({ live, blockersOf }: { live: Live; blockersOf: (p: Live['page']) => Blockers }) {
  const { page } = live
  const [sending, setSending] = useState(false)
  const [error, setError] = useState('')
  const { off, where, runs } = page.agent
  const batch = useBatch(page)
  const blockers = blockersOf(page)
  const news = useNews(page, blockers)
  const { text } = sends(page, blockers)

  async function send() {
    setSending(true)
    setError('')
    try {
      // A comment is saved when its box is left, so the click on this button may have started that.
      if (!(await live.saved())) throw new Error('your last change isn’t saved yet. See the question')
      const now = live.latest()
      const questions = toSubmit(now, blockersOf(now)).map((b) => ({ task: stored(b).number, updated_at: stored(b).updated_at }))
      if (questions.length > 0) {
        const done = await submit(page.slug, questions)
        await live.reload().catch(() => live.put(done.page)) // an answer may have been saved since
        if (done.refused.length > 0) setError(done.refused.map((r) => `${r.task} wasn’t sent: ${r.error}.`).join(' '))
      }
    } catch (err) {
      setError(`Not sent: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setSending(false)
  }
  const halt = () => stopAgents(live).catch((err: Error) => setError(`Not stopped: ${err.message}`))

  let body: ReactNode
  if (off) {
    body = (
      <>
        <p>
          {off === 'turned_off' && (
            <>
              This server’s agents are turned off (<code>{where}</code>), and no client machine with this repo is polling.
            </>
          )}
          {off === 'not_installed' && (
            <>
              Asking an agent from here needs Claude Code, and <code>claude</code> isn’t on this machine’s PATH.
            </>
          )}
          {off === 'no_checkout' && (
            <>
              This server isn’t running in a git checkout (a background <code>gad daemon</code> starts in <code>/</code>), so it can’t start an agent in this plan’s code. Run <code>gad serve</code> in its repo, or update gad and restart the daemon, to ask one here.
            </>
          )}
          {off === 'other_repo' && (
            <>
              This plan is from another repo, <code>{where}</code>, with no checkout on this machine. An agent started here would read the wrong code. Check it out, or run <code>gad serve</code> where it is, to ask one.
            </>
          )}
        </p>
        <small>What you send waits for the next agent on this plan, which reviews it.</small>
        <SubmitButton className="mb-3 w-full" count={toSubmit(page, blockers).length} disabled={sending || toSubmit(page, blockers).length === 0} onClick={send} />
        {error && (
          <p className="failed" role="alert">
            {error}
          </p>
        )}
      </>
    )
  } else {
    // These two stop a whole batch, so they aren't only about one question.
    const machines = new Set(runs.filter(isLive).map((r) => r.machine))
    const on = machines.size === 1 ? [...machines][0] : '' // named when they're all on one
    const whole = runs.find((r) => r.problem === 'not_logged_in' || r.problem === 'usage_limit')
    const going = runs.filter(isLive).length
    body = (
      <>
        {batch && (
          <div className="batch">
            <BatchProgress batch={batch} on={on} />
            {going > 0 && (
              <Button variant="text" className="mt-1" onClick={halt}>
                {going === 1 ? 'Stop it' : going === batch.items.length ? 'Stop all' : `Stop the other ${going}`}
              </Button>
            )}
          </div>
        )}
        {whole && !runs.some(isLive) && (
          <p className="failed" role="alert">
            <Coded text={problemText(whole)} />
          </p>
        )}
        {error && (
          <p className="failed" role="alert">
            {error}
          </p>
        )}
        <SubmitButton className="mb-3 w-full" count={toSubmit(page, blockers).length} disabled={sending || toSubmit(page, blockers).length === 0} onClick={send} />
        <small>{text}</small>
      </>
    )
  }
  return (
    <section className="send" aria-labelledby="agents">
      <h3 id="agents">Agents</h3>
      {body}
      <div className="spoken" role="status">
        {news}
      </div>
    </section>
  )
}

/** The batch to show: one that agents work on, and once they're done, the same one until more is sent or the page is
 * loaded again. */
function useBatch(page: Live['page']): Batch | null {
  const { batch } = page.agent
  if (batch && !batch.ended_at) seen.add(batch.sent_at)
  return batch && seen.has(batch.sent_at) ? batch : null
}
const seen = new Set<string>() // by when it was sent: the panel is gone while another tab shows

/** Says how the questions stand whose agent just ended, for screen readers: the list shows it. */
function useNews(page: Live['page'], blockers: Blockers) {
  const live = page.agent.runs.filter(isLive).map((r) => r.task)
  const before = useRef(live)
  const [news, setNews] = useState('')
  useEffect(() => {
    const ended = before.current.filter((t) => !live.includes(t))
    before.current = live
    const now = blockers.you.filter((b) => ended.includes(b.key)).map((b) => `${b.key}: ${statusText(statusOf(page, b))}.`)
    if (now.length > 0) setNews(now.join(' '))
  }, [live.join()])
  return news
}

/** An agent in another session has the question. It may have stopped without a word, so the user can start another. */
export function StartedBox({ live, started: s, task }: { live: Live; started: Started; task: Task }) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState('')
  const { off } = live.page.agent
  async function start() {
    setSending(true)
    setError('')
    try {
      const done = await submit(live.page.slug, [{ task: s.task, updated_at: task.question!.updated_at, take_over: true }])
      await live.reload().catch(() => live.put(done.page))
      if (done.refused.length > 0) setError(`Not started: ${done.refused[0].error}.`)
    } catch (err) {
      setError(`Not started: ${(err as Error).message.replace(/\.$/, '')}.`)
    }
    setSending(false)
  }
  return (
    <div className="agent">
      <header>
        <b>An agent in another session started on this</b>
        <span>{when(s.started_at)}</span>
      </header>
      <p>
        {s.where && (
          <>
            It runs in <code>{s.where}</code>.{' '}
          </>
        )}
        It hasn’t finished. {!off && task.question!.submit ? 'If it has stopped, start another one. ' : ''}You can still answer the question yourself.
      </p>
      {!off && task.question!.submit && (
        <div className="actions">
          <Button disabled={sending} onClick={start}>
            Start another agent
          </Button>
        </div>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  )
}

/** Whether a run is shown as a line under the question's title, naming its machine, instead of in a box. */
export const onLine = (r?: Run) => !!r && (r.problem === 'machine' || (isLive(r) && !!r.machine))

/** Where a question's agent is, or why it came back from a client machine, under the question's title. */
export function MachineLine({ live, run: r }: { live: Live; run: Run }) {
  const [error, setError] = useState('')
  const name = <b>{r.machine}</b>
  const work = workOn(live.page, r.task)
  const now = work ? stageText(work) : { text: 'writing', since: r.started_at }
  // Stops this question's agent only: the button under the list of blockers stops them all.
  const halt = () => stopAgents(live, r.task).catch((err: Error) => setError(`Not stopped: ${err.message}`))
  return (
    <div className={`agent-status ${r.state === 'running' ? 'busy' : r.state === 'failed' ? 'failed' : ''}`} role="status">
      <span className="dot" aria-hidden="true" />
      <div>
        {r.state === 'running' ? (
          <>
            An agent is {now.text} on {name} · <Clock since={now.since ?? r.started_at} />
          </>
        ) : r.state === 'waiting' ? (
          <>
            Waiting for {name}
            {work && work.ahead > 0 && ` · ${work.ahead} ahead`}
          </>
        ) : (
          r.detail
        )}
        {r.note && <small className="sub">{r.note}</small>}
        {r.state === 'running' && work && <Stages work={work} />}
        {error && <small role="alert">{error}</small>}
      </div>
      {isLive(r) && <Button onClick={halt}>{r.state === 'running' ? 'Stop' : 'Don’t send this one'}</Button>}
    </div>
  )
}

/** What an agent is doing with a question, or why it didn't reply, under what the user wrote on it. */
export function RunBox({ live, run: r, back, waiting, other }: { live: Live; run: Run; back: boolean; waiting: boolean; other?: boolean }) {
  const [error, setError] = useState('')
  const halt = () => stopAgents(live, r.task).catch((err: Error) => setError(`Not stopped: ${err.message}`))
  const box = (title: string, body: ReactNode, { at, warn }: { at?: ReactNode; warn?: boolean } = {}) => (
    <div className={warn ? 'agent warn' : 'agent'}>
      <header>
        <b>{title}</b>
        {at && <span>{at}</span>}
      </header>
      {body}
      {error && <p role="alert">{error}</p>}
    </div>
  )
  const stopButton = (label: string) => (
    <div className="actions">
      <Button onClick={halt}>
        {label}
      </Button>
    </div>
  )
  const work = workOn(live.page, r.task)
  const kept = `${back ? 'It’s still sent back, with your comment.' : 'Your answer still counts.'} The button under the list of blockers asks again.`
  switch (r.state) {
    case 'running': {
      const stage = work && stageNow(work)?.stage
      const title =
        stage === 'checking'
          ? 'Another agent is reviewing the reply'
          : stage === 'rewriting'
            ? 'The agent is fixing its reply'
            : other
              ? 'An agent is doing what you asked'
              : back
                ? 'An agent is replying to you'
                : 'An agent is going over your answer'
      return box(
        title,
        <>
          {stage === 'rewriting' && work!.why && <p>The review found: {work!.why}</p>}
          {work ? <Stages work={work} reviewer={live.page.agent.reviewer} /> : <p className="soft">Writing <Clock since={r.started_at} /></p>}
          <p className="soft">{!back ? 'Work waits for this. Changing your answer stops the agent.' : waiting ? 'You can leave this page, and the agent goes on.' : 'Answering it yourself stops the agent.'}</p>
          {stopButton('Stop')}
        </>,
      )
    }
    case 'waiting': {
      const { max } = live.page.agent
      const ahead = work?.ahead ?? 0
      return box(
        'Waiting for an agent to be free',
        <>
          <p>
            {max === 1 ? '1 agent works' : `${max} agents work`} at a time{ahead > 0 && `, and ${ahead === 1 ? '1 item is' : `${ahead} items are`} ahead of this one`}.{!back && ' Work waits for this.'}
          </p>
          {stopButton('Don’t send this one')}
        </>,
      )
    }
    case 'stopped':
      return box('You stopped the agent', <p>{kept}</p>)
    case 'changed':
      return box(
        'This question changed while the agent worked',
        <p>Something else changed it first, so this agent’s reply wasn’t used. What you see above is how the question is now. If it’s still unclear, send it back again.</p>,
        { warn: true },
      )
    case 'failed':
      return box(
        back ? 'The agent didn’t reply' : 'Your answer wasn’t checked',
        <>
          <p>
            <Coded text={problemText(r)} />
          </p>
          <p>{kept}</p>
        </>,
        { warn: true },
      )
  }
}
