import { expect, it } from 'vitest'
import { mergeLocalOverRemote, sameValue } from './merge'

it('sameValue compares nested JSON values', () => {
  expect(sameValue({ a: 1, b: [1, { c: true }] }, { a: 1, b: [1, { c: true }] })).toBe(true)
  expect(sameValue({ a: 1, b: [1, { c: true }] }, { a: 1, b: [2, { c: true }] })).toBe(false)
})

it('mergeLocalOverRemote keeps remote changes where the local side did not change', () => {
  const base = { title: 'Old', recipients: ['a@example.com'], nested: { on: false, text: 'x' } }
  const local = { title: 'Mine', recipients: ['a@example.com'], nested: { on: false, text: 'x' } }
  const remote = { title: 'Other', recipients: ['b@example.com'], nested: { on: true, text: 'x' } }
  expect(mergeLocalOverRemote(base, local, remote)).toEqual({
    title: 'Mine',
    recipients: ['b@example.com'],
    nested: { on: true, text: 'x' },
  })
})

it('mergeLocalOverRemote keeps a locally changed list whole', () => {
  const base = { recipients: ['a@example.com'] }
  const local = { recipients: ['a@example.com', 'c@example.com'] }
  const remote = { recipients: ['b@example.com'] }
  expect(mergeLocalOverRemote(base, local, remote)).toEqual({ recipients: ['a@example.com', 'c@example.com'] })
})
