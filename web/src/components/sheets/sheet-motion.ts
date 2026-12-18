// How a sheet keeps moving when the page under it changes first. The server may answer
// while a sheet is still sliding, and the element that slides is then replaced (the waiting
// sheet by the one that arrived) or taken off the page (a closed one). Cutting the movement
// there is seen as a flicker.
//
// Ported from the author's earlier stackable-sheet implementation (same author).

export const exitMs = 300

// The same curve as the sheet's own transition (stackable-sheet.tsx).
const easing = 'cubic-bezier(0.32, 0.72, 0, 1)'

function slide(panel: Element): Animation | undefined {
  return panel
    .getAnimations?.()
    .find((a) => 'transitionProperty' in a && a.transitionProperty === 'translate')
}

// How far the named sheet, about to be replaced, has slid in, in milliseconds: 0 when it has
// not started, null when it stands still or is not there.
export function slidFor(id: string): number | null {
  const panel = document.querySelector<HTMLElement>(`[data-sheet="${CSS.escape(id)}"]`)
  if (!panel) return null
  panel.dataset.replaced = ''
  if (panel.dataset.open === 'false') return 0
  const time = slide(panel)?.currentTime
  // WebKit can answer NaN while the movement is being set up; writing that back would throw.
  return typeof time === 'number' && Number.isFinite(time) ? time : null
}

// Puts a sheet that just started to slide in where the other one was.
export function slideFrom(panel: Element, at: number | null) {
  const running = slide(panel)
  if (running && at === null) running.finish()
  else if (running) running.currentTime = at
}

// Lets an element taken off the page finish leaving: a lifeless copy moves on from where it
// stood, and is gone when it is out.
export function leave(element: HTMLElement | null, to: Keyframe, scroller?: string) {
  if (
    !element?.isConnected ||
    !element.animate ||
    window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches
  ) {
    return
  }
  const { translate, opacity } = getComputedStyle(element)
  if (translate === to.translate || opacity === String(to.opacity)) return // already out
  const copy = element.cloneNode(true) as HTMLElement
  copy.inert = true
  if (scroller) copy.style.width = getComputedStyle(element).width
  copy.querySelectorAll('[id]').forEach((el) => el.removeAttribute('id'))
  copy.querySelectorAll('input,textarea').forEach((el) => {
    el.removeAttribute('value')
    if (el instanceof HTMLInputElement && el.type === 'password') el.value = ''
  })
  for (const name of ['role', 'aria-modal', 'aria-labelledby', 'data-sheet', 'tabindex']) {
    copy.removeAttribute(name)
  }
  copy.setAttribute('aria-hidden', 'true')
  copy.style.setProperty('transition', 'none')
  copy.style.setProperty('animation', 'none')
  const scrolled = scroller ? element.querySelector(scroller)?.scrollTop : undefined
  ;(element.parentElement ?? document.body).append(copy)
  if (scroller && scrolled) copy.querySelector(scroller)?.scrollTo(0, scrolled)
  const gone = copy.animate([{ translate, opacity }, to], { duration: exitMs, easing, fill: 'forwards' })
  gone.onfinish = () => copy.remove()
  gone.oncancel = () => copy.remove()
}
