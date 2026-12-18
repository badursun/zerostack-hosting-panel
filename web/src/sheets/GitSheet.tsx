import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Copy, GitBranch, KeyRound, Rocket, Trash2, Webhook } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { keys } from '@/api/hooks'
import type { GitSource, Report, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { formatDateTime } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'
import { ReportView } from './upload'

function Copyable({ label, value }: { label: string; value: string }) {
  const { t } = useI18n()
  const toast = useToast()
  return (
    <div className="grid gap-1">
      <span className="text-muted-foreground text-xs">{label}</span>
      <div className="flex items-start gap-2">
        <code className="bg-muted min-w-0 flex-1 rounded-md px-2 py-1.5 font-mono text-xs break-all">{value}</code>
        <Button
          type="button"
          variant="outline"
          size="icon"
          aria-label={t('common.copy')}
          onClick={() => void navigator.clipboard?.writeText(value).then(() => toast(t('common.copied')))}
        >
          <Copy aria-hidden="true" />
        </Button>
      </div>
    </div>
  )
}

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
  const [repo, setRepo] = useState(source.repo)
  const [branch, setBranch] = useState(source.branch || 'main')
  const [subdir, setSubdir] = useState(source.subdir)
  const [auto, setAuto] = useState(source.auto_deploy)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [secret, setSecret] = useState('')
  const [deploying, setDeploying] = useState(false)
  const [confirmDeploy, setConfirmDeploy] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState(false)
  const [report, setReport] = useState<Report | null>(null)
  const domain = site.domains.find((d) => d.primary)?.display ?? site.name
  const ssh = /^(ssh:\/\/|[\w.-]+@[\w.-]+:)/.test(repo.trim())
  const reload = () => qc.invalidateQueries({ queryKey: [...keys.site(site.id), 'source'] })

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await api('PUT', `/api/sites/${site.id}/source`, { repo, branch, subdir, auto_deploy: auto })
      toast(t('common.saved'))
      await reload()
    } catch (err) {
      setError(errorMessage(t, err))
    } finally {
      setSaving(false)
    }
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
      const r = await api<{ secret: string }>('POST', `/api/sites/${site.id}/source/webhook`, {})
      setSecret(r.secret)
      // Update in place: a refetch must not hide the secret, which is shown only once.
      qc.setQueryData<GitSource>([...keys.site(site.id), 'source'], (old) => (old ? { ...old, webhook_ready: true } : old))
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
    <div className="grid gap-7">
      <ErrorAlert message={error} />
      <form className="grid gap-4" onSubmit={(e) => void save(e)}>
        <Field id="git-repo" label={t('git.repo')} hint={t('git.repoHint')} required value={repo} onChange={(e) => setRepo(e.target.value)} autoCapitalize="none" spellCheck={false} />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field id="git-branch" label={t('git.branch')} required value={branch} onChange={(e) => setBranch(e.target.value)} autoCapitalize="none" spellCheck={false} />
          <Field id="git-subdir" label={t('git.subdir')} hint={t('git.subdirHint')} value={subdir} onChange={(e) => setSubdir(e.target.value)} autoCapitalize="none" spellCheck={false} />
        </div>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" className="mt-1" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
          <span>
            {t('git.auto')}
            <span className="text-muted-foreground block text-xs">{t('git.autoHint')}</span>
          </span>
        </label>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={saving}>
            <GitBranch aria-hidden="true" />
            {t('common.save')}
          </Button>
          {source.configured && (
            <Button type="button" variant="outline" disabled={deploying} onClick={() => setConfirmDeploy(true)}>
              <Rocket aria-hidden="true" />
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

      {(ssh || source.public_key) && (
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
          await api('DELETE', `/api/sites/${site.id}/source`)
          await reload()
        }}
      />
    </div>
  )
}

