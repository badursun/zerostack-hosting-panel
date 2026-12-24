import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { gitKeys, useGitAccounts } from '@/api/hooks'
import type { GitAccount } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { BrandIcon } from '@/ui/brand-icon'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field, SecretField } from '@/ui/form'
import { Select } from '@/ui/select'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'
import { SavedWithOtherKeyMark } from './KeyBackup'

const tokenPage = {
  github: 'https://github.com/settings/personal-access-tokens/new',
  gitlab: 'https://gitlab.com/-/user_settings/personal_access_tokens',
} as const

/** Connected GitHub and GitLab accounts, used to publish private repositories. */
export function GitAccounts() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const accounts = useGitAccounts()
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<GitAccount | null>(null)
  return (
    <>
      <SettingsCard
        title={t('account.git.title')}
        description={t('account.git.hint')}
        action={
          <Button onClick={() => setAdding(true)}>
            <Plus aria-hidden="true" />
            {t('account.git.add')}
          </Button>
        }
      >
        {accounts.isPending && <Skeleton className="h-14 w-full" />}
        {accounts.isError && <ErrorAlert message={errorMessage(t, accounts.error)} />}
        {accounts.data?.length === 0 && <p className="text-muted-foreground text-sm">{t('account.git.empty')}</p>}
        {!!accounts.data?.length && (
          <ul aria-label={t('account.git.title')} className="min-w-0 divide-y border">
            {accounts.data.map((a) => (
              <li key={a.id} className="flex min-w-0 items-center gap-3 px-3 py-2.5 text-sm">
                <BrandIcon name={a.provider} className="mt-0.5 shrink-0 self-start" />
                <span className="grid min-w-0 flex-1">
                  <span className="truncate font-medium">{a.login}</span>
                  <SavedWithOtherKeyMark name={`git.account.${a.id}`} />
                  <span className="text-muted-foreground text-xs break-words">
                    {a.host} · {t('account.git.sites', { count: a.sites })}
                  </span>
                </span>
                <Button variant="ghost" size="icon" className="pointer-coarse:size-11" aria-label={t('account.git.removeLabel', { login: a.login })} onClick={() => setRemoving(a)}>
                  <Trash2 aria-hidden="true" />
                </Button>
              </li>
            ))}
          </ul>
        )}
      </SettingsCard>
      <StackableSheet open={adding} onOpenChange={setAdding} title={t('account.git.add')} size="md">
        {adding && <ConnectForm onDone={() => setAdding(false)} />}
      </StackableSheet>
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={t('account.git.remove')}
        confirmLabel={t('account.git.remove')}
        destructive
        description={<p>{t('account.git.removeExplain', { login: removing?.login ?? '' })}</p>}
        onConfirm={async () => {
          await api('DELETE', `/api/git/accounts/${removing?.id}`)
          await qc.invalidateQueries({ queryKey: gitKeys.accounts })
        }}
      />
    </>
  )
}

function ConnectForm({ onDone }: { onDone: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [provider, setProvider] = useState<'github' | 'gitlab'>('github')
  const [host, setHost] = useState('')
  const [token, setToken] = useState('')
  const connect = useMutation({
    mutationFn: () => api<{ login: string }>('POST', '/api/git/accounts', { provider, host: host.trim().replace(/^https?:\/\//i, '').replace(/\/+$/, ''), token: token.trim() }),
    onSuccess: (r) => {
      toast(t('account.git.connected', { login: r.login }))
      void qc.invalidateQueries({ queryKey: ['git'] })
      onDone()
    },
  })
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        connect.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t('account.git.addHint')}</p>
      <ErrorAlert message={connect.isError ? errorMessage(t, connect.error) : ''} />
      <div className="grid gap-1.5">
        <Label htmlFor="git-provider">{t('account.git.provider')}</Label>
        <Select
          id="git-provider"
          value={provider}
          onChange={(value) => setProvider(value as 'github' | 'gitlab')}
          options={[
            { value: 'github', label: t('account.git.github') },
            { value: 'gitlab', label: t('account.git.gitlab') },
          ]}
        />
      </div>
      <div className="bg-muted/50 grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2 border p-3 text-sm">
        <p className="min-w-0 break-words [overflow-wrap:anywhere]">{provider === 'github' ? t('account.git.githubSteps') : t('account.git.gitlabSteps')}</p>
        <a href={tokenPage[provider]} target="_blank" rel="noopener noreferrer" className="text-primary inline-flex w-fit items-center gap-1 font-medium hover:underline pointer-coarse:min-h-11">
          {t('account.git.createToken')}
          <ExternalLink aria-hidden="true" className="size-3.5" />
        </a>
      </div>
      <SecretField id="git-token" autoComplete="off" label={t('account.git.token')} hint={t('account.git.tokenHint')} required value={token} onChange={(e) => setToken(e.target.value)} />
      <details className="text-sm">
        <summary className="text-muted-foreground pointer-coarse:flex pointer-coarse:min-h-11 pointer-coarse:items-center">{t('account.git.selfHosted')}</summary>
        <Field
          id="git-host"
          className="mt-3"
          label={t('account.git.host')}
          hint={t('account.git.hostHint')}
          placeholder={`${provider}.com`}
          value={host}
          onChange={(e) => setHost(e.target.value)}
          autoCapitalize="none"
          spellCheck={false}
        />
      </details>
      <Button type="submit" className="w-fit" disabled={connect.isPending || !token.trim()} aria-busy={connect.isPending || undefined}>
        {connect.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
        {connect.isPending ? t('account.git.connecting') : t('account.git.connect')}
      </Button>
    </form>
  )
}
