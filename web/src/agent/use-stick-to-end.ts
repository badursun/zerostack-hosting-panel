import { useEffect, type RefObject } from 'react'

/** How near the end counts as being there, in pixels. */
const near = 40

/** Scrolls all the way down: a sticky bar covers the last lines anywhere above that. */
export function scrollToEnd(view: Element | null | undefined) {
  view?.scrollTo?.({ top: view.scrollHeight })
}

/**
 * Keeps a scrolled view at its end while the content grows: new text, but also a bar below it that
 * gets taller. Someone who scrolled up to read stays where they are until they come back down.
 */
export function useStickToEnd(content: RefObject<HTMLElement | null>) {
  useEffect(() => {
    const el = content.current
    const view = el?.parentElement
    if (!el || !view) return
    let stick = true
    let last = view.scrollTop
    const toEnd = () => {
      if (stick) scrollToEnd(view)
    }
    const onScroll = () => {
      if (view.scrollHeight - view.scrollTop - view.clientHeight <= near) stick = true
      else if (view.scrollTop < last) stick = false
      last = view.scrollTop
    }
    toEnd()
    view.addEventListener('scroll', onScroll, { passive: true })
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(toEnd)
    observer?.observe(el)
    // The view gets shorter when the keyboard of a phone opens.
    observer?.observe(view)
    return () => {
      view.removeEventListener('scroll', onScroll)
      observer?.disconnect()
    }
  }, [content])
}
