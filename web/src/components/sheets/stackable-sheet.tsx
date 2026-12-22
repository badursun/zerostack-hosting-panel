// Side panels that stack. Open A, B, C: C is the open panel at its own width; A and B stay
// where they are underneath, content and all, and show a titled full-height strip at its
// left (B inner, A outer); only the outermost is rounded. Escape or the close button closes
// the top one, a strip goes back to its sheet, a backdrop click closes nothing. `loading`
// opens a sheet before its content: a running bar, placeholders and a held footer. The stack
// itself is sheet-stack.tsx.
//
// Ported from the author's earlier stackable-sheet implementation (same author); behaviour
// unchanged, strings go through i18n.
import { useCallback, useContext, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'
import { ErrorBoundary } from '@/ui/error-boundary'
import { isTopLayer, useLayer } from './layer-stack'
import { exitMs, leave, slideFrom, slidFor } from './sheet-motion'
import { late, Placeholders } from './sheet-placeholders'
import { sheetLayers, StackContext } from './sheet-stack'

function canFocus(el: HTMLElement | null): el is HTMLElement {
  if (!el?.isConnected) return false
  if (el.closest('[inert], [hidden], [aria-hidden="true"]')) return false
  if ((el as HTMLButtonElement).disabled || el.getAttribute('aria-disabled') === 'true') return false
  return true
}

function restoreFocus(closing: HTMLElement | null, target: HTMLElement | null) {
  const active = document.activeElement
  const own = !active || active === document.body || !!(closing && closing.contains(active))
  const onPanel = active instanceof HTMLElement && active.matches('[data-sheet]')
  // A focus the user moved elsewhere meanwhile is kept.
  if (!own && !onPanel) return
  if (canFocus(target)) {
    target.focus({ preventScroll: true })
    if (document.activeElement === target) return
  }
  // The opener was removed (for example a deleted row): fall back to the sheet below, then
  // the page's main landmark.
  const below = document.querySelector<HTMLElement>('[data-sheet][data-top="true"]')
  if (below && below !== closing && canFocus(below)) {
    below.focus({ preventScroll: true })
    if (document.activeElement === below) return
  }
  const main = document.querySelector<HTMLElement>('main, [role="main"]')
  if (main && canFocus(main)) {
    if (!main.hasAttribute('tabindex')) main.setAttribute('tabindex', '-1')
    main.focus({ preventScroll: true })
  }
}

export type SheetSize = 'sm' | 'md' | 'lg' | 'xl'
const sizes = { sm: '24rem', md: '32rem', lg: '48rem', xl: '64rem' } as const

// A sheet's own width, whatever its panel does around it: its content never reflows while
// the panel moves.
const held = 'w-[min(var(--sheet-width),calc(100vw-var(--sheet-place)*2.5rem))]'

export function StackableSheet({
  open,
  onOpenChange,
  title,
  subtitle,
  size = 'md',
  footer,
  actions,
  loading = false,
  busy = false,
  stackId,
  takeOver,
  keepMounted = false,
  layout = 'default',
  onEscape,
  children,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  /** Preserve local state and active streams after the exit transition. */
  keepMounted?: boolean
  /** A self-contained view supplies its own visible header, close button and scrolling. */
  layout?: 'default' | 'custom'
  onEscape?: (event: KeyboardEvent) => void
  subtitle?: string
  /** A preset, or any CSS length ("40rem", "60vw"). Never wider than the screen. */
  size?: keyof typeof sizes | (string & {})
  footer?: React.ReactNode
  /** Small buttons or links in the header, before the close button. */
  actions?: React.ReactNode
  /** The content is not here yet. */
  loading?: boolean
  /** Something further is being read for it: the running bar over the content it has. */
  busy?: boolean
  /** A fixed name among the stacked sheets; its own one when left out. */
  stackId?: string
  /** Take the named sheet's place wherever it is in its slide, and give the focus back to
   * what opened that one. */
  takeOver?: { id: string; returnTo: HTMLElement | null }
  children?: React.ReactNode
}) {
  const { t } = useI18n()
  const stack = useContext(StackContext)
  if (!stack) throw new Error('StackableSheet needs a SheetStackProvider above it')
  const { host, register, unregister, entries } = stack

  const ownId = useId()
  const id = stackId ?? ownId
  const panel = useRef<HTMLDivElement>(null)
  const returnTo = useRef<HTMLElement | null>(null)
  const opened = useRef(false)
  const origin = takeOver?.returnTo
  const replaces = takeOver?.id
  const [present, setPresent] = useState(open)
  const [shown, setShown] = useState(false)
  // Where it is drawn before the stack has it: the place of the sheet it takes over, or the
  // next one. Counting the waiting sheet as one beneath would draw it a strip narrower for a
  // frame, and it would then widen in front of the person.
  const [place, setPlace] = useState(() => {
    const taken = replaces === undefined ? -1 : entries.findIndex((e) => e.id === replaces)
    return taken === -1 ? entries.length : taken
  })
  const handler = useRef(onOpenChange)
  useLayoutEffect(() => {
    handler.current = onOpenChange
  }, [onOpenChange])
  const close = useCallback(() => handler.current(false), [])

  // In the stack while open; out of it as soon as it starts closing.
  const width = size in sizes ? sizes[size as keyof typeof sizes] : size
  // Before the first paint, so that it is never drawn at a place it then leaves.
  useLayoutEffect(() => {
    if (!open) return
    register({ id, title, width, close }, replaces)
    return () => unregister(id)
  }, [open, id, title, width, close, replaces, register, unregister])

  // Mount as soon as it opens (adjusting state while rendering, not in an effect), slide in
  // on the next frame; slide out, then unmount.
  if (open && !present) setPresent(true)
  const slid = useRef<number | null | undefined>(undefined)
  useLayoutEffect(() => {
    if (host && replaces && panel.current) {
      slid.current = slidFor(replaces)
      panel.current.focus({ preventScroll: true })
      // Its closed place has to be computed once for the slide to start from it.
      void getComputedStyle(panel.current).translate
      setShown(true)
    }
  }, [host, replaces])
  useLayoutEffect(() => {
    if (shown && panel.current && slid.current !== undefined) {
      slideFrom(panel.current, slid.current)
      slid.current = undefined
    }
  }, [shown])
  useLayoutEffect(() => {
    if (open) {
      opened.current = true
      returnTo.current = origin ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null)
      const frame = requestAnimationFrame(() => setShown(true))
      return () => cancelAnimationFrame(frame)
    }
    // Never opened (or already gone): nothing to slide out or give focus back to.
    if (!present) return
    const timer = setTimeout(() => {
      setShown(false)
      setPresent(false)
      opened.current = false
      restoreFocus(panel.current, returnTo.current)
    }, exitMs)
    return () => clearTimeout(timer)
  }, [open, origin, present])

  // Taken off the page while it was still in sight (its address was left): it finishes
  // sliding out. One whose place was taken has nothing to finish.
  useLayoutEffect(() => {
    const element = panel.current
    return () => {
      if (element && !keepMounted && element.dataset.replaced === undefined) {
        leave(element, { translate: '100%' }, '[data-sheet-content]')
      }
    }
  }, [host, present, keepMounted])

  // Taken off the page early: the focus still goes back to what opened it. Sheets that were
  // never opened (nested sheets in a closed form, say) have nothing to give back.
  useEffect(
    () => () => {
      if (!opened.current) return
      const target = returnTo.current
      // First let the layer below leave its inert state; keep a focus moved elsewhere.
      queueMicrotask(() => {
        const active = document.activeElement
        const lost = !active || active === document.body || active instanceof HTMLElement && active.matches('[data-sheet][aria-hidden="true"]')
        if (lost) restoreFocus(null, target)
      })
    },
    [],
  )

  const depth = entries.findIndex((e) => e.id === id)
  const top = depth !== -1 && depth === entries.length - 1
  // A closing sheet keeps the place it had.
  if (depth !== -1 && depth !== place) setPlace(depth)
  // Strips up to the open panel, its own included.
  const strips = depth === -1 ? 0 : entries.length - 1 - depth

  // Widths and places go through the CSSOM, which the CSP allows (no style attribute).
  useLayoutEffect(() => {
    panel.current?.style.setProperty('--sheet-width', width)
    panel.current?.style.setProperty('--sheet-place', String(place))
    panel.current?.style.setProperty('--sheet-strips', String(strips))
  }, [host, width, place, strips, present])

  // Closing slides out at once; `shown` itself is reset when it unmounts.
  const visible = open && shown

  useEffect(() => {
    // A field the content focused itself keeps the focus. While a nested sheet is closing,
    // that sheet gives the focus back to what opened it; don't take it in the meantime.
    const active = document.activeElement
    const closingChild = active instanceof HTMLElement && active.closest('[data-sheet][aria-hidden="true"]')
    if (visible && top && !panel.current?.contains(active) && !closingChild) {
      panel.current?.focus({ preventScroll: true })
    }
  }, [host, visible, top])

  useLayer(!!host && open && top, panel)
  useEffect(() => {
    if (!top || !open) return
    const key = (e: KeyboardEvent) => {
      if (
        (e.key !== 'Escape' && e.key !== 'Tab') ||
        e.defaultPrevented ||
        !isTopLayer(panel.current) ||
        panel.current?.closest('[aria-hidden="true"]')
      )
        return
      if (e.key === 'Tab') {
        trap(e)
        return
      }
      onEscape?.(e)
      if (e.defaultPrevented) return
      e.preventDefault()
      close()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [top, open, close, onEscape])
  if ((!present && !keepMounted) || !host) return null

  // Keep Tab inside the top sheet.
  function trap(event: KeyboardEvent) {
    if (event.key !== 'Tab' || !panel.current) return
    const outside = !panel.current.contains(document.activeElement)
    if (outside && document.activeElement?.closest('[role="dialog"], [role="listbox"], [role="menu"]')) return
    const focusable = [
      ...panel.current.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
      ),
    ].filter((el) => !el.closest('[inert], [hidden], [aria-hidden="true"]') && el.getAttribute('tabindex') !== '-1')
    const first = focusable[0]
    const last = focusable[focusable.length - 1]
    if (!first || !last) {
      event.preventDefault()
      return
    }
    if (event.shiftKey && (outside || document.activeElement === first || document.activeElement === panel.current)) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && (outside || document.activeElement === last)) {
      event.preventDefault()
      first.focus()
    }
  }

  // A strip closes every sheet above the one it names, top first.
  function backTo(index: number) {
    for (const entry of entries.slice(index + 1).toReversed()) entry.close()
  }

  const z = sheetLayers[place] ?? sheetLayers.at(-1)
  const strip = depth !== -1 && !top
  const closing = depth === -1

  return createPortal(
    <div
      ref={panel}
      role="dialog"
      aria-modal={top || undefined}
      aria-labelledby={layout === 'default' ? `${id}-title` : undefined}
      aria-label={layout === 'custom' ? title : undefined}
      aria-hidden={!open || undefined}
      tabIndex={-1}
      data-sheet={id}
      data-open={visible}
      data-top={top}
      data-strip={strip}
      inert={!open || undefined}
      className={cn(
        'bg-background text-foreground pointer-events-auto fixed inset-y-0 end-0 flex flex-col items-end overflow-hidden border-s shadow-2xl outline-none',
        'transition-[translate,width] duration-300 ease-[cubic-bezier(0.32,0.72,0,1)] motion-reduce:transition-none',
        '[translate:100%] data-[open=true]:[translate:0]',
        depth !== -1 && 'w-[calc(var(--sheet-top-width)+var(--sheet-strips)*2.5rem)]',
        closing && held,
        !present && 'invisible',
        // Outermost: the first sheet, or one closing with nothing left beneath.
        place === 0 && 'rounded-s-2xl',
        z,
      )}
    >
      {strip && (
        <button
          type="button"
          onClick={() => backTo(depth)}
          title={title}
          aria-label={t('sheet.backTo', { title })}
          className="text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:ring-ring/50 bg-muted animate-in fade-in-0 absolute inset-y-0 start-0 z-10 flex w-10 items-start justify-center rounded-s-[inherit] border-e pt-5 duration-200 outline-none focus-visible:ring-2 focus-visible:ring-inset pointer-coarse:w-11"
        >
          <span className="max-h-full truncate text-xs font-semibold tracking-wide [writing-mode:vertical-rl]">
            {title}
          </span>
          {loading && (
            <span aria-hidden="true" className="bg-primary absolute bottom-5 size-1.5 animate-pulse rounded-full" />
          )}
        </button>
      )}
      <div inert={strip || !open || undefined} className={cn('isolate flex min-h-0 flex-1 flex-col', held)}>
        {layout === 'default' && (
          <div className="flex min-h-16 shrink-0 items-center gap-3 border-b px-4 py-3 sm:px-6">
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <h2 id={`${id}-title`} className="truncate text-base font-semibold">
                {title}
              </h2>
              {subtitle && <p className="text-muted-foreground truncate text-sm">{subtitle}</p>}
            </div>
            {actions && <div className="flex shrink-0 items-center gap-1">{actions}</div>}
            <Button variant="ghost" size="icon" type="button" onClick={close}>
              <X size={18} aria-hidden="true" />
              <span className="sr-only">{t('sheet.close')}</span>
            </Button>
          </div>
        )}
        {(loading || busy) && (
          <div
            role="progressbar"
            aria-label={t('sheet.loading')}
            className={cn('bg-primary/15 relative -mt-px h-0.5 shrink-0 overflow-hidden', late)}
          >
            <span className="bg-primary motion-safe:animate-sheet-progress absolute inset-y-0 start-0 w-2/5 motion-reduce:animate-none" />
          </div>
        )}
        <div
          data-sheet-content=""
          aria-busy={loading || busy || undefined}
          className={
            layout === 'custom' ? 'min-h-0 flex-1 overflow-hidden overscroll-contain' : 'min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-5 sm:px-6'
          }
        >
          {loading ? (
            <Placeholders />
          ) : replaces ? (
            <div className="animate-in fade-in-0 duration-200"><ErrorBoundary>{children}</ErrorBoundary></div>
          ) : (
            children
          )}
        </div>
        {footer && (
          <div
            inert={loading || undefined}
            className={cn(
              'flex shrink-0 flex-wrap items-center justify-end gap-2 border-t px-4 py-4 sm:px-6',
              loading && 'opacity-50',
            )}
          >
            {footer}
          </div>
        )}
      </div>
    </div>,
    host,
  )
}
