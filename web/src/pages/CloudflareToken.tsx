import { useState } from 'react'
import { Check, CircleHelp, ExternalLink, RefreshCw, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import type { CloudflarePermissionStatus } from '@/api/types'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText } from '@/lib/cloudflare'
import { TOKEN_PERMISSIONS, TOKENS_URL, permissionScope, tokenLink, type TokenPermission } from '@/lib/cloudflare-token'
import { cn } from '@/lib/utils'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Status } from '@/ui/status'
import { useTokenCheck } from './useTokenCheck'

/** One line as Cloudflare's form has it, and what the panel does with it. */
function PermissionLine({ permission, children, aside }: { permission: TokenPermission; children?: React.ReactNode; aside?: React.ReactNode }) {
  const { t } = useI18n()
  return (
    <li className="flex items-start gap-3 py-2">
      {children}
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="font-medium break-words">
          {permission.group} <span className="text-muted-foreground font-normal">→ {permission.level}</span>
          {'optional' in permission && permission.optional && (
            <span className="text-muted-foreground ml-1.5 text-xs font-normal">{t('cloudflare.guide.optional')}</span>
          )}
        </span>
        <span className="text-muted-foreground text-xs">{t(`cloudflare.use.${permission.name}`)}</span>
      </span>
      {aside}
    </li>
  )
}

export const TOKEN_GUIDE_STORAGE_KEY = 'zerostack.cloudflare-token-checklist.v1'
const GUIDE_KEY = TOKEN_GUIDE_STORAGE_KEY
const GUIDE_STEPS = ['open', 'zone', 'account', 'scope', 'finish'] as const
type GuideStepId = (typeof GUIDE_STEPS)[number]
type GuideDone = Record<GuideStepId, boolean>

const emptyDone = (): GuideDone => ({ open: false, zone: false, account: false, scope: false, finish: false })

function readGuideDone(): GuideDone {
  const done = emptyDone()
  try {
    const raw = JSON.parse(localStorage.getItem(GUIDE_KEY) ?? 'null') as unknown
    if (raw && typeof raw === 'object') {
      for (const id of GUIDE_STEPS) if ((raw as Record<string, unknown>)[id] === true) done[id] = true
    }
  } catch {
    /* storage is unavailable or corrupt: the checklist starts unchecked */
  }
  return done
}

function writeGuideDone(done: GuideDone) {
  try {
    localStorage.setItem(GUIDE_KEY, JSON.stringify(done))
  } catch {
    /* storage is unavailable: the checklist still works for this visit */
  }
}

/** The token creation checklist belongs to this browser installation, not to the server. */
export function clearTokenGuideProgress() {
  try {
    localStorage.removeItem(GUIDE_KEY)
  } catch {
    /* nothing to clear */
  }
}

function Step({
  n,
  title,
  checked,
  onChange,
  children,
}: {
  n: number
  title: string
  checked: boolean
  onChange: (checked: boolean) => void
  children?: React.ReactNode
}) {
  const { t } = useI18n()
  return (
    <li className="flex gap-3">
      <span aria-hidden="true" className="bg-muted flex size-6 shrink-0 items-center justify-center text-xs font-medium">
        {n}
      </span>
      <div className="grid min-w-0 flex-1 gap-2">
        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
          <p className="min-w-0 leading-6 font-medium">{title}</p>
          <label className="text-muted-foreground pointer-coarse:min-h-11 inline-flex shrink-0 items-center gap-1.5 text-xs">
            <input
              type="checkbox"
              className="accent-primary size-4"
              checked={checked}
              aria-label={t('cloudflare.guide.doneStep', { title })}
              onChange={(e) => onChange(e.target.checked)}
            />
            {t('cloudflare.guide.done')}
          </label>
        </div>
        {children}
      </div>
    </li>
  )
}

/** How to make the token at Cloudflare, step by step, in the order of Cloudflare's own form. */
export function TokenGuide() {
  const { t } = useI18n()
  const [done, setDone] = useState<GuideDone>(readGuideDone)
  const mark = (id: GuideStepId, checked: boolean) =>
    setDone((prev) => {
      const next = { ...prev, [id]: checked }
      writeGuideDone(next)
      return next
    })
  const filled = TOKEN_PERMISSIONS.filter((p) => 'link' in p)
  const byHand = TOKEN_PERMISSIONS.filter((p) => !('link' in p))
  const byHandZone = byHand.filter((p) => permissionScope(p) === 'zone')
  const byHandAccount = byHand.filter((p) => permissionScope(p) === 'account')
  return (
    <ol aria-label={t('cloudflare.guide.title')} className="grid gap-5 text-sm">
      <Step n={1} title={t('cloudflare.guide.open')} checked={done.open} onChange={(v) => mark('open', v)}>
        <p className="text-muted-foreground text-xs">{t('cloudflare.guide.openHint')}</p>
        <Button asChild variant="outline" size="sm" className="w-fit max-sm:w-full">
          <a href={tokenLink()} target="_blank" rel="noopener noreferrer">
            {t('cloudflare.tokenLink')}
            <ExternalLink aria-hidden="true" />
          </a>
        </Button>
        <ul className="divide-y border px-3">
          {filled.map((p) => (
            <PermissionLine key={p.name} permission={p} />
          ))}
        </ul>
      </Step>
      <Step n={2} title={t('cloudflare.guide.add')} checked={done.zone} onChange={(v) => mark('zone', v)}>
        <p className="text-muted-foreground text-xs">{t('cloudflare.guide.addHint')}</p>
        <ul className="divide-y border px-3">
          {byHandZone.map((p) => (
            <PermissionLine key={p.name} permission={p} />
          ))}
        </ul>
      </Step>
      <Step n={3} title={t('cloudflare.guide.account')} checked={done.account} onChange={(v) => mark('account', v)}>
        <p className="text-muted-foreground text-xs">{t('cloudflare.guide.accountHint')}</p>
        {byHandAccount.length > 0 && (
          <ul className="divide-y border px-3">
            {byHandAccount.map((p) => (
              <PermissionLine key={p.name} permission={p} />
            ))}
          </ul>
        )}
      </Step>
      <Step n={4} title={t('cloudflare.guide.zones')} checked={done.scope} onChange={(v) => mark('scope', v)}>
        <p className="text-muted-foreground text-xs">{t('cloudflare.guide.zonesHint')}</p>
      </Step>
      <Step n={5} title={t('cloudflare.guide.finish')} checked={done.finish} onChange={(v) => mark('finish', v)} />
    </ol>
  )
}

// Checks in ink; only a missing permission carries a status colour (ADR-0026).
const signs: Record<CloudflarePermissionStatus, { Icon: typeof Check; box: string }> = {
  ok: { Icon: Check, box: 'text-foreground' },
  readable: { Icon: Check, box: 'text-muted-foreground' },
  missing: { Icon: X, box: 'text-[var(--status-bad-fg)]' },
  unknown: { Icon: CircleHelp, box: 'text-muted-foreground' },
}

/** Tries the token's permissions, each line as its answer comes, and says what is missing and what
 * does not work without it. */
export function TokenCheck({ accountId, onClose }: { accountId: string; onClose: () => void }) {
  const { t } = useI18n()
  const { running, start, found, error, run } = useTokenCheck(accountId)
  const lines = TOKEN_PERMISSIONS.map((permission) => ({ permission, result: found[permission.name] }))
  const missing = lines.filter((l) => l.result?.status === 'missing')
  const needed = missing.filter((l) => !('optional' in l.permission))
  const noZone = !running && start?.zones === 0 && missing.length === 0
  const unclear = lines.some((l) => !l.result || l.result.status === 'unknown')
  const done = Object.keys(found).length
  let verdict: { kind: 'info' | 'ok' | 'bad'; title: MessageKey; text?: MessageKey } = { kind: 'ok', title: 'cloudflare.check.ok' }
  if (noZone) verdict = { kind: 'bad', title: 'cloudflare.check.noZone', text: 'cloudflare.check.noZoneHint' }
  else if (needed.length > 0) verdict = { kind: 'bad', title: 'cloudflare.check.missing', text: 'cloudflare.check.fix' }
  else if (missing.length > 0) verdict = { kind: 'info', title: 'cloudflare.check.optionalMissing', text: 'cloudflare.check.fix' }
  else if (unclear) verdict = { kind: 'info', title: 'cloudflare.check.unclear', text: 'cloudflare.check.unclearHint' }
  return (
    <div className="grid gap-4 text-sm" aria-busy={running}>
      {running ? (
        <div className="grid gap-2 border p-3">
          <p role="status" className="flex items-center justify-between gap-3 font-medium">
            {t('cloudflare.check.running')}
            <span className="text-muted-foreground text-xs tabular-nums">{t('cloudflare.check.progress', { done, total: lines.length })}</span>
          </p>
          <progress aria-label={t('cloudflare.check.running')} value={done} max={lines.length} className="progress h-1.5 w-full" />
        </div>
      ) : error !== null ? (
        <ErrorAlert message={cloudflareErrorText(t, error)} />
      ) : (
        <div role="status">
          <Notice kind={verdict.kind}>
            <p className="font-medium">{t(verdict.title, { count: missing.length })}</p>
            {verdict.text && <p className="text-xs">{t(verdict.text)}</p>}
          </Notice>
        </div>
      )}
      {(running || error === null) && (
        <ul aria-label={t('cloudflare.check.title')} className="divide-y border px-3">
          {lines.map(({ permission, result }) => {
            const waiting = !result && running
            const status = result?.status ?? 'unknown'
            const { Icon, box } = signs[status]
            return (
              <PermissionLine
                key={permission.name}
                permission={permission}
                aside={!waiting && status !== 'ok' && <Status kind={status === 'missing' ? ('optional' in permission ? 'warn' : 'bad') : 'muted'}>{t(`cloudflare.check.status.${status}`)}</Status>}
              >
                {waiting ? (
                  <RefreshCw aria-hidden="true" className="text-muted-foreground mt-0.5 size-5 shrink-0 animate-spin p-0.5 motion-reduce:animate-none" />
                ) : (
                  <span aria-hidden="true" title={result?.error ? codeText(t, result.error) : undefined} className={cn('mt-0.5 flex size-5 shrink-0 items-center justify-center', box)}>
                    <Icon className="size-4" />
                  </span>
                )}
              </PermissionLine>
            )
          })}
        </ul>
      )}
      {start?.zone && <p className="text-muted-foreground text-xs">{t('cloudflare.check.triedOn', { zone: start.zone })}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        {!running && (missing.length > 0 || noZone) && (
          <Button asChild variant="outline">
            <a href={TOKENS_URL} target="_blank" rel="noopener noreferrer">
              {t('cloudflare.check.edit')}
              <ExternalLink aria-hidden="true" />
            </a>
          </Button>
        )}
        {!running && (
          <Button type="button" variant="outline" onClick={() => void run()}>
            {t('cloudflare.check.again')}
          </Button>
        )}
        <Button type="button" onClick={onClose}>
          {t('common.done')}
        </Button>
      </div>
    </div>
  )
}
