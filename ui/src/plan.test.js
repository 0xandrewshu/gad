import assert from 'node:assert/strict'
import test from 'node:test'
import { sectionsOf, viewOf } from './plan.ts'

const section = (kind) => ({ kind, anchor: `section_${kind}`, html: '', after_html: '', entries: [], groups: [] })
const page = (kinds, more) => ({ intro_html: '<p>Do it.</p>', workspaces: [{ slug: 'studio_code-shop_main' }], sections: kinds.map(section), ...more })
const kinds = (p, view = 'summary') => sectionsOf(p, view).map((s) => s.kind)

test('the tasks’ descriptions and the log are in Details, and the rest in Summary', () => {
  const p = page(['task_list', '', 'background', 'breakdown', 'log', 'todos', 'blockers'])
  assert.deepEqual(kinds(p), ['objective', 'related', 'task_list', '', 'background', 'todos', 'workspaces'])
  assert.deepEqual(kinds(p, 'details'), ['breakdown', 'log'])
})

test('a plan with no objective and that nobody worked on has no sections for them', () => {
  assert.deepEqual(kinds(page(['task_list'], { intro_html: '', workspaces: [] })), ['related', 'task_list'])
})

test('an address opens the tab that has the place', () => {
  const p = page(['task_list', 'breakdown', 'log'])
  p.sections[1].html = '<h3 id="breakdown_task_1.1">Task 1.1</h3>'
  p.sections[2].html = '<h3 id="log_phase_1">Phase 1</h3><ul><li id="log_task_1.2">did it</li></ul>'
  for (const at of ['details', 'section_breakdown', 'section_log', 'breakdown_task_1.1', 'log_phase_1', 'log_task_1.2']) assert.equal(viewOf(p, at), 'details', at)
  for (const at of ['', 'summary', 'task_1.1', 'section_task_list', 'workspaces', 'breakdown_task_1', 'gone']) assert.equal(viewOf(p, at), 'summary', at)
})

test('a plan with nothing for Details opens on Summary', () => {
  assert.equal(viewOf(page(['task_list']), 'details'), 'summary')
})
