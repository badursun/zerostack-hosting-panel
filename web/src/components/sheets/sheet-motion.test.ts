import { afterEach, expect, it } from 'vitest'
import { slideFrom, slidFor } from './sheet-motion'

afterEach(() => document.body.replaceChildren())

function sliding(currentTime: unknown) {
  const panel = document.createElement('div')
  panel.dataset.sheet = 'a'
  let finished = false
  const movement = {
    transitionProperty: 'translate',
    get currentTime() {
      return currentTime
    },
    set currentTime(v: unknown) {
      // As browsers do.
      if (!Number.isFinite(v)) throw new TypeError('The provided value is non-finite')
      currentTime = v
    },
    finish: () => (finished = true),
  }
  panel.getAnimations = () => [movement as unknown as Animation]
  document.body.append(panel)
  return { panel, movement, finished: () => finished }
}

it('goes on from where the replaced sheet was', () => {
  sliding(120)
  const at = slidFor('a')
  expect(at).toBe(120)
  const next = sliding(0)
  slideFrom(next.panel, at)
  expect(next.movement.currentTime).toBe(120)
})

it('puts the sheet in its place when the browser has no usable time', () => {
  for (const unusable of [Number.NaN, null, undefined]) {
    document.body.replaceChildren()
    sliding(unusable)
    const at = slidFor('a')
    expect(at).toBeNull()
    const next = sliding(0)
    expect(() => slideFrom(next.panel, at)).not.toThrow()
    expect(next.finished()).toBe(true)
  }
})
