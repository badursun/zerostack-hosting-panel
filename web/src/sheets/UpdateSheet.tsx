import { useEffect, useState, type FormEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { CircleArrowUp, DatabaseBackup, Globe, Power, RotateCcw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { ApiError, api } from '@/api/client'
import { putQueryData } from '@/api/cache'
import { keys, updateApi } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { updateCodeText, updateErrorText } from '@/lib/update'
import { Console, type ConsoleLine } from '@/ui/console'
import { Field } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { useToast } from '@/ui/toast'
import { ToolIntro, ToolRunning } from '@/ui/tool'

type Phase = 'plan' | 'password' | 'progress' | 'result'
type RunStatus = 'installing' | 'restarting' | 'reconnecting' | 'proving'
type Outcome =
  | { kind: 'ok'; version: string }
  | { kind: 'rolledBack'; version: string }
  | { kind: 'failed'; code: string }
  | { kind: 'timedOut' }
type Run = { jobId: number; target: string; from: string }

const STEP_MS = 1000
// Longer than the download and two trials of two minutes, after which the old version is back.
const WAIT_MS = 600_000

/**
 * Updating the panel from a signed release: what will happen first, the password, the running
 * job with its restart, then the result. The sheet never starts anything before the plan is shown.
 */
export function UpdateSheet({
  open,
  onClose,
  from,
  target,
  onUpdated,
  pollMs = STEP_MS,
  timeoutMs = WAIT_MS,
}: {
  open: boolean
  onClose: () => void
  /** Closing after a successful update: the page loads the new version's panel, whose "What's
   * new" then opens by itself. The browser still runs the old version's code until then. */
  onUpdated?: () => void
  from: string
  target: string
  pollMs?: number
  timeoutMs?: number
}) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [phase, setPhase] = useState<Phase>('plan')
  const [fromVersion, setFromVersion] = useState(from)
  const [version, setVersion] = useState(target)
  const [changedNotice, setChangedNotice] = useState('')
  const [password, setPassword] = useState('')
  const [passwordError, setPasswordError] = useState('')
  const [applying, setApplying] = useState(false)
  const [run, setRun] = useState<Run | null>(null)
  const [status, setStatus] = useState<RunStatus>('installing')
  const [lines, setLines] = useState<ConsoleLine[]>([])
  const [outcome, setOutcome] = useState<Outcome | null>(null)

  const [wasOpen, setWasOpen] = useState(open)
  if (open !== wasOpen) {
    setWasOpen(open)
    if (open) {
      setPhase('plan')
      setFromVersion(from)
      setVersion(target)
      setChangedNotice('')
      setPassword('')
      setPasswordError('')
      setApplying(false)
      setRun(null)
      setStatus('installing')
      setLines([])
      setOutcome(null)
    }
  }

  useEffect(() => {
    if (!run) return
    let stopped = false
    let timer: number | undefined
    const started = Date.now()
    let waitingRestart = false
    let sawOffline = false

    const addLine = (key: string, tone: ConsoleLine['tone'], text: string) => {
      if (stopped) return
      setLines((list) => {
        if (list.some((line) => line.key === key)) return list.map((line) => (line.key === key ? { ...line, text } : line))
        return [...list, { key, tone, text }]
      })
    }

    const finish = (result: Outcome) => {
      if (stopped) return
      stopped = true
      if (result.kind === 'ok') {
        toast(t('update.toast.done', { version: result.version }))
        void qc.invalidateQueries({ queryKey: ['system'] })
        void qc.invalidateQueries({ queryKey: keys.update })
      } else {
        toast(t(result.kind === 'timedOut' ? 'update.toast.timeout' : 'update.toast.failed'), 'error')
        void qc.invalidateQueries({ queryKey: keys.update })
      }
      setOutcome(result)
      setPhase('result')
    }

    const schedule = () => {
      if (!stopped) {
        timer = window.setTimeout(() => {
          void tick()
        }, pollMs)
      }
    }

    async function tick() {
      if (stopped) return
      if (Date.now() - started > timeoutMs) {
        addLine('timeout', 'bad', t('update.console.timeout'))
        finish({ kind: 'timedOut' })
        return
      }
      try {
        const info = await updateApi.get()
        if (stopped) return
        if (info.version === run!.target) {
          putQueryData(qc, keys.update, info)
          addLine('back', 'ok', t('update.console.back', { version: info.version }))
          if (info.trial) {
            // It runs, but is taken back when it does not prove healthy: not a success yet.
            addLine('proving', 'dim', t('update.console.proving'))
            setStatus('proving')
            schedule()
            return
          }
          finish({ kind: 'ok', version: info.version })
          return
        }
        if (info.version === run!.from && info.blocked.includes(run!.target)) {
          putQueryData(qc, keys.update, info)
          addLine('error', 'bad', t('update.console.failed', { error: updateCodeText(t, info.job.error || 'update.interrupted') }))
          finish({ kind: 'rolledBack', version: info.version })
          return
        }
        const job = info.job.id === run!.jobId ? info.job : null
        if (job?.state === 'failed') {
          putQueryData(qc, keys.update, info)
          const code = job.error || 'update.internal'
          addLine('error', 'bad', t('update.console.failed', { error: updateCodeText(t, code) }))
          if (code === 'update.interrupted') finish({ kind: 'rolledBack', version: info.version })
          else finish({ kind: 'failed', code })
          return
        }
        if (job?.state === 'done') {
          waitingRestart = true
          addLine('installed', 'dim', t('update.console.installed', { version: run!.target }))
          addLine('restarting', 'warn', t('update.console.restarting'))
          setStatus('restarting')
        } else {
          if (!waitingRestart) addLine('installing', 'dim', t('update.console.installing', { version: run!.target }))
          setStatus('installing')
        }
        schedule()
      } catch (err) {
        if (stopped) return
        if (err instanceof ApiError && err.status >= 400 && err.status < 500) {
          addLine('error', 'bad', t('update.console.failed', { error: updateErrorText(t, err) }))
          finish({ kind: 'failed', code: err.code })
          return
        }
        if (!sawOffline) {
          sawOffline = true
          addLine('restarting', 'warn', t('update.console.restarting'))
        }
        setStatus('reconnecting')
        try {
          const health = await api<{ status: string; version: string }>('GET', '/api/health')
          if (stopped) return
          // Whether it stays is only known from the update answer, on the next tick.
          if (health.version === run!.target) addLine('back', 'ok', t('update.console.back', { version: health.version }))
          else addLine('waiting', 'dim', t('update.console.waitingPanel'))
        } catch {
          // Still restarting: try again on the next tick.
        }
        schedule()
      }
    }

    void tick()
    return () => {
      stopped = true
      if (timer !== undefined) window.clearTimeout(timer)
    }
  }, [run, pollMs, timeoutMs, t, toast, qc])

  async function changedRelease(nextVersion: string) {
    setPassword('')
    try {
      const fresh = await updateApi.get()
      putQueryData(qc, keys.update, fresh)
      if (fresh.available && fresh.release.version) {
        if (fresh.release.version !== version) {
          setFromVersion(fresh.version)
          setVersion(fresh.release.version)
          setChangedNotice(t('update.notice.releaseChanged', { version: fresh.release.version }))
          toast(t('update.toast.releaseChanged', { version: fresh.release.version }), 'error')
        } else {
          setChangedNotice(t('update.notice.releaseChangedGeneric'))
          toast(t('errors.update.release_changed', { version: fresh.release.version || nextVersion || version }), 'error')
        }
        setPhase('plan')
        return
      }
      toast(t('errors.update.release_changed', { version: nextVersion || version }), 'error')
      onClose()
    } catch (err) {
      if (nextVersion && nextVersion !== version) {
        // The server named the version that replaced the one shown; keep the flow usable.
        setVersion(nextVersion)
        setChangedNotice(t('update.notice.releaseChanged', { version: nextVersion }))
        toast(t('update.toast.releaseChanged', { version: nextVersion }), 'error')
        setPhase('plan')
        void qc.invalidateQueries({ queryKey: keys.update })
        return
      }
      toast(updateErrorText(t, err), 'error')
    }
  }

  async function submitPassword(e: FormEvent) {
    e.preventDefault()
    if (applying || !password) return
    setApplying(true)
    setPasswordError('')
    try {
      const res = await updateApi.apply(password, version)
      setPassword('')
      setLines([{ key: 'started', tone: 'dim', text: t('update.console.started', { version }) }])
      setStatus('installing')
      setPhase('progress')
      setRun({ jobId: res.job_id, target: version, from: fromVersion })
    } catch (err) {
      if (err instanceof ApiError && err.code === 'update.release_changed') {
        await changedRelease(typeof err.params.version === 'string' ? err.params.version : '')
        return
      }
      if (err instanceof ApiError && err.code === 'update.invalid_password') {
        setPasswordError(updateErrorText(t, err))
        return
      }
      toast(updateErrorText(t, err), 'error')
    } finally {
      setApplying(false)
    }
  }

  function close() {
    if (phase === 'progress') return
    onClose()
    if (outcome?.kind === 'ok') onUpdated?.()
  }

  const step = phase === 'plan' ? 1 : phase === 'password' ? 2 : phase === 'progress' ? 3 : 4
  const labels = [t('update.step.plan'), t('update.step.password'), t('update.step.progress'), t('update.step.result')]
  const footer =
    phase === 'plan' ? (
      <>
        <Button type="button" variant="outline" onClick={close}>
          {t('common.cancel')}
        </Button>
        <Button
          type="button"
          onClick={() => {
            setPasswordError('')
            setPhase('password')
          }}
        >
          {t('update.continue')}
        </Button>
      </>
    ) : phase === 'password' ? (
      <>
        <Button
          type="button"
          variant="outline"
          disabled={applying}
          onClick={() => {
            setPassword('')
            setPasswordError('')
            setPhase('plan')
          }}
        >
          {t('update.back')}
        </Button>
        <Button type="submit" form="update-password-form" disabled={!password || applying}>
          {applying ? t('update.starting') : t('update.start')}
        </Button>
      </>
    ) : phase === 'result' ? (
      <Button type="button" onClick={close}>
        {t('common.done')}
      </Button>
    ) : undefined

  return (
    <StackableSheet
      open={open}
      onOpenChange={(next) => {
        if (!next) close()
      }}
      title={t('update.sheetTitle', { version })}
      size="md"
      busy={phase === 'progress'}
      footer={footer}
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        <Steps step={step} labels={labels} />
        {phase === 'plan' && (
          <div className="grid gap-4">
            {changedNotice && (
              <Notice kind="warn">
                <p>{changedNotice}</p>
              </Notice>
            )}
            <ToolIntro
              icon={CircleArrowUp}
              tint="blue"
              title={t('update.plan.title', { version })}
              facts={[
                { icon: CircleArrowUp, text: t('update.plan.version', { from: fromVersion, to: version }) },
                { icon: DatabaseBackup, text: t('update.plan.backup') },
                { icon: Power, text: t('update.plan.panel') },
                { icon: Globe, text: t('update.plan.sites') },
                { icon: RotateCcw, text: t('update.plan.rollback') },
              ]}
            />
          </div>
        )}
        {phase === 'password' && (
          <form id="update-password-form" className="grid gap-4" onSubmit={(e) => void submitPassword(e)}>
            <p className="text-muted-foreground text-sm">{t('update.passwordIntro', { from: fromVersion, version })}</p>
            <Field
              id="update-password"
              type="password"
              autoComplete="current-password"
              label={t('update.passwordLabel')}
              hint={t('update.passwordHint')}
              error={passwordError}
              required
              value={password}
              onChange={(e) => {
                setPassword(e.target.value)
                setPasswordError('')
              }}
            />
          </form>
        )}
        {phase === 'progress' && (
          <div className="grid gap-4">
            <ToolRunning
              title={t(
                status === 'installing'
                  ? 'update.running.installing'
                  : status === 'restarting'
                    ? 'update.running.restarting'
                    : status === 'proving'
                      ? 'update.running.proving'
                      : 'update.running.reconnecting',
                { version },
              )}
              hint={t('update.running.hint')}
            />
            <Console label={t('update.progress.log')} lines={lines} className="h-48" />
          </div>
        )}
        {phase === 'result' && outcome && (
          <Notice kind={outcome.kind === 'ok' ? 'ok' : outcome.kind === 'timedOut' ? 'warn' : 'bad'}>
            {outcome.kind === 'ok' && (
              <>
                <p className="font-medium">{t('update.result.okTitle', { version: outcome.version })}</p>
                <p>{t('update.result.okBody')}</p>
              </>
            )}
            {outcome.kind === 'rolledBack' && (
              <>
                <p className="font-medium">{t('update.result.rolledBackTitle')}</p>
                <p>{t('update.result.rolledBackBody', { version: outcome.version })}</p>
              </>
            )}
            {outcome.kind === 'failed' && (
              <>
                <p className="font-medium">{t('update.result.failedTitle')}</p>
                <p>{t('update.result.failedBody', { version: fromVersion })}</p>
                <p className="text-xs">{updateCodeText(t, outcome.code)}</p>
              </>
            )}
            {outcome.kind === 'timedOut' && (
              <>
                <p className="font-medium">{t('update.result.timeoutTitle')}</p>
                <p>{t('update.result.timeoutBody')}</p>
              </>
            )}
          </Notice>
        )}
      </div>
    </StackableSheet>
  )
}
