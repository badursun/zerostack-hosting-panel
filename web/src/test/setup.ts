import '@testing-library/jest-dom/vitest'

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
