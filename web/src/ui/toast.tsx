import { createContext, useCallback, useContext, useEffect, useState } from 'react'
import { CircleAlert, CircleCheck, X } from 'lucide-react'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

type Tone = 'ok' | 'error'
type Toast = { id: number; text: string; tone: Tone }
const ToastContext = createContext<(text: string, tone?: Tone) => void>(() => undefined)

/** How long a message stays. A problem has more to read. */
const STAY = { ok: 3000, error: 7000 } as const

/** Results of what was just done, at the top right and gone by themselves; announced to screen
 * readers, no third-party styles injected. Just below the top bar (3.5rem) and a sheet's header
 * (4rem), so the sheet's close button stays free. It can lie over a page's or a sheet's top
 * actions, so a click or tap goes through it to what is underneath; only its close button (not
 * on touch screens) takes the pointer, and holds it while pointed at. */
export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const push = useCallback((text: string, tone: Tone = 'ok') => setToasts((list) => [...list.slice(-2), { id: Date.now() + Math.random(), text, tone }]), [])
  const remove = useCallback((id: number) => setToasts((list) => list.filter((x) => x.id !== id)), [])
  return (
    <ToastContext.Provider value={push}>
      {children}
      <div aria-live="polite" className="pointer-events-none fixed end-4 top-[calc(4.5rem+env(safe-area-inset-top))] z-[60] grid w-[min(24rem,calc(100vw-2rem))] gap-2">
        {toasts.map((toast) => (
          <Message key={toast.id} toast={toast} onRemove={remove} />
        ))}
      </div>
    </ToastContext.Provider>
  )
}

function Message({ toast, onRemove }: { toast: Toast; onRemove: (id: number) => void }) {
  const { t } = useI18n()
  const [held, setHeld] = useState(false) // while its close button is pointed at, it stays
  const { id, tone } = toast
  useEffect(() => {
    if (held) return
    const timer = setTimeout(() => onRemove(id), STAY[tone])
    return () => clearTimeout(timer)
  }, [held, id, tone, onRemove])
  const bad = tone === 'error'
  const Icon = bad ? CircleAlert : CircleCheck
  return (
    <div
      role={bad ? 'alert' : 'status'}
      className={cn(
        'bg-background text-foreground motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-right-4 pointer-events-none flex items-start gap-3 border border-s-4 p-3 text-sm shadow-lg duration-200',
        bad ? 'border-s-[var(--status-bad)]' : 'border-s-[var(--status-ok)]',
      )}
    >
      <Icon aria-hidden="true" className={cn('size-5 shrink-0', bad ? 'text-[var(--status-bad)]' : 'text-[var(--status-ok)]')} />
      <p className="min-w-0 flex-1 font-medium break-words whitespace-pre-line">{toast.text}</p>
      <button
        type="button"
        aria-label={t('common.dismiss')}
        onClick={() => onRemove(id)}
        onPointerEnter={() => setHeld(true)}
        onPointerLeave={() => setHeld(false)}
        className="text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 pointer-events-auto -m-1 p-1 outline-none focus-visible:ring-2 pointer-coarse:hidden"
      >
        <X aria-hidden="true" className="size-4" />
      </button>
    </div>
  )
}

export function useToast() {
  return useContext(ToastContext)
}
