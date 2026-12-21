import assert from 'node:assert/strict'
import test from 'node:test'
import { activityPath, byDay, canUndo, changesOf, commandsOf, dayName, goesBack, readView, resumeCommand, sessionOf, writeView } from './activityData.ts'

const e = (id, { at = '2026-12-04T15:00:00', session = 'a', user = false, undone, command = 'sync push', changes } = {}) => ({
  id, kind: 'task', sentence: [{ text: id }], details: [], plan: { slug: 'p', title: 'P' }, start: at, end: at,
  changes: changes ?? [{ id: `c-${id}`, command, at }], undone, by_user: user, actor: user ? 'user' : 'agent', session: user ? 'human' : session,
})

test('the view in the address', () => {
  assert.deepEqual(readView(''), { who: '', kind: '', plan: '', repo: '', machine: '', as: 'timeline', tags: [], tagMode: 'only' })
  assert.equal(writeView(readView('?as=sessions')), '?as=sessions', 'one timeline is the default')
  assert.equal(writeView(readView('?who=nope&as=nope')), '')
  const v = readView('?who=user&kind=answer&plan=p&repo=r&machine=m1&tags=ui,cli&as=commands')
  assert.equal(writeView(v), '?who=user&kind=answer&plan=p&repo=r&machine=m1&tags=ui,cli&as=commands')
  assert.equal(activityPath(v, 2, 50), '/api/activity?who=user&kind=answer&plan=p&repo=r&tag=ui&tag=cli&machine=m1&page=2&size=50') // as is the page's
  const except = readView('?tags=ui&tag_mode=except')
  assert.equal(writeView(except), '?tags=ui&tag_mode=except')
  assert.equal(activityPath(except, 1, 25), '/api/activity?not_tag=ui&page=1&size=25')
  assert.equal(activityPath(readView(''), 1, 25), '/api/activity?page=1&size=25')
})

test('by day, then by session in the order each first shows', () => {
  const days = byDay([e('1', { session: 'a' }), e('2', { user: true }), e('3', { session: 'a' }), e('4', { at: '2026-12-03T09:00:00', session: 'a' })])
  assert.deepEqual(days.map((d) => [d.day, d.sessions.map((s) => `${s.key}: ${s.entries.map((x) => x.id).join(' ')}`)]), [
    ['2026-12-04', ['s:a: 1 3', 'you: 2']],
    ['2026-12-03', ['s:a: 4']],
  ])
  assert.equal(sessionOf({ ...e('5'), session: undefined }), 'a:agent')
})

test('day names', () => {
  const now = new Date('2026-12-04T10:00:00')
  assert.equal(dayName('2026-12-04', now), 'Today')
  assert.equal(dayName('2026-12-03', now), 'Yesterday')
  assert.match(dayName('2026-11-30', now), /2026/)
})

test('what an undo takes', () => {
  const entries = [e('1', { changes: [{ id: 'x2', command: 'tasks finish' }, { id: 'x1', command: 'tasks start' }] }), e('2', { undone: 'some' }), e('3', { command: 'baseline' })]
  assert.deepEqual(changesOf(entries), ['x2', 'x1'])
  assert.deepEqual(entries.map(canUndo), [true, false, false])
  assert.deepEqual(commandsOf(entries[0]), ['tasks start', 'tasks finish'])
})

test('lines of an undo, and resuming a session', () => {
  assert.equal(goesBack({ ref: 'p:1.2', op: 'update', fields: ['status', 'design'] }), 'p:1.2: status, design goes back')
  assert.equal(goesBack({ ref: 'p:1.3', op: 'update', fields: ['slug'], was: '1.4' }), 'p:1.3: slug goes back, as 1.4')
  assert.equal(goesBack({ ref: 'p:3.3', op: 'create' }), 'p:3.3 comes back')
  assert.equal(goesBack({ ref: 'p:3.4', op: 'delete' }), 'p:3.4 is removed')
  assert.equal(goesBack({ ref: 'note p:log_task_3.4', op: 'delete' }, 'p'), 'note log_task_3.4 is removed')
  assert.equal(resumeCommand({ session: 's1', directory: '~/code/my repo' }), "cd ~/'code/my repo' && claude --resume s1")
  assert.equal(resumeCommand({ session: 's1' }), 'claude --resume s1')
})
