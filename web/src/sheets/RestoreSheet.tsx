import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { keys } from '@/api/hooks'
import type { BackupSite, BackupSnapshot, RestoreResult } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDate, formatDateTime, snapshotTime } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { Status } from '@/ui/status'

type I18n = ReturnType<typeof useI18n>

function changes(site: BackupSite, { t, lang }: Pick<I18n, 't' | 'lang'>): string[] {
  const c = site.current
  if (!c) return []
  const names = (list: { name: string }[]) => list
      .map((d) => d.name)
      .toSorted()
      .join(', ')
  const out: string[] = []
  if (c.name !== site.name) out.push(t('restore.diff', { what: t('new.name'), from: c.name, to: site.name }))
  if (c.state !== site.state) out.push(t('restore.diff', { what: t('sites.col.state'), from: t(`site.state.${c.state}`), to: t(`site.state.${site.state}`) }))
  if (c.expires_on !== site.expires_on) out.push(t('restore.diff', { what: t('sites.col.expires'), from: formatDate(lang, c.expires_on), to: formatDate(lang, site.expires_on) }))
  if (names(c.domains) !== names(site.domains)) out.push(t('restore.diff', { what: t('sites.col.domain'), from: names(c.domains), to: names(site.domains) }))
  if (site.redirects_differ) out.push(t('restore.redirectsDiffer'))
  return out
}

/** The sites of one restore point: what differs from today, and bringing them back. */
export function RestoreSheet({ snapshot, onClose }: { snapshot: string | null; onClose: () => void }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const data = useQuery({
    queryKey: ['backups', snapshot],
    queryFn: () => api<BackupSnapshot>('GET', `/api/backups/${snapshot}`),
    enabled: !!snapshot,
    staleTime: 0,
  })
  const snap = data.data
  const [viewId, setViewId] = useState(snapshot)
  const [chosen, setChosen] = useState<string[]>([])
  const [details, setDetails] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [results, setResults] = useState<RestoreResult[]>([])
  // A new (or closed) restore point starts with a clean selection.
  if (viewId !== snapshot) {
    setViewId(snapshot)
    setChosen([])
    setDetails(false)
    setConfirming(false)
    setResults([])
  }
  const sites = snap?.sites ?? []
  const selected = sites.filter((s) => chosen.includes(s.id))
  const needsDetails = selected.some((s) => !s.exists)
  const conflictSelected = selected.some((s) => s.conflicts.length > 0)
  const blockedConflict = selected.some((s) => !s.exists && s.conflicts.length > 0)
  // A site whose domain is now used elsewhere can only get its files back.
  const metadata = needsDetails || (details && !conflictSelected)
  const only = selected.length === 1 ? selected[0] : undefined
  const footer =
    snap && sites.length > 0 ? (
      <Button className="max-sm:w-full" disabled={chosen.length === 0 || blockedConflict} onClick={() => setConfirming(true)}>
        {t('restore.submit', { count: chosen.length })}
      </Button>
    ) : undefined
  return (
    <StackableSheet
      open={!!snapshot}
      onOpenChange={(o) => !o && onClose()}
      title={t('restore.title')}
      subtitle={snapshot ? formatDateTime(lang, snapshotTime(snapshot)) : undefined}
      size="lg"
      loading={!!snapshot && data.isPending}
      footer={footer}
    >
      {data.isError && (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, data.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void data.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {snap && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
          <ul className="divide-y border-y">
            {snap.sites.map((s) => {
              const checked = chosen.includes(s.id)
              const result = results.find((r) => r.site === s.id)
              const diff = changes(s, { t, lang })
              return (
                <li key={s.id}>
                  <label className="hover:bg-accent/40 pointer-coarse:min-h-11 flex items-start gap-3 py-3 pe-1">
                    <input
                      type="checkbox"
                      className="accent-primary focus-visible:ring-ring/50 mt-0.5 size-5 shrink-0 focus-visible:ring-[3px]"
                      checked={checked}
                      onChange={(e) => {
                        const on = e.target.checked
                        setChosen(on ? [...chosen, s.id] : chosen.filter((id) => id !== s.id))
                        if (on && s.conflicts.length > 0) setDetails(false)
                        setResults((list) => list.filter((r) => r.site !== s.id))
                      }}
                    />
                    <span className="grid min-w-0 flex-1 gap-1">
                      <span className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-sm font-medium">{s.name}</span>
                        {!s.exists ? (
                          <Status kind="warn">{t('restore.deleted')}</Status>
                        ) : s.same_content ? (
                          <Status kind="muted">{t('restore.same')}</Status>
                        ) : (
                          <Status kind="info">{t('restore.differs')}</Status>
                        )}
                      </span>
                      <span className="text-muted-foreground text-xs break-words">
                        {s.domains.find((d) => d.primary)?.name} · {t('restore.files', { count: s.files })} · {formatBytes(lang, s.bytes)}
                      </span>
                      {metadata && checked && diff.map((d) => <span key={d} className="text-xs break-words">{d}</span>)}
                      {s.conflicts.length > 0 && (
                        <span className="text-destructive text-xs break-words">
                          {t(!s.exists ? 'restore.conflictDeleted' : 'restore.conflict', { domains: s.conflicts.join(', ') })}
                        </span>
                      )}
                      {result && (
                        <span role="status" className={result.ok ? 'text-xs font-medium text-[var(--status-ok-fg)]' : 'text-destructive text-xs font-medium'}>
                          {result.ok ? t('restore.done') : t(`errors.${result.error ?? 'internal'}` as MessageKey)}
                        </span>
                      )}
                    </span>
                  </label>
                </li>
              )
            })}
          </ul>
          <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm pointer-coarse:py-1">
            <input
              type="checkbox"
              className="accent-primary focus-visible:ring-ring/50 mt-0.5 size-5 shrink-0 focus-visible:ring-[3px]"
              checked={metadata}
              disabled={needsDetails || conflictSelected}
              onChange={(e) => setDetails(e.target.checked)}
            />
            <span>
              {t('restore.metadata')}
              <span className="text-muted-foreground block text-xs">{t('restore.metadataHint')}</span>
            </span>
          </label>
          <ConfirmDialog
            open={confirming}
            onOpenChange={setConfirming}
            title={t('restore.submit', { count: chosen.length })}
            confirmLabel={t('restore.confirm')}
            destructive
            requireText={only?.name ?? t('restore.word')}
            description={
              <>
                <p>{t('restore.explain')}</p>
                <p className="break-words">{selected.map((s) => s.name).join(', ')}</p>
              </>
            }
            onConfirm={async () => {
              const r = await api<{ results: RestoreResult[] }>('POST', `/api/backups/${snap.id}/restore`, { sites: chosen, metadata, confirm: 'restore' })
              setResults(r.results)
              // Keep failed sites ticked so retrying does not mean selecting them again.
              setChosen(r.results.filter((x) => !x.ok).map((x) => x.site))
              await Promise.all([qc.invalidateQueries({ queryKey: keys.sites }), qc.invalidateQueries({ queryKey: ['backups'] })])
            }}
          />
        </div>
      )}
    </StackableSheet>
  )
}
