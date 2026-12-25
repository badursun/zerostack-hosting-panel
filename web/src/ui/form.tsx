import { Alert, AlertDescription } from '@/components/ui/alert'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

type FieldProps = React.ComponentProps<typeof Input> & { label: string; hint?: string; error?: string }

export function Field({ label, hint, error, id, className, ...props }: FieldProps) {
  const describedBy = [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(' ') || undefined
  return (
    <div className={cn('grid min-w-0 gap-1.5', className)}>
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} aria-describedby={describedBy} aria-invalid={!!error || undefined} {...props} />
      {hint && (
        <p id={`${id}-hint`} className="text-muted-foreground text-xs [overflow-wrap:anywhere]">
          {hint}
        </p>
      )}
      {error && (
        <p id={`${id}-error`} className="text-destructive text-xs [overflow-wrap:anywhere]">
          {error}
        </p>
      )}
    </div>
  )
}

type SecretFieldProps = Omit<FieldProps, 'type'> & {
  /** The server holds a value it never sends back; the input starts empty. */
  stored?: boolean
  /** Masked form of the stored value from the API, e.g. "••••abcd". */
  storedHint?: string
}

/** A write-only secret. A stored value shows on the empty input itself as a short masked
 * placeholder; a small line below says how to replace it, and goes away once typing starts. */
export function SecretField({ stored, storedHint, hint, placeholder, value, ...props }: SecretFieldProps) {
  const { t } = useI18n()
  const empty = value === undefined || value === ''
  const saved = !!stored && empty
  return (
    <Field
      {...props}
      type="password"
      value={value}
      placeholder={saved ? t('secret.savedPlaceholder', { hint: storedHint || '••••••••••••' }) : placeholder}
      hint={stored ? (saved ? t('secret.savedHint') : undefined) : hint}
    />
  )
}

export function ErrorAlert({ message }: { message: string }) {
  if (!message) return null
  return (
    <Alert variant="destructive" role="alert">
      <AlertDescription>{message}</AlertDescription>
    </Alert>
  )
}

export function Section({ title, children, action }: { title: string; children: React.ReactNode; action?: React.ReactNode }) {
  return (
    <section className="grid gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-muted-foreground min-w-0 text-sm font-medium">{title}</h3>
        {action}
      </div>
      {children}
    </section>
  )
}

export function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-4 gap-y-1 text-sm">
      <span className="text-muted-foreground min-w-0 break-words">{label}</span>
      <span className="min-w-0 max-w-full text-end [overflow-wrap:anywhere]">{children}</span>
    </div>
  )
}
