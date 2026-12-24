import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { GitBranch, KeyRound, RefreshCw, Rocket, Trash2, Webhook } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { putQueryData } from '@/api/cache'
import { keys, useGitAccounts } from '@/api/hooks'
import type { GitSource, Report, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { formatDateTime } from '@/lib/format'
import { mergeLocalOverRemote } from '@/lib/merge'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert, Section } from '@/ui/form'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'
import { RepoPicker, type RepoChoice } from './RepoPicker'
import { ReportView } from './upload'
import { SavedWithOtherKey } from '@/pages/KeyBackup'

/** Deploy from Git (ADR-0011): repository, branch, folder, deploy key, push webhook. */
export function GitSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const source = useQuery({
    queryKey: [...keys.site(site.id), 'source'],
    queryFn: () => api<GitSource>('GET', `/api/sites/${site.id}/source`),
    enabled: open,
  })
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('git.title')} size="lg" loading={open && source.isPending}>
      <SavedWithOtherKey names={[`git.key.${site.id}`, `git.hook.${site.id}`]} />
      {source.isError && <ErrorAlert message={errorMessage(t, source.error)} />}
      {source.data && <GitForm key={site.id} site={site} source={source.data} />}
    </StackableSheet>
  )
}

function GitForm({ site, source }: { site: Site; source: GitSource }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const accounts = useGitAccounts()
  const [edited, setEdited] = useState<RepoChoice | null>(null)
  // A new connection starts with the first connected account.
  const choice: RepoChoice = edited ?? {
    account_id: source.account_id ?? (source.configured ? '' : (accounts.data?.[0]?.id ?? '')),
    repo: source.repo,
    branch: source.branch || 'main',
    subdir: source.subdir,
  }
  const [auto, setAuto] = useState(source.auto_deploy)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [secret, setSecret] = useState('')
  const [deploying, setDeploying] = useState(false)
  const [confirmDeploy, setConfirmDeploy] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState(false)
  const [conflict, setConflict] = useState<{ current: GitSource; changes: string[]; action: 'save' | 'remove' } | null>(null)
  const [report, setReport] = useState<Report | null>(null)
  const domain = site.domains.find((d) => d.primary)?.display ?? site.name
  const ssh = /^(ssh:\/\/|[\w.-]+@[\w.-]+:)/.test(choice.repo.trim())
  const reload = () => qc.invalidateQueries({ queryKey: [...keys.site(site.id), 'source'] })

  const sourceSnapshot = (v: GitSource) => ({
    repo: v.repo,
    branch: v.branch,
    subdir: v.subdir,
    auto_deploy: v.auto_deploy,
    account_id: v.account_id ?? '',
  })
  const sourceLabels = {
    repo: t('new.zip'),
    branch: t('git.deployNow'),
    subdir: t('new.zip'),
    auto_deploy: t('git.auto'),
    account_id: t('new.zip'),
  }
  const defaultChoice = (src: GitSource): RepoChoice => ({
    account_id: src.account_id ?? (src.configured ? '' : (accounts.data?.[0]?.id ?? '')),
    repo: src.repo,
    branch: src.branch || 'main',
    subdir: src.subdir,
  })
  async function saveWith(remote: GitSource) {
    setSaving(true)
    setError('')
    setConflict(null)
    try {
      const localChoice = edited ?? defaultChoice(source)
      const merged = mergeLocalOverRemote(defaultChoice(source), localChoice, defaultChoice(remote))
      const nextAuto = auto === source.auto_deploy ? remote.auto_deploy : auto
      await api('PUT', `/api/sites/${site.id}/source`, { ...merged, auto_deploy: nextAuto, version: remote.version ?? '' })
      setEdited(merged)
      setAuto(nextAuto)
      toast(t('common.saved'))
      await reload()
    } catch (err) {
      const cur = conflictCurrent<GitSource>(err)
      if (cur) {
        setConflict({
          current: cur,
          action: 'save',
          changes: objectChanges(t, sourceSnapshot(source), sourceSnapshot(cur), sourceLabels),
        })
        return
      }
      setError(errorMessage(t, err))
    } finally {
      setSaving(false)
    }
  }
  async function save(e: React.FormEvent) {
    e.preventDefault()
    await saveWith(source)
  }
  async function generateKey() {
    try {
      await api('POST', `/api/sites/${site.id}/source/key`, {})
      await reload()
    } catch (err) {
      setError(errorMessage(t, err))
    }
  }
  async function createSecret() {
    try {
      const r = await api<{ secret: string; version?: string }>('POST', `/api/sites/${site.id}/source/webhook`, {})
      setSecret(r.secret)
      // Update in place: a refetch must not hide the secret, which is shown only once.
      putQueryData<GitSource>(qc, [...keys.site(site.id), 'source'], (old) =>
        old ? { ...old, webhook_ready: true, ...(r.version ? { version: r.version } : {}) } : old,
      )
    } catch (err) {
      setError(errorMessage(t, err))
    }
  }
  async function deploy() {
    setDeploying(true)
    setError('')
    setReport(null)
    try {
      const r = await api<{ report: Report }>('POST', `/api/sites/${site.id}/source/deploy`, { confirm: 'replace-all' })
      setReport(r.report)
      toast(t('git.deployed'))
      await Promise.all([refresh(), reload(), qc.invalidateQueries({ queryKey: keys.files(site.id) })])
    } catch (err) {
      setError(errorMessage(t, err))
      await reload()
    } finally {
      setDeploying(false)
    }
  }

  const lastErrorKey = source.last_error ? (`errors.${source.last_error}` as MessageKey) : null
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
      {conflict ? (
        <ConflictNotice
          changes={conflict.changes}
          busy={saving}
          onReload={() => {
            if (!conflict) return
            putQueryData(qc, [...keys.site(site.id), 'source'], conflict.current)
            setEdited(null)
            setAuto(conflict.current.auto_deploy)
            setError('')
            setConflict(null)
          }}
          onApplyMine={() => {
            if (!conflict) return
            if (conflict.action === 'remove') {
              void api('DELETE', `/api/sites/${site.id}/source`, { version: conflict.current.version ?? '' })
                .then(() => reload())
                .then(() => setConflict(null))
                .catch((err) => setError(errorMessage(t, err)))
            } else {
              void saveWith(conflict.current)
            }
          }}
        />
      ) : (
        <ErrorAlert message={error} />
      )}
      <form className="grid gap-4" onSubmit={(e) => void save(e)}>
        <RepoPicker value={choice} onChange={setEdited} />
        <label className="flex cursor-pointer items-start gap-2 text-sm pointer-coarse:min-h-11 pointer-coarse:items-center">
          <input type="checkbox" className="accent-primary mt-0.5 size-5 shrink-0 pointer-coarse:mt-0" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
          <span>
            {t('git.auto')}
            <span className="text-muted-foreground block text-xs">{t('git.autoHint')}</span>
          </span>
        </label>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={saving || !choice.repo.trim()}>
            <GitBranch aria-hidden="true" />
            {t('common.save')}
          </Button>
          {source.configured && (
            <Button type="button" variant="outline" disabled={deploying} aria-busy={deploying || undefined} onClick={() => setConfirmDeploy(true)}>
              {deploying ? <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" /> : <Rocket aria-hidden="true" />}
              {deploying ? t('git.deploying') : t('git.deployNow')}
            </Button>
          )}
        </div>
      </form>

      {source.configured && (
        <Section title={t('git.status')}>
          <div className="grid gap-1 text-sm">
            {source.last_deploy_at ? (
              <span>
                {t('git.lastDeploy', { time: formatDateTime(lang, source.last_deploy_at), commit: (source.last_commit ?? '').slice(0, 7) })}
              </span>
            ) : (
              <span className="text-muted-foreground">{t('git.neverDeployed')}</span>
            )}
            {lastErrorKey && <Status kind="bad">{t(lastErrorKey)}</Status>}
          </div>
          {report && <ReportView report={report} />}
        </Section>
      )}

      {!choice.account_id && (ssh || source.public_key) && (
        <Section title={t('git.deployKey')}>
          <p className="text-muted-foreground text-sm">{t('git.deployKeyHint')}</p>
          {source.public_key ? (
            <Copyable label={t('git.publicKey')} value={source.public_key} />
          ) : (
            <Button type="button" variant="outline" className="w-fit" onClick={() => void generateKey()}>
              <KeyRound aria-hidden="true" />
              {t('git.generateKey')}
            </Button>
          )}
        </Section>
      )}

      {source.configured && (
        <Section title={t('git.webhook')}>
          <p className="text-muted-foreground text-sm">{t('git.webhookHint')}</p>
          <Copyable label={t('git.webhookURL')} value={source.webhook_url} />
          {secret ? (
            <>
              <Copyable label={t('git.webhookSecret')} value={secret} />
              <p className="text-muted-foreground text-xs">{t('git.secretOnce')}</p>
            </>
          ) : (
            <Button type="button" variant="outline" className="w-fit" onClick={() => void createSecret()}>
              <Webhook aria-hidden="true" />
              {source.webhook_ready ? t('git.rotateSecret') : t('git.createSecret')}
            </Button>
          )}
        </Section>
      )}

      {source.configured && (
        <Button type="button" variant="ghost" className="text-destructive w-fit" onClick={() => setConfirmRemove(true)}>
          <Trash2 aria-hidden="true" />
          {t('git.remove')}
        </Button>
      )}

      <ConfirmDialog
        open={confirmDeploy}
        onOpenChange={setConfirmDeploy}
        title={t('git.deployNow')}
        confirmLabel={t('git.deployNow')}
        destructive
        requireText={domain}
        description={<p>{t('git.deployExplain', { branch: source.branch })}</p>}
        onConfirm={async () => void deploy()}
      />
      <ConfirmDialog
        open={confirmRemove}
        onOpenChange={setConfirmRemove}
        title={t('git.remove')}
        confirmLabel={t('git.remove')}
        destructive
        description={<p>{t('git.removeExplain')}</p>}
        onConfirm={async () => {
          try {
            await api('DELETE', `/api/sites/${site.id}/source`, { version: source.version ?? '' })
            await reload()
          } catch (err) {
            const cur = conflictCurrent<GitSource>(err)
            if (cur) {
              setConflict({
                current: cur,
                action: 'remove',
                changes: objectChanges(t, sourceSnapshot(source), sourceSnapshot(cur), sourceLabels),
              })
              setConfirmRemove(false)
              return
            }
            throw err
          }
        }}
      />
    </div>
  )
}

