// Page scroll lock shared by every layer (sheets, dialogs). The lock is counted: the first
// holder saves the page's own overflow and locks it, the last one to release restores it,
// in any order. Releasing twice counts once.
//
// Ported from the author's earlier stackable-sheet implementation (same author).

let holders = 0
let original = ''

export function acquireScrollLock(): () => void {
  if (typeof document === 'undefined') return () => undefined
  if (holders === 0) {
    original = document.body.style.overflow
    document.body.style.overflow = 'hidden'
  }
  holders += 1
  let released = false
  return () => {
    if (released) return
    released = true
    holders -= 1
    if (holders === 0) document.body.style.overflow = original
  }
}
