// Which sheets are open, outermost first, and what they share: the one backdrop, the open
// panel's width and the Escape key. <SheetStackProvider> sits at the root; StackableSheet
// registers itself here.
//
// Ported from the author's earlier stackable-sheet implementation (same author).
import { createContext, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { acquireScrollLock } from './scroll-lock'
import { leave } from './sheet-motion'

const stripWidth = '2.5rem'

// A sheet's layer by its place, over the backdrop (z-40) and all of them under z-50, where
// every question, menu and list opens: one opened from a second sheet must not end up
// behind it.
export const sheetLayers = ['z-[41]', 'z-[42]', 'z-[43]', 'z-[44]', 'z-[45]', 'z-[46]']

export type Entry = { id: string; title: string; width: string; close: () => void }

type Stack = {
  host: HTMLDivElement | null
  entries: Entry[]
  // `replaces` names an entry whose place this one takes (a waiting sheet).
  register: (entry: Entry, replaces?: string) => void
  unregister: (id: string) => void
}

export const StackContext = createContext<Stack | null>(null)

export function SheetStackProvider({ children }: { children: React.ReactNode }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null)
  const [entries, setEntries] = useState<Entry[]>([])
  const register = useCallback((entry: Entry, replaces?: string) => {
    setEntries((list) => {
      const at = list.some((e) => e.id === entry.id) ? entry.id : replaces
      return list.some((e) => e.id === at) ? list.map((e) => (e.id === at ? entry : e)) : [...list, entry]
    })
  }, [])
  const unregister = useCallback((id: string) => setEntries((list) => list.filter((e) => e.id !== id)), [])

  // The open panel's width, shared with the strips that line up to its left: never so wide
  // that the strips would leave the screen. Set through the CSSOM, which the CSP allows.
  const top = entries.at(-1)
  useLayoutEffect(() => {
    if (!host) return
    const root = host.style
    if (!top) {
      root.removeProperty('--sheet-top-width')
      return
    }
    root.setProperty('--sheet-top-width', `min(${top.width}, calc(100vw - ${entries.length - 1} * ${stripWidth}))`)
  }, [host, top, entries.length])

  const active = !!top
  useEffect(() => (active ? acquireScrollLock() : undefined), [active])

  const value = useMemo(() => ({ host, entries, register, unregister }), [host, entries, register, unregister])
  return (
    <StackContext.Provider value={value}>
      {children}
      {typeof document !== 'undefined' &&
        createPortal(
          <div ref={setHost} className="pointer-events-none fixed inset-0 z-50">
            {active && <Backdrop />}
          </div>,
          document.body,
        )}
    </StackContext.Provider>
  )
}

// Fades out as the last sheet slides away.
function Backdrop() {
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const element = ref.current
    return () => leave(element, { opacity: 0 })
  }, [])
  return (
    <div
      ref={ref}
      aria-hidden="true"
      data-slot="sheet-backdrop"
      className="pointer-events-auto fixed inset-0 z-40 bg-black/30 backdrop-blur-sm duration-200"
    />
  )
}
