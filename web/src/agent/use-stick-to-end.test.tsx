import { useRef } from 'react'
import { render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { useStickToEnd } from './use-stick-to-end'

let resized: () => void = () => undefined
afterEach(() => vi.unstubAllGlobals())

function View() {
  const content = useRef<HTMLDivElement>(null)
  useStickToEnd(content)
  return (
    <div data-testid="view">
      <div ref={content} />
    </div>
  )
}

it('stays at the end when anything below or in the text grows, but not while someone reads further up', () => {
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(run: () => void) {
        resized = run
      }
      observe() {}
      disconnect() {}
    },
  )
  render(<View />)
  const view = screen.getByTestId('view')
  let height = 1000
  view.scrollTo = () => void (view.scrollTop = height)
  Object.defineProperty(view, 'scrollHeight', { get: () => height })
  Object.defineProperty(view, 'clientHeight', { value: 400 })
  const grow = (to: number) => {
    height = to
    resized()
  }
  const scrollTo = (top: number) => {
    view.scrollTop = top
    view.dispatchEvent(new Event('scroll'))
  }

  scrollTo(600)
  grow(1200)
  expect(view.scrollTop).toBe(1200)
  // The browser keeps scrollTop within the content; jsdom does not.
  scrollTo(800)
  // The event of our own scrolling may come after the next piece of text: that is not reading up.
  height = 1300
  scrollTo(850)
  grow(1400)
  expect(view.scrollTop).toBe(1400)

  scrollTo(1000)
  scrollTo(300)
  grow(1600)
  expect(view.scrollTop).toBe(300)

  scrollTo(1190)
  grow(1700)
  expect(view.scrollTop).toBe(1700)
})
