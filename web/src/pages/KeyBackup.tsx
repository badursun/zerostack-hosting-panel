import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { Check, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { api } from '@/api/client'
import { useKeyBackup, useSavedWithOtherKey, type KeyBackup as KeyBackupState } from '@/api/hooks'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { StatusText } from '@/ui/status'
import type { MessageKey } from '@/i18n/i18n'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

/** Where the secret key is, its ID, and the confirmation that a copy is kept away from the server. */
export function KeyBackupSection() {
  const { t } = useI18n()
  return (
    <SettingsCard title={t('keyBackup.title')} description={t('keyBackup.text')}>
      <KeyBackupBody />
    </SettingsCard>
  )
}

export function KeyBackupBody() {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const state = useKeyBackup()
  const [copied, setCopied] = useState(false)
  const confirm = useMutation({
    mutationFn: (keyID: string) => api<KeyBackupState>('POST', '/api/key-backup', { key_id: keyID }),
    onSuccess: (v) => {
      qc.setQueryData(['key-backup'], v)
      toast(t('keyBackup.confirmed'))
    },
    onError: () => void state.refetch(),
  })
  if (state.isError) return <ErrorAlert message={errorMessage(t, state.error)} />
  if (!state.data) return null
  const { key_id: keyID, confirmed } = state.data
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 text-sm">
      <p className="text-muted-foreground">{t('keyBackup.where')}</p>
      <Copyable label={t('keyBackup.id')} value={keyID} />
      {(state.data.other_key?.length ?? 0) > 0 && (
        <Notice kind="warn">
          <p>{t('keyBackup.otherKeyList')}</p>
          <ul className="list-disc ps-5">
            {itemLabels(t, state.data.other_key ?? []).map((label) => (
              <li key={label}>{label}</li>
            ))}
          </ul>
        </Notice>
      )}
      <p className="text-muted-foreground text-xs">{t('keyBackup.idHint')}</p>
      {confirmed ? (
        <p className="flex items-start gap-2">
          <Check aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {t('keyBackup.confirmed')}
        </p>
      ) : (
        <div className="grid gap-3">
          <label className="flex items-start gap-2">
            <input type="checkbox" className="accent-primary mt-0.5 size-4 shrink-0" checked={copied} onChange={(e) => setCopied(e.target.checked)} />
            <span>{t('keyBackup.confirmLabel')}</span>
          </label>
          {confirm.isError && <ErrorAlert message={errorMessage(t, confirm.error)} />}
          <Button type="button" variant="outline" className="w-fit" disabled={!copied || confirm.isPending} onClick={() => confirm.mutate(keyID)}>
            {t('keyBackup.confirm')}
          </Button>
        </div>
      )}
    </div>
  )
}

const itemKinds: [string, MessageKey][] = [
  ['backup.s3.secret', 'keyBackup.item.backup'],
  ['mail.smtp.password', 'keyBackup.item.smtp'],
  ['mail.resend.api_key', 'keyBackup.item.resend'],
  ['cloudflare.token.', 'keyBackup.item.cloudflare'],
  ['cloudflare.origin_key.', 'keyBackup.item.origin'],
  ['git.account.', 'keyBackup.item.git'],
  ['git.key.', 'keyBackup.item.deploy'],
  ['git.hook.', 'keyBackup.item.deploy'],
  ['forms.turnstile.', 'keyBackup.item.turnstile'],
]

/** What each unreadable secret belongs to, in words, each kind once with a count. */
function itemLabels(t: ReturnType<typeof useI18n>['t'], names: string[]): string[] {
  const counts = new Map<string, number>()
  for (const name of names) {
    const kind = itemKinds.find(([prefix]) => name === prefix || name.startsWith(prefix))
    const label = kind ? t(kind[1]) : t('keyBackup.item.other', { name })
    counts.set(label, (counts.get(label) ?? 0) + 1)
  }
  return [...counts].map(([label, n]) => (n > 1 ? `${label} (${n})` : label))
}

/** The reminders on the overview: copy the key (optional, so it can be closed for good), and
 * enter again what an older key saved. */
export function KeyBackupNotice() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const state = useKeyBackup()
  const dismiss = useMutation({
    mutationFn: () => api<KeyBackupState>('POST', '/api/key-backup/dismiss'),
    onSuccess: (v) => qc.setQueryData(['key-backup'], v),
  })
  if (!state.data) return null
  const lost = state.data.other_key?.length ?? 0
  return (
    <>
      {lost > 0 && (
        <Notice kind="warn">
          <p>{t('keyBackup.otherKeyNotice', { count: lost })}</p>
          <Link to="/settings/security" className="w-fit font-medium underline underline-offset-4">
            {t('keyBackup.noticeAction')}
          </Link>
        </Notice>
      )}
      {!state.data.confirmed && !state.data.notice_dismissed && !dismiss.isSuccess && (
        <Notice kind="warn">
          <div className="flex items-start gap-2">
            <div className="grid min-w-0 flex-1 gap-1">
              <p>{t('keyBackup.notice')}</p>
              <Link to="/settings/security" className="w-fit font-medium underline underline-offset-4">
                {t('keyBackup.noticeAction')}
              </Link>
            </div>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="-me-1 -mt-1 shrink-0"
              aria-label={t('keyBackup.noticeDismiss')}
              disabled={dismiss.isPending}
              onClick={() => dismiss.mutate()}
            >
              <X aria-hidden="true" />
            </Button>
          </div>
        </Notice>
      )}
    </>
  )
}

/** Beside a connection whose stored secret was saved with another key. */
export function SavedWithOtherKey({ names }: { names: string[] }) {
  const { t } = useI18n()
  if (!useSavedWithOtherKey(...names)) return null
  return <Notice kind="warn">{t('keyBackup.otherKey')}</Notice>
}

/** The same, as a short mark in a list row. */
export function SavedWithOtherKeyMark({ name }: { name: string }) {
  const { t } = useI18n()
  if (!useSavedWithOtherKey(name)) return null
  return <StatusText kind="warn">{t('keyBackup.otherKeyTitle')}</StatusText>
}
