import { useEffect, useState } from 'react'
import type { Page, PageAgent } from './plan'

/** A request that gad refused, with the plan as it is now when that's why. */
export class Refused extends Error {
  page?: Page
  constructor(message: string, page?: Page) {
    super(message)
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
    throw new Refused(body?.error ?? `${res.status} ${res.statusText}`, body?.page)
  }
  return res.json()
}

export const get = <T>(path: string, signal?: AbortSignal) => request<T>(path, { signal })

/** What GET path answered, once it has, or why it failed. */
export function useGet<T>(path: string): { data?: T; error?: string } {
  const [state, setState] = useState<{ data?: T; error?: string }>({})
  useEffect(() => {
    const abort = new AbortController()
    request<T>(path, { signal: abort.signal }).then(
      (data) => setState({ data }),
      (err: Error) => {
        if (!abort.signal.aborted) setState({ error: err.message })
      },
    )
    return () => abort.abort()
  }, [path])
  return state
}

const post = <T>(slug: string, path: string, body: object) =>
  request<T>(`/api/plans/${encodeURIComponent(slug)}/${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })

/** Saves part of a plan, and returns the plan as it is afterwards. */
export const save = (slug: string, path: string, body: object) => post<Page>(slug, path, body)

/** Sends questions to agents. The ones that can't be sent are in refused. */
export const submit = (slug: string, questions: { task: string; updated_at: string }[]) =>
  post<{ page: Page; refused: { task: string; error: string }[] }>(slug, 'agent', { questions })

/** Stops the agent on one question, or all of the plan's. */
export const stop = (slug: string, task?: string) =>
  request<PageAgent>(`/api/plans/${encodeURIComponent(slug)}/agent${task ? `/${encodeURIComponent(task)}` : ''}`, { method: 'DELETE' })
