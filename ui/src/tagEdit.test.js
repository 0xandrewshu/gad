import assert from 'node:assert/strict'
import test from 'node:test'
import { asTag, changes, cycle, inOrder, picked, shareOf, shown, summary, tagProblem, withTags } from './tagEdit.ts'

test('the tag rule', () => {
  for (const ok of ['ui', 'batch-2', '9', 'a'.repeat(32)]) assert.equal(tagProblem(ok), '', ok)
  for (const bad of ['', '-ui', 'UI', 'two words', 'a'.repeat(33), 'ü']) assert.notEqual(tagProblem(bad), '', bad)
  assert.equal(asTag('  Batch-2 '), 'batch-2')
})

test('a tag is on all, some or none of the plans', () => {
  const plans = [{ tags: ['ui', 'cli'] }, { tags: ['ui'] }, {}]
  assert.deepEqual(['ui', 'cli', 'x'].map((t) => shareOf(plans, t)), ['some', 'some', 'none'])
  assert.equal(shareOf(plans.slice(0, 2), 'ui'), 'all')
})

test('a click cycles a tag through what it can be', () => {
  const walk = (share) => {
    const seen = []
    let p = {}
    for (let i = 0; i < 3; i++) {
      p = cycle(share, p, 't')
      seen.push(shown(share, p, 't'))
    }
    return seen
  }
  assert.deepEqual(walk('some'), ['all', 'none', 'some'])
  assert.deepEqual(walk('all'), ['none', 'all', 'none'])
  assert.deepEqual(walk('none'), ['all', 'none', 'all'])
  assert.deepEqual(cycle('all', { t: false }, 't'), {}, 'back as it was: nothing to apply')
})

test('a tag named as something every object has is a tag like any other', () => {
  assert.equal(picked({}, 'constructor'), undefined)
  assert.equal(shown('none', {}, 'constructor'), 'none')
  const on = cycle('none', {}, 'constructor')
  assert.equal(shown('none', on, 'constructor'), 'all')
  assert.deepEqual(changes(on), { add: ['constructor'], remove: [] })
})

test('saves run one at a time, in order, and one that fails doesn’t stop the next', async () => {
  const queue = inOrder()
  const log = []
  const save = (name, ms, fails) => () => {
    log.push(`${name} starts`)
    return new Promise((ok, no) =>
      setTimeout(() => {
        log.push(`${name} ends`)
        if (fails) no(new Error(name))
        else ok(name)
      }, ms),
    )
  }
  const [a, b, c] = await Promise.allSettled([queue(save('a', 20)), queue(save('b', 5, true)), queue(save('c', 0))])
  assert.deepEqual(log, ['a starts', 'a ends', 'b starts', 'b ends', 'c starts', 'c ends'])
  assert.deepEqual([a.value, b.reason.message, c.value], ['a', 'b', 'c'])
})

test('what applying sends, and says', () => {
  const pending = { ui: true, old: false, new: true }
  assert.deepEqual(changes(pending), { add: ['new', 'ui'], remove: ['old'] })
  const plans = [{ tags: ['ui', 'old'] }, { tags: ['old'] }, {}]
  assert.equal(summary(plans, pending), '5 tags to add, 2 to take off')
  assert.equal(summary(plans, { ui: true }), '2 tags to add')
  assert.equal(summary(plans, {}), '')
})

test('a save’s answer goes into the list', () => {
  const plans = [{ slug: 'a', tags: ['x'] }, { slug: 'b' }, { slug: 'c', tags: ['y'] }]
  assert.deepEqual(withTags(plans, [{ slug: 'a', tags: [] }, { slug: 'b', tags: ['ui'] }]), [{ slug: 'a', tags: undefined }, { slug: 'b', tags: ['ui'] }, { slug: 'c', tags: ['y'] }])
})
