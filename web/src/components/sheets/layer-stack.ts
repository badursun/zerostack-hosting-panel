// One source of truth for "which layer is on top", for every window that opens over the
// page (sheets, dialogs). Only the top layer handles Escape and Tab; the layers below are
// `inert` (mouse, keyboard and screen readers) and come back unchanged — draft, selection,
// scroll — when the top one closes. `inert` is written directly, without waiting for a React
// render, because focus returns to the layer below while the top one closes and that layer
// must already be usable then.
//
// This is not a modal system: drawing, backdrop, scroll lock and focus stay each component's
// own job. Only the order is kept here.
//
// Ported from the author's earlier stackable-sheet implementation (same author).
import { useLayoutEffect, useSyncExternalStore, type RefObject } from 'react'

interface Layer {
  readonly el: HTMLElement
  readonly order: number
}

let stack: Layer[] = []
let counter = 0
const listeners = new Set<() => void>()

function applyInert(): void {
  const top = stack[stack.length - 1]
  for (const layer of stack) {
    if (layer === top) layer.el.removeAttribute('inert')
    else layer.el.setAttribute('inert', '')
  }
}

function notify(): void {
  applyInert()
  for (const l of listeners) l()
}

/** Adds a panel to the stack; the returned function removes it (once) and clears its `inert`. */
export function registerLayer(el: HTMLElement): () => void {
  counter += 1
  const layer: Layer = { el, order: counter }
  stack = [...stack, layer]
  notify()
  let removed = false
  return () => {
    if (removed) return
    removed = true
    stack = stack.filter((x) => x !== layer)
    el.removeAttribute('inert')
    notify()
  }
}

/** The top layer's panel, or null. */
export function topLayer(): HTMLElement | null {
  return stack[stack.length - 1]?.el ?? null
}

/** Is this panel on top? An unregistered panel counts as on top (works on its own). */
export function isTopLayer(el: HTMLElement | null): boolean {
  if (el === null) return false
  if (!stack.some((l) => l.el === el)) return true
  return topLayer() === el
}

export function openLayerCount(): number {
  return stack.length
}

function subscribe(f: () => void): () => void {
  listeners.add(f)
  return () => {
    listeners.delete(f)
  }
}

/** Registers `ref.current` while `open` (layout effect: before paint). */
export function useLayer(open: boolean, ref: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const el = ref.current
    if (!open || el === null) return
    return registerLayer(el)
  }, [open, ref])
}

/** Number of open layers (re-renders on change). */
export function useOpenLayerCount(): number {
  return useSyncExternalStore(subscribe, openLayerCount, () => 0)
}

/** Tests only: empties the stack. */
export function resetLayerStack(): void {
  for (const l of stack) l.el.removeAttribute('inert')
  stack = []
  notify()
}
