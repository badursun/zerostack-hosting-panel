import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { Bot, CircleArrowUp, DatabaseBackup, GitBranch, Mail, Palette, Server, ShieldCheck, SlidersHorizontal } from 'lucide-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { api, ApiError } from '@/api/client'
import { putQueryData } from '@/api/cache'
import { useSessions, useSystem } from '@/api/hooks'
import { useSession } from '@/auth/session'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { formatBytes, formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { isLanguage, LANGUAGES, type MessageKey } from '@/i18n/i18n'
import { Backups } from './Backups'
import { Cloudflare } from './Cloudflare'
import { GitAccounts } from './GitAccounts'
import { AgentProviders } from './AgentProviders'
import { McpTokens } from './McpTokens'
import { AuditSettingsSection } from './AuditSettings'
import { KeyBackupSection } from './KeyBackup'
import { TwoFactorSection } from './TwoFactor'
import { Mail as MailSection } from './Mail'
import { UpdatePage } from './UpdatePage'
import { HoldingSettings } from './HoldingSettings'
import { SettingsCard } from './SettingsCard'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert, Field, Row } from '@/ui/form'
import { Select } from '@/ui/select'
import { CloudflareIcon } from '@/ui/brand-icon'
import { ConfirmDialog } from '@/ui/confirm'
import { AppearanceCard } from '@/theme/AppearanceCard'
import { useToast } from '@/ui/toast'

const sections = {
  appearance: { label: 'settings.nav.appearance', icon: Palette, body: () => <AppearanceCard /> },
  general: { label: 'settings.nav.general', icon: SlidersHorizontal, body: () => <General /> },
  security: { label: 'settings.nav.security', icon: ShieldCheck, body: () => <Security /> },
  git: { label: 'settings.nav.git', icon: GitBranch, body: () => <GitAccounts /> },
  ai: { label: 'settings.nav.ai', icon: Bot, body: () => <AiSettings /> },
  mail: { label: 'settings.nav.mail', icon: Mail, body: () => <MailSection /> },
  backups: { label: 'settings.nav.backups', icon: DatabaseBackup, body: () => <Backups /> },
  cloudflare: { label: 'settings.nav.cloudflare', icon: CloudflareIcon, body: () => <Cloudflare /> },
  update: { label: 'settings.nav.update', icon: CircleArrowUp, body: () => <UpdatePage /> },
  server: { label: 'settings.nav.server', icon: Server, body: () => <ServerInfo /> },
} as const satisfies Record<string, { label: MessageKey; icon: React.ComponentType<{ className?: string }>; body: () => React.ReactNode }>
type SectionName = keyof typeof sections

/** Settings with their own side menu: one subject per page (/settings/<section>). */
export function SettingsPage() {
  const { t } = useI18n()
  const { section } = useParams()
  const current: SectionName = section && section in sections ? (section as SectionName) : 'appearance'
  return (
    <div className="md:grid md:h-full md:grid-cols-[15rem_minmax(0,1fr)]">
      {/* The side menu fills the height and stays; only the section beside it scrolls. */}
      <div className="border-b p-4 sm:px-6 md:overflow-y-auto md:overscroll-contain md:border-e md:border-b-0 md:p-4">
        <div className="mb-3 grid gap-1 md:px-3 md:pt-1">
          <h1 className="text-lg font-semibold tracking-tight">{t('settings.title')}</h1>
          <p className="text-muted-foreground text-xs">{t('settings.subtitle')}</p>
        </div>
        <nav aria-label={t('settings.title')} className="flex flex-wrap gap-1 md:flex-col">
          {(Object.keys(sections) as SectionName[]).map((name) => {
            const { label, icon: Icon } = sections[name]
            return (
              <Link
                key={name}
                to={`/settings/${name}`}
                aria-current={name === current ? 'page' : undefined}
                className={cn(
                  'focus-visible:ring-ring/50 pointer-coarse:min-h-11 flex shrink-0 items-center gap-2 px-3 py-2 text-sm outline-none focus-visible:ring-[3px]',
                  name === current ? 'bg-accent text-accent-foreground font-medium' : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground',
                )}
              >
                <span aria-hidden="true">
                  <Icon className="size-4" />
                </span>
                {t(label)}
              </Link>
            )
          })}
        </nav>
      </div>
      <div key={current} data-settings-scroll="" className="min-w-0 p-4 sm:p-6 md:overflow-y-auto md:overscroll-contain md:p-8">
        <div className="grid max-w-4xl min-w-0 grid-cols-[minmax(0,1fr)] gap-6">{sections[current].body()}</div>
      </div>
    </div>
  )
}

function General() {
  return (
    <>
      <PanelLanguage />
      <PublicPages />
      <HoldingSettings />
    </>
  )
}

function AiSettings() {
  return (
    <>
      <AgentProviders />
      <McpTokens />
    </>
  )
}

function Security() {
  return (
    <>
      <PasswordForm />
      <TwoFactorSection />
      <KeyBackupSection />
      <Sessions />
      <AuditSettingsSection />
    </>
  )
}

function PanelLanguage() {
  const { t, lang, setLanguage } = useI18n()
  return (
    <SettingsCard title={t('settings.panelLanguage')} description={t('theme.hint')}>
      <Select
        aria-label={t('settings.panelLanguage')}
        className="w-fit"
        value={lang}
        onChange={(value) => isLanguage(value) && setLanguage(value)}
        options={LANGUAGES.map((code) => ({ value: code, label: t(`language.${code}`) }))}
      />
    </SettingsCard>
  )
}

/** What the installation's environment says; read-only here. */
function ServerInfo() {
  const { t, lang } = useI18n()
  const { setOnboarding } = useSession()
  const toast = useToast()
  const system = useSystem()
  const s = system.data
  return (
    <SettingsCard title={t('settings.nav.server')} description={t('settings.server.hint')}>
      <ErrorAlert message={system.isError ? errorMessage(t, system.error) : ''} />
      {s && (
        <div className="grid gap-3">
          <Row label={t('settings.server.version')}>{s.version}</Row>
          <Row label={t('settings.server.panel')}>{s.panel_host}</Row>
          <Row label={t('settings.server.preview')}>{s.preview_host || t('settings.server.off')}</Row>
          <Row label={t('settings.server.proxy')}>{s.proxy === 'none' ? t('settings.server.noProxy') : s.proxy === 'caddy' ? 'Caddy' : 'Traefik'}</Row>
          <Row label={t('settings.server.ips')}>{s.public_ips.join(', ') || t('settings.server.notSet')}</Row>
          <Row label={t('settings.server.checks')}>{t(s.domain_checks ? 'settings.server.on' : s.proxy === 'none' ? 'settings.server.checksNoProxy' : 'settings.server.checksNotSet')}</Row>
          <Row label={t('settings.server.upload')}>{formatBytes(lang, s.max_upload)}</Row>
        </div>
      )}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="mt-4 w-fit"
        onClick={() => void setOnboarding(true).catch((e: unknown) => toast(errorMessage(t, e), 'error'))}
      >
        {t('onboarding.openAgain')}
      </Button>
    </SettingsCard>
  )
}

function PublicPages() {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  type View = { public_pages_language: string; version?: string }
  const settings = useQuery({ queryKey: ['settings'], queryFn: () => api<View>('GET', '/api/settings') })
  const [selected, setSelected] = useState<string | null>(null)
  const [conflict, setConflict] = useState<{ current: View; changes: string[] } | null>(null)
  const save = useMutation({
    mutationFn: (v: { language: string; version: string }) =>
      api<View>('PUT', '/api/settings', { public_pages_language: v.language, version: v.version }),
    onSuccess: (r) => {
      putQueryData(qc, ['settings'], r)
      setSelected(null)
      setConflict(null)
      toast(t('common.saved'))
    },
    onError: (e, v) => {
      const cur = conflictCurrent<View>(e)
      if (cur) {
        setConflict({
          current: cur,
          changes: objectChanges(
            t,
            { public_pages_language: settings.data?.public_pages_language ?? 'en' },
            { public_pages_language: cur.public_pages_language },
            { public_pages_language: t('settings.publicPages') },
          ),
        })
        return
      }
      toast(errorMessage(t, e), 'error')
      setSelected(null)
      void v
    },
  })
  const send = (language: string, version: string) => {
    setConflict(null)
    save.mutate({ language, version })
  }
  return (
    <SettingsCard title={t('settings.publicPages')} description={t('settings.publicPages.hint')}>
      <Select
        aria-label={t('settings.publicPages')}
        className="w-fit"
        value={selected ?? settings.data?.public_pages_language ?? 'en'}
        disabled={!settings.isSuccess || save.isPending}
        onChange={(value) => {
          setSelected(value)
          send(value, settings.data?.version ?? '')
        }}
        options={[
          { value: 'en', label: t('language.en') },
          { value: 'tr', label: t('language.tr') },
          { value: 'auto', label: t('settings.publicPages.auto') },
        ]}
      />
      {conflict && (
        <div className="mt-3">
          <ConflictNotice
            changes={conflict.changes}
            busy={save.isPending}
            onReload={() => {
              putQueryData(qc, ['settings'], conflict.current)
              setSelected(null)
              save.reset()
              setConflict(null)
            }}
            onApplyMine={() => send(selected ?? conflict.current.public_pages_language, conflict.current.version ?? '')}
          />
        </div>
      )}
    </SettingsCard>
  )
}

function PasswordForm() {
  const { t } = useI18n()
  const toast = useToast()
  const { reload } = useSession()
  const qc = useQueryClient()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState('')
  const [currentError, setCurrentError] = useState('')
  const change = useMutation({
    mutationFn: () => api('POST', '/api/account/password', { current_password: current, new_password: next }),
    onSuccess: async () => {
      setCurrent('')
      setNext('')
      setRepeat('')
      setError('')
      setCurrentError('')
      await reload()
      await qc.invalidateQueries({ queryKey: ['sessions'] })
      toast(t('settings.password.changed'))
    },
    onError: (e) => {
      if (e instanceof ApiError && e.code === 'auth.invalid_current_password') {
        setError('')
        setCurrentError(errorMessage(t, e))
        return
      }
      setCurrentError('')
      setError(errorMessage(t, e))
    },
  })
  return (
    <SettingsCard title={t('settings.password')} description={t('settings.password.hint')}>
      <form
        className="grid max-w-md gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (next !== repeat) {
            setError(t('setup.mismatch'))
            return
          }
          change.mutate()
        }}
      >
        <ErrorAlert message={error} />
        <Field id="current" type="password" autoComplete="current-password" label={t('settings.password.current')} required value={current} error={currentError} onChange={(e) => { setCurrent(e.target.value); if (currentError) setCurrentError('') }} />
        <Field id="next" type="password" autoComplete="new-password" minLength={12} label={t('settings.password.new')} hint={t('setup.passwordHint', { min: 12 })} required value={next} onChange={(e) => setNext(e.target.value)} />
        <Field id="repeat" type="password" autoComplete="new-password" label={t('setup.repeat')} required value={repeat} onChange={(e) => setRepeat(e.target.value)} />
        <div>
          <Button type="submit" disabled={change.isPending}>
            {t('settings.password.submit')}
          </Button>
        </div>
      </form>
    </SettingsCard>
  )
}

function Sessions() {
  const { t, lang } = useI18n()
  const toast = useToast()
  const sessions = useSessions()
  const qc = useQueryClient()
  const endOthers = useMutation({
    mutationFn: () => api<{ ended: number }>('DELETE', '/api/account/sessions'),
    onSuccess: (r) => {
      toast(t('settings.sessions.ended', { count: r.ended }))
      void qc.invalidateQueries({ queryKey: ['sessions'] })
    },
  })
  const others = (sessions.data ?? []).filter((s) => !s.current).length
  const [confirm, setConfirm] = useState(false)
  return (
    <SettingsCard
      title={t('settings.sessions')}
      description={t('settings.sessions.hint')}
      action={
        <Button variant="outline" size="sm" disabled={others === 0 || endOthers.isPending} onClick={() => setConfirm(true)}>
          {t('settings.sessions.endOthers')}
        </Button>
      }
    >
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t('settings.sessions.endOthers')}
        confirmLabel={t('settings.sessions.endOthers')}
        description={<p>{t('settings.sessions.endExplain', { count: others })}</p>}
        onConfirm={() => endOthers.mutateAsync()}
      />
      <ul className="divide-y rounded-lg border text-sm">
        {(sessions.data ?? []).map((s) => (
          <li key={s.created_at + s.ip} className="grid gap-0.5 px-3 py-2.5">
            <span className="truncate">{s.user_agent}</span>
            <span className="text-muted-foreground text-xs">
              {s.ip} · {t('settings.sessions.lastSeen', { time: formatDateTime(lang, s.last_seen) })}
              {s.current && ` · ${t('settings.sessions.current')}`}
            </span>
          </li>
        ))}
      </ul>
    </SettingsCard>
  )
}
