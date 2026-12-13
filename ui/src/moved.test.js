import assert from 'node:assert/strict'
import { test } from 'node:test'
import { movedTo } from './moved.ts'

test('addresses from before a page moved go to where it is now', () => {
  const moved = (address) => movedTo(new URL(address, 'http://localhost'))
  assert.equal(moved('/admin'), '/admin/activity')
  assert.equal(moved('/activity?who=user&plan=p'), '/admin/activity?who=user&plan=p')
  assert.equal(moved('/machines#m-a%20b'), '/admin/machines#m-a%20b')
  assert.equal(moved('/server'), '/admin/runtime')
  assert.equal(moved('/server?tab=logs'), '/admin/logs')
  assert.equal(moved('/inbox?group=plan&tags=ui'), '/blockers?group=plan&tags=ui')
  assert.equal(moved('/inbox?tab=tasks&sort=status&q=x'), '/blockers', "the tasks' filters aren't the blockers'")
  assert.equal(moved('/admin/logs'), undefined)
  assert.equal(moved('/blockers'), undefined)
})
