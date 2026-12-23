import assert from 'node:assert/strict'
import { test } from 'node:test'
import { machineHref, machineNames, machineState, onMachine, repoName } from './machinesData.ts'

const studio = { id: 'm1', name: 'studio' }
const travel = { id: 'm2', name: 'travel-mac' }

test('where, the machine first', () => {
  assert.equal(onMachine(studio, 'feat/x'), 'on studio, feat/x')
  assert.equal(onMachine(studio, null), 'on studio')
  assert.equal(onMachine(undefined, 'main'), 'main')
  assert.equal(onMachine(null, null), '')
})

test('the machines of some workspaces', () => {
  assert.equal(machineNames([{ machine: studio }, { machine: studio }]), 'studio')
  assert.equal(machineNames([{ machine: studio }, { machine: null }, { machine: travel }]), 'studio and travel-mac')
  assert.equal(machineNames([{ machine: studio }, { machine: travel }, { machine: { id: 'm3', name: 'box' } }]), 'studio, travel-mac and box')
  assert.equal(machineNames([{ machine: null }]), '')
})

test('a machine\'s state and link', () => {
  const m = { this_server: false, revoked_at: null, joined_at: '2026-12-02T00:00:00Z' }
  assert.deepEqual(machineState({ ...m, this_server: true }), { text: 'This server', tone: 'server' })
  assert.deepEqual(machineState(m), { text: 'Joined', tone: 'plain' })
  assert.deepEqual(machineState({ ...m, joined_at: null }), { text: 'Not joined', tone: 'plain' }) // the backfill's, say
  assert.deepEqual(machineState({ ...m, this_server: true, revoked_at: '2026-12-03T00:00:00Z' }).text, 'Revoked')
  assert.equal(machineHref({ id: 'a b', name: 'x' }), '/admin/machines#m-a%20b')
  assert.equal(repoName('github.com/acme/shop'), 'shop')
})
