import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router'
import { ArrowRight, Check, CircleAlert, CircleArrowUp, Cloud, DatabaseBackup, KeyRound, Mail as MailIcon, Minus, OctagonAlert, PartyPopper, RefreshCw, Server, ShieldCheck, Smartphone, type LucideIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { api } from '@/api/client'
import { useCloudflareAccounts, useKeyBackup } from '@/api/hooks'
import type { BackupOverview, MailSettings, ServerCheck } from '@/api/types'
import { useSession } from '@/auth/session'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { Logo, Wordmark } from '@/layout/Logo'
import { formatBytes } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Backups } from '@/pages/Backups'
import { KeyBackupBody } from '@/pages/KeyBackup'
import { Cloudflare } from '@/pages/Cloudflare'
import { Mail } from '@/pages/Mail'
import { TwoFactorSection, useTwoFactor } from '@/pages/TwoFactor'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { useToast } from '@/ui/toast'
import { LanguageSwitch } from './LanguageSwitch'

const steps = ['server', 'key', 'twofa', 'mail', 'cloudflare', 'backup', 'ready'] as const
type Step = (typeof steps)[number]
const icons: Record<Step, LucideIcon> = { server: Server, key: KeyRound, twofa: Smartphone, mail: MailIcon, cloudflare: Cloud, backup: DatabaseBackup, ready: PartyPopper }

/** After the administrator was created: what the server has and lacks, then the services, each of which
 * can wait. The same cards as in the settings, so nothing has to be learned twice. */
export function OnboardingScreen() {
  const { t } = useI18n()
  const { setOnboarding } = useSession()
  const navigate = useNavigate()
  const toast = useToast()
  const [at, setAt] = useState(0)
  const [leaving, setLeaving] = useState(false)
  const step = steps[at] ?? 'ready'
  const Icon = icons[step]
  const done = useDone()
  const set = step === 'server' || step === 'ready' ? true : done[step]

  async function leave(to: string) {
    setLeaving(true)
    try {
      await setOnboarding(false)
      void navigate(to)
    } catch (e) {
      toast(errorMessage(t, e), 'error')
      setLeaving(false)
    }
  }
  return (
    <div className="bg-muted/40 flex min-h-dvh flex-col">
      <header className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-6">
        <span className="flex items-center gap-2.5">
          <Logo />
          <Wordmark name={t('app.name')} />
        </span>
        <span className="flex items-center gap-2">
          <LanguageSwitch />
          {step !== 'ready' && (
            <Button type="button" variant="ghost" size="sm" disabled={leaving} onClick={() => void leave('/')}>
              {t('onboarding.skipAll')}
            </Button>
          )}
        </span>
      </header>
      <main className="mx-auto grid w-full max-w-3xl flex-1 grid-cols-[minmax(0,1fr)] content-start gap-6 px-4 py-6 sm:py-10">
        <Steps step={at + 1} labels={steps.map((s) => t(`onboarding.${s}`))} />
        <div className="flex items-start gap-4">
          <Icon aria-hidden="true" className="text-muted-foreground mt-0.5 size-6 shrink-0" />
          <div className="grid gap-1">
            <h1 className="text-lg font-semibold">{t(`onboarding.${step}.title`)}</h1>
            <p className="text-muted-foreground text-sm">{t(`onboarding.${step}.text`)}</p>
          </div>
        </div>
        <div key={step} className="grid grid-cols-[minmax(0,1fr)] gap-6">
          {step === 'server' && <ServerChecks onNext={() => setAt(at + 1)} />}
          {step === 'key' && <KeyBackupBody />}
          {step === 'twofa' && <TwoFactorSection />}
          {step === 'mail' && <Mail firstSteps />}
          {step === 'cloudflare' && <Cloudflare />}
          {step === 'backup' && <Backups />}
          {step === 'ready' && <Summary done={done} leaving={leaving} onOpen={(s) => setAt(steps.indexOf(s))} onLeave={(to) => void leave(to)} />}
        </div>
      </main>
      <footer className="bg-background sticky bottom-0 border-t pb-[env(safe-area-inset-bottom)]">
        <div className="mx-auto flex w-full max-w-3xl flex-wrap items-center justify-between gap-2 px-4 py-3">
          <Button type="button" variant="ghost" disabled={at === 0 || leaving} onClick={() => setAt(at - 1)}>
            {t('common.back')}
          </Button>
          {step === 'ready' ? (
            <span className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" disabled={leaving} onClick={() => void leave('/')}>
                {t('onboarding.toPanel')}
              </Button>
              <Button type="button" disabled={leaving} onClick={() => void leave('/?new=1')}>
                {t('onboarding.firstSite')}
                <ArrowRight aria-hidden="true" />
              </Button>
            </span>
          ) : (
            <Button type="button" variant={set ? 'default' : 'outline'} disabled={leaving} onClick={() => setAt(at + 1)}>
              {t(set ? 'onboarding.next' : 'onboarding.later')}
              <ArrowRight aria-hidden="true" />
            </Button>
          )}
        </div>
      </footer>
    </div>
  )
}

type Done = Record<'key' | 'twofa' | 'mail' | 'cloudflare' | 'backup', boolean>

/** Which services are set up, from the same answers the cards show. */
function useDone(): Done {
  const mail = useQuery({ queryKey: ['mail', 'settings'], queryFn: () => api<MailSettings>('GET', '/api/mail/settings') })
  const accounts = useCloudflareAccounts()
  const keyBackup = useKeyBackup()
  const backups = useQuery({ queryKey: ['backups'], queryFn: () => api<BackupOverview>('GET', '/api/backups') })
  const twofa = useTwoFactor()
  return {
    key: !!keyBackup.data?.confirmed,
    twofa: !!twofa.data?.enabled,
    mail: !!mail.data?.primary && mail.data.recipients.length > 0,
    cloudflare: !!accounts.data?.length,
    backup: !!backups.data?.configured,
  }
}

// Checks in ink; only what needs a look carries a status colour (ADR-0026).
const signs = {
  ok: { Icon: Check, sign: 'text-foreground', text: 'text-muted-foreground' },
  warn: { Icon: CircleAlert, sign: 'text-[var(--status-warn-fg)]', text: 'text-foreground' },
  bad: { Icon: OctagonAlert, sign: 'text-[var(--status-bad-fg)]', text: 'text-[var(--status-bad-fg)]' },
} as const
const checkIds = ['storage', 'origin', 'proxy', 'address', 'panel', 'preview'] as const

/** What the server should have, each with what to do when it does not. */
function ServerChecks({ onNext }: { onNext: () => void }) {
  const { t, lang } = useI18n()
  const checks = useQuery({ queryKey: ['onboarding', 'checks'], queryFn: () => api<{ checks: ServerCheck[] }>('GET', '/api/onboarding/checks').then((r) => r.checks), staleTime: 0, gcTime: 0, retry: false })
  if (checks.isError && !checks.isFetching)
    return (
      <div className="grid gap-3">
        <ErrorAlert message={errorMessage(t, checks.error)} />
        <Button type="button" variant="outline" className="w-fit" onClick={() => void checks.refetch()}>
          {t('common.retry')}
        </Button>
      </div>
    )
  const list = checks.data ?? []
  const open = list.filter((c) => c.status !== 'ok')
  const params = (c: ServerCheck) => {
    const free = typeof c.params.free === 'number' ? formatBytes(lang, c.params.free) : ''
    const name = c.params.name === 'caddy' ? 'Caddy' : 'Traefik'
    return { ...c.params, free, name }
  }
  const text = (c: ServerCheck) => t(`onboarding.check.${c.id}.${c.state}` as MessageKey, params(c))
  const note = (c: ServerCheck) => (c.note ? t(`onboarding.check.note.${c.note}` as MessageKey, params(c)) : '')
  return (
    <div className="grid gap-4" aria-busy={checks.isFetching}>
      <div role="status">
        {checks.isFetching ? (
          <p className="flex items-center gap-2 text-sm font-medium">
            <RefreshCw aria-hidden="true" className="text-primary size-4 animate-spin motion-reduce:animate-none" />
            {t('onboarding.checking')}
          </p>
        ) : (
          <Notice kind={open.length === 0 ? 'ok' : open.some((c) => c.status === 'bad') ? 'bad' : 'warn'}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="min-w-0">{open.length === 0 ? t('onboarding.allGood') : t('onboarding.toDo', { count: open.length })}</span>
              {open.length > 0 && (
                <Button type="button" size="sm" variant="outline" className="w-fit" onClick={onNext}>
                  {t('onboarding.next')}
                  <ArrowRight aria-hidden="true" />
                </Button>
              )}
            </div>
          </Notice>
        )}
      </div>
      <ul aria-label={t('onboarding.server')} className="bg-background divide-y border">
        {list.length === 0
          ? checkIds.slice(0, 5).map((id) => (
              <li key={id} className="flex items-center gap-3 px-4 py-3">
                <Skeleton className="size-[18px]" />
                <span className="grid flex-1 gap-1">
                  <span className="text-sm font-medium">{t(`onboarding.check.${id}`)}</span>
                  <Skeleton className="h-3 w-48" />
                </span>
              </li>
            ))
          : list.map((c) => {
              const { Icon, sign, text: color } = signs[c.status]
              return (
                <li key={c.id} data-status={c.status} className="flex items-start gap-3 px-4 py-3">
                  <Icon aria-hidden="true" className={cn('mt-0.5 size-[18px] shrink-0', sign)} />
                  <span className="grid min-w-0 gap-0.5">
                    <span className="text-sm font-medium">{t(`onboarding.check.${c.id}` as MessageKey)}</span>
                    <span className={cn('text-xs break-words', color)}>{text(c)}</span>
                    {c.note && <span className="text-muted-foreground text-xs break-words">{note(c)}</span>}
                  </span>
                </li>
              )
            })}
      </ul>
      <Button type="button" variant="outline" size="sm" className="w-fit" disabled={checks.isFetching} onClick={() => void checks.refetch()}>
        <RefreshCw aria-hidden="true" />
        {t('onboarding.checkAgain')}
      </Button>
    </div>
  )
}

/** What was set up and what was left out, then what stays with the server and the updates. */
function Summary({ done, leaving, onOpen, onLeave }: { done: Done; leaving: boolean; onOpen: (step: Step) => void; onLeave: (to: string) => void }) {
  const { t } = useI18n()
  return (
    <ul aria-label={t('onboarding.ready')} className="bg-background divide-y border">
      {(['key', 'twofa', 'mail', 'cloudflare', 'backup'] as const).map((s) => (
        <li key={s} className="flex items-center gap-3 px-4 py-3">
          {done[s] ? (
            <Check aria-hidden="true" className="text-foreground size-[18px] shrink-0" />
          ) : (
            <Minus aria-hidden="true" className="text-muted-foreground size-[18px] shrink-0" />
          )}
          <span className="grid min-w-0 flex-1 gap-0.5">
            <span className="text-sm font-medium">{t(`onboarding.${s}`)}</span>
            <span className="text-muted-foreground text-xs">{t(done[s] ? 'onboarding.isSet' : `onboarding.${s}.without`)}</span>
          </span>
          {!done[s] && (
            <Button type="button" variant="outline" size="sm" onClick={() => onOpen(s)}>
              {t('onboarding.setUp')}
            </Button>
          )}
        </li>
      ))}
      <li className="flex items-center gap-3 px-4 py-3">
        <CircleArrowUp aria-hidden="true" className="text-muted-foreground size-[18px] shrink-0" />
        <span className="grid min-w-0 flex-1 gap-0.5">
          <span className="text-sm font-medium">{t('onboarding.updates')}</span>
          <span className="text-muted-foreground text-xs">{t('onboarding.updates.text')}</span>
        </span>
        <Button type="button" variant="outline" size="sm" disabled={leaving} onClick={() => onLeave('/settings/update')}>
          {t('onboarding.open')}
        </Button>
      </li>
      <li className="flex items-center gap-3 px-4 py-3">
        <ShieldCheck aria-hidden="true" className="text-muted-foreground size-[18px] shrink-0" />
        <span className="grid min-w-0 flex-1 gap-0.5">
          <span className="text-sm font-medium">{t('onboarding.firewall')}</span>
          <span className="text-muted-foreground text-xs">{t('onboarding.firewall.text')}</span>
        </span>
      </li>
    </ul>
  )
}
