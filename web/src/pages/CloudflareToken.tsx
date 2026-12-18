import { Check, CircleHelp, ExternalLink, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useCloudflareCheck } from '@/api/hooks'
import type { CloudflarePermissionStatus } from '@/api/types'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText } from '@/lib/cloudflare'
import { TOKEN_PERMISSIONS, TOKENS_URL, tokenLink, type TokenPermission } from '@/lib/cloudflare-token'
import { cn } from '@/lib/utils'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Status } from '@/ui/status'

/** One line as Cloudflare's form has it, and what the panel does with it. */
function PermissionLine({ permission, children, aside }: { permission: TokenPermission; children?: React.ReactNode; aside?: React.ReactNode }) {
  const { t } = useI18n()
  return (
    <li className="flex items-start gap-3 py-2">
      {children}
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="font-medium break-words">
          {permission.group} <span className="text-muted-foreground font-normal">→ {permission.level}</span>
        </span>
        <span className="text-muted-foreground text-xs">{t(`cloudflare.use.${permission.name}`)}</span>
      </span>
      {aside}
    </li>
  )
}

function Step({ n, title, children }: { n: number; title: string; children?: React.ReactNode }) {
  return (
    <li className="flex gap-3">
      <span aria-hidden="true" className="bg-muted flex size-6 shrink-0 items-center justify-center text-xs font-medium">
        {n}
      </span>
      <div className="grid min-w-0 flex-1 gap-2">
        <p className="leading-6 font-medium">{title}</p>
        {children}
      </div>
    </li>
  )
}

/** How to make the token at Cloudflare, step by step, in the order of Cloudflare's own form. */
export function TokenGuide() {
  const { t } = useI18n()
  const filled = TOKEN_PERMISSIONS.filter((p) => 'link' in p)
  const byHand = TOKEN_PERMISSIONS.filter((p) => !('link' in p))
  return (
    <ol aria-label={t('cloudflare.guide.title')} className="grid gap-5 text-sm">
      <Step n={1} title={t('cloudflare.guide.open')}>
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
      <Step n={2} title={t('cloudflare.guide.add')}>
        <p className="text-muted-foreground text-xs">{t('cloudflare.guide.addHint')}</p>
        <ul className="divide-y border px-3">
          {byHand.map((p) => (
            <PermissionLine key={p.name} permission={p} />
          ))}
        </ul>
      </Step>
      <Step n={3} title={t('cloudflare.guide.zones')}>
        <p className="text-muted-foreground text-xs">{t('cloudflare.guide.zonesHint')}</p>
      </Step>
      <Step n={4} title={t('cloudflare.guide.finish')} />
    </ol>
  )
}

const signs: Record<CloudflarePermissionStatus, { Icon: typeof Check; box: string }> = {
  ok: { Icon: Check, box: 'bg-[var(--status-ok)] text-white' },
  readable: { Icon: Check, box: 'bg-muted-foreground/25 text-foreground' },
  missing: { Icon: X, box: 'bg-[var(--status-bad)] text-white' },
  unknown: { Icon: CircleHelp, box: 'bg-muted-foreground/25 text-foreground' },
}

/** Tries the token's permissions and says what is missing and what does not work without it. It looks
 * again when one comes back from Cloudflare's page. */
export function TokenCheck({ accountId, onClose }: { accountId: string; onClose: () => void }) {
  const { t } = useI18n()
  const query = useCloudflareCheck(accountId)
  const result = query.data
  const lines = TOKEN_PERMISSIONS.map((permission) => ({ permission, found: result?.permissions.find((p) => p.name === permission.name) }))
  const missing = lines.filter((l) => l.found?.status === 'missing')
  const needed = missing.filter((l) => !('optional' in l.permission))
  const noZone = !!result && result.zones === 0 && missing.length === 0
  const unclear = lines.some((l) => !l.found || l.found.status === 'unknown')
  let verdict: { kind: 'info' | 'bad'; title: MessageKey; text: MessageKey } | null = null
  if (noZone) verdict = { kind: 'bad', title: 'cloudflare.check.noZone', text: 'cloudflare.check.noZoneHint' }
  else if (needed.length > 0) verdict = { kind: 'bad', title: 'cloudflare.check.missing', text: 'cloudflare.check.fix' }
  else if (missing.length > 0) verdict = { kind: 'info', title: 'cloudflare.check.optionalMissing', text: 'cloudflare.check.fix' }
  else if (unclear) verdict = { kind: 'info', title: 'cloudflare.check.unclear', text: 'cloudflare.check.unclearHint' }
  return (
    <div className="grid gap-4 text-sm" aria-busy={query.isFetching}>
      {query.isPending && (
        <div className="grid gap-3">
          <p role="status" className="text-muted-foreground">
            {t('cloudflare.check.running')}
          </p>
          <Skeleton className="h-64 w-full" />
        </div>
      )}
      {query.isError && <ErrorAlert message={cloudflareErrorText(t, query.error)} />}
      {result && (
        <>
          <div role="status">
            {verdict ? (
              <Notice kind={verdict.kind}>
                <p className="font-medium">{t(verdict.title, { count: missing.length })}</p>
                <p className="text-xs">{t(verdict.text)}</p>
              </Notice>
            ) : (
              <p className="flex items-center gap-2 font-medium text-[var(--status-ok-fg)]">
                <Check aria-hidden="true" className="size-4" />
                {t('cloudflare.check.ok')}
              </p>
            )}
          </div>
          <ul aria-label={t('cloudflare.check.title')} className="divide-y border px-3">
            {lines.map(({ permission, found }) => {
              const status = found?.status ?? 'unknown'
              const { Icon, box } = signs[status]
              return (
                <PermissionLine
                  key={permission.name}
                  permission={permission}
                  aside={status !== 'ok' && <Status kind={status === 'missing' ? ('optional' in permission ? 'warn' : 'bad') : 'muted'}>{t(`cloudflare.check.status.${status}`)}</Status>}
                >
                  <span aria-hidden="true" title={found?.error ? codeText(t, found.error) : undefined} className={cn('mt-0.5 flex size-5 shrink-0 items-center justify-center', box)}>
                    <Icon className="size-3.5" strokeWidth={3} />
                  </span>
                </PermissionLine>
              )
            })}
          </ul>
          {result.zone && <p className="text-muted-foreground text-xs">{t('cloudflare.check.triedOn', { zone: result.zone })}</p>}
        </>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        {(missing.length > 0 || noZone) && (
          <Button asChild variant="outline">
            <a href={TOKENS_URL} target="_blank" rel="noopener noreferrer">
              {t('cloudflare.check.edit')}
              <ExternalLink aria-hidden="true" />
            </a>
          </Button>
        )}
        <Button type="button" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>
          {query.isFetching ? t('cloudflare.check.again.running') : t('cloudflare.check.again')}
        </Button>
        <Button type="button" onClick={onClose}>
          {t('common.done')}
        </Button>
      </div>
    </div>
  )
}
