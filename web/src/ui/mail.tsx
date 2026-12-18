import type { MailOutcome } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { Status } from './status'

export const brand = { smtp: 'SMTP', resend: 'Resend' } as const

/** How an attempt to send ended; without an outcome it is still running. */
export function MailOutcomeStatus({ outcome }: { outcome?: MailOutcome }) {
  const { t } = useI18n()
  return <Status kind={outcome === 'accepted' ? 'ok' : outcome === 'rejected' ? 'bad' : outcome ? 'warn' : 'info'}>{outcome ? t(`mail.outcome.${outcome}`) : t('mail.outcome.sending')}</Status>
}
