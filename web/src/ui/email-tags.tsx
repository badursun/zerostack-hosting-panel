import { useState } from 'react'
import { Plus, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useI18n } from '@/i18n/provider'
import { isEmail, splitEmails, suggestEmail } from '@/lib/email'

type Props = {
  id: string
  label: string
  hint?: string
  max: number
  value: string[]
  /** Stores the new list; the typed text stays when it fails. */
  onChange: (next: string[]) => Promise<unknown>
  busy?: boolean
}

/** A list of e-mail addresses: type one and press Enter, or paste several. Each address is
 * checked before it joins the list, and what is wrong stays in the field to be corrected. */
export function EmailTags({ id, label, hint, max, value, onChange, busy }: Props) {
  const { t } = useI18n()
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const has = (list: string[], a: string) => list.some((v) => v.toLowerCase() === a.toLowerCase())

  async function commit(next: string[], rest: string, typed: string) {
    try {
      await onChange(next)
      // Only clear what was added, not what was typed meanwhile.
      setText((now) => (now === typed ? rest : now))
    } catch {
      // The caller shows why; the text stays.
    }
  }

  function add() {
    if (busy || !text.trim()) return
    const next = [...value]
    const wrong: string[] = []
    let twice = ''
    for (const a of splitEmails(text)) {
      if (!isEmail(a)) wrong.push(a)
      else if (has(next, a)) twice = a
      else next.push(a)
    }
    if (next.length > max) {
      setError(t('errors.mail.too_many_recipients', { max }))
      return
    }
    setError(wrong[0] ? t('errors.mail.invalid_recipient', { recipient: wrong[0] }) : twice ? t('mail.recipients.twice', { recipient: twice }) : '')
    if (next.length > value.length) void commit(next, wrong.join(' '), text)
    else if (!wrong.length) setText('')
  }

  const meant = value.map((a) => [a, suggestEmail(a)] as const).filter(([, s]) => s && !has(value, s))
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2">
      <Label htmlFor={id} className="min-w-0 break-words">{label}</Label>
      {value.length > 0 && (
        <ul aria-label={label} className="flex flex-wrap gap-1.5">
          {value.map((a) => (
            <li key={a} className="bg-muted flex max-w-full items-center gap-1 border ps-2.5 text-sm">
              <span className="min-w-0 py-1 break-all">{a}</span>
              <button
                type="button"
                disabled={busy}
                aria-label={t('mail.recipients.remove', { recipient: a })}
                onClick={() => void commit(value.filter((v) => v !== a), text, text)}
                className="text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 pointer-coarse:size-11 flex size-8 shrink-0 items-center justify-center outline-none focus-visible:ring-[3px]"
              >
                <X aria-hidden="true" className="size-3.5" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {value.length < max && (
        <div className="flex min-w-0 gap-2">
          <Input
            id={id}
            className="min-w-0 flex-1"
            inputMode="email"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            placeholder={'admin@example.com'}
            aria-invalid={!!error || undefined}
            aria-describedby={`${id}-hint${error ? ` ${id}-error` : ''}`}
            value={text}
            onChange={(e) => {
              setText(e.target.value)
              setError('')
            }}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return
              if (e.key === 'Enter' || ((e.key === ',' || e.key === ';' || e.key === ' ') && text.trim())) {
                e.preventDefault()
                add()
              }
            }}
            onBlur={add}
          />
          <Button type="button" variant="outline" disabled={busy || !text.trim()} onMouseDown={(e) => e.preventDefault()} onClick={add}>
            <Plus aria-hidden="true" />
            {t('mail.recipients.add')}
          </Button>
        </div>
      )}
      {error && (
        <p id={`${id}-error`} role="alert" className="text-destructive text-xs break-words">
          {error}
        </p>
      )}
      {meant.map(([a, s]) => (
        <p key={a} className="flex flex-wrap items-center gap-x-2 text-xs text-[var(--status-warn-fg)]">
          <span className="break-all">{t('mail.recipients.meant', { recipient: a, suggestion: s! })}</span>
          <button type="button" disabled={busy} className="pointer-coarse:min-h-11 font-medium underline" onClick={() => void commit(value.map((v) => (v === a ? s! : v)), text, text)}>
            {t('mail.recipients.correct')}
          </button>
        </p>
      ))}
      <p id={`${id}-hint`} className="text-muted-foreground min-w-0 text-xs break-words">
        {hint}
      </p>
    </div>
  )
}
