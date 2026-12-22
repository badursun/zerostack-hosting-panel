import '@testing-library/jest-dom/vitest'
import { configure } from '@testing-library/react'

// Async UI assertions wait for real fetches and renders; under parallel load the 1 s default
// is too tight, while Vitest's per-test timeout is 20 s. Keep waits below that test timeout.
configure({ asyncUtilTimeout: 5_000 })

// jsdom has no matchMedia (used by the sidebar's mobile detection and by Monaco).
if (!window.matchMedia) {
  window.matchMedia = (query: string) =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    }) as MediaQueryList
}

// jsdom has no layout, so it cannot scroll.
Element.prototype.scrollIntoView = () => undefined
