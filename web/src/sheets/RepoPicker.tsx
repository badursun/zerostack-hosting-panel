import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { Check, Globe, Lock, Search } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useGitAccounts, useGitBranches, useGitRepos } from '@/api/hooks'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'
import { ErrorAlert, Field } from '@/ui/form'
import { Select } from '@/ui/select'

export type RepoChoice = { account_id: string; repo: string; branch: string; subdir: string }

/** Chooses a repository: from a connected account (private ones too) or by its address. */
export function RepoPicker({ value, onChange }: { value: RepoChoice; onChange: (v: RepoChoice) => void }) {
  const { t } = useI18n()
  const accounts = useGitAccounts()
  const [query, setQuery] = useState('')
  const repos = useGitRepos(value.account_id)
  const selected = repos.data?.find((r) => r.url === value.repo)
  const branches = useGitBranches(value.account_id, selected?.full_name ?? '')
  const list = useMemo(() => {
    const q = query.trim().toLowerCase()
    return (repos.data ?? []).filter((r) => r.full_name.toLowerCase().includes(q)).slice(0, 100)
  }, [repos.data, query])
  const names = branches.data ?? []
  const selectedIndex = list.findIndex((r) => r.url === value.repo)
  const focusIndex = selectedIndex === -1 ? (list.length > 0 ? 0 : -1) : selectedIndex
  const set = (patch: Partial<RepoChoice>) => onChange({ ...value, ...patch })
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      {accounts.data && accounts.data.length > 0 ? (
        <div className="grid gap-1.5">
          <Label htmlFor="git-account">{t('repo.from')}</Label>
          <Select
            id="git-account"
            value={value.account_id}
            onChange={(account_id) => onChange({ ...value, account_id, repo: '' })}
            options={[
              ...accounts.data.map((a) => ({ value: a.id, label: `${a.login} (${a.host})` })),
              { value: '', label: t('repo.byAddress') },
            ]}
          />
        </div>
      ) : (
        accounts.isSuccess && (
          <p className="bg-muted/50 rounded-lg border px-3 py-2 text-sm">
            {t('repo.noAccount')}{' '}
            <Link to="/settings/git" className="pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center text-primary font-medium underline-offset-4 hover:underline">
              {t('repo.connect')}
            </Link>
          </p>
        )
      )}

      {value.account_id ? (
        <div className="grid gap-2">
          <Label htmlFor="git-search">{t('git.repo')}</Label>
          <div className="relative">
            <Search aria-hidden="true" className="text-muted-foreground absolute start-2.5 top-1/2 size-4 -translate-y-1/2" />
            <Input id="git-search" type="search" className="ps-8" placeholder={t('repo.search')} value={query} onChange={(e) => setQuery(e.target.value)} />
          </div>
          <ErrorAlert message={repos.isError ? errorMessage(t, repos.error) : ''} />
          <div
            role="radiogroup"
            aria-label={t('git.repo')}
            className="max-h-56 divide-y overflow-y-auto overscroll-contain rounded-lg border"
            onKeyDown={(e) => {
              const dir = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
              if (!dir || list.length === 0) return
              e.preventDefault()
              const current = list.findIndex((r) => r.url === value.repo)
              const next = current === -1 ? (dir > 0 ? 0 : list.length - 1) : (current + dir + list.length) % list.length
              const repo = list[next]!
              set({ repo: repo.url, branch: repo.default_branch || 'main' })
              e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus()
            }}
          >
            {repos.isPending && <p className="text-muted-foreground p-3 text-sm">{t('sheet.loading')}</p>}
            {repos.isSuccess && list.length === 0 && <p className="text-muted-foreground p-3 text-sm">{t('repo.none')}</p>}
            {list.map((r, i) => (
              <button
                key={r.url}
                type="button"
                role="radio"
                aria-checked={r.url === value.repo}
                tabIndex={i === focusIndex ? 0 : -1}
                onClick={() => set({ repo: r.url, branch: r.default_branch || 'main' })}
                className={cn(
                  'hover:bg-accent/60 focus-visible:bg-accent focus-visible:ring-ring/50 flex w-full items-center gap-2 px-3 py-2 text-start text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-inset pointer-coarse:min-h-11',
                  r.url === value.repo && 'bg-primary/10',
                )}
              >
                {r.private ? <Lock aria-hidden="true" className="text-muted-foreground size-3.5" /> : <Globe aria-hidden="true" className="text-muted-foreground size-3.5" />}
                <span className="min-w-0 flex-1 truncate">{r.full_name}</span>
                <span className="text-muted-foreground text-xs">{r.private ? t('repo.private') : t('repo.public')}</span>
                {r.url === value.repo && <Check aria-hidden="true" className="text-primary size-4" />}
              </button>
            ))}
          </div>
        </div>
      ) : (
        <Field
          id="git-repo"
          label={t('git.repo')}
          hint={t('git.repoHint')}
          required
          value={value.repo}
          onChange={(e) => set({ repo: e.target.value })}
          autoCapitalize="none"
          spellCheck={false}
        />
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        {value.account_id && names.length > 0 ? (
          <div className="grid content-start gap-1.5">
            <Label htmlFor="git-branch">{t('git.branch')}</Label>
            <Select
              id="git-branch"
              value={value.branch}
              onChange={(branch) => set({ branch })}
              options={[
                ...(names.includes(value.branch) ? [] : [{ value: value.branch, label: value.branch }]),
                ...names.map((b) => ({ value: b, label: b })),
              ]}
            />
          </div>
        ) : (
          <Field id="git-branch" className="content-start" label={t('git.branch')} required value={value.branch} onChange={(e) => set({ branch: e.target.value })} autoCapitalize="none" spellCheck={false} />
        )}
        <Field id="git-subdir" className="content-start" label={t('git.subdir')} hint={t('git.subdirHint')} value={value.subdir} onChange={(e) => set({ subdir: e.target.value })} autoCapitalize="none" spellCheck={false} />
      </div>
    </div>
  )
}
