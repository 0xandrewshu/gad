import { useCallback, useEffect, useRef, useState } from 'react'
import { keepPlace } from './place'
import type { Undone } from './activityData'
import type { Page, PageAgent } from './plan'
import type { Priority } from './priority'
import type { RequestPage } from './requestsData'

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

// Where gad's API is: another port at the page's host name, which gad says in /config.json. '' is the page's own.
let base = ''

/** Reads where the API is. The page waits for it before it shows anything. */
export async function loadConfig() {
  try {
    const { api_port } = await (await fetch('/config.json')).json()
    if (api_port) base = `${location.protocol}//${location.hostname}:${api_port}`
  } catch {
    // No answer, or an older gad that has no config: its API is where the page is. The next call asks again.
  }
}

/** The address of one of gad's /api paths. */
export const apiURL = (path: string) => base + path

async function request<T>(path: string, init: RequestInit): Promise<T> {
  if (!base) await loadConfig()
  const res = await fetch(apiURL(path), init).catch((err: Error) => {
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
 * data, and for path again when that differs. A page opened in a background tab loads once there, so that its
 * tab has its title, and then waits to be seen. error is why the last try failed, and data is then the last
 * that worked. A null path asks for nothing. changed is called before newer data shows. set replaces the data with a newer answer, and
 * hold keeps what a check finds from showing until a save is over. */
export function useGet<T>(path: string | null, changed?: (was: T, now: T) => void): { data?: T; error?: string; set: SetData<T>; hold: (save: Promise<unknown>) => void } {
  const [state, setState] = useState<{ data?: T; error?: string }>({})
  // seen is the version data is from, or later; sets counts the calls of set, except for a part; saves is how
  // many are under way.
  const live = useRef<{ data?: T; seen?: string; sets: number; saves: number }>({ sets: 0, saves: 0 })
  const onChange = useRef(changed)
  useEffect(() => {
    onChange.current = changed
  })

  useEffect(() => {
    if (path === null) return
    const url = path // still a string in check, which runs later
    const abort = new AbortController()
    const { signal } = abort
    const l = live.current
    let busy = false
    async function check() {
      if (busy || (document.hidden && l.seen !== undefined)) return
      busy = true
      let version: string | undefined
      try {
        // The version first: a change between the two requests is then found by the next check.
        // With the pid: a restarted gad serve may serve the same data with other details (the Admin page's Runtime tab).
        const now = await request<{ changes: string; pid: number }>('/api/version', { signal })
        version = `${now.changes}:${now.pid}`
        if (version !== l.seen) {
          const sets = l.sets
          const now = await request<T>(url, { signal })
          if (signal.aborted || sets !== l.sets || l.saves > 0) return // set has newer data than this may be, or will
          const was = l.data
          l.seen = version
          // A change elsewhere in the database: what's shown stays, so the page doesn't draw it all again.
          if (was !== undefined && JSON.stringify(was) === JSON.stringify(now)) {
            setState((s) => (s.error ? { data: s.data } : s))
            return
          }
          l.data = now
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
  return { ...state, set, hold }
}

const post = <T>(slug: string, path: string, body: object) =>
  request<T>(`/api/plans/${encodeURIComponent(slug)}/${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })

/** Saves part of a plan, and returns the plan as it is afterwards. */
export const save = (slug: string, path: string, body: object) => post<Page>(slug, path, body)

/** Pauses a plan, or resumes a paused one, and returns it as it is afterwards. */
export const setPlanStatus = (slug: string, status: 'paused' | 'active') => post<Page>(slug, 'status', { status })

/** Ticks the user's review box on a plan (reviewed now) or clears it, and returns the plan as it is afterwards. */
export const setPlanReview = (slug: string, reviewed: boolean) => post<Page>(slug, 'review', { reviewed })

/** Changes a plan's priority, and returns the plan as it is afterwards. */
export const setPlanPriority = (slug: string, priority: Priority) => post<Page>(slug, 'priority', { priority })

/** Sets the priority of several plans in one change, and returns each one's. */
export const setPlansPriority = (plans: string[], priority: Priority) => send<{ plans: { slug: string; priority: Priority }[] }>('/api/plans/priority', { plans, priority })

/** Changes a task's priority, and returns the plan as it is afterwards. */
export const setTaskPriority = (slug: string, task: string, priority: Priority) => post<Page>(slug, `tasks/${encodeURIComponent(task)}/priority`, { priority })

/** Changes the priority of a blocker, by its ID or a question's or an action's number, and returns the plan as it is
 * afterwards. */
export const setBlockerPriority = (slug: string, blocker: string, priority: Priority) => post<Page>(slug, `blockers/${encodeURIComponent(blocker)}/priority`, { priority })

/** Changes a request's priority, open or finished, and returns the request as it is afterwards. */
export const setRequestPriority = (number: string, priority: Priority) => send<RequestPage>(`/api/requests/${encodeURIComponent(number)}/priority`, { priority })

/** Changes the priority of a request's blocker, by its number, and returns the request as it is afterwards. */
export const setRequestBlockerPriority = (number: string, blocker: string, priority: Priority) =>
  send<RequestPage>(`/api/requests/${encodeURIComponent(number)}/blockers/${encodeURIComponent(blocker)}/priority`, { priority })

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

/** Each plan's tags after a change of tags. */
export type Tagged = { plans: { slug: string; tags: string[] }[] }

/** Puts tags on plans and takes others off, in one change. */
export const editTags = (body: { plans: string[]; add?: string[]; remove?: string[] }) => send<Tagged>('/api/plans/tags', body)
