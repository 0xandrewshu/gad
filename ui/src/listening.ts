/** What GET /api/listeners says: the sessions that wait for what the page queues. */
/** scope global: it waits for every repo (repo is empty then); repo: for that repo only. */
export type Listener = { session: string; title: string; scope: 'global' | 'repo'; repo: string; directory: string; agent: string; seen_at: string }
export type Listening = { now: string; fresh_seconds: number; listeners: Listener[] }

/** How the indicator reads: listening (seen within fresh_seconds), quiet (older, up to a day), or none. */
export type Summary = { state: 'on' | 'quiet' | 'none'; text: string; title: string }

const ago = (secs: number) => (secs < 60 ? `${Math.max(secs, 0)} s ago` : secs < 3600 ? `${Math.floor(secs / 60)} min ago` : `${Math.floor(secs / 3600)} h ago`)

/** summarize says the state of the indicator, by the server's clock (`now`), not the browser's. */
export function summarize(l: Listening): Summary {
  const now = Date.parse(l.now)
  const age = (x: Listener) => Math.round((now - Date.parse(x.seen_at)) / 1000)
  const fresh = l.listeners.filter((x) => age(x) <= l.fresh_seconds)
  const where = (xs: Listener[]) => xs.map((x) => `${x.title}${x.scope === 'global' ? ', every repo' : ''} (${ago(age(x))})`).join('\n')
  if (fresh.length > 0) {
    return { state: 'on', text: `${fresh.length} ${fresh.length === 1 ? 'agent' : 'agents'} listening`, title: where(fresh) }
  }
  if (l.listeners.length > 0) {
    const newest = Math.min(...l.listeners.map(age))
    return { state: 'quiet', text: `Listener quiet ${ago(newest).replace(' ago', '')}`, title: `${where(l.listeners)}\nIts wait may have ended. Run /gad-respond in that terminal to listen again.` }
  }
  return { state: 'none', text: 'No agent listening', title: 'Your replies are saved and wait. Run gad respond in a terminal, or /gad-respond in an agent session, to pick them up. gad starts no agent for you.' }
}
