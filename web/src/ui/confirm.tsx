import { useRef, useState } from 'react'
import { AlertTriangle, RefreshCw } from 'lucide-react'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { useLayer } from '@/components/sheets/layer-stack'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'
import { ErrorAlert, Field } from './form'

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: React.ReactNode
  confirmLabel: string
  /** Label of the cancel button; defaults to the usual Cancel text. */
  cancelLabel?: string
  /** Shown beside the spinner while the action is running. */
  busyLabel?: string
  /** Turns the caught error into the text shown in the dialog. */
  errorText?: (error: unknown) => string
  /** Destructive actions are red and, with `requireText`, need the text typed to proceed. */
  destructive?: boolean
  requireText?: string
  /** Alternatives also accepted as confirmation (e.g. the site name besides its domain). */
  alsoAccept?: string[]
  onConfirm: () => Promise<unknown>
  children?: React.ReactNode
}

function same(a: string, b: string) {
  return a.trim().toLocaleLowerCase() === b.trim().toLocaleLowerCase()
}

/** Confirmation dialog for every irreversible or disruptive action. */
export function ConfirmDialog({ open, onOpenChange, title, description, confirmLabel, cancelLabel, busyLabel, errorText, destructive, requireText, alsoAccept = [], onConfirm, children }: Props) {
  const { t } = useI18n()
  const content = useRef<HTMLDivElement>(null)
  const running = useRef(false)
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // Registered as the top layer: the sheet underneath ignores Escape/Tab and becomes inert.
  useLayer(open, content)

  const ok = !requireText || [requireText, ...alsoAccept].some((v) => v && same(typed, v))
  function change(next: boolean) {
    if (busy) return
    if (!next) {
      setTyped('')
      setError('')
    }
    onOpenChange(next)
  }
  async function confirm() {
    if (!ok || busy || running.current) return
    running.current = true
    setBusy(true)
    setError('')
    try {
      await onConfirm()
      setTyped('')
      onOpenChange(false)
    } catch (e) {
      setError(errorText ? errorText(e) : errorMessage(t, e))
    } finally {
      running.current = false
      setBusy(false)
    }
  }
  return (
    <AlertDialog open={open} onOpenChange={change}>
      <AlertDialogContent ref={content}>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void confirm()
          }}
        >
          <AlertDialogHeader>
            <div className="flex items-start gap-3">
              {destructive && (
                <span className="bg-destructive/10 text-destructive flex size-9 shrink-0 items-center justify-center">
                  <AlertTriangle aria-hidden="true" className="size-4.5" />
                </span>
              )}
              <div className="grid gap-1.5 text-start">
                <AlertDialogTitle>{title}</AlertDialogTitle>
                <AlertDialogDescription asChild>
                  <div className="grid gap-2">{description}</div>
                </AlertDialogDescription>
              </div>
            </div>
          </AlertDialogHeader>
          {children}
          {requireText && (
            <Field
              id="confirm-text"
              label={t('confirm.type', { text: requireText })}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              disabled={busy}
            />
          )}
          <ErrorAlert message={error} />
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{cancelLabel ?? t('common.cancel')}</AlertDialogCancel>
            <Button type="submit" variant={destructive ? 'destructive' : 'default'} disabled={!ok || busy} aria-busy={busy || undefined} className={cn(busy && 'opacity-70')}>
              {busy && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
              {busy ? (busyLabel ?? confirmLabel) : confirmLabel}
            </Button>
          </AlertDialogFooter>
        </form>
      </AlertDialogContent>
    </AlertDialog>
  )
}
