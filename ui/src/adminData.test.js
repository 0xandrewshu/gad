import assert from 'node:assert/strict'
import { test } from 'node:test'
import { adminTab } from './adminData.ts'

test("the Admin page's tab is in the address", () => {
  assert.equal(adminTab('/admin/activity'), 'activity')
  assert.equal(adminTab('/admin/configs'), 'configs')
  assert.equal(adminTab('/admin/logs'), 'logs')
  assert.equal(adminTab('/admin/nope'), undefined)
  assert.equal(adminTab('/'), undefined)
})
