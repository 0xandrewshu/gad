import { useCallback, useEffect, useRef, useState } from 'react'
import { keepPlace } from './place'
import type { Undone } from './activityData'
import type { Page, PageAgent } from './plan'

/** A request that gad refused, with the plan as it is now when that's why. */
export class Refused extends Error {
  status: number
  page?: Page
  constructor(message: string, status: number, page?: Page) {
    super(message)
    this.status = status
    this.page = page
  }
}

async function request<T>(path: string, init: RequestInit): Promise<T> {
  const res = await fetch(path, init).catch((err: Error) => {
    if (init.signal?.aborted) throw err
    throw new Error("gad isn't answering. Is gad serve still running?")
  })
  if (!res.ok) {
    // gad answers {"error": "…"}; a proxy in between may not answer JSON at all.
    const body = await res.json().catch(() => null)
    throw new Refused(body?.error ?? `${res.status} ${res.statusText}`, res.status, body?.page)
  }
  return res.json()
}

export const get = <T>(path: string, signal?: AbortSignal) => request<T>(path, { signal })

const EVERY = 2000 // ms between checks for changes

/** Shows data that came from somewhere else than useGet's own checks:
 * - saved: what a save answered.
 * - loaded: path, loaded again. It's handled as what a check finds, so changed is called.
 * - part: the data as it was, with a part that isn't in the database, such as how far an agent is. */
export type SetData<T> = (data: T, how?: 'saved' | 'loaded' | 'part') => void

/** What GET path answered, kept up to date while the page can be seen: it asks gad for the version of its
 * data, and for path again when that differs. error is why the last try failed, and data is then the last
 * that worked. changed is called before newer data shows. set replaces the data with a newer answer, and
 * hold keeps what a check finds from showing until a save is over. copy is what's wrong with the copy in the plans repo. */
export function useGet<T>(path: string, changed?: (was: T, now: T) => void): { data?: T; error?: string; set: SetData<T>; hold: (save: Promise<unknown>) => void; copy?: string } {
  const [state, setState] = useState<{ data?: T; error?: string }>({})
  const [copy, setCopy] = useState('')
  // seen is the version data is from, or later; sets counts the calls of set, except for a part; saves is how
  // many are under way.
  const live = useRef<{ data?: T; seen?: string; sets: number; saves: number }>({ sets: 0, saves: 0 })
  const onChange = useRef(changed)
  useEffect(() => {
    onChange.current = changed
  })

  useEffect(() => {
    const abort = new AbortController()
    const { signal } = abort
    const l = live.current
    let busy = false
    async function check() {
      if (busy || document.hidden) return
      busy = true
      let version: string | undefined
      try {
        // The version first: a change between the two requests is then found by the next check.
        const now = await request<{ changes: string; copy: string }>('/api/version', { signal })
        version = now.changes
        setCopy(now.copy)
        if (version !== l.seen) {
          const sets = l.sets
          const now = await request<T>(path, { signal })
          if (signal.aborted || sets !== l.sets || l.saves > 0) return // set has newer data than this may be, or will
          const was = l.data
          l.data = now
          l.seen = version
          keepPlace(() => {
            if (was !== undefined) onChange.current?.(was, now)
            setState({ data: now })
          })
        } else setState((s) => (s.error && s.data ? { data: s.data } : s)) // gad answers again
      } catch (err) {
        if (signal.aborted) return
        // It's gone, so there's nothing to ask for until something changes.
        if (err instanceof Refused && err.status === 404) l.seen = version
        const error = (err as Error).message
        setState((s) => (s.error === error ? s : { data: s.data, error }))
      } finally {
        busy = false
      }
    }
    check()
    const timer = setInterval(check, EVERY)
    document.addEventListener('visibilitychange', check)
    return () => {
      abort.abort()
      clearInterval(timer)
      document.removeEventListener('visibilitychange', check)
      l.seen = undefined
    }
  }, [path])

  const set = useCallback<SetData<T>>((data, how = 'saved') => {
    const l = live.current
    const was = l.data
    l.data = data
    if (how !== 'part') {
      l.sets++
      l.seen = undefined // it can be older than the last check, so the next one loads it again
    }
    if (how !== 'loaded') return setState({ data })
    keepPlace(() => {
      if (was !== undefined) onChange.current?.(was, data)
      setState({ data })
    })
  }, [])
  const hold = useCallback((save: Promise<unknown>) => {
    const l = live.current
    const over = () => void l.saves--
    l.saves++
    save.then(over, over)
  }, [])
  return { ...state, copy, set, hold }
}

const post = <T>(slug: string, path: string, body: object) =>
  request<T>(`/api/plans/${encodeURIComponent(slug)}/${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })

/** Saves part of a plan, and returns the plan as it is afterwards. */
export const save = (slug: string, path: string, body: object) => post<Page>(slug, path, body)

/** Sends questions to agents. The ones that can't be sent are in refused: with take_over, one that another agent started on can be. */
export const submit = (slug: string, questions: { task: string; updated_at: string; take_over?: boolean }[]) =>
  post<{ page: Page; refused: { task: string; error: string }[] }>(slug, 'agent', { questions })

/** Stops the agent on one question, or all of the plan's. */
export const stop = (slug: string, task?: string) =>
  request<PageAgent>(`/api/plans/${encodeURIComponent(slug)}/agent${task ? `/${encodeURIComponent(task)}` : ''}`, { method: 'DELETE' })

/** Undoes the changes of some entries of the Activity page, or a session's; with dry_run, only says what would change. */
export const undo = (body: { changes?: string[]; session?: string; plan?: string; title?: string; dry_run: boolean }) =>
  request<Undone>('/api/undo', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })

/** Posts to gad's API outside a plan: the Requests page, and the Plans page's requests. */
export const send = <T>(path: string, body: object) =>
  request<T>(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
